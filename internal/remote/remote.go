// Package remote runs a machine's probes, all in one shell session: locally
// for this machine, and over Tailscale SSH or OpenSSH for the others.
package remote

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// Status is how a probe went, from its exit code.
type Status string

const (
	OK      Status = "ok"
	Warn    Status = "warn"
	Error   Status = "error"
	Unknown Status = "unknown" // it didn't run, or didn't finish
)

// StatusOf maps an exit code to a status: 0 ok, 1 warn, 2 or more error.
func StatusOf(code int) Status {
	switch {
	case code == 0:
		return OK
	case code == 1:
		return Warn
	default:
		return Error
	}
}

// Command is one probe to run.
type Command struct {
	Name string
	Run  string
}

// Result is what a probe printed and how it exited.
type Result struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Stderr string `json:"stderr,omitempty"`
	Code   int    `json:"code"`
	Status Status `json:"status"`
	// Err says why it didn't run, when Status is unknown.
	Err string `json:"error,omitempty"`
}

// Target is how to reach a machine.
type Target struct {
	// Local runs on this machine, without logging in.
	Local bool
	// Method is tailscale or openssh.
	Method string
	// Address is the machine's MagicDNS name.
	Address   string
	User      string
	Tailscale string // the tailscale command
}

// Run runs every command on the target in one session, and returns their
// results in order. A failure to connect gives every result Unknown.
func Run(ctx context.Context, target Target, commands []Command, timeout time.Duration) []Result {
	if len(commands) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	boundary := newBoundary()
	cmd := target.command(ctx)
	cmd.Stdin = strings.NewReader(Script(boundary, commands))
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	// Don't wait for a process that kept our pipes open after a timeout.
	cmd.WaitDelay = time.Second
	err := cmd.Run()

	results, complete := ParseOutput(boundary, commands, stdout.String())
	if !complete {
		reason := connectionError(ctx, err, stderr.String())
		for i := range results {
			if results[i].Status == Unknown && results[i].Err == "" {
				results[i].Err = reason
			}
		}
	}
	return results
}

func (t Target) command(ctx context.Context) *exec.Cmd {
	switch {
	case t.Local:
		return exec.CommandContext(ctx, "sh", "-s")
	case t.Method == "tailscale":
		return exec.CommandContext(ctx, t.Tailscale, "ssh", t.login(), "sh -s")
	default:
		return exec.CommandContext(ctx, "ssh",
			"-o", "BatchMode=yes",
			"-o", "ConnectTimeout=5",
			t.login(), "sh -s")
	}
}

func (t Target) login() string {
	if t.User == "" {
		return t.Address
	}
	return t.User + "@" + t.Address
}

func connectionError(ctx context.Context, err error, stderr string) string {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		// Tailscale SSH waits here when the policy wants a check in the
		// browser.
		return "timed out (a Tailscale SSH check in the browser waits too)"
	}
	lines := strings.Split(strings.TrimSpace(stderr), "\n")
	if last := strings.TrimSpace(lines[len(lines)-1]); last != "" {
		return last
	}
	if err != nil {
		return err.Error()
	}
	return "the session ended early"
}

func newBoundary() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return "@@fleet-" + hex.EncodeToString(b)
}

// Script is the POSIX shell script that runs each command in its own sh,
// with no stdin, and marks its output, exit code and stderr with the
// boundary.
func Script(boundary string, commands []Command) string {
	var s strings.Builder
	s.WriteString("fleet_err=$(mktemp 2>/dev/null || echo \"/tmp/fleet-$$\")\n")
	for i, c := range commands {
		fmt.Fprintf(&s, "printf '\\n%s out %d\\n'\n", boundary, i)
		fmt.Fprintf(&s, "sh -c %s </dev/null 2>\"$fleet_err\"\n", Quote(c.Run))
		fmt.Fprintf(&s, "printf '\\n%s code %d %%d\\n' \"$?\"\n", boundary, i)
		s.WriteString("cat \"$fleet_err\"\n")
	}
	fmt.Fprintf(&s, "printf '\\n%s end\\n'\n", boundary)
	s.WriteString("rm -f \"$fleet_err\"\n")
	return s.String()
}

// ParseOutput splits the script's output into results. complete is false
// when the end marker never came.
func ParseOutput(boundary string, commands []Command, output string) (results []Result, complete bool) {
	results = make([]Result, len(commands))
	for i, c := range commands {
		results[i] = Result{Name: c.Name, Status: Unknown, Code: -1}
	}
	for _, chunk := range strings.Split(output, "\n"+boundary+" ")[1:] {
		header, body, _ := strings.Cut(chunk, "\n")
		fields := strings.Fields(header)
		if len(fields) == 0 {
			continue
		}
		if fields[0] == "end" {
			complete = true
			continue
		}
		if len(fields) < 2 {
			continue
		}
		i, err := strconv.Atoi(fields[1])
		if err != nil || i < 0 || i >= len(results) {
			continue
		}
		switch fields[0] {
		case "out":
			results[i].Value = strings.TrimSpace(body)
		case "code":
			if len(fields) < 3 {
				continue
			}
			code, err := strconv.Atoi(fields[2])
			if err != nil {
				continue
			}
			results[i].Code = code
			results[i].Status = StatusOf(code)
			results[i].Stderr = strings.TrimSpace(body)
		}
	}
	return results, complete
}

// Quote makes s one word for a POSIX shell.
func Quote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// Interactive is the command line that logs in to the target with a
// terminal, for a Rex pane: running command there, or a shell when it's
// empty. command is one string, for the login shell at the other end.
func (t Target) Interactive(command string) []string {
	var argv []string
	switch {
	case t.Local:
		if command == "" {
			return nil // the pane's own shell
		}
		return []string{"sh", "-c", command}
	case t.Method == "tailscale":
		// tailscale ssh passes what follows the host on to ssh, which
		// reads options there too.
		argv = []string{t.Tailscale, "ssh", t.login()}
	default:
		argv = []string{"ssh", t.login()}
	}
	if command == "" {
		return argv
	}
	return append(argv, "-t", command)
}

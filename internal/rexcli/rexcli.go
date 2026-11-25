// Package rexcli is everything fleet does with the rex command: finding the
// Rex servers on the tailnet, and making and showing sessions and panes.
package rexcli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// State is what a machine's Rex looks like from here.
type State string

const (
	// Yes: a Rex server let us in.
	Yes State = "yes"
	// Refused: a Rex server answered but won't let us in, such as one that
	// accepts only its owner, not a tagged machine.
	Refused State = "refused"
	// No: nothing answered as a Rex server.
	No State = "no"
)

// Info is a machine's Rex server.
type Info struct {
	State State `json:"state"`
	// Server is where it let us in: empty for this machine's own.
	Server   Server    `json:"server,omitempty"`
	Sessions []Session `json:"sessions,omitempty"`
	// Detail is why the last endpoint tried didn't let us in.
	Detail string `json:"detail,omitempty"`
}

// Session is one of the server's sessions.
type Session struct {
	ID    string `json:"id"`
	Label string `json:"label,omitempty"`
}

// Server is a Rex server's endpoint, given to rex -S. Empty is this
// machine's own server.
type Server string

func (s Server) args() []string {
	if s == "" {
		return nil
	}
	return []string{"-S", string(s)}
}

// Installed reports whether the rex command is on the PATH.
func Installed() bool {
	_, err := exec.LookPath("rex")
	return err == nil
}

// Endpoints fills a peer's names into the configured templates.
func Endpoints(templates []string, host, dns string) []Server {
	replacer := strings.NewReplacer("{host}", host, "{dns}", dns)
	out := make([]Server, len(templates))
	for i, t := range templates {
		out[i] = Server(replacer.Replace(t))
	}
	return out
}

// Check tries each endpoint in turn, and returns the first that lets us in,
// or else the best answer: refused beats no. No endpoints is this machine's
// own server, which isn't started if it isn't running.
func Check(ctx context.Context, endpoints []Server, timeout time.Duration) Info {
	if len(endpoints) == 0 {
		return check(ctx, "", timeout)
	}
	best := Info{State: No}
	for _, endpoint := range endpoints {
		info := check(ctx, endpoint, timeout)
		if info.State == Yes {
			return info
		}
		if info.State == Refused && best.State != Refused {
			best = info
		} else if best.State == No && best.Detail == "" {
			best.Detail = info.Detail
		}
	}
	return best
}

func check(ctx context.Context, server Server, timeout time.Duration) Info {
	ctx, cancel := context.WithTimeout(ctx, 2*timeout+time.Second)
	defer cancel()
	out, err := rex(ctx, server, "--timeout", timeout.String(), "ls", "--json", "--short=false")
	if err == nil {
		var list struct {
			Sessions []struct {
				ID    string `json:"session_id"`
				Label string `json:"label"`
			} `json:"sessions"`
		}
		info := Info{State: Yes, Server: server}
		if json.Unmarshal(out, &list) == nil {
			for _, s := range list.Sessions {
				info.Sessions = append(info.Sessions, Session{ID: s.ID, Label: s.Label})
			}
		}
		return info
	}
	if strings.Contains(err.Error(), "server refused the connection") {
		return Info{State: Refused, Server: server, Detail: err.Error()}
	}
	line, _, _ := strings.Cut(err.Error(), "\n")
	return Info{State: No, Detail: line}
}

// NewSession makes a session on the server, running argv in its terminal,
// or a shell when argv is empty, and returns its ID and its terminal's.
func NewSession(ctx context.Context, server Server, label string, keepOpen bool, argv []string) (session, block string, err error) {
	args := []string{"new", label, "--json"}
	if keepOpen {
		args = append(args, "--keep-open")
	}
	if len(argv) > 0 {
		args = append(append(args, "--"), argv...)
	}
	out, err := rex(ctx, server, args...)
	if err != nil {
		return "", "", err
	}
	var created struct {
		SessionID      string `json:"session_id"`
		InitialWindows []struct {
			BlockIDs []string `json:"block_ids"`
		} `json:"initial_windows"`
	}
	if err := json.Unmarshal(out, &created); err != nil || created.SessionID == "" {
		return "", "", fmt.Errorf("rex new printed something unexpected: %s", out)
	}
	if len(created.InitialWindows) > 0 && len(created.InitialWindows[0].BlockIDs) > 0 {
		block = created.InitialWindows[0].BlockIDs[0]
	}
	return created.SessionID, block, nil
}

// NewWindow adds a tab to a session on this machine's server, running argv,
// and returns its terminal's ID.
func NewWindow(ctx context.Context, session, label string, argv []string) (block string, err error) {
	args := append([]string{"window", "new", "-s", session, label, "--keep-open", "--json", "--"}, argv...)
	out, err := rex(ctx, "", args...)
	if err != nil {
		return "", err
	}
	return firstBlock(out)
}

// Split puts a pane running argv below block, with pct percent of its height,
// and returns the new pane's ID.
func Split(ctx context.Context, session, block string, pct int, label string, argv []string) (string, error) {
	args := append([]string{"split", "-s", session, "-b", block,
		"--split=below", "--ratio", fmt.Sprint(pct), "--label", label,
		"--keep-open", "--focus=false", "--json", "--"}, argv...)
	out, err := rex(ctx, "", args...)
	if err != nil {
		return "", err
	}
	return firstBlock(out)
}

func firstBlock(out []byte) (string, error) {
	var created struct {
		BlockIDs []string `json:"block_ids"`
	}
	if err := json.Unmarshal(out, &created); err != nil || len(created.BlockIDs) == 0 {
		return "", fmt.Errorf("rex printed something unexpected: %s", out)
	}
	return created.BlockIDs[0], nil
}

// Select shows the session in a Rex app connected to the server: client
// names it, or empty lets Rex pick the only one.
func Select(ctx context.Context, server Server, client, session string) error {
	var args []string
	if client != "" {
		args = append(args, "-C", client)
	}
	args = append(args, "do", "session.select", "session_id="+session)
	_, err := rex(ctx, server, args...)
	return err
}

// Host is one of rex hosts.
type Host struct {
	Label    string `json:"label"`
	Endpoint string `json:"endpoint"`
}

// Hosts lists the hosts rex knows.
func Hosts(ctx context.Context) ([]Host, error) {
	out, err := rex(ctx, "", "hosts", "list", "--json")
	if err != nil {
		return nil, err
	}
	var list struct {
		Hosts []Host `json:"hosts"`
	}
	if err := json.Unmarshal(out, &list); err != nil {
		return nil, fmt.Errorf("rex hosts printed something unexpected: %s", out)
	}
	return list.Hosts, nil
}

// AddHost adds a host to rex hosts.
func AddHost(ctx context.Context, label string, server Server) error {
	_, err := rex(ctx, "", "hosts", "add", label, string(server))
	return err
}

// rex runs the rex command against the server, without starting one, and
// returns what it printed, or its error message as the error.
func rex(ctx context.Context, server Server, args ...string) ([]byte, error) {
	full := append([]string{"--autostart=false", "--color=never"}, server.args()...)
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "rex", append(full, args...)...)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = time.Second
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(stderr.String()), "Error:"))
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("%s", msg)
	}
	return stdout.Bytes(), nil
}

// RenameBlock labels a pane on this machine's server.
func RenameBlock(ctx context.Context, session, block, label string) error {
	_, err := rex(ctx, "", "block", "rename", "-s", session, block, label)
	return err
}

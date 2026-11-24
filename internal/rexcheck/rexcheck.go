// Package rexcheck finds the Rex servers on the tailnet, with the rex
// command.
package rexcheck

import (
	"bytes"
	"context"
	"encoding/json"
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
	State    State     `json:"state"`
	Endpoint string    `json:"endpoint,omitempty"`
	Sessions []Session `json:"sessions,omitempty"`
	// Detail is why the last endpoint tried didn't let us in.
	Detail string `json:"detail,omitempty"`
}

// Session is one of the server's sessions.
type Session struct {
	ID    string `json:"id"`
	Label string `json:"label,omitempty"`
}

// Installed reports whether the rex command is on the PATH.
func Installed() bool {
	_, err := exec.LookPath("rex")
	return err == nil
}

// Endpoints fills a peer's names into the configured templates.
func Endpoints(templates []string, host, dns string) []string {
	replacer := strings.NewReplacer("{host}", host, "{dns}", dns)
	out := make([]string, len(templates))
	for i, t := range templates {
		out[i] = replacer.Replace(t)
	}
	return out
}

// Local checks this machine's own server, without starting one.
func Local(ctx context.Context, timeout time.Duration) Info {
	info := check(ctx, "", timeout)
	if info.State == Yes {
		info.Endpoint = "local"
	}
	return info
}

// Check tries each endpoint in turn, and returns the first that lets us in,
// or else the best answer: refused beats no.
func Check(ctx context.Context, endpoints []string, timeout time.Duration) Info {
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

func check(ctx context.Context, endpoint string, timeout time.Duration) Info {
	ctx, cancel := context.WithTimeout(ctx, 2*timeout+time.Second)
	defer cancel()
	args := []string{"--autostart=false", "--color=never", "--timeout", timeout.String()}
	if endpoint != "" {
		args = append(args, "-S", endpoint)
	}
	args = append(args, "ls", "--json", "--short=false")
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "rex", args...)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	if err == nil {
		var list struct {
			Sessions []struct {
				ID    string `json:"session_id"`
				Label string `json:"label"`
			} `json:"sessions"`
		}
		info := Info{State: Yes, Endpoint: endpoint}
		if json.Unmarshal(stdout.Bytes(), &list) == nil {
			for _, s := range list.Sessions {
				info.Sessions = append(info.Sessions, Session{ID: s.ID, Label: s.Label})
			}
		}
		return info
	}
	detail := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(stderr.String()), "Error:"))
	if detail == "" {
		detail = err.Error()
	}
	if strings.Contains(detail, "server refused the connection") {
		return Info{State: Refused, Endpoint: endpoint, Detail: detail}
	}
	return Info{State: No, Detail: firstLine(detail)}
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

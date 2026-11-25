package remote

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestRunLocal(t *testing.T) {
	commands := []Command{
		{Name: "ok", Run: "echo hello"},
		{Name: "warn", Run: "echo 3; exit 1"},
		{Name: "error", Run: "echo broken >&2; exit 7"},
		// Reading stdin mustn't swallow the rest of the script.
		{Name: "stdin", Run: "cat; echo after"},
		{Name: "quotes", Run: `printf '%s' "it's"`},
		{Name: "multiline", Run: "printf 'a\\nb\\n\\n'"},
		{Name: "missing", Run: "no-such-command-for-fleet"},
	}
	results := Run(context.Background(), Target{Local: true}, commands, 10*time.Second)

	want := []struct {
		value  string
		status Status
		code   int
		stderr bool
	}{
		{"hello", OK, 0, false},
		{"3", Warn, 1, false},
		{"", Error, 7, true},
		{"after", OK, 0, false},
		{"it's", OK, 0, false},
		{"a\nb", OK, 0, false},
		{"", Error, 127, true},
	}
	if len(results) != len(want) {
		t.Fatalf("got %d results, want %d", len(results), len(want))
	}
	for i, w := range want {
		r := results[i]
		if r.Name != commands[i].Name || r.Value != w.value || r.Status != w.status || r.Code != w.code || (r.Stderr != "") != w.stderr {
			t.Errorf("%s: got %+v, want %+v", commands[i].Name, r, w)
		}
	}
}

func TestRunTimeout(t *testing.T) {
	results := Run(context.Background(), Target{Local: true}, []Command{
		{Name: "fast", Run: "echo done"},
		{Name: "slow", Run: "sleep 5"},
	}, 500*time.Millisecond)
	if results[0].Status != OK || results[0].Value != "done" {
		t.Errorf("the probe that finished: got %+v", results[0])
	}
	if results[1].Status != Unknown || results[1].Err == "" {
		t.Errorf("the probe that didn't: got %+v", results[1])
	}
}

func TestParseOutputIgnoresBanner(t *testing.T) {
	b := "@@fleet-x"
	out := "Welcome!\n" +
		"\n" + b + " out 0\nvalue\n" +
		"\n" + b + " code 0 0\n" +
		"\n" + b + " end\n"
	results, complete := ParseOutput(b, []Command{{Name: "p"}}, out)
	if !complete || results[0].Value != "value" || results[0].Status != OK {
		t.Errorf("got %+v, complete %v", results, complete)
	}
}

func TestParseOutputIncomplete(t *testing.T) {
	b := "@@fleet-x"
	out := "\n" + b + " out 0\npartial"
	results, complete := ParseOutput(b, []Command{{Name: "p"}}, out)
	if complete || results[0].Status != Unknown {
		t.Errorf("got %+v, complete %v", results, complete)
	}
}

func TestStatusOf(t *testing.T) {
	for code, want := range map[int]Status{0: OK, 1: Warn, 2: Error, 255: Error} {
		if got := StatusOf(code); got != want {
			t.Errorf("StatusOf(%d) = %s, want %s", code, got, want)
		}
	}
}

func TestInteractive(t *testing.T) {
	ts := Target{Method: "tailscale", Tailscale: "tailscale", Address: "homelab.example.ts.net", User: "me"}
	ssh := Target{Method: "openssh", Address: "pve.example.ts.net"}
	cases := []struct {
		target  Target
		command string
		want    string
	}{
		{ts, "", "tailscale ssh me@homelab.example.ts.net"},
		{ts, "uptime", "tailscale ssh me@homelab.example.ts.net -t uptime"},
		{ssh, "", "ssh pve.example.ts.net"},
		{ssh, "uptime", "ssh pve.example.ts.net -t uptime"},
		{Target{Local: true}, "uptime", "sh -c uptime"},
		{Target{Local: true}, "", ""},
	}
	for _, c := range cases {
		if got := strings.Join(c.target.Interactive(c.command), " "); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
}

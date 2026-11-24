package config

import (
	"strings"
	"testing"
	"time"
)

func TestParseFull(t *testing.T) {
	c, err := Parse(`
exclude = ["*-rex"]

[scope]
tag = "tag:fleet"

[ssh]
method = "openssh"
user = "me"
timeout = "30s"

[rex]
endpoints = ["http://{dns}:7298", "{dns}"]

[nix]
flake = "~/dotfiles"
fetch = false
hosts = { laptop = "macbook" }

[[probe]]
name = "failed"
run = "systemctl --failed"
match = { os = ["linux"], host = "home*" }
`)
	if err != nil {
		t.Fatal(err)
	}
	if c.SSH.Method != "openssh" || c.SSH.User != "me" || c.SSH.Timeout.Duration != 30*time.Second {
		t.Errorf("ssh: %+v", c.SSH)
	}
	if c.Nix.Ref != "origin/main" || *c.Nix.Fetch || c.Nix.Hosts["laptop"] != "macbook" {
		t.Errorf("nix: %+v", c.Nix)
	}
	if strings.HasPrefix(c.Nix.Flake, "~") {
		t.Errorf("flake %q still starts with ~", c.Nix.Flake)
	}
	if len(c.Probes) != 1 || c.Probes[0].Match.OS[0] != "linux" || c.Probes[0].Match.Host[0] != "home*" {
		t.Errorf("probes: %+v", c.Probes)
	}
	if !c.Excluded("MacBook-Rex") || c.Excluded("macbook") {
		t.Error("exclude doesn't match as it should")
	}
}

func TestDefaults(t *testing.T) {
	c, err := Parse("")
	if err != nil {
		t.Fatal(err)
	}
	if c.Tailscale != "tailscale" || c.SSH.Method != "auto" || c.Nix != nil || len(c.Rex.Endpoints) != 1 {
		t.Errorf("defaults: %+v", c)
	}
	if !c.Scope.Empty() || !c.Scope.Matches(Machine{Host: "anything"}) {
		t.Error("an empty scope should match everything")
	}
}

func TestErrors(t *testing.T) {
	for name, text := range map[string]string{
		"bad method":     `ssh = { method = "telnet" }`,
		"unknown key":    `colour = "red"`,
		"no flake":       "[nix]\nref = \"main\"",
		"duplicate":      "[[probe]]\nname = \"a\"\nrun = \"x\"\n[[probe]]\nname = \"a\"\nrun = \"y\"",
		"built-in name":  "[nix]\nflake = \"/f\"\n[[probe]]\nname = \"revision\"\nrun = \"x\"",
		"probe, no run":  "[[probe]]\nname = \"a\"",
		"tag not string": `scope = { tag = 3 }`,
	} {
		if _, err := Parse(text); err == nil {
			t.Errorf("%s: parsed without an error", name)
		}
	}
}

func TestMatch(t *testing.T) {
	m := Match{Tag: StringList{"tag:fleet"}, OS: StringList{"linux", "macOS"}}
	cases := []struct {
		machine Machine
		want    bool
	}{
		{Machine{Host: "homelab", OS: "linux", Tags: []string{"tag:fleet"}}, true},
		{Machine{Host: "macbook", OS: "MACOS", Tags: []string{"tag:ci", "tag:fleet"}}, true},
		{Machine{Host: "pve", OS: "linux"}, false},
		{Machine{Host: "phone", OS: "iOS", Tags: []string{"tag:fleet"}}, false},
	}
	for _, c := range cases {
		if got := m.Matches(c.machine); got != c.want {
			t.Errorf("%s: got %v, want %v", c.machine.Host, got, c.want)
		}
	}
}

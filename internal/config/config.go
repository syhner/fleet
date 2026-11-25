// Package config reads fleet's configuration file. Every section is optional:
// with no file at all, fleet shows every peer on the tailnet, with what
// Tailscale and Rex know about it.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// Config is the whole configuration file.
type Config struct {
	// Scope picks the machines you manage: they're listed first, get the
	// Nix checks, and are what fleet run runs on. Empty, it's every peer.
	Scope Match `toml:"scope"`

	// Exclude hides peers whose hostname matches one of these globs, such as
	// "*-rex" for nodes that belong to another machine.
	Exclude []string `toml:"exclude"`

	// Tailscale is the tailscale command to run.
	Tailscale string `toml:"tailscale"`

	SSH      SSH       `toml:"ssh"`
	Rex      Rex       `toml:"rex"`
	Nix      *Nix      `toml:"nix"`
	Commands []Command `toml:"command"`
}

// SSH says how fleet logs in to a machine: for the Nix checks, fleet run,
// and fleet open on a machine without Rex.
type SSH struct {
	// Method is auto (Tailscale SSH where the peer serves it, OpenSSH
	// otherwise), tailscale, or openssh.
	Method string `toml:"method"`
	// User to log in as. Empty, it's the current user.
	User string `toml:"user"`
	// Timeout for each machine's Nix checks.
	Timeout Duration `toml:"timeout"`
}

// Rex says where to look for Rex servers on the tailnet.
type Rex struct {
	// Enable is on by default when the rex command is installed.
	Enable *bool `toml:"enable"`
	// Endpoints are tried in order for each peer. {dns} is the peer's
	// MagicDNS name and {host} its hostname. A bare {dns} lets Rex try its
	// own defaults.
	Endpoints []string `toml:"endpoints"`
	Timeout   Duration `toml:"timeout"`
}

// Nix turns on the checks for machines built from a flake.
type Nix struct {
	// Flake is the flake's checkout, a git repository. ~ is your home.
	Flake string `toml:"flake"`
	// Ref is what a machine's revision is compared with, e.g. origin/main.
	Ref string `toml:"ref"`
	// Fetch the ref's remote before comparing. On by default.
	Fetch *bool `toml:"fetch"`
	// Hosts maps a tailnet hostname to its configuration's name, where they
	// differ.
	Hosts map[string]string `toml:"hosts"`
}

// Command is a shell command, named for fleet run, which runs it on each
// matching machine in a Rex pane of its own.
type Command struct {
	Name  string `toml:"name"`
	Run   string `toml:"run"`
	Match Match  `toml:"match"`
}

// Match selects machines. Every field given must match, and a field matches
// if any of its values does.
type Match struct {
	Tag  StringList `toml:"tag"`
	OS   StringList `toml:"os"`
	Host StringList `toml:"host"`
}

// StringList is a string or a list of them.
type StringList []string

func (l *StringList) UnmarshalTOML(v any) error {
	switch v := v.(type) {
	case string:
		*l = []string{v}
	case []any:
		for _, item := range v {
			s, ok := item.(string)
			if !ok {
				return fmt.Errorf("expected a string, got %T", item)
			}
			*l = append(*l, s)
		}
	default:
		return fmt.Errorf("expected a string or a list of strings, got %T", v)
	}
	return nil
}

// Duration is a time.Duration written like "10s".
type Duration struct{ time.Duration }

func (d *Duration) UnmarshalText(text []byte) error {
	parsed, err := time.ParseDuration(string(text))
	d.Duration = parsed
	return err
}

// Machine is what a Match looks at.
type Machine struct {
	Host string
	OS   string
	Tags []string
}

// Empty reports whether the match has no fields, so matches everything.
func (m Match) Empty() bool {
	return len(m.Tag) == 0 && len(m.OS) == 0 && len(m.Host) == 0
}

// Matches reports whether the machine is selected.
func (m Match) Matches(machine Machine) bool {
	if len(m.Tag) > 0 && !anyOf(m.Tag, func(tag string) bool {
		for _, t := range machine.Tags {
			if t == tag {
				return true
			}
		}
		return false
	}) {
		return false
	}
	if len(m.OS) > 0 && !anyOf(m.OS, func(os string) bool { return strings.EqualFold(os, machine.OS) }) {
		return false
	}
	if len(m.Host) > 0 && !anyOf(m.Host, func(pattern string) bool { return Glob(pattern, machine.Host) }) {
		return false
	}
	return true
}

// Excluded reports whether a hostname is hidden.
func (c *Config) Excluded(host string) bool {
	return anyOf(c.Exclude, func(pattern string) bool { return Glob(pattern, host) })
}

// Glob matches a hostname, ignoring case.
func Glob(pattern, name string) bool {
	ok, err := path.Match(strings.ToLower(pattern), strings.ToLower(name))
	return err == nil && ok
}

func anyOf(values []string, f func(string) bool) bool {
	for _, v := range values {
		if f(v) {
			return true
		}
	}
	return false
}

// DefaultPath is $XDG_CONFIG_HOME/fleet/config.toml, or
// ~/.config/fleet/config.toml, on every platform.
func DefaultPath() string {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "fleet", "config.toml")
}

// Load reads the file at path. A missing file at the default path is an
// empty configuration; one given explicitly must exist.
func Load(path string, explicit bool) (*Config, error) {
	c := &Config{}
	meta, err := toml.DecodeFile(path, c)
	if errors.Is(err, fs.ErrNotExist) && !explicit {
		c = &Config{}
	} else if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	} else if undecoded := meta.Undecoded(); len(undecoded) > 0 {
		return nil, fmt.Errorf("%s: unknown setting %s", path, undecoded[0])
	}
	return c, c.finish()
}

// Parse reads a configuration from TOML text, for tests.
func Parse(text string) (*Config, error) {
	c := &Config{}
	meta, err := toml.Decode(text, c)
	if err != nil {
		return nil, err
	}
	if undecoded := meta.Undecoded(); len(undecoded) > 0 {
		return nil, fmt.Errorf("unknown setting %s", undecoded[0])
	}
	return c, c.finish()
}

// finish checks the configuration and fills in defaults.
func (c *Config) finish() error {
	if c.Tailscale == "" {
		c.Tailscale = "tailscale"
	}
	switch c.SSH.Method {
	case "":
		c.SSH.Method = "auto"
	case "auto", "tailscale", "openssh":
	default:
		return fmt.Errorf("ssh.method is %q; it can be auto, tailscale, or openssh", c.SSH.Method)
	}
	if c.SSH.Timeout.Duration == 0 {
		c.SSH.Timeout.Duration = 15 * time.Second
	}
	if len(c.Rex.Endpoints) == 0 {
		c.Rex.Endpoints = []string{"{dns}"}
	}
	if c.Rex.Timeout.Duration == 0 {
		c.Rex.Timeout.Duration = 4 * time.Second
	}
	if c.Nix != nil {
		if c.Nix.Flake == "" {
			return errors.New("nix.flake is required in the [nix] section")
		}
		c.Nix.Flake = expandHome(c.Nix.Flake)
		if c.Nix.Ref == "" {
			c.Nix.Ref = "origin/main"
		}
		if c.Nix.Fetch == nil {
			yes := true
			c.Nix.Fetch = &yes
		}
	}
	seen := map[string]bool{}
	for i, cmd := range c.Commands {
		if cmd.Name == "" || cmd.Run == "" {
			return fmt.Errorf("command %d needs a name and a run command", i+1)
		}
		if seen[cmd.Name] {
			return fmt.Errorf("command name %q is used twice", cmd.Name)
		}
		seen[cmd.Name] = true
	}
	return nil
}

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, _ := os.UserHomeDir()
		return filepath.Join(home, strings.TrimPrefix(p, "~"))
	}
	return p
}

// Command returns the named command.
func (c *Config) Command(name string) (Command, bool) {
	for _, cmd := range c.Commands {
		if cmd.Name == name {
			return cmd, true
		}
	}
	return Command{}, false
}

// Login is the user fleet logs in to other machines as.
func (s SSH) Login() string {
	if s.User != "" {
		return s.User
	}
	if u, err := user.Current(); err == nil {
		return u.Username
	}
	return ""
}

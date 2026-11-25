// Package tailnet reads the tailnet's peers from `tailscale status --json`.
package tailnet

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// Peer is a device on the tailnet, this one included.
type Peer struct {
	Host           string     `json:"host"`
	DNSName        string     `json:"dns_name"`
	OS             string     `json:"os"`
	IPs            []string   `json:"ips"`
	Tags           []string   `json:"tags,omitempty"`
	Owner          string     `json:"owner,omitempty"`
	Online         bool       `json:"online"`
	LastSeen       *time.Time `json:"last_seen,omitempty"`
	Self           bool       `json:"self,omitempty"`
	TailscaleSSH   bool       `json:"tailscale_ssh"`
	ExitNodeOption bool       `json:"exit_node_option,omitempty"`
	KeyExpiry      *time.Time `json:"key_expiry,omitempty"`
	// Connection is "direct <address>", "relay <DERP region>", or empty when
	// there's no current path (or it's this machine).
	Connection string `json:"connection,omitempty"`
}

// Status is the tailnet as this machine sees it.
type Status struct {
	Self  Peer
	Peers []Peer
	// Suffix is the MagicDNS suffix, such as example.ts.net.
	Suffix string
}

type rawStatus struct {
	BackendState   string
	MagicDNSSuffix string
	Self           *rawPeer
	Peer           map[string]*rawPeer
	User           map[string]struct{ LoginName string }
}

type rawPeer struct {
	HostName       string
	DNSName        string
	OS             string
	UserID         int64
	TailscaleIPs   []string
	Tags           []string
	CurAddr        string
	Relay          string
	LastSeen       time.Time
	Online         bool
	ExitNodeOption bool
	SSHHostKeys    []string `json:"sshHostKeys"`
	KeyExpiry      *time.Time
}

// Read runs the tailscale command and parses what it prints.
func Read(ctx context.Context, command string) (*Status, error) {
	command = FindCommand(command)
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, command, "status", "--json")
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, fmt.Errorf("can't find the tailscale command (set tailscale in the config to its path)")
		}
		return nil, fmt.Errorf("tailscale status: %v: %s", err, strings.TrimSpace(stderr.String()))
	}
	return Parse(stdout.Bytes())
}

// FindCommand falls back to the CLI inside the macOS app when tailscale
// isn't on the PATH.
func FindCommand(command string) string {
	if command != "tailscale" {
		return command
	}
	if _, err := exec.LookPath(command); err == nil || runtime.GOOS != "darwin" {
		return command
	}
	app := "/Applications/Tailscale.app/Contents/MacOS/Tailscale"
	if _, err := os.Stat(app); err == nil {
		return app
	}
	return command
}

// Parse reads the JSON that `tailscale status --json` prints.
func Parse(data []byte) (*Status, error) {
	var raw rawStatus
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("parsing tailscale status: %w", err)
	}
	if raw.BackendState != "Running" {
		return nil, fmt.Errorf("tailscale isn't connected (it's %s)", raw.BackendState)
	}
	if raw.Self == nil {
		return nil, errors.New("tailscale status has no Self")
	}
	owner := func(id int64) string {
		return raw.User[fmt.Sprint(id)].LoginName
	}
	status := &Status{Suffix: raw.MagicDNSSuffix}
	status.Self = convert(raw.Self, owner)
	status.Self.Self = true
	status.Self.Online = true
	status.Self.LastSeen = nil
	status.Self.Connection = ""
	for _, p := range raw.Peer {
		status.Peers = append(status.Peers, convert(p, owner))
	}
	return status, nil
}

func convert(p *rawPeer, owner func(int64) string) Peer {
	peer := Peer{
		Host:           p.HostName,
		DNSName:        strings.TrimSuffix(p.DNSName, "."),
		OS:             p.OS,
		IPs:            p.TailscaleIPs,
		Tags:           p.Tags,
		Online:         p.Online,
		ExitNodeOption: p.ExitNodeOption,
		TailscaleSSH:   len(p.SSHHostKeys) > 0,
		KeyExpiry:      p.KeyExpiry,
	}
	// A tagged device belongs to its tags, not to a person.
	if len(p.Tags) == 0 {
		peer.Owner = owner(p.UserID)
	}
	if !p.LastSeen.IsZero() {
		seen := p.LastSeen
		peer.LastSeen = &seen
	}
	if p.Online {
		switch {
		case p.CurAddr != "":
			peer.Connection = "direct " + p.CurAddr
		case p.Relay != "":
			peer.Connection = "relay " + p.Relay
		}
	}
	// The DNS name's first label is what the tailnet calls it, which can
	// differ from the device's own hostname when two share one.
	if name, _, ok := strings.Cut(peer.DNSName, "."); ok && name != "" {
		peer.Host = name
	}
	return peer
}

// All is this machine followed by its peers.
func (s *Status) All() []Peer {
	return append([]Peer{s.Self}, s.Peers...)
}

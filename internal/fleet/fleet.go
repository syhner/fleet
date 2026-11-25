// Package fleet gathers what's known about each machine: the tailnet's view
// of it, its Rex server, and its Nix revision.
package fleet

import (
	"context"
	"fmt"
	"sort"
	"sync"

	"github.com/syhner/fleet/internal/config"
	"github.com/syhner/fleet/internal/nixcheck"
	"github.com/syhner/fleet/internal/remote"
	"github.com/syhner/fleet/internal/rexcli"
	"github.com/syhner/fleet/internal/tailnet"
)

// Machine is one row of the fleet.
type Machine struct {
	Name string `json:"name"`
	// Peer is nil for a configuration that isn't on the tailnet.
	Peer *tailnet.Peer `json:"tailnet,omitempty"`
	// Managed machines match the scope, or are built from the flake.
	Managed bool `json:"managed"`
	// Configuration is the flake configuration the machine is built from.
	Configuration string `json:"configuration,omitempty"`
	// Checks are the Nix checks' results.
	Checks []remote.Result `json:"checks,omitempty"`
	Nix    *nixcheck.Info  `json:"nix,omitempty"`
	Rex    *rexcli.Info    `json:"rex,omitempty"`

	// listed is set once the flake's configurations were matched, so a
	// machine without one isn't built from the flake.
	listed bool
}

// Report is the whole fleet.
type Report struct {
	Machines []*Machine `json:"machines"`
	// Nix and Rex say which were looked at.
	Nix      bool     `json:"nix"`
	Rex      bool     `json:"rex"`
	Warnings []string `json:"warnings,omitempty"`

	mu sync.Mutex
}

// Options say what to gather.
type Options struct {
	// Only gathers just this machine, by name.
	Only string
	// Checks runs the Nix checks, when the config has [nix].
	Checks bool
	// NoFetch skips fetching the flake's ref before the checks.
	NoFetch bool
	// Rex looks for each machine's Rex server.
	Rex bool
}

// Gather builds the report.
func Gather(ctx context.Context, cfg *config.Config, opts Options) (*Report, error) {
	status, err := tailnet.Read(ctx, cfg.Tailscale)
	if err != nil {
		return nil, err
	}
	report := &Report{
		Nix: opts.Checks && cfg.Nix != nil,
		Rex: opts.Rex && rexEnabled(cfg),
	}

	for _, peer := range status.All() {
		if cfg.Excluded(peer.Host) {
			continue
		}
		peer := peer
		report.Machines = append(report.Machines, &Machine{
			Name:    peer.Host,
			Peer:    &peer,
			Managed: cfg.Scope.Matches(machineOf(&peer)),
		})
	}

	var repo nixcheck.Repo
	var wg sync.WaitGroup
	if cfg.Nix != nil {
		repo = nixcheck.Repo{Dir: cfg.Nix.Flake, Ref: cfg.Nix.Ref}
		names, err := nixcheck.Configurations(ctx, cfg.Nix.Flake)
		if err != nil {
			report.Warn("couldn't list the flake's configurations, so only the scope says which machines are managed: %v", err)
		} else {
			report.addConfigurations(cfg, names)
		}
		if report.Nix && *cfg.Nix.Fetch && !opts.NoFetch {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := repo.Fetch(ctx); err != nil {
					report.Warn("couldn't fetch, so comparing with %s as last fetched: %v", cfg.Nix.Ref, err)
				}
			}()
		}
	}

	if opts.Only != "" {
		report.Machines = filter(report.Machines, func(m *Machine) bool { return m.Name == opts.Only })
		if len(report.Machines) == 0 {
			return nil, fmt.Errorf("no machine called %s on the tailnet or in the flake", opts.Only)
		}
	}

	// Every machine at once, a few at a time.
	limit := make(chan struct{}, 16)
	for _, m := range report.Machines {
		if m.Peer == nil {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			limit <- struct{}{}
			defer func() { <-limit }()
			var inner sync.WaitGroup
			if report.Rex {
				inner.Add(1)
				go func() {
					defer inner.Done()
					m.checkRex(ctx, cfg)
				}()
			}
			if report.Nix {
				m.runChecks(ctx, cfg)
			}
			inner.Wait()
		}()
	}
	wg.Wait()

	if report.Nix {
		for _, m := range report.Machines {
			if r, ok := m.Check(nixcheck.Revision.Name); ok && r.Status == remote.OK {
				info := repo.Compare(ctx, r.Value)
				if rb, ok := m.Check(nixcheck.Reboot.Name); ok && rb.Status != remote.Unknown {
					info.Reboot = rb.Value
				}
				m.Nix = &info
			}
		}
	}

	report.sort()
	return report, nil
}

func (m *Machine) checkRex(ctx context.Context, cfg *config.Config) {
	var info rexcli.Info
	switch {
	case m.Peer.Self:
		info = rexcli.Check(ctx, nil, cfg.Rex.Timeout.Duration)
	case !m.Peer.Online:
		return
	default:
		info = rexcli.Check(ctx, rexcli.Endpoints(cfg.Rex.Endpoints, m.Peer.Host, m.Peer.DNSName), cfg.Rex.Timeout.Duration)
	}
	m.Rex = &info
}

// runChecks runs the Nix checks on a managed machine built from the flake.
func (m *Machine) runChecks(ctx context.Context, cfg *config.Config) {
	if !m.Managed || (m.listed && m.Configuration == "") {
		return
	}
	checks := []remote.Command{nixcheck.Revision, nixcheck.Reboot}
	if !m.Peer.Online {
		for _, c := range checks {
			m.Checks = append(m.Checks, remote.Result{Name: c.Name, Status: remote.Unknown, Code: -1, Err: "offline"})
		}
		return
	}
	m.Checks = remote.Run(ctx, m.Target(cfg), checks, cfg.SSH.Timeout.Duration)
}

// Target is how fleet logs in to the machine.
func (m *Machine) Target(cfg *config.Config) remote.Target {
	target := remote.Target{
		Local:     m.Peer.Self,
		Method:    cfg.SSH.Method,
		Address:   m.Peer.DNSName,
		User:      cfg.SSH.Login(),
		Tailscale: tailnet.FindCommand(cfg.Tailscale),
	}
	if target.Method == "auto" {
		target.Method = "openssh"
		if m.Peer.TailscaleSSH {
			target.Method = "tailscale"
		}
	}
	return target
}

// Select picks the managed machines on the tailnet whose names match one of
// the globs, if any are given, and that every match selects. It splits them
// into those online and those not.
func (r *Report) Select(globs []string, matches ...config.Match) (online, offline []*Machine) {
machines:
	for _, m := range r.Machines {
		if !m.Managed || m.Peer == nil {
			continue
		}
		for _, match := range matches {
			if !match.Matches(machineOf(m.Peer)) {
				continue machines
			}
		}
		if len(globs) > 0 && !anyGlob(globs, m.Name) {
			continue
		}
		if m.Peer.Online {
			online = append(online, m)
		} else {
			offline = append(offline, m)
		}
	}
	return online, offline
}

// addConfigurations matches the flake's configurations with the tailnet's
// machines, and adds a row for each that isn't on it.
func (r *Report) addConfigurations(cfg *config.Config, names []string) {
	byName := map[string]*Machine{}
	for _, m := range r.Machines {
		m.listed = true
		name := m.Name
		if alias, ok := cfg.Nix.Hosts[name]; ok {
			name = alias
		}
		byName[name] = m
	}
	for _, name := range names {
		if m, ok := byName[name]; ok {
			m.Configuration = name
			// Built from the flake, so it's managed whatever its tags.
			m.Managed = true
			continue
		}
		if cfg.Excluded(name) {
			continue
		}
		r.Machines = append(r.Machines, &Machine{Name: name, Managed: true, Configuration: name, listed: true})
	}
}

// Warn records a problem that didn't stop the report.
func (r *Report) Warn(format string, args ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Warnings = append(r.Warnings, fmt.Sprintf(format, args...))
}

// sort lists managed machines first, those on the tailnet before those that
// aren't, then by name.
func (r *Report) sort() {
	rank := func(m *Machine) int {
		switch {
		case m.Managed && m.Peer != nil:
			return 0
		case m.Managed:
			return 1
		default:
			return 2
		}
	}
	sort.SliceStable(r.Machines, func(i, j int) bool {
		a, b := r.Machines[i], r.Machines[j]
		if rank(a) != rank(b) {
			return rank(a) < rank(b)
		}
		return a.Name < b.Name
	})
}

// Check returns the machine's result for a Nix check, if it ran.
func (m *Machine) Check(name string) (remote.Result, bool) {
	for _, r := range m.Checks {
		if r.Name == name {
			return r, true
		}
	}
	return remote.Result{}, false
}

func machineOf(peer *tailnet.Peer) config.Machine {
	return config.Machine{Host: peer.Host, OS: peer.OS, Tags: peer.Tags}
}

func anyGlob(globs []string, name string) bool {
	for _, g := range globs {
		if config.Glob(g, name) {
			return true
		}
	}
	return false
}

func rexEnabled(cfg *config.Config) bool {
	if cfg.Rex.Enable != nil && !*cfg.Rex.Enable {
		return false
	}
	return rexcli.Installed()
}

func filter(machines []*Machine, keep func(*Machine) bool) []*Machine {
	var out []*Machine
	for _, m := range machines {
		if keep(m) {
			out = append(out, m)
		}
	}
	return out
}

// Package fleet gathers what's known about each machine: the tailnet's view
// of it, its probes, its Nix revision and its Rex server.
package fleet

import (
	"context"
	"fmt"
	"os/user"
	"sort"
	"sync"

	"github.com/syhner/fleet/internal/config"
	"github.com/syhner/fleet/internal/nixcheck"
	"github.com/syhner/fleet/internal/remote"
	"github.com/syhner/fleet/internal/rexcheck"
	"github.com/syhner/fleet/internal/tailnet"
)

// Machine is one row of the fleet.
type Machine struct {
	Name string `json:"name"`
	// Peer is nil for a configuration that isn't on the tailnet.
	Peer *tailnet.Peer `json:"tailnet,omitempty"`
	// Managed machines match the scope: they're listed first and probed.
	Managed bool `json:"managed"`
	// Configuration is the flake configuration the machine is built from.
	Configuration string          `json:"configuration,omitempty"`
	Probes        []remote.Result `json:"probes,omitempty"`
	Nix           *nixcheck.Info  `json:"nix,omitempty"`
	Rex           *rexcheck.Info  `json:"rex,omitempty"`

	// listed is set once the flake's configurations were matched, so a
	// machine without one isn't built from the flake.
	listed bool
}

// Report is the whole fleet.
type Report struct {
	Machines []*Machine `json:"machines"`
	// Columns are the probes' names, the built-in ones first, as the
	// table shows them.
	Columns  []string `json:"columns"`
	Nix      bool     `json:"nix"`
	Rex      bool     `json:"rex"`
	Warnings []string `json:"warnings,omitempty"`

	mu sync.Mutex
}

// Options narrow what's gathered.
type Options struct {
	// Only gathers just this machine, by name.
	Only string
	// NoFetch skips fetching the flake's ref.
	NoFetch bool
}

// Gather builds the report.
func Gather(ctx context.Context, cfg *config.Config, opts Options) (*Report, error) {
	status, err := tailnet.Read(ctx, cfg.Tailscale)
	if err != nil {
		return nil, err
	}
	report := &Report{Nix: cfg.Nix != nil, Rex: rexEnabled(cfg)}

	for _, peer := range status.All() {
		if cfg.Excluded(peer.Host) {
			continue
		}
		peer := peer
		report.Machines = append(report.Machines, &Machine{
			Name:    peer.Host,
			Peer:    &peer,
			Managed: cfg.Scope.Matches(config.Machine{Host: peer.Host, OS: peer.OS, Tags: peer.Tags}),
		})
	}

	var commands []probeCommand
	if cfg.Nix != nil {
		commands = append(commands,
			probeCommand{Command: nixcheck.Revision, nix: true},
			probeCommand{Command: nixcheck.Reboot, nix: true})
	}
	for _, p := range cfg.Probes {
		commands = append(commands, probeCommand{Command: remote.Command{Name: p.Name, Run: p.Run}, match: p.Match})
	}
	for _, c := range commands {
		report.Columns = append(report.Columns, c.Name)
	}

	var repo nixcheck.Repo
	var wg sync.WaitGroup
	if cfg.Nix != nil {
		repo = nixcheck.Repo{Dir: cfg.Nix.Flake, Ref: cfg.Nix.Ref}
		names, err := nixcheck.Configurations(ctx, cfg.Nix.Flake)
		if err != nil {
			report.Warn("couldn't list the flake's configurations, so every managed machine gets the Nix checks: %v", err)
		} else {
			report.addConfigurations(cfg, names)
		}
		if *cfg.Nix.Fetch && !opts.NoFetch {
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
			return nil, fmt.Errorf("no machine called %s (excluded ones included)", opts.Only)
		}
	}

	login := cfg.SSH.User
	if login == "" {
		if u, err := user.Current(); err == nil {
			login = u.Username
		}
	}

	// Each machine's probes and Rex at once, a few machines at a time.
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
			gatherMachine(ctx, cfg, m, commands, status.Self.Host, login, report.Rex)
		}()
	}
	wg.Wait()

	if cfg.Nix != nil {
		for _, m := range report.Machines {
			for _, r := range m.Probes {
				if r.Name == nixcheck.Revision.Name && r.Status == remote.OK {
					info := repo.Compare(ctx, r.Value)
					m.Nix = &info
				}
			}
			if m.Nix != nil {
				for _, r := range m.Probes {
					if r.Name == nixcheck.Reboot.Name && r.Status != remote.Unknown {
						m.Nix.Reboot = r.Value
					}
				}
			}
		}
	}

	report.sort()
	return report, nil
}

type probeCommand struct {
	remote.Command
	match config.Match
	nix   bool
}

func gatherMachine(ctx context.Context, cfg *config.Config, m *Machine, commands []probeCommand, self, login string, rex bool) {
	peer := m.Peer
	var wg sync.WaitGroup
	if rex {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var info rexcheck.Info
			switch {
			case peer.Self:
				info = rexcheck.Local(ctx, cfg.Rex.Timeout.Duration)
			case !peer.Online:
				return
			default:
				info = rexcheck.Check(ctx, rexcheck.Endpoints(cfg.Rex.Endpoints, peer.Host, peer.DNSName), cfg.Rex.Timeout.Duration)
			}
			m.Rex = &info
		}()
	}
	defer wg.Wait()

	if !m.Managed {
		return
	}
	var run []remote.Command
	for _, c := range commands {
		if c.nix && m.Configuration == "" && m.listed {
			continue
		}
		if !c.match.Matches(config.Machine{Host: peer.Host, OS: peer.OS, Tags: peer.Tags}) {
			continue
		}
		run = append(run, c.Command)
	}
	if len(run) == 0 {
		return
	}
	if !peer.Online {
		for _, c := range run {
			m.Probes = append(m.Probes, remote.Result{Name: c.Name, Status: remote.Unknown, Code: -1, Err: "offline"})
		}
		return
	}
	target := remote.Target{
		Local:     peer.Self,
		Method:    cfg.SSH.Method,
		Address:   peer.DNSName,
		User:      login,
		Tailscale: cfg.Tailscale,
	}
	if target.Method == "auto" {
		target.Method = "openssh"
		if peer.TailscaleSSH {
			target.Method = "tailscale"
		}
	}
	m.Probes = remote.Run(ctx, target, run, cfg.SSH.Timeout.Duration)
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
		r.Machines = append(r.Machines, &Machine{Name: name, Managed: true, Configuration: name})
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

// Scoped reports whether some machines aren't managed, so the listing has
// two groups.
func (r *Report) Scoped() bool {
	for _, m := range r.Machines {
		if !m.Managed {
			return true
		}
	}
	return false
}

// Probe returns the machine's result for a probe, if it ran.
func (m *Machine) Probe(name string) (remote.Result, bool) {
	for _, r := range m.Probes {
		if r.Name == name {
			return r, true
		}
	}
	return remote.Result{}, false
}

func rexEnabled(cfg *config.Config) bool {
	if cfg.Rex.Enable != nil {
		return *cfg.Rex.Enable && rexcheck.Installed()
	}
	return rexcheck.Installed()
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

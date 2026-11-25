package main

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/syhner/fleet/internal/fleet"
	"github.com/syhner/fleet/internal/rexcli"
)

// sessionRow is one Rex session and where it is.
type sessionRow struct {
	Host   string        `json:"host"`
	Server rexcli.Server `json:"server,omitempty"`
	ID     string        `json:"id"`
	Label  string        `json:"label,omitempty"`
}

// allSessions finds every machine's Rex server, and lists their sessions.
// only narrows it to one machine, when it isn't empty.
func (c *cli) allSessions(ctx context.Context, only string) ([]sessionRow, *fleet.Report, error) {
	if !rexcli.Installed() {
		return nil, nil, errors.New("this needs the rex command")
	}
	report, err := fleet.Gather(ctx, c.cfg, fleet.Options{Only: only, Rex: true})
	if err != nil {
		return nil, nil, err
	}
	var rows []sessionRow
	for _, m := range report.Machines {
		if m.Rex == nil || m.Rex.State != rexcli.Yes {
			continue
		}
		for _, s := range m.Rex.Sessions {
			rows = append(rows, sessionRow{Host: m.Name, Server: m.Rex.Server, ID: s.ID, Label: s.Label})
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].Host != rows[j].Host {
			return rows[i].Host < rows[j].Host
		}
		return rows[i].Label < rows[j].Label
	})
	return rows, report, nil
}

// sessions lists the Rex sessions on every machine.
func (c *cli) sessions(ctx context.Context) error {
	if err := c.wantArgs(0, 0, "sessions"); err != nil {
		return err
	}
	rows, report, err := c.allSessions(ctx, "")
	if err != nil {
		return err
	}
	if c.json {
		return c.printJSON(rows)
	}
	var lines [][]string
	for _, r := range rows {
		lines = append(lines, []string{r.Host, orNone(r.Label), r.ID})
	}
	c.printer().List([]string{"HOST", "SESSION", "ID"}, lines)
	for _, m := range report.Machines {
		if m.Rex != nil && m.Rex.State == rexcli.Refused {
			fmt.Fprintf(c.stderr, "%s: its Rex server didn't let you in: %s\n", m.Name, m.Rex.Detail)
		}
	}
	return nil
}

// open makes a new Rex session on a machine: on its own Rex server if it
// has one, or else on this machine's, logged in to it.
func (c *cli) open(ctx context.Context) error {
	if err := c.wantArgs(1, 1, "open HOST"); err != nil {
		return err
	}
	if !rexcli.Installed() {
		return errors.New("fleet open needs the rex command")
	}
	report, err := fleet.Gather(ctx, c.cfg, fleet.Options{Only: c.args[0], Rex: true})
	if err != nil {
		return err
	}
	m := report.Machines[0]
	switch {
	case m.Peer == nil:
		return fmt.Errorf("%s isn't on the tailnet", m.Name)
	case !m.Peer.Online:
		return fmt.Errorf("%s is offline", m.Name)
	}

	var server rexcli.Server
	var argv []string
	how := "its Rex server"
	if m.Rex != nil && m.Rex.State == rexcli.Yes {
		server = m.Rex.Server
	} else {
		target := m.Target(c.cfg)
		argv = target.Interactive("")
		how = "this machine's Rex server, over " + target.Method + " ssh"
	}
	session, _, err := rexcli.NewSession(ctx, server, m.Name, false, argv)
	if err != nil {
		return fmt.Errorf("making a session for %s: %w", m.Name, err)
	}
	if err := rexcli.Select(ctx, server, c.client, session); err != nil {
		return fmt.Errorf("made session %s for %s on %s, but couldn't show it: %w", session, m.Name, how, err)
	}
	fmt.Fprintf(c.stdout, "Opened a session for %s, on %s.\n", m.Name, how)
	return nil
}

// attach shows an existing session, found by its label or ID, on whichever
// machine has it.
func (c *cli) attach(ctx context.Context) error {
	if err := c.wantArgs(1, 1, "attach [HOST/]SESSION"); err != nil {
		return err
	}
	host, name, ok := strings.Cut(c.args[0], "/")
	if !ok {
		host, name = "", c.args[0]
	}
	rows, _, err := c.allSessions(ctx, host)
	if err != nil {
		return err
	}
	var found []sessionRow
	for _, r := range rows {
		if strings.EqualFold(r.Label, name) || r.ID == name || strings.HasSuffix(r.ID, name) {
			found = append(found, r)
		}
	}
	switch len(found) {
	case 0:
		return fmt.Errorf("no Rex session called %s (see fleet sessions)", c.args[0])
	case 1:
	default:
		var names []string
		for _, r := range found {
			names = append(names, r.Host+"/"+orNone(r.Label)+" ("+r.ID+")")
		}
		return fmt.Errorf("%d sessions match, so name one with HOST/SESSION or its ID: %s", len(found), strings.Join(names, ", "))
	}
	s := found[0]
	if err := rexcli.Select(ctx, s.Server, c.client, s.ID); err != nil {
		return fmt.Errorf("couldn't show %s/%s: %w", s.Host, orNone(s.Label), err)
	}
	fmt.Fprintf(c.stdout, "Showing %s/%s.\n", s.Host, orNone(s.Label))
	return nil
}

// rex holds fleet rex sync.
func (c *cli) rex(ctx context.Context) error {
	if len(c.args) != 1 || c.args[0] != "sync" {
		return errors.New("usage: fleet rex sync")
	}
	if !rexcli.Installed() {
		return errors.New("fleet rex sync needs the rex command")
	}
	report, err := fleet.Gather(ctx, c.cfg, fleet.Options{Rex: true})
	if err != nil {
		return err
	}
	hosts, err := rexcli.Hosts(ctx)
	if err != nil {
		return err
	}
	known := map[string]bool{}
	for _, h := range hosts {
		known[strings.ToLower(h.Label)] = true
	}
	added := 0
	for _, m := range report.Machines {
		if m.Peer == nil || m.Peer.Self || m.Rex == nil || m.Rex.State != rexcli.Yes || known[strings.ToLower(m.Name)] {
			continue
		}
		if err := rexcli.AddHost(ctx, m.Name, m.Rex.Server); err != nil {
			fmt.Fprintf(c.stderr, "%s: couldn't add it: %v\n", m.Name, err)
			continue
		}
		fmt.Fprintf(c.stdout, "Added %s, at %s.\n", m.Name, m.Rex.Server)
		added++
	}
	if added == 0 {
		fmt.Fprintln(c.stdout, "rex hosts already has every Rex server fleet can reach.")
	}
	return nil
}

func orNone(label string) string {
	if label == "" {
		return "(no label)"
	}
	return label
}

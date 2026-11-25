package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/syhner/fleet/internal/config"
	"github.com/syhner/fleet/internal/fleet"
	"github.com/syhner/fleet/internal/remote"
	"github.com/syhner/fleet/internal/rexcli"
)

// runCommand runs a command on each matching machine, each in a Rex pane of
// its own, stacked in one new tab: in your Rex session when fleet runs in
// Rex, or else in a new session it shows in your Rex app.
func (c *cli) runCommand(ctx context.Context) error {
	if !rexcli.Installed() {
		return errors.New("fleet run needs the rex command")
	}
	var title, command string
	var match config.Match
	globs := c.args
	if len(c.command) > 0 {
		title = c.command[0]
		command = quoteArgs(c.command)
	} else {
		if len(c.args) == 0 {
			return errors.New("usage: fleet run NAME [HOST...], or fleet run [HOST...] -- COMMAND")
		}
		named, ok := c.cfg.Command(c.args[0])
		if !ok {
			return fmt.Errorf("no command called %s in the config", c.args[0])
		}
		title, command, match, globs = named.Name, named.Run, named.Match, c.args[1:]
	}
	flags := config.Match{Tag: c.tags, OS: c.oses}

	report, err := fleet.Gather(ctx, c.cfg, fleet.Options{})
	if err != nil {
		return err
	}
	online, offline := report.Select(globs, match, flags)
	for _, m := range offline {
		fmt.Fprintf(c.stderr, "%s: offline, so skipped\n", m.Name)
	}
	if len(online) == 0 {
		return errors.New("no machine that's online matches")
	}

	title = "fleet run " + title
	session := os.Getenv("REX_SESSION")
	newSession := session == ""
	argv := func(m *fleet.Machine) []string { return m.Target(c.cfg).Interactive(command) }

	// The first pane, in a new tab or session.
	var block string
	if newSession {
		session, block, err = rexcli.NewSession(ctx, "", title, true, argv(online[0]))
	} else {
		block, err = rexcli.NewWindow(ctx, session, title, argv(online[0]))
	}
	if err != nil {
		return fmt.Errorf("opening the panes: %w", err)
	}
	if err := rexcli.RenameBlock(ctx, session, block, online[0].Name); err != nil {
		fmt.Fprintf(c.stderr, "couldn't label %s's pane: %v\n", online[0].Name, err)
	}

	// The rest, each split off the last with its share, so they're equal.
	for i, m := range online[1:] {
		remaining := len(online) - 1 - i
		pct := 100 * remaining / (remaining + 1)
		next, err := rexcli.Split(ctx, session, block, pct, m.Name, argv(m))
		if err != nil {
			fmt.Fprintf(c.stderr, "%s: couldn't open its pane: %v\n", m.Name, err)
			continue
		}
		block = next
	}

	if newSession {
		if err := rexcli.Select(ctx, "", c.client, session); err != nil {
			return fmt.Errorf("made session %s, but couldn't show it: %w", session, err)
		}
	}
	fmt.Fprintf(c.stdout, "Running on %s.\n", names(online))
	return nil
}

func names(machines []*fleet.Machine) string {
	var out []string
	for _, m := range machines {
		out = append(out, m.Name)
	}
	return strings.Join(out, ", ")
}

// quoteArgs makes a command's words one string for the login shell at the
// other end.
func quoteArgs(words []string) string {
	quoted := make([]string, len(words))
	for i, w := range words {
		quoted[i] = remote.Quote(w)
	}
	return strings.Join(quoted, " ")
}

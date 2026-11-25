package main

import (
	"context"

	"github.com/syhner/fleet/internal/fleet"
)

// status lists every machine.
func (c *cli) status(ctx context.Context) error {
	if err := c.wantArgs(0, 0, "status (did you mean fleet show HOST?)"); err != nil {
		return err
	}
	report, err := fleet.Gather(ctx, c.cfg, fleet.Options{Checks: true, NoFetch: c.noFetch, Rex: true})
	if err != nil {
		return err
	}
	if c.json {
		return c.printJSON(report)
	}
	c.printer().Table(report)
	c.notes().Notes(c.stderr, report)
	return nil
}

// show gives one machine in detail.
func (c *cli) show(ctx context.Context) error {
	if err := c.wantArgs(1, 1, "show HOST"); err != nil {
		return err
	}
	report, err := fleet.Gather(ctx, c.cfg, fleet.Options{Only: c.args[0], Checks: true, NoFetch: c.noFetch, Rex: true})
	if err != nil {
		return err
	}
	if c.json {
		return c.printJSON(report.Machines[0])
	}
	c.printer().Show(report, report.Machines[0])
	c.notes().Notes(c.stderr, report)
	return nil
}

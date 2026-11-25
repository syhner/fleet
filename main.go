// fleet shows the machines on your tailnet with their Rex servers, and
// opens Rex sessions and panes on them.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"time"

	"github.com/syhner/fleet/internal/config"
	"github.com/syhner/fleet/internal/render"
)

// version is set by the build.
var version = "dev"

const usage = `fleet shows the machines on your tailnet, and opens Rex on them.

Usage:
  fleet [status]                   every machine, with its Rex server
  fleet show HOST                  everything known about one machine
  fleet sessions                   the Rex sessions on every machine
  fleet open HOST                  a new Rex session on HOST, shown in your Rex app
  fleet attach [HOST/]SESSION      show a Rex session, found by its label or ID
  fleet run NAME [HOST...]         run a command from the config, a Rex pane per machine
  fleet run [HOST...] -- COMMAND   run COMMAND, a Rex pane per machine
  fleet rex sync                   add the tailnet's Rex servers to rex hosts
  fleet version                    print the version

Options:
  --config PATH       the config file (default %s)
  --json              print JSON instead (status, show, sessions)
  --no-fetch          compare revisions without fetching the flake's ref
  -C, --client APP    the Rex app to show a session in (open, attach, run)
  --tag TAG, --os OS  only machines with this tag or OS (run; repeatable)
  --color WHEN        auto, always, or never (default auto)

HOST is a hostname glob. With no config file, fleet works with every peer.
The config adds a scope, named commands, and the Nix checks: see the README.
`

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "fleet:", err)
		os.Exit(1)
	}
}

// cli is what every command gets.
type cli struct {
	cfg     *config.Config
	stdout  io.Writer
	stderr  io.Writer
	json    bool
	noFetch bool
	client  string
	tags    []string
	oses    []string
	color   string
	// args are the positional arguments after the command, and command
	// what follows --.
	args    []string
	command []string
}

func run(args []string, stdout, stderr io.Writer) error {
	c := &cli{stdout: stdout, stderr: stderr}
	flags := flag.NewFlagSet("fleet", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	configPath := flags.String("config", "", "")
	flags.BoolVar(&c.json, "json", false, "")
	flags.BoolVar(&c.noFetch, "no-fetch", false, "")
	flags.StringVar(&c.client, "client", "", "")
	flags.StringVar(&c.client, "C", "", "")
	flags.Func("tag", "", func(v string) error { c.tags = append(c.tags, v); return nil })
	flags.Func("os", "", func(v string) error { c.oses = append(c.oses, v); return nil })
	flags.StringVar(&c.color, "color", "auto", "")
	help := flags.Bool("help", false, "")
	flags.BoolVar(help, "h", false, "")

	// What follows -- is a command to run, not fleet's.
	for i, a := range args {
		if a == "--" {
			args, c.command = args[:i], args[i+1:]
			if len(c.command) == 0 {
				return errors.New("nothing after -- to run")
			}
			break
		}
	}
	// Flags may come before or after the arguments.
	var positional []string
	for {
		if err := flags.Parse(args); err != nil {
			return fmt.Errorf("%v (see fleet --help)", err)
		}
		if flags.NArg() == 0 {
			break
		}
		positional = append(positional, flags.Arg(0))
		args = flags.Args()[1:]
	}
	if *help {
		fmt.Fprintf(stdout, usage, config.DefaultPath())
		return nil
	}

	name := "status"
	if len(positional) > 0 {
		name, positional = positional[0], positional[1:]
	}
	c.args = positional
	commands := map[string]func(context.Context) error{
		"status":   c.status,
		"show":     c.show,
		"sessions": c.sessions,
		"open":     c.open,
		"attach":   c.attach,
		"run":      c.runCommand,
		"rex":      c.rex,
	}
	switch name {
	case "version":
		fmt.Fprintln(stdout, version)
		return nil
	case "help":
		fmt.Fprintf(stdout, usage, config.DefaultPath())
		return nil
	}
	command, ok := commands[name]
	if !ok {
		return fmt.Errorf("no command %q (see fleet --help)", name)
	}
	if name != "run" && len(c.command) > 0 {
		return fmt.Errorf("only fleet run takes a command after --")
	}

	path, explicit := *configPath, *configPath != ""
	if !explicit {
		path = config.DefaultPath()
	}
	cfg, err := config.Load(path, explicit)
	if err != nil {
		return err
	}
	c.cfg = cfg

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return command(ctx)
}

// wantArgs checks the number of positional arguments.
func (c *cli) wantArgs(min, max int, use string) error {
	if len(c.args) < min || (max >= 0 && len(c.args) > max) {
		return fmt.Errorf("usage: fleet %s", use)
	}
	return nil
}

func (c *cli) printJSON(v any) error {
	enc := json.NewEncoder(c.stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func (c *cli) printer() render.Printer {
	return render.Printer{W: c.stdout, Color: useColor(c.color, c.stdout), Now: time.Now()}
}

func (c *cli) notes() render.Printer {
	return render.Printer{W: c.stderr, Color: useColor(c.color, c.stderr), Now: time.Now()}
}

func useColor(when string, w io.Writer) bool {
	switch when {
	case "always":
		return true
	case "never":
		return false
	}
	if os.Getenv("NO_COLOR") != "" {
		return false
	}
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

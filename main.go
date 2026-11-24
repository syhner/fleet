// fleet shows the machines on your tailnet: what Tailscale knows about
// them, whether Rex runs on them, and, configured, what they're running.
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
	"github.com/syhner/fleet/internal/fleet"
	"github.com/syhner/fleet/internal/render"
)

// version is set by the build.
var version = "dev"

const usage = `fleet shows the machines on your tailnet.

Usage:
  fleet [status]      list every machine
  fleet show HOST     everything known about one machine
  fleet version       print the version

Options:
  --config PATH       the config file (default %s)
  --json              print JSON instead
  --no-fetch          compare revisions without fetching the flake's ref
  --color WHEN        auto, always, or never (default auto)

With no config file, fleet lists every peer with what Tailscale and Rex know.
The config adds a scope, your own probes, and the Nix checks: see the README.
`

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "fleet:", err)
		os.Exit(1)
	}
}

func run(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("fleet", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	configPath := flags.String("config", "", "")
	asJSON := flags.Bool("json", false, "")
	noFetch := flags.Bool("no-fetch", false, "")
	color := flags.String("color", "auto", "")
	help := flags.Bool("help", false, "")
	flags.BoolVar(help, "h", false, "")

	// Flags may come before or after the command.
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

	command := "status"
	if len(positional) > 0 {
		command, positional = positional[0], positional[1:]
	}
	var only string
	switch command {
	case "status":
		if len(positional) > 0 {
			return errors.New("status takes no arguments; did you mean fleet show HOST?")
		}
	case "show":
		if len(positional) != 1 {
			return errors.New("show takes one machine's name")
		}
		only = positional[0]
	case "version":
		fmt.Fprintln(stdout, version)
		return nil
	case "help":
		fmt.Fprintf(stdout, usage, config.DefaultPath())
		return nil
	default:
		return fmt.Errorf("no command %q (see fleet --help)", command)
	}

	path, explicit := *configPath, *configPath != ""
	if !explicit {
		path = config.DefaultPath()
	}
	cfg, err := config.Load(path, explicit)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	report, err := fleet.Gather(ctx, cfg, fleet.Options{Only: only, NoFetch: *noFetch})
	if err != nil {
		return err
	}

	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if only != "" {
			return enc.Encode(report.Machines[0])
		}
		return enc.Encode(report)
	}

	printer := render.Printer{W: stdout, Color: useColor(*color, stdout), Now: time.Now()}
	if only != "" {
		printer.Show(report, report.Machines[0])
	} else {
		printer.Table(report)
	}
	notes := printer
	notes.Color = useColor(*color, stderr)
	notes.Notes(stderr, report)
	return nil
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

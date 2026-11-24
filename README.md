# fleet

The machines on your tailnet, in one table: what Tailscale knows about each, whether Rex runs on it, and, if you set it up, what it's running and whether it's out of date.

```
$ fleet
HOST       OS     ONLINE          REVISION  BEHIND  REBOOT  FAILED  REX
homelab    linux  yes             63e6d34   16      no      0       yes, 2 sessions
macbook    macOS  yes             ?         ?       ?               –
vps        linux  48d ago         ?         ?       ?       ?
desktop    –      not on tailnet

other devices
iphone     iOS    yes                                               –
pve        linux  yes                                               –
```

It works on any tailnet with no configuration. Each part of the config adds to it.

## Commands

```sh
fleet                 # every machine (same as fleet status)
fleet show homelab    # everything known about one
fleet --json          # either, as JSON
fleet --no-fetch      # compare revisions with the ref as last fetched
```

## What it looks at

- **Tailscale**, always: `tailscale status --json` gives every peer, its OS, tags, owner, whether it's online or when it was last seen, its connection (direct or relayed), and whether it serves Tailscale SSH. On macOS, fleet uses the app's CLI if `tailscale` isn't on the PATH.
- **Rex**, when `rex` is installed: for each online peer, fleet tries the Rex endpoints in `[rex]` and shows `yes` (with the number of sessions), `refused` (a Rex server answered but won't let you in, e.g. one that only lets in its owner), or `–`. For this machine it asks the local server.
- **Probes**, for machines in scope: shell commands run over SSH. A probe's trimmed output is its value, and its exit code its status: 0 is ok, 1 is a warning (yellow), 2 or more is an error (red). If it couldn't run, it shows `?`, and fleet says why under the table. All of a machine's probes run in one session, in POSIX `sh`, each with no stdin.
- **Nix**, with `[nix]`: two built-in probes and a comparison.
  - `revision` is the commit the system was built from, which `nixos-version` and `darwin-version --configuration-revision` print once the flake sets `system.configurationRevision = self.rev or self.dirtyRev or null;`.
  - `BEHIND` is how many commits that is behind the ref (and ahead of it, if it is). fleet fetches the ref's remote first.
  - `reboot` is `yes` when the running kernel, initrd or kernel modules aren't the current system's, which only a reboot changes. Switching since the last boot isn't enough on its own. On macOS it's `–`.
  - The flake's `nixosConfigurations` and `darwinConfigurations` that aren't on the tailnet are listed as `not on tailnet`, and those that are count as managed whatever their tags.

## How it logs in

For each machine, with `ssh.method = "auto"`: this machine runs its probes locally; a peer that serves Tailscale SSH gets `tailscale ssh`, which trusts the host keys Tailscale knows; any other gets `ssh` with `BatchMode=yes`, so neither ever stops to ask for a password. A Tailscale SSH policy that wants a check in the browser would wait, so fleet gives up on a machine after `ssh.timeout`.

## Configuration

`~/.config/fleet/config.toml` (or `$XDG_CONFIG_HOME/fleet/config.toml`, or `--config`), on macOS too. Every section is optional.

```toml
# Hide peers by hostname glob, such as nodes that belong to another machine.
exclude = ["*-rex"]

# The machines you manage: listed first, and probed. Without it, every peer.
# Every field given must match, and a field matches if any of its values does.
[scope]
tag = "tag:fleet"           # or a list; os and host (globs) work too

[ssh]
method = "auto"             # auto, tailscale, or openssh
user = "me"                 # default: you
timeout = "15s"             # for one machine's whole run of probes

[rex]
# Tried in order for each peer: {dns} is its MagicDNS name, {host} its
# hostname. A bare {dns} lets Rex try its own defaults.
endpoints = ["http://{dns}:7298", "{dns}"]
timeout = "4s"

[nix]
flake = "~/dotfiles"        # a git checkout of the flake
ref = "origin/main"         # what revisions are compared with
fetch = true
hosts = { laptop = "macbook" }   # tailnet hostname = configuration name, where they differ

[[probe]]
name = "failed"
run = 'n=$(systemctl --failed --no-legend --plain | wc -l | tr -d " "); echo "$n"; [ "$n" = 0 ] || exit 1'
match = { os = "linux" }    # within the scope; empty, every machine in it
```

## Nix

```nix
inputs.fleet.url = "github:syhner/fleet";
```

`packages.<system>.default` is the CLI, and `homeManagerModules.default` gives `programs.fleet.enable` and `programs.fleet.settings`, which takes the config above as Nix:

```nix
programs.fleet = {
  enable = true;
  settings = {
    scope.tag = "tag:fleet";
    nix.flake = "~/dotfiles";
  };
};
```

## Developing

```sh
nix develop
go test ./...
go run . --config ./my-config.toml
```

`nix build` runs the tests too. After changing dependencies, update `vendorHash` in `flake.nix`: set it to an empty string, build, and copy the hash it asks for.

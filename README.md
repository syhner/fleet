# fleet

Tailscale and Rex together: the machines on your tailnet and their Rex servers, and Rex sessions and panes on any of them. With a Nix flake, it also shows what each machine runs.

fleet only does what needs both. Anything Tailscale or Rex can do alone, use them for.

```
$ fleet
HOST       OS     ONLINE          REVISION  BEHIND  REBOOT  REX
homelab    linux  yes             63e6d34   16      no      yes, 2 sessions
macbook    macOS  yes             ?         ?       ?       –
vps        linux  48d ago         ?         ?       ?
desktop    –      not on tailnet

other devices
iphone     iOS    yes                                       –
```

## Commands

```sh
fleet                          # every machine (fleet status)
fleet show homelab             # everything known about one
fleet sessions                 # the Rex sessions on every machine
fleet open homelab             # a new Rex session there, shown in your Rex app
fleet attach agents            # show a session by label or ID; homelab/agents if two match
fleet run uptime               # a command from the config, a Rex pane per machine
fleet run 'home*' -- df -h     # any command, on the machines matching the globs
fleet rex sync                 # add the tailnet's Rex servers to rex hosts
```

`--json` prints `status`, `show` and `sessions` as JSON. `-C APP` picks the Rex app to show a session in, when more than one is connected. `run` also takes `--tag` and `--os`.

- **Rex servers.** For each online peer, fleet tries the endpoints in `[rex]`, and shows `yes` with the number of sessions, `refused` when a Rex server answered but won't let you in, or `–`.
- **`open`** makes the session on the machine's own Rex server. A machine without one gets a session on this machine's server, logged in to it.
- **`run`** stacks one pane per machine, each kept open after its command ends. They go in a new tab when fleet runs in Rex, or else in a new session that your Rex app shows. It runs on the managed machines that are online.
- **Logging in.** fleet uses `tailscale ssh` for a peer that serves Tailscale SSH, and `ssh` otherwise.

## Nix

With `[nix]`, fleet compares each machine with your flake's checkout:

- **REVISION** is the commit the machine was built from. The flake must set `system.configurationRevision = self.rev or self.dirtyRev or null;`.
- **BEHIND** counts commits behind the ref, fetched first.
- **REBOOT** says `yes` when the running kernel, initrd or modules aren't the current system's.
- Configurations that aren't on the tailnet are listed, and those that are count as managed.

## Configuration

`~/.config/fleet/config.toml` (or `$XDG_CONFIG_HOME/fleet/config.toml`, or `--config`), on macOS too. Every part is optional.

```toml
exclude = ["*-rex"]              # hide peers by hostname glob

[scope]                          # the machines you manage; without it, every peer
tag = "tag:fleet"                # tag, os and host (globs) each take one or a list

[ssh]
method = "auto"                  # auto, tailscale, or openssh
user = "me"                      # default: you
timeout = "15s"                  # for one machine's Nix checks

[rex]
endpoints = ["http://{dns}:7298", "{dns}"]   # tried in order; {dns} alone lets Rex try its defaults
timeout = "4s"

[nix]
flake = "~/dotfiles"             # a git checkout
ref = "origin/main"
fetch = true
hosts = { laptop = "macbook" }   # tailnet hostname = configuration name, where they differ

[[command]]                      # for fleet run NAME
name = "uptime"
run = "uptime"
match = { os = "linux" }         # within the scope
```

## With Nix

`packages.<system>.default` is the CLI. `homeManagerModules.default` gives `programs.fleet.enable`, and `programs.fleet.settings`, which takes the config above as Nix.

## Developing

```sh
nix develop
go test ./...
go run . --config ./my-config.toml
```

`nix build` runs the tests too. After changing dependencies, set `vendorHash` in `flake.nix` to an empty string, build, and copy in the hash it asks for.

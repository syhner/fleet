// Package nixcheck holds the checks for machines built from a flake: which
// commit each runs, how far that is from the flake's ref, whether it needs
// a reboot, and which of the flake's configurations aren't on the tailnet.
package nixcheck

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/syhner/fleet/internal/remote"
)

// The built-in probes, run with the custom ones.
var (
	// Revision prints the commit the system was built from, which NixOS
	// and nix-darwin record when the flake sets system.configurationRevision
	// (to self.rev or self.dirtyRev).
	Revision = remote.Command{Name: "revision", Run: `
if command -v nixos-version >/dev/null 2>&1; then
  nixos-version --configuration-revision
elif command -v darwin-version >/dev/null 2>&1; then
  darwin-version --configuration-revision
else
  echo "neither nixos-version nor darwin-version is installed" >&2
  exit 2
fi`}

	// Reboot says whether the running kernel, initrd or kernel modules are
	// older than the current system's, which only a reboot changes. A
	// switch since boot that left them alone doesn't count.
	Reboot = remote.Command{Name: "reboot", Run: `
if [ ! -e /run/booted-system ] || [ ! -e /run/current-system ]; then
  echo -
  exit 0
fi
for part in kernel initrd kernel-modules; do
  if [ "$(readlink /run/booted-system/$part)" != "$(readlink /run/current-system/$part)" ]; then
    echo yes
    exit 1
  fi
done
echo no`}
)

// Info is how a machine's revision compares with the ref.
type Info struct {
	// Revision is the full commit, without -dirty.
	Revision string `json:"revision,omitempty"`
	// Dirty means it was built from a tree with uncommitted changes.
	Dirty bool `json:"dirty,omitempty"`
	// Known is false when the commit isn't in the checkout.
	Known  bool `json:"known"`
	Ahead  int  `json:"ahead"`
	Behind int  `json:"behind"`
	// Reboot is yes, no, or - where it doesn't apply.
	Reboot string `json:"reboot,omitempty"`
}

// Repo is the flake's checkout.
type Repo struct {
	Dir string
	Ref string
}

// Fetch updates the ref's remote, or the default one when the ref doesn't
// start with a remote's name.
func (r Repo) Fetch(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	args := []string{"fetch", "--quiet"}
	if remote, _, ok := strings.Cut(r.Ref, "/"); ok {
		remotes, err := r.git(ctx, "remote")
		if err == nil && contains(strings.Fields(remotes), remote) {
			args = append(args, remote)
		}
	}
	_, err := r.git(ctx, args...)
	return err
}

// Compare fills in how far revision is from the ref.
func (r Repo) Compare(ctx context.Context, revision string) Info {
	info := Info{Revision: revision}
	if rev, ok := strings.CutSuffix(revision, "-dirty"); ok {
		info.Revision, info.Dirty = rev, true
	}
	if info.Revision == "" {
		return info
	}
	out, err := r.git(ctx, "rev-list", "--left-right", "--count", info.Revision+"..."+r.Ref)
	if err != nil {
		return info
	}
	fields := strings.Fields(out)
	if len(fields) != 2 {
		return info
	}
	ahead, err1 := strconv.Atoi(fields[0])
	behind, err2 := strconv.Atoi(fields[1])
	if err1 != nil || err2 != nil {
		return info
	}
	info.Known, info.Ahead, info.Behind = true, ahead, behind
	return info
}

func (r Repo) git(ctx context.Context, args ...string) (string, error) {
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", r.Dir}, args...)...)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("git %s: %s", strings.Join(args, " "), msg)
	}
	return strings.TrimSpace(stdout.String()), nil
}

// Configurations lists the flake's NixOS and nix-darwin configurations.
func Configurations(ctx context.Context, flake string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	var names []string
	for _, attr := range []string{"nixosConfigurations", "darwinConfigurations"} {
		// A flake without one has nothing to list, which nix reports as a
		// missing attribute.
		var stdout, stderr bytes.Buffer
		cmd := exec.CommandContext(ctx, "nix", "eval", "--json",
			"--apply", "builtins.attrNames", flake+"#"+attr)
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			if strings.Contains(stderr.String(), "does not provide attribute") {
				continue
			}
			return nil, fmt.Errorf("nix eval %s: %s", attr, lastLine(stderr.String(), err))
		}
		var attrNames []string
		if err := json.Unmarshal(stdout.Bytes(), &attrNames); err != nil {
			return nil, fmt.Errorf("nix eval %s: %w", attr, err)
		}
		names = append(names, attrNames...)
	}
	sort.Strings(names)
	return names, nil
}

func lastLine(s string, err error) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if last := strings.TrimSpace(lines[len(lines)-1]); last != "" {
		return last
	}
	return err.Error()
}

func contains(list []string, s string) bool {
	for _, item := range list {
		if item == s {
			return true
		}
	}
	return false
}

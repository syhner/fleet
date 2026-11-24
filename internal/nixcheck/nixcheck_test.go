package nixcheck

import (
	"context"
	"os/exec"
	"strings"
	"testing"
)

// repo makes a git repository with main at three commits and a branch one
// commit off the first, and returns the commits.
func repo(t *testing.T) (Repo, map[string]string) {
	t.Helper()
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(cmd.Environ(),
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t",
			"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "main")
	commits := map[string]string{}
	for _, name := range []string{"one", "two", "three"} {
		git("commit", "-q", "--allow-empty", "-m", name)
		commits[name] = git("rev-parse", "HEAD")
	}
	git("checkout", "-q", "-b", "side", commits["one"])
	git("commit", "-q", "--allow-empty", "-m", "side")
	commits["side"] = git("rev-parse", "HEAD")
	return Repo{Dir: dir, Ref: "main"}, commits
}

func TestCompare(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	r, commits := repo(t)
	ctx := context.Background()
	cases := []struct {
		revision      string
		known, dirty  bool
		ahead, behind int
	}{
		{commits["three"], true, false, 0, 0},
		{commits["one"], true, false, 0, 2},
		{commits["two"] + "-dirty", true, true, 0, 1},
		{commits["side"], true, false, 1, 2},
		{strings.Repeat("0", 40), false, false, 0, 0},
	}
	for _, c := range cases {
		got := r.Compare(ctx, c.revision)
		if got.Known != c.known || got.Dirty != c.dirty || got.Ahead != c.ahead || got.Behind != c.behind {
			t.Errorf("%s: got %+v", c.revision, got)
		}
		if strings.HasSuffix(got.Revision, "-dirty") {
			t.Errorf("%s: revision kept -dirty", c.revision)
		}
	}
}

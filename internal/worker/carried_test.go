package worker

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// carriedRepo is a clone whose develop is on its origin, on a branch
// feat/ai-issue-9 that has a commit of its own when ahead.
func carriedRepo(t *testing.T, ahead bool) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on the PATH")
	}
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	origin, wt := filepath.Join(t.TempDir(), "origin.git"), t.TempDir()
	git(filepath.Dir(origin), "init", "-q", "--bare", origin)
	git(wt, "init", "-q")
	git(wt, "symbolic-ref", "HEAD", "refs/heads/develop")
	for _, kv := range [][2]string{{"user.email", "t@example.invalid"}, {"user.name", "t"}, {"core.autocrlf", "false"}} {
		git(wt, "config", kv[0], kv[1])
	}
	os.WriteFile(filepath.Join(wt, "a.txt"), []byte("a\n"), 0o644)
	git(wt, "add", "a.txt")
	git(wt, "commit", "-qm", "start")
	git(wt, "remote", "add", "origin", origin)
	git(wt, "push", "-q", "origin", "develop")
	git(wt, "fetch", "-q", "origin")
	git(wt, "checkout", "-q", "-b", "feat/ai-issue-9")
	if ahead {
		os.WriteFile(filepath.Join(wt, "b.txt"), []byte("b\n"), 0o644)
		git(wt, "add", "b.txt")
		git(wt, "commit", "-qm", "the ticket's change")
	}
	return wt
}

// A Worker that changed nothing on a branch whose open pull request has
// commits of its own reports that pull request; otherwise it found nothing
// to change.
func TestOpenPRCarryingWork(t *testing.T) {
	was := openPROfBranch
	t.Cleanup(func() { openPROfBranch = was })
	var asked []string
	answer := func(pr *PRInfo, err error) {
		openPROfBranch = func(_ context.Context, branch string, _ time.Duration) (*PRInfo, error) {
			asked = append(asked, branch)
			return pr, err
		}
	}
	open := &PRInfo{Number: 51, URL: "https://github.com/o/r/pull/51", State: "OPEN"}
	ctx := context.Background()

	wt := carriedRepo(t, true)
	answer(open, nil)
	if got := openPRCarryingWork(ctx, wt, "feat/ai-issue-9", "develop", time.Minute, time.Minute); got != open.URL {
		t.Fatalf("a branch with its own commits and an open pull request: %q", got)
	}
	if len(asked) != 1 || asked[0] != "feat/ai-issue-9" {
		t.Fatalf("asked for %q", asked)
	}
	for name, pr := range map[string]*PRInfo{
		"no pull request":                nil,
		"a closed pull request":          {Number: 51, URL: open.URL, State: "CLOSED"},
		"a merged pull request":          {Number: 51, URL: open.URL, State: "MERGED"},
		"a pull request with no address": {Number: 51, State: "OPEN"},
	} {
		answer(pr, nil)
		if got := openPRCarryingWork(ctx, wt, "feat/ai-issue-9", "develop", time.Minute, time.Minute); got != "" {
			t.Errorf("%s: %q", name, got)
		}
	}
	answer(nil, errors.New("gh: timeout"))
	if got := openPRCarryingWork(ctx, wt, "feat/ai-issue-9", "develop", time.Minute, time.Minute); got != "" {
		t.Errorf("a lookup that failed: %q", got)
	}
	// What a lookup that failed handed back anyway is not an answer, nor a
	// pull request with no number.
	answer(open, errors.New("gh: the list was cut short"))
	if got := openPRCarryingWork(ctx, wt, "feat/ai-issue-9", "develop", time.Minute, time.Minute); got != "" {
		t.Errorf("a lookup that failed with a pull request: %q", got)
	}
	answer(&PRInfo{URL: open.URL, State: "OPEN"}, nil)
	if got := openPRCarryingWork(ctx, wt, "feat/ai-issue-9", "develop", time.Minute, time.Minute); got != "" {
		t.Errorf("a pull request with no number: %q", got)
	}
	answer(open, nil)
	if got := openPRCarryingWork(ctx, wt, "feat/ai-issue-9", "main", time.Minute, time.Minute); got != "" {
		t.Errorf("a base its origin does not have: %q", got)
	}
	if got := openPRCarryingWork(ctx, wt, "", "develop", time.Minute, time.Minute); got != "" {
		t.Errorf("no branch: %q", got)
	}

	// A branch with nothing of its own changed nothing, whatever its pull
	// request: the work, if any, is in the base already.
	asked = nil
	if got := openPRCarryingWork(ctx, carriedRepo(t, false), "feat/ai-issue-9", "develop", time.Minute, time.Minute); got != "" || len(asked) != 0 {
		t.Fatalf("a branch with nothing of its own: %q (asked %q)", got, asked)
	}
}

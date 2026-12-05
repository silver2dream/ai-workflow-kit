package engine

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// Where a lane's containers work in a volume, the modes its files have
// there are staged with the change (design.md §5.8, "設計（3.5）"): the step
// asks once the change is staged and before anything is checked or
// committed, and what is committed has what it was given.
func TestImplement_TheStagedModes(t *testing.T) {
	f := newImplementFixture(t)
	// A file system that does not hold a file's mode, as Windows': only
	// there has the sandbox a mode to give, and git one to take from its
	// index alone.
	gitIn(t, f.root, "config", "core.fileMode", "false")
	f.writes(ImplementDone, map[string]string{"score.go": scoreFile, "score_test.go": "package rally\n"})
	var asked []string
	f.step.Staged = func(_ context.Context, issue int, wt string) error {
		staged := strings.Fields(gitIn(t, wt, "diff", "--cached", "--name-only"))
		asked = append(asked, fmt.Sprintf("%d %s %s, %d verified", issue, filepath.Base(wt), strings.Join(staged, " "), len(f.verified)))
		// As the sandbox does for a file a container made executable.
		gitIn(t, wt, "update-index", "--chmod=+x", "score.go")
		return nil
	}
	if tr := f.implement(); tr.To != Reviewing {
		t.Fatalf("transition %+v", tr)
	}
	if len(asked) != 1 || asked[0] != "12 issue-12 score.go score_test.go, 0 verified" {
		t.Fatalf("the step asked for the staged modes: %q", asked)
	}
	if got := gitIn(t, f.origin, "ls-tree", "feat/ai-issue-12", "score.go", "score_test.go"); !strings.Contains(got, "100755 blob") || !strings.Contains(got, "100644 blob") {
		t.Errorf("what was pushed has the modes:\n%s", got)
	}

	// Modes that cannot be staged: the change is not handed in without
	// them.
	f = newImplementFixture(t)
	gitIn(t, f.root, "config", "core.fileMode", "false")
	f.writes(ImplementDone, map[string]string{"score.go": scoreFile, "score_test.go": "package rally\n"})
	f.step.Staged = func(context.Context, int, string) error { return errors.New("the index is locked") }
	tr := f.implement()
	if tr.To != Rework || !strings.Contains(tr.Note, "the modes of the change's files could not be staged: the index is locked") {
		t.Fatalf("transition %+v", tr)
	}
	if got := f.remote("feat/ai-issue-12", "score.go"); got != "" || len(f.verified) != 0 {
		t.Errorf("a change whose modes were not staged was verified (%d) or pushed (%q)", len(f.verified), got)
	}
}

// A resolution's files likewise.
func TestResolve_TheStagedModes(t *testing.T) {
	f := newConflictFixture(t, true)
	gitIn(t, f.root, "config", "core.fileMode", "false")
	f.resolver(ResolverResolved, func(wt string) { write(filepath.Join(wt, "score.txt"), scoreResolved) })
	var asked []string
	f.step.Staged = func(_ context.Context, issue int, wt string) error {
		left := strings.TrimSpace(gitIn(t, wt, "diff", "--name-only", "--diff-filter=U"))
		asked = append(asked, fmt.Sprintf("%d %s, in conflict: %q", issue, filepath.Base(wt), left))
		gitIn(t, wt, "update-index", "--chmod=+x", "score.txt")
		return nil
	}
	if tr := f.resolve(); tr.To != Reviewing {
		t.Fatalf("%+v", tr)
	}
	if len(asked) != 1 || asked[0] != `12 issue-12, in conflict: ""` {
		t.Fatalf("the step asked for the staged modes: %q", asked)
	}
	if got := gitIn(t, f.origin, "ls-tree", "feat/ai-issue-12", "score.txt"); !strings.HasPrefix(got, "100755 blob") {
		t.Errorf("what was pushed has the mode:\n%s", got)
	}

	f = newConflictFixture(t, true)
	gitIn(t, f.root, "config", "core.fileMode", "false")
	f.resolver(ResolverResolved, func(wt string) { write(filepath.Join(wt, "score.txt"), scoreResolved) })
	f.step.Staged = func(context.Context, int, string) error { return errors.New("the index is locked") }
	tr := f.resolve()
	if tr.To == Reviewing || !strings.Contains(tr.Note, "the modes of the resolution's files could not be staged: the index is locked") {
		t.Fatalf("%+v", tr)
	}
	if got := f.remote("score.txt"); got == scoreResolved {
		t.Error("a resolution whose modes were not staged was pushed")
	}
}

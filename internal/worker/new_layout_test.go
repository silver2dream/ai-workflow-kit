package worker

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// What a run leaves behind never goes into the Worker's commit, whatever the
// project's ignore file says. The project's configuration and what is under
// .claude are staged like any other file: a change to them is then checked
// like a change to any control file. All of .ai used to be kept out of the
// commit, and a change to the configuration was dropped without a word.
func TestStageChanges_KeepsWhatARunLeavesBehindOutOfTheCommit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	git("init", "-q")
	for _, rel := range []string{
		"main.go",
		".ai/config.yaml",
		".ai/roster.yaml",
		".claude/rules/backend.md",
		".ai/state/runs/issue-7/plan.md",
		".ai/state/logs/issue-7.worker.log",
		".worktrees/issue-8/main.go",
	} {
		path := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	if err := stageChanges(context.Background(), dir, "root", 30*time.Second); err != nil {
		t.Fatalf("stageChanges: %v", err)
	}

	staged := strings.Fields(git("diff", "--cached", "--name-only"))
	want := []string{".ai/config.yaml", ".ai/roster.yaml", ".claude/rules/backend.md", "main.go"}
	if !reflect.DeepEqual(staged, want) {
		t.Errorf("staged %v, want %v", staged, want)
	}
	// And what is staged of the control files is what the check then sees.
	if got := findProtectedChanges(staged, ""); !reflect.DeepEqual(got, want[:3]) {
		t.Errorf("the check sees %v as changes to control files, want %v", got, want[:3])
	}
}

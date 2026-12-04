package worker

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The code map of a lane's worktree goes into the implementer's prompt. A
// worktree whose map, or the folder it is in, is a link out of the worktree
// has the project's own map read instead: no file of this computer is.
func TestLoadKnowledgeGraphContext_ALinkOutOfTheWorktree(t *testing.T) {
	const ticket = "# [feat] improve collision\n\n- Repo: backend\n\n## Scope\n- `backend/internal/game/engine.go` — adjust collision rules\n"
	root, home := t.TempDir(), t.TempDir()
	// What the link names: a map that says something the project's does not.
	writeTestGraph(t, home, strings.ReplaceAll(testGraphJSON, "Core game loop", "A file of this computer"))
	wt := filepath.Join(root, ".worktrees", "issue-42")
	os.MkdirAll(wt, 0o755)

	// The worktree's own map is read before the project's.
	writeTestGraph(t, wt, strings.ReplaceAll(testGraphJSON, "Core game loop", "The branch's game loop"))
	writeTestGraph(t, root, testGraphJSON)
	if got := loadKnowledgeGraphContext(root, 42, ticket, nil); !strings.Contains(got, "The branch's game loop") {
		t.Fatalf("the worktree's own map is not read:\n%s", got)
	}

	os.RemoveAll(filepath.Join(wt, ".understand-anything"))
	linked := filepath.Join(wt, ".understand-anything")
	target := filepath.Join(home, ".understand-anything")
	if runtime.GOOS == "windows" {
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", linked, target).CombinedOutput(); err != nil {
			t.Skipf("no junction could be made: %v: %s", err, out)
		}
	} else if err := os.Symlink(target, linked); err != nil {
		t.Skipf("no link could be made: %v", err)
	}
	got := loadKnowledgeGraphContext(root, 42, ticket, nil)
	if strings.Contains(got, "A file of this computer") {
		t.Fatalf("a map that is a link out of the worktree was read:\n%s", got)
	}
	if !strings.Contains(got, "Core game loop") {
		t.Fatalf("the project's own map was not read instead:\n%s", got)
	}

	// The map itself a link (where this computer makes symbolic links).
	os.Remove(linked)
	os.MkdirAll(linked, 0o755)
	if err := os.Symlink(filepath.Join(target, "knowledge-graph.json"), filepath.Join(linked, "knowledge-graph.json")); err == nil {
		if got := loadKnowledgeGraphContext(root, 42, ticket, nil); strings.Contains(got, "A file of this computer") {
			t.Fatalf("a map that is a link was read:\n%s", got)
		}
	}
}

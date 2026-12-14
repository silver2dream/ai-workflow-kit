package workbench

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/council"
	"github.com/silver2dream/ai-workflow-kit/internal/layout"
)

// treeProject is a project whose working tree is on main, with origin's
// develop a change of the settings ahead: the roster gained a role there, as
// the settings page does it. Plan p1 waits, begun before rosters were kept.
func treeProject(t *testing.T) (*Server, string, string, *bool) {
	t.Helper()
	newGit(t)
	s, root, base, _, alive := meetingProject(t, "")
	origin := filepath.Join(t.TempDir(), "origin.git")
	gitT(t, filepath.Dir(origin), "init", "--quiet", "--bare", origin)
	write(t, root, ".gitignore", ".ai/state/\ndocs/plans/\n")
	gitT(t, root, "init", "--quiet", "--initial-branch=main")
	gitT(t, root, "add", "-A")
	gitT(t, root, "commit", "--quiet", "-m", "[chore] set up AWK")
	gitT(t, root, "remote", "add", "origin", origin)
	gitT(t, root, "push", "--quiet", "origin", "main")
	gitT(t, root, "switch", "--quiet", "-c", "develop")
	write(t, root, ".ai/roster.yaml", meetingRoster+morePlayers)
	gitT(t, root, "commit", "--quiet", "-am", "[chore] settings: the council's roster (#1)")
	gitT(t, root, "push", "--quiet", "origin", "develop")
	gitT(t, root, "switch", "--quiet", "main")
	gitT(t, root, "branch", "--quiet", "-D", "develop")
	return s, root, base, alive
}

const morePlayers = `
  - id: designer
    title: Designer
    stance: You speak for the player.
`

// The page is told that the working tree is not on the integration branch,
// and that the roster there is not the one here.
func TestTree_Read(t *testing.T) {
	s, _, base, _ := treeProject(t)
	view := decode[TreeView](t, do(t, s, http.MethodGet, base+"/tree", ""))
	if view.Branch != "main" || view.Integration != "develop" || !view.Known || !view.Origin || view.Behind != 1 || view.Ahead != 0 || view.Busy != nil {
		t.Errorf("view = %+v", view)
	}
	if !slices.Equal(view.Settings, []string{layout.RosterFile}) {
		t.Errorf("settings not as develop has them: %v", view.Settings)
	}
}

// Brought to the integration branch, the working tree has the roster the
// settings page made; the plan that waits keeps the one it began with.
func TestTree_Sync(t *testing.T) {
	s, root, base, alive := treeProject(t)
	setLive(t, root, "p1", council.LiveMeeting)
	w := do(t, s, http.MethodPost, base+"/tree/sync", "")
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"busy"`) {
		t.Fatalf("a meeting going on: %d %s", w.Code, w.Body)
	}
	*alive = false

	w = do(t, s, http.MethodPost, base+"/tree/sync", "")
	if w.Code != http.StatusOK {
		t.Fatalf("sync: %d %s", w.Code, w.Body)
	}
	view := decode[TreeView](t, w)
	if view.Branch != "develop" || view.Behind != 0 || view.Ahead != 0 || len(view.Settings) != 0 {
		t.Errorf("view = %+v", view)
	}
	if head := gitT(t, root, "symbolic-ref", "--short", "HEAD"); head != "develop" {
		t.Errorf("HEAD is %s", head)
	}
	roster, err := council.LoadRoster(layout.Roster(root))
	if err != nil || roster.Role("designer") == nil {
		t.Errorf("the working tree's roster lacks the designer: %v", err)
	}
	kept, err := council.LoadRoster(council.RosterOf(root, "p1"))
	if err != nil || kept.Role("designer") != nil || len(kept.Roles) != 3 {
		t.Errorf("plan p1 does not keep the roster it began with: %+v, %v", kept, err)
	}

	// Done again, nothing changes.
	if w := do(t, s, http.MethodPost, base+"/tree/sync", ""); w.Code != http.StatusOK {
		t.Errorf("again: %d %s", w.Code, w.Body)
	}
}

// A branch with commits the integration branch lacks is not switched from:
// their files would go from the folder. Nor is a change of the person's
// overwritten.
func TestTree_SyncRefused(t *testing.T) {
	s, root, base, _ := treeProject(t)
	write(t, root, "notes.md", "mine\n")
	gitT(t, root, "add", "notes.md")
	gitT(t, root, "commit", "--quiet", "-m", "my notes")
	w := do(t, s, http.MethodPost, base+"/tree/sync", "")
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"ahead"`) {
		t.Errorf("a commit of main's own: %d %s", w.Code, w.Body)
	}
	if view := decode[TreeView](t, do(t, s, http.MethodGet, base+"/tree", "")); view.Branch != "main" || view.Ahead != 1 {
		t.Errorf("view = %+v", view)
	}

	gitT(t, root, "reset", "--quiet", "--hard", "HEAD~1")
	write(t, root, ".ai/roster.yaml", meetingRoster+"\n# the person's own\n")
	w = do(t, s, http.MethodPost, base+"/tree/sync", "")
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"switch"`) {
		t.Errorf("a change of the person's: %d %s", w.Code, w.Body)
	}
	if data, _ := os.ReadFile(layout.Roster(root)); !strings.Contains(string(data), "the person's own") {
		t.Error("the person's change was lost")
	}
	if head := gitT(t, root, "symbolic-ref", "--short", "HEAD"); head != "main" {
		t.Errorf("HEAD is %s", head)
	}
}

// A project with no integration branch anywhere is not compared with one.
func TestTree_NoIntegrationBranch(t *testing.T) {
	newGit(t)
	s, root, base := added(t, nil)
	gitT(t, root, "init", "--quiet", "--initial-branch=main")
	gitT(t, root, "add", "-A")
	gitT(t, root, "commit", "--quiet", "-m", "start")
	view := decode[TreeView](t, do(t, s, http.MethodGet, base+"/tree", ""))
	if view.Branch != "main" || view.Known || view.Origin || view.Behind != 0 || len(view.Settings) != 0 {
		t.Errorf("view = %+v", view)
	}
	if w := do(t, s, http.MethodPost, base+"/tree/sync", ""); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"switch"`) {
		t.Errorf("sync: %d %s", w.Code, w.Body)
	}
}

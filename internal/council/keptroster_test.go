package council

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/layout"
)

// A plan keeps the roster it first ran with; going on with it does not
// overwrite it, though the project's roster changed in between.
func TestRun_KeepsTheRosterItBeganWith(t *testing.T) {
	root := t.TempDir()
	roster := mustRoster(t, testRoster)
	model := &table{answer: disputing(roster)}
	plan, err := Run(context.Background(), Options{Root: root, Brief: "Add a health endpoint.", Roster: roster, RosterSource: []byte(testRoster),
		Model: model, Repos: testRepos, Now: fixedNow})
	if err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, root, ".ai/state/council/"+plan.ID+"/"+KeptRosterFile); got != testRoster {
		t.Errorf("kept:\n%s", got)
	}
	if RosterOf(root, plan.ID) != KeptRoster(root, plan.ID) || RosterOf(root, "") != layout.Roster(root) || RosterOf(root, "no-such-plan") != layout.Roster(root) {
		t.Errorf("RosterOf: %s, %s", RosterOf(root, plan.ID), RosterOf(root, "no-such-plan"))
	}

	if _, err := Run(context.Background(), Options{Root: root, ID: plan.ID, Roster: roster, RosterSource: []byte("# another\n" + testRoster),
		Model: model, Repos: testRepos, Now: fixedNow}); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, root, ".ai/state/council/"+plan.ID+"/"+KeptRosterFile); got != testRoster {
		t.Errorf("going on overwrote the kept roster:\n%s", got)
	}
}

// KeepRosters keeps the project's roster for the plans that can go on and
// keep none: not for a plan that keeps one, one whose approval is done, or
// one with no state.
func TestKeepRosters(t *testing.T) {
	root := t.TempDir()
	if kept, err := KeepRosters(root); err != nil || len(kept) != 0 {
		t.Errorf("a project with no roster: %v, %v", kept, err)
	}
	write := func(rel, content string) {
		t.Helper()
		file := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(layout.RosterFile, testRoster)
	for _, id := range []string{"waiting", "keeps", "approved", "approving", "no-state"} {
		write(PlansDir+"/"+id+"/brief.md", "A brief.\n")
		if id != "no-state" {
			write(".ai/state/council/"+id+"/live.json", `{"state": "failed"}`)
		}
	}
	write(".ai/state/council/keeps/"+KeptRosterFile, "# its own\n")
	if err := WriteApproval(root, "approved", &ApprovalRecord{State: ApprovalDone}); err != nil {
		t.Fatal(err)
	}
	if err := WriteApproval(root, "approving", &ApprovalRecord{State: ApprovalFailed}); err != nil {
		t.Fatal(err)
	}

	kept, err := KeepRosters(root)
	slices.Sort(kept)
	if err != nil || !slices.Equal(kept, []string{"approving", "waiting"}) {
		t.Errorf("kept for %v, %v", kept, err)
	}
	if got := readFile(t, root, ".ai/state/council/waiting/"+KeptRosterFile); got != testRoster {
		t.Errorf("waiting keeps:\n%s", got)
	}
	if got := readFile(t, root, ".ai/state/council/keeps/"+KeptRosterFile); got != "# its own\n" {
		t.Errorf("a kept roster was overwritten:\n%s", got)
	}
	if exists(root, ".ai/state/council/approved/"+KeptRosterFile) || exists(root, ".ai/state/council/no-state/"+KeptRosterFile) {
		t.Error("a roster was kept for a plan that cannot go on")
	}
	if again, err := KeepRosters(root); err != nil || len(again) != 0 {
		t.Errorf("again: %v, %v", again, err)
	}
}

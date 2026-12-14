package council

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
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
	// The project has no roster file of its own here: the kept one is the
	// whole of it.
	if again, kept, err := PlanRoster(root, plan.ID); err != nil || !kept || !slices.Equal(again.IDs(), roster.IDs()) {
		t.Errorf("the plan's roster: %v, kept %v, %v", again, kept, err)
	}

	if _, err := Run(context.Background(), Options{Root: root, ID: plan.ID, Roster: roster, RosterSource: []byte("# another\n" + testRoster),
		Model: model, Repos: testRepos, Now: fixedNow}); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, root, ".ai/state/council/"+plan.ID+"/"+KeptRosterFile); got != testRoster {
		t.Errorf("going on overwrote the kept roster:\n%s", got)
	}
}

// A plan that goes on seats the roles it began with, each as it began, with
// the voice the project's roster gives it now; the rest of the roster is the
// project's: the limits raised on the settings page, another provider. A
// role the project's roster dropped keeps its own voice, unless the provider
// changed under it.
func TestPlanRoster(t *testing.T) {
	root := t.TempDir()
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
	began := `model: sonnet
limits:
  timeout_seconds: 600
roles:
  - id: owner
    title: Owner
    decides: true
    stance: You own the outcome.
    owns: [docs/product/]
  - id: builder
    title: Builder
    plans: true
    model: opus
    effort: max
    stance: You build it.
    owns: [docs/tech/]
`
	// A plan that keeps nothing meets with the project's roster.
	write(layout.RosterFile, began)
	if roster, kept, err := PlanRoster(root, "p1"); err != nil || kept || len(roster.Roles) != 2 {
		t.Fatalf("no roster kept: %+v, %v, %v", roster, kept, err)
	}
	write(".ai/state/council/p1/"+KeptRosterFile, began)

	// The settings page since: a role's model changed, the builder dropped,
	// two roles added, the limits raised.
	write(layout.RosterFile, `model: haiku
limits:
  timeout_seconds: 900
  writing_timeout_seconds: 3600
roles:
  - id: owner
    title: Product Owner
    model: sonnet
    stance: You answer for everything.
    owns: [docs/everything/]
  - id: designer
    title: Designer
    decides: true
    stance: You speak for the player.
  - id: lead
    title: Lead
    plans: true
    stance: You lead.
`)
	roster, kept, err := PlanRoster(root, "p1")
	if err != nil || !kept {
		t.Fatalf("kept %v, %v", kept, err)
	}
	if ids := roster.IDs(); len(ids) != 2 || ids[0] != "owner" || ids[1] != "builder" {
		t.Errorf("seated %v", ids)
	}
	owner, builder := roster.Role("owner"), roster.Role("builder")
	if owner.Title != "Owner" || owner.Stance != "You own the outcome." || !owner.Decides || owner.Owns[0] != "docs/product/" || owner.Model != "sonnet" {
		t.Errorf("the owner: %+v", owner)
	}
	if !builder.Plans || builder.Model != "opus" || builder.Effort != "max" {
		t.Errorf("the builder, dropped since, keeps its voice: %+v", builder)
	}
	if roster.Model != "haiku" || roster.Limits.TimeoutSeconds != 900 || roster.Limits.WritingTimeoutSeconds != 3600 {
		t.Errorf("the rest of the roster is not the project's: model %s, limits %+v", roster.Model, roster.Limits)
	}

	// Another provider: a role it gives no voice to speaks with the
	// roster's, since its own were the other vendor's words.
	write(layout.RosterFile, `provider: codex
effort: high
roles:
  - id: owner
    effort: minimal
    decides: true
    stance: s
  - id: lead
    plans: true
    stance: s
`)
	roster, _, err = PlanRoster(root, "p1")
	if err != nil {
		t.Fatal(err)
	}
	if owner, builder := roster.Role("owner"), roster.Role("builder"); roster.Provider != "codex" || owner.Effort != "minimal" || builder.Model != "" || builder.Effort != "high" {
		t.Errorf("on codex: provider %q, owner %+v, builder %+v", roster.Provider, owner, builder)
	}

	// A project roster gone: the kept one, whole. One that cannot be read
	// is said, by its file.
	if err := os.Remove(filepath.Join(root, filepath.FromSlash(layout.RosterFile))); err != nil {
		t.Fatal(err)
	}
	if roster, kept, err := PlanRoster(root, "p1"); err != nil || !kept || roster.Model != "sonnet" || roster.Role("builder").Model != "opus" {
		t.Errorf("no project roster: %+v, %v, %v", roster, kept, err)
	}
	write(layout.RosterFile, "roles: [")
	if _, _, err := PlanRoster(root, "p1"); err == nil || !strings.Contains(err.Error(), "roster.yaml") {
		t.Errorf("a roster that cannot be read: %v", err)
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

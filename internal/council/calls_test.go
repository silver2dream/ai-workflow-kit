package council

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	modelcalls "github.com/silver2dream/ai-workflow-kit/internal/calls"
	"github.com/silver2dream/ai-workflow-kit/internal/provider"
)

// fixedProvider stands in for a provider: it answers every question so.
type fixedProvider struct{ answer provider.Answer }

func (a fixedProvider) Name() string { return "claude" }
func (a fixedProvider) Ask(context.Context, provider.Request) (provider.Answer, error) {
	return a.answer, nil
}

// A meeting's call is on the record of model calls: the plan, the topic, the
// step and the role, what it used, and the file the meeting keeps what it was
// asked and answered in.
func TestSessionCallIsRecorded(t *testing.T) {
	root := t.TempDir()
	stateDir := filepath.Join(root, ".ai", "state", "council", "20261209-tennis")
	model := Asking{Providers: map[string]provider.Provider{"claude": fixedProvider{provider.Answer{Text: "# Scope", Usage: provider.Usage{InputTokens: 10, CachedTokens: 140000, OutputTokens: 900, USD: 0.4}}}}}
	s, err := newSession(model, Limits{Calls: 5, TimeoutSeconds: 60}, stateDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	s.roles = map[string]bool{"moderator": true, "skeptic": true, "product-owner": true}
	ctx := modelcalls.With(modelcalls.In(context.Background(), root), modelcalls.For{Source: modelcalls.SourceCouncil, Plan: "20261209-tennis"})

	if _, _, err := s.call(ctx, "topic scope-and-audience documents skeptic", Voice{Model: "sonnet", Effort: "high"}, "write it"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.call(ctx, "moderator sets the agenda", Voice{Model: "sonnet"}, "set it"); err != nil {
		t.Fatal(err)
	}
	all, err := modelcalls.Read(root, modelcalls.Query{}, nil)
	if err != nil || len(all) != 2 {
		t.Fatalf("read %d, %v", len(all), err)
	}
	doc := all[0]
	want := modelcalls.For{Source: modelcalls.SourceCouncil, Plan: "20261209-tennis", Topic: "scope-and-audience", Step: "topic scope-and-audience documents skeptic", Role: "skeptic"}
	if doc.For != want {
		t.Errorf("for = %+v", doc.For)
	}
	if doc.Provider != "claude" || doc.Model != "sonnet" || doc.Effort != "high" || doc.Usage.Cached != 140000 || doc.Usage.USD != 0.4 || doc.Status != modelcalls.StatusOK {
		t.Errorf("call = %+v usage %+v", doc, doc.Usage)
	}
	kept := ".ai/state/council/20261209-tennis/calls/001-topic-scope-and-audience-documents-skeptic.md"
	if doc.Prompt.Kept != kept || doc.Answer.Kept != kept {
		t.Errorf("kept at %+v, %+v", doc.Prompt, doc.Answer)
	}
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(kept))); err != nil {
		t.Errorf("the meeting's own file of the call: %v", err)
	}
	if agenda := all[1].For; agenda.Role != "moderator" || agenda.Topic != "" {
		t.Errorf("the moderator's call: %+v", agenda)
	}
	if _, err := os.Stat(modelcalls.BodiesDir(root)); err == nil {
		t.Error("the meeting's calls were copied into the bodies")
	}
}

// A step that names no role, as the owner's review names the owner's words,
// is the role the caller says: the deciding role's, on the record.
func TestSessionCall_TheRoleTheCallerSays(t *testing.T) {
	root := t.TempDir()
	stateDir := filepath.Join(root, ".ai", "state", "council", "20261208-three-js")
	s, err := newSession(Asking{Providers: map[string]provider.Provider{"claude": fixedProvider{provider.Answer{Text: "{}"}}}}, Limits{Calls: 5, TimeoutSeconds: 60}, stateDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	s.roles = map[string]bool{"moderator": true, "product-owner": true, "tech-lead": true}
	ctx := modelcalls.With(modelcalls.In(context.Background(), root), modelcalls.For{Source: modelcalls.SourceCouncil, Plan: "20261208-three-js"})
	if _, _, err := s.call(modelcalls.With(ctx, modelcalls.For{Role: "product-owner"}), "owner W3, W4, W5 review", Voice{Model: "sonnet"}, "review"); err != nil {
		t.Fatal(err)
	}
	// A step that names its role keeps it.
	if _, _, err := s.call(ctx, "owner W3, W4, W5 documents tech-lead", Voice{Model: "sonnet"}, "reread"); err != nil {
		t.Fatal(err)
	}
	all, err := modelcalls.Read(root, modelcalls.Query{}, nil)
	if err != nil || len(all) != 2 {
		t.Fatalf("read %d, %v", len(all), err)
	}
	if all[0].For.Role != "product-owner" || all[1].For.Role != "tech-lead" {
		t.Errorf("roles %q and %q", all[0].For.Role, all[1].For.Role)
	}
}

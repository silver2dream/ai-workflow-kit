package council

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	modelcalls "github.com/silver2dream/ai-workflow-kit/internal/calls"
	"github.com/silver2dream/ai-workflow-kit/internal/provider"
)

// tableProvider asks the table as a provider is asked: through Asking, and so
// through the record of model calls, as a meeting asks a real model.
type tableProvider struct{ t *table }

func (tableProvider) Name() string { return "claude" }
func (p tableProvider) Ask(ctx context.Context, req provider.Request) (provider.Answer, error) {
	text, err := p.t.Ask(ctx, Voice{Model: req.Model, Effort: req.Effort}, req.Prompt)
	return provider.Answer{Text: text, Usage: provider.Usage{InputTokens: 10, OutputTokens: 20, USD: 0.01}}, err
}

// Every step a meeting asks under has its kind, and a step asked again, or
// for what its answer left undone, says so.
func TestStepOf(t *testing.T) {
	for step, want := range map[string]modelcalls.Step{
		"moderator sets the agenda":                                     {Kind: KindAgenda},
		"sources read":                                                  {Kind: KindSources},
		"sources read after the owner W3, W4":                           {Kind: KindSources},
		"topic scope owner proposes":                                    {Kind: KindProposal},
		"topic scope skeptic speaks":                                    {Kind: KindSpeech},
		"topic scope moderator picks the disputes":                      {Kind: KindDisputes},
		"topic scope dispute 2 round 1":                                 {Kind: KindDispute},
		"topic scope moderator sums up":                                 {Kind: KindSummary},
		"topic scope decision":                                          {Kind: KindDecision},
		"topic scope documents architect":                               {Kind: KindDocuments},
		"topic scope documents revised architect":                       {Kind: KindRevision},
		"topic scope rules check architect":                             {Kind: KindRules},
		"topic scope rules recheck architect":                           {Kind: KindRules},
		"topic scope game data revised designer":                        {Kind: KindData},
		"owner W3, W4, W5 review":                                       {Kind: KindReview},
		"owner W3 documents architect":                                  {Kind: KindReread},
		"owner W3, W4 documents revised architect":                      {Kind: KindRereadRevision},
		"owner W3 rules check architect":                                {Kind: KindRules},
		"work list planner":                                             {Kind: KindWorkList},
		"work list after the owner W1 W2 planner":                       {Kind: KindWorkList},
		"work list review skeptic":                                      {Kind: KindWorkListReview},
		"work list revised planner":                                     {Kind: KindWorkListRevised},
		"topic scope skeptic speaks (again)":                            {Kind: KindSpeech, Again: true},
		"owner W3, W4 documents architect (the rest)":                   {Kind: KindReread, Rest: true},
		"owner W3, W4 documents architect (the rest) (again)":           {Kind: KindReread, Rest: true, Again: true},
		"something no meeting asks":                                     {Kind: KindOther},
		"owner W3, W4, W5, W6, W7, W8, W9, W10 documents product-owner": {Kind: KindReread},
	} {
		if got := StepOf(step); got != want {
			t.Errorf("%q: %+v, want %+v", step, got, want)
		}
	}
	// A call that is not a meeting's is of its role, or of the part of
	// awkit that asked.
	if got := CallStep(modelcalls.Record{For: modelcalls.For{Source: modelcalls.SourceEngine, Role: "implementer"}}); got.Kind != "implementer" {
		t.Errorf("an engine's call: %+v", got)
	}
	if got := CallStep(modelcalls.Record{For: modelcalls.For{Source: modelcalls.SourceLessons}}); got.Kind != modelcalls.SourceLessons {
		t.Errorf("a call of no role: %+v", got)
	}
}

// What showDocument writes, documentsIn reads back: which documents a
// question carried, how much of each, and whether it was cut short.
func TestShownDocuments(t *testing.T) {
	var b strings.Builder
	b.WriteString("Your documents as they stand:\n")
	showDocument(&b, "docs/a.md", "", "# A\n\nThe first.\n", false)
	showDocument(&b, "docs/b.md", "owner: architect; written in this meeting", "# B\n===== not a heading\n", true)
	b.WriteString("\n===== docs/fake.md\nnot ended, so no document\n\nYour task now: …\n")
	showDocument(&b, "docs/a.md", "skeptic's", "# A\n", false)
	got := documentsIn(b.String())
	want := []modelcalls.File{{Path: "docs/a.md", Bytes: len("# A\n\nThe first.\n") + len("# A\n")}, {Path: "docs/b.md", Bytes: len("# B\n===== not a heading\n"), Cut: true}}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("documentsIn = %+v, want %+v", got, want)
	}
	if got := documentsIn("No document at all."); len(got) != 0 {
		t.Errorf("a question with none: %+v", got)
	}
}

// Every place the council shows a document in a question shows it through
// showDocument: a new one that writes its own heading would carry documents
// the record of model calls does not see.
func TestShownDocuments_OneWriter(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || name == "shown.go" {
			continue
		}
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), `"=====`) || strings.Contains(string(data), "cut here") {
			t.Errorf("%s shows a document its own way: use showDocument", name)
		}
	}
}

// A meeting's call says on the record what its question carried, and what
// became of its answer: the documents an answer changed, and an answer that
// could not be used, with why.
// whoSpoke checks who spoke on each call of a meeting's record: a role at
// the table, the moderator, or the reader, who reads what was written
// against the rules and the sources, whosever the documents are. It returns
// how many times the reader did.
func whoSpoke(t *testing.T, roster *Roster, all []modelcalls.Record) int {
	t.Helper()
	seated := map[string]bool{Moderator: true, Reader: true}
	for _, id := range roster.IDs() {
		seated[id] = true
	}
	read := 0
	for _, r := range all {
		if !seated[r.For.Role] {
			t.Errorf("%s spoke as %q", r.For.Step, r.For.Role)
		}
		reader := strings.Contains(r.For.Step, " rules check ") || strings.Contains(r.For.Step, " rules recheck ") || strings.HasPrefix(r.For.Step, "sources read")
		if reader != (r.For.Role == Reader) {
			t.Errorf("%s spoke as %q", r.For.Step, r.For.Role)
		}
		if reader {
			read++
		}
		if strings.HasPrefix(r.For.Step, "moderator ") && r.For.Role != Moderator {
			t.Errorf("%s spoke as %q", r.For.Step, r.For.Role)
		}
	}
	return read
}

// A meeting held to the project's rules: the reader reads each role's
// documents against them, and the record says the reader did, not the role
// whose documents they are.
func TestSession_TheReaderOnRecord(t *testing.T) {
	root := t.TempDir()
	roster := mustRoster(t, repoRoster)
	model := &table{answer: following(roster)}
	plan, err := Run(context.Background(), Options{Root: root, Brief: "Add a health endpoint.", Roster: roster,
		Model: Asking{Providers: map[string]provider.Provider{"claude": tableProvider{model}}}, Repos: testRepos, Rules: projectRules(), Now: fixedNow})
	if err != nil {
		t.Fatal(err)
	}
	all, err := modelcalls.Read(root, modelcalls.Query{Plan: plan.ID}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if read := whoSpoke(t, roster, all); read == 0 {
		t.Error("the reader read nothing in the meeting")
	}
}

func TestSession_TheRecordOfACall(t *testing.T) {
	root := t.TempDir()
	roster := mustRoster(t, testRoster)
	putFile(t, root, "docs/qa/risks.md", "# Risks\n\nThe database can be down.\nThe disk can fill up.\n")
	base := agreeable(roster)
	asked := 0
	model := &table{answer: func(c call) (string, error) {
		if c.Step == "documents" && c.Role == "skeptic" && strings.Contains(c.Prompt, restAsked) {
			return "<<<UNCHANGED docs/qa/risks.md>>>\n", nil
		}
		if c.Step == "documents" && c.Role == "skeptic" {
			asked++
			if asked == 1 {
				return "I see nothing to change.", nil // no document: asked again whole
			}
			return edit("docs/qa/risks.md", "The database can be down.", "The database can be down, and the cache with it.") +
				edit("docs/qa/risks.md", "The disk is full.", "x"), nil
		}
		return base(c)
	}}
	plan, err := runPlan(t, root, roster, Asking{Providers: map[string]provider.Provider{"claude": tableProvider{model}}}, "Add a health endpoint.")
	if err != nil {
		t.Fatal(err)
	}
	all, err := modelcalls.Read(root, modelcalls.Query{Plan: plan.ID}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var steps []string
	byStep := map[string]modelcalls.Record{}
	for _, r := range all {
		if strings.Contains(r.For.Step, "documents skeptic") {
			steps = append(steps, r.For.Step)
			byStep[r.For.Step] = r
		}
	}
	first, again, rest := byStep["topic scope documents skeptic"], byStep["topic scope documents skeptic (again)"], byStep["topic scope documents skeptic (the rest)"]
	if len(steps) != 3 || first.ID == "" || again.ID == "" || rest.ID == "" {
		t.Fatalf("the skeptic's calls: %v", steps)
	}
	// The question carried the skeptic's document as it stood.
	if len(first.Files) == 0 || first.Files[0].Path != "docs/qa/risks.md" || first.Files[0].Bytes != len("# Risks\n\nThe database can be down.\nThe disk can fill up.\n") {
		t.Errorf("what the question carried: %+v", first.Files)
	}
	// The first answer could not be used, and says why.
	if o := first.Outcome; o == nil || o.Used || !strings.Contains(o.Why, "the answer holds no document") {
		t.Errorf("the first answer: %+v", first.Outcome)
	}
	// The second was used: one change made, one not.
	if o := again.Outcome; o == nil || !o.Used || len(o.Files) != 1 || o.Files[0] != (modelcalls.FileOut{Path: "docs/qa/risks.md", Did: modelcalls.DidChanged, Changes: 1, NotMade: 1}) {
		t.Errorf("the second answer: %+v", again.Outcome)
	}
	// Asked for the rest, it left the document as it was.
	if o := rest.Outcome; o == nil || !o.Used || len(o.Files) != 1 || o.Files[0].Did != modelcalls.DidUnchanged {
		t.Errorf("the rest: %+v", rest.Outcome)
	}
	// Every call of the meeting is of the plan, and its outcome is said.
	for _, r := range all {
		if r.Status == modelcalls.StatusOK && r.Outcome == nil {
			t.Errorf("%s says nothing of what became of its answer", r.For.Step)
		}
	}
	whoSpoke(t, roster, all)
	if _, err := os.Stat(filepath.Join(root, ".ai", "state", "calls")); err != nil {
		t.Error(err)
	}
}

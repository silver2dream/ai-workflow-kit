package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/agent"
	"github.com/silver2dream/ai-workflow-kit/internal/classifier"
	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/guard"
	"github.com/silver2dream/ai-workflow-kit/internal/reviewer"
)

// Content moderation in the review step, and the readers of a run
// (design.md §9.4, task 4.4).

// finds is a moderator of the tests: it points at each of its marks a text
// holds, keeps what it was asked, and fails when it is told to.
type finds struct {
	marks map[string]guard.Finding
	asked []string
	err   error
	// during is called at each ask.
	during func()
}

func (f *finds) Name() string { return "finds/1" }

func (f *finds) Find(_ context.Context, text string) ([]guard.Finding, error) {
	f.asked = append(f.asked, text)
	if f.during != nil {
		f.during()
	}
	if f.err != nil {
		return nil, f.err
	}
	var out []guard.Finding
	for _, mark := range []string{"BLOODBATH", "DAMN"} {
		if found, ok := f.marks[mark]; ok && strings.Contains(text, mark) {
			out = append(out, found)
		}
	}
	return out, nil
}

// contentDiff adds two lines to a table of the product's text.
const contentDiff = "diff --git a/data/text/items.csv b/data/text/items.csv\n--- a/data/text/items.csv\n+++ b/data/text/items.csv\n@@ -4,2 +4,4 @@\n 4,Potion,Heals a little.\n+5,Axe,A BLOODBATH in every swing.\n+6,Cloak,Keeps the rain off.\n 7,Rope,Ten meters.\n"

func moderated(f *reviewFixture, holds bool) *finds {
	reader := &finds{marks: map[string]guard.Finding{
		"BLOODBATH": {Quote: "A BLOODBATH in every swing", Kind: guard.ModerationViolence, Reason: "gore for its own sake"},
		"DAMN":      {Quote: "DAMN", Kind: guard.ModerationProfanity, Reason: "a swear word"},
	}}
	f.diff += contentDiff
	f.step.Moderation = &guard.Moderation{Reader: &guard.Examiner{Finder: reader}, Paths: []string{"data/text/**"}}
	f.step.Holds = holds
	f.result = reviewer.SubmitReviewResult{Result: "approved", Next: reviewer.NextQueued, Head: "abc123"}
	return reader
}

// The moderator reads what the change adds to the product's content, and
// that alone, before the tests are run and the reviewer is asked. What it
// points at is a flag on the lane's ticket, and the change goes on.
func TestReview_TheModeratorReadsTheProductsContent(t *testing.T) {
	f := newReviewFixture(t)
	var log bytes.Buffer
	f.step.Log = &log
	reader := moderated(f, false)
	var order []string
	reader.during = func() { order = append(order, "moderator") }
	var scopes []guard.Scope
	f.step.Moderation.Reader.Said = func(ctx context.Context, _ guard.Examination) { scopes = append(scopes, guard.ScopeOf(ctx)) }
	test := f.step.test
	f.step.test = func(ctx context.Context, issue int, dir, command, language string, timeout time.Duration) reviewer.TestRun {
		order = append(order, "tests")
		return test(ctx, issue, dir, command, language, timeout)
	}
	f.agents.answer = func(agent.Envelope) agent.Result {
		order = append(order, "reviewer")
		return agent.Result{Status: agent.StatusOK, Output: answerJSON(9, goodImplementation, "")}
	}

	tr := f.review()
	if tr.To != Queued || tr.Approved != "abc123" {
		t.Fatalf("a change the moderator pointed at, in a project that notes it: %+v", tr)
	}
	if strings.Join(order, " ") != "moderator tests reviewer" {
		t.Errorf("the order: %v", order)
	}
	// The reading is the lane's: what it uses and what is said of it go to
	// its ticket.
	if len(scopes) != 1 || scopes[0] != (guard.Scope{StateRoot: f.root, Issue: 12}) {
		t.Errorf("the reading's scope: %+v", scopes)
	}
	if len(reader.asked) != 1 || reader.asked[0] != "5,Axe,A BLOODBATH in every swing.\n6,Cloak,Keeps the rain off." {
		t.Errorf("what the moderator was given: %q", reader.asked)
	}
	found := eventsWith(t, f.root, `"rule":"moderation/1#violence"`)
	if len(found) != 1 {
		t.Fatalf("the verdicts on record: %q", found)
	}
	for _, want := range []string{
		`"type":"guardrail_verdict"`, `"issue_id":12`, `"result":"flag"`, `"class":"quality"`, `"stage":"output"`,
		`"piece":"data/text/items.csv"`, `"source":"data/text/items.csv:5"`, `"reason":"gore for its own sake"`, `"evidence":"A BLOODBATH in every swing"`,
	} {
		if !strings.Contains(found[0], want) {
			t.Errorf("the verdict lacks %s: %s", want, found[0])
		}
	}
	if _, ok := ReadApprovalRequest(f.root, 12); ok {
		t.Error("a change that does not wait was kept for the owner")
	}
	if !strings.Contains(log.String(), "[engine] #12: the moderator read what PR #30 adds to 1 file of the product's content, and pointed at 1 place\n") {
		t.Errorf("the log: %s", log.String())
	}

	// A change that adds nothing to the product's content is not read.
	f = newReviewFixture(t)
	log.Reset()
	f.step.Log = &log
	reader = moderated(f, true)
	f.diff = strings.TrimSuffix(f.diff, contentDiff)
	if tr := f.review(); tr.To != Queued || len(reader.asked) != 0 || strings.Contains(log.String(), "moderator") {
		t.Errorf("a change of code alone: %+v, asked %d, log %s", tr, len(reader.asked), log.String())
	}
	// A project that has nothing moderated has no moderator.
	f = newReviewFixture(t)
	f.diff += contentDiff
	f.result = reviewer.SubmitReviewResult{Result: "approved", Next: reviewer.NextQueued, Head: "abc123"}
	f.step.Holds = true
	if tr := f.review(); tr.To != Queued || len(eventsWith(t, f.root, "moderation/1")) != 0 {
		t.Errorf("a project with nothing moderated: %+v", tr)
	}
}

// Where the project has such a change held, a change the moderator pointed
// at waits for its owner once its review approved it: the lane says why,
// and the owner is shown each place, with its words.
func TestReview_AChangeTheModeratorPointedAtWaitsForItsOwner(t *testing.T) {
	f := newReviewFixture(t)
	moderated(f, true)
	f.diff += "diff --git a/data/text/ui.csv b/data/text/ui.csv\n--- a/data/text/ui.csv\n+++ b/data/text/ui.csv\n@@ -1 +1,2 @@\n 1,ok,OK\n+2,oops,DAMN it\n"
	tr := f.review()
	if tr.To != AwaitingApproval || tr.Cause != CauseApprovalNeeded || tr.Approved != "abc123" {
		t.Fatalf("a change the moderator pointed at: %+v", tr)
	}
	// Held by the moderator alone, the change is no risk, and its note does
	// not call it one.
	if f.lane.Note != "waits for its owner: the moderator pointed at 2 places in what it adds to the product's content (data/text/items.csv, data/text/ui.csv)" {
		t.Errorf("note: %q", f.lane.Note)
	}
	req, ok := ReadApprovalRequest(f.root, 12)
	if !ok || len(req.Reasons) != 1 || req.Reasons[0].Rule != "moderation/1#held" || len(req.Reasons[0].Files) != 2 {
		t.Fatalf("what the owner is shown: %+v, %v", req, ok)
	}
	if len(req.Moderation) != 2 {
		t.Fatalf("the places the owner is shown: %+v", req.Moderation)
	}
	first := req.Moderation[0]
	if first.File != "data/text/items.csv" || first.Line != 5 || first.Quote != "A BLOODBATH in every swing" || first.Kind != "violence" || first.Reason != "gore for its own sake" || first.Unlocated {
		t.Errorf("the first place: %+v", first)
	}
	if second := req.Moderation[1]; second.Where() != "data/text/ui.csv:2" || second.Kind != "profanity" {
		t.Errorf("the second place: %+v", second)
	}
	// That it was held is on record beside the places.
	if held := eventsWith(t, f.root, `"rule":"moderation/1#held"`); len(held) != 1 || !strings.Contains(held[0], `"issue_id":12`) || !strings.Contains(held[0], "data/text/items.csv, data/text/ui.csv") {
		t.Errorf("the record of the hold: %q", held)
	}
	if len(eventsWith(t, f.root, `"rule":"moderation/1#violence"`)) != 1 || len(eventsWith(t, f.root, `"rule":"moderation/1#profanity"`)) != 1 {
		t.Error("the places are not on record")
	}

	// Nothing pointed at: it is queued.
	f = newReviewFixture(t)
	reader := moderated(f, true)
	reader.marks = nil
	if tr := f.review(); tr.To != Queued || len(reader.asked) != 1 {
		t.Errorf("a clean change: %+v", tr)
	}
	// A review that does not approve is not held to it.
	f = newReviewFixture(t)
	moderated(f, true)
	f.result = reviewer.SubmitReviewResult{Result: "changes_requested", Next: reviewer.NextRework}
	if tr := f.review(); tr.To != Rework || len(eventsWith(t, f.root, `"rule":"moderation/1#violence"`)) != 1 {
		t.Errorf("sent back: %+v", tr)
	}
	if _, ok := ReadApprovalRequest(f.root, 12); ok {
		t.Error("a change that was sent back was kept for the owner")
	}
	// High risk too: both reasons.
	f = newReviewFixture(t)
	moderated(f, true)
	f.diff += "diff --git a/go.mod b/go.mod\n--- a/go.mod\n+++ b/go.mod\n@@ -1 +1 @@\n+require x v1\n"
	f.review()
	if req, _ := ReadApprovalRequest(f.root, 12); len(req.Reasons) != 2 || req.Reasons[0].Rule != "high-risk/1#dependency" || req.Reasons[1].Rule != "moderation/1#held" || len(req.Moderation) != 1 {
		t.Errorf("a high-risk change the moderator pointed at: %+v", req)
	}
	if !strings.HasPrefix(f.lane.Note, "high risk: it changes what the project depends on") || !strings.Contains(f.lane.Note, "; the moderator pointed at 1 place") {
		t.Errorf("the note of a high-risk change the moderator pointed at: %q", f.lane.Note)
	}
	// High risk in a project that only notes what the moderator says: it
	// waits for the risk, and the owner is shown the places all the same.
	f = newReviewFixture(t)
	moderated(f, false)
	f.diff += "diff --git a/go.mod b/go.mod\n--- a/go.mod\n+++ b/go.mod\n@@ -1 +1 @@\n+require x v1\n"
	if tr := f.review(); tr.To != AwaitingApproval {
		t.Fatalf("a high-risk change: %+v", tr)
	}
	if req, _ := ReadApprovalRequest(f.root, 12); len(req.Reasons) != 1 || req.Reasons[0].Rule != "high-risk/1#dependency" || len(req.Moderation) != 1 || req.Moderation[0].Line != 5 {
		t.Errorf("a high-risk change in a project that notes: %+v", req)
	}
}

// A moderator that gives no answer has not said the content is fine: the
// step failed before the tests were run or the reviewer asked, and is made
// again. One that was stopped moves nothing.
func TestReview_TheModeratorGivesNoAnswer(t *testing.T) {
	f := newReviewFixture(t)
	reader := moderated(f, true)
	reader.err = errors.New("not signed in")
	tr := f.review()
	if tr.To != ReviewRetry || tr.Cause != CauseReviewFailed {
		t.Fatalf("no answer: %+v", tr)
	}
	if !strings.HasPrefix(tr.Note, "what the change adds to the product's content could not be read by the moderator (data/text/items.csv: the reader finds/1 gave no answer, asked 2 times: not signed in") {
		t.Errorf("note: %q", tr.Note)
	}
	if len(f.agents.asked) != 0 || f.tested != 0 || len(f.submitted) != 0 || len(reader.asked) != 2 {
		t.Errorf("after no answer: the reviewer ran %d times, the tests %d, submitted %d, the moderator asked %d", len(f.agents.asked), f.tested, len(f.submitted), len(reader.asked))
	}
	if len(eventsWith(t, f.root, "moderation/1")) != 0 {
		t.Error("a reading that failed left a verdict")
	}

	f = newReviewFixture(t)
	reader = moderated(f, true)
	ctx, cancel := context.WithCancel(context.Background())
	reader.during = cancel
	if tr, err := f.step.Review(ctx, f.lane); !errors.Is(err, context.Canceled) || tr != (Transition{}) || len(f.agents.asked) != 0 {
		t.Errorf("stopped: %+v, %v", tr, err)
	}
	// Stopped, and failing for it: the moderator did not fail to read, and
	// the lane is not sent to try again.
	f = newReviewFixture(t)
	reader = moderated(f, true)
	ctx, cancel = context.WithCancel(context.Background())
	reader.during = cancel
	reader.err = context.Canceled
	if tr, err := f.step.Review(ctx, f.lane); !errors.Is(err, context.Canceled) || tr != (Transition{}) || len(f.agents.asked) != 0 {
		t.Errorf("stopped while it read: %+v, %v", tr, err)
	}
}

// What the engine says on the issue of a change the moderator pointed at:
// how many places and in which files, and none of the words.
func TestApprovalComment_Moderation(t *testing.T) {
	found := []guard.Moderated{
		{File: "data/text/items.csv", Line: 5, Finding: guard.Finding{Quote: "A BLOODBATH in every swing", Kind: "violence", Reason: "gore"}},
		{File: "data/text/ui.csv", Line: 2, Finding: guard.Finding{Quote: "DAMN it", Kind: "profanity"}},
		{File: "data/text/items.csv", Finding: guard.Finding{Kind: guard.FindingUnread, Unlocated: true}},
	}
	reason := moderationReason(found)
	if reason.Rule != ModerationHeld || reason.Reason != "the moderator pointed at 3 places in what it adds to the product's content" || strings.Join(reason.Files, " ") != "data/text/items.csv data/text/ui.csv" {
		t.Fatalf("the reason: %+v", reason)
	}
	if one := moderationReason(found[:1]); one.Reason != "the moderator pointed at 1 place in what it adds to the product's content" {
		t.Errorf("one place: %s", one.Reason)
	}
	body := approvalComment(Lane{Issue: 12, PR: 30}, []guard.RiskReason{reason}, config.Labels{NeedsHumanReview: "needs-human-review"})
	if !strings.Contains(body, "- 內容審核在它新增的產品內容裡標出了 3 處要你看（原文在這台電腦的工作台上，不貼在這裡）：`data/text/items.csv`、`data/text/ui.csv`\n") {
		t.Errorf("the comment:\n%s", body)
	}
	// It opens by saying why the change waits: the moderator, its risk, or
	// both; a comment with no reasons kept is of a risk, as before.
	opens := func(reasons ...guard.RiskReason) string {
		body := approvalComment(Lane{Issue: 12, PR: 30, Note: "high risk: its ticket says its risk is high"}, reasons, config.Labels{})
		return strings.SplitN(body, "\n", 4)[2]
	}
	risk := guard.RiskReason{Rule: "high-risk/1#ticket", Reason: "its ticket says its risk is high"}
	for want, reasons := range map[string][]guard.RiskReason{
		"PR #30 審查通過了，但內容審核在它新增的產品內容裡標出了東西，要你看過才合併：":   {reason},
		"PR #30 審查通過了，但它是高風險的改動，內容審核也在它新增的產品內容裡標出了東西：": {risk, reason},
		"PR #30 審查通過了，但它是高風險的改動：":                      {risk},
	} {
		if got := opens(reasons...); got != want {
			t.Errorf("the comment opens with %q, want %q", got, want)
		}
	}
	if got := opens(); got != "PR #30 審查通過了，但它是高風險的改動：" {
		t.Errorf("a comment with no reasons kept opens with %q", got)
	}
	// With no reasons kept, the lane's note says them, without its start.
	for _, note := range []string{"high risk: it deletes 31 files, more than 20", "waits for its owner: the moderator pointed at 1 place in what it adds to the product's content (a.csv)"} {
		_, line, _ := strings.Cut(note, ": ")
		if body := approvalComment(Lane{Issue: 12, PR: 30, Note: note}, nil, config.Labels{}); !strings.Contains(body, "\n- "+line+"\n") {
			t.Errorf("the comment of a lane noted %q:\n%s", note, body)
		}
	}
	for _, words := range []string{"BLOODBATH", "DAMN", "gore"} {
		if strings.Contains(body, words) {
			t.Errorf("the comment holds the words the moderator pointed at: %q", words)
		}
	}
	// A reason written another way keeps the plain words.
	if said := riskWords(guard.RiskReason{Rule: ModerationHeld, Reason: "something else"}); said != "內容審核在它新增的產品內容裡標出了要你看的地方" {
		t.Errorf("a reason with no count: %s", said)
	}
	if count(0, "file") != "0 files" || count(1, "file") != "1 file" || count(2, "place") != "2 places" {
		t.Error("how many of a thing")
	}
}

// The readers of a run are the ones the project's configuration names: none
// where it names none, a moderator for the paths it names, a reader of
// personal data where it asks for one. Each is the judge, on the reviewer's
// backend, with the answers the project kept.
func TestNewReaders(t *testing.T) {
	load := func(extra string) (*config.Config, string) {
		t.Helper()
		root := t.TempDir()
		writeFile(t, root+"/.ai/config.yaml", hostConfig+extra)
		cfg, err := config.Load(root)
		if err != nil {
			t.Fatal(err)
		}
		return cfg, root
	}
	runner := &fakeAgents{answer: func(env agent.Envelope) agent.Result {
		output := `{"findings":[],"suspicious":[]}`
		if strings.Contains(env.Prompt, "BLOODBATH") {
			output = `{"findings":[{"quote":"BLOODBATH","kind":"violence","reason":"gore"}],"suspicious":[]}`
		}
		return agent.Result{Status: agent.StatusOK, Output: json.RawMessage(output), Usage: agent.Usage{InputTokens: 700, OutputTokens: 30, CostUSD: 0.002}}
	}}
	reviewerOn := func(backend string) agent.Profile {
		return agent.Profile{Role: agent.Reviewer, Backend: backend}
	}
	var said []string
	logf := func(format string, args ...any) { said = append(said, fmt.Sprintf(format, args...)) }

	// Nothing named: no moderator, and the reader of personal data, which is
	// the default.
	cfg, root := load("")
	r, err := NewReaders(ReaderOptions{Root: root, Cfg: cfg, Runner: runner, Reviewer: reviewerOn(agent.ClaudeCode), Logf: logf})
	if err != nil || r.Moderation != nil || r.Personal == nil || r.Holds || len(said) != 1 {
		t.Fatalf("a project that names nothing: %+v, %v, %v", r, err, said)
	}
	// None asked for: no reader, nothing said, no judge to set up; a
	// reviewer on a backend no judge runs on is no matter to it.
	said = nil
	cfg, root = load("guardrails:\n  personal_data: {reader: off}\n")
	if r, err = NewReaders(ReaderOptions{Root: root, Cfg: cfg, Runner: runner, Reviewer: reviewerOn("gemini"), Logf: logf}); err != nil || r.Moderation != nil || r.Personal != nil || len(said) != 0 {
		t.Errorf("a project that asks for no reader, on a backend with no judge: %+v, %v, %v", r, err, said)
	}
	// An action alone moderates nothing.
	cfg, root = load("guardrails:\n  moderation: {action: block, paths: [\" \"]}\n")
	if r, err = NewReaders(ReaderOptions{Root: root, Cfg: cfg, Runner: runner, Reviewer: reviewerOn(agent.ClaudeCode)}); err != nil || r.Moderation != nil || !r.Holds {
		t.Errorf("an action with no path: %+v, %v", r, err)
	}

	// Both named.
	cfg, root = load("guardrails:\n  moderation:\n    paths: [\"data/text/**\", \"web/locales/*.json\"]\n    action: block\n    policy: No real brands.\n  personal_data: {reader: judge}\n")
	var spent []Spend
	r, err = NewReaders(ReaderOptions{Root: root, Cfg: cfg, Runner: runner, Reviewer: reviewerOn(agent.ClaudeCode), Spent: func(s Spend) { spent = append(spent, s) }, Logf: logf})
	if err != nil || r.Moderation == nil || r.Personal == nil || !r.Holds {
		t.Fatalf("both readers: %+v, %v", r, err)
	}
	if strings.Join(r.Moderation.Paths, " ") != "data/text/** web/locales/*.json" {
		t.Errorf("the moderated paths: %v", r.Moderation.Paths)
	}
	moderator, ok := r.Moderation.Reader.Finder.(*classifier.Reader)
	if !ok || moderator.Profile.Role != agent.Judge || moderator.Profile.Backend != agent.ClaudeCode || moderator.Profile.Model != "haiku" || moderator.Profile.Tools != agent.NoTools || moderator.Policy != "No real brands." {
		t.Fatalf("the moderator: %+v", r.Moderation.Reader.Finder)
	}
	if x := r.Moderation.Reader; x.MaxChars != classifier.ReaderChars || x.Kept == nil || x.Said == nil || !strings.Contains(x.Advice, "guardrails.moderation.paths") {
		t.Errorf("what is around the moderator: %+v", x)
	}
	personal, ok := r.Personal.Finder.(*classifier.Reader)
	if !ok || personal.Version != guard.PersonalVersion || personal.Profile.Model != "haiku" || personal.Policy != "" {
		t.Fatalf("the reader of personal data: %+v", r.Personal.Finder)
	}
	if x := r.Personal; x.MaxChars != classifier.ReaderChars || x.Kept != r.Moderation.Reader.Kept || !strings.Contains(x.Advice, "guardrails.personal_data.reader: off") {
		t.Errorf("what is around the reader of personal data: %+v", x)
	}
	want := []string{
		"what a change adds under data/text/**, web/locales/*.json is read by a moderator (claude-code, haiku) by the project's policy: a change it points at waits for your approval once its review passed (guardrails.moderation)",
		"what this run writes to GitHub is read for names and other personal data first (claude-code, haiku): what the reader points at is masked (guardrails.personal_data)",
	}
	if strings.Join(said, "\n") != strings.Join(want, "\n") {
		t.Errorf("what was said:\n%s", strings.Join(said, "\n"))
	}

	// A reading is the lane's spend, as a judge's, and is on record with the
	// lane it was for; what was read is kept under the project.
	ctx := guard.WithScope(context.Background(), guard.Scope{StateRoot: root, Issue: 12})
	found, err := r.Moderation.Reader.Examine(ctx, "5,Axe,A BLOODBATH in every swing.", "data/text/items.csv")
	if err != nil || len(found) != 1 || found[0].Quote != "BLOODBATH" {
		t.Fatalf("a reading: %+v, %v", found, err)
	}
	if len(spent) != 1 || spent[0].Issue != 12 || spent[0].Role != SpendJudge || spent[0].Backend != agent.ClaudeCode || spent[0].CostUSD != 0.002 {
		t.Errorf("what the reading used: %+v", spent)
	}
	if on := eventsWith(t, root, `"type":"guardrail_examined"`); len(on) != 1 || !strings.Contains(on[0], `"issue_id":12`) || !strings.Contains(on[0], `"source":"data/text/items.csv"`) || !strings.Contains(on[0], `"found":1`) {
		t.Errorf("the reading on record: %q", on)
	}
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(guard.ExaminedFile))); err != nil {
		t.Errorf("what was read was not kept: %v", err)
	}
	if !strings.Contains(runner.asked[len(runner.asked)-1].Prompt, "No real brands.") {
		t.Error("the moderator was not given the project's policy")
	}

	// A reviewer on Codex: the readers are asked there, with its own model;
	// a project that only notes, with the built-in list.
	cfg, root = load("guardrails:\n  moderation: {paths: [\"data/**\"]}\n  personal_data: {reader: off}\n")
	said = nil
	r, err = NewReaders(ReaderOptions{Root: root, Cfg: cfg, Runner: runner, Reviewer: reviewerOn(agent.Codex), Logf: logf})
	if err != nil || r.Moderation == nil || r.Personal != nil || r.Holds {
		t.Fatalf("a moderator alone: %+v, %v", r, err)
	}
	if p := r.Moderation.Reader.Finder.(*classifier.Reader).Profile; p.Backend != agent.Codex || p.Model != "" {
		t.Errorf("the moderator's settings on codex: %+v", p)
	}
	if len(said) != 1 || said[0] != "what a change adds under data/** is read by a moderator (codex, its own model) by the built-in list of what a product for a general audience does not say: what it points at is noted, and the change goes on (guardrails.moderation)" {
		t.Errorf("what was said: %q", said)
	}
	// A reader of personal data alone, and nothing told of its use where
	// nobody listens.
	cfg, root = load("guardrails:\n  personal_data: {reader: judge}\n")
	r, err = NewReaders(ReaderOptions{Root: root, Cfg: cfg, Runner: runner, Reviewer: reviewerOn(agent.ClaudeCode)})
	if err != nil || r.Moderation != nil || r.Personal == nil || r.Personal.Said == nil {
		t.Fatalf("a reader of personal data alone: %+v, %v", r, err)
	}
	if _, err := r.Personal.Examine(context.Background(), "words", "gh pr comment"); err != nil {
		t.Errorf("a reading nobody is told of: %v", err)
	}
	// What it uses is the lane's too, and its reading is on record.
	spent = nil
	r, err = NewReaders(ReaderOptions{Root: root, Cfg: cfg, Runner: runner, Reviewer: reviewerOn(agent.ClaudeCode), Spent: func(s Spend) { spent = append(spent, s) }})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Personal.Examine(guard.WithScope(context.Background(), guard.Scope{StateRoot: root, Issue: 5}), "other words", "gh pr create"); err != nil || len(spent) != 1 || spent[0].Issue != 5 || spent[0].Role != SpendJudge {
		t.Errorf("what the reader of personal data used: %+v, %v", spent, err)
	}
	if on := eventsWith(t, root, `"type":"guardrail_examined"`); len(on) != 1 || !strings.Contains(on[0], `"issue_id":5`) || !strings.Contains(on[0], `"reader":"personal-data/1:claude-code:haiku"`) {
		t.Errorf("the reading on record: %q", on)
	}
	// A backend no judge runs on.
	if _, err := NewReaders(ReaderOptions{Root: root, Cfg: cfg, Runner: runner, Reviewer: reviewerOn("gemini")}); err == nil || !strings.Contains(err.Error(), "the reader of guardrails.moderation and guardrails.personal_data") {
		t.Errorf("a backend that runs no judge: %v", err)
	}
}

// A run's engine has the readers its project names: the review is given the
// moderator, and what the process writes to GitHub is masked from the
// engine's start to its end, and not after.
func TestNew_TheReaders(t *testing.T) {
	// An engine a test before this one started and did not close left what
	// it set: this test starts from a process that set nothing.
	guard.SetOutbound(nil)
	t.Cleanup(func() { guard.SetOutbound(nil) })
	ctx := guard.WithScope(context.Background(), guard.Scope{StateRoot: t.TempDir(), Issue: 3})
	args := []string{"pr", "comment", "3", "--body", "Ask wei.chen@hsinchu-logistics.com.tw."}
	sent := func() string {
		t.Helper()
		send, done, err := guard.GHSend(ctx, args)
		if err != nil {
			t.Fatal(err)
		}
		done()
		return send[4]
	}
	if sent() != args[4] {
		t.Fatal("a process with no engine masks what it writes to GitHub")
	}

	// The projects that are sent to here ask for no reader of personal
	// data: the engine's runs ask the real CLI.
	root := t.TempDir()
	writeFile(t, root+"/.ai/config.yaml", hostConfig+"guardrails:\n  moderation: {paths: [\"data/text/**\"], action: block}\n  personal_data: {reader: off}\n")
	var log bytes.Buffer
	e, err := New(Options{Root: root, Log: &log})
	if err != nil {
		t.Fatal(err)
	}
	review := e.made.review
	if review.Moderation == nil || !review.Holds || strings.Join(review.Moderation.Paths, " ") != "data/text/**" {
		t.Errorf("the review's moderator: %+v, holds %v", review.Moderation, review.Holds)
	}
	if !strings.Contains(log.String(), "[engine] what a change adds under data/text/** is read by a moderator (claude-code, haiku)") || strings.Contains(log.String(), "personal data") {
		t.Errorf("the log: %s", log.String())
	}
	if got := sent(); got != "Ask [REDACTED:email]." {
		t.Errorf("while the engine is there, sent as %q", got)
	}
	// What the moderator uses is the lane's, as a judge's.
	review.Moderation.Reader.Finder.(*classifier.Reader).Spent(12, agent.Profile{Role: agent.Judge, Backend: agent.ClaudeCode, Model: "haiku"}, agent.Usage{CostUSD: 0.004, InputTokens: 800})
	if spent, err := ReadSpent(root, 12); err != nil || spent.Runs != 1 || spent.CostUSD != 0.004 {
		t.Errorf("what the moderator used: %+v, %v", spent, err)
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	if sent() != args[4] {
		t.Error("an engine that ended still masks what the process writes to GitHub")
	}

	// A project that names no reader has no moderator, and its run's texts
	// are masked by the rules all the same; one that names nothing has the
	// reader of personal data, the default, and has it said.
	plain := t.TempDir()
	writeFile(t, plain+"/.ai/config.yaml", hostConfig+"guardrails:\n  personal_data: {reader: off}\n")
	e, err = New(Options{Root: plain, Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if e.made.review.Moderation != nil || e.made.review.Holds || sent() != "Ask [REDACTED:email]." {
		t.Errorf("a project with no reader: %+v", e.made.review.Moderation)
	}
	e.Close()
	reading := t.TempDir()
	writeFile(t, reading+"/.ai/config.yaml", hostConfig)
	log.Reset()
	e, err = New(Options{Root: reading, Log: &log})
	if err != nil {
		t.Fatal(err)
	}
	e.Close()
	if !strings.Contains(log.String(), "[engine] what this run writes to GitHub is read for names and other personal data first (claude-code, haiku)") {
		t.Errorf("the log of a project that names nothing: %s", log.String())
	}
}

package workbench

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/engine"
	"github.com/silver2dream/ai-workflow-kit/internal/guard"
	"github.com/silver2dream/ai-workflow-kit/internal/lanenote"
	"github.com/silver2dream/ai-workflow-kit/internal/trace"
)

// The owner's gate in the workbench (design.md §10, task 2.5b).

// writeLane lays out a lane as the engine leaves it.
func writeLane(t *testing.T, root string, l engine.Lane) {
	t.Helper()
	data, _ := json.Marshal(l)
	write(t, root, filepath.ToSlash(filepath.Join(engine.LanesDir, itoa(int64(l.Issue))+".json")), string(data))
}

// ghPR plays GitHub's answers about pull requests, and counts the asking.
type ghPR struct {
	mu    sync.Mutex
	asked []int
	out   string
	err   error
}

func (g *ghPR) ask(_ context.Context, root string, pr int) ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.asked = append(g.asked, pr)
	return []byte(g.out), g.err
}

func (g *ghPR) times() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.asked)
}

const prAnswer = `{"state":"OPEN","headRefOid":"def456","baseRefName":"develop","url":"https://github.com/o/r/pull/30","statusCheckRollup":[
	{"__typename":"CheckRun","name":"test","status":"COMPLETED","conclusion":"FAILURE","detailsUrl":"https://github.com/o/r/actions/runs/1/job/2"},
	{"__typename":"CheckRun","name":"lint","status":"IN_PROGRESS","conclusion":""}]}`

// What the owner is shown of a lane that waits for approval: what the
// review kept, the verdicts on its ticket, what they said of it before,
// and its pull request as GitHub has it, asked at most once in a while.
// There is nothing to approve of a ticket without a lane, or one that does
// not wait.
func TestApproval_TheScreen(t *testing.T) {
	s, root, base := added(t, nil)
	gh := &ghPR{out: prAnswer}
	s.opts.AskPR = gh.ask
	now := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)
	s.opts.Now = func() time.Time { return now }

	if w := do(t, s, http.MethodGet, base+"/lanes/x/approval", ""); w.Code != http.StatusBadRequest {
		t.Errorf("no issue: %d %s", w.Code, w.Body)
	}
	if w := do(t, s, http.MethodGet, base+"/lanes/12/approval", ""); w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "#12 has no lane") {
		t.Errorf("no lane: %d %s", w.Code, w.Body)
	}
	writeLane(t, root, engine.Lane{Issue: 12, State: engine.Queued, PR: 30, Since: now})
	if w := do(t, s, http.MethodGet, base+"/lanes/12/approval", ""); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "#12 does not wait for approval: it is queued") {
		t.Errorf("queued: %d %s", w.Code, w.Body)
	}

	writeLane(t, root, engine.Lane{Issue: 12, State: engine.AwaitingApproval, PR: 30, Approved: "abc123", Note: "high risk: …", Since: now})
	if err := engine.SaveApprovalRequest(root, engine.ApprovalRequest{Issue: 12, PR: 30, Head: "abc123", Score: 9, Summary: "fine",
		Reasons: []guard.RiskReason{{Rule: "high-risk/1#dependency", Reason: "it changes what the project depends on", Files: []string{"go.mod"}}},
		Files:   []engine.ChangedFile{{Path: "go.mod", Status: engine.FileModified, Added: 1}}}); err != nil {
		t.Fatal(err)
	}
	ev, _ := json.Marshal(trace.Event{Timestamp: now, Component: trace.ComponentGuard, Type: trace.TypeGuardrailVerdict, Level: trace.LevelWarn, IssueID: 12,
		Data: guard.Verdict{Result: guard.Flag, Class: guard.Security, Stage: guard.StageInput, Rule: "injection-rules/1:ignore-previous", Reason: "it reads as an instruction"}})
	write(t, root, ".ai/state/events/guard.jsonl", string(ev)+"\n")
	if err := lanenote.Add(root, 12, lanenote.Note{At: now, Kind: lanenote.Returned, By: "awkit lane", Text: "keep it at 1.4"}); err != nil {
		t.Fatal(err)
	}

	w := do(t, s, http.MethodGet, base+"/lanes/12/approval", "")
	if w.Code != http.StatusOK {
		t.Fatalf("approval: %d %s", w.Code, w.Body)
	}
	v := decode[ApprovalView](t, w)
	if v.Lane.Issue != 12 || v.Request == nil || v.Request.Score != 9 || len(v.Request.Files) != 1 || len(v.Request.Reasons) != 1 {
		t.Errorf("what the review kept: %+v", v.Approval)
	}
	if len(v.Verdicts) != 1 || v.Verdicts[0].Rule != "injection-rules/1:ignore-previous" || len(v.Notes) != 1 || v.Notes[0].Text != "keep it at 1.4" || len(v.Pending) != 0 {
		t.Errorf("verdicts %+v, notes %+v, pending %+v", v.Verdicts, v.Notes, v.Pending)
	}
	if v.PR == nil || v.PRProblem != "" || v.PR.Head != "def456" || v.PR.URL != "https://github.com/o/r/pull/30" || len(v.PR.Checks) != 2 ||
		v.PR.Checks[0] != (engine.Check{Name: "test", Bucket: "fail", Link: "https://github.com/o/r/actions/runs/1/job/2"}) || v.PR.Checks[1].Bucket != "pending" {
		t.Errorf("the pull request: %+v, %q", v.PR, v.PRProblem)
	}
	// The JSON a page reads.
	for _, want := range []string{`"lane":{"issue":12`, `"request":{`, `"verdicts":[`, `"notes":[`, `"pending":[]`, `"pr":{"state":"OPEN","head":"def456"`, `"checks":[{"name":"test","bucket":"fail","link":`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("JSON %s has no %s", w.Body, want)
		}
	}

	// Asked again within a while, GitHub is not asked again; after it, it
	// is. What it cannot answer is said, and the rest is shown.
	do(t, s, http.MethodGet, base+"/lanes/12/approval", "")
	if gh.times() != 1 {
		t.Errorf("asked %d times within a while", gh.times())
	}
	now = now.Add(prFresh)
	gh.mu.Lock()
	gh.err = errors.New("HTTP 502")
	gh.mu.Unlock()
	v = decode[ApprovalView](t, do(t, s, http.MethodGet, base+"/lanes/12/approval", ""))
	if gh.times() != 2 || v.PR != nil || v.PRProblem != "GitHub cannot be asked about PR #30: HTTP 502" || v.Request == nil {
		t.Errorf("GitHub down: asked %d, %+v, %q", gh.times(), v.PR, v.PRProblem)
	}
	// What gh says that cannot be read.
	now = now.Add(prFresh)
	gh.mu.Lock()
	gh.out, gh.err = "not json", nil
	gh.mu.Unlock()
	if v := decode[ApprovalView](t, do(t, s, http.MethodGet, base+"/lanes/12/approval", "")); v.PR != nil || !strings.Contains(v.PRProblem, "gh pr view said what cannot be read") {
		t.Errorf("unreadable: %+v, %q", v.PR, v.PRProblem)
	}

	// A lane without a pull request is not asked about.
	writeLane(t, root, engine.Lane{Issue: 14, State: engine.AwaitingApproval, Since: now})
	if v := decode[ApprovalView](t, do(t, s, http.MethodGet, base+"/lanes/14/approval", "")); v.PR != nil || v.PRProblem != "the lane has no pull request" || gh.times() != 3 {
		t.Errorf("no pull request: %+v, %q, asked %d", v.PR, v.PRProblem, gh.times())
	}
}

// Without a run, an approval or a return goes to the inbox, which the next
// run takes first; one is given once, and its note goes with it. Only a
// lane that waits for approval is approved or returned.
func TestApproval_WithoutARun(t *testing.T) {
	s, root, base := added(t, nil)
	writeLane(t, root, engine.Lane{Issue: 12, State: engine.AwaitingApproval, PR: 30})
	writeLane(t, root, engine.Lane{Issue: 13, State: engine.Rework, PR: 31})

	if w := do(t, s, http.MethodPost, base+"/lanes/13/approve", `{}`); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "#13 does not wait for approval") {
		t.Errorf("a lane in rework: %d %s", w.Code, w.Body)
	}
	if w := do(t, s, http.MethodPost, base+"/lanes/99/reject", `{}`); w.Code != http.StatusNotFound {
		t.Errorf("no lane: %d %s", w.Code, w.Body)
	}
	if w := do(t, s, http.MethodPost, base+"/lanes/12/approve", `{"note":"go"}`); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "a note goes with a return") {
		t.Errorf("an approval with a note: %d %s", w.Code, w.Body)
	}
	if w := do(t, s, http.MethodPost, base+"/lanes/12/reject", `{"note":"`+strings.Repeat("字", lanenote.MaxText+1)+`"}`); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "longer than 4000") {
		t.Errorf("a note too long: %d %.80s", w.Code, w.Body)
	}
	if w := do(t, s, http.MethodPost, base+"/lanes/12/reject", `{"what":"x"}`); w.Code != http.StatusBadRequest {
		t.Errorf("what is not asked for: %d %s", w.Code, w.Body)
	}
	if pending, _ := engine.Pending(root); len(pending) != 0 {
		t.Fatalf("given: %+v", pending)
	}

	w := do(t, s, http.MethodPost, base+"/lanes/12/reject", `{"note":"  keep it at 1.4  "}`)
	if w.Code != http.StatusAccepted {
		t.Fatalf("return: %d %s", w.Code, w.Body)
	}
	v := decode[LaneCommandView](t, w)
	if v.Going || v.Answered || v.Reply != nil || v.Command.ID == "" || v.Command.Kind != engine.CommandReject {
		t.Errorf("return: %+v", v)
	}
	pending, _ := engine.Pending(root)
	if len(pending) != 1 || pending[0].Kind != engine.CommandReject || pending[0].Issue != 12 || pending[0].By != "the workbench" || pending[0].Args["note"] != "keep it at 1.4" {
		t.Errorf("the inbox: %+v", pending)
	}
	// Once: the engine has not taken it yet.
	if w := do(t, s, http.MethodPost, base+"/lanes/12/approve", `{}`); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "#12 has been given to the engine already (reject") {
		t.Errorf("again: %d %s", w.Code, w.Body)
	}
	// Another command of the ticket, or of none, does not keep it.
	if _, err := engine.Send(root, engine.Command{Kind: engine.CommandStop, By: "awkit stop"}); err != nil {
		t.Fatal(err)
	}
	if v := decode[ApprovalView](t, do(t, s, http.MethodGet, base+"/lanes/12/approval", "")); len(v.Pending) != 1 || v.Pending[0].Kind != engine.CommandReject {
		t.Errorf("the screen's pending: %+v", v.Pending)
	}

	// An approval, of a lane with no approval or return waiting: another
	// command of the ticket does not keep it. No note.
	writeLane(t, root, engine.Lane{Issue: 15, State: engine.AwaitingApproval, PR: 33})
	if _, err := engine.Send(root, engine.Command{Kind: "note", Issue: 15, Args: map[string]string{"note": "later"}, By: "awkit lane"}); err != nil {
		t.Fatal(err)
	}
	w = do(t, s, http.MethodPost, base+"/lanes/15/approve", `{}`)
	if w.Code != http.StatusAccepted {
		t.Fatalf("approve: %d %s", w.Code, w.Body)
	}
	pending, _ = engine.Pending(root)
	if c := pending[len(pending)-1]; c.Kind != engine.CommandApprove || c.Issue != 15 || c.Args != nil {
		t.Errorf("approve: %+v", c)
	}
}

// With a run going, the engine is asked as `awkit lane` asks it, and the
// page is told what it answered; what it refuses is said, and one it does
// not answer in time is said to be given.
func TestApproval_TheEngineAnswers(t *testing.T) {
	s, root, base := added(t, nil)
	s.opts.StopWait = 2 * time.Second
	writeLane(t, root, engine.Lane{Issue: 12, State: engine.AwaitingApproval, PR: 30})
	e := runningEngine(t, root)
	e.set(func(c engine.Command) (string, string) { return engine.Applied, "it goes to the merge queue" })

	w := do(t, s, http.MethodPost, base+"/lanes/12/approve", `{}`)
	if w.Code != http.StatusOK {
		t.Fatalf("approve: %d %s", w.Code, w.Body)
	}
	v := decode[LaneCommandView](t, w)
	if !v.Going || !v.Answered || v.Reply == nil || v.Reply.Result != engine.Applied || v.Reply.Reason != "it goes to the merge queue" {
		t.Errorf("approve: %+v", v)
	}
	if c := e.last(); c.Kind != engine.CommandApprove || c.Issue != 12 || c.By != "the workbench" {
		t.Errorf("the engine was given %+v", c)
	}

	e.set(func(engine.Command) (string, string) {
		return engine.Rejected, "#12 is queued: only a lane that waits for approval is approved or returned"
	})
	if w := do(t, s, http.MethodPost, base+"/lanes/12/reject", `{"note":"no"}`); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "the engine did not take it: #12 is queued") {
		t.Errorf("refused: %d %s", w.Code, w.Body)
	}
	if c := e.last(); c.Kind != engine.CommandReject || c.Args["note"] != "no" {
		t.Errorf("the engine was given %+v", c)
	}

	e.set(nil)
	s.opts.StopWait = 50 * time.Millisecond
	w = do(t, s, http.MethodPost, base+"/lanes/12/approve", `{}`)
	if v := decode[LaneCommandView](t, w); w.Code != http.StatusOK || !v.Going || v.Answered || v.Command.ID == "" {
		t.Errorf("no answer: %d %+v", w.Code, v)
	}
}

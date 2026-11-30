package workbench

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/engine"
)

// The commands of a lane from the workbench (design.md §5.9, task 2.6b).

// openTickets is GitHub's list of the open tickets: #12, #13, and #15, which
// the engine has not taken up yet.
func openTickets(ctx context.Context, label, state, fields string) ([]byte, error) {
	if label == "ai-task" && state == "open" {
		return []byte(`[{"number": 12, "title": "[feat] a", "labels": [{"name": "ai-task"}, {"name": "in-progress"}], "body": ""},
			{"number": 13, "title": "[feat] b", "labels": [{"name": "ai-task"}], "body": ""},
			{"number": 15, "title": "[feat] new", "labels": [{"name": "ai-task"}], "body": ""}]`), nil
	}
	return []byte(`[]`), nil
}

// Each command of a lane with no run going is left in the inbox, as the
// workbench's, with what goes with it; what keeps a click from being a
// command for nothing is refused here.
func TestLanes_WithoutARun(t *testing.T) {
	s, root, base := added(t, openTickets)
	now := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	// The last run ended: none goes, and none is asked.
	s.opts.StopWait = 50 * time.Millisecond
	run, _ := json.Marshal(engine.RunInfo{PID: os.Getpid(), Host: "here", Started: now.Add(-time.Hour), Beat: now.Add(-time.Minute), Ended: now.Add(-time.Minute), Reason: "needs_human_review"})
	write(t, root, filepath.ToSlash(engine.RunFile), string(run))
	writeLane(t, root, engine.Lane{Issue: 12, State: engine.Implementing, Since: now})
	writeLane(t, root, engine.Lane{Issue: 13, State: engine.Ready, Since: now})
	writeLane(t, root, engine.Lane{Issue: 14, State: engine.Merged, Since: now})
	post := func(path, body string) (int, string) {
		t.Helper()
		w := do(t, s, http.MethodPost, base+path, body)
		return w.Code, w.Body.String()
	}
	refused := func(path, body string, code int, says string) {
		t.Helper()
		if got, out := post(path, body); got != code || !strings.Contains(out, says) {
			t.Errorf("%s %s: %d %s, want %d saying %q", path, body, got, out, code, says)
		}
	}

	for path, body := range map[string]string{"pause": `{"note":"n"}`, "resume": `{}`, "cancel": `{}`, "note": `{"note":"n"}`, "priority": `{"priority":1}`, "hold": `{}`, "release": `{}`} {
		refused("/lanes/x/"+path, body, http.StatusBadRequest, "a ticket is named by its issue number")
		refused("/lanes/99/"+path, body, http.StatusNotFound, "#99 has no lane, and is no open ticket")
		refused("/lanes/14/"+path, body, http.StatusConflict, "#14 is merged: its lane is over")
	}
	refused("/lanes/12/note", `{"note":"  "}`, http.StatusBadRequest, "a note needs its text")
	refused("/lanes/12/note", `{"note":"`+strings.Repeat("字", 4001)+`"}`, http.StatusBadRequest, "longer than 4000 characters")
	refused("/lanes/12/pause", `{"note":"`+strings.Repeat("a", 4001)+`"}`, http.StatusBadRequest, "longer than 4000 characters")
	refused("/lanes/12/cancel", `{"note":"why"}`, http.StatusBadRequest, "a note goes with a pause or a note")
	refused("/lanes/12/priority", `{}`, http.StatusBadRequest, "a priority is 1 (first) to 99, or 0 for none")
	refused("/lanes/12/priority", `{"priority":100}`, http.StatusBadRequest, "a priority is 1")
	refused("/lanes/12/priority", `{"priority":-1}`, http.StatusBadRequest, "a priority is 1")

	given := func(path, body string) engine.Command {
		t.Helper()
		w := do(t, s, http.MethodPost, base+path, body)
		if w.Code != http.StatusAccepted {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		v := decode[LaneCommandView](t, w)
		if v.Going || v.Answered || v.Command.ID == "" || v.Command.By != "the workbench" {
			t.Errorf("%s: %+v", path, v)
		}
		return v.Command
	}
	if c := given("/lanes/12/pause", `{"note":"  Not util.go.  "}`); c.Kind != engine.CommandPause || c.Issue != 12 || c.Args["note"] != "Not util.go." {
		t.Errorf("pause: %+v", c)
	}
	// Given once: the second click waits for the engine to take the first.
	refused("/lanes/12/pause", `{}`, http.StatusConflict, "#12 has been given to the engine already (pause")
	if c := given("/lanes/12/priority", `{"priority":0}`); c.Kind != engine.CommandPriority || c.Args["priority"] != "0" {
		t.Errorf("priority: %+v", c)
	}
	if c := given("/lanes/13/hold", `{}`); c.Kind != engine.CommandHold || c.Issue != 13 || c.Args != nil {
		t.Errorf("hold: %+v", c)
	}
	// Notes are each kept: one is not given twice.
	given("/lanes/13/note", `{"note":"Use UTC."}`)
	if c := given("/lanes/13/note", `{"note":"And the shared clock."}`); c.Kind != engine.CommandNote || c.Args["note"] != "And the shared clock." {
		t.Errorf("note: %+v", c)
	}
	for _, path := range []string{"resume", "cancel", "release"} {
		if c := given("/lanes/13/"+path, `{}`); c.Kind != map[string]string{"resume": engine.CommandResume, "cancel": engine.CommandCancel, "release": engine.CommandRelease}[path] || c.Issue != 13 {
			t.Errorf("%s: %+v", path, c)
		}
	}

	// A ticket opened since the last run has no lane yet: the next run takes
	// it up, then its command.
	if c := given("/lanes/15/priority", `{"priority":1}`); c.Kind != engine.CommandPriority || c.Issue != 15 {
		t.Errorf("a ticket with no lane yet: %+v", c)
	}

	// Tickets done together: two or more, each a lane that is not over, or
	// a ticket not taken up yet.
	refused("/lanes/pin", `{"issues":[12]}`, http.StatusBadRequest, "two or more")
	refused("/lanes/pin", `{"issues":[12,12]}`, http.StatusBadRequest, "two or more")
	refused("/lanes/pin", `{"issues":[12,0]}`, http.StatusBadRequest, "issue number")
	refused("/lanes/pin", `{"issues":[12,14]}`, http.StatusConflict, "#14 is merged")
	refused("/lanes/unpin", `{"issues":[]}`, http.StatusBadRequest, "two or more")
	if c := given("/lanes/pin", `{"issues":[13,12,13]}`); c.Kind != engine.CommandPin || c.Issue != 0 || c.Args["issues"] != "13,12" {
		t.Errorf("pin: %+v", c)
	}
	refused("/lanes/pin", `{"issues":[12,99]}`, http.StatusNotFound, "#99 has no lane, and is no open ticket")
	given("/lanes/pin", `{"issues":[15,13]}`)
	if c := given("/lanes/unpin", `{"issues":[12]}`); c.Kind != engine.CommandUnpin || c.Args["issues"] != "12" {
		t.Errorf("unpin: %+v", c)
	}

	// The steps at once are the run's that goes: none goes.
	refused("/engine/parallel", `{"parallel":2}`, http.StatusConflict, "no run is going")
	refused("/engine/parallel", `{"parallel":0}`, http.StatusBadRequest, "1 or more")

	pending, err := engine.Pending(root)
	if err != nil || len(pending) != 12 {
		t.Errorf("the inbox: %d commands, %v", len(pending), err)
	}
}

// With a run going, the engine is asked; what it answers is said, what it
// refuses is said with its reason, and one it does not answer in time is
// said to be given.
func TestLanes_TheEngineAnswers(t *testing.T) {
	s, root, base := added(t, openTickets)
	s.opts.StopWait = 2 * time.Second
	writeLane(t, root, engine.Lane{Issue: 12, State: engine.Reviewing, PR: 30})
	writeLane(t, root, engine.Lane{Issue: 13, State: engine.Ready})
	e := runningEngine(t, root)
	e.set(func(c engine.Command) (string, string) { return engine.Applied, "the step it was at is stopped" })

	w := do(t, s, http.MethodPost, base+"/lanes/12/pause", `{"note":"Not that."}`)
	v := decode[LaneCommandView](t, w)
	if w.Code != http.StatusOK || !v.Going || !v.Answered || v.Reply == nil || v.Reply.Reason != "the step it was at is stopped" {
		t.Errorf("pause: %d %+v", w.Code, v)
	}
	if c := e.last(); c.Kind != engine.CommandPause || c.Issue != 12 || c.By != "the workbench" || c.Args["note"] != "Not that." {
		t.Errorf("the engine was given %+v", c)
	}

	e.set(func(engine.Command) (string, string) { return engine.Applied, "this run runs up to 3 steps at once" })
	w = do(t, s, http.MethodPost, base+"/engine/parallel", `{"parallel":3}`)
	if v := decode[LaneCommandView](t, w); w.Code != http.StatusOK || !v.Answered || v.Reply.Reason != "this run runs up to 3 steps at once" {
		t.Errorf("parallel: %d %+v", w.Code, v)
	}
	if c := e.last(); c.Kind != engine.CommandParallel || c.Args["parallel"] != "3" {
		t.Errorf("the engine was given %+v", c)
	}
	w = do(t, s, http.MethodPost, base+"/lanes/pin", `{"issues":[12,13]}`)
	if w.Code != http.StatusOK {
		t.Errorf("pin: %d %s", w.Code, w.Body)
	}

	e.set(func(engine.Command) (string, string) { return engine.Rejected, "#12 is paused already" })
	if w := do(t, s, http.MethodPost, base+"/lanes/12/pause", `{}`); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "the engine did not take it: #12 is paused already") {
		t.Errorf("refused: %d %s", w.Code, w.Body)
	}

	e.set(nil)
	s.opts.StopWait = 50 * time.Millisecond
	w = do(t, s, http.MethodPost, base+"/lanes/13/hold", `{}`)
	if v := decode[LaneCommandView](t, w); w.Code != http.StatusOK || !v.Going || v.Answered || v.Command.ID == "" {
		t.Errorf("no answer: %d %+v", w.Code, v)
	}
	// Not answered yet: a second click is not given.
	if w := do(t, s, http.MethodPost, base+"/lanes/13/hold", `{}`); w.Code != http.StatusConflict {
		t.Errorf("held twice: %d %s", w.Code, w.Body)
	}
}

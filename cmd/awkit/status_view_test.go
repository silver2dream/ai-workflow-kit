package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/analyzer"
	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/engine"
	"github.com/silver2dream/ai-workflow-kit/internal/guard"
	status "github.com/silver2dream/ai-workflow-kit/internal/status"
	"github.com/silver2dream/ai-workflow-kit/internal/stopmark"
)

func statusText(v statusView) string {
	var out bytes.Buffer
	printStatus(&out, v)
	return out.String()
}

func ticketsOf(open ...status.Ticket) *status.Tickets {
	return &status.Tickets{Open: open, Done: 3}
}

// What a person wants from `awkit status`: where every ticket is, with what
// needs them first and the reason beside it, and what to do next.
func TestPrintStatus_Tickets(t *testing.T) {
	out := statusText(statusView{
		Project: "demo", Integration: "develop", Release: "main",
		Tickets: ticketsOf(
			status.Ticket{Number: 9, Title: "[feat] add login", Stage: status.StageNeedsYou, Why: "its implementer failed on every attempt; the issue has the last error"},
			status.Ticket{Number: 12, Title: "[feat] daily reward", Stage: status.StageInReview, Why: "its pull request waits for the review"},
			status.Ticket{Number: 13, Title: "[feat] shop page", Stage: status.StageInProgress, Why: "its implementer is on it"},
			status.Ticket{Number: 10, Title: "[feat] sign up", Stage: status.StageRework, Why: "its pull request conflicts with the branch it goes to"},
			status.Ticket{Number: 16, Title: "[feat] shop checkout", Stage: status.StageReady},
			status.Ticket{Number: 21, Title: "[feat] receipts", Stage: status.StageWaiting, Why: "waits for #16", WaitsFor: []int{16}},
		),
	})

	for _, want := range []string{
		"demo: pull requests go to develop, releases are cut from main\n",
		"Run       not going\n",
		"Tickets   6 open, 3 done\n",
		"\n  needs you\n    #9    [feat] add login\n          its implementer failed on every attempt; the issue has the last error\n",
		"\n  in review\n    #12   [feat] daily reward\n",
		"\n  in progress\n    #13   [feat] shop page\n",
		"\n  back to its implementer\n    #10   [feat] sign up\n          its pull request conflicts with the branch it goes to\n",
		"\n  ready\n    #16   [feat] shop checkout\n",
		"\n  waiting\n    #21   [feat] receipts\n          waits for #16\n",
		"Next      Look at #9 (gh issue view 9 --comments).",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("status does not show %q:\n%s", want, out)
		}
	}
	// The stage says it for a ticket in review or in progress.
	for _, noise := range []string{"waits for the review", "its implementer is on it", "STOP", "no_lock", "rules.kit"} {
		if strings.Contains(out, noise) {
			t.Errorf("status shows %q:\n%s", noise, out)
		}
	}
	// What needs a person comes first.
	if strings.Index(out, "needs you") > strings.Index(out, "in review") || strings.Index(out, "ready") > strings.Index(out, "waiting") {
		t.Errorf("the stages are out of order:\n%s", out)
	}
}

// A stage with many tickets lists the first ten and counts the rest; a title
// longer than the line is cut.
func TestPrintStatus_ManyTicketsAndLongTitles(t *testing.T) {
	var open []status.Ticket
	for n := 1; n <= 14; n++ {
		open = append(open, status.Ticket{Number: n, Title: fmt.Sprintf("ticket %d", n), Stage: status.StageReady})
	}
	open = append(open, status.Ticket{Number: 99, Title: strings.Repeat("長", 100), Stage: status.StageWaiting, Why: "waits for #1"})
	out := statusText(statusView{Project: "demo", Integration: "main", Release: "main", Tickets: &status.Tickets{Open: open}})

	if !strings.Contains(out, "    #10   ticket 10\n    … and 4 more\n") || strings.Contains(out, "ticket 11") {
		t.Errorf("the ready tickets beyond the tenth:\n%s", out)
	}
	if !strings.Contains(out, "#99   "+strings.Repeat("長", 71)+"…\n") {
		t.Errorf("a long title is not cut at 72 characters:\n%s", out)
	}
	if !strings.Contains(out, "demo: pull requests go to main\n") {
		t.Errorf("one trunk is named twice:\n%s", out)
	}
}

// The run: going, stopped for a reason, or neither.
func TestPrintStatus_Run(t *testing.T) {
	today := time.Now().Truncate(time.Minute)
	going := statusText(statusView{Project: "demo", Integration: "main", Running: true, PID: 4242, Since: today.UTC().Format(time.RFC3339), Tickets: ticketsOf()})
	if !strings.Contains(going, "Run       going since "+today.Local().Format("15:04")+" (pid 4242). awkit stop asks it to stop.\n") {
		t.Errorf("a run that is going:\n%s", going)
	}
	if !strings.Contains(going, "Next      Nothing: the run is going.") {
		t.Errorf("the next step while a run is going:\n%s", going)
	}

	stopped := statusText(statusView{Project: "demo", Integration: "main", Stopped: true, StopReason: "needs_human_review", Tickets: ticketsOf()})
	if !strings.Contains(stopped, "Run       not going. The last one: A ticket needs you.\n") {
		t.Errorf("a run that stopped for a reason:\n%s", stopped)
	}

	stale := statusText(statusView{Project: "demo", Integration: "main", StaleLock: true, Tickets: ticketsOf()})
	if !strings.Contains(stale, "a run died and left its lock; the next run clears it\n") {
		t.Errorf("a lock a dead run left:\n%s", stale)
	}

	for started, want := range map[string]string{
		"":                     "",
		"yesterday":            "",
		"2020-03-04T05:06:07Z": " since " + time.Date(2020, 3, 4, 5, 6, 7, 0, time.UTC).Local().Format("2006-01-02 15:04"),
	} {
		if got := since(started); got != want {
			t.Errorf("since(%q) = %q, want %q", started, got, want)
		}
	}
}

// The one thing to do next, for every state a project can be in.
func TestNextStep(t *testing.T) {
	project := func(v statusView) statusView {
		v.Project, v.Integration = "demo", "main"
		return v
	}
	for _, tc := range []struct {
		name string
		view statusView
		want string
	}{
		{"not set up", statusView{}, "awkit init sets this directory up."},
		{"a run is going", project(statusView{Running: true, Tickets: ticketsOf(status.Ticket{Number: 9, Stage: status.StageNeedsYou})}), "Nothing: the run is going."},
		{"tickets need a person", project(statusView{Tickets: ticketsOf(status.Ticket{Number: 9, Stage: status.StageNeedsYou}, status.Ticket{Number: 14, Stage: status.StageNeedsYou}, status.Ticket{Number: 16, Stage: status.StageReady})}),
			"Look at #9, #14 (gh issue view 9 --comments). Once it is dealt with: awkit reset --labels puts a failed ticket back in the queue, then awkit run."},
		// A change that waits for approval is marked needs-human-review too;
		// approve or reject is what it takes, and before the others.
		{"a change waits for approval", project(statusView{
			Engine:  engine.View{Lanes: []engine.LaneView{{Lane: engine.Lane{Issue: 29, State: engine.AwaitingApproval}}}},
			Tickets: ticketsOf(status.Ticket{Number: 29, Stage: status.StageNeedsYou}),
		}), `#29 waits for your approval: open it in the workbench (awkit ui) to approve or return it, or awkit lane approve 29 sends it to the merge queue, awkit lane reject 29 --note "…" returns it to its implementer; then awkit run.`},
		{"changes wait for approval, and another ticket needs you", project(statusView{
			Engine:  engine.View{Lanes: []engine.LaneView{{Lane: engine.Lane{Issue: 31, State: engine.AwaitingApproval}}, {Lane: engine.Lane{Issue: 9, State: engine.NeedsYou}}, {Lane: engine.Lane{Issue: 29, State: engine.AwaitingApproval}}}},
			Tickets: ticketsOf(status.Ticket{Number: 9, Stage: status.StageNeedsYou}, status.Ticket{Number: 29, Stage: status.StageNeedsYou}, status.Ticket{Number: 31, Stage: status.StageNeedsYou}),
		}), `#29, #31 wait for your approval: open one in the workbench (awkit ui) to approve or return it, or awkit lane approve N sends one to the merge queue, awkit lane reject N --note "…" returns it to its implementer; then awkit run. Look at #9 as well (gh issue view 9 --comments).`},
		{"a change waits for approval, GitHub not asked", project(statusView{
			NoTickets: "x", Stopped: true, StopReason: "needs_human_review",
			Engine: engine.View{Lanes: []engine.LaneView{{Lane: engine.Lane{Issue: 29, State: engine.AwaitingApproval}}}},
		}), "#29 waits for your approval:"},
		{"work is waiting", project(statusView{Tickets: ticketsOf(status.Ticket{Number: 16, Stage: status.StageReady})}), "awkit run works through the open tickets."},
		{"everything is done", project(statusView{Tickets: &status.Tickets{Done: 5}}), `Every ticket is done. awkit plan "<what you want built>" plans more work.`},
		{"no ticket yet", project(statusView{Tickets: &status.Tickets{}}), `No ticket yet. awkit plan "<what you want built>" proposes some; awkit create-task adds one.`},
		{"GitHub was not asked", project(statusView{NoTickets: "not asked for (--offline)"}), "awkit doctor says whether a run can start."},
		{"GitHub was not asked, and the last run stopped", project(statusView{NoTickets: "x", Stopped: true, StopReason: "worker_failed"}), "awkit status shows which one; the issue has a comment with the last error. Fix the cause or the ticket, then awkit reset --labels and awkit run."},
	} {
		if got := nextStep(tc.view); !strings.HasPrefix(got, tc.want) {
			t.Errorf("%s: next step = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// replaceGitHub puts answers in the place of GitHub and of the remote check
// for the length of a test.
func replaceGitHub(t *testing.T, origin bool, lister status.IssueLister) {
	t.Helper()
	oldList, oldOrigin := listIssues, hasOrigin
	listIssues, hasOrigin = lister, func() bool { return origin }
	t.Cleanup(func() { listIssues, hasOrigin = oldList, oldOrigin })
}

// The view asks GitHub for the tickets by the project's labels; it does not
// ask when told not to, or when the project has no remote, and it says why
// there is no word on the tickets.
func TestCollectStatusView(t *testing.T) {
	inNewDir(t)
	cfg := &config.Config{}
	cfg.Project.Name = "demo"
	cfg.Git.IntegrationBranch, cfg.Git.ReleaseBranch = "develop", "main"
	cfg.GitHub.Labels = config.DefaultLabels()
	cfg.GitHub.Labels.Task = "work"

	var asked []string
	answer := func(_ context.Context, label, state, fields string) ([]byte, error) {
		asked = append(asked, label+"/"+state)
		if state == "open" {
			return []byte(`[{"number": 7, "title": "a ticket", "body": "", "labels": [{"name": "in-progress"}]}]`), nil
		}
		return []byte(`[]`), nil
	}

	replaceGitHub(t, true, answer)
	view := collectStatusView(context.Background(), status.Report{}, cfg, false)
	if view.Project != "demo" || view.Integration != "develop" || view.Release != "main" {
		t.Errorf("the project: %+v", view)
	}
	if view.Tickets == nil || len(view.Tickets.Open) != 1 || view.Tickets.Open[0].Stage != status.StageInProgress || view.NoTickets != "" {
		t.Errorf("the tickets: %+v (%q)", view.Tickets, view.NoTickets)
	}
	if len(asked) == 0 || asked[0] != "work/open" {
		t.Errorf("GitHub was asked %v, want the project's task label", asked)
	}

	asked = nil
	if view := collectStatusView(context.Background(), status.Report{}, cfg, true); view.Tickets != nil || !strings.Contains(view.NoTickets, "--offline") || len(asked) != 0 {
		t.Errorf("offline: %+v, asked %v", view, asked)
	}

	replaceGitHub(t, false, answer)
	if view := collectStatusView(context.Background(), status.Report{}, cfg, false); view.Tickets != nil || !strings.Contains(view.NoTickets, "no remote named origin") || len(asked) != 0 {
		t.Errorf("no remote: %+v, asked %v", view, asked)
	}

	replaceGitHub(t, true, func(context.Context, string, string, string) ([]byte, error) {
		return nil, errors.New("gh: not logged in")
	})
	if view := collectStatusView(context.Background(), status.Report{}, cfg, false); view.Tickets != nil || !strings.Contains(view.NoTickets, "gh: not logged in") || !strings.Contains(view.NoTickets, "awkit doctor") {
		t.Errorf("GitHub cannot be asked: %+v", view)
	}

	// The run: what the offline report and the marker say.
	if err := stopmark.Write(".", "stop-workflow", "worker_failed"); err != nil {
		t.Fatal(err)
	}
	report := status.Report{}
	report.Run.State, report.Run.PID, report.Run.StartTime = "running", 77, "2026-11-14T01:02:03Z"
	if view := collectStatusView(context.Background(), report, nil, true); !view.Running || view.PID != 77 || view.Since != "2026-11-14T01:02:03Z" || !view.Stopped || view.StopReason != "worker_failed" || view.Project != "" {
		t.Errorf("the run, without a configuration: %+v", view)
	}
	report.Run.State, report.Run.LockCorrupt, report.Run.LockFile = "lock_corrupt", true, filepath.Join(".ai", "state", "kickoff.lock")
	if view := collectStatusView(context.Background(), report, nil, true); len(view.Warnings) != 1 || !strings.Contains(view.Warnings[0], ".ai/state/kickoff.lock") || !strings.Contains(view.Warnings[0], "awkit reset --lock") {
		t.Errorf("a lock that cannot be read: %v", view.Warnings)
	}
	// The files of the issue that ran last are not this view's business.
	report = status.Report{Warnings: []string{"missing trace file: .ai/state/traces/issue-9.json"}}
	if view := collectStatusView(context.Background(), report, nil, true); len(view.Warnings) != 0 {
		t.Errorf("a warning about an issue's files is shown in the view: %v", view.Warnings)
	}

	// The engine's state, and what of it cannot be read.
	if err := os.MkdirAll(filepath.FromSlash(engine.LanesDir), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(filepath.FromSlash(engine.LanesDir), "3.json"), []byte(`{"issue":3,"state":"reviewing","pr":4}`), 0o644)
	os.WriteFile(filepath.Join(filepath.FromSlash(engine.LanesDir), "6.json"), []byte(`{`), 0o644)
	view = collectStatusView(context.Background(), status.Report{}, nil, true)
	if len(view.Engine.Lanes) != 1 || view.Engine.Lanes[0].PR != 4 || len(view.Warnings) != 1 || !strings.Contains(view.Warnings[0], "6.json") {
		t.Errorf("the engine's state: %+v, warnings %v", view.Engine, view.Warnings)
	}
}

// The command, start to end, in a project with tickets.
func TestCmdStatus_ShowsTheTickets(t *testing.T) {
	dir := inNewDir(t)
	if err := os.MkdirAll(filepath.Join(dir, ".ai", "state"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".ai", "config.yaml"), []byte("project: {name: demo, type: single-repo}\nrepos: [{name: root, path: ./, type: root}]\ngit: {integration_branch: main, release_branch: main}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	asked := 0
	replaceGitHub(t, true, func(_ context.Context, label, state, _ string) ([]byte, error) {
		asked++
		if state == "open" {
			return []byte(`[{"number": 9, "title": "[feat] add login", "body": "", "labels": [{"name": "worker-failed"}]},
				{"number": 16, "title": "[feat] shop checkout", "body": "", "labels": []}]`), nil
		}
		return []byte(`[{"number": 1}]`), nil
	})
	// The engine handed #9 to a person.
	lane, _ := json.Marshal(engine.Lane{Issue: 9, State: engine.NeedsYou, Why: engine.WhyWorkerFailed, Attempts: engine.Attempts{Failures: 3}})
	if err := os.MkdirAll(filepath.Join(dir, filepath.FromSlash(engine.LanesDir)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(engine.LanesDir), "9.json"), lane, 0o644); err != nil {
		t.Fatal(err)
	}

	out := captureStdout(t, func() {
		if code := cmdStatus(nil); code != 0 {
			t.Errorf("cmdStatus = %d, want 0", code)
		}
	})
	for _, want := range []string{"demo: pull requests go to main\n", "Lanes     1 in the engine's hands\n\n    #9    needs you, failed 3 of 3\n          [feat] add login\n          the implementer failed as often as it may\n",
		"Tickets   2 open, 1 done\n", "  needs you\n    #9    [feat] add login\n", "  ready\n    #16   [feat] shop checkout\n", "Next      Look at #9"} {
		if !strings.Contains(out, want) {
			t.Errorf("awkit status does not show %q:\n%s", want, out)
		}
	}

	// As JSON, for a program: the report it always was, and the tickets.
	out = captureStdout(t, func() { cmdStatus([]string{"--json"}) })
	var parsed struct {
		Run     struct{ State string } `json:"run"`
		Tickets *status.Tickets        `json:"tickets"`
		Engine  engine.View            `json:"engine"`
	}
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("awkit status --json is not JSON: %v\n%s", err, out)
	}
	if parsed.Run.State != "no_lock" || parsed.Tickets == nil || len(parsed.Tickets.Open) != 2 || parsed.Tickets.Done != 1 {
		t.Errorf("awkit status --json: %+v", parsed)
	}
	if len(parsed.Engine.Lanes) != 1 || parsed.Engine.Lanes[0].Why != engine.WhyWorkerFailed || parsed.Engine.Limits.Failures != 3 {
		t.Errorf("awkit status --json, the engine: %+v", parsed.Engine)
	}

	// Offline, and for one issue's files, GitHub is not asked.
	asked = 0
	out = captureStdout(t, func() { cmdStatus([]string{"--offline"}) })
	if asked != 0 || !strings.Contains(out, "Tickets   not asked for (--offline)") {
		t.Errorf("awkit status --offline asked GitHub %d times:\n%s", asked, out)
	}
	out = captureStdout(t, func() { cmdStatus([]string{"--issue", "9"}) })
	if asked != 0 || !strings.Contains(out, "Artifacts(issue=9):") || strings.Contains(out, "Tickets") {
		t.Errorf("awkit status --issue 9 asked GitHub %d times:\n%s", asked, out)
	}
}

// A directory that is not set up is told how to set it up, and GitHub is not
// asked about a project that is not there.
func TestCmdStatus_NotSetUp(t *testing.T) {
	inNewDir(t)
	replaceGitHub(t, true, func(context.Context, string, string, string) ([]byte, error) {
		t.Error("GitHub was asked about a directory that is not set up")
		return nil, errors.New("no")
	})
	out := captureStdout(t, func() {
		if code := cmdStatus(nil); code != 0 {
			t.Errorf("cmdStatus = %d, want 0", code)
		}
	})
	if !strings.Contains(out, "Next      awkit init sets this directory up.") {
		t.Errorf("awkit status in a directory that is not set up:\n%s", out)
	}
}

// How the last run compared with the Principal's workflow, when it had a
// shadow: how many decisions, how many differed, and the latest of those.
func TestPrintStatus_Shadow(t *testing.T) {
	at := time.Date(2026, 11, 24, 10, 5, 0, 0, time.Local)
	differs := func(i int) engine.ShadowDifference {
		return engine.ShadowDifference{At: at.Add(time.Duration(i) * time.Minute), Comparison: engine.Comparison{
			Engine:   &analyzer.Decision{NextAction: analyzer.ActionReviewPR, IssueNumber: i, PRNumber: 30},
			Analyzer: &analyzer.Decision{NextAction: analyzer.ActionDispatchWorker, IssueNumber: i, PRNumber: 30, MergeIssue: analyzer.MergeIssueConflict},
		}}
	}
	run := &engine.ShadowRun{Steps: 42, Same: 39, Known: 1, Failed: 1, Differences: []engine.ShadowDifference{differs(3)}}
	out := statusText(statusView{Shadow: run})
	for _, want := range []string{
		"Shadow    the last run compared 42 of the engine's decisions with the Principal's workflow's: 39 the same, 1 as is known, 1 different, 1 not compared\n",
		"          10:08 the engine: review_pr #3 (PR #30)\n",
		"                the Principal's workflow: dispatch_worker #3 (PR #30) to resolve its conflict\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("status does not show %q:\n%s", want, out)
		}
	}

	// Many differences: the latest are listed, the rest counted.
	run = &engine.ShadowRun{Steps: 9, Same: 2}
	for i := 1; i <= 7; i++ {
		run.Differences = append(run.Differences, differs(i))
	}
	out = statusText(statusView{Shadow: run})
	if !strings.Contains(out, "2 earlier differences are in awkit events") || strings.Contains(out, "#2 (PR") || !strings.Contains(out, "review_pr #7 (PR #30)") {
		t.Errorf("the latest differences are not the ones listed:\n%s", out)
	}

	// A run without a shadow says nothing of one.
	if out := statusText(statusView{}); strings.Contains(out, "Shadow") {
		t.Errorf("status speaks of a shadow there was not:\n%s", out)
	}
}

// The engine's lanes: each in hand with where it is, its pull request, the
// counts it used of its limits and since when; what needs a person says
// why, a lane the engine is on says what it does, and the latest verdict
// of a guardrail is shown. The step of a run that goes is said beside it.
func TestPrintStatus_Lanes(t *testing.T) {
	at := time.Now().Truncate(time.Minute)
	clock := at.Local().Format("15:04")
	view := statusView{
		Project: "demo", Integration: "develop", Running: true, PID: 7,
		Tickets: &status.Tickets{Open: []status.Ticket{{Number: 5, Title: "[feat] show the room code", Stage: status.StageInReview}}, DoneTitles: map[int]string{8: "[feat] start the match"}},
		Engine: engine.View{
			Going: true,
			Run: &engine.RunInfo{Steps: []engine.StepInfo{
				{Action: analyzer.ActionReviewPR, Issue: 5, PR: 12, Since: at},
				{Action: analyzer.ActionDispatchWorker, Issue: 11, Since: at},
			}},
			Limits: engine.Limits{Failures: 3, Reviews: 3, Conflicts: 3, Checks: 3},
			Lanes: []engine.LaneView{
				{Lane: engine.Lane{Issue: 5, State: engine.Reviewing, PR: 12, Attempts: engine.Attempts{Reviews: 1}, Since: at}, Step: &engine.StepInfo{Action: analyzer.ActionReviewPR, Issue: 5, PR: 12, Since: at}},
				{Lane: engine.Lane{Issue: 7, State: engine.NeedsYou, PR: 14, Why: engine.WhyGuardBlocked, Note: "secret-scan/1 in the diff", Since: at},
					Verdict: &engine.LaneVerdict{Verdict: guard.Verdict{Result: guard.Block, Rule: "secret-scan/1", Source: "the diff", Reason: "a token"}, At: at}},
				{Lane: engine.Lane{Issue: 9, State: engine.Resolving, Resolve: engine.ResolveRebase, PR: 15, Attempts: engine.Attempts{Failures: 2}, Since: at}},
				{Lane: engine.Lane{Issue: 8, State: engine.Merged, PR: 11, Since: at}},
				{Lane: engine.Lane{Issue: 13, State: engine.Queued, PR: 16, Attempts: engine.Attempts{Checks: 1}, Since: at}, Queue: 2},
				{Lane: engine.Lane{Issue: 14, State: engine.AwaitingApproval, PR: 17, Note: "high risk: it changes what the project depends on (go.mod)", Since: at}},
			},
			Earlier: 4,
		},
	}
	out := statusText(view)
	for _, want := range []string{
		"          the engine: the reviewer reviews PR #12 of #5 since " + clock + "\n          the engine: the implementer writes #11 since " + clock + "\n",
		"Lanes     5 in the engine's hands, 1 finished in its last run\n\n",
		"    #14   waits for your approval, PR #17, since " + clock + "\n          high risk: it changes what the project depends on (go.mod)\n          awkit lane approve 14 sends it to the merge queue; awkit lane reject 14 --note \"…\" returns it\n",
		"    #13   waits its turn to be merged, 2nd in the merge queue, PR #16, checks failed in the merge queue 1 of 3, since " + clock + "\n",
		"    #5    in review, PR #12, reviewed again 1 of 3, since " + clock + "\n          [feat] show the room code\n          now: the reviewer reviews PR #12 of #5\n",
		"    #7    needs you, PR #14, since " + clock + "\n          a guardrail stopped what an agent was to read\n          a guardrail blocked secret-scan/1 in the diff at " + clock + ": a token\n",
		"    #9    behind its base, PR #15, failed 2 of 3, since " + clock + "\n",
		"    #8    merged, PR #11, since " + clock + "\n          [feat] start the match\n",
		"    4 more ended before the last run; awkit events --issue N shows one\n\nTickets ",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("status does not show %q:\n%s", want, out)
		}
	}
	if strings.Index(out, "Lanes") > strings.Index(out, "Tickets") && strings.Contains(out, "Tickets") {
		t.Errorf("the lanes come after the tickets:\n%s", out)
	}

	// No step is said of a run that does not go, nor of an engine's run file
	// left by a run before the one that goes (the Principal's, say), nor of
	// a step that ends a run; a project the engine has not run has no lanes.
	view.Running, view.Engine.Going = false, false
	if out := statusText(view); strings.Contains(out, "the engine: ") {
		t.Errorf("a step of a run that does not go:\n%s", out)
	}
	view.Running = true
	if out := statusText(view); strings.Contains(out, "the engine: ") {
		t.Errorf("the step of an engine that does not go, while another run goes:\n%s", out)
	}
	view.Running, view.Engine.Going = true, true
	view.Engine.Run.Steps = []engine.StepInfo{{Action: analyzer.ActionAllComplete}}
	if out := statusText(view); strings.Contains(out, "the engine: ") {
		t.Errorf("the step that ends a run:\n%s", out)
	}
	if out := statusText(statusView{Project: "demo", Integration: "develop"}); strings.Contains(out, "Lanes") {
		t.Errorf("lanes the engine never had:\n%s", out)
	}

	// A lane that needs a person for another reason says what the engine
	// noted of it.
	view = statusView{Project: "demo", Integration: "develop", Engine: engine.View{Limits: engine.Limits{Failures: 3, Reviews: 3, Conflicts: 3}, Lanes: []engine.LaneView{
		{Lane: engine.Lane{Issue: 11, State: engine.NeedsYou, PR: 20, Why: engine.WhyReviewMaxRetries, Note: "the review of PR #20 was tried 3 times", Attempts: engine.Attempts{Reviews: 3}}},
	}}}
	if out := statusText(view); !strings.Contains(out, "          the review could not be completed as often as it may be tried: the review of PR #20 was tried 3 times\n") {
		t.Errorf("the engine's note of a lane that needs a person:\n%s", out)
	}
}

// Each state of a lane, and of resolving, is said in words, and each step
// the engine takes on a lane.
func TestLaneWords(t *testing.T) {
	for _, s := range engine.States {
		if _, ok := laneStates[s]; !ok {
			t.Errorf("%s is not said in words", s)
		}
	}
	for _, c := range []struct {
		lane engine.Lane
		want string
	}{
		{engine.Lane{State: engine.Resolving, Resolve: engine.ResolveConflict}, "conflicts with its base"},
		{engine.Lane{State: engine.Implementing, Resolve: engine.ResolveConflict}, "its conflict is being resolved"},
		{engine.Lane{State: engine.Implementing, Resolve: engine.ResolveRebase}, "being brought up to its base"},
	} {
		if got := laneState(c.lane); got != c.want {
			t.Errorf("%+v: %q, want %q", c.lane, got, c.want)
		}
	}
	for _, c := range []struct {
		step engine.StepInfo
		want string
	}{
		{engine.StepInfo{Action: analyzer.ActionDispatchWorker, Issue: 5}, "the implementer writes #5"},
		{engine.StepInfo{Action: analyzer.ActionCheckResult, Issue: 5}, "the implementer writes #5"},
		{engine.StepInfo{Action: analyzer.ActionDispatchWorker, Issue: 5, PR: 9, Merge: analyzer.MergeIssueConflict}, "the resolver resolves the conflict of PR #9 of #5"},
		{engine.StepInfo{Action: analyzer.ActionDispatchWorker, Issue: 5, PR: 9, Merge: analyzer.MergeIssueRebase}, "PR #9 of #5 is brought up to its base"},
		{engine.StepInfo{Action: analyzer.ActionReviewPR, Issue: 5, PR: 9}, "the reviewer reviews PR #9 of #5"},
		{engine.StepInfo{Action: engine.ActionMerge, Issue: 5, PR: 9}, "the merge queue merges PR #9 of #5"},
		{engine.StepInfo{Action: analyzer.ActionNone, Issue: 5}, ""},
	} {
		if got := stepWords(c.step); got != c.want {
			t.Errorf("%+v: %q, want %q", c.step, got, c.want)
		}
	}
	for _, why := range []string{engine.WhyWorkerFailed, engine.WhyNeedsHumanReview, engine.WhyReviewMaxRetries, engine.WhyConflictRetries, engine.WhyNoPR, engine.WhyMergeBlocked,
		engine.WhyGuardBlocked, engine.WhyGuardOutput, engine.WhyInvalidTicket, engine.WhyDependencyCycle, engine.WhyPerson, engine.WhyAgentRefused, engine.WhyWorkerLost,
		engine.WhyDiffPolicy, engine.WhyChecksStuck, engine.WhyCheckRetries, engine.WhyMaintainer} {
		if engine.WhyText(why) == why {
			t.Errorf("%s is not said in words", why)
		}
	}
}

// A lane's place in the merge queue, in words.
func TestQueuePlace(t *testing.T) {
	for place, want := range map[int]string{1: "the next to be merged", 2: "2nd in the merge queue", 3: "3rd in the merge queue", 4: "4th in the merge queue",
		11: "11th in the merge queue", 12: "12th in the merge queue", 13: "13th in the merge queue", 21: "21st in the merge queue", 22: "22nd in the merge queue", 101: "101st in the merge queue", 111: "111th in the merge queue"} {
		if got := queuePlace(place); got != want {
			t.Errorf("%d: %q, want %q", place, got, want)
		}
	}
}

// What a person set of the lanes: a pause and where it was, a priority, a
// group, a hold; what they can do of each; the run's steps at once.
func TestPrintStatus_WhatAPersonSet(t *testing.T) {
	at := time.Now().Truncate(time.Minute)
	pinned := at.Add(-time.Hour)
	view := statusView{
		Project: "demo", Integration: "develop", Running: true, PID: 7,
		Engine: engine.View{
			Going:  true,
			Run:    &engine.RunInfo{Parallel: 3},
			Limits: engine.Limits{Failures: 3, Reviews: 3, Conflicts: 3, Checks: 3},
			Lanes: []engine.LaneView{
				{Lane: engine.Lane{Issue: 5, State: engine.Paused, Resume: engine.Reviewing, PR: 12, Priority: 2, Since: at}},
				{Lane: engine.Lane{Issue: 6, State: engine.Ready, Pinned: pinned, Since: at}},
				{Lane: engine.Lane{Issue: 7, State: engine.Ready, Pinned: pinned, Since: at}},
				{Lane: engine.Lane{Issue: 8, State: engine.Ready, Pinned: at, Since: at}},
				{Lane: engine.Lane{Issue: 9, State: engine.Queued, PR: 14, Hold: true, Since: at}},
				{Lane: engine.Lane{Issue: 10, State: engine.NeedsYou, Why: engine.WhyWorkerFailed, Since: at}},
				{Lane: engine.Lane{Issue: 11, State: engine.Paused, Resume: engine.Resolving, Resolve: engine.ResolveRebase, Since: at}},
			},
		},
	}
	clock := at.Local().Format("15:04")
	out := statusText(view)
	for _, want := range []string{
		"          up to 3 steps at once; awkit lane parallel N changes it for this run\n",
		"    #5    paused (it was in review), priority 2, PR #12, since " + clock + "\n          awkit lane resume 5 lets it go on; awkit lane cancel 5 drops it\n",
		"    #6    ready, done together with #7, since " + clock + "\n",
		"    #7    ready, done together with #6, since " + clock + "\n",
		"    #8    ready, pinned to go early, since " + clock + "\n",
		"    #9    waits its turn to be merged, held: not to be merged yet, PR #14, since " + clock + "\n          awkit lane release 9 lets it be merged\n",
		"    #10   needs you, since " + clock + "\n          the implementer failed as often as it may\n          awkit lane resume 10 lets it go on once it is dealt with\n",
		"    #11   paused (it was behind its base), since " + clock + "\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("status does not show %q:\n%s", want, out)
		}
	}
	view.Engine.Run.Parallel = 1
	if out := statusText(view); !strings.Contains(out, "up to 1 step at once;") {
		t.Errorf("one step:\n%s", out)
	}
	view.Engine.Run.Parallel = 0
	if out := statusText(view); strings.Contains(out, "at once;") {
		t.Errorf("a run file without its steps at once:\n%s", out)
	}

	// With no run going, the next step says how the paused and held go on.
	view.Running, view.Engine.Going = false, false
	next := nextStep(view)
	if !strings.HasPrefix(next, "#5, #11 are paused: awkit lane resume N lets one go on. #9 is held from its merge: awkit lane release 9 lets it be merged. ") {
		t.Errorf("next: %s", next)
	}
	view.Engine.Lanes = view.Engine.Lanes[:1]
	view.Engine.Lanes = append(view.Engine.Lanes,
		engine.LaneView{Lane: engine.Lane{Issue: 9, State: engine.Queued, Hold: true}},
		engine.LaneView{Lane: engine.Lane{Issue: 12, State: engine.Queued, Hold: true}},
		engine.LaneView{Lane: engine.Lane{Issue: 13, State: engine.Reviewing, Hold: true}})
	if next := nextStep(view); !strings.HasPrefix(next, "#5 is paused: awkit lane resume 5 lets it go on. #9, #12 are held from their merge: awkit lane release N lets one be merged. ") {
		t.Errorf("next: %s", next)
	}
	view.Running = true
	if next := nextStep(view); strings.Contains(next, "paused") {
		t.Errorf("next while a run goes: %s", next)
	}
}

// What the agents used: the run's against its budget, each lane's, the runs
// whose cost is not known; a lane the engine paused for its budget says why.
func TestPrintStatus_TheSpend(t *testing.T) {
	at := time.Now().Truncate(time.Minute)
	view := statusView{
		Project: "demo", Integration: "develop", Running: true, PID: 7,
		Engine: engine.View{
			Going:  true,
			Run:    &engine.RunInfo{Spent: engine.Spent{Runs: 3, DurationMS: 25 * 60000, InputTokens: 1_250_000, OutputTokens: 4_500, CostUSD: 0.45, Unknown: 2}},
			Budget: config.Budget{RunUSD: 5, RunMinutes: 60, LaneMinutes: 30},
			Limits: engine.Limits{Failures: 3, Reviews: 3, Conflicts: 3, Checks: 3},
			Lanes: []engine.LaneView{
				{Lane: engine.Lane{Issue: 5, State: engine.Paused, Resume: engine.Reviewing, Why: engine.WhyBudget, Note: "its ticket reached its budget: its agents ran 40 minutes of the 30 minutes they may", Since: at},
					Spent: &engine.Spent{Runs: 1, DurationMS: 40 * 60000, InputTokens: 613_166, OutputTokens: 2_447, Unknown: 1}},
				{Lane: engine.Lane{Issue: 6, State: engine.Reviewing, Since: at}, Spent: &engine.Spent{Runs: 1, DurationMS: 20_000, CostUSD: 0.2}},
			},
		},
	}
	out := statusText(view)
	for _, want := range []string{
		"          this run: $0.45, 25 minutes, 1.2M tokens in and 4k out; the cost of 2 runs is not known (Codex reports none) (budget $5.00, 60 minutes)\n",
		"          paused by the engine: its ticket's agents spent what its budget allows (its ticket reached its budget: its agents ran 40 minutes of the 30 minutes they may)\n",
		"          agents: cost not known (Codex reports none), 40 minutes, 613k tokens in and 2k out (budget 30 minutes)\n",
		"          agents: $0.20, under a minute (budget 30 minutes)\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("status does not show %q:\n%s", want, out)
		}
	}
	view.Running, view.Engine.Going = false, false
	if out := statusText(view); !strings.Contains(out, "          the last run: $0.45") {
		t.Errorf("the last run's spend:\n%s", out)
	}
	view.Engine.Run.Spent = engine.Spent{}
	if out := statusText(view); strings.Contains(out, "run: $") {
		t.Errorf("a run that spent nothing:\n%s", out)
	}
	if got := tokens(999); got != "999" {
		t.Errorf("tokens: %s", got)
	}
	if got := budgetOf(0, 0); got != "" {
		t.Errorf("no budget: %q", got)
	}
	if got := budgetOf(0, 1); got != " (budget 1 minute)" {
		t.Errorf("a budget of a minute: %q", got)
	}
	if got := budgetOf(0.5, 2.5); got != " (budget $0.50, 2.5 minutes)" {
		t.Errorf("a budget of fractions: %q", got)
	}
}

// A lane the engine paused for an anomaly rule says why; how often a lane
// was sent back to its implementer is said of its limit, or alone when the
// rule is off.
func TestPrintStatus_TheAnomalies(t *testing.T) {
	at := time.Now().Truncate(time.Minute)
	view := statusView{
		Project: "demo", Integration: "develop",
		Engine: engine.View{
			Limits: engine.Limits{Failures: 3, Reviews: 3, Conflicts: 3, Checks: 3, Rounds: 3, Triages: 3},
			Lanes: []engine.LaneView{
				{Lane: engine.Lane{Issue: 5, State: engine.Paused, Resume: engine.Rework, PR: 12, Why: engine.WhyRounds, Note: "it was sent back to its implementer 4 times, more than the 3 the rule allows", Attempts: engine.Attempts{Rounds: 4}, Since: at},
					Verdict: &engine.LaneVerdict{Verdict: guard.Verdict{Result: guard.Block, Stage: guard.StageMonitor, Rule: engine.RuleRounds, Source: "issue #5", Reason: "it was sent back to its implementer 4 times"}, At: at}},
				{Lane: engine.Lane{Issue: 6, State: engine.Rework, PR: 13, Attempts: engine.Attempts{Rounds: 1, Checks: 1}, Since: at},
					Verdict: &engine.LaneVerdict{Verdict: guard.Verdict{Result: guard.Flag, Stage: guard.StageMonitor, Rule: engine.RuleSpike, Source: "issue #6", Reason: "a run of its reviewer used 50000 tokens"}, At: at}},
				// A ticket a step's error left for its owner, triaged twice before.
				{Lane: engine.Lane{Issue: 4, State: engine.NeedsYou, Resume: engine.Reviewing, PR: 11, Why: engine.WhyStepError, Note: "its review ended with an error: git fetch: no host. The triage: 要人看。", Attempts: engine.Attempts{Triages: 2}, Since: at}},
			},
		},
	}
	clock := at.Local().Format("15:04")
	out := statusText(view)
	for _, want := range []string{
		"PR #11, errors of its steps triaged 2 of 3, since " + clock + "\n",
		"          awkit lane resume 4 has it go on from the step that failed, once what the error says is dealt with\n",
		"          a step of it ended with an error the engine has no move for: its review ended with an error: git fetch: no host. The triage: 要人看。\n",
		"    #5    paused (it was back to its implementer), PR #12, sent back to its implementer 4 of 3, since " + clock + "\n",
		"          paused by the engine: it was sent back to its implementer more often than the anomaly rule allows (it was sent back to its implementer 4 times, more than the 3 the rule allows)\n",
		"    #6    back to its implementer, PR #13, checks failed in the merge queue 1 of 3, sent back to its implementer 1 of 3, since " + clock + "\n",
		"          the engine's monitor flagged it at " + clock + ": a run of its reviewer used 50000 tokens\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("status does not show %q:\n%s", want, out)
		}
	}
	// What paused it is said once.
	if strings.Contains(out, "a guardrail") || strings.Contains(out, "monitor stopped") {
		t.Errorf("the monitor's verdict is said twice:\n%s", out)
	}
	view.Engine.Lanes[0].State, view.Engine.Lanes[0].Why = engine.Rework, ""
	if out := statusText(view); !strings.Contains(out, "          the engine's monitor stopped it at "+clock+": it was sent back to its implementer 4 times\n") {
		t.Errorf("let go on:\n%s", out)
	}
	view.Engine.Limits.Rounds = 0
	if out := statusText(view); !strings.Contains(out, "sent back to its implementer 1, since") {
		t.Errorf("the rule off:\n%s", out)
	}
	// A ticket the triage proposes to leave out: the two answers are said,
	// and no other ticket is told to cancel.
	skip := &view.Engine.Lanes[len(view.Engine.Lanes)-1]
	if skip.Issue != 4 {
		t.Fatalf("the last lane is #%d", skip.Issue)
	}
	skip.Why = engine.WhyTriageSkip
	out = statusText(view)
	if !strings.Contains(out, "          the triage of a step's error proposes to leave the ticket out: its review ended with an error") ||
		!strings.Contains(out, "          awkit lane cancel 4 leaves it out, as the triage proposes; awkit lane resume 4 has it go on from the step that failed\n") ||
		strings.Count(out, "awkit lane cancel") != 1 || strings.Contains(out, "awkit lane resume 4 lets it go on once it is dealt with") {
		t.Errorf("a ticket the triage would leave out:\n%s", out)
	}
	// Another reason to wait is said as it was.
	skip.Why, skip.Note = engine.WhyMergeBlocked, "protected"
	if out := statusText(view); !strings.Contains(out, "          awkit lane resume 4 lets it go on once it is dealt with\n") || strings.Contains(out, "the step that failed") {
		t.Errorf("another reason:\n%s", out)
	}
}

package engine

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/agent"
	"github.com/silver2dream/ai-workflow-kit/internal/analyzer"
	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/trace"
	"github.com/silver2dream/ai-workflow-kit/internal/worker"
	"github.com/silver2dream/ai-workflow-kit/internal/workflow"
)

const minute = int64(60000)

// What runs of agents used adds up: the cost of what was reported, the
// runs whose cost was not; a budget is reached at its bound, in dollars or
// in minutes.
func TestSpent(t *testing.T) {
	var s Spent
	s.Add(Spend{Role: SpendReviewer, Backend: "claude-code", DurationMS: 2 * minute, InputTokens: 100, CachedTokens: 40, OutputTokens: 10, CostUSD: 0.25, CostKnown: true})
	s.Add(Spend{Role: SpendImplementer, Backend: "codex", DurationMS: 3 * minute, InputTokens: 600_000, OutputTokens: 2_000})
	if s.Runs != 2 || s.DurationMS != 5*minute || s.InputTokens != 600_100 || s.CachedTokens != 40 || s.OutputTokens != 2_010 || s.CostUSD != 0.25 || s.Unknown != 1 || s.Minutes() != 5 {
		t.Fatalf("spent: %+v", s)
	}
	for _, c := range []struct {
		usd, minutes float64
		want         string
	}{
		{0, 0, ""},
		{0.25, 0, "it spent $0.25 of the $0.25 it may"},
		{0.26, 0, ""},
		{0, 5, "its agents ran 5 minutes of the 5 minutes they may"},
		{0, 6, ""},
		{1, 4, "its agents ran 5 minutes of the 4 minutes they may"},
		{0, 1, "its agents ran 5 minutes of the 1 minute they may"},
		{0, 2.5, "its agents ran 5 minutes of the 2.5 minutes they may"},
	} {
		if got := over(s, c.usd, c.minutes); got != c.want {
			t.Errorf("over $%v, %v minutes: %q, want %q", c.usd, c.minutes, got, c.want)
		}
	}
	for backend, want := range map[string]bool{"claude-code": true, "codex": false, "": false} {
		if costReported(backend, 0) != want {
			t.Errorf("%q reports its cost: %v", backend, !want)
		}
	}
	if !costReported("codex", 0.1) {
		t.Error("a cost above 0 was reported")
	}
	sp := SpendOf(7, SpendReviewer, agent.Profile{Backend: "claude-code", Model: "opus"}, agent.Usage{DurationMS: 14105, InputTokens: 21286, CachedTokens: 31720, OutputTokens: 1208, CostUSD: 0.2})
	if sp != (Spend{Issue: 7, Role: SpendReviewer, Backend: "claude-code", Model: "opus", DurationMS: 14105, InputTokens: 21286, CachedTokens: 31720, OutputTokens: 1208, CostUSD: 0.2, CostKnown: true}) {
		t.Errorf("spend of a run: %+v", sp)
	}
	words := budgetWords(Spent{Runs: 3, DurationMS: 31 * minute, CostUSD: 1.5, Unknown: 2}, config.Budget{LaneUSD: 2, LaneMinutes: 30})
	if words != "AI 跑了 31 分鐘（上限 30 分鐘），花了 $1.50（上限 $2.00），另有 2 次的金額不明" {
		t.Errorf("words: %s", words)
	}
	// None reported its cost: it did not cost $0.
	if words := budgetWords(Spent{Runs: 1, DurationMS: 3 * minute, Unknown: 1}, config.Budget{LaneMinutes: 1}); words != "AI 跑了 3 分鐘（上限 1 分鐘），金額不明（Codex 不回報金額）" {
		t.Errorf("words: %s", words)
	}
}

// A spend is an event, its ticket's total (kept), and the run's; a run of
// nothing is none.
func TestEngine_Spend(t *testing.T) {
	f := newEngineFixture(t)
	var told []Spent
	f.e.OnSpent = func(s Spent) { told = append(told, s) }
	f.e.spend(Spend{Issue: 5, Role: SpendImplementer, Backend: "codex", DurationMS: 2 * minute, InputTokens: 10})
	f.e.spend(Spend{Issue: 5, Role: SpendReviewer, Backend: "claude-code", DurationMS: minute, CostUSD: 0.2, CostKnown: true})
	f.e.spend(Spend{Issue: 6, Role: SpendReviewer, Backend: "claude-code", DurationMS: minute, CostUSD: 0.1, CostKnown: true})
	f.e.spend(Spend{Issue: 6, Role: SpendReviewer})
	five, err := ReadSpent(f.e.Root, 5)
	if err != nil || five.Runs != 2 || five.DurationMS != 3*minute || five.CostUSD != 0.2 || five.Unknown != 1 {
		t.Errorf("#5: %+v, %v", five, err)
	}
	if run := f.e.RunSpent(); run.Runs != 3 || run.CostUSD < 0.2999 || run.CostUSD > 0.3001 || len(told) != 3 || told[2] != run {
		t.Errorf("the run: %+v, told %v", run, told)
	}
	if none, err := ReadSpent(f.e.Root, 9); err != nil || none != (Spent{}) {
		t.Errorf("a ticket nothing ran for: %+v, %v", none, err)
	}
	events, _ := trace.NewEventReader(f.e.Root).ReadSession(Session)
	n := 0
	for _, e := range events {
		if e.Type == TypeSpend {
			n++
		}
	}
	if n != 3 {
		t.Errorf("%d spend events", n)
	}
	writeFile(t, spendFile(f.e.Root, 7), "{")
	if _, err := ReadSpent(f.e.Root, 7); err == nil {
		t.Error("a spend file that cannot be read")
	}
	// One that cannot be read is counted from now.
	f.e.spend(Spend{Issue: 7, Role: SpendReviewer, DurationMS: minute})
	if s, err := ReadSpent(f.e.Root, 7); err != nil || s.Runs != 1 {
		t.Errorf("#7 after a file that could not be read: %+v, %v", s, err)
	}
}

// regate makes steps that ran wait to be let go again.
func (p *parallelFixture) regate(names ...string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, name := range names {
		p.gates[name] = make(chan struct{})
	}
}

// spending makes a kind of step say what its agent used, as it ends.
func (p *parallelFixture) spending(kind string, role string, sp func(Lane) Spend) {
	inner := map[string]*Step{"implement": &p.e.Implement, "review": &p.e.Review}[kind]
	step := *inner
	*inner = func(ctx context.Context, l Lane) (Transition, error) {
		t, err := step(ctx, l)
		if err == nil {
			s := sp(l)
			s.Issue, s.Role = l.Issue, role
			p.e.spend(s)
		}
		return t, err
	}
}

// A lane whose ticket reached its budget is paused once a step of it ends:
// told on its issue, let go on for one step more, and left while it waits for
// its merge, which spends nothing.
func TestEngine_TheLanesBudget(t *testing.T) {
	p := newParallelFixture(t, 1, apart(1)...)
	p.e.Shadow = nil
	p.e.Budget = config.Budget{LaneMinutes: 30}
	writes := 0
	p.spending("implement", SpendImplementer, func(Lane) Spend {
		writes++
		return Spend{Backend: "codex", DurationMS: 40 * minute}
	})
	p.spending("review", SpendReviewer, func(Lane) Spend {
		return Spend{Backend: "claude-code", DurationMS: minute, CostUSD: 0.2, CostKnown: true}
	})
	reviews := 0
	p.answer("review", func(l Lane) Transition {
		reviews++
		if reviews == 1 {
			return goTo(Rework, CauseChangesWanted)(l)
		}
		return approve(l)
	})
	done := p.runAsync(t.Context())
	p.expect("implement #1")
	p.let("implement #1")
	if r := p.wait(done); r.end != analyzer.ReasonNeedsHumanReview || r.err != nil {
		t.Fatalf("ended %q, %v\n%s", r.end, r.err, p.log.String())
	}
	l := p.lane(1)
	if l.State != Paused || l.Resume != Reviewing || l.Why != WhyBudget || !strings.Contains(l.Note, "its agents ran 40 minutes of the 30 minutes they may") {
		t.Fatalf("paused by its budget: %+v", l)
	}
	if c := p.comments(); !strings.Contains(c, "#1 ## AWK：這張工單的預算到了，先暫停\n\nAI 跑了 40 分鐘（上限 30 分鐘），金額不明（Codex 不回報金額）。") || !strings.Contains(c, "awkit lane resume 1") {
		t.Errorf("comments: %s", c)
	}

	// Let go: one step more, which spends, and it is paused again.
	if r := p.give(Command{Kind: CommandResume, Issue: 1}); r.Result != Applied {
		t.Fatal(r)
	}
	done = p.runAsync(t.Context())
	p.expect("review #1")
	p.let("review #1")
	if r := p.wait(done); r.end != analyzer.ReasonNeedsHumanReview {
		t.Fatalf("ended %q\n%s", r.end, p.log.String())
	}
	if l := p.lane(1); l.State != Paused || l.Resume != Rework {
		t.Fatalf("paused again: %+v", l)
	}
	// Let go again, with the budget raised: written, approved, merged. Its
	// review left it in the queue past the budget: not paused there.
	p.e.Budget = config.Budget{LaneMinutes: 82}
	p.give(Command{Kind: CommandResume, Issue: 1})
	p.regate("implement #1", "review #1")
	done = p.runAsync(t.Context())
	p.expect("implement #1")
	p.let("implement #1")
	p.expect("review #1")
	p.let("review #1")
	if r := p.wait(done); r.end != EndComplete || r.err != nil {
		t.Fatalf("ended %q, %v\n%s", r.end, r.err, p.log.String())
	}
	if l := p.lane(1); l.State != Merged || writes != 2 {
		t.Errorf("lane %+v, written %d times", l, writes)
	}
	if s, _ := ReadSpent(p.e.Root, 1); s.Minutes() != 82 || s.Runs != 4 {
		t.Errorf("spent: %+v", s)
	}
}

// The run's budget reached: nothing new starts, the step that runs ends,
// and the run ends for its budget.
func TestEngine_TheRunsBudget(t *testing.T) {
	p := newParallelFixture(t, 2, apart(1, 2, 3)...)
	p.e.Shadow = nil
	p.e.Budget = config.Budget{RunUSD: 1}
	p.spending("implement", SpendImplementer, func(l Lane) Spend {
		return Spend{Backend: "claude-code", DurationMS: minute, CostUSD: 0.6, CostKnown: true}
	})
	done := p.runAsync(t.Context())
	p.expect("implement #1", "implement #2")
	p.let("implement #1")
	// $0.60: a review starts; #3 waits for a slot.
	p.expect("review #1")
	p.let("implement #2")
	// $1.20: nothing more starts; the review that runs ends.
	p.quiet()
	p.let("review #1")
	if r := p.wait(done); r.end != EndBudget || r.err != nil {
		t.Fatalf("ended %q, %v\n%s", r.end, r.err, p.log.String())
	}
	if !strings.Contains(p.log.String(), "the run's budget is reached: it spent $1.20 of the $1.00 it may") {
		t.Errorf("log:\n%s", p.log.String())
	}
	if l := p.lane(3); l.State != Ready {
		t.Errorf("#3 started: %+v", l)
	}
	if l := p.lane(1); l.State != Merged {
		t.Errorf("#1 was not done: %+v", l)
	}
}

// A lane a step left waiting for a person is left so, past its budget: why it
// waits is its own.
func TestEngine_TheLanesBudgetLeavesWhoWaits(t *testing.T) {
	p := newParallelFixture(t, 1, apart(1)...)
	p.e.Shadow = nil
	p.e.Budget = config.Budget{LaneMinutes: 30}
	p.spending("implement", SpendImplementer, func(Lane) Spend { return Spend{Backend: "codex", DurationMS: 40 * minute} })
	p.answer("implement", goTo(NeedsYou, CauseEscalated, withWhy(WhyWorkerFailed)))
	done := p.runAsync(t.Context())
	p.expect("implement #1")
	p.let("implement #1")
	if r := p.wait(done); r.end != analyzer.ReasonWorkerFailed || r.err != nil {
		t.Fatalf("ended %q, %v\n%s", r.end, r.err, p.log.String())
	}
	if l := p.lane(1); l.State != NeedsYou || l.Why != WhyWorkerFailed {
		t.Errorf("lane %+v", l)
	}
	if c := p.comments(); strings.Contains(c, "預算") {
		t.Errorf("comments: %s", c)
	}
}

// Past the run's budget, what runs an agent does not start; reading a
// Worker's result and the merge do.
func TestSpends(t *testing.T) {
	for action, want := range map[string]bool{
		analyzer.ActionDispatchWorker: true, analyzer.ActionReviewPR: true,
		analyzer.ActionCheckResult: false, ActionMerge: false,
	} {
		if spends(action) != want {
			t.Errorf("%s spends: %v", action, !want)
		}
	}
}

// Past the run's budget the round decides as ever, and only an agent does
// not start: a run with nothing for an agent to do ends as it would. A lane
// in the queue without a pull request is no merge: it goes to a person.
func TestEngine_PastTheRunsBudgetNothingForAnAgent(t *testing.T) {
	f := newEngineFixture(t, task(12))
	f.e.Shadow = nil
	f.e.Budget = config.Budget{RunMinutes: 1}
	f.e.runSpent = Spent{Runs: 1, DurationMS: 2 * minute}
	f.put(12, Transition{To: Ready, Cause: CauseOpened}, Transition{To: Implementing, Cause: CauseDispatched},
		Transition{To: Reviewing, Cause: CauseImplemented}, Transition{To: Queued, Cause: CauseApproved})
	if end := f.run(); end != analyzer.ReasonNeedsHumanReview {
		t.Fatalf("ended %q\n%s", end, f.log.String())
	}
	if l := f.e.Journal.Lane(12); l.State != NeedsYou {
		t.Errorf("lane %+v", l)
	}

	// All done: the run says so, not that its budget was spent.
	g := newEngineFixture(t)
	g.e.Shadow = nil
	g.e.Budget = config.Budget{RunUSD: 0.01}
	g.e.runSpent = Spent{Runs: 1, CostUSD: 0.2}
	g.an.next = []*analyzer.Decision{{NextAction: analyzer.ActionAllComplete}}
	if end := g.run(); end != EndComplete {
		t.Fatalf("ended %q\n%s", end, g.log.String())
	}
}

// The Worker's spend is its result's metrics, of the result it wrote for this
// dispatch; one older is not counted again.
func TestWorkerSteps_TheSpend(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 11, 30, 9, 0, 30, 0, time.UTC)
	var told []Spend
	result := &worker.IssueResult{TimestampUTC: now.Format(time.RFC3339), Metrics: worker.ResultMetrics{DurationSeconds: 156, TokensIn: 613166, TokensOut: 2447}}
	w := &WorkerSteps{Root: root, Backend: "codex", Spent: func(s Spend) { told = append(told, s) },
		result: func(string, int) (*worker.IssueResult, error) { return result, nil }}
	w.spent(38, now.Add(-time.Minute))
	if len(told) != 1 || told[0] != (Spend{Issue: 38, Role: SpendImplementer, Backend: "codex", DurationMS: 156000, InputTokens: 613166, OutputTokens: 2447}) {
		t.Fatalf("told %+v", told)
	}
	// Within the second it started: the result's time has no fraction.
	w.spent(38, now.Add(400*time.Millisecond))
	if len(told) != 2 {
		t.Errorf("a result of the same second is not counted")
	}
	w.spent(38, now.Add(2*time.Second))
	if len(told) != 2 {
		t.Errorf("an older result is counted again")
	}
	w.Backend = "claude-code"
	result.Metrics.CostUSD = 0.8
	w.spent(38, now.Add(-time.Minute))
	if s := told[2]; !s.CostKnown || s.CostUSD != 0.8 {
		t.Errorf("a Claude Code Worker's cost: %+v", s)
	}
	w.result = func(string, int) (*worker.IssueResult, error) { return nil, os.ErrNotExist }
	w.spent(38, now.Add(-time.Minute))
	w.Spent = nil
	w.result = func(string, int) (*worker.IssueResult, error) { t.Fatal("read with no one to tell"); return nil, nil }
	w.spent(38, now)
	if len(told) != 3 {
		t.Errorf("told %d", len(told))
	}
}

// A Worker stopped as it works used what it used: it counts.
func TestWorkerSteps_TheSpendOfAStoppedWorker(t *testing.T) {
	f := newEngineFixture(t, task(12))
	tw := withTheWorker(f, 0, 0)
	w := tw.steps()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w.dispatch = func(context.Context, worker.DispatchOptions) (*worker.DispatchOutput, error) {
		cancel()
		return nil, context.Canceled
	}
	var told []Spend
	w.Spent, w.Backend = func(s Spend) { told = append(told, s) }, "codex"
	w.result = func(string, int) (*worker.IssueResult, error) {
		return &worker.IssueResult{TimestampUTC: tw.clock.Format(time.RFC3339), Metrics: worker.ResultMetrics{DurationSeconds: 90}}, nil
	}
	if _, err := w.Implement(ctx, Lane{Issue: 12, State: Implementing}); err == nil {
		t.Fatal("a stopped Worker's step ended well")
	}
	if len(told) != 1 || told[0].DurationMS != 90000 {
		t.Errorf("told %+v", told)
	}
}

// awkit run reports the end of a run it knows; one it does not know it
// reports as error_exit.
func TestEnds_AreTheWorkflows(t *testing.T) {
	for _, end := range []string{EndComplete, EndInterrupted, EndBudget} {
		if !workflow.IsValidExitReason(end) {
			t.Errorf("awkit run reports %s as error_exit", end)
		}
	}
}

// The run file keeps the run's spend; the view gives each lane its ticket's
// spend, and the budgets.
func TestServe_TheRunsSpend(t *testing.T) {
	f := serveFixture(t, func(ctx context.Context) error { return nil })
	f.e.Implement = func(ctx context.Context, l Lane) (Transition, error) {
		f.e.spend(Spend{Issue: l.Issue, Role: SpendImplementer, Backend: "claude-code", DurationMS: minute, CostUSD: 0.5, CostKnown: true})
		return Transition{Issue: l.Issue, From: l.State, To: Rework, Cause: CauseImplementFail}, nil
	}
	f.e.Budget = config.Budget{RunUSD: 1.2}
	end, err := Serve(context.Background(), f.e, quick)
	if err != nil || end != EndBudget {
		t.Fatalf("ended %q, %v", end, err)
	}
	r, _ := ReadRun(f.e.Root)
	if r.Spent.Runs != 3 || r.Spent.CostUSD != 1.5 || r.Reason != EndBudget {
		t.Errorf("run file: %+v", r)
	}
	cfg := &config.Config{Engine: config.Engine{Budget: config.Budget{LaneUSD: 2, RunUSD: 1.2}}}
	v := Look(f.e.Root, cfg, time.Now())
	if v.Budget.LaneUSD != 2 || v.Run == nil || v.Run.Spent.CostUSD != 1.5 {
		t.Errorf("view: %+v", v)
	}
	var twelve *LaneView
	for i := range v.Lanes {
		if v.Lanes[i].Issue == 12 {
			twelve = &v.Lanes[i]
		}
	}
	if twelve == nil || twelve.Spent == nil || twelve.Spent.Runs != 3 {
		t.Errorf("#12's spend: %+v", twelve)
	}
	data, _ := json.Marshal(v)
	if !strings.Contains(string(data), `"budget":{"RunUSD":1.2`) && !strings.Contains(string(data), `"budget":{`) {
		t.Errorf("the view's budget: %s", data)
	}
	if _, err := os.Stat(filepath.Join(f.e.Root, filepath.FromSlash(SpendDir), "12.json")); err != nil {
		t.Error(err)
	}
}

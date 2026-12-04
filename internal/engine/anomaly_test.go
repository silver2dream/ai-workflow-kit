package engine

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/analyzer"
	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/guard"
	"github.com/silver2dream/ai-workflow-kit/internal/trace"
)

// A lane counts the times it was sent back to its implementer; a person who
// lets it go on from the pause that led to starts the count again, and a
// reopened ticket does.
func TestLane_Rounds(t *testing.T) {
	at := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	l := &Lane{Issue: 5, State: Reviewing, PR: 50}
	step := func(to State, cause Cause, set ...func(*Transition)) {
		t.Helper()
		tr := Transition{Issue: 5, From: l.State, To: to, Cause: cause, At: at}
		for _, s := range set {
			s(&tr)
		}
		next, err := Apply(l, tr)
		if err != nil {
			t.Fatal(err)
		}
		l = next
	}
	step(Rework, CauseChangesWanted)
	step(Implementing, CauseDispatched)
	step(Reviewing, CauseImplemented)
	step(Queued, CauseApproved, func(t *Transition) { t.Approved = "abc" })
	step(Rework, CauseCheckFailed)
	if l.Attempts.Rounds != 2 || l.Attempts.Checks != 1 {
		t.Fatalf("attempts %+v", l.Attempts)
	}
	// A pause for another reason leaves the count.
	step(Paused, CausePaused, func(t *Transition) { t.Why = WhyBudget })
	step(Rework, CauseResumed)
	if l.Attempts.Rounds != 2 {
		t.Errorf("after a budget pause: %+v", l.Attempts)
	}
	step(Paused, CausePaused, func(t *Transition) { t.Why = WhyRounds })
	step(Rework, CauseResumed)
	if l.Attempts.Rounds != 0 || l.Attempts.Checks != 1 {
		t.Errorf("after a pause for its rounds: %+v", l.Attempts)
	}
}

// anomalyFixture is a run of one ticket whose review asks for changes, with
// the anomaly rules set.
func anomalyFixture(t *testing.T, a Anomalies) *parallelFixture {
	p := newParallelFixture(t, 1, apart(1)...)
	p.e.Shadow = nil
	p.e.Anomalies = a
	p.answer("review", goTo(Rework, CauseChangesWanted))
	return p
}

// A lane sent back to its implementer more often than the rule allows is
// paused for a person, said on its issue and in the monitor's verdict; let
// go on, it may go round as often again.
func TestEngine_TooManyRounds(t *testing.T) {
	p := anomalyFixture(t, Anomalies{Rounds: 1})
	done := p.runAsync(t.Context())
	p.expect("implement #1")
	p.let("implement #1")
	p.expect("review #1")
	p.let("review #1")
	p.regate("implement #1", "review #1")
	p.expect("implement #1")
	p.let("implement #1")
	p.expect("review #1")
	p.let("review #1")
	if r := p.wait(done); r.end != analyzer.ReasonNeedsHumanReview || r.err != nil {
		t.Fatalf("ended %q, %v\n%s", r.end, r.err, p.log.String())
	}
	l := p.lane(1)
	if l.State != Paused || l.Resume != Rework || l.Why != WhyRounds || l.Attempts.Rounds != 2 || !strings.Contains(l.Note, "sent back to its implementer 2 times, more than the 1") {
		t.Fatalf("lane %+v", l)
	}
	if c := p.comments(); !strings.Contains(c, "## AWK：這張工單來回太多次，先暫停\n\n它已經被送回執行者 2 次") || !strings.Contains(c, "awkit lane resume 1") {
		t.Errorf("comments: %s", c)
	}
	if v := eventsWith(t, p.e.Root, RuleRounds); len(v) != 1 || !strings.Contains(v[0], `"result":"block"`) || !strings.Contains(v[0], `"stage":"monitor"`) {
		t.Errorf("verdicts: %v", v)
	}

	// Let go on: it goes round once more before it is paused again.
	if r := p.give(Command{Kind: CommandResume, Issue: 1}); r.Result != Applied {
		t.Fatal(r)
	}
	if l := p.lane(1); l.State != Rework || l.Attempts.Rounds != 0 {
		t.Fatalf("let go on: %+v", l)
	}
	p.regate("implement #1", "review #1")
	done = p.runAsync(t.Context())
	p.expect("implement #1")
	p.let("implement #1")
	p.expect("review #1")
	p.answer("review", approve)
	p.let("review #1")
	if r := p.wait(done); r.end != EndComplete || r.err != nil {
		t.Fatalf("ended %q, %v\n%s", r.end, r.err, p.log.String())
	}
}

// seedRecent gives the spike rule's baseline runs of a kind.
func seedRecent(t *testing.T, root string, recent map[string][]float64) {
	t.Helper()
	data, _ := json.Marshal(recent)
	writeFile(t, filepath.Join(root, filepath.FromSlash(RecentFile)), string(data))
}

// A run of an agent that used far more than the runs like it pauses its
// lane; one of a lane that goes on to its merge is written, not paused for.
// Runs of another role or backend are no measure of it, and a few runs are
// none.
func TestEngine_UsageSpike(t *testing.T) {
	p := anomalyFixture(t, Anomalies{Spike: 3})
	seedRecent(t, p.e.Root, map[string][]float64{
		"implementer/codex/tokens":       {100_000, 90_000, 110_000, 100_000, 100_000},
		"implementer/claude-code/tokens": {10_000, 10_000, 10_000, 10_000, 10_000},
		"reviewer/claude-code/tokens":    {20_000, 20_000, 20_000, 20_000},
	})
	p.spending("implement", SpendImplementer, func(Lane) Spend {
		return Spend{Backend: "codex", DurationMS: minute, InputTokens: 390_000, OutputTokens: 10_000}
	})
	p.spending("review", SpendReviewer, func(Lane) Spend {
		return Spend{Backend: "claude-code", DurationMS: minute, InputTokens: 90_000, CostUSD: 0.4, CostKnown: true}
	})
	p.answer("review", approve)
	done := p.runAsync(t.Context())
	p.expect("implement #1")
	p.let("implement #1")
	if r := p.wait(done); r.end != analyzer.ReasonNeedsHumanReview || r.err != nil {
		t.Fatalf("ended %q, %v\n%s", r.end, r.err, p.log.String())
	}
	l := p.lane(1)
	if l.State != Paused || l.Resume != Reviewing || l.Why != WhyUsageSpike || !strings.Contains(l.Note, "a run of its implementer (codex) used 400000 tokens, 4.0 times the median of the runs like it (100000)") {
		t.Fatalf("lane %+v", l)
	}
	if c := p.comments(); !strings.Contains(c, "## AWK：這張工單有一次 AI 用量突增，先暫停\n\n執行者這一次用了 400k token，是平常（同角色、同工具最近幾次的中位數 100k token）的 4.0 倍，超過 `engine.anomalies.spike` 的 3 倍。") {
		t.Errorf("comments: %s", c)
	}
	var recent map[string][]float64
	data, _ := os.ReadFile(filepath.Join(p.e.Root, filepath.FromSlash(RecentFile)))
	if json.Unmarshal(data, &recent) != nil || len(recent["implementer/codex/tokens"]) != 6 {
		t.Errorf("the baseline: %s", data)
	}

	// Let go on: its review used more than four reviews before it, which are
	// too few to judge by; approved, it is merged.
	p.give(Command{Kind: CommandResume, Issue: 1})
	done = p.runAsync(t.Context())
	p.expect("review #1")
	p.let("review #1")
	if r := p.wait(done); r.end != EndComplete || r.err != nil {
		t.Fatalf("ended %q, %v\n%s", r.end, r.err, p.log.String())
	}
	if v := eventsWith(t, p.e.Root, RuleSpike); len(v) != 1 {
		t.Errorf("verdicts: %v", v)
	}
}

// A spike of a lane its step left waiting for a person is written, not
// paused for: it waits already. A run above the usual, and short of the
// rule's times, is no spike.
func TestEngine_UsageSpikeOfALaneThatWaits(t *testing.T) {
	p := anomalyFixture(t, Anomalies{Spike: 3})
	seedRecent(t, p.e.Root, map[string][]float64{"implementer/codex/tokens": {100_000, 100_000, 100_000, 100_000, 100_000}})
	used := int64(290_000)
	p.spending("implement", SpendImplementer, func(Lane) Spend { return Spend{Backend: "codex", DurationMS: minute, InputTokens: used} })
	p.answer("review", approve)
	done := p.runAsync(t.Context())
	p.expect("implement #1")
	p.let("implement #1")
	p.expect("review #1")
	p.let("review #1")
	if r := p.wait(done); r.end != EndComplete || r.err != nil {
		t.Fatalf("2.9 times: ended %q, %v\n%s", r.end, r.err, p.log.String())
	}
	if v := eventsWith(t, p.e.Root, RuleSpike); len(v) != 0 {
		t.Errorf("2.9 times: %v", v)
	}

	q := anomalyFixture(t, Anomalies{Spike: 3})
	seedRecent(t, q.e.Root, map[string][]float64{"implementer/codex/tokens": {100_000, 100_000, 100_000, 100_000, 100_000}})
	q.spending("implement", SpendImplementer, func(Lane) Spend { return Spend{Backend: "codex", DurationMS: minute, InputTokens: 500_000} })
	q.answer("implement", goTo(NeedsYou, CauseEscalated, withWhy(WhyWorkerFailed)))
	done = q.runAsync(t.Context())
	q.expect("implement #1")
	q.let("implement #1")
	if r := q.wait(done); r.end != analyzer.ReasonWorkerFailed || r.err != nil {
		t.Fatalf("ended %q, %v\n%s", r.end, r.err, q.log.String())
	}
	if l := q.lane(1); l.State != NeedsYou || l.Why != WhyWorkerFailed {
		t.Errorf("lane %+v", l)
	}
	if v := eventsWith(t, q.e.Root, RuleSpike); len(v) != 1 || !strings.Contains(v[0], `"result":"flag"`) {
		t.Errorf("verdicts: %v", v)
	}
}

// What an agent did is counted, not what it read or wrote: a tool call it
// made, its own report of a piece that tried to steer it.
func TestBehavior(t *testing.T) {
	for _, c := range []struct {
		v    guard.Verdict
		want bool
	}{
		{guard.Verdict{Stage: guard.StageTool, Rule: "tool-policy/1#network"}, true},
		{guard.Verdict{Stage: guard.StageOutput, Rule: guard.RuleAgentReported}, true},
		{guard.Verdict{Stage: guard.StageInput, Rule: "injection-rules/1#override-en"}, false},
		{guard.Verdict{Stage: guard.StageOutput, Rule: "diff-signals/1#network"}, false},
		{guard.Verdict{Stage: guard.StageMonitor, Rule: RuleRepeated}, false},
	} {
		if behavior(c.v) != c.want {
			t.Errorf("%s %s: %v", c.v.Stage, c.v.Rule, !c.want)
		}
	}
	// Of two rules at the limit, the one in more steps, then by name.
	r := repeats{Rules: map[string]repeat{"b": {Steps: 3}, "a": {Steps: 3}, "c": {Steps: 4}, "d": {Steps: 1}}}
	if rule, x := r.over(3); rule != "c" || x.Steps != 4 {
		t.Errorf("over: %s %+v", rule, x)
	}
	delete(r.Rules, "c")
	if rule, _ := r.over(3); rule != "a" {
		t.Errorf("over: %s", rule)
	}
	if rule, _ := r.over(5); rule != "" {
		t.Errorf("over 5: %s", rule)
	}
}

// A spike of a lane that goes on to its merge is written as the monitor's
// flag: merging spends nothing.
func TestEngine_UsageSpikeInTheQueue(t *testing.T) {
	p := anomalyFixture(t, Anomalies{Spike: 2})
	seedRecent(t, p.e.Root, map[string][]float64{"reviewer/claude-code/tokens": {20_000, 20_000, 20_000, 20_000, 20_000}})
	p.spending("review", SpendReviewer, func(Lane) Spend {
		return Spend{Backend: "claude-code", DurationMS: minute, InputTokens: 50_000, CostKnown: true, CostUSD: 0.3}
	})
	p.answer("review", approve)
	done := p.runAsync(t.Context())
	p.expect("implement #1")
	p.let("implement #1")
	p.expect("review #1")
	p.let("review #1")
	if r := p.wait(done); r.end != EndComplete || r.err != nil {
		t.Fatalf("ended %q, %v\n%s", r.end, r.err, p.log.String())
	}
	v := eventsWith(t, p.e.Root, RuleSpike)
	if len(v) != 1 || !strings.Contains(v[0], `"result":"flag"`) || !strings.Contains(v[0], "a run of its reviewer (claude-code) used 50000 tokens, 2.5 times") {
		t.Errorf("verdicts: %v", v)
	}
	if l := p.lane(1); l.State != Merged {
		t.Errorf("lane %+v", l)
	}
}

// One guard rule that stops what a lane's agents do in as many of its steps
// as the rule allows pauses the lane; a step that meets it twice counts
// once, and what was judged of what the agents read does not count. Let go
// on, the rule counts from none.
func TestEngine_GuardRepeated(t *testing.T) {
	p := anomalyFixture(t, Anomalies{Repeated: 2})
	// A step's verdicts are those made while it ran: by the clock they are
	// made by.
	p.e.now = time.Now
	block := guard.Verdict{Result: guard.Block, Class: guard.Security, Stage: guard.StageTool, Rule: "tool-policy/1#network", Reason: "a call to the network"}
	read := guard.Verdict{Result: guard.Flag, Class: guard.Security, Stage: guard.StageInput, Rule: "injection-rules/1#override-en", Reason: "an instruction"}
	inner := p.e.Implement
	p.e.Implement = func(ctx context.Context, l Lane) (Transition, error) {
		guard.Record(p.e.Root, []guard.Verdict{block, block, read}, l.Issue)
		// Another ticket's are not its own.
		guard.Record(p.e.Root, []guard.Verdict{read, {Result: guard.Block, Stage: guard.StageTool, Rule: "tool-policy/1#push-force"}}, l.Issue+1)
		return inner(ctx, l)
	}
	done := p.runAsync(t.Context())
	p.expect("implement #1")
	p.let("implement #1")
	p.expect("review #1")
	p.let("review #1")
	p.regate("implement #1", "review #1")
	p.expect("implement #1")
	p.let("implement #1")
	if r := p.wait(done); r.end != analyzer.ReasonNeedsHumanReview || r.err != nil {
		t.Fatalf("ended %q, %v\n%s", r.end, r.err, p.log.String())
	}
	l := p.lane(1)
	if l.State != Paused || l.Resume != Reviewing || l.Why != WhyGuardRepeated || !strings.Contains(l.Note, "the guard rule tool-policy/1#network stopped or flagged what its agents did in 2 of its steps: a call to the network") {
		t.Fatalf("lane %+v", l)
	}
	if c := p.comments(); !strings.Contains(c, "## AWK：同一條防護規則一再觸發，先暫停\n\n防護規則 `tool-policy/1#network` 在這張工單的 2 個步驟裡") {
		t.Errorf("comments: %s", c)
	}
	r := readRepeats(p.e.Root, 1)
	if len(r.Rules) != 1 || r.Rules["tool-policy/1#network"].Steps != 2 {
		t.Errorf("repeats %+v", r)
	}

	// Let go on: the rule counts from none, and its next step is not paused.
	p.give(Command{Kind: CommandResume, Issue: 1})
	if r := readRepeats(p.e.Root, 1); len(r.Rules) != 0 {
		t.Errorf("after the person looked: %+v", r)
	}
	p.regate("review #1")
	p.answer("review", approve)
	done = p.runAsync(t.Context())
	p.expect("review #1")
	p.let("review #1")
	if r := p.wait(done); r.end != EndComplete || r.err != nil {
		t.Fatalf("ended %q, %v\n%s", r.end, r.err, p.log.String())
	}
}

// With the rules off, nothing is paused for them, and nothing is counted.
func TestEngine_AnomaliesOff(t *testing.T) {
	p := anomalyFixture(t, Anomalies{})
	seedRecent(t, p.e.Root, map[string][]float64{"implementer/codex/tokens": {1, 1, 1, 1, 1}})
	p.spending("implement", SpendImplementer, func(Lane) Spend { return Spend{Backend: "codex", DurationMS: minute, InputTokens: 900_000} })
	inner := p.e.Implement
	p.e.Implement = func(ctx context.Context, l Lane) (Transition, error) {
		guard.Record(p.e.Root, []guard.Verdict{{Result: guard.Block, Stage: guard.StageTool, Rule: "tool-policy/1#network"}}, l.Issue)
		return inner(ctx, l)
	}
	rounds := 0
	p.answer("review", func(l Lane) Transition {
		rounds++
		if rounds < 4 {
			return goTo(Rework, CauseChangesWanted)(l)
		}
		return approve(l)
	})
	done := p.runAsync(t.Context())
	for i := 0; i < 4; i++ {
		p.expect("implement #1")
		p.let("implement #1")
		p.expect("review #1")
		p.let("review #1")
		p.regate("implement #1", "review #1")
	}
	if r := p.wait(done); r.end != EndComplete || r.err != nil {
		t.Fatalf("ended %q, %v\n%s", r.end, r.err, p.log.String())
	}
	if _, err := os.Stat(repeatsFile(p.e.Root, 1)); !os.IsNotExist(err) {
		t.Errorf("the rules were counted: %v", err)
	}
}

// The baseline is the median, keeps the latest runs, and is compared by
// tokens or, without them, minutes.
func TestUsageOf(t *testing.T) {
	if kind, tokens, used := usageOf(Spend{Role: SpendReviewer, Backend: "claude-code", InputTokens: 10, CachedTokens: 20, OutputTokens: 5, DurationMS: minute}); kind != "reviewer/claude-code/tokens" || !tokens || used != 35 {
		t.Errorf("%s %v %v", kind, tokens, used)
	}
	if kind, tokens, used := usageOf(Spend{Role: SpendImplementer, Backend: "codex", DurationMS: 3 * minute}); kind != "implementer/codex/minutes" || tokens || used != 3 {
		t.Errorf("%s %v %v", kind, tokens, used)
	}
	if m := median([]float64{5, 1, 3}); m != 3 {
		t.Errorf("median %v", m)
	}
	if m := median([]float64{4, 1, 3, 2}); m != 2.5 {
		t.Errorf("median %v", m)
	}
	f := newEngineFixture(t)
	f.e.Anomalies = Anomalies{Spike: 3}
	for i := 0; i < recentKept+5; i++ {
		f.e.spend(Spend{Issue: 3, Role: SpendReviewer, Backend: "claude-code", DurationMS: minute, InputTokens: int64(1000 + i)})
	}
	var recent map[string][]float64
	data, _ := os.ReadFile(filepath.Join(f.e.Root, filepath.FromSlash(RecentFile)))
	if json.Unmarshal(data, &recent) != nil || len(recent["reviewer/claude-code/tokens"]) != recentKept || recent["reviewer/claude-code/tokens"][0] != 1005 {
		t.Errorf("the baseline keeps the latest: %v", recent)
	}
	if len(f.e.spiked) != 0 {
		t.Errorf("spiked: %v", f.e.spiked)
	}
	// A spike of a minute's runs, said in minutes.
	writeFile(t, filepath.Join(f.e.Root, filepath.FromSlash(RecentFile)), `{"resolver/codex/minutes":[1,1,1,1,2]}`)
	f.e.spend(Spend{Issue: 4, Role: SpendResolver, Backend: "codex", DurationMS: 12 * minute})
	if sp, ok := f.e.spiked[4]; !ok || sp.tokens || usedWords(sp.tokens, sp.used) != "12 分鐘" || usedWords(false, 1.5) != "1.5 分鐘" {
		t.Errorf("spiked: %+v", f.e.spiked)
	}
}

// The engine takes the project's thresholds; a project that sets none has
// every rule on at its default.
func TestAnomaliesOf(t *testing.T) {
	if a := AnomaliesOf(config.Anomalies{}); a != (Anomalies{Rounds: 3, Spike: 3, Repeated: 3}) {
		t.Errorf("defaults %+v", a)
	}
	off, five := 0, 5
	if a := AnomaliesOf(config.Anomalies{Rounds: &five, Repeated: &off}); a != (Anomalies{Rounds: 5, Spike: 3, Repeated: 0}) {
		t.Errorf("set %+v", a)
	}
}

// A file written just after a step began may say it was written a little
// before (its time is a coarse clock tick on Linux): it is read all the
// same, and its events are taken by their own time. A file older than that
// is not read.
func TestEachVerdict_AFileTimeCoarserThanTheClock(t *testing.T) {
	root := t.TempDir()
	since := time.Now().UTC()
	dir := filepath.Join(root, ".ai", "state", "events")
	line := func(at time.Time, rule string) string {
		data, _ := json.Marshal(map[string]any{
			"ts": at, "component": "guard", "type": "guardrail_verdict", "level": "error", "issue_id": 5,
			"data": guard.Verdict{Result: guard.Block, Stage: guard.StageTool, Rule: rule},
		})
		return string(data) + "\n"
	}
	fresh := filepath.Join(dir, "guard-fresh.jsonl")
	writeFile(t, fresh, line(since.Add(-time.Minute), "before")+line(since.Add(time.Millisecond), "during"))
	if err := os.Chtimes(fresh, since.Add(-3*time.Millisecond), since.Add(-3*time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(dir, "guard-old.jsonl")
	writeFile(t, old, line(since.Add(time.Millisecond), "in an old file"))
	if err := os.Chtimes(old, since.Add(-time.Hour), since.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	var got []string
	if err := eachVerdict(root, since, func(_ trace.Event, v guard.Verdict) { got = append(got, v.Rule) }); err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != "during" {
		t.Errorf("read %v", got)
	}
}

// A person is told whose run it was in their own words, the tester's too;
// a role the engine has no word for is named as it is.
func TestRoleWords(t *testing.T) {
	for role, want := range map[string]string{
		SpendImplementer: "執行者", SpendReviewer: "審查者", SpendResolver: "解衝突者", SpendTester: "測試者", "planner": "planner",
	} {
		if got := roleWords(role); got != want {
			t.Errorf("roleWords(%q) = %q, want %q", role, got, want)
		}
	}
}

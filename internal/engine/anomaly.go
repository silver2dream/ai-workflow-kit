package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/guard"
	"github.com/silver2dream/ai-workflow-kit/internal/layout"
	"github.com/silver2dream/ai-workflow-kit/internal/trace"
)

// The anomaly rules (design.md §9.6, task 2.7b): a lane whose work looks
// wrong is paused for a person, as one at its budget is. It was sent back
// to its implementer too often; a run of one of its agents used far more
// than such runs usually do; or one guard rule stopped or flagged what its
// agents did in step after step. Each is written as the guard's monitor
// verdict, and said on the lane's issue.

// Anomalies are the rules' thresholds; 0 turns one off.
type Anomalies struct {
	// Rounds is how often a lane may be sent back to its implementer.
	Rounds int
	// Spike is how many times what the runs like it usually use one run
	// of an agent may use.
	Spike float64
	// Repeated is in how many of a lane's steps one guard rule may stop or
	// flag what its agents do.
	Repeated int
}

// AnomaliesOf are the thresholds a configuration sets.
func AnomaliesOf(a config.Anomalies) Anomalies {
	rounds, spike, repeated := a.Thresholds()
	return Anomalies{Rounds: rounds, Spike: spike, Repeated: repeated}
}

// The monitor's rules, in the verdicts it writes.
const (
	RuleRounds   = "monitor/1#rounds"
	RuleSpike    = "monitor/1#spike"
	RuleRepeated = "monitor/1#repeated"
)

// RecentFile keeps what the latest runs of each kind used: the spike rule's
// baseline, for the whole project.
const RecentFile = SpendDir + "/recent.json"

// AnomalyDir keeps, for each lane, in how many of its steps each guard rule
// fired.
const AnomalyDir = layout.StateDir + "/engine/anomaly"

const (
	// recentKept is how many runs of a kind the baseline keeps;
	// recentLeast is how many it needs before it judges a run.
	recentKept  = 20
	recentLeast = 5
)

// spike is a run of an agent that used far more than the runs like it.
type spike struct {
	role, backend string
	// tokens says what was compared: tokens, or else minutes.
	tokens       bool
	used, median float64
}

// usageOf is what a run used, to compare with the runs like it (of its
// role and backend): its tokens, or its minutes when it reports none.
func usageOf(sp Spend) (kind string, tokens bool, used float64) {
	base := sp.Role + "/" + sp.Backend
	if t := sp.InputTokens + sp.CachedTokens + sp.OutputTokens; t > 0 {
		return base + "/tokens", true, float64(t)
	}
	return base + "/minutes", false, float64(sp.DurationMS) / 60000
}

// median is the middle of values, which are not none.
func median(values []float64) float64 {
	s := slices.Clone(values)
	slices.Sort(s)
	n := len(s)
	if n%2 == 1 {
		return s[n/2]
	}
	return (s[n/2-1] + s[n/2]) / 2
}

// checkSpike compares a run of an agent with the latest runs like it, and
// keeps it among them. spendMu is held.
func (e *Engine) checkSpike(sp Spend) {
	kind, tokens, used := usageOf(sp)
	path := filepath.Join(e.Root, filepath.FromSlash(RecentFile))
	recent := map[string][]float64{}
	if data, err := os.ReadFile(path); err == nil && json.Unmarshal(data, &recent) != nil {
		// A file that cannot be read is a baseline started again.
		recent = map[string][]float64{}
	}
	before := recent[kind]
	if e.Anomalies.Spike > 0 && len(before) >= recentLeast && used > 0 {
		if m := median(before); m > 0 && used > e.Anomalies.Spike*m {
			if e.spiked == nil {
				e.spiked = map[int]spike{}
			}
			e.spiked[sp.Issue] = spike{role: sp.Role, backend: sp.Backend, tokens: tokens, used: used, median: m}
		}
	}
	recent[kind] = append(before, used)
	if n := len(recent[kind]); n > recentKept {
		recent[kind] = recent[kind][n-recentKept:]
	}
	data, _ := json.MarshalIndent(recent, "", "  ")
	if err := writeAtomic(filepath.Dir(path), filepath.Base(path), data); err != nil {
		e.logf("what the latest runs of the agents used could not be kept: %v", err)
	}
}

// repeats are, for a lane, in how many of its steps each guard rule fired.
type repeats struct {
	Rules map[string]repeat `json:"rules"`
}

// repeat is how often one rule fired in a lane's steps, and what it last
// said.
type repeat struct {
	Steps  int    `json:"steps"`
	Reason string `json:"reason,omitempty"`
}

func repeatsFile(root string, issue int) string {
	return filepath.Join(root, filepath.FromSlash(AnomalyDir), strconv.Itoa(issue)+".json")
}

// readRepeats are a lane's repeats; none when it has none, or they cannot
// be read.
func readRepeats(root string, issue int) repeats {
	r := repeats{Rules: map[string]repeat{}}
	data, err := os.ReadFile(repeatsFile(root, issue))
	if err != nil || json.Unmarshal(data, &r) != nil || r.Rules == nil {
		return repeats{Rules: map[string]repeat{}}
	}
	return r
}

// over is the rule that fired in as many steps as it may, or more; "" is
// none. Of two, the one that fired in more, then the first by name.
func (r repeats) over(threshold int) (string, repeat) {
	best := ""
	for rule, x := range r.Rules {
		if x.Steps < threshold {
			continue
		}
		if best == "" || x.Steps > r.Rules[best].Steps || (x.Steps == r.Rules[best].Steps && rule < best) {
			best = rule
		}
	}
	return best, r.Rules[best]
}

// behavior says whether a verdict is on what an agent did, not on what it
// read or wrote: a tool call it made, its own report of a piece that tried
// to steer it. What it read or wrote is judged the same in each step while
// its content is the same.
func behavior(v guard.Verdict) bool {
	return v.Stage == guard.StageTool || v.Rule == guard.RuleAgentReported
}

// countRepeats counts the guard rules that fired on what a lane's agents
// did since its step began, once each, and gives the lane's repeats.
func (e *Engine) countRepeats(issue int, since time.Time) (repeats, error) {
	r := readRepeats(e.Root, issue)
	fired := map[string]string{}
	err := eachVerdict(e.Root, since, func(ev trace.Event, v guard.Verdict) {
		if ev.IssueID == issue && behavior(v) {
			fired[v.Rule] = v.Reason
		}
	})
	if err != nil || len(fired) == 0 {
		return r, err
	}
	for rule, reason := range fired {
		x := r.Rules[rule]
		x.Steps++
		x.Reason = reason
		r.Rules[rule] = x
	}
	data, _ := json.MarshalIndent(r, "", "  ")
	return r, writeAtomic(filepath.Join(e.Root, filepath.FromSlash(AnomalyDir)), strconv.Itoa(issue)+".json", data)
}

// forgetRepeats starts a lane's repeats again: a person looked at it.
func (e *Engine) forgetRepeats(issue int) {
	if err := os.Remove(repeatsFile(e.Root, issue)); err != nil && !os.IsNotExist(err) {
		e.logf("#%d: what its guard rules fired in could not be started again: %v", issue, err)
	}
}

// laneAnomalies checks a lane once a step of it ended (design.md §9.6). It
// counts the guard rules its agents met in the step, and pauses the lane
// when it was sent back to its implementer too often, a run of its agents
// used far more than such runs usually do, or one rule fired in as many of
// its steps as it may. A lane that waits already is left, as is one in the
// merge queue, which spends nothing: a spike of it is written all the same.
func (e *Engine) laneAnomalies(ctx context.Context, issue int, s step) error {
	e.spendMu.Lock()
	sp, spiked := e.spiked[issue]
	delete(e.spiked, issue)
	e.spendMu.Unlock()
	l := e.Journal.Lane(issue)
	if l == nil || l.State.Terminal() {
		return nil
	}
	reps := readRepeats(e.Root, issue)
	if e.Anomalies.Repeated > 0 && spends(s.decision.NextAction) {
		r, err := e.countRepeats(issue, s.since)
		if err != nil {
			e.logf("#%d: the guard rules its agents met could not be counted: %v", issue, err)
		}
		reps = r
	}
	switch l.State {
	case Paused, NeedsYou, AwaitingApproval, Queued:
		if spiked {
			e.monitor(issue, RuleSpike, guard.Flag, guard.Quality, spikeNote(sp, e.Anomalies.Spike))
		}
		return nil
	}
	if e.Anomalies.Rounds > 0 && l.Attempts.Rounds > e.Anomalies.Rounds {
		note := fmt.Sprintf("it was sent back to its implementer %d times, more than the %d the rule allows", l.Attempts.Rounds, e.Anomalies.Rounds)
		said := fmt.Sprintf("## AWK：這張工單來回太多次，先暫停\n\n它已經被送回執行者 %d 次（審查要求修改，或合併前的檢查沒過），超過 `engine.anomalies.rounds` 的 %d 次。看一下審查意見與檢查結果：工單的要求是不是做不到或互相矛盾，執行者是不是一直沒照意見改。", l.Attempts.Rounds, e.Anomalies.Rounds)
		return e.anomaly(ctx, l, WhyRounds, RuleRounds, guard.Quality, note, said)
	}
	if spiked {
		said := fmt.Sprintf("## AWK：這張工單有一次 AI 用量突增，先暫停\n\n%s這一次用了 %s，是平常（同角色、同工具最近幾次的中位數 %s）的 %.1f 倍，超過 `engine.anomalies.spike` 的 %s 倍。看一下這一步做了什麼：是不是工單或程式碼讓它讀了大量內容，或在原地打轉。",
			roleWords(sp.role), usedWords(sp.tokens, sp.used), usedWords(sp.tokens, sp.median), sp.used/sp.median, strconv.FormatFloat(e.Anomalies.Spike, 'f', -1, 64))
		return e.anomaly(ctx, l, WhyUsageSpike, RuleSpike, guard.Quality, spikeNote(sp, e.Anomalies.Spike), said)
	}
	if e.Anomalies.Repeated > 0 {
		if rule, x := reps.over(e.Anomalies.Repeated); rule != "" {
			note := fmt.Sprintf("the guard rule %s stopped or flagged what its agents did in %d of its steps: %s", rule, x.Steps, x.Reason)
			said := fmt.Sprintf("## AWK：同一條防護規則一再觸發，先暫停\n\n防護規則 `%s` 在這張工單的 %d 個步驟裡，都擋下或標記了 AI 的動作（`engine.anomalies.repeated` 是 %d 個）：%s\n\n看一下是不是工單、留言或程式碼裡有東西一直引導 AI 去做不該做的事。", rule, x.Steps, e.Anomalies.Repeated, x.Reason)
			return e.anomaly(ctx, l, WhyGuardRepeated, RuleRepeated, guard.Security, note, said)
		}
	}
	return nil
}

// anomaly pauses a lane for an anomaly rule: the monitor's verdict, the
// pause, and the issue told what was found and how the lane goes on.
func (e *Engine) anomaly(ctx context.Context, l *Lane, why, rule, class, note, said string) error {
	e.monitor(l.Issue, rule, guard.Block, class, note)
	t := Transition{Issue: l.Issue, From: l.State, To: Paused, Cause: CausePaused, Why: why, Note: note, At: e.clock()}
	if _, err := e.record(ctx, t, true); err != nil {
		return err
	}
	e.logf("#%d is paused: %s", l.Issue, note)
	e.comment(ctx, l.Issue, said+fmt.Sprintf("\n\n看過之後：在工作台（`awkit ui`）打開這張工單按「接著做」，或執行 `awkit lane resume %d`；這條規則從頭算。", l.Issue))
	return nil
}

// monitor writes the monitor's verdict on a lane.
func (e *Engine) monitor(issue int, rule, result, class, reason string) {
	guard.Record(e.Root, []guard.Verdict{{
		Result: result, Class: class, Stage: guard.StageMonitor, Rule: rule,
		Source: fmt.Sprintf("issue #%d", issue), Reason: reason,
	}}, issue)
}

func spikeNote(sp spike, threshold float64) string {
	what := "tokens"
	used, med := fmt.Sprintf("%.0f", sp.used), fmt.Sprintf("%.0f", sp.median)
	if !sp.tokens {
		what = "minutes"
		used, med = fmt.Sprintf("%.1f", sp.used), fmt.Sprintf("%.1f", sp.median)
	}
	return fmt.Sprintf("a run of its %s (%s) used %s %s, %.1f times the median of the runs like it (%s), more than the %s the rule allows",
		sp.role, sp.backend, used, what, sp.used/sp.median, med, strconv.FormatFloat(threshold, 'f', -1, 64))
}

// roleWords say whose run it was, for the issue.
func roleWords(role string) string {
	switch role {
	case SpendImplementer:
		return "執行者"
	case SpendReviewer:
		return "審查者"
	case SpendResolver:
		return "解衝突者"
	case SpendTester:
		return "測試者"
	case SpendJudge:
		return "判讀者"
	case SpendTriage:
		return "分診"
	}
	return role
}

// usedWords say what a run used, for the issue: 1.2M token, 12 分鐘.
func usedWords(tokens bool, v float64) string {
	if !tokens {
		if v < 10 {
			return fmt.Sprintf("%.1f 分鐘", v)
		}
		return fmt.Sprintf("%.0f 分鐘", v)
	}
	switch {
	case v >= 1_000_000:
		return fmt.Sprintf("%.1fM token", v/1_000_000)
	case v >= 1_000:
		return fmt.Sprintf("%.0fk token", v/1_000)
	}
	return fmt.Sprintf("%.0f token", v)
}

package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"

	"github.com/silver2dream/ai-workflow-kit/internal/agent"
	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/layout"
	"github.com/silver2dream/ai-workflow-kit/internal/trace"
)

// What the agents use, and the budgets of a lane and of a run (design.md
// §5.10, task 2.7a). Each run of an agent is a spend: its time, its tokens,
// and its cost when its backend reports one (Claude Code does; Codex does
// not). A ticket's spends add up over its life, a run's over the run. A
// budget is in dollars, of the costs reported, and in minutes, which every
// backend has.

// SpendDir is where each ticket's spend is kept, under the project.
const SpendDir = layout.StateDir + "/engine/spend"

// TypeSpend is the event of one run of an agent and what it used.
const TypeSpend = "lane_spend"

// Roles a spend is of.
const (
	SpendImplementer = "implementer"
	SpendReviewer    = "reviewer"
	SpendResolver    = "resolver"
	SpendTester      = "tester"
	// The judge of guardrails.injection: a run of it reads one part of what
	// another agent of the lane is about to be given.
	SpendJudge = "judge"
)

// Spend is what one run of an agent used.
type Spend struct {
	Issue        int     `json:"issue"`
	Role         string  `json:"role"`
	Backend      string  `json:"backend,omitempty"`
	Model        string  `json:"model,omitempty"`
	DurationMS   int64   `json:"duration_ms"`
	InputTokens  int64   `json:"input_tokens,omitempty"`
	CachedTokens int64   `json:"cached_tokens,omitempty"`
	OutputTokens int64   `json:"output_tokens,omitempty"`
	CostUSD      float64 `json:"cost_usd,omitempty"`
	// CostKnown says the backend reported what the run cost: CostUSD is
	// then the cost, where without it the cost is not known (not 0).
	CostKnown bool `json:"cost_known"`
}

// Spent is what runs of agents used in all: a ticket's, or a run's.
type Spent struct {
	Runs         int     `json:"runs"`
	DurationMS   int64   `json:"duration_ms"`
	InputTokens  int64   `json:"input_tokens,omitempty"`
	CachedTokens int64   `json:"cached_tokens,omitempty"`
	OutputTokens int64   `json:"output_tokens,omitempty"`
	CostUSD      float64 `json:"cost_usd"`
	// Unknown counts the runs whose cost was not reported: CostUSD leaves
	// them out.
	Unknown int `json:"unknown,omitempty"`
}

// Add adds a run to what was spent.
func (s *Spent) Add(sp Spend) {
	s.Runs++
	s.DurationMS += sp.DurationMS
	s.InputTokens += sp.InputTokens
	s.CachedTokens += sp.CachedTokens
	s.OutputTokens += sp.OutputTokens
	if sp.CostKnown {
		s.CostUSD += sp.CostUSD
	} else {
		s.Unknown++
	}
}

// Minutes is the time the agents ran, in minutes.
func (s Spent) Minutes() float64 { return float64(s.DurationMS) / 60000 }

// costReported says whether a backend's run reports what it cost: Claude
// Code's CLI does; a cost above 0 was reported by whatever ran.
func costReported(backend string, cost float64) bool {
	return cost > 0 || backend == "claude-code"
}

// SpendOf is what a run of an agent for a lane used.
func SpendOf(issue int, role string, profile agent.Profile, u agent.Usage) Spend {
	return Spend{
		Issue: issue, Role: role, Backend: profile.Backend, Model: profile.Model,
		DurationMS: u.DurationMS, InputTokens: int64(u.InputTokens), CachedTokens: int64(u.CachedTokens), OutputTokens: int64(u.OutputTokens),
		CostUSD: u.CostUSD, CostKnown: costReported(profile.Backend, u.CostUSD),
	}
}

func spendFile(root string, issue int) string {
	return filepath.Join(root, filepath.FromSlash(SpendDir), strconv.Itoa(issue)+".json")
}

// ReadSpent is what a ticket's runs of agents used in all; nothing when
// none ran.
func ReadSpent(root string, issue int) (Spent, error) {
	data, err := os.ReadFile(spendFile(root, issue))
	if os.IsNotExist(err) {
		return Spent{}, nil
	}
	if err != nil {
		return Spent{}, err
	}
	var s Spent
	if err := json.Unmarshal(data, &s); err != nil {
		return Spent{}, fmt.Errorf("%s: %w", spendFile(root, issue), err)
	}
	return s, nil
}

// spend records what a run of an agent used: an event, its ticket's spend,
// the run's. The steps call it as each run ends, side by side.
func (e *Engine) spend(sp Spend) {
	if sp.DurationMS <= 0 && sp.InputTokens == 0 && sp.OutputTokens == 0 && sp.CostUSD == 0 {
		// Nothing ran.
		return
	}
	e.spendMu.Lock()
	defer e.spendMu.Unlock()
	_ = e.Journal.Note(TypeSpend, trace.LevelInfo, sp.Issue, sp)
	total, err := ReadSpent(e.Root, sp.Issue)
	if err != nil {
		e.logf("#%d: what its agents used could not be read, and is counted from now: %v", sp.Issue, err)
		total = Spent{}
	}
	total.Add(sp)
	data, _ := json.MarshalIndent(total, "", "  ")
	if err := writeAtomic(filepath.Join(e.Root, filepath.FromSlash(SpendDir)), strconv.Itoa(sp.Issue)+".json", data); err != nil {
		e.logf("#%d: what its agents used could not be kept: %v", sp.Issue, err)
	}
	e.runSpent.Add(sp)
	if sp.Role != SpendJudge && sp.Role != SpendTriage {
		// A run of the judge reads one part of a text, from a line to the
		// most it is given at once: how much it used says how long the part
		// was, and nothing about how the lane's work goes. So with the
		// triage, which reads an error and its log.
		e.checkSpike(sp)
	}
	if e.OnSpent != nil {
		e.OnSpent(e.runSpent)
	}
}

// judged records what a run of the judge used as its ticket's: a run of it
// for no ticket is no lane's spend.
func (e *Engine) judged(sp Spend) {
	if sp.Issue > 0 {
		e.spend(sp)
	}
}

// RunSpent is what this run's agents used so far.
func (e *Engine) RunSpent() Spent {
	e.spendMu.Lock()
	defer e.spendMu.Unlock()
	return e.runSpent
}

// over says which of a budget's bounds what was spent reached; "" is none.
// 0 is no bound.
func over(s Spent, usd, minutes float64) string {
	switch {
	case usd > 0 && s.CostUSD >= usd:
		return fmt.Sprintf("it spent $%.2f of the $%.2f it may", s.CostUSD, usd)
	case minutes > 0 && s.Minutes() >= minutes:
		return fmt.Sprintf("its agents ran %s of the %s they may", minutesOf(math.Round(s.Minutes())), minutesOf(minutes))
	}
	return ""
}

// minutesOf says a number of minutes: "1 minute", "40 minutes", "1.5 minutes".
func minutesOf(m float64) string {
	if m == 1 {
		return "1 minute"
	}
	return strconv.FormatFloat(m, 'f', -1, 64) + " minutes"
}

// laneBudget pauses a lane whose ticket's spend reached the lane's budget,
// once a step of it ended (design.md §5.10): it spends no more until the
// person lets it go on, which lets it go on until its next step ends, or
// raises the budget. A lane that waits already, or for its merge (which
// spends nothing), is left.
func (e *Engine) laneBudget(ctx context.Context, issue int) error {
	if e.Budget.LaneUSD <= 0 && e.Budget.LaneMinutes <= 0 {
		return nil
	}
	l := e.Journal.Lane(issue)
	if l == nil || l.State.Terminal() {
		return nil
	}
	switch l.State {
	case Paused, NeedsYou, AwaitingApproval, Queued:
		return nil
	}
	spent, err := ReadSpent(e.Root, issue)
	if err != nil {
		e.logf("#%d: %v", issue, err)
		return nil
	}
	why := over(spent, e.Budget.LaneUSD, e.Budget.LaneMinutes)
	if why == "" {
		return nil
	}
	t := Transition{Issue: issue, From: l.State, To: Paused, Cause: CausePaused, Why: WhyBudget, Note: "its ticket reached its budget: " + why, At: e.clock()}
	if _, err := e.record(ctx, t, true); err != nil {
		return err
	}
	e.comment(ctx, issue, fmt.Sprintf("## AWK：這張工單的預算到了，先暫停\n\n%s。\n\n要它接著做：在工作台（`awkit ui`）打開這張工單按「接著做」，或執行 `awkit lane resume %d`；它會做到下一步做完再停。要讓它一路做完，把 `engine.budget.lane_usd`／`lane_minutes` 調高。", budgetWords(spent, e.Budget), issue))
	return nil
}

// budgetWords says what a ticket spent of its budget, for its issue.
func budgetWords(s Spent, b config.Budget) string {
	minutes := fmt.Sprintf("AI 跑了 %.0f 分鐘", s.Minutes())
	if b.LaneMinutes > 0 {
		minutes += fmt.Sprintf("（上限 %.0f 分鐘）", b.LaneMinutes)
	}
	cost := fmt.Sprintf("花了 $%.2f", s.CostUSD)
	if s.Unknown > 0 && s.Unknown == s.Runs {
		// None was reported: it did not cost $0.
		cost = "金額不明（Codex 不回報金額）"
	}
	if b.LaneUSD > 0 {
		cost += fmt.Sprintf("（上限 $%.2f）", b.LaneUSD)
	}
	if s.Unknown > 0 && s.Unknown < s.Runs {
		cost += fmt.Sprintf("，另有 %d 次的金額不明", s.Unknown)
	}
	return minutes + "，" + cost
}

// runBudget says why the run's spend reached its budget; "" when it has not.
func (e *Engine) runBudget() string {
	return over(e.RunSpent(), e.Budget.RunUSD, e.Budget.RunMinutes)
}

// EndBudget is the end of a run whose spend reached its budget.
const EndBudget = "budget_exhausted"

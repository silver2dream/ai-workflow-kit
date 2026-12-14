package engine

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"github.com/silver2dream/ai-workflow-kit/internal/calls"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/silver2dream/ai-workflow-kit/internal/agent"
	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/guard"
	"github.com/silver2dream/ai-workflow-kit/internal/layout"
	"github.com/silver2dream/ai-workflow-kit/internal/trace"
	"github.com/silver2dream/ai-workflow-kit/internal/worker"
)

// The triage of a step's error (design.md §11, "設計（5.3 分診）"). Each
// step moves its lane for every outcome it knows; what it has no move for it
// returns as an error, which ended the whole run. Now the error is that
// lane's alone: the engine asks the triage, an agent with no tools, which of
// the actions the step allows it takes, checks the answer, and does it. A
// lane is triaged as often as engine.triage.max allows; the triage proposes
// to leave a ticket out, and a person says whether it is; whatever goes
// wrong with the triage itself hands the lane to a person.

//go:embed triage_instructions.md
var triageInstructions string

// TypeTriage is the event of one triage of a step's error.
const TypeTriage = "engine_triage"

// SpendTriage is the role of a run of the triage, in what a lane spent.
const SpendTriage = "triage"

// The steps whose error is triaged.
const (
	StepImplement = "implement" // the implementer writes the ticket
	StepCheck     = "check"     // a lane an engine before this one left at its implementer is taken up
	StepReview    = "review"    // the pull request is reviewed: its tests written, its content moderated
	StepResolve   = "resolve"   // the pull request is rebased, and its conflict resolved
	StepMerge     = "merge"     // the merge queue merges the pull request
)

// The actions a triage chooses from.
const (
	// TriageRetry does the step again as it is.
	TriageRetry = "retry"
	// TriageRetryWithNote has the ticket written again, its implementer told
	// the triage's note.
	TriageRetryWithNote = "retry_with_note"
	// TriageRework sends the change back to its implementer, told the note.
	TriageRework = "rework"
	// TriageNeedsYou hands the lane to a person.
	TriageNeedsYou = "needs_you"
	// TriageSkip proposes to leave the ticket out: a person says whether it
	// is. The engine cancels nothing by it.
	TriageSkip = "skip"
)

// TriageActions are the actions a step's error may be answered with. The
// implementer is the only agent that can be told a note: a ticket that was
// being written is written again with it, and a change a later step could
// not go on with goes back to it. A resolution is done again or left to a
// person: a pull request in conflict that went back to its implementer would
// come back to be resolved.
func TriageActions(step string) []string {
	switch step {
	case StepImplement:
		return []string{TriageRetry, TriageRetryWithNote, TriageNeedsYou, TriageSkip}
	case StepReview, StepMerge:
		return []string{TriageRetry, TriageRework, TriageNeedsYou, TriageSkip}
	}
	return []string{TriageRetry, TriageNeedsYou, TriageSkip}
}

// noted says whether an action carries a note for the implementer.
func noted(action string) bool { return action == TriageRetryWithNote || action == TriageRework }

const (
	// The most of a triage's reason and note, in characters.
	maxTriageReason = 600
	maxTriageNote   = 1200
	// The most of an error, and of its log, the triage is given; and of
	// each earlier error of the ticket.
	maxTriageError  = 2000
	maxTriageLog    = 4000
	maxEarlierError = 400
	// triageWait is how long a step waits to be done again, times the count
	// of the lane's triages: an error that passes by itself has the time to.
	triageWait = 30 * time.Second
)

// actionWords say each action, for the triage.
var actionWords = map[string]string{
	TriageRetry:         "do the step again, as it is, after a short wait",
	TriageRetryWithNote: "have the ticket written again, and tell its implementer your `note`",
	TriageRework:        "send the change back to its implementer, and tell it your `note`",
	TriageNeedsYou:      "stop this ticket and hand it to the project's owner; the other tickets go on",
	TriageSkip:          "propose to leave this ticket out; the owner is asked, and nothing is dropped before they agree",
}

// stepSaid says each step, for the triage; stepNames, for a person.
var (
	stepSaid = map[string]string{
		StepImplement: "an agent (the implementer) was writing the ticket's change in a worktree of its own, to hand it in as a pull request",
		StepCheck:     "the engine was taking up a ticket an earlier run had left with its implementer",
		StepReview:    "the engine was having the ticket's pull request reviewed: it runs the project's tests, and an agent reads the change",
		StepResolve:   "the engine was rebasing the ticket's pull request onto its base branch, with an agent to resolve the conflicts",
		StepMerge:     "the merge queue was merging the ticket's pull request: it rebases it, waits for its checks, and merges",
	}
	stepNames = map[string]string{
		StepImplement: "寫工單",
		StepCheck:     "接回上一輪留下的派工",
		StepReview:    "審查",
		StepResolve:   "解衝突",
		StepMerge:     "合併",
	}
)

// StepName says a step for a person.
func StepName(step string) string {
	if name := stepNames[step]; name != "" {
		return name
	}
	return step
}

// Triage asks the triage, an agent with no tools.
type Triage struct {
	Runner  AgentRunner
	Profile agent.Profile
	// Max is how often a lane's errors are triaged; 0 asks no model.
	Max int
	// Spent, when set, is told what each ask used.
	Spent func(Spend)
}

// TriageAnswer is what the triage chose, once the engine checked it.
type TriageAnswer struct {
	Action string `json:"action"`
	Reason string `json:"reason"`
	Note   string `json:"note,omitempty"`
}

// untaken says why there is no answer of the triage to act on: it was not
// asked, gave none, or gave one that is not taken. Note is for the lane and
// the event log; Said, for the person, on the issue.
type untaken struct {
	Note, Said string
}

// triageSchema is the shape of the triage's answer, for the actions it is
// offered.
func triageSchema(actions []string) (json.RawMessage, error) {
	enum := make([]any, len(actions))
	for i, a := range actions {
		enum[i] = a
	}
	schema, err := json.Marshal(map[string]any{
		"type": "object",
		"properties": map[string]any{
			"action": map[string]any{"type": "string", "enum": enum},
			"reason": map[string]any{"type": "string", "minLength": 1, "maxLength": maxTriageReason},
			"note":   map[string]any{"type": "string", "maxLength": maxTriageNote},
		},
		"required":             []string{"action", "reason", "note"},
		"additionalProperties": false,
	})
	if err != nil {
		return nil, err
	}
	return agent.SuspiciousSchema(schema)
}

// choices is what the triage is told of the step and of what it may choose.
func choices(step string, actions []string, triaged, max int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "The step that failed: %s.\n\n", stepSaid[step])
	switch triaged {
	case 0:
		b.WriteString("This ticket was not triaged before.")
	case 1:
		b.WriteString("This ticket was triaged once before, and went on.")
	default:
		fmt.Fprintf(&b, "This ticket was triaged %d times before, and went on each time.", triaged)
	}
	fmt.Fprintf(&b, " It may be triaged %d times in all.\n\nThe actions you may choose from:\n\n", max)
	for _, a := range actions {
		fmt.Fprintf(&b, "- `%s`: %s.\n", a, actionWords[a])
	}
	return b.String()
}

// Ask asks the triage what to do with a lane whose step ended with an
// error: the error, the last lines of the step's log, and the actions the
// step allows. It gives the answer, checked, or why there is none to act
// on. earlier are the triages that had the lane go on before, the oldest
// first: the triage is told their errors, to tell one that came back from a
// new one.
func (t *Triage) Ask(ctx context.Context, issue int, step string, earlier []TriageEvent, errText, log string) (TriageAnswer, *untaken) {
	actions := TriageActions(step)
	triaged := len(earlier)
	evidence := "The error:\n\n" + errText
	if strings.TrimSpace(log) != "" {
		evidence += "\n\nThe last lines the engine logged of this step:\n\n" + log
	}
	if triaged > 0 {
		evidence += "\n\nThe errors this ticket was triaged for before, the oldest first, and what the engine did of each:\n"
		for i, e := range earlier {
			evidence += fmt.Sprintf("\n%d. In the %s step: %s\n   The engine did: %s.", i+1, e.Step, oneLine(e.Error, maxEarlierError), e.Did)
		}
	}
	c, err := agent.Build(agent.Triage, []agent.Input{
		{Kind: agent.KindInstructions, Source: "awkit", Title: "Your task", Text: strings.TrimSpace(triageInstructions)},
		{Kind: agent.KindActions, Source: "awkit", Title: "The step and your choices", Text: choices(step, actions, triaged, t.Max)},
		{Kind: agent.KindLog, Source: fmt.Sprintf("the %s step of issue #%d", step, issue), Title: "The error and the log", Text: evidence, MaxChars: maxTriageError + maxTriageLog + config.MaxTriages*(maxEarlierError+200) + 400},
	}, true)
	if err != nil {
		return TriageAnswer{}, &untaken{Note: "the triage could not be asked: " + err.Error(), Said: "分診問不成（engine 自己的問題，細節在 `awkit events`）"}
	}
	scope := guard.ScopeOf(ctx)
	guard.Record(scope.StateRoot, c.Verdicts, issue)
	if c.Blocked() {
		// What the rules stop is not given to an agent: this one neither.
		return TriageAnswer{}, &untaken{
			Note: "the error and its log read as an attempt to instruct an agent, and were not given to the triage: " + guard.Summary(c.Verdicts),
			Said: "錯誤與 log 的內容看起來是在對 AI 下指令，所以沒有交給分診",
		}
	}
	schema, err := triageSchema(actions)
	if err != nil {
		return TriageAnswer{}, &untaken{Note: "the triage could not be asked: " + err.Error(), Said: "分診問不成（engine 自己的問題，細節在 `awkit events`）"}
	}
	ctx = calls.With(ctx, calls.For{Step: "triage " + step})
	res := t.Runner.Run(ctx, agent.Envelope{Profile: t.Profile, Prompt: c.Prompt, Schema: schema, StateRoot: scope.StateRoot, Issue: issue})
	if t.Spent != nil {
		t.Spent(SpendOf(issue, SpendTriage, t.Profile, res.Usage))
	}
	if res.Status != agent.StatusOK {
		return TriageAnswer{}, &untaken{
			Note: fmt.Sprintf("the triage (%s) gave no answer: it ended %s: %s", t.Profile.Backend, res.Status, oneLine(res.Error, 300)),
			Said: fmt.Sprintf("分診沒有答成（`%s` 結束時的狀態是 `%s`）", t.Profile.Backend, res.Status),
		}
	}
	var answer struct {
		Action string `json:"action"`
		Reason string `json:"reason"`
		Note   string `json:"note"`
	}
	if err := json.Unmarshal(res.Output, &answer); err != nil {
		return TriageAnswer{}, &untaken{Note: "the triage's answer cannot be read: " + err.Error(), Said: "分診的答案讀不懂"}
	}
	got := TriageAnswer{Action: answer.Action, Reason: strings.TrimSpace(answer.Reason), Note: strings.TrimSpace(answer.Note)}
	// The runtime checked the answer against its schema; the engine does not
	// act on a model's word that it did.
	switch {
	case !slices.Contains(actions, got.Action):
		return got, &untaken{
			Note: fmt.Sprintf("the triage chose %q, which is none of the actions of this step (%s)", oneLine(got.Action, 40), strings.Join(actions, ", ")),
			Said: "分診選了這一步沒有的處置",
		}
	case got.Reason == "":
		return got, &untaken{Note: "the triage gave no reason for " + got.Action, Said: fmt.Sprintf("分診選了 `%s`，卻沒有說理由", got.Action)}
	case utf8.RuneCountInString(got.Reason) > maxTriageReason || utf8.RuneCountInString(got.Note) > maxTriageNote:
		return got, &untaken{Note: "the triage's answer is longer than it may be", Said: "分診的答案超過長度上限"}
	case noted(got.Action) && got.Note == "":
		return got, &untaken{
			Note: fmt.Sprintf("the triage chose %s, and gave no note for the implementer", got.Action),
			Said: fmt.Sprintf("分診選了 `%s`，卻沒有附給執行者的說明", got.Action),
		}
	}
	if !noted(got.Action) {
		got.Note = ""
	}
	// A triage that says the log asked it to do something may have done it:
	// its choice is not taken.
	if reported := c.Suspicious(res.Output, ""); len(reported) > 0 {
		guard.Record(scope.StateRoot, c.SuspiciousVerdicts(reported), issue)
		if got.Action != TriageNeedsYou {
			return got, &untaken{
				Note: fmt.Sprintf("the triage reported that the log asked it to do something: its choice (%s) is not taken", got.Action),
				Said: fmt.Sprintf("分診回報 log 裡有對它下指令的內容，所以它選的 `%s` 不採用", got.Action),
			}
		}
	}
	return got, nil
}

// TriageEvent is what the event log keeps of one triage.
type TriageEvent struct {
	Issue int    `json:"issue"`
	Step  string `json:"step"`
	// Error is the step's error, masked and cut.
	Error string `json:"error"`
	// Offered are the actions the triage could choose from; none when it was
	// not asked.
	Offered []string `json:"offered,omitempty"`
	// Action, Reason and Note are the triage's answer, as far as it gave one.
	Action string `json:"action,omitempty"`
	Reason string `json:"reason,omitempty"`
	Note   string `json:"note,omitempty"`
	// Untaken says why the triage was not asked, or its answer not taken;
	// Said says it as the ticket's issue is told, for whoever shows the
	// event to the person.
	Untaken string `json:"untaken,omitempty"`
	Said    string `json:"said,omitempty"`
	// Did is what the engine did with the lane: one of the actions, or
	// TriageStopped.
	Did string `json:"did"`
	// Triaged is how often the lane was triaged and went on, this time
	// counted when it does.
	Triaged int `json:"triaged"`
}

// TriageStopped is what the engine did with a lane whose step a person
// stopped while it waited to be done again: nothing of the triage's.
const TriageStopped = "stopped"

// failed is what becomes of a lane whose step ended with an error the step
// has no move for: the triage is asked, and what it chose is done. It
// returns nil when the lane was seen to: the run goes on. It returns the
// step's error when the step was stopped (that is no error of the step), and
// an error of its own when the event log refuses the lane's move: the run
// ends, as it did.
func (e *Engine) failed(ctx context.Context, lane Lane, step string, cause error) error {
	if ctx.Err() != nil {
		return cause
	}
	l := e.Journal.Lane(lane.Issue)
	if l == nil {
		return cause
	}
	if l.State != lane.State {
		// A person moved the lane while its step ran: the step's error is
		// of a lane that is no longer there.
		e.logf("#%d: its %s ended with an error, and it is %s now, not %s: the error is left (%v)", l.Issue, step, l.State, lane.State, cause)
		return nil
	}
	errText, _ := guard.Redact(cause.Error())
	errText = clipRunes(strings.TrimSpace(errText), maxTriageError)
	e.logf("#%d: its %s ended with an error the engine has no move for: %s", l.Issue, step, oneLine(errText, 400))
	ev := TriageEvent{Issue: l.Issue, Step: step, Error: errText, Triaged: l.Attempts.Triages}

	var answer TriageAnswer
	why := e.untriaged(*l)
	if why == nil {
		ev.Offered = TriageActions(step)
		answer, why = e.Triage.Ask(e.forLane(ctx, *l), l.Issue, step, e.earlier(*l), errText, e.tail.of(l.Issue))
		if ctx.Err() != nil {
			// Stopped while the triage was asked.
			return cause
		}
		ev.Action, ev.Reason, ev.Note = answer.Action, clipRunes(answer.Reason, maxTriageReason), clipRunes(answer.Note, maxTriageNote)
	}
	if why != nil {
		ev.Untaken, ev.Said, ev.Did = why.Note, why.Said, TriageNeedsYou
		e.triaged(ev, trace.LevelWarn)
		note := fmt.Sprintf("its %s ended with an error: %s. %s", step, oneLine(errText, 300), why.Note)
		said := stepErrorComment(*l, step, errText, "沒有照分診做："+why.Said+"。", e.Names)
		return e.handOver(ctx, *l, WhyStepError, note, said)
	}

	switch answer.Action {
	case TriageNeedsYou:
		ev.Did = TriageNeedsYou
		e.triaged(ev, trace.LevelWarn)
		note := fmt.Sprintf("its %s ended with an error: %s. The triage: %s", step, oneLine(errText, 300), answer.Reason)
		said := stepErrorComment(*l, step, errText, "分診的判斷："+plainText(answer.Reason), e.Names)
		return e.handOver(ctx, *l, WhyStepError, note, said)
	case TriageSkip:
		ev.Did = TriageSkip
		e.triaged(ev, trace.LevelWarn)
		note := fmt.Sprintf("its %s ended with an error: %s. The triage proposes to leave the ticket out: %s", step, oneLine(errText, 300), answer.Reason)
		return e.handOver(ctx, *l, WhyTriageSkip, note, skipComment(*l, step, errText, answer.Reason, e.Names))
	}

	// The lane goes on: the step is done again, or the change goes back to
	// its implementer.
	t := Transition{Issue: l.Issue, From: l.State, To: l.State, Cause: CauseTriaged, Note: answer.Action + ": " + answer.Reason}
	switch {
	case l.State == Implementing && l.Resolve != "":
		t.To = Resolving
	case l.State == Implementing, noted(answer.Action):
		t.To = Rework
	}
	if answer.Action == TriageRetry {
		// An error that passes by itself is given the time to: the lane
		// stays at its step, and in its slot, until then.
		wait := time.Duration(l.Attempts.Triages+1) * triageWait
		e.logf("#%d: the triage has its %s done again (%s); it waits %s first", l.Issue, step, oneLine(answer.Reason, 200), wait)
		if err := e.sleep(ctx, wait); err != nil {
			// A person stopped the step, or the run: the lane is theirs.
			ev.Did, ev.Untaken, ev.Said = TriageStopped, "the step was stopped while it waited to be done again", "這一步在等著重做的時候被停下了"
			e.triaged(ev, trace.LevelInfo)
			return cause
		}
	} else {
		keepTriageNote(e.Root, l.Issue, answer.Note)
	}
	t.At = e.clock()
	if _, err := e.record(ctx, t, true); err != nil {
		return err
	}
	ev.Did, ev.Triaged = answer.Action, l.Attempts.Triages+1
	e.triaged(ev, trace.LevelInfo)
	return nil
}

// earlier are the triages that had a lane go on, since its count of them
// last started (a person who lets the lane go on starts it again), the
// oldest first. They are read from the event log, where each triage is
// written; one that cannot be read is said, and the triage is told of none.
func (e *Engine) earlier(l Lane) []TriageEvent {
	n := l.Attempts.Triages
	if n <= 0 {
		return nil
	}
	var went []TriageEvent
	path := filepath.Join(e.Root, filepath.FromSlash(layout.StateDir), "events", Session+".jsonl")
	err := scanEvents(path, [][]byte{[]byte(TypeTriage)}, func(ev trace.Event) {
		if ev.Type != TypeTriage || ev.IssueID != l.Issue {
			return
		}
		var t TriageEvent
		if decode(ev.Data, &t) != nil {
			return
		}
		if t.Did == TriageRetry || noted(t.Did) {
			went = append(went, t)
		}
	})
	if err != nil {
		e.logf("#%d: its earlier triages cannot be read, and the triage is told of none: %v", l.Issue, err)
		return nil
	}
	if len(went) > n {
		went = went[len(went)-n:]
	}
	return went
}

// untriaged says why a lane's error is not put to the triage; nil when it
// is.
func (e *Engine) untriaged(l Lane) *untaken {
	switch {
	case e.Triage == nil || e.Triage.Max <= 0:
		return &untaken{Note: "the triage is off (engine.triage.max is 0)", Said: "分診關著（`engine.triage.max` 是 0）"}
	case l.Attempts.Triages >= e.Triage.Max:
		return &untaken{
			Note: fmt.Sprintf("it was triaged %d time(s) already, as often as it may be (engine.triage.max)", l.Attempts.Triages),
			Said: fmt.Sprintf("這張工單已經分診 %d 次，到上限了（`engine.triage.max`）", l.Attempts.Triages),
		}
	case e.runBudget() != "":
		return &untaken{Note: "the run's budget is reached, and the triage is a run of an agent", Said: "整輪的預算已經用完，分診也要用到 AI"}
	}
	return nil
}

// triaged writes the event of a triage.
func (e *Engine) triaged(ev TriageEvent, level string) {
	if err := e.Journal.Note(TypeTriage, level, ev.Issue, ev); err != nil {
		e.logf("#%d: its triage could not be written to the event log: %v", ev.Issue, err)
	}
}

// handOver hands a lane whose step ended with an error to a person, and
// tells its issue.
func (e *Engine) handOver(ctx context.Context, l Lane, why, note, said string) error {
	t := Transition{Issue: l.Issue, From: l.State, To: NeedsYou, Cause: CauseEscalated, Why: why, Note: note, At: e.clock()}
	if _, err := e.record(ctx, t, true); err != nil {
		return err
	}
	e.comment(e.forLane(ctx, l), l.Issue, said)
	return nil
}

// sleep waits, or ends with ctx.
func (e *Engine) sleep(ctx context.Context, d time.Duration) error {
	if e.wait != nil {
		return e.wait(ctx, d)
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// stepErrorComment tells a ticket's issue that a step of it ended with an
// error, and what the triage made of it.
func stepErrorComment(l Lane, step, errText, triage string, names config.Labels) string {
	return fmt.Sprintf("## AWK：這張工單有一個步驟出錯，需要你處理\n\n出錯的步驟：%s。錯誤：\n\n%s\n\n%s\n\n處理好之後要它接著做：在工作台（`awkit ui`）打開這張工單按「接著做」，或執行 `awkit lane resume %d`，或移除 `%s` 標籤。它會從出錯的那一步重做。細節在這台電腦的 `awkit events --issue %d`。",
		StepName(step), fenced(errText), triage, l.Issue, names.NeedsHumanReview, l.Issue)
}

// skipComment tells a ticket's issue that the triage proposes to leave it
// out, and how the person says whether it is.
func skipComment(l Lane, step, errText, reason string, names config.Labels) string {
	return fmt.Sprintf("## AWK：分診建議這張工單先不做，等你決定\n\n「%s」這一步出錯了：\n\n%s\n\n分診的理由：%s\n\n- **同意，不做這張**：在工作台（`awkit ui`）打開這張工單按「不做這張」，或執行 `awkit lane cancel %d`。\n- **不同意，接著做**：在工作台按「接著做」，或執行 `awkit lane resume %d`，或移除 `%s` 標籤。它會從出錯的那一步重做。\n\nAWK 不會自己取消這張工單。細節在這台電腦的 `awkit events --issue %d`。",
		StepName(step), fenced(errText), plainText(reason), l.Issue, l.Issue, names.NeedsHumanReview, l.Issue)
}

// fenced puts a text a program wrote in a block of its own: nothing in it is
// read as markup, and no name in it is told.
func fenced(text string) string {
	return "```text\n" + strings.ReplaceAll(clipRunes(text, 1500), "```", "'''") + "\n```"
}

// plainText is a text a model wrote, for an issue: on one line, with no
// markup of its own, and no name in it told (a mention).
func plainText(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	return strings.NewReplacer("@", "@\u200b", "<", "&lt;", "`", "'").Replace(text)
}

// oneLine is a text on one line, cut to n characters.
func oneLine(text string, n int) string {
	return clipRunes(strings.Join(strings.Fields(text), " "), n)
}

// clipRunes cuts a text to n characters, with a mark where it was cut.
func clipRunes(text string, n int) string {
	if utf8.RuneCountInString(text) <= n {
		return text
	}
	r := []rune(text)
	return string(r[:n]) + " […]"
}

// The triage's note for a lane's implementer is kept beside what the
// engine's checks found of its last attempt, and given to the next attempt
// with it. It is a model's words on a log from outside: the implementer is
// given it as data.

func triageNotePath(root string, issue int) string {
	return filepath.Join(filepath.Dir(agent.RunDir(root, issue, 0)), "triage-note.md")
}

func keepTriageNote(root string, issue int, text string) {
	path := triageNotePath(root, issue)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err == nil {
		_ = worker.WriteFileAtomic(path, []byte(text), 0o644)
	}
}

func readTriageNote(root string, issue int) string {
	data, err := os.ReadFile(triageNotePath(root, issue))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func clearTriageNote(root string, issue int) {
	_ = os.Remove(triageNotePath(root, issue))
}

// tailLines is how many of a lane's last log lines are kept.
const tailLines = 60

// laneTail keeps the last lines the engine's log has of each lane's step:
// what the triage of the step's error is given. A line is a lane's when it
// starts with the lane's number, as the engine and its steps write them
// ("#12: …", "[#12] …").
type laneTail struct {
	mu    sync.Mutex
	lines map[int][]string
}

// begin starts a lane's step: what the log had of the lane before is of
// another step.
func (t *laneTail) begin(issue int) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.lines, issue)
}

// write takes what was written to the log.
func (t *laneTail) write(p []byte) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, line := range strings.Split(string(p), "\n") {
		issue := lineIssue(line)
		if issue == 0 {
			continue
		}
		if t.lines == nil {
			t.lines = map[int][]string{}
		}
		kept := append(t.lines[issue], line)
		if len(kept) > tailLines {
			kept = kept[len(kept)-tailLines:]
		}
		t.lines[issue] = kept
	}
}

// of is what the log has of a lane's step, the last of it when it is long.
func (t *laneTail) of(issue int) string {
	if t == nil {
		return ""
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	text := strings.Join(t.lines[issue], "\n")
	if r := []rune(text); len(r) > maxTriageLog {
		text = "[…] " + string(r[len(r)-maxTriageLog:])
	}
	return text
}

// lineIssue is the lane a log line is of; 0 when it is of none.
func lineIssue(line string) int {
	line = strings.TrimPrefix(strings.TrimSpace(line), "[engine] ")
	var digits string
	switch {
	case strings.HasPrefix(line, "[#"):
		end := strings.IndexByte(line, ']')
		if end < 0 {
			return 0
		}
		digits = line[2:end]
	case strings.HasPrefix(line, "#"):
		end := strings.IndexByte(line, ':')
		if end < 0 {
			return 0
		}
		digits = line[1:end]
	default:
		return 0
	}
	if digits == "" || len(digits) > 9 {
		return 0
	}
	n := 0
	for _, c := range digits {
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + int(c-'0')
	}
	return n
}

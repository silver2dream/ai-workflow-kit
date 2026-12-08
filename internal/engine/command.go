package engine

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/silver2dream/ai-workflow-kit/internal/analyzer"
	"github.com/silver2dream/ai-workflow-kit/internal/lanenote"
)

// A person's commands of a lane (design.md §5.9, task 2.6): pause it, let it
// go on, cancel it, add a note to it, order it, and hold its merge; and the
// run's own number of steps at once. The run's loop takes them (parallel.go),
// between its rounds and while it waits for its steps, so that a command and
// a step never move a lane at once, and a command knows the step a lane is
// at. A step a person pauses or cancels is stopped at once: they pause to
// correct something, and the rest of the step would be done for nothing.

// Command kinds of a lane, and of the run.
const (
	// CommandPause pauses a lane; Args["note"], when given, is what the
	// owner paused it to correct, kept as their note.
	CommandPause = "pause"
	// CommandResume lets a paused lane go on from where it was, and one that
	// waits for a person go on as taking its label off would.
	CommandResume = "resume"
	// CommandCancel cancels a lane: it is no longer a ticket.
	CommandCancel = "cancel"
	// CommandNote keeps Args["note"] as the owner's note of the ticket.
	CommandNote = "note"
	// CommandPriority sets the lane's priority (Args["priority"]: 1 first,
	// up to MaxPriority; 0 takes it off).
	CommandPriority = "priority"
	// CommandPin pins the tickets of Args["issues"] in one group, to be
	// done together; CommandUnpin takes them out of their groups.
	CommandPin   = "pin"
	CommandUnpin = "unpin"
	// CommandHold keeps a lane from being merged until CommandRelease.
	CommandHold    = "hold_merge"
	CommandRelease = "release_merge"
	// CommandParallel sets how many steps the run runs at once
	// (Args["parallel"]), for this run.
	CommandParallel = "set_parallel"
)

// isStop says whether a command is one of the two stops: those are taken at
// once, beside the run's loop (Serve).
func isStop(kind string) bool { return kind == CommandStop || kind == CommandStopNow }

// anyKind takes every command: as a run ends, nothing runs beside.
func anyKind(string) bool { return true }

// command does what a command asks of a lane, or of the run, and says what
// became of it, and why. The run's loop calls it, or the engine with no run
// going (no step runs then).
func (e *Engine) command(ctx context.Context, c Command) (result, reason string) {
	switch c.Kind {
	case CommandApprove, CommandReject:
		return e.approval(ctx, c)
	case CommandPause:
		return e.pause(ctx, c)
	case CommandResume:
		return e.resume(ctx, c)
	case CommandCancel:
		return e.cancel(ctx, c)
	case CommandNote:
		return e.note(c)
	case CommandPriority:
		return e.prioritize(ctx, c)
	case CommandPin, CommandUnpin:
		return e.pin(ctx, c)
	case CommandHold, CommandRelease:
		return e.hold(ctx, c)
	case CommandParallel:
		return e.parallel(c)
	case "":
		return Rejected, "the file is not a command"
	}
	return Rejected, fmt.Sprintf("the engine has no command %q", c.Kind)
}

// liveLane is the lane a command names, when it has one that is not over;
// otherwise why not.
func (e *Engine) liveLane(c Command) (*Lane, string) {
	if c.Issue < 1 {
		return nil, fmt.Sprintf("the command %s names no ticket", c.Kind)
	}
	l := e.Journal.Lane(c.Issue)
	if l == nil {
		return nil, fmt.Sprintf("#%d has no lane: the engine takes up an open ticket with the task label when a run starts", c.Issue)
	}
	if l.State.Terminal() {
		return nil, fmt.Sprintf("#%d is %s: its lane is over", c.Issue, l.State)
	}
	return l, ""
}

// by is who gave a command, for a lane's note.
func by(c Command) string {
	if c.By == "" {
		return "the owner"
	}
	return c.By
}

// byWords is who gave a command, as the issue's comment says it.
func byWords(c Command) string {
	switch c.By {
	case "", "the owner":
		return "專案的主人"
	case ByWorkbench:
		return "工作台"
	case ByWords:
		return "工作台（照你說的話翻成的指令）"
	case "awkit lane":
		return "終端機（`awkit lane`）"
	}
	return "`" + c.By + "`"
}

// keepNote keeps a command's note as the owner's note of its ticket.
func (e *Engine) keepNote(c Command, kind string) error {
	return lanenote.Add(e.Root, c.Issue, lanenote.Note{At: e.clock(), Kind: kind, By: by(c), Text: c.Args["note"]})
}

// noteProblem says what is wrong with a command's note; "" is nothing.
func noteProblem(note string, needed bool) string {
	note = strings.TrimSpace(note)
	switch {
	case needed && note == "":
		return "the note has no text"
	case utf8.RuneCountInString(note) > lanenote.MaxText:
		return fmt.Sprintf("the note is longer than %d characters", lanenote.MaxText)
	}
	return ""
}

// pause pauses a lane. Its step, when one runs, is stopped at once: the lane
// is paused when it has stopped, from where the step began (afterStop).
func (e *Engine) pause(ctx context.Context, c Command) (string, string) {
	l, why := e.liveLane(c)
	if why != "" {
		return Rejected, why
	}
	switch l.State {
	case Paused:
		return Rejected, fmt.Sprintf("#%d is paused already", l.Issue)
	case NeedsYou:
		return Rejected, fmt.Sprintf("#%d waits for you already (%s): resume it when it may go on, or cancel it", l.Issue, WhyText(l.Why))
	case AwaitingApproval:
		return Rejected, fmt.Sprintf("#%d waits for your approval: approve it, or return it with what to change", l.Issue)
	}
	if problem := noteProblem(c.Args["note"], false); problem != "" {
		return Rejected, problem
	}
	if s, ok := e.running[l.Issue]; ok && s.then != nil {
		return Rejected, fmt.Sprintf("#%d's step is being stopped already, for the %s given before", l.Issue, s.then.Kind)
	}
	if err := e.keepNote(c, lanenote.Paused); err != nil {
		return Rejected, "the note could not be kept: " + err.Error()
	}
	if e.interrupt(l.Issue, c) {
		return Applied, fmt.Sprintf("the step it was at (%s) is stopped; it pauses as soon as the step has ended", stepWords(e.running[l.Issue].decision))
	}
	if l.State == Implementing && l.Resolve != "" {
		// A resolution an engine before this one left: it is done again
		// from the start, as a stopped resolver's is, and resuming finds
		// what it resolves.
		var err error
		t := Transition{Issue: l.Issue, From: Implementing, To: Resolving, Cause: CauseInterrupted, Note: "paused before its resolution was done again", At: e.clock()}
		if l, err = e.record(ctx, t, true); err != nil {
			return Rejected, err.Error()
		}
	}
	if err := e.paused(ctx, *l, c, false); err != nil {
		return Rejected, err.Error()
	}
	return Applied, "it is paused"
}

// paused records the pause of a lane, and tells its issue.
func (e *Engine) paused(ctx context.Context, l Lane, c Command, stopped bool) error {
	t := Transition{Issue: l.Issue, From: l.State, To: Paused, Cause: CausePaused, Note: "paused by " + by(c), At: e.clock()}
	if _, err := e.record(ctx, t, true); err != nil {
		return err
	}
	step := ""
	if stopped {
		step = "正在做的那一步已經停下，接著做時從頭再做那一步。"
	}
	e.comment(ctx, l.Issue, fmt.Sprintf("## AWK：這張工單暫停了\n\n%s暫停了它。%s\n\n要接著做：在工作台（`awkit ui`）打開這張工單按「接著做」，或執行 `awkit lane resume %d`。", byWords(c), step, l.Issue))
	return nil
}

// resume lets a paused lane go on from where it was, and one that waits for
// a person go on as taking its label off on GitHub would (Reconcile). A
// pause whose step has not stopped yet is taken back: the step's lane goes
// back to where the step began, and is done again.
func (e *Engine) resume(ctx context.Context, c Command) (string, string) {
	l, why := e.liveLane(c)
	if why != "" {
		return Rejected, why
	}
	if s, ok := e.running[l.Issue]; ok && s.then != nil {
		if s.then.Kind != CommandPause {
			return Rejected, fmt.Sprintf("#%d is being stopped for the %s given before", l.Issue, s.then.Kind)
		}
		s.then = nil
		e.running[l.Issue] = s
		return Applied, "the pause is taken back; the step it was at stops all the same, and is done again"
	}
	t := Transition{Issue: l.Issue, From: l.State, At: e.clock()}
	switch l.State {
	case Paused:
		if l.Resume == "" {
			return Rejected, fmt.Sprintf("#%d is paused, and where it was is not known", l.Issue)
		}
		t.To, t.Cause, t.Note = l.Resume, CauseResumed, "resumed by "+by(c)
	case NeedsYou:
		t.Cause, t.Note = CauseReleased, "let go on by "+by(c)
		t.To, t.Resolve = releasedTo(*l)
	default:
		return Rejected, fmt.Sprintf("#%d is %s: only a paused lane, or one that waits for you, is let go on", l.Issue, l.State)
	}
	if _, err := e.record(ctx, t, true); err != nil {
		return Rejected, err.Error()
	}
	// A person looked at a lane one guard rule fired on in step after
	// step: the rule counts again from none (the rounds do in Apply).
	if l.State == Paused && l.Why == WhyGuardRepeated {
		e.forgetRepeats(l.Issue)
	}
	e.comment(ctx, l.Issue, fmt.Sprintf("## AWK：這張工單接著做了\n\n%s讓它接著做。", byWords(c)))
	if t.Cause == CauseReleased {
		return Applied, fmt.Sprintf("it goes on (%s)", t.To)
	}
	return Applied, fmt.Sprintf("it goes on from where it was (%s)", t.To)
}

// releasedTo is where a lane that waits for a person goes on when they let
// it (design.md §5.9, resume): back to the step that stopped it, not to its
// implementer. A review or a resolution tried as often as it may is tried
// again; a merge GitHub refused, or checks that did not run, is reviewed
// again on its way to the queue (a lane that waits for a person does not go
// to the queue). A lane a step's error left goes back to that step. Anything
// else goes to its implementer: Rework with a pull request, Ready without.
func releasedTo(l Lane) (to State, resolve string) {
	if l.PR == 0 {
		return Ready, ""
	}
	if stepErrored(l.Why) {
		// Back to the step that ended with the error (Lane.Resume says where
		// it was at): a resolution is done again, and so is a review; a
		// merge is reviewed again on its way to the queue. A ticket that was
		// being written goes to its implementer, as anything else does.
		switch {
		case l.Resume == Resolving, l.Resume == Implementing && l.Resolve != "":
			if l.Resolve == "" {
				return Resolving, ResolveConflict
			}
			return Resolving, l.Resolve
		case l.Resume == Reviewing, l.Resume == ReviewRetry, l.Resume == Queued:
			return Reviewing, ""
		}
		return Rework, ""
	}
	switch l.Why {
	case WhyReviewMaxRetries, WhyMergeBlocked, WhyChecksStuck:
		return Reviewing, ""
	case WhyConflictRetries:
		if l.Resolve == "" {
			return Resolving, ResolveConflict
		}
		return Resolving, l.Resolve
	}
	return Rework, ""
}

// cancel ends a lane: the engine works on its ticket no more, and takes its
// labels off. Its step, when one runs, is stopped at once. Its pull request
// is left to the person.
func (e *Engine) cancel(ctx context.Context, c Command) (string, string) {
	l, why := e.liveLane(c)
	if why != "" {
		return Rejected, why
	}
	if s, ok := e.running[l.Issue]; ok && s.then != nil && s.then.Kind == CommandCancel {
		return Rejected, fmt.Sprintf("#%d is being cancelled already", l.Issue)
	}
	if e.interrupt(l.Issue, c) {
		return Applied, fmt.Sprintf("the step it was at (%s) is stopped; it is cancelled as soon as the step has ended", stepWords(e.running[l.Issue].decision))
	}
	if err := e.cancelled(ctx, *l, c); err != nil {
		return Rejected, err.Error()
	}
	return Applied, "it is cancelled: it is no longer a ticket"
}

// cancelled records the end of a lane a person cancelled, and tells its
// issue.
func (e *Engine) cancelled(ctx context.Context, l Lane, c Command) error {
	t := Transition{Issue: l.Issue, From: l.State, To: Cancelled, Cause: CauseCancelled, Note: "cancelled by " + by(c), At: e.clock()}
	if _, err := e.record(ctx, t, true); err != nil {
		return err
	}
	pr := ""
	if l.PR != 0 {
		pr = fmt.Sprintf("\n\nPR #%d 還開著，要不要關由你決定。", l.PR)
	}
	e.comment(ctx, l.Issue, fmt.Sprintf("## AWK：這張工單取消了\n\n%s取消了它。AWK 不再做這張工單，它的工作標籤已經拿掉；要再做，把 `%s` 標籤加回去。%s", byWords(c), e.Names.Task, pr))
	return nil
}

// note keeps a note of the owner's for the ticket's next Worker and review.
func (e *Engine) note(c Command) (string, string) {
	l, why := e.liveLane(c)
	if why != "" {
		return Rejected, why
	}
	if problem := noteProblem(c.Args["note"], true); problem != "" {
		return Rejected, problem
	}
	if err := e.keepNote(c, lanenote.Said); err != nil {
		return Rejected, "the note could not be kept: " + err.Error()
	}
	return Applied, fmt.Sprintf("kept: the next implementer of #%d is given it, and so is its review", l.Issue)
}

// prioritize sets the priority of a lane.
func (e *Engine) prioritize(ctx context.Context, c Command) (string, string) {
	l, why := e.liveLane(c)
	if why != "" {
		return Rejected, why
	}
	p, err := strconv.Atoi(strings.TrimSpace(c.Args["priority"]))
	if err != nil || p < 0 || p > MaxPriority {
		return Rejected, fmt.Sprintf("the priority is %q: it is 1 (first) to %d, or 0 for none", c.Args["priority"], MaxPriority)
	}
	if p == l.Priority {
		if p == 0 {
			return Applied, "it had no priority"
		}
		return Applied, fmt.Sprintf("its priority was %d already", p)
	}
	t := Transition{Issue: l.Issue, From: l.State, To: l.State, Cause: CausePrioritized, Priority: p, Note: "by " + by(c), At: e.clock()}
	if _, err := e.write(t); err != nil {
		return Rejected, err.Error()
	}
	if p == 0 {
		return Applied, "its priority is taken off"
	}
	return Applied, fmt.Sprintf("its priority is %d", p)
}

// pin pins the tickets a command names in one group, or takes them out of
// their groups.
func (e *Engine) pin(ctx context.Context, c Command) (string, string) {
	issues, err := issuesOf(c.Args["issues"])
	if err != nil {
		return Rejected, err.Error()
	}
	var lanes []Lane
	for _, issue := range issues {
		l, why := e.liveLane(Command{Kind: c.Kind, Issue: issue})
		if why != "" {
			return Rejected, why
		}
		lanes = append(lanes, *l)
	}
	at := e.clock()
	var moved []int
	for _, l := range lanes {
		t := Transition{Issue: l.Issue, From: l.State, To: l.State, Note: "by " + by(c), At: at}
		if c.Kind == CommandPin {
			t.Cause, t.Pinned = CausePinned, at
		} else {
			if l.Pinned.IsZero() {
				continue
			}
			t.Cause = CauseUnpinned
		}
		if _, err := e.write(t); err != nil {
			return Rejected, err.Error()
		}
		moved = append(moved, l.Issue)
	}
	if c.Kind == CommandUnpin {
		if len(moved) == 0 {
			return Rejected, fmt.Sprintf("%s %s in no group", issueList(issues), isOrAre(len(issues)))
		}
		return Applied, fmt.Sprintf("%s %s in no group now", issueList(moved), isOrAre(len(moved)))
	}
	return Applied, fmt.Sprintf("%s %s done together, after the tickets with a priority", issueList(moved), isOrAre(len(moved)))
}

func isOrAre(n int) string {
	if n == 1 {
		return "is"
	}
	return "are"
}

// issuesOf reads a list of issue numbers: "3,5 8", "#3 #5".
func issuesOf(list string) ([]int, error) {
	fields := strings.FieldsFunc(list, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' })
	var issues []int
	for _, f := range fields {
		n, err := strconv.Atoi(strings.TrimPrefix(f, "#"))
		if err != nil || n < 1 {
			return nil, fmt.Errorf("%q is no issue number", f)
		}
		if !slices.Contains(issues, n) {
			issues = append(issues, n)
		}
	}
	if len(issues) == 0 {
		return nil, fmt.Errorf("the command names no ticket")
	}
	return issues, nil
}

// hold keeps a lane from being merged, or lets it be. A merge of it that
// runs is stopped at once: the lane stays in the queue, held.
func (e *Engine) hold(ctx context.Context, c Command) (string, string) {
	l, why := e.liveLane(c)
	if why != "" {
		return Rejected, why
	}
	t := Transition{Issue: l.Issue, From: l.State, To: l.State, Note: "by " + by(c), At: e.clock()}
	if c.Kind == CommandRelease {
		if !l.Hold {
			return Rejected, fmt.Sprintf("#%d is not held", l.Issue)
		}
		t.Cause = CauseHoldReleased
		if _, err := e.write(t); err != nil {
			return Rejected, err.Error()
		}
		return Applied, "it is merged in its turn"
	}
	if l.Hold {
		return Rejected, fmt.Sprintf("#%d is held already", l.Issue)
	}
	t.Cause = CauseHeld
	if _, err := e.write(t); err != nil {
		return Rejected, err.Error()
	}
	if s, ok := e.running[l.Issue]; ok && s.merges() && e.interrupt(l.Issue, c) {
		return Applied, "it is not merged until you let it go; its merge that ran is stopped"
	}
	return Applied, "it is not merged until you let it go"
}

// parallel sets how many steps this run runs at once.
func (e *Engine) parallel(c Command) (string, string) {
	if e.over {
		return Rejected, "the run had ended: engine.max_parallel sets how many steps a run runs at once"
	}
	n, err := strconv.Atoi(strings.TrimSpace(c.Args["parallel"]))
	if err != nil || n < 1 {
		return Rejected, fmt.Sprintf("the number of steps at once is %q: it is 1 or more", c.Args["parallel"])
	}
	was := e.maxParallel()
	e.MaxParallel = n
	if e.OnParallel != nil {
		e.OnParallel(n)
	}
	if n < was && e.taken() > n {
		return Applied, fmt.Sprintf("this run runs up to %d steps at once; the %d that run end first (engine.max_parallel is left as it is)", n, e.taken())
	}
	return Applied, fmt.Sprintf("this run runs up to %d steps at once (engine.max_parallel is left as it is)", n)
}

// interrupt stops the step of a lane for a command, when one runs: the step
// ends, and what the command wants of the lane is done then (afterStop).
func (e *Engine) interrupt(issue int, c Command) bool {
	s, ok := e.running[issue]
	if !ok {
		return false
	}
	if c.Kind != CommandHold {
		cmd := c
		s.then = &cmd
	}
	s.stopped = true
	e.running[issue] = s
	if s.stop != nil {
		s.stop()
	}
	return true
}

// afterStop brings a lane whose step a person stopped back to where the step
// began, when the step did not move it on before it stopped, and then does
// what they wanted of it.
func (e *Engine) afterStop(ctx context.Context, s step, issue int) error {
	l := e.Journal.Lane(issue)
	if l == nil {
		return nil
	}
	if l.State.Terminal() {
		if s.then != nil {
			e.logf("#%d: its step ended it (%s) before it stopped; the %s does nothing", issue, l.State, s.then.Kind)
		}
		return nil
	}
	d := s.decision
	if d.NextAction == analyzer.ActionDispatchWorker && l.State == Implementing {
		t := Transition{Issue: issue, From: Implementing, Cause: CauseInterrupted, At: e.clock()}
		if d.MergeIssue == "" && l.Resolve == "" {
			t.To, t.Note = Rework, "the implementer was stopped: it writes the ticket again"
		} else if d.MergeIssue != "" && l.Resolve != "" {
			t.To, t.Note = Resolving, "the resolver was stopped: it resolves the pull request again"
		}
		if t.To != "" {
			var err error
			if l, err = e.record(ctx, t, true); err != nil {
				return err
			}
		}
	}
	if s.then == nil {
		return nil
	}
	c := *s.then
	switch c.Kind {
	case CommandPause:
		if l.State == NeedsYou || l.State == AwaitingApproval || l.State == Paused {
			e.logf("#%d: its step ended %s before it stopped; it is not paused", issue, l.State)
			return nil
		}
		return e.paused(ctx, *l, c, true)
	case CommandCancel:
		return e.cancelled(ctx, *l, c)
	}
	return nil
}

// stepWords says a step, for a reply.
func stepWords(d analyzer.Decision) string {
	switch {
	case d.NextAction == analyzer.ActionDispatchWorker && d.MergeIssue != "":
		return fmt.Sprintf("the resolver at PR #%d", d.PRNumber)
	case d.NextAction == analyzer.ActionDispatchWorker:
		return "the implementer writing it"
	case d.NextAction == analyzer.ActionCheckResult:
		return "seeing where an earlier engine left its implementer"
	case d.NextAction == analyzer.ActionReviewPR:
		return fmt.Sprintf("the review of PR #%d", d.PRNumber)
	case d.NextAction == ActionMerge:
		return fmt.Sprintf("the merge of PR #%d", d.PRNumber)
	}
	return d.NextAction
}

// comment posts a comment on an issue; a failure is said and left.
func (e *Engine) comment(ctx context.Context, issue int, body string) {
	if err := e.GitHub.Comment(ctx, issue, body); err != nil {
		e.logf("#%d: the comment could not be posted: %v", issue, err)
	}
}

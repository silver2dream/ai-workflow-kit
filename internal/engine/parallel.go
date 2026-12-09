package engine

import (
	"context"
	"fmt"
	"github.com/silver2dream/ai-workflow-kit/internal/calls"
	"io"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/analyzer"
)

// What a run does at once (design.md §5.3, task 2.2b). A run goes by rounds:
// when it starts, and whenever a step ends, the engine takes in what a person
// did on GitHub (Reconcile), asks whether it may go on (Precheck), and starts
// every step that can start now:
//
//   - no more than engine.max_parallel at once, and no more of an agent
//     backend than engine.max_per_backend gives it. A review whose tests
//     another agent writes (review.jittest; design.md §5.8, 3.3f) is a step
//     of the tester's backend as well as the reviewer's;
//   - one merge at a time, of the pull request at the head of the merge
//     queue (merge.go, task 2.3). The merge takes no slot and no backend: it
//     runs no agent, and mostly waits for CI. A review approves, and the
//     queue merges, so reviews and resolutions run side by side;
//   - new tickets while the lanes that take a slot leave one (2.2a), as many
//     as are left, past the tickets whose lanes are in the engine's hands.
//
// Each step runs on its own, and says when it ends. The move of its lane to
// the work (dispatched, reviewed again, sent to be resolved) is written
// before it starts, so that the next decision sees the slot it takes. A
// decision that hands one lane to a person moves that lane, and the round
// goes on (task 2.4). Another decision that is not a step ends the run when
// no step runs, as it did one lane at a time; while steps run, the lane it
// names is moved, nothing new starts, and the run waits for them. With one step at a time a round is a
// step, and the run is what it was.

// Backends are the agent backends of the roles that do the steps. Tester
// is the backend of the agent that writes the tests of a change before its
// review; "" where the project has none written.
type Backends struct {
	Implementer, Reviewer, Resolver, Tester string
}

// step is a step that runs: what it does, on which backends, since when.
type step struct {
	decision analyzer.Decision
	backends []string
	since    time.Time
	// stop ends the step at once (its own context).
	stop context.CancelFunc
	// stopped says a person stopped it (command.go): what it ends with is
	// not the run's failure, and its lane goes back to where the step
	// began. then is what they want of the lane once it has ended: the
	// command that stopped it; nil when it was taken back, or the step was
	// stopped for a hold of its merge.
	stopped bool
	then    *Command
}

// merges says whether a step is the merge queue's: one at a time, in no
// slot.
func (s step) merges() bool { return s.decision.NextAction == ActionMerge }

// stepEnd is a step that ended, and the error it ended with.
type stepEnd struct {
	issue int
	err   error
}

// roundState is what a round has decided so far: the answers to Mergeable it
// asked, and the tickets picked to start in turn. Once tickets are picked,
// nothing else starts in the round: the lanes in hand were looked at before,
// and the tickets took what room was left.
type roundState struct {
	mergeable Mergeability
	more      []*analyzer.Decision
	picked    bool
}

func (e *Engine) maxParallel() int {
	if e.MaxParallel < 1 {
		return 1
	}
	return e.MaxParallel
}

// backendsOf are the backends of the agents that do a decision's step; none
// for one that runs no agent (a Worker's result read, a merge). A review is
// the reviewer's, and the tester's where tests are written for it: the two
// run one after the other, and the step is counted for both while it runs,
// so that neither backend is asked for more than its limit.
func (e *Engine) backendsOf(d *analyzer.Decision) []string {
	switch {
	case d.NextAction == analyzer.ActionReviewPR:
		return []string{e.Backends.Reviewer, e.Backends.Tester}
	case d.NextAction == analyzer.ActionDispatchWorker && d.MergeIssue != "":
		return []string{e.Backends.Resolver}
	case d.NextAction == analyzer.ActionDispatchWorker:
		return []string{e.Backends.Implementer}
	}
	return nil
}

// busy counts the steps that run; runs says whether a lane's does. Only the
// run's loop reads and changes them.
func (e *Engine) busy() int { return len(e.running) }

func (e *Engine) runs(issue int) bool {
	_, ok := e.running[issue]
	return ok
}

// taken counts the steps that run in a slot of max_parallel: every one but
// the merge.
func (e *Engine) taken() int {
	n := 0
	for _, s := range e.running {
		if !s.merges() {
			n++
		}
	}
	return n
}

// merging says whether the merge queue's step runs.
func (e *Engine) merging() bool {
	for _, s := range e.running {
		if s.merges() {
			return true
		}
	}
	return false
}

// room is how many more steps of these backends may start now: what
// max_parallel leaves, and what max_per_backend leaves of each of them. A
// step that runs is counted once for a backend, however many of its agents
// are that backend's.
func (e *Engine) room(backends ...string) int {
	n := e.maxParallel() - e.taken()
	for _, backend := range backends {
		limit, ok := e.MaxPerBackend[backend]
		if !ok || backend == "" {
			continue
		}
		on := 0
		for _, s := range e.running {
			if slices.Contains(s.backends, backend) {
				on++
			}
		}
		n = min(n, limit-on)
	}
	return n
}

// canStart says whether a decision's step can start now. A decision that is
// not a step always can: it moves lanes, or ends the run.
func (e *Engine) canStart(d *analyzer.Decision) bool {
	if !working(d.NextAction) {
		return true
	}
	if d.NextAction == ActionMerge {
		return !e.merging()
	}
	return e.room(e.backendsOf(d)...) > 0
}

// Steps are the steps that run, the oldest first.
func (e *Engine) Steps() []StepInfo {
	steps := make([]StepInfo, 0, len(e.running))
	for _, s := range e.running {
		d := s.decision
		steps = append(steps, StepInfo{Action: d.NextAction, Issue: d.IssueNumber, PR: d.PRNumber, Merge: d.MergeIssue, Since: s.since})
	}
	sort.Slice(steps, func(i, j int) bool {
		if !steps[i].Since.Equal(steps[j].Since) {
			return steps[i].Since.Before(steps[j].Since)
		}
		return steps[i].Issue < steps[j].Issue
	})
	return steps
}

func (e *Engine) stepsChanged() {
	if e.OnSteps != nil {
		e.OnSteps(e.Steps())
	}
}

// Run runs the workflow until it ends, and says why it ended: one of the
// analyzer's reasons, EndComplete, or EndInterrupted when ctx is done. An
// error is one the run cannot go on from (the event log refused a move); the
// reason then says how it is reported. A run that is to end lets the steps
// that run end first: what they did is written.
func (e *Engine) Run(ctx context.Context) (string, error) {
	// Every model call of the run is recorded in the project (package
	// calls).
	if calls.RootOf(ctx) == "" {
		ctx = calls.In(ctx, e.Root)
	}
	ctx = calls.Default(ctx, calls.For{Source: calls.SourceEngine})
	ended := make(chan stepEnd)
	e.running = map[int]step{}
	defer func() { e.running = nil }()
	every := e.Poll
	if every <= 0 {
		every = 2 * time.Second
	}
	poll := time.NewTicker(every)
	defer poll.Stop()
	var end string
	var failure error
	stop := func(reason string, err error) {
		if end != "" {
			return
		}
		if ctx.Err() != nil {
			reason, err = EndInterrupted, nil
		}
		end, failure = reason, err
		if n := e.busy(); n > 0 {
			e.logf("the run ends (%s) once the %d step(s) that run end%s", reason, n, errorOf(err))
		}
	}
	again := true
	for {
		if end == "" && again {
			if ctx.Err() != nil {
				stop(EndInterrupted, nil)
			} else if reason, err := e.round(ctx, ended); reason != "" || err != nil {
				stop(reason, err)
			}
		}
		again = true
		if e.busy() == 0 {
			if end == "" {
				return "error_exit", fmt.Errorf("the round started nothing, and no step runs")
			}
			return end, failure
		}
		select {
		case r := <-ended:
			s := e.running[r.issue]
			delete(e.running, r.issue)
			e.stepsChanged()
			switch {
			case s.stopped:
				// A person stopped it: what it ended with is no failure.
				if r.err != nil && ctx.Err() == nil {
					e.logf("#%d: its step was stopped (%v)", r.issue, r.err)
				}
				if err := e.afterStop(ctx, s, r.issue); err != nil {
					stop("error_exit", err)
				}
			case r.err != nil:
				stop("error_exit", r.err)
			}
			// What the step's agents used may reach its lane's budget.
			if err := e.laneBudget(ctx, r.issue); err != nil {
				stop("error_exit", err)
			}
			// And its work may look wrong (anomaly.go).
			if err := e.laneAnomalies(ctx, r.issue, s); err != nil {
				stop("error_exit", err)
			}
		case <-poll.C:
			// A command that moved a lane may let a step start: the round
			// is done now. One that changed nothing waits on.
			again = e.takeCommands(ctx, inLoop, nil)
		}
	}
}

// inLoop says whether the run's loop takes a command: all but the stops.
func inLoop(kind string) bool { return !isStop(kind) }

func errorOf(err error) string {
	if err == nil {
		return ""
	}
	return ": " + err.Error()
}

// round reconciles, and starts every step that can start. It says the run's
// end when a decision ends it; "" when the run waits for the steps that run.
func (e *Engine) round(ctx context.Context, ended chan<- stepEnd) (string, error) {
	// What a person did on GitHub since the last step is taken in first,
	// then what they asked of the engine: a ticket opened since the last
	// run has a lane by then.
	if err := e.Reconcile(ctx); err != nil {
		return analyzer.ReasonGitHubAPIError, err
	}
	e.takeCommands(ctx, inLoop, nil)
	if d := e.Analyzer.Precheck(); d != nil {
		e.logf("next: %s%s", d.NextAction, describe(d))
		return e.decided(ctx, d)
	}
	// What the run's agents used may reach its budget: no agent starts, and
	// what runs ends; the merge queue, first of the lanes in hand, goes on
	// merging what was approved, which spends nothing (design.md §5.10). The
	// round decides as ever: the run ends for its budget where an agent would
	// start, and as it would (all done, a ticket for a person) where none
	// would.
	spent := e.runBudget()
	if spent != "" && !e.budgetSaid {
		e.budgetSaid = true
		e.logf("the run's budget is reached: %s", spent)
	}
	r := &roundState{mergeable: e.mergeability()}
	for {
		d, err := e.decide(ctx, r)
		if err != nil {
			return analyzer.ReasonGitHubAPIError, err
		}
		if d == nil {
			if e.busy() == 0 {
				return "error_exit", fmt.Errorf("no step can start, and none runs")
			}
			return "", nil
		}
		e.logf("next: %s%s", d.NextAction, describe(d))
		if !working(d.NextAction) {
			// A decision that hands one lane to a person stops that lane
			// alone: the round goes on (design.md §6, task 2.4).
			if d.NextAction == analyzer.ActionNone {
				moved, err := e.settle(ctx, d)
				if err != nil {
					return "error_exit", err
				}
				if moved {
					r.picked = false
					continue
				}
			}
			return e.decided(ctx, d)
		}
		if spent != "" && spends(d.NextAction) {
			e.logf("it does not start: the run's budget is reached")
			return e.decided(ctx, &analyzer.Decision{NextAction: analyzer.ActionNone, ExitReason: EndBudget})
		}
		if err := e.start(ctx, d, ended); err != nil {
			return "error_exit", err
		}
	}
}

// spends says whether a step runs an agent: the Worker (who writes, or
// resolves a conflict) or the reviewer. Reading a Worker's result and the
// merge do not.
func spends(action string) bool {
	return action == analyzer.ActionDispatchWorker || action == analyzer.ActionReviewPR
}

// decided acts on a decision that is not a step: it moves the lane it names,
// and ends the run as it says when no step runs. While steps run the run
// goes on, and waits for them.
func (e *Engine) decided(ctx context.Context, d *analyzer.Decision) (string, error) {
	end, err := e.Step(ctx, d)
	if err != nil {
		return "error_exit", err
	}
	if n := e.busy(); n > 0 {
		e.logf("%s: nothing new starts, and the %d step(s) that run go on", end, n)
		return "", nil
	}
	return e.forAPerson(end), nil
}

// decide is the next thing to do in a round: a step that can start now, or
// what was decided instead; nil when nothing more can start until a step
// that runs ends.
func (e *Engine) decide(ctx context.Context, r *roundState) (*analyzer.Decision, error) {
	if len(r.more) > 0 {
		d := r.more[0]
		r.more = r.more[1:]
		return d, nil
	}
	if r.picked {
		return nil, nil
	}
	if e.taken() >= e.maxParallel() {
		// The merge takes no slot: it starts when the slots are full.
		if d := e.queued(); d != nil && e.canStart(d) {
			return d, nil
		}
		return nil, nil
	}
	d := e.inHand(ctx, r.mergeable)
	if d != nil {
		return d, nil
	}
	r.picked = true
	picks, err := e.pick(ctx)
	if err != nil || len(picks) == 0 {
		return nil, err
	}
	r.more = picks[1:]
	return picks[0], nil
}

// start moves a lane to the work a decision starts, and runs the work on its
// own; ended is told when it ends.
func (e *Engine) start(ctx context.Context, d *analyzer.Decision, ended chan<- stepEnd) error {
	lane, work, err := e.begin(ctx, d)
	if err != nil {
		return err
	}
	if e.running == nil {
		e.running = map[int]step{}
	}
	// Each step can be stopped on its own: a person pauses or cancels its
	// lane, or holds its merge.
	stepCtx, stop := context.WithCancel(ctx)
	e.running[lane.Issue] = step{decision: *d, backends: e.backendsOf(d), since: e.clock(), stop: stop}
	e.stepsChanged()
	go func() {
		err := work(stepCtx, *lane)
		stop()
		ended <- stepEnd{issue: lane.Issue, err: err}
	}()
	return nil
}

// begin moves a lane to the work a decision starts, and says what does the
// work.
func (e *Engine) begin(ctx context.Context, d *analyzer.Decision) (*Lane, func(context.Context, Lane) error, error) {
	var l *Lane
	var err error
	switch {
	case d.NextAction == analyzer.ActionCheckResult:
		l, err = e.laneOf(d.IssueNumber)
		return l, e.checked, err
	case d.NextAction == ActionMerge:
		l, err = e.laneOf(d.IssueNumber)
		return l, e.merged, err
	case d.NextAction == analyzer.ActionReviewPR:
		l, err = e.toReview(ctx, d)
		return l, e.reviewed, err
	case d.NextAction == analyzer.ActionDispatchWorker && d.MergeIssue != "":
		l, err = e.toResolve(ctx, d)
		return l, e.resolved, err
	case d.NextAction == analyzer.ActionDispatchWorker:
		l, err = e.toImplement(ctx, d)
		return l, e.implemented, err
	}
	return nil, nil, fmt.Errorf("the engine has no step for %q", d.NextAction)
}

// lockedWriter is a writer that whatever runs at once writes to one write at
// a time: the engine's log, which the steps write to as well.
type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
	// tail, when set, keeps the last lines of each lane (triage.go).
	tail *laneTail
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.tail.write(p)
	return l.w.Write(p)
}

// prefixWriter writes each line it is given to w with prefix before it: the
// output of a Worker, among others that run at once. A line is written whole,
// once its end comes; Flush writes what is left of the last one.
type prefixWriter struct {
	mu     sync.Mutex
	w      io.Writer
	prefix string
	line   []byte
}

func newPrefixWriter(w io.Writer, prefix string) *prefixWriter {
	return &prefixWriter{w: w, prefix: prefix}
}

func (p *prefixWriter) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range b {
		p.line = append(p.line, c)
		if c == '\n' {
			if err := p.emit(); err != nil {
				return 0, err
			}
		}
	}
	return len(b), nil
}

// Flush writes what is left of the last line, with an end of its own.
func (p *prefixWriter) Flush() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.line) == 0 {
		return nil
	}
	p.line = append(p.line, '\n')
	return p.emit()
}

func (p *prefixWriter) emit() error {
	out := append([]byte(p.prefix), p.line...)
	p.line = p.line[:0]
	_, err := p.w.Write(out)
	return err
}

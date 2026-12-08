package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/agent"
	"github.com/silver2dream/ai-workflow-kit/internal/analyzer"
	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/guard"
	"github.com/silver2dream/ai-workflow-kit/internal/hostgit"
	"github.com/silver2dream/ai-workflow-kit/internal/sandbox"
	"github.com/silver2dream/ai-workflow-kit/internal/ticket"
)

// The engine runs the workflow in the Principal's place (design.md §5.1,
// task 1.6). It decides what to do next as the Principal's analyzer
// decides, in the same order, from its lanes where the analyzer reads
// labels: a lane at work, in review, to be reviewed again, to be resolved,
// waiting for a person, and only then the next ticket. What is decided
// before any lane is looked at (a stop, too many rounds, too many failures)
// and which tickets can start (their dependencies, a ticket that cannot be
// used, a run that is complete) it asks the analyzer itself; which of those
// a lane's paths keep off, and which wait for each other in a circle, it
// decides (schedule.go). Its decisions are the analyzer's (analyzer.Decision),
// so that the two can be compared (task 1.7). Lanes run side by side, as
// many as engine.max_parallel lets (parallel.go).

// Analyzer is what the engine asks the Principal's analyzer
// (*analyzer.Analyzer).
type Analyzer interface {
	Precheck() *analyzer.Decision
	Candidates(ctx context.Context, max int, skip analyzer.Skip, order analyzer.Order) (analyzer.Picks, error)
	PRNumber(issue int, body string) int
}

// Step does a lane's work and says where the lane goes. A zero transition
// is no move.
type Step func(ctx context.Context, lane Lane) (Transition, error)

// How a run ends, beside the analyzer's reasons.
const (
	EndComplete    = "all_tasks_complete"
	EndInterrupted = "interrupted"
)

// Engine runs the workflow of a project.
type Engine struct {
	Root     string
	Journal  *Journal
	GitHub   GitHub
	Analyzer Analyzer
	Names    config.Labels
	// MaxReviews bounds how often a pull request is reviewed again, and how
	// often its conflict is sent to be resolved (LimitsOf).
	MaxReviews int
	// Only limits the run to one ticket; 0 is every ticket.
	Only int
	// The steps: the implementer writes (ImplementStep, whose Check is
	// where a lane goes that an engine before this one left at it), the
	// reviewer reviews (ReviewStep), the resolver resolves (ResolveStep),
	// the merge queue merges (MergeStep).
	Implement, Check, Review, Resolve, Merge Step
	// Log is where the engine says what it does; nil is stderr.
	Log io.Writer
	// MaxParallel bounds the steps that run at once; 0 is 1 (one lane at a
	// time). MaxPerBackend bounds those of an agent backend; a backend it
	// does not name is bounded by MaxParallel alone. Backends are the
	// backends of the roles, which the steps are counted by.
	MaxParallel   int
	MaxPerBackend map[string]int
	Backends      Backends
	// OnSteps, when set, is told the steps that run whenever they change
	// (Serve keeps the run file with it); OnParallel, the number of steps at
	// once a person set for the run (set_parallel).
	OnSteps    func([]StepInfo)
	OnParallel func(int)
	// Poll is how often the run looks at its inbox while it waits for its
	// steps; 0 is two seconds.
	Poll time.Duration
	// Budget bounds what a lane's ticket and the run may spend (spend.go);
	// OnSpent, when set, is told the run's spend as it grows (Serve keeps
	// the run file with it).
	Budget  config.Budget
	OnSpent func(Spent)
	// Anomalies are the thresholds of the rules that pause a lane whose
	// work looks wrong (anomaly.go); the zero value checks none.
	Anomalies Anomalies
	// Shadow, when set, is asked before each step what the Principal's
	// analyzer would do with the tickets in hand, and the engine's decision
	// is compared with it (shadow.go, task 1.7).
	Shadow Shadow
	// Triage is asked what to do with a lane whose step ended with an error
	// the step has no move for (triage.go); nil hands such a lane to a
	// person.
	Triage *Triage

	now func() time.Time
	// logMu keeps what the run and its inbox say from running into each
	// other (Serve takes commands while a step runs).
	logMu sync.Mutex
	// open are the open tickets, as the last reconciliation read them: their
	// blocks say what each holds and waits for.
	open []Ticket
	// running are the steps that run, by lane: only the run's loop reads
	// and changes them (parallel.go).
	running map[int]step
	// over says the run has ended: a command taken then finds no run.
	over bool
	// spendMu keeps the spends the steps record side by side apart;
	// runSpent is what the run's agents used.
	spendMu  sync.Mutex
	runSpent Spent
	// budgetSaid says the run's budget was said to be reached.
	budgetSaid bool
	// spiked are the lanes a run of whose agents used far more than such
	// runs usually do, until their step ends (anomaly.go); under spendMu.
	spiked map[int]spike
	// made are the steps New made: each tells the engine what its agents
	// used.
	made struct {
		implement *ImplementStep
		review    *ReviewStep
		resolve   *ResolveStep
		merge     *MergeStep
	}
	// sandbox is the containers of the agents, with isolation: container.
	sandbox *sandbox.Sandbox
	// screen is the project's classifier, which the steps ask about what
	// their agents are to read; nil where the project turned it off.
	screen *Screen
	// tail keeps the last lines the log has of each lane's step, for the
	// triage of the step's error; wait waits before a step is done again (a
	// test's does not).
	tail *laneTail
	wait func(ctx context.Context, d time.Duration) error
}

// newSandbox makes the containers of a project's agents; a test makes its
// own.
var newSandbox = sandbox.New

// hardenGit holds the git this process starts to the settings of container
// mode (no hooks, no file-system monitor, no look into submodules): what
// the engine's git does in a worktree an agent wrote runs nothing the agent
// wrote (design.md §5.8, 3.3e). A test leaves its own process as it is.
var hardenGit = hostgit.Harden

// containerModeError is the error of a run whose agents are to run in
// containers and cannot: what is missing, and the way to run without them.
func containerModeError(err error) error {
	return fmt.Errorf("the agents run in containers, which cannot start: %w. Or, %s", err, config.HostHint)
}

// Close closes the engine's journal, the files of its agents' containers'
// proxy, and its classifier's container.
// forLane is ctx with a lane's ticket for its scope: what the guard reads,
// masks and stops of a step's work (what it writes to GitHub, what its
// agents are given) is on record with that ticket.
func (e *Engine) forLane(ctx context.Context, lane Lane) context.Context {
	return guard.WithScope(ctx, guard.Scope{StateRoot: e.Root, Issue: lane.Issue})
}

func (e *Engine) Close() error {
	err := e.Journal.Close()
	if e.sandbox != nil {
		err = errors.Join(err, e.sandbox.Close())
	}
	// What this process added to the checks of what it writes to GitHub
	// ends with the run.
	guard.SetOutbound(nil)
	return err
}

// Options are what `awkit run` gives the engine.
type Options struct {
	Root string
	Only int
	Log  io.Writer
	// Shadow compares each decision with the Principal's analyzer's
	// (AWKIT_ENGINE=shadow).
	Shadow bool
}

// New is the engine of a project, with its steps.
func New(opts Options) (*Engine, error) {
	cfg, err := config.Load(opts.Root)
	if err != nil {
		return nil, err
	}
	// The agents' settings: the roles' defaults, the project's on them.
	agents, err := agent.FromConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", config.Path(""), err)
	}
	implementer, reviewer, resolver := agents.Implementer, agents.Reviewer, agents.Resolver
	journal, err := OpenJournal(opts.Root)
	if err != nil {
		return nil, err
	}
	a := analyzer.New(opts.Root, cfg)
	if opts.Only > 0 {
		a.LimitTo(opts.Only)
	}
	limits := LimitsOf(cfg)
	gh := NewGitHub(cfg.GitHub.Labels.Task, 30*time.Second)
	// The run and its steps write to one log, one write at a time.
	var log io.Writer = os.Stderr
	if opts.Log != nil {
		log = opts.Log
	}
	tail := &laneTail{}
	log = &lockedWriter{w: log, tail: tail}
	// The roles with no tools may be asked through the project's providers
	// (design.md §5.5, 5.1); they run on this computer in container mode
	// too.
	inner := agent.NewRunner()
	if err := inner.UseProviders(cfg); err != nil {
		journal.Close()
		return nil, err
	}
	var runner AgentRunner = inner
	var box *sandbox.Sandbox
	if cfg.InContainers() {
		// The agents with tools run in containers of their dispatch
		// (design.md §5.8); the image must be built and docker answer, or
		// the run does not start.
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		if err = hardenGit(ctx); err != nil {
			cancel()
			journal.Close()
			return nil, containerModeError(err)
		}
		box, err = newSandbox(ctx, sandbox.Options{Root: opts.Root, Cfg: cfg, Log: func(format string, args ...any) {
			fmt.Fprintf(log, "[engine] "+format+"\n", args...)
		}})
		cancel()
		if err != nil {
			journal.Close()
			return nil, containerModeError(err)
		}
		runner = &sandbox.Runner{Inner: inner, Sandbox: box}
		// The volumes of lanes that ended while no engine was there to
		// remove them: their caches, and their worktrees' where those are
		// in volumes.
		sweep, cancel := context.WithTimeout(context.Background(), time.Minute)
		swept, err := box.SweepCaches(sweep, func(issue int) bool {
			l := journal.Lane(issue)
			return l != nil && !l.State.Terminal()
		})
		cancel()
		if err != nil {
			fmt.Fprintf(log, "[engine] the volumes of lanes that ended were not all removed: %v\n", err)
		} else if len(swept) > 0 {
			fmt.Fprintf(log, "[engine] removed %d volume(s) of lanes that ended\n", len(swept))
		}
		who := "the implementer, the reviewer, the resolver"
		if cfg.Review.JiTTest.IsEnabled() {
			who += ", the tester"
		}
		fmt.Fprintf(log, "[engine] %s and the engine's tests run in containers of %s\n", who, box.Image())
	} else {
		// Said at every start: what the project chose, and what it gave up.
		fmt.Fprintln(log, "[engine] "+config.HostReminder)
	}
	// The engine's implementer writes the tickets (design.md §5.8, 3.3c and
	// 3.3d), as agents.implementer sets it and within the times of git and
	// gh (timeouts); the Worker is the Principal's.
	implement := &ImplementStep{Root: opts.Root, GitHub: gh, Agents: runner, Profile: implementer, Log: log, Verify: hostVerify,
		GitTimeout: time.Duration(cfg.Timeouts.GitSeconds) * time.Second, GHTimeout: time.Duration(cfg.Timeouts.GHSeconds) * time.Second}
	// The review, and the tests another agent writes for it where the
	// project turns them on (review.jittest; design.md §5.8, 3.3f).
	review := &ReviewStep{Root: opts.Root, Agents: runner, Profile: reviewer, Log: log,
		Tester:    agents.Tester,
		Written:   WrittenTests{Enabled: cfg.Review.JiTTest.IsEnabled(), Max: cfg.Review.JiTTest.MaxTests, Redos: cfg.Review.JiTTest.Redos()},
		Protected: []string{cfg.BaseBranch(), cfg.Git.ReleaseBranch}}
	resolve := &ResolveStep{Root: opts.Root, Agents: runner, Profile: resolver}
	merge := &MergeStep{Root: opts.Root, Log: log}
	if box != nil {
		// The engine's tests, and the implementer's setup and checks, run
		// in the lane's verify container.
		review.test, merge.test = containerTests(box), containerTests(box)
		implement.Verify = containerVerify(box)
		// Where the lanes' containers work in volumes (Windows), what the
		// worktree's file system cannot hold of a file is staged from them.
		implement.Staged, resolve.Staged = box.Staged, box.Staged
	}
	e := &Engine{
		Root: opts.Root, Journal: journal,
		GitHub: gh, Analyzer: a,
		Names: cfg.GitHub.Labels, MaxReviews: limits.Reviews, Only: opts.Only,
		Implement: implement.Implement, Check: implement.Check, Review: review.Review, Resolve: resolve.Resolve, Merge: merge.Merge,
		Log:         log,
		MaxParallel: cfg.Engine.MaxParallel, MaxPerBackend: cfg.Engine.MaxPerBackend, Budget: cfg.Engine.Budget, Anomalies: AnomaliesOf(cfg.Engine.Anomalies),
		Backends: Backends{Implementer: implementer.Backend, Reviewer: reviewer.Backend, Resolver: resolver.Backend},
		sandbox:  box,
		tail:     tail,
	}
	// The triage of a step's error (design.md §11, 5.3): an agent with no
	// tools, on this computer in container mode too.
	e.Triage = &Triage{Runner: runner, Profile: agents.Triage, Max: cfg.Engine.Triage.Limit(), Spent: e.spend}
	if review.Written.Enabled {
		// A review runs the tester first: it is a step of its backend too.
		e.Backends.Tester = agents.Tester.Backend
	}
	// What each run of an agent uses is told to the engine as it ends.
	implement.Spent, review.Spent, resolve.Spent = e.spend, e.spend, e.spend
	e.made.implement, e.made.review, e.made.resolve, e.made.merge = implement, review, resolve, merge
	// The project's classifier (guardrails.injection): the steps ask it
	// about what their agents are to read. One that cannot be asked is said
	// before any ticket is touched.
	e.screen, err = NewScreen(ScreenOptions{Root: opts.Root, Cfg: cfg, Runner: runner, Implementer: implementer, Reviewer: reviewer,
		Spent: e.judged, Logf: e.logf})
	if err != nil {
		e.Close()
		return nil, err
	}
	implement.Screen, review.Screen, resolve.Screen = e.screen, e.screen, e.screen
	// The readers of the run's output (design.md §9.4): the moderator of
	// the product's content, asked by the review, and what is masked in the
	// texts this process writes to GitHub from here on.
	readers, err := NewReaders(ReaderOptions{Root: opts.Root, Cfg: cfg, Runner: runner, Implementer: implementer, Reviewer: reviewer, Spent: e.judged, Logf: e.logf})
	if err != nil {
		e.Close()
		return nil, err
	}
	review.Moderation, review.Holds = readers.Moderation, readers.Holds
	guard.SetOutbound(&guard.Outbound{Reader: readers.Personal})
	// How a step's error is triaged is said at every start, as what reads
	// what the agents are given is.
	if e.Triage.Max > 0 {
		model := agents.Triage.Model
		if model == "" {
			model = "its own model"
		}
		e.logf("a step that ends with an error the engine has no move for is triaged (%s, %s), with no tools: its ticket alone is done again, sent back, or left to you, %d time(s) a ticket at most (engine.triage.max)",
			agents.Triage.Backend, model, e.Triage.Max)
	} else {
		e.logf("engine.triage.max is 0: a ticket whose step ends with an error the engine has no move for waits for you, and no triage is asked")
	}
	if opts.Shadow {
		e.Shadow = NewShadow(opts.Root, cfg, opts.Only, analyzer.NewGitHubClient(30*time.Second))
	}
	// A review is independent when another model makes it (design.md §9.4).
	if reviewer.Backend == implementer.Backend && reviewer.Model != "" && reviewer.Model == implementer.Model {
		e.logf("the reviewer is the same model as the implementer (%s %s): its review is less independent; agents.reviewer sets another", reviewer.Backend, reviewer.Model)
	}
	// So are the tests written of a change as a second check.
	if tester := agents.Tester; review.Written.Enabled && tester.Backend == implementer.Backend && tester.Model != "" && tester.Model == implementer.Model {
		e.logf("the tester is the same model as the implementer (%s %s): its tests are a weaker second check; agents.tester sets another", tester.Backend, tester.Model)
	}
	return e, nil
}

func (e *Engine) logf(format string, args ...any) {
	e.logMu.Lock()
	defer e.logMu.Unlock()
	w := e.Log
	if w == nil {
		w = os.Stderr
	}
	fmt.Fprintf(w, "[engine] "+format+"\n", args...)
}

func (e *Engine) clock() time.Time {
	if e.now != nil {
		return e.now().UTC()
	}
	return time.Now().UTC()
}

func describe(d *analyzer.Decision) string {
	s := ""
	if d.IssueNumber > 0 {
		s += fmt.Sprintf(" #%d", d.IssueNumber)
	}
	if d.PRNumber > 0 {
		s += fmt.Sprintf(" (PR #%d)", d.PRNumber)
	}
	if d.MergeIssue != "" {
		s += " to resolve its " + d.MergeIssue
	}
	if d.ExitReason != "" {
		s += ": " + d.ExitReason
	}
	return s
}

// Reconcile brings the lanes to what GitHub says (design.md §5.2). GitHub
// shows the lanes; what a person changes there is an instruction, not an
// error to put back:
//
//   - an open ticket without a lane is taken up where its labels left it (a
//     project the Principal's workflow ran, a ticket made since);
//   - a ticket that ended and is open again, with the task label, is done
//     again;
//   - a lane that waits for a person whose label the person took off goes
//     on, where the labels left it;
//   - needs-human-review put on a lane hands it to the person (P1: the run
//     stops, as the Principal's does; P2 pauses that lane only);
//   - a ticket closed by a person ends its lane: merged when its work is
//     known to have landed, cancelled otherwise; one that is no longer a
//     ticket (its task label taken off) is cancelled.
//
// Any other change to the labels is left as the person left it. A lane
// whose step runs is left alone: its own step changes its ticket's labels
// (the Worker labels it in-progress, then pr-ready), and the round after the
// step ends looks at it.
func (e *Engine) Reconcile(ctx context.Context) error {
	tickets, err := e.GitHub.Tickets(ctx)
	if err != nil {
		return err
	}
	sort.Slice(tickets, func(i, j int) bool { return tickets[i].Number < tickets[j].Number })
	e.open = tickets
	open := map[int]bool{}
	for _, t := range tickets {
		if e.Only != 0 && t.Number != e.Only {
			continue
		}
		open[t.Number] = true
		if e.runs(t.Number) {
			continue
		}
		l := e.Journal.Lane(t.Number)
		switch {
		case l == nil:
			in, ok := Infer(t.Labels, t.Closed, false, e.Names)
			if !ok {
				continue
			}
			tr := Transition{
				Issue: t.Number, To: in.State, Cause: CauseImported, Resolve: in.Resolve, Why: in.Why,
				PR: e.Analyzer.PRNumber(t.Number, t.Body), Note: "taken up where its labels left it", At: e.clock(),
			}
			if _, err := e.Journal.Record(tr); err != nil {
				return err
			}
		case l.State.Terminal():
			if _, err := e.record(ctx, Transition{Issue: l.Issue, From: l.State, To: Ready, Cause: CauseReopened, Note: "open again on GitHub, as a ticket", At: e.clock()}, true); err != nil {
				return err
			}
		default:
			if err := e.byPerson(ctx, *l, t); err != nil {
				return err
			}
		}
	}

	// The lanes whose ticket is no longer an open ticket.
	for _, l := range e.live() {
		if open[l.Issue] || e.runs(l.Issue) {
			continue
		}
		t, err := e.GitHub.Ticket(ctx, l.Issue)
		if err != nil {
			e.logf("#%d: it is not in the list of open tickets, and could not be read: %v", l.Issue, err)
			continue
		}
		tr := Transition{Issue: l.Issue, From: l.State, At: e.clock()}
		switch {
		case t.Closed && analyzer.KnownLanded(e.Root, l.Issue):
			tr.To, tr.Cause, tr.Note = Merged, CauseLanded, "closed on GitHub, its work landed"
		case t.Closed:
			tr.To, tr.Cause, tr.Note = Cancelled, CauseCancelled, "closed on GitHub"
		default:
			tr.To, tr.Cause, tr.Note = Cancelled, CauseCancelled, "no longer a ticket: its task label was taken off on GitHub"
		}
		if _, err := e.record(ctx, tr, true); err != nil {
			return err
		}
	}
	return nil
}

// byPerson moves a lane for what a person changed of its labels.
func (e *Engine) byPerson(ctx context.Context, l Lane, t Ticket) error {
	has := map[string]bool{}
	for _, label := range t.Labels {
		has[label] = true
	}
	stops := has[e.Names.NeedsHumanReview] || has[e.Names.WorkerFailed]
	switch {
	case l.State == NeedsYou && !stops:
		// The person took the label off: the lane goes on from where the
		// labels say. A lane that waits for a person has only its task
		// label: it goes back to the step that stopped it, as a resume
		// takes it.
		in, ok := Infer(t.Labels, false, false, e.Names)
		if !ok {
			return nil
		}
		to := in.State
		if to == Ready {
			to, in.Resolve = releasedTo(l)
		}
		if !Allowed(NeedsYou, to, CauseReleased) {
			e.logf("#%d: its person's label is off, and its labels say %s, which a lane that waits for a person does not go to; it waits on", l.Issue, to)
			return nil
		}
		_, err := e.record(ctx, Transition{Issue: l.Issue, From: NeedsYou, To: to, Cause: CauseReleased, Resolve: in.Resolve, Note: "a person took its label off on GitHub", At: e.clock()}, true)
		return err
	case has[e.Names.NeedsHumanReview] && l.State != NeedsYou && l.State != AwaitingApproval && l.State != Paused:
		t := Transition{Issue: l.Issue, From: l.State, To: NeedsYou, Cause: CauseEscalated, Why: WhyPerson, Note: "a person marked it on GitHub", At: e.clock()}
		_, err := e.record(ctx, t, true)
		return err
	}
	return nil
}

// live are the lanes in the run that are not over, by issue number.
func (e *Engine) live() []Lane {
	var lanes []Lane
	for _, l := range e.Journal.Lanes() {
		if !l.State.Terminal() && (e.Only == 0 || l.Issue == e.Only) {
			lanes = append(lanes, l)
		}
	}
	sort.Slice(lanes, func(i, j int) bool { return lanes[i].Issue < lanes[j].Issue })
	return lanes
}

// resolving says whether a lane waits for, or is at, the resolution of its
// pull request, and of which kind.
func resolving(l Lane, kind string) bool {
	return (l.State == Resolving || (l.State == Implementing && l.Resolve != "")) && l.Resolve == kind
}

// Next is what to do next, as the analyzer would decide it (Decide), read
// from the lanes: the first thing a round does (parallel.go). With a shadow,
// the decision on the lanes is compared with the analyzer's on the labels
// (shadow.go).
func (e *Engine) Next(ctx context.Context) (*analyzer.Decision, error) {
	if d := e.Analyzer.Precheck(); d != nil {
		return d, nil
	}
	return e.decide(ctx, &roundState{mergeable: e.mergeability()})
}

// pick are the next tickets to start, as many as there is room for, as the
// analyzer finds the tickets that can start, past the ones the paths of a
// lane keep off (design.md §5.3); then what the analyzer decided instead,
// when it did. The tickets that wait for each other in a circle are handed
// to a person first, at every pick (task 2.4). With every ticket kept off and
// nothing in hand, the work waits for the lanes that hold the paths: the run
// ends for a person. None while steps run that leave no room, or that the
// tickets wait for.
func (e *Engine) pick(ctx context.Context) ([]*analyzer.Decision, error) {
	lanes := e.live()
	free := min(e.maxParallel()-taken(lanes), e.room(e.Backends.Implementer))
	if free < 1 {
		if e.busy() > 0 {
			// A slot comes free when a step ends.
			return nil, nil
		}
		// Every lane that takes a slot is in hand, and decided first.
		return nil, fmt.Errorf("no slot is free for a ticket to start, and no lane in hand was decided (%d take a slot)", taken(lanes))
	}
	// Tickets that wait for each other in a circle can never start: they
	// are handed to a person before any ticket is picked.
	if err := e.circles(ctx); err != nil {
		return nil, err
	}
	paths := map[int][]string{}
	waits := map[int][]int{}
	for _, t := range e.open {
		paths[t.Number] = pathsOfBody(t.Body)
		waits[t.Number] = nil
		if meta, found, err := ticket.Parse(t.Body); err == nil && found {
			waits[t.Number] = meta.DependsOn
		}
	}
	// The person's order of the tickets, handed down what they wait for
	// (design.md §5.9).
	order := ranks(waits, func(issue int) rank { return rankOf(e.Journal.Lane(issue)) })
	var holds []hold
	for _, l := range lanes {
		if holdsPaths(l) {
			// A lane whose ticket is not open is taken for one that holds
			// every file: reconciliation ends it before it is let go.
			holds = append(holds, hold{Issue: l.Issue, Paths: paths[l.Issue]})
		}
	}
	keptBy := map[int]int{}
	picks, err := e.Analyzer.Candidates(ctx, free, func(issue int, meta ticket.Meta, found bool) bool {
		// A lane in the engine's hands is not a ticket to start, whatever
		// GitHub shows: one whose step runs (its Worker labels it in-progress
		// only once it is at work), or one that waits for its turn.
		if !startable(e.Journal.Lane(issue)) {
			return true
		}
		paths := pathsOf(meta, found)
		if by := heldBy(holds, issue, paths); by != 0 {
			keptBy[issue] = by
			return true
		}
		// A ticket not passed over is picked: the ones picked with it keep
		// off what it may change.
		holds = append(holds, hold{Issue: issue, Paths: paths})
		return false
	}, func(a, b int) int {
		ra, ok := order[a]
		if !ok {
			ra = noRank
		}
		rb, ok := order[b]
		if !ok {
			rb = noRank
		}
		return ra.compare(rb)
	})
	if err != nil {
		return nil, err
	}
	for _, issue := range picks.Skipped {
		if by := keptBy[issue]; by != 0 {
			e.logf("#%d can start, and waits: #%d holds paths it may change", issue, by)
		}
	}
	if picks.Then == nil {
		if len(picks.Tickets) > 0 {
			return picks.Tickets, nil
		}
		if len(picks.Skipped) == 0 {
			return nil, fmt.Errorf("the analyzer found no ticket to start, and said nothing else")
		}
		if e.busy() > 0 {
			// They wait for the steps that run.
			return nil, nil
		}
		first := picks.Skipped[0]
		holder := keptBy[first]
		if holder == 0 {
			holder = first
		}
		return []*analyzer.Decision{{NextAction: analyzer.ActionNone, IssueNumber: holder, ExitReason: analyzer.ReasonNeedsHumanReview}}, nil
	}
	return append(picks.Tickets, picks.Then), nil
}

// startable says whether a ticket's lane lets it start: it has none, it
// waits to start (ready, to be done again, waiting for its dependencies), or
// it ended and the ticket is open again.
func startable(l *Lane) bool {
	return l == nil || l.State == Ready || l.State == Rework || l.State == Blocked || l.State.Terminal()
}

// circles hands the tickets that wait for each other in a circle to a
// person, and says so on each. What the open tickets wait for is read from
// their blocks: a closed ticket waits for nothing (it is done, or done again
// first), so no circle goes through it. Only a ticket that has not started
// is handed over: what it depends on decides when it starts, and one that
// started goes on to its merge, which breaks the circle.
func (e *Engine) circles(ctx context.Context) error {
	waits := map[int][]int{}
	for _, t := range e.open {
		meta, found, err := ticket.Parse(t.Body)
		if err != nil || !found {
			continue
		}
		waits[t.Number] = meta.DependsOn
	}
	for _, c := range Cycles(waits) {
		for _, issue := range c.Members {
			if (e.Only != 0 && issue != e.Only) || e.runs(issue) {
				continue
			}
			l := e.Journal.Lane(issue)
			if l != nil && (!startable(l) || l.State.Terminal()) {
				continue
			}
			var err error
			if l == nil {
				l, err = e.record(ctx, Transition{Issue: issue, To: Blocked, Cause: CauseOpened, Note: "it waits for tickets that are not done", At: e.clock()}, true)
				if err != nil {
					return err
				}
			}
			t := Transition{Issue: issue, From: l.State, To: NeedsYou, Cause: CauseEscalated, Why: WhyDependencyCycle, Note: c.Note(), At: e.clock()}
			if _, err := e.record(ctx, t, false); err != nil {
				return err
			}
		}
	}
	return nil
}

// inHand is what to do with the lanes in the workflow's hands: the head of
// the merge queue, then a lane at work, in review, to be reviewed again, to
// be resolved, in that order (the analyzer's LabelDecision, which has no
// queue). A lane whose step runs is passed over, and so is one whose step
// cannot start yet (a merge while another runs, a backend at its limit):
// with no step running, none is. A lane that waits for a person is no lane
// in hand: it stops alone (design.md §6, task 2.4), where the analyzer stops
// the run. nil is none in hand: the next ticket is picked.
func (e *Engine) inHand(ctx context.Context, mergeable Mergeability) *analyzer.Decision {
	if d := e.queued(); d != nil && e.canStart(d) {
		return d
	}
	// Of the lanes of one kind, the person's order first, then the number.
	lanes := e.live()
	byRank(lanes)
	first := func(match func(Lane) bool, decide func(*Lane) *analyzer.Decision) *analyzer.Decision {
		for i := range lanes {
			if e.runs(lanes[i].Issue) || !match(lanes[i]) {
				continue
			}
			if d := decide(&lanes[i]); e.canStart(d) {
				return d
			}
		}
		return nil
	}
	none := func(l *Lane, reason string) *analyzer.Decision {
		return &analyzer.Decision{NextAction: analyzer.ActionNone, IssueNumber: l.Issue, PRNumber: l.PR, ExitReason: reason}
	}

	// A Worker at work, or one an engine before this one left.
	if d := first(func(l Lane) bool { return l.State == Implementing && l.Resolve == "" }, func(l *Lane) *analyzer.Decision {
		return &analyzer.Decision{NextAction: analyzer.ActionCheckResult, IssueNumber: l.Issue}
	}); d != nil {
		return d
	}
	// A pull request to review. One that conflicts with its base is
	// resolved first: reviewing it would end in a merge that fails.
	if d := first(func(l Lane) bool { return l.State == Reviewing }, func(l *Lane) *analyzer.Decision {
		if l.PR == 0 {
			return none(l, analyzer.ReasonNeedsHumanReview)
		}
		if state, err := mergeable(ctx, l.PR); err == nil && state == "CONFLICTING" {
			if l.Attempts.Conflicts >= e.MaxReviews {
				return none(l, analyzer.ReasonNeedsHumanReview)
			}
			return &analyzer.Decision{NextAction: analyzer.ActionDispatchWorker, IssueNumber: l.Issue, PRNumber: l.PR, MergeIssue: analyzer.MergeIssueConflict}
		}
		return &analyzer.Decision{NextAction: analyzer.ActionReviewPR, IssueNumber: l.Issue, PRNumber: l.PR}
	}); d != nil {
		return d
	}
	// A review that could not be completed is tried again, as often as it
	// may be.
	if d := first(func(l Lane) bool { return l.State == ReviewRetry }, func(l *Lane) *analyzer.Decision {
		if l.PR == 0 {
			return none(l, analyzer.ReasonNeedsHumanReview)
		}
		if l.Attempts.Reviews >= e.MaxReviews {
			return none(l, analyzer.ReasonReviewMaxRetries)
		}
		return &analyzer.Decision{NextAction: analyzer.ActionReviewPR, IssueNumber: l.Issue, PRNumber: l.PR}
	}); d != nil {
		return d
	}
	// A pull request to resolve: a conflict, then one that is behind.
	for _, kind := range []string{ResolveConflict, ResolveRebase} {
		if d := first(func(l Lane) bool { return resolving(l, kind) }, func(l *Lane) *analyzer.Decision {
			if l.PR == 0 {
				return none(l, analyzer.ReasonNeedsHumanReview)
			}
			return &analyzer.Decision{NextAction: analyzer.ActionDispatchWorker, IssueNumber: l.Issue, PRNumber: l.PR, MergeIssue: kind}
		}); d != nil {
			return d
		}
	}
	return nil
}

// queued is what to do with the head of the merge queue: merge it. A lane
// the person holds is passed over (design.md §5.9). nil when the queue is
// empty, holds only lanes held, or its head's step runs.
func (e *Engine) queued() *analyzer.Decision {
	q := slices.DeleteFunc(queue(e.live()), func(l Lane) bool { return l.Hold })
	if len(q) == 0 || e.runs(q[0].Issue) {
		return nil
	}
	l := q[0]
	if l.PR == 0 {
		return &analyzer.Decision{NextAction: analyzer.ActionNone, IssueNumber: l.Issue, ExitReason: analyzer.ReasonNeedsHumanReview}
	}
	return &analyzer.Decision{NextAction: ActionMerge, IssueNumber: l.Issue, PRNumber: l.PR}
}

// Step does what a decision says. It says the run's end when the decision
// is one (a reason), and "" to go on.
func (e *Engine) Step(ctx context.Context, d *analyzer.Decision) (string, error) {
	switch d.NextAction {
	case analyzer.ActionAllComplete:
		return EndComplete, nil
	case analyzer.ActionNone:
		if _, err := e.settle(ctx, d); err != nil {
			return "", err
		}
		if d.ExitReason == "" {
			return analyzer.ActionNone, nil
		}
		return d.ExitReason, nil
	}
	lane, work, err := e.begin(ctx, d)
	if err != nil {
		return "", err
	}
	return "", work(ctx, *lane)
}

// checked reads the result of a lane's Worker.
func (e *Engine) checked(ctx context.Context, lane Lane) error {
	e.tail.begin(lane.Issue)
	t, err := e.Check(e.forLane(ctx, lane), lane)
	if err != nil {
		return e.failed(ctx, lane, StepCheck, err)
	}
	// The Worker's result tells a person what it hands them; a Worker that
	// left none does not.
	return e.apply(ctx, t, t.Why != WhyWorkerLost)
}

func (e *Engine) laneOf(issue int) (*Lane, error) {
	l := e.Journal.Lane(issue)
	if l == nil {
		return nil, fmt.Errorf("#%d has no lane", issue)
	}
	return l, nil
}

// move records a transition of a lane from where it is.
func (e *Engine) move(ctx context.Context, l *Lane, to State, cause Cause, note string) (*Lane, error) {
	t := Transition{Issue: l.Issue, From: l.State, To: to, Cause: cause, Note: note, At: e.clock()}
	return e.record(ctx, t, true)
}

// apply records what a step said, when it said to move.
func (e *Engine) apply(ctx context.Context, t Transition, told bool) error {
	if t.To == "" {
		return nil
	}
	_, err := e.record(ctx, t, told)
	return err
}

// record writes a transition to the event log, shows the lane on GitHub,
// and tells a person when it needs one and its step did not already.
func (e *Engine) record(ctx context.Context, t Transition, told bool) (*Lane, error) {
	lane, err := e.write(t)
	if err != nil {
		return nil, err
	}
	e.project(ctx, *lane)
	if lane.State == NeedsYou && !told {
		if err := e.GitHub.Comment(ctx, lane.Issue, needsYouComment(*lane, e.Names)); err != nil {
			e.logf("#%d: the comment that says why it needs a person could not be posted: %v", lane.Issue, err)
		}
	}
	if lane.State == AwaitingApproval && !told {
		if err := e.GitHub.Comment(ctx, lane.Issue, approvalComment(*lane, ownerReasons(e.Root, *lane), e.Names)); err != nil {
			e.logf("#%d: the comment that asks for its owner's approval could not be posted: %v", lane.Issue, err)
		}
	}
	return lane, nil
}

// dispatched records the implementer taking a lane. Its ticket is labeled
// in-progress by the caller (the Worker labeled it itself, 3.3c).
func (e *Engine) dispatched(l *Lane) (*Lane, error) {
	return e.write(Transition{Issue: l.Issue, From: l.State, To: Implementing, Cause: CauseDispatched, At: e.clock()})
}

// write writes a transition to the event log, and says it.
func (e *Engine) write(t Transition) (*Lane, error) {
	lane, err := e.Journal.Record(t)
	if err != nil {
		return nil, err
	}
	e.logf("#%d: %s → %s (%s)%s", t.Issue, show(t.From), t.To, t.Cause, noteOf(t.Note))
	if lane.State.Terminal() {
		e.dropCache(lane.Issue)
	}
	return lane, nil
}

func noteOf(note string) string {
	if note == "" {
		return ""
	}
	return ": " + note
}

// project brings a lane's ticket on GitHub to what the lane is. A failure is
// said and left: the next move projects again, and reconciliation looks.
func (e *Engine) project(ctx context.Context, lane Lane) {
	t, err := e.GitHub.Ticket(ctx, lane.Issue)
	if err != nil {
		e.logf("#%d: its labels could not be read: %v", lane.Issue, err)
		return
	}
	ops := Diff(lane, t.Labels, t.Closed, e.Names)
	if ops.Empty() {
		return
	}
	if err := e.GitHub.Edit(ctx, lane.Issue, ops); err != nil {
		e.logf("#%d: its labels could not be changed: %v", lane.Issue, err)
	}
}

// whyText says, for a person, why a lane needs them.
var whyText = map[string]string{
	WhyWorkerFailed:     "the implementer failed as often as it may",
	WhyNeedsHumanReview: "the workflow handed it to a person",
	WhyReviewMaxRetries: "the review could not be completed as often as it may be tried",
	WhyConflictRetries:  "the conflict of its pull request could not be resolved as often as it may be tried",
	WhyNoPR:             "its pull request cannot be found",
	WhyMergeBlocked:     "GitHub refused the merge",
	WhyGuardBlocked:     "a guardrail stopped what an agent was to read",
	WhyGuardOutput:      "a guardrail stopped what was to be written to GitHub",
	WhyInvalidTicket:    "its awk-ticket block cannot be used",
	WhyAgentRefused:     "an agent's backend cannot be held to its role's settings",
	WhyWorkerLost:       "its ticket says a Worker is at work on it, but none has left a result in the time a Worker may take",
	WhyDependencyCycle:  "the tickets it depends on go round in a circle",
	WhyPerson:           "a person marked it on GitHub",
	WhyDiffPolicy:       "its change, rebased in the merge queue, breaks the diff policy",
	WhyChecksStuck:      "the checks of its pull request did not start, or did not end, in the time they may take",
	WhyCheckRetries:     "the merge queue's checks failed on its change as often as they may",
	WhyMaintainer:       "a maintainer's review is open on its pull request, and nothing was pushed for it since",
	WhyBudget:           "its ticket's agents spent what its budget allows",
	WhyRounds:           "it was sent back to its implementer more often than the anomaly rule allows",
	WhyUsageSpike:       "a run of one of its agents used far more than such runs usually do",
	WhyGuardRepeated:    "one guard rule stopped or flagged what its agents did in step after step",
	WhyStepError:        "a step of it ended with an error the engine has no move for",
	WhyTriageSkip:       "the triage of a step's error proposes to leave the ticket out",
}

// WhyText says, for a person, why a lane needs them: what the engine's
// comment on the issue says.
func WhyText(why string) string {
	if text := whyText[why]; text != "" {
		return text
	}
	return why
}

func needsYouComment(l Lane, names config.Labels) string {
	why := whyText[l.Why]
	if why == "" {
		why = l.Why
	}
	label := names.NeedsHumanReview
	if l.Why == WhyWorkerFailed {
		label = names.WorkerFailed
	}
	return fmt.Sprintf("## AWK：這張工單需要你處理\n\n%s。\n\n%s\n\n處理好之後移除 `%s` 標籤，下一輪會接著做。細節在這台電腦的 `awkit events --issue %d`。",
		why, l.Note, label, l.Issue)
}

// settle moves the lane a decision to stop gave up on, when it gave up on
// one that is not already waiting for a person: a limit reached, a pull
// request that cannot be found, a ticket that cannot be used, one that
// waits for its dependencies. moved says whether it handed one to a person:
// then that lane alone stops, and the round goes on (design.md §6, task
// 2.4); a decision that hands none over is one the run stops on.
func (e *Engine) settle(ctx context.Context, d *analyzer.Decision) (moved bool, err error) {
	l := e.Journal.Lane(d.IssueNumber)
	if l == nil || l.State.Terminal() || l.State == NeedsYou || l.State == Paused {
		return false, nil
	}
	needsYou := func(why, note string) (bool, error) {
		t := Transition{Issue: l.Issue, From: l.State, To: NeedsYou, Cause: CauseEscalated, Why: why, Note: note, At: e.clock()}
		_, err := e.record(ctx, t, false)
		return err == nil, err
	}
	switch {
	case d.ExitReason == analyzer.ReasonReviewMaxRetries && l.State == ReviewRetry:
		return needsYou(WhyReviewMaxRetries, fmt.Sprintf("the review of PR #%d was tried %d times", l.PR, l.Attempts.Reviews))
	case d.ExitReason == analyzer.ReasonNeedsHumanReview && l.PR == 0 && slices.Contains([]State{Reviewing, ReviewRetry, Resolving, Queued}, l.State):
		return needsYou(WhyNoPR, "the lane's pull request is not known")
	case d.ExitReason == analyzer.ReasonNeedsHumanReview && l.State == Reviewing:
		return needsYou(WhyConflictRetries, fmt.Sprintf("PR #%d still conflicts with its base after %d resolutions", l.PR, l.Attempts.Conflicts))
	case d.ExitReason == analyzer.ReasonInvalidTicket:
		return needsYou(WhyInvalidTicket, "the analyzer says the ticket cannot be used; its comment on the issue says why")
	case d.ExitReason == analyzer.ReasonNeedsHumanReview && (l.State == Ready || l.State == Rework):
		// The analyzer handed the ticket to a person (and told them).
		t := Transition{Issue: l.Issue, From: l.State, To: NeedsYou, Cause: CauseEscalated, Why: WhyNeedsHumanReview, At: e.clock()}
		_, err := e.record(ctx, t, true)
		return err == nil, err
	case d.ExitReason == analyzer.ReasonBlockedByDependencies && l.State == Ready:
		// Every ticket waits for another: no lane is handed to a person,
		// and asking again would find the same.
		_, err := e.move(ctx, l, Blocked, CauseBlocked, "it waits for a ticket it depends on")
		return false, err
	}
	return false, nil
}

// forAPerson is how a run ends that has nothing more to do, or stops on a
// lane that waits already: for a person, when lanes wait for one
// (needs_human_review; worker_failed when each of them is a Worker that
// failed as often as it may). A lane that waits for a person needs them,
// paused or waiting for their approval as well. The run's own stops (a stop,
// its limits, GitHub) are as they are.
func (e *Engine) forAPerson(end string) string {
	switch end {
	case EndComplete, analyzer.ReasonNoActionableTasks, analyzer.ReasonBlockedByDependencies,
		analyzer.ReasonNeedsHumanReview, analyzer.ReasonWorkerFailed, analyzer.ReasonReviewMaxRetries, analyzer.ReasonInvalidTicket:
	default:
		return end
	}
	reason := ""
	for _, l := range e.live() {
		switch {
		case l.State == NeedsYou && l.Why == WhyWorkerFailed:
			reason = analyzer.ReasonWorkerFailed
		case l.State == NeedsYou, l.State == Paused, l.State == AwaitingApproval, l.State == Queued && l.Hold:
			return analyzer.ReasonNeedsHumanReview
		}
	}
	if reason != "" {
		return reason
	}
	return end
}

// toImplement dispatches a ticket the analyzer picked to the Worker.
func (e *Engine) toImplement(ctx context.Context, d *analyzer.Decision) (*Lane, error) {
	l := e.Journal.Lane(d.IssueNumber)
	var err error
	switch {
	case l == nil:
		l, err = e.record(ctx, Transition{Issue: d.IssueNumber, To: Ready, Cause: CauseOpened, At: e.clock()}, true)
	case l.State.Terminal():
		// Closed without its work landing: the analyzer opened it again.
		l, err = e.move(ctx, l, Ready, CauseReopened, "closed without its work landing")
	case l.State == Blocked:
		l, err = e.move(ctx, l, Ready, CauseUnblocked, "")
	}
	if err != nil {
		return nil, err
	}
	if l.State != Ready && l.State != Rework {
		return nil, fmt.Errorf("lane #%d is %s: the analyzer picked it as a ticket to write", l.Issue, l.State)
	}
	l, err = e.dispatched(l)
	if err == nil {
		e.project(ctx, *l)
	}
	return l, err
}

// implemented has the implementer write a ticket it was dispatched.
func (e *Engine) implemented(ctx context.Context, lane Lane) error {
	e.tail.begin(lane.Issue)
	t, err := e.Implement(e.forLane(ctx, lane), lane)
	if err != nil {
		return e.failed(ctx, lane, StepImplement, err)
	}
	return e.apply(ctx, t, true)
}

// toReview brings a lane to its pull request's review.
func (e *Engine) toReview(ctx context.Context, d *analyzer.Decision) (*Lane, error) {
	l, err := e.laneOf(d.IssueNumber)
	if err != nil {
		return nil, err
	}
	if l.State == ReviewRetry {
		return e.move(ctx, l, Reviewing, CauseReviewRetried, "")
	}
	return l, nil
}

// reviewed has a lane's pull request reviewed.
func (e *Engine) reviewed(ctx context.Context, lane Lane) error {
	e.tail.begin(lane.Issue)
	t, err := e.Review(e.forLane(ctx, lane), lane)
	if err != nil {
		return e.failed(ctx, lane, StepReview, err)
	}
	// The review's own decision (reviewer.SubmitReview) comments when it
	// hands a ticket to a person; the review step does not, nor does it say
	// why a change waits for its owner.
	told := t.Why != WhyGuardBlocked && t.Why != WhyAgentRefused && t.To != AwaitingApproval
	return e.apply(ctx, t, told)
}

// toResolve sends a lane's pull request to be resolved.
func (e *Engine) toResolve(ctx context.Context, d *analyzer.Decision) (*Lane, error) {
	l, err := e.laneOf(d.IssueNumber)
	if err != nil {
		return nil, err
	}
	if l.State == Reviewing {
		t := Transition{Issue: l.Issue, From: Reviewing, To: Resolving, Cause: CauseConflicting, Resolve: d.MergeIssue, Note: "the pull request conflicts with its base", At: e.clock()}
		if l, err = e.record(ctx, t, true); err != nil {
			return nil, err
		}
	}
	if l.State == Resolving {
		return e.move(ctx, l, Implementing, CauseDispatched, "")
	}
	return l, nil
}

// resolved has a lane's pull request rebased, and its conflict resolved.
func (e *Engine) resolved(ctx context.Context, lane Lane) error {
	e.tail.begin(lane.Issue)
	t, err := e.Resolve(e.forLane(ctx, lane), lane)
	if err != nil {
		return e.failed(ctx, lane, StepResolve, err)
	}
	return e.apply(ctx, t, false)
}

// merged has the pull request at the head of the merge queue merged.
func (e *Engine) merged(ctx context.Context, lane Lane) error {
	if lane.State != Queued {
		return fmt.Errorf("lane #%d is %s: the merge queue merges a lane in it", lane.Issue, lane.State)
	}
	e.tail.begin(lane.Issue)
	t, err := e.Merge(e.forLane(ctx, lane), lane)
	if err != nil {
		return e.failed(ctx, lane, StepMerge, err)
	}
	// The maintainers' gate says on the issue why it holds the pull
	// request; the queue's other stops do not.
	return e.apply(ctx, t, t.Why == WhyMaintainer)
}

package engine

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/agent"
	"github.com/silver2dream/ai-workflow-kit/internal/analyzer"
	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/guard"
	"github.com/silver2dream/ai-workflow-kit/internal/hooks"
	"github.com/silver2dream/ai-workflow-kit/internal/lanenote"
	"github.com/silver2dream/ai-workflow-kit/internal/reviewer"
	"github.com/silver2dream/ai-workflow-kit/internal/rules"
	"github.com/silver2dream/ai-workflow-kit/internal/ticket"
	"github.com/silver2dream/ai-workflow-kit/internal/trace"
	"github.com/silver2dream/ai-workflow-kit/internal/worker"
)

// The engine's own implementer (design.md §5.8, 3.3c): the ticket's
// change written by the implementer on the agent runtime, in its container
// with isolation: container, then checked, verified, committed, pushed and
// opened as a pull request by the engine. It writes a ticket as the
// Worker does (worker.Target and the rest): the same worktree and branch,
// what the prompt is made of, the checks of the change, the commit and the
// pull request.

//go:embed implement_instructions.md
var implementInstructions string

// implementSchema is the implementer's answer: done, nothing to change, or
// cannot (a person decides).
const implementSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["result", "summary", "reason"],
  "properties": {
    "result": {"type": "string", "enum": ["done", "nothing_to_change", "cannot"]},
    "summary": {"type": "string", "description": "what you changed and how you checked it, or where the ticket is done already"},
    "reason": {"type": "string", "description": "for cannot: what a person has to decide or change; otherwise empty"}
  }
}`

// The implementer's answers.
const (
	ImplementDone            = "done"
	ImplementNothingToChange = "nothing_to_change"
	ImplementCannot          = "cannot"
)

// implementAnswer is an implementer's answer, as implementSchema has it.
type implementAnswer struct {
	Result  string `json:"result"`
	Summary string `json:"summary"`
	Reason  string `json:"reason"`
}

// maxFeedback is the most of what the engine's checks said of an attempt
// that the next attempt is given.
const maxFeedback = 8000

// ImplementStep writes the ticket of a lane dispatched to implement it.
type ImplementStep struct {
	Root string
	// GitHub is where the ticket is read.
	GitHub GitHub
	// Agents runs the implementer, with Profile as its settings.
	Agents  AgentRunner
	Profile agent.Profile
	// Verify runs a command of the change's verification in the lane's
	// worktree, dir relative to it: in its verify container, or on this
	// computer.
	Verify func(ctx context.Context, issue int, worktree, dir, command string) (string, error)
	// Staged, when set, is called once the change is staged: where the
	// lane's containers work in a volume, it gives the staged files the
	// modes they have there and the worktree's file system cannot hold
	// (design.md §5.8, "設計（3.5）").
	Staged func(ctx context.Context, issue int, worktree string) error
	// Spent, when set, is told what each run of the implementer used.
	Spent func(Spend)
	// Tries is how many attempts the implementer has at a ticket before it
	// waits for a person (escalation.retry_count); 0 is the default's.
	Tries int
	// Older, when set, is told of a ticket written as an earlier awkit wrote
	// them (no awk-ticket block, or a block of schema 1) each time one is
	// handed to the implementer, with the event that says so: the reading
	// of such tickets is removed once none is left (design.md §7, §14).
	Older func(issue int, eventType string, data map[string]any)
	// Screen, when set, is the project's classifier: it is asked about what
	// the implementer is to read once the injection rules let it through
	// (screen.go).
	Screen *Screen
	// Log is where what the step says goes.
	Log io.Writer

	GHTimeout, GitTimeout, VerifyTimeout time.Duration

	// once sets the defaults: lanes are written side by side by one step.
	once sync.Once

	// Replaced in tests.
	now      func() time.Time
	learn    func(ctx context.Context, root string, timeout time.Duration, log io.Writer)
	inputs   func(ctx context.Context, root string, issue, pr int, ticket string, timeout time.Duration, lessons guard.Check) worker.ImplementerInputs
	worktree func(ctx context.Context, root string, issue int, t worker.Target, timeout time.Duration) (string, error)
	openPR   func(ctx context.Context, root, branch, base, title string, issue int, timeout time.Duration) (string, error)
	push     func(ctx context.Context, wt string, t worker.Target, timeout time.Duration) error
	hooks    func(ctx context.Context, event string, env map[string]string) error
}

func (s *ImplementStep) defaults() { s.once.Do(s.setDefaults) }

func (s *ImplementStep) setDefaults() {
	if s.GHTimeout == 0 {
		s.GHTimeout = time.Minute
	}
	if s.GitTimeout == 0 {
		s.GitTimeout = 5 * time.Minute
	}
	if s.Tries <= 0 {
		s.Tries = config.DefaultRetries + 1
	}
	if s.VerifyTimeout == 0 {
		// timeouts.verify_minutes, as the engine's other runs of the tests.
		s.VerifyTimeout = reviewer.GetReviewSettings(s.Root).TestTimeout
		if s.VerifyTimeout == 0 {
			s.VerifyTimeout = 10 * time.Minute
		}
	}
	// The implementer's role: its tools, and its time unless the project
	// gave one (timeouts.codex_minutes).
	s.Profile = agent.Defaults(agent.Implementer, s.Profile)
	if s.Log == nil {
		s.Log = os.Stderr
	}
	if s.now == nil {
		s.now = time.Now
	}
	if s.learn == nil {
		s.learn = reviewer.LearnBeforeDispatch
	}
	if s.inputs == nil {
		s.inputs = worker.GatherJudgedImplementerInputs
	}
	if s.worktree == nil {
		s.worktree = func(ctx context.Context, root string, issue int, t worker.Target, timeout time.Duration) (string, error) {
			info, err := t.Worktree(ctx, root, issue, timeout)
			if err != nil {
				return "", err
			}
			return info.WorktreeDir, nil
		}
	}
	if s.openPR == nil {
		s.openPR = worker.CreateOrFindPR
	}
	if s.push == nil {
		s.push = func(ctx context.Context, wt string, t worker.Target, timeout time.Duration) error {
			if t.RepoType == "submodule" {
				_, err := worker.PushSubmodule(ctx, wt, t.RepoPath, t.Branch, timeout)
				return err
			}
			return worker.GitPush(ctx, wt, t.Branch, timeout)
		}
	}
	if s.hooks == nil {
		s.hooks = func(ctx context.Context, event string, env map[string]string) error {
			cfg, err := analyzer.LoadConfig(config.Path(s.Root))
			if err != nil {
				return nil
			}
			return hooks.NewHookRunner(cfg.Hooks, s.Root, s.Log).Fire(ctx, event, env)
		}
	}
}

// writing is one dispatch of the implementer: the lane, its ticket and
// where it is written.
type writing struct {
	step   *ImplementStep
	lane   Lane
	ticket Ticket
	meta   *worker.TicketMetadata
	target worker.Target
	tree   laneTree
	// rel is the repo's folder in the worktree ("." for the root).
	rel string
	// prURL is the pull request the change was handed in with.
	prURL string
}

// Implement writes the ticket of a lane dispatched to implement it
// (Implementing, with nothing to resolve), and says where the lane goes.
func (s *ImplementStep) Implement(ctx context.Context, lane Lane) (Transition, error) {
	if lane.State != Implementing || lane.Resolve != "" {
		return Transition{}, fmt.Errorf("lane #%d is %s (resolve %q): the implementer writes a lane dispatched to implement it", lane.Issue, show(lane.State), lane.Resolve)
	}
	s.defaults()
	w := &writing{step: s, lane: lane, tree: newLaneTree(s.Root, lane.Issue, s.GitTimeout)}
	t, err := w.run(ctx)
	if ctx.Err() != nil {
		return Transition{}, ctx.Err()
	}
	if err != nil {
		return Transition{}, err
	}
	env := map[string]string{"AWK_ISSUE": strconv.Itoa(lane.Issue), "AWK_STATUS": hookStatus(t)}
	if w.prURL != "" {
		env["AWK_PR_URL"] = w.prURL
	}
	_ = s.hooks(ctx, "post_dispatch", env)
	if t.To == NeedsYou && t.Why == WhyWorkerFailed {
		// Its attempts are used up: the project's on_failure hook is told
		// why the last one failed, and how many there were.
		_ = s.hooks(ctx, "on_failure", map[string]string{
			"AWK_ISSUE":          strconv.Itoa(lane.Issue),
			"AWK_FAILURE_REASON": t.Note,
			"AWK_ATTEMPTS":       strconv.Itoa(lane.Attempts.Failures + 1),
		})
	}
	return t, nil
}

// hookStatus is how the post_dispatch hook is told how a dispatch ended, in
// the Worker's words where it had them (success, failed, blocked): a
// project's hook reads them.
func hookStatus(t Transition) string {
	switch {
	case t.To == Reviewing:
		return "success"
	case t.To == Completed:
		return "success_no_changes"
	case t.To == NeedsYou && (t.Why == WhyGuardBlocked || t.Why == WhyGuardOutput):
		return "blocked"
	case t.To == NeedsYou && t.Why != WhyWorkerFailed:
		return "needs_you"
	default:
		return "failed"
	}
}

// Check is where a lane goes that an engine before this one dispatched to
// its implementer and left: the implementer ran in that engine, and left
// nothing to read. The ticket is written again; a step that was stopped is
// no failure.
func (s *ImplementStep) Check(ctx context.Context, lane Lane) (Transition, error) {
	if lane.State != Implementing || lane.Resolve != "" {
		return Transition{}, fmt.Errorf("lane #%d is %s (resolve %q): only a lane dispatched to implement it is checked", lane.Issue, show(lane.State), lane.Resolve)
	}
	s.defaults()
	return Transition{Issue: lane.Issue, From: Implementing, To: Rework, Cause: CauseInterrupted,
		Note: "the engine that dispatched its implementer stopped before it ended: it is written again", At: s.now().UTC()}, nil
}

func (w *writing) move(to State, cause Cause, note string) Transition {
	return Transition{Issue: w.lane.Issue, From: Implementing, To: to, Cause: cause, Note: note, At: w.step.now().UTC()}
}

// failed is an attempt that did not hand in a change: written again, with
// what was found told to the next attempt; the engine counts the attempts
// (WorkerSteps.failed has the limit).
func (w *writing) failed(note, feedback string) Transition {
	if feedback == "" {
		feedback = note
	}
	keepFeedback(w.step.Root, w.lane.Issue, feedback)
	return w.unchecked(note)
}

// unchecked is an attempt that did not start, for a reason that is none of
// the implementer's: it is counted and made again as one that failed is,
// and what the engine's checks found of the attempt before it stays for the
// next one to be told.
func (w *writing) unchecked(note string) Transition {
	if w.lane.Attempts.Failures+1 >= w.step.Tries {
		t := w.move(NeedsYou, CauseEscalated, fmt.Sprintf("the implementer failed %d times: %s", w.step.Tries, note))
		t.Why = WhyWorkerFailed
		return t
	}
	return w.move(Rework, CauseImplementFail, note)
}

func (w *writing) needsYou(why, note string) Transition {
	t := w.move(NeedsYou, CauseEscalated, note)
	t.Why = why
	return t
}

func (w *writing) git(ctx context.Context, args ...string) (string, error) {
	return w.tree.git(ctx, args...)
}

// older says, and records, that the ticket is written as an earlier awkit
// wrote them: read from its text (no block), or with no paths and a medium
// risk (schema 1).
func (w *writing) older() {
	s := w.step
	say := func(eventType, line string, data map[string]any) {
		fmt.Fprintf(s.Log, "[#%d] %s\n", w.lane.Issue, line)
		if s.Older != nil {
			s.Older(w.lane.Issue, eventType, data)
		}
	}
	if w.meta.Legacy {
		say(trace.TypeDeprecatedPath, "the ticket has no "+ticket.Info+" block: it is read from its text, the old way",
			map[string]any{"path": "ticket without an awk-ticket block"})
	}
	if w.meta.Schema == ticket.SchemaV1 {
		say(trace.TypeTicketSchemaV1, "the ticket's "+ticket.Info+" block is schema 1: it names no paths, so it may change any file, and its risk is taken as medium",
			map[string]any{"removed": "in the second version after the one schema 2 came with"})
	}
}

func (w *writing) run(ctx context.Context) (Transition, error) {
	s := w.step
	ticket, err := s.GitHub.Ticket(ctx, w.lane.Issue)
	if err != nil {
		return w.failed("the ticket could not be read: "+err.Error(), ""), nil
	}
	w.ticket = ticket
	if w.meta, err = worker.ReadTicketMetadata(ticket.Body); err != nil {
		return w.needsYou(WhyInvalidTicket, "the ticket cannot be used: "+err.Error()), nil
	}
	w.older()
	if w.target, err = worker.TargetOf(s.Root, w.lane.Issue, ticket.Body, w.meta); err != nil {
		return w.needsYou(WhyInvalidTicket, "the ticket cannot be used: "+err.Error()), nil
	}
	w.rel = "."
	if w.target.RepoType != "root" {
		w.rel = filepath.ToSlash(filepath.Clean(w.target.RepoPath))
	}
	if err := s.hooks(ctx, "pre_dispatch", map[string]string{"AWK_ISSUE": strconv.Itoa(w.lane.Issue), "AWK_REPO": w.meta.Repo}); err != nil {
		return w.failed("the pre_dispatch hook stopped it: "+err.Error(), ""), nil
	}
	// Maintainers review on their own schedule: what they wrote since the
	// last look is taken in before the implementer's context is built.
	s.learn(ctx, s.Root, s.GHTimeout, s.Log)

	wt, err := s.worktree(ctx, s.Root, w.lane.Issue, w.target, s.GitTimeout)
	if err != nil {
		return w.failed("the worktree could not be made: "+err.Error(), ""), nil
	}
	w.tree.wt = wt
	// What the remote has of the branch is taken in first: a person may
	// have pushed to the pull request.
	if _, err := w.git(ctx, "fetch", "origin", "--prune"); err != nil {
		return w.failed("git fetch: "+err.Error(), ""), nil
	}
	if remote, _ := w.git(ctx, "rev-parse", "--verify", "--quiet", "refs/remotes/origin/"+w.target.Branch); remote != "" {
		if _, err := w.git(ctx, "merge", "--ff-only", "refs/remotes/origin/"+w.target.Branch); err != nil {
			return w.needsYou(WhyNeedsHumanReview, fmt.Sprintf("the branch %s on GitHub and in the worktree have gone different ways: a person decides which to keep", w.target.Branch)), nil
		}
	}

	// The repo's dependencies, before it is written: the implementer and
	// the checks use them (as the Worker).
	if w.target.Setup != "" {
		if t, ok := w.setup(ctx); !ok {
			return t, nil
		}
	}

	answer, t, ok := w.implement(ctx)
	if !ok {
		return t, nil
	}
	if answer.Result == ImplementCannot {
		return w.needsYou(WhyNeedsHumanReview, "the implementer says the ticket cannot be done as it is written: "+answer.Reason), nil
	}
	return w.handIn(ctx, answer)
}

// setup runs the repo's setup where its verification runs. ok is false when
// the lane goes elsewhere: t (zero when the engine stops).
func (w *writing) setup(ctx context.Context) (t Transition, ok bool) {
	s := w.step
	vctx, cancel := context.WithTimeout(ctx, s.VerifyTimeout)
	out, err := s.Verify(vctx, w.lane.Issue, w.tree.wt, w.rel, w.target.Setup)
	cancel()
	if ctx.Err() != nil {
		return Transition{}, false
	}
	if err != nil {
		return w.failed(fmt.Sprintf("the setup `%s` failed: %v", w.target.Setup, err),
			fmt.Sprintf("The repo's setup `%s` failed before you started (%v). What it printed, its end:\n\n%s", w.target.Setup, err, tail(out, maxFeedback))), false
	}
	return Transition{}, true
}

// implement builds the implementer's context and runs it. ok is false when
// the lane goes elsewhere: t.
func (w *writing) implement(ctx context.Context) (answer implementAnswer, t Transition, ok bool) {
	s := w.step
	c, err := agent.Build(agent.Implementer, w.inputs(ctx), true)
	if err != nil {
		return answer, w.failed("the implementer's context could not be built: "+err.Error(), ""), false
	}
	unanswered, err := s.Screen.Context(ctx, s.Root, w.lane.Issue, c)
	if err != nil {
		return answer, Transition{}, false
	}
	schema := json.RawMessage(implementSchema)
	if c.Untrusted {
		if schema, err = agent.SuspiciousSchema(schema); err != nil {
			return answer, w.failed(err.Error(), ""), false
		}
	}
	dir := agent.RunDir(s.Root, w.lane.Issue, w.lane.Seq)
	env := agent.Envelope{
		Profile: s.Profile, Dir: w.tree.wt, Prompt: c.Prompt, Schema: schema,
		StateRoot: s.Root, Issue: w.lane.Issue, RunDir: filepath.Join(dir, "implementer"),
		AllowControl: w.meta.AllowScriptChanges,
	}
	if err := agent.SaveEnvelope(dir, env, c, s.now().UTC()); err != nil {
		return answer, w.failed("what the implementer is given could not be kept: "+err.Error(), ""), false
	}
	guard.Record(s.Root, c.Verdicts, w.lane.Issue)
	if unanswered != "" {
		return answer, w.unchecked(uncheckedNote("implementer", unanswered)), false
	}
	if c.Blocked() {
		return answer, w.needsYou(WhyGuardBlocked, "the guard stopped what the implementer was to read: "+guard.Summary(guard.Blocking(c.Verdicts))), false
	}
	res := s.Agents.Run(ctx, env)
	if s.Spent != nil {
		s.Spent(SpendOf(w.lane.Issue, SpendImplementer, env.Profile, res.Usage))
	}
	if ctx.Err() != nil {
		return answer, Transition{}, false
	}
	switch res.Status {
	case agent.StatusOK:
	case agent.StatusRefused:
		return answer, w.needsYou(WhyAgentRefused, "the implementer was not run: "+res.Error), false
	default:
		return answer, w.failed(fmt.Sprintf("the implementer ended %s: %s", res.Status, res.Error), ""), false
	}
	guard.Record(s.Root, c.SuspiciousVerdicts(c.Suspicious(res.Output, res.Text)), w.lane.Issue)
	if err := json.Unmarshal(res.Output, &answer); err != nil {
		return answer, w.failed("the implementer's answer could not be read: "+err.Error(), ""), false
	}
	return answer, Transition{}, true
}

// inputs are what the implementer is given (design.md §5.6): its
// instructions, the ticket and the owner's notes, the rules of its paths,
// the last round's review and the maintainers' comments, what the engine's
// checks found of its last attempt, the lessons, the code map and the
// review's statistics.
func (w *writing) inputs(ctx context.Context) []agent.Input {
	s := w.step
	issue := w.lane.Issue
	workdir := ""
	if w.rel != "." {
		workdir = "\nThe ticket's repo `" + w.target.Repo + "` is the folder `" + w.rel + "` of your working folder: work there.\n"
		if instruction := w.target.WorkDirInstruction(w.rel); instruction != "" {
			workdir += instruction
		}
	}
	paths := "(the ticket names none: keep to what it asks)"
	if len(w.meta.Paths) > 0 {
		paths = "`" + strings.Join(w.meta.Paths, "`, `") + "`"
	}
	verify := "the project's build and tests"
	if len(w.target.Verify) > 0 {
		verify = "`" + strings.Join(w.target.Verify, "`, then `") + "`"
	}
	text := strings.NewReplacer(
		"{{issue}}", strconv.Itoa(issue), "{{branch}}", w.target.Branch, "{{workdir}}", workdir,
		"{{paths}}", paths, "{{verify}}", verify,
	).Replace(strings.TrimSpace(implementInstructions))
	in := []agent.Input{
		{Kind: agent.KindInstructions, Source: "awkit", Title: "Your task", Text: text},
		{Kind: agent.KindTicket, Source: fmt.Sprintf("issue #%d", issue), Title: "The ticket: " + w.ticket.Title, Text: w.ticket.Body, MaxChars: 30000},
	}
	if notes := lanenote.Text(s.Root, issue); notes != "" {
		in = append(in, agent.Input{Kind: agent.KindOwnerNote, Source: fmt.Sprintf("the owner's notes on issue #%d", issue), Title: "What the ticket's owner added", Text: notes})
	}
	if all, err := rules.LoadAll(s.Root); err == nil {
		for _, r := range rules.For(all, w.meta.Paths...) {
			in = append(in, agent.Input{Kind: agent.KindRules, Source: r.File, Title: r.Title, Text: r.Text})
		}
	}
	// The lessons are judged one by one before they are given (design.md
	// §9.5, 4.6): the classifier does not judge them again as one piece.
	judge := s.Screen.Lessons()
	gathered := s.inputs(ctx, s.Root, issue, w.lane.PR, w.ticket.Body, s.GHTimeout, judge)
	if gathered.ReviewComments != "" {
		in = append(in, agent.Input{Kind: agent.KindReview, Source: fmt.Sprintf("review comments on issue #%d", issue), Title: "The last review", Text: gathered.ReviewComments, MaxChars: 20000})
	}
	if gathered.PRReviewComments != "" {
		in = append(in, agent.Input{Kind: agent.KindReview, Source: fmt.Sprintf("file-level review comments on PR #%d", w.lane.PR), Title: "The last review's comments on the code", Text: gathered.PRReviewComments, MaxChars: 20000})
	}
	if feedback := readFeedback(s.Root, issue); feedback != "" {
		in = append(in, agent.Input{Kind: agent.KindReview, Source: "the engine's checks of the last attempt", Title: "What the engine's checks found of your last attempt", Text: feedback, MaxChars: maxFeedback + 1000})
	}
	if note := readTriageNote(s.Root, issue); note != "" {
		// What the triage of a step's error would have done differently
		// (triage.go): a model's words on a log from outside, so it is
		// trusted as that log is.
		in = append(in, agent.Input{Kind: agent.KindReview, Source: "the triage of an error at the ticket last step", Title: "What the triage of the last step's error says to do differently",
			Text: note, Quotes: []string{guard.External}, MaxChars: maxTriageNote + 200})
	}
	if gathered.Lessons != "" {
		in = append(in, agent.Input{Kind: agent.KindLesson, Source: "lessons", Title: "Lessons", Text: gathered.Lessons, Judged: judge != nil})
	}
	if gathered.CodeMap != "" {
		in = append(in, agent.Input{Kind: agent.KindCodeMap, Source: "codebase map", Title: "The codebase map", Text: gathered.CodeMap})
	}
	if gathered.Statistics != "" {
		in = append(in, agent.Input{Kind: agent.KindStatistics, Source: "review statistics", Title: "What reviews find most", Text: gathered.Statistics})
	}
	return in
}

// handIn checks the change, verifies it, and hands it in: committed, pushed,
// and a pull request. Whether there is one is the worktree's to say, not
// the answer's; an answer of done with nothing in the worktree is a write
// that was not kept, not a ticket that needed none.
func (w *writing) handIn(ctx context.Context, answer implementAnswer) (Transition, error) {
	s := w.step
	wt, t := w.tree.wt, w.target
	if err := worker.StageChanges(ctx, wt, t.Repo, s.GitTimeout); err != nil {
		return w.failed("git add: "+err.Error(), ""), nil
	}
	if s.Staged != nil {
		if err := s.Staged(ctx, w.lane.Issue, wt); err != nil {
			return w.failed("the modes of the change's files could not be staged: "+err.Error(), ""), nil
		}
	}
	// A link out of the worktree, or a git repository of the agent's own in
	// it, is not handed in: it would have this computer, and whoever checks
	// the branch out, read or run what is not the project's (3.3e).
	if leaving, err := worker.CheckLinks(ctx, wt); err != nil {
		return w.failed("the change's links could not be checked: "+err.Error(), ""), nil
	} else if len(leaving) > 0 {
		guard.Record(s.Root, []guard.Verdict{linksVerdict(fmt.Sprintf("issue #%d's change", w.lane.Issue), leaving)}, w.lane.Issue)
		return w.failed("the change reaches out of the worktree: "+strings.Join(leaving, "; "), worker.LinksFeedback(leaving)), nil
	}
	if t.RepoType == "submodule" {
		if _, err := worker.CheckSubmoduleBoundary(ctx, wt, t.RepoPath, w.meta.AllowParentChanges); err != nil {
			return w.failed(err.Error(), ""), nil
		}
	}
	if _, err := worker.CheckScriptModifications(ctx, wt, w.meta.AllowScriptChanges, w.meta.ScriptWhitelist); err != nil {
		return w.failed(err.Error(), ""), nil
	}
	if _, err := worker.CheckSensitiveInfo(ctx, wt, w.meta.AllowSecrets, w.meta.SecretPatterns); err != nil {
		return w.failed(err.Error(), ""), nil
	}
	if err := worker.HoldToScope(ctx, wt, t.RepoType, w.meta.Paths); err != nil {
		return w.failed(err.Error(), ""), nil
	}
	worker.RecordDiffSignals(ctx, wt, s.Root, w.lane.Issue, func(format string, args ...interface{}) {
		fmt.Fprintf(s.Log, "[#%d] "+format+"\n", append([]any{w.lane.Issue}, args...)...)
	})

	staged, err := w.git(ctx, "diff", "--cached", "--name-only")
	if err != nil {
		return w.failed("git diff: "+err.Error(), ""), nil
	}
	changed := strings.TrimSpace(staged) != ""
	if !changed && t.RepoType == "submodule" {
		// A submodule's change is in its own worktree until it is committed.
		inside, err := w.git(ctx, "-C", t.RepoPath, "status", "--porcelain")
		if err != nil {
			return w.failed("git status in the submodule "+t.RepoPath+": "+err.Error(), ""), nil
		}
		changed = strings.TrimSpace(inside) != ""
	}
	if !changed {
		if answer.Result == ImplementDone {
			return w.failed("the implementer answered done, and the worktree has no change of it",
				"You answered `done`, and the worktree has no change of yours: what you wrote was not kept (a write that was refused, or a change made outside your working folder). If the ticket needs no change, answer `nothing_to_change`; otherwise make the change in your working folder."), nil
		}
		return w.nothingNew(ctx)
	}

	for _, command := range t.Verify {
		vctx, cancel := context.WithTimeout(ctx, s.VerifyTimeout)
		out, err := s.Verify(vctx, w.lane.Issue, wt, w.rel, command)
		cancel()
		if ctx.Err() != nil {
			return Transition{}, ctx.Err()
		}
		if err != nil {
			return w.failed(fmt.Sprintf("`%s` failed: %v", command, err),
				fmt.Sprintf("`%s` failed (%v). What it printed, its end:\n\n%s", command, err, tail(out, maxFeedback))), nil
		}
	}

	title := worker.PRTitle(w.ticket.Title, w.ticket.Body, w.lane.Issue)
	message := worker.BuildCommitMessage(title)
	if t.RepoType == "submodule" {
		if _, err := worker.CommitSubmodule(ctx, wt, t.RepoPath, message, s.GitTimeout); err != nil {
			if errors.Is(err, worker.ErrNoSubmoduleChanges) {
				return w.failed("the implementer changed nothing in the submodule "+t.RepoPath, ""), nil
			}
			return w.failed("the submodule's commit: "+err.Error(), ""), nil
		}
	} else if _, err := w.git(ctx, "commit", "-m", message); err != nil {
		return w.failed("git commit: "+err.Error(), ""), nil
	}
	if err := s.push(ctx, wt, t, s.GitTimeout); err != nil {
		if ctx.Err() != nil {
			return Transition{}, ctx.Err()
		}
		return w.failed("git push: "+err.Error(), ""), nil
	}
	return w.pullRequest(ctx, title, "")
}

// nothingNew is a change with nothing staged: the branch's open pull
// request when the branch has commits of its own (#317), or nothing to
// change.
func (w *writing) nothingNew(ctx context.Context) (Transition, error) {
	ahead, err := w.git(ctx, "rev-list", "--count", "origin/"+w.target.Integration+"..HEAD")
	if err == nil && strings.TrimSpace(ahead) != "0" && strings.TrimSpace(ahead) != "" {
		if err := w.step.push(ctx, w.tree.wt, w.target, w.step.GitTimeout); err != nil {
			return w.failed("git push: "+err.Error(), ""), nil
		}
		return w.pullRequest(ctx, worker.PRTitle(w.ticket.Title, w.ticket.Body, w.lane.Issue), "the implementer changed nothing more: the branch's pull request is the change")
	}
	clearFeedback(w.step.Root, w.lane.Issue)
	clearTriageNote(w.step.Root, w.lane.Issue)
	return w.move(Completed, CauseNoChanges, "the implementer found nothing to change"), nil
}

// pullRequest finds or opens the branch's pull request, and sends the lane
// to its review.
func (w *writing) pullRequest(ctx context.Context, title, note string) (Transition, error) {
	s := w.step
	url, err := s.openPR(ctx, s.Root, w.target.Branch, w.target.Base, title, w.lane.Issue, s.GHTimeout)
	if err != nil {
		if errors.Is(err, guard.ErrBlocked) {
			return w.needsYou(WhyGuardOutput, "the pull request would carry what may not go to GitHub: "+err.Error()), nil
		}
		if ctx.Err() != nil {
			return Transition{}, ctx.Err()
		}
		return w.failed("the pull request could not be opened: "+err.Error(), ""), nil
	}
	clearFeedback(s.Root, w.lane.Issue)
	clearTriageNote(s.Root, w.lane.Issue)
	t := w.move(Reviewing, CauseImplemented, note)
	t.PR, w.prURL = prFromURL(url), url
	return t, nil
}

// feedbackPath keeps what the engine's checks found of a lane's last
// attempt, for its next.
func feedbackPath(root string, issue int) string {
	return filepath.Join(filepath.Dir(agent.RunDir(root, issue, 0)), "feedback.md")
}

func keepFeedback(root string, issue int, text string) {
	path := feedbackPath(root, issue)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err == nil {
		_ = worker.WriteFileAtomic(path, []byte(text), 0o644)
	}
}

func readFeedback(root string, issue int) string {
	data, err := os.ReadFile(feedbackPath(root, issue))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func clearFeedback(root string, issue int) {
	_ = os.Remove(feedbackPath(root, issue))
}

// prFromURL is the number of a pull request from its URL; 0 when it has
// none.
func prFromURL(url string) int {
	i := strings.LastIndex(url, "/pull/")
	if i < 0 {
		return 0
	}
	n, _ := strconv.Atoi(strings.TrimRight(url[i+len("/pull/"):], "/"))
	return n
}

package engine

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/agent"
	"github.com/silver2dream/ai-workflow-kit/internal/analyzer"
	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/guard"
	"github.com/silver2dream/ai-workflow-kit/internal/hooks"
	"github.com/silver2dream/ai-workflow-kit/internal/jittest"
	"github.com/silver2dream/ai-workflow-kit/internal/lanenote"
	"github.com/silver2dream/ai-workflow-kit/internal/reviewer"
	"github.com/silver2dream/ai-workflow-kit/internal/rules"
)

// The engine's review (design.md §5.5, task 1.4). The engine gathers what
// the review needs and runs the tests itself. A reviewer that can only read
// judges the change, and answers in the review's schema. What follows from
// its answer — the evidence gate on the engine's run of the tests, the
// score, a maintainer's word, the merge — is decided as the Principal's
// workflow decides it (reviewer.SubmitReview), and what that does on GitHub
// goes through the engine's publisher, which leaves the labels to the lane.
// The step says where the lane goes; the engine's loop records it.

// AgentRunner runs an agent: an *agent.Runner, or a stand-in in tests.
type AgentRunner interface {
	Run(ctx context.Context, env agent.Envelope) agent.Result
}

// EnginePublisher is what the engine's review does on GitHub: what the
// Principal's does, without the labels. The engine keeps a ticket's state in
// its lane; the labels show that state (labels.go), and are written as the
// lane moves, not by the review.
type EnginePublisher struct{ reviewer.Publisher }

// NewEnginePublisher is the engine's publisher, on the gh CLI.
func NewEnginePublisher(timeout time.Duration) EnginePublisher {
	return EnginePublisher{reviewer.GHPublisher(timeout)}
}

// Labels changes no label: the lane's projection does.
func (EnginePublisher) Labels(context.Context, int, []string, []string) error { return nil }

// ReviewStep reviews the pull request of a lane.
type ReviewStep struct {
	// Root is the project.
	Root string
	// Agents runs the reviewer, with Profile as its settings; a Profile
	// without a role is the reviewer's defaults.
	Agents  AgentRunner
	Profile agent.Profile
	// Spent, when set, is told what each run of the reviewer used.
	Spent func(Spend)
	// Screen, when set, is the project's classifier: it is asked about what
	// the reviewer, and the tester, are to read (screen.go).
	Screen *Screen
	// Moderation, when set, reads what the change adds to the product's
	// content before the reviewer is run (guardrails.moderation); Holds says
	// a change it pointed at waits for its owner once the review approved
	// it.
	Moderation *guard.Moderation
	Holds      bool
	// Publisher does what the review does on GitHub; nil is the engine's.
	Publisher reviewer.Publisher
	// GHTimeout bounds each call to GitHub; 0 is a minute.
	GHTimeout time.Duration
	// Written are the project's settings of the tests written of a change
	// (review.jittest), and Tester the settings of the agent that writes
	// them; a Tester without a role is the tester's defaults. Protected
	// are the branches its tool calls may not push to.
	Written   WrittenTests
	Tester    agent.Profile
	Protected []string
	// Log says what the step does beside its transition; nil says nothing.
	Log io.Writer

	// Replaced in tests.
	now     func() time.Time
	prepare func(context.Context, reviewer.PrepareReviewOptions) (*reviewer.ReviewContext, error)
	diff    func(ctx context.Context, pr int, timeout time.Duration) (string, error)
	test    TestRunner
	submit  func(context.Context, reviewer.SubmitReviewOptions) (*reviewer.SubmitReviewResult, error)
	git     jittest.Git
}

func (s *ReviewStep) logf(format string, args ...any) {
	if s.Log != nil {
		fmt.Fprintf(s.Log, "[engine] "+format+"\n", args...)
	}
}

// How much of the change and of what the tests printed the reviewer is
// given. It reads the files themselves for the rest.
const (
	maxDiffChars       = 80000
	maxTestOutputChars = 20000
)

//go:embed review_instructions.md
var reviewInstructions string

// reviewSchema is the review's answer: reviewer.StructuredReview. Every
// field is required, and an empty string or false stands for one left out,
// so that a backend that holds an answer to its schema strictly (Codex)
// takes it as it is; what a schema cannot say (an implementation of 20
// characters, the evidence of a criterion that is not meta) is checked by
// reviewer.ParseStructuredReview, and an answer that fails it is asked for
// again.
const reviewSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["score", "summary", "criteria", "improvements", "risks"],
  "properties": {
    "score": {"type": "integer", "description": "from 1 to 10"},
    "summary": {"type": "string", "description": "why this score"},
    "criteria": {
      "type": "array",
      "description": "one entry per acceptance criterion of the ticket",
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["criterion", "implementation", "test_name", "assertion", "meta"],
        "properties": {
          "criterion": {"type": "string", "description": "the acceptance criterion, copied verbatim from the ticket"},
          "implementation": {"type": "string", "description": "the function, its file:line and its key logic, in at least 20 characters; empty for a meta criterion"},
          "test_name": {"type": "string", "description": "the exact name of the test that verifies it; empty for a meta criterion"},
          "assertion": {"type": "string", "description": "a key assertion line of that test, copied verbatim from the test file; empty for a meta criterion"},
          "meta": {"type": "boolean", "description": "true only for a criterion about the process, which the engine's run of the tests verifies"}
        }
      }
    },
    "improvements": {
      "type": "array",
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["severity", "location", "text"],
        "properties": {
          "severity": {"type": "string", "enum": ["critical", "important", "nit", "optional", "fyi"]},
          "location": {"type": "string", "description": "file:line, or empty"},
          "text": {"type": "string"}
        }
      }
    },
    "risks": {"type": "string", "description": "what could go wrong after the merge; empty when nothing"}
  }
}`

func (s *ReviewStep) defaults() {
	if s.GHTimeout == 0 {
		s.GHTimeout = time.Minute
	}
	if s.Profile.Role == "" {
		s.Profile = agent.Defaults(agent.Reviewer, agent.Profile{})
	}
	if s.Publisher == nil {
		s.Publisher = NewEnginePublisher(s.GHTimeout)
	}
	if s.now == nil {
		s.now = time.Now
	}
	if s.prepare == nil {
		s.prepare = reviewer.PrepareReview
	}
	if s.diff == nil {
		s.diff = reviewer.PRDiff
	}
	if s.test == nil {
		s.test = hostTests
	}
	if s.submit == nil {
		s.submit = reviewer.SubmitReview
	}
	if s.git == nil {
		s.git = hostGit
	}
	if s.Tester.Role == "" {
		s.Tester = agent.Defaults(agent.Tester, agent.Profile{})
	}
}

// Review reviews the pull request of a lane that is in Reviewing, and says
// where the lane goes: the transition for the engine to record. What goes
// wrong in a review is where the lane goes too (ReviewRetry, NeedsYou). An
// error is either the caller's mistake (a lane that is not being reviewed)
// or the engine stopping (ctx), and leaves the lane where it is.
//
// The reviewer's files are kept under the lane's run folder for this
// review, named by the sequence number of the transition that started it
// (agent.RunDir(root, issue, lane.Seq)): one folder per review, as unique as
// the event that began it.
func (s *ReviewStep) Review(ctx context.Context, lane Lane) (Transition, error) {
	if lane.State != Reviewing {
		return Transition{}, fmt.Errorf("lane #%d is %s: only a lane in %s is reviewed", lane.Issue, show(lane.State), Reviewing)
	}
	if lane.PR == 0 {
		return Transition{}, fmt.Errorf("lane #%d has no pull request to review", lane.Issue)
	}
	s.defaults()
	move := func(to State, cause Cause, note string) Transition {
		return Transition{Issue: lane.Issue, From: Reviewing, To: to, Cause: cause, Note: note, At: s.now().UTC()}
	}
	retry := func(note string) Transition { return move(ReviewRetry, CauseReviewFailed, note) }
	stopped := func() error { return ctx.Err() }

	rc, err := s.prepare(ctx, reviewer.PrepareReviewOptions{PRNumber: lane.PR, IssueNumber: lane.Issue, StateRoot: s.Root, GHTimeout: s.GHTimeout, LessonCheck: s.Screen.Lessons()})
	if stopped() != nil {
		return Transition{}, stopped()
	}
	if err != nil {
		return retry("the review could not be prepared: " + err.Error()), nil
	}
	if strings.TrimSpace(rc.Ticket) == "" {
		return retry(fmt.Sprintf("the ticket of issue #%d could not be read", lane.Issue)), nil
	}
	diff, err := s.diff(ctx, lane.PR, s.GHTimeout)
	if stopped() != nil {
		return Transition{}, stopped()
	}
	if err != nil {
		return retry("the pull request's diff could not be read: " + err.Error()), nil
	}
	settings := reviewer.GetReviewSettings(s.Root)

	// What the change adds to the product's content is read before anything
	// dearer is run: a moderator that gives no answer fails the step here.
	moderated, unread, err := s.moderate(ctx, lane, diff)
	if err != nil {
		return Transition{}, err
	}
	if unread != "" {
		return retry(unread), nil
	}

	// The engine runs the tests; the reviewer is told what they said, and
	// the evidence gate checks the review against the same run.
	var run *reviewer.TestRun
	if rc.TestCommand != "" {
		r := s.test(ctx, lane.Issue, rc.WorktreePath, rc.TestCommand, rc.Language, settings.TestTimeout)
		if stopped() != nil {
			return Transition{}, stopped()
		}
		run = &r
	}

	dir := agent.RunDir(s.Root, lane.Issue, lane.Seq)

	// The tests another agent writes of the change, where the project turns
	// them on: this version's, written now, or taken from an earlier review
	// of the same version that did not come to its end (3.3f).
	var written *jittest.Result
	head := ""
	if s.Written.Enabled {
		head = s.headOf(ctx, rc.WorktreePath)
		if written = writtenOf(s.Root, lane.Issue, head); written == nil {
			if written, err = s.written(ctx, lane, rc, diff, run, settings, dir, testerRound{round: 1}); err != nil {
				if note, ok := err.(unchecked); ok {
					return retry(string(note)), nil
				}
				return Transition{}, err
			}
			keepWritten(s.Root, lane.Issue, head, written)
		}
	}

	// The reviewer, once, and once more for each time it sends the written
	// tests back to the tester: as often as the project allows for one
	// version.
	var review *reviewer.StructuredReview
	for round := 1; ; round++ {
		canRedo := hasTests(written) && written.Redone < s.Written.Redos
		c, err := agent.Build(agent.Reviewer, s.inputs(lane, rc, run, diff, settings, written, canRedo), true)
		if err != nil {
			return Transition{}, err
		}
		unanswered, err := s.Screen.Context(ctx, s.Root, lane.Issue, c)
		if err != nil {
			return Transition{}, err
		}
		schema, err := reviewSchemaFor(written, canRedo)
		if err != nil {
			return Transition{}, err
		}
		if c.Untrusted {
			if schema, err = agent.SuspiciousSchema(schema); err != nil {
				return Transition{}, err
			}
		}
		kept, runs := dir, "reviewer-"
		if round > 1 {
			kept, runs = filepath.Join(dir, "round-"+strconv.Itoa(round)), "reviewer-r"+strconv.Itoa(round)+"-"
		}
		env := agent.Envelope{Profile: s.Profile, Dir: rc.WorktreePath, Prompt: c.Prompt, Schema: schema, StateRoot: s.Root, Issue: lane.Issue}
		if err := agent.SaveEnvelope(kept, env, c, s.now().UTC()); err != nil {
			return retry("what the reviewer is given could not be kept: " + err.Error()), nil
		}
		guard.Record(s.Root, c.Verdicts, lane.Issue)
		if unanswered != "" {
			return retry(uncheckedNote("reviewer", unanswered)), nil
		}
		if c.Blocked() {
			t := move(NeedsYou, CauseEscalated, "the guard stopped what the reviewer was to read: "+guard.Summary(guard.Blocking(c.Verdicts)))
			t.Why = WhyGuardBlocked
			return t, nil
		}

		got, onTests, t, err := s.ask(ctx, lane, c, env, filepath.Join(dir, runs), hasTests(written), canRedo, move, retry)
		if err != nil || got == nil {
			return t, err
		}
		review = got
		if !hasTests(written) {
			break
		}
		if onTests.Action == testsRedo && canRedo {
			// Back to the tester, with the reviewer's reason: the change
			// stays as it is.
			before := *written
			before.Redone++
			s.logf("#%d: the reviewer sent the written tests back to the tester (%d of %d): %s", lane.Issue, before.Redone, s.Written.Redos, clipTo(onTests.Why, 200))
			if written, err = s.written(ctx, lane, rc, diff, run, settings, dir, testerRound{round: before.Redone + 1, why: onTests.Why, before: &before}); err != nil {
				if note, ok := err.(unchecked); ok {
					return retry(string(note)), nil
				}
				return Transition{}, err
			}
			written.Redone = before.Redone
			keepWritten(s.Root, lane.Issue, head, written)
			continue
		}
		if onTests.Action == testsDiscount {
			// Left out of the count, for the reviewer's reason: this
			// review's copy, not the one kept for the version.
			counted := *written
			counted.Tests = append([]jittest.TestOutcome(nil), written.Tests...)
			if unknown := counted.Discount(onTests.Tests, onTests.Why); len(unknown) > 0 {
				s.logf("#%d: the reviewer left out written tests that are not there: %s", lane.Issue, strings.Join(unknown, ", "))
			}
			written = &counted
		}
		break
	}

	opts := reviewer.SubmitReviewOptions{
		PRNumber: lane.PR, IssueNumber: lane.Issue,
		Score: review.Score, CIStatus: rc.CIStatus,
		ReviewBody: review.RenderMarkdown(), Structured: review,
		StateRoot: s.Root, WorktreePath: rc.WorktreePath,
		TestCommand: rc.TestCommand, Language: rc.Language, Ticket: rc.Ticket,
		ScoreThreshold: settings.ScoreThreshold, MergeStrategy: settings.MergeStrategy,
		GHTimeout: s.GHTimeout, TestTimeout: settings.TestTimeout,
		Publisher: s.Publisher, TestRun: run, Diff: diff,
		EngineGenerates: true, GeneratedTests: written,
		// What the review approves goes to the merge queue (merge.go).
		Queue: true,
	}
	// The project's review hooks fire as they do for the Principal's.
	if cfg, err := analyzer.LoadConfig(config.Path(s.Root)); err == nil {
		opts.HookRunner = hooks.NewHookRunner(cfg.Hooks, s.Root, os.Stderr)
	}
	res, err := s.submit(ctx, opts)
	if err != nil {
		if stopped() != nil {
			return Transition{}, stopped()
		}
		return retry("the review could not be submitted: " + err.Error()), nil
	}
	next := s.after(lane, res)
	// A plainly high-risk change waits for its owner before it is queued
	// (design.md §10), and so does one the moderator pointed at, where the
	// project has such a change held (design.md §9.4).
	if next.To == Queued {
		reasons := highRisk(s.Root, rc.Ticket, diff)
		if s.Holds && len(moderated) > 0 {
			reasons = append(reasons, moderationReason(moderated))
		}
		if len(reasons) > 0 {
			next.To, next.Cause, next.Note = AwaitingApproval, CauseApprovalNeeded, riskNote(reasons)
			verdicts := make([]guard.Verdict, len(reasons))
			for i, r := range reasons {
				verdicts[i] = r.Verdict()
			}
			guard.Record(s.Root, verdicts, lane.Issue)
			// What the moderator pointed at is shown to the owner whatever
			// the change waits for.
			req := ApprovalRequest{Issue: lane.Issue, PR: lane.PR, Head: next.Approved, Reasons: reasons, Moderation: moderated,
				Score: review.Score, Summary: review.Summary, Files: changedFiles(diff), At: s.now().UTC()}
			if err := SaveApprovalRequest(s.Root, req); err != nil {
				return retry("what the owner is to be shown could not be kept: " + err.Error()), nil
			}
		}
	}
	return next, nil
}

// moderate has the moderator read what the change adds to the files the
// project has moderated, and records what it pointed at, each place a flag
// on the lane's ticket. unread is not empty when the moderator gave no
// answer: the change was not read, and the step failed, as when its own
// agent did not answer. err is the context's own: the step was stopped. A
// project that has nothing moderated has no moderator, and nothing is read.
func (s *ReviewStep) moderate(ctx context.Context, lane Lane, diff string) (found []guard.Moderated, unread string, err error) {
	scoped := guard.WithScope(ctx, guard.Scope{StateRoot: s.Root, Issue: lane.Issue})
	found, read, failed := s.Moderation.Change(scoped, diff)
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	if failed != nil {
		return nil, fmt.Sprintf("what the change adds to the product's content could not be read by the moderator (%v)", failed), nil
	}
	verdicts := make([]guard.Verdict, len(found))
	for i, f := range found {
		verdicts[i] = f.Verdict()
	}
	guard.Record(s.Root, verdicts, lane.Issue)
	if len(read) > 0 {
		s.logf("#%d: the moderator read what PR #%d adds to %s of the product's content, and pointed at %s", lane.Issue, lane.PR, count(len(read), "file"), count(len(found), "place"))
	}
	return found, "", nil
}

// ModerationHeld is the rule of the reason a change waits for its owner
// because the moderator pointed at what it adds.
const ModerationHeld = guard.ModerationVersion + "#held"

// moderationReason is why a change the moderator pointed at waits for its
// owner: how many places, and in which files, in the order of the places
// (which is the files', as the moderator's check leaves them).
func moderationReason(found []guard.Moderated) guard.RiskReason {
	var files []string
	for _, f := range found {
		if !slices.Contains(files, f.File) {
			files = append(files, f.File)
		}
	}
	return guard.RiskReason{
		Rule:   ModerationHeld,
		Reason: fmt.Sprintf("the moderator pointed at %s in what it adds to the product's content", count(len(found), "place")),
		Files:  files,
	}
}

// count says how many of a thing: "1 file", "3 files".
func count(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return strconv.Itoa(n) + " " + what + "s"
}

// ask runs the reviewer until it gives a review the workflow can take, as
// often as its settings allow. It returns the review, or, when there is
// none, where the lane goes instead.
//
// runs is the start of the folder each try's files go to. tests says the
// reviewer was given written tests and is to say what it makes of them, and
// canRedo that it may still send them back to the tester.
func (s *ReviewStep) ask(ctx context.Context, lane Lane, c *agent.Context, env agent.Envelope, runs string, tests, canRedo bool,
	move func(State, Cause, string) Transition, retry func(string) Transition) (*reviewer.StructuredReview, onWritten, Transition, error) {
	prompt := c.Prompt
	for try := 1; ; try++ {
		env.Prompt = prompt
		env.RunDir = runs + strconv.Itoa(try)
		res := s.Agents.Run(ctx, env)
		if s.Spent != nil {
			s.Spent(SpendOf(lane.Issue, SpendReviewer, env.Profile, res.Usage))
		}
		if ctx.Err() != nil {
			return nil, onWritten{}, Transition{}, ctx.Err()
		}
		switch res.Status {
		case agent.StatusOK:
		case agent.StatusRefused:
			t := move(NeedsYou, CauseEscalated, "the reviewer was not run: "+res.Error)
			t.Why = WhyAgentRefused
			return nil, onWritten{}, t, nil
		default:
			return nil, onWritten{}, retry(fmt.Sprintf("the reviewer ended %s: %s", res.Status, res.Error)), nil
		}
		// What the reviewer reported as an attempt to steer it is kept as
		// a verdict; the review goes on (design.md §9.2).
		guard.Record(s.Root, c.SuspiciousVerdicts(c.Suspicious(res.Output, res.Text)), lane.Issue)

		review, onTests, problems := parseReview(res.Output, tests, canRedo)
		if problems == "" {
			return review, onTests, Transition{}, nil
		}
		if try > s.Profile.SchemaRetries {
			return nil, onWritten{}, retry("the reviewer's answer is not a review the workflow can take: " + problems), nil
		}
		prompt = c.Prompt + "\n\nYour last answer was not accepted: " + problems + ". Answer again, with each field as its description and the instructions say."
	}
}

// parseReview reads a reviewer's answer as a review: the schema's fields,
// without the suspicious blocks, held to what reviewer.ParseStructuredReview
// asks of a submission. problems is what is wrong with it, or "".
//
// tests says the reviewer was given written tests: its answer then says
// what it makes of them (generated_tests), held to what it may say: it
// sends them back only while canRedo, and leaves tests out of the count
// only when it cannot.
func parseReview(output json.RawMessage, tests, canRedo bool) (review *reviewer.StructuredReview, onTests onWritten, problems string) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(output, &fields); err != nil {
		return nil, onWritten{}, "the answer is not a JSON object"
	}
	delete(fields, "suspicious")
	said, has := fields["generated_tests"]
	delete(fields, "generated_tests")
	if tests {
		if !has || json.Unmarshal(said, &onTests) != nil {
			return nil, onWritten{}, "generated_tests is missing: say what you make of the tests another agent wrote"
		}
		onTests.Why = strings.TrimSpace(onTests.Why)
		switch {
		case onTests.Action == testsAccept:
		case onTests.Action == testsRedo && canRedo:
			if onTests.Why == "" {
				return nil, onWritten{}, "generated_tests.why is empty: the tester is told why its tests are sent back"
			}
		case onTests.Action == testsDiscount && !canRedo:
			if onTests.Why == "" || len(onTests.Tests) == 0 {
				return nil, onWritten{}, "generated_tests names no test to leave out, or no reason: `tests` and `why` are both needed with `discount`"
			}
		default:
			return nil, onWritten{}, fmt.Sprintf("generated_tests.action is %q, which is none of %s", onTests.Action, strings.Join(testsActions(canRedo), ", "))
		}
	}
	data, err := json.Marshal(fields)
	if err != nil {
		return nil, onWritten{}, err.Error()
	}
	review, errs := reviewer.ParseStructuredReview(data)
	if len(errs) > 0 {
		said := make([]string, len(errs))
		for i, e := range errs {
			said[i] = e.String()
		}
		return nil, onWritten{}, strings.Join(said, "; ")
	}
	return review, onTests, ""
}

// What a reviewer may say of the tests another agent wrote.
const (
	testsAccept   = "accept"
	testsRedo     = "redo"
	testsDiscount = "discount"
)

// onWritten is what the reviewer says of the written tests.
type onWritten struct {
	Action string   `json:"action"`
	Why    string   `json:"why"`
	Tests  []string `json:"tests"`
}

// testsActions are what the reviewer may say of the written tests: it sends
// them back while it may, and leaves tests out of the count only when it
// may not.
func testsActions(canRedo bool) []string {
	if canRedo {
		return []string{testsAccept, testsRedo}
	}
	return []string{testsAccept, testsDiscount}
}

// hasTests says whether there are written tests for the reviewer to judge.
func hasTests(r *jittest.Result) bool { return r != nil && len(r.Tests) > 0 }

// reviewSchemaFor is the review's answer for a reviewer that was given
// written tests: the review, and what it makes of the tests, with the
// actions it may take. Without written tests it is the review's alone.
func reviewSchemaFor(written *jittest.Result, canRedo bool) (json.RawMessage, error) {
	if !hasTests(written) {
		return json.RawMessage(reviewSchema), nil
	}
	var schema map[string]any
	if err := json.Unmarshal([]byte(reviewSchema), &schema); err != nil {
		return nil, err
	}
	schema["required"] = append(schema["required"].([]any), "generated_tests")
	schema["properties"].(map[string]any)["generated_tests"] = map[string]any{
		"type": "object", "additionalProperties": false, "required": []string{"action", "why", "tests"},
		"description": "what you make of the tests another agent wrote of this change",
		"properties": map[string]any{
			"action": map[string]any{"type": "string", "enum": testsActions(canRedo)},
			"why":    map[string]any{"type": "string", "description": "empty with accept; otherwise what is wrong with the tests"},
			"tests":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "with discount, the files or test names left out of the count; otherwise empty"},
		},
	}
	return json.Marshal(schema)
}

// headOf is the commit a worktree is at; "" when git does not say.
func (s *ReviewStep) headOf(ctx context.Context, worktree string) string {
	out, err := s.git(ctx, worktree, "rev-parse", "HEAD")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

func clipTo(s string, n int) string {
	if s = strings.Join(strings.Fields(s), " "); len(s) > n {
		return s[:n] + "..."
	}
	return s
}

// unknownHead is the commit approved when the review could not read it: no
// commit is it.
const unknownHead = "unknown"

// needsYouWhy is why a lane needs a person, for each reason a review gives.
var needsYouWhy = map[string]string{
	reviewer.NeedsYouMergeBlocked: WhyMergeBlocked,
	reviewer.NeedsYouMaintainer:   WhyNeedsHumanReview,
	reviewer.NeedsYouGuardOutput:  WhyGuardOutput,
}

// after is where a lane goes after its review was submitted. What it does
// not know needs a person: a lane is never moved on by a guess.
func (s *ReviewStep) after(lane Lane, res *reviewer.SubmitReviewResult) Transition {
	t := Transition{Issue: lane.Issue, From: Reviewing, Note: res.Reason, At: s.now().UTC()}
	switch res.Next {
	case reviewer.NextQueued:
		t.To, t.Cause, t.Approved = Queued, CauseApproved, res.Head
		if t.Approved == "" {
			// A commit that could not be read: the queue checks whatever
			// it finds at the head.
			t.Approved = unknownHead
		}
	case reviewer.NextMerged:
		t.To, t.Cause = Merged, CauseMerged
	case reviewer.NextRework:
		t.To, t.Cause = Rework, CauseChangesWanted
	case reviewer.NextReviewRetry:
		t.To, t.Cause = ReviewRetry, CauseReviewFailed
	case reviewer.NextResolveConflict:
		t.To, t.Cause, t.Resolve = Resolving, CauseConflicting, ResolveConflict
	case reviewer.NextResolveRebase:
		t.To, t.Cause, t.Resolve = Resolving, CauseConflicting, ResolveRebase
	default:
		t.To, t.Cause = NeedsYou, CauseEscalated
		t.Why = needsYouWhy[res.NeedsYou]
		if t.Why == "" {
			t.Why = WhyNeedsHumanReview
		}
		if t.Note == "" {
			t.Note = fmt.Sprintf("the review ended %q, with nothing said of what comes next", res.Result)
		}
	}
	return t
}

// inputs are what the reviewer is given (design.md §5.6): its instructions,
// the ticket and the owner's notes on it, the project's rules that apply to the files the change
// touches, the change, the engine's run of the tests, a maintainer's review
// comments, and the review lessons.
//
// written are the tests another agent wrote of the change, when the project
// has them written; canRedo says the reviewer may still send them back.
func (s *ReviewStep) inputs(lane Lane, rc *reviewer.ReviewContext, run *reviewer.TestRun, diff string, settings reviewer.ReviewSettings,
	written *jittest.Result, canRedo bool) []agent.Input {
	instructions := instructionsFor(lane, rc.Language, settings.ScoreThreshold)
	if hasTests(written) {
		instructions += "\n\n" + writtenInstructions(canRedo)
	}
	in := []agent.Input{
		{Kind: agent.KindInstructions, Source: "awkit", Title: "Your task", Text: instructions},
		{Kind: agent.KindTicket, Source: fmt.Sprintf("issue #%d", lane.Issue), Title: "The ticket", Text: rc.Ticket},
	}
	// What the owner said of the ticket since it was written (why they
	// returned a change, what they paused it to correct, a note): part of
	// it, as the Worker was told (design.md §5.9).
	if notes := lanenote.Text(s.Root, lane.Issue); notes != "" {
		in = append(in, agent.Input{Kind: agent.KindOwnerNote, Source: fmt.Sprintf("issue #%d, the owner's notes", lane.Issue), Title: "The owner's notes on the ticket", Text: notes})
	}
	in = append(in, s.rulesFor(reviewer.ChangedPaths(diff))...)

	change := diff
	if commits := strings.TrimSpace(rc.CommitsJSON); commits != "" && !strings.HasPrefix(commits, "ERROR:") {
		change = "Commits:\n" + commits + "\n\nDiff:\n" + diff
	}
	in = append(in, agent.Input{Kind: agent.KindDiff, Source: fmt.Sprintf("PR #%d", lane.PR), Title: "The change", Text: change, MaxChars: maxDiffChars})
	in = append(in, testInputs(run)...)
	in = append(in, writtenInputs(written)...)

	if rc.MaintainerFeedback != "" {
		// Only the comments of people who can write to the repository are
		// kept (reviewer.selectHumanFeedback): the owner's word.
		in = append(in, agent.Input{
			Kind: agent.KindPRComment, Source: fmt.Sprintf("PR #%d review comments", lane.PR), Author: "maintainers", WriteAccess: true,
			Title: "A maintainer's review comments", Text: rc.MaintainerFeedback,
		})
	}
	if rc.LessonsSection != "" {
		// Judged one by one as they were picked (design.md §9.5, 4.6).
		in = append(in, agent.Input{Kind: agent.KindLesson, Source: "lessons", Title: "Lessons of past reviews", Text: rc.LessonsSection, Judged: s.Screen.Lessons() != nil})
	}
	return in
}

// writtenInstructions are what a reviewer that was given written tests is
// told of them: what they are, and what it may say of them.
func writtenInstructions(canRedo bool) string {
	text := `## The tests another agent wrote

Another agent, the tester, wrote tests of this change, and the engine ran them with the project's own (given below, with each test's source). They are a second check. They are not part of the pull request: name none of them in ` + "`criteria`" + `.

- A written test that fails because the change is wrong is a finding: an entry in ` + "`improvements`" + `, and a score that says the change is not complete.
- A written test can itself be wrong: it asserts what the ticket does not ask, or it tests something this change did not touch. Read its source before you take its failure for the change's.

Say what you make of them in ` + "`generated_tests`" + `:

- ` + "`accept`" + `: you take them as they are, passed or failed. ` + "`why`" + ` is "" and ` + "`tests`" + ` is [].
`
	if canRedo {
		return text + "- `redo`: the tests themselves are what is wrong (they are mistaken, or they miss what this change is about), and you send them back to the tester, which writes them again; then you review once more. `why` tells the tester what is wrong with them; `tests` is []. Do not use it for a fault of the change: that is a finding."
	}
	return text + "- `discount`: the tests named in `tests` (a file's path, or a test's name) are mistaken, and are left out of the count; `why` says what is wrong with them. The tester cannot be asked again for this version. Leave out no test for a fault of the change: that is a finding."
}

// instructionsFor are the reviewer's instructions for a lane.
func instructionsFor(lane Lane, language string, threshold int) string {
	return strings.NewReplacer(
		"{{pr}}", strconv.Itoa(lane.PR),
		"{{issue}}", strconv.Itoa(lane.Issue),
		"{{threshold}}", strconv.Itoa(threshold),
		"{{test_names}}", testNames(language),
	).Replace(strings.TrimSpace(reviewInstructions))
}

// testNames says what a test's name is, in the project's language.
func testNames(language string) string {
	switch strings.ToLower(language) {
	case "go", "golang":
		return "in Go, the name after `func` (`func TestMovement(t *testing.T)` is `TestMovement`), and a subtest is `TestParent/SubTest`"
	case "node", "typescript", "javascript", "ts", "js":
		return "in JavaScript and TypeScript, the description of its `it()` or `test()`, copied verbatim"
	case "python":
		return "in Python, the test function's name (`test_collision`), or `TestClass::test_method`"
	default:
		return "the name the test runner prints for it"
	}
}

// testInputs are what the reviewer is told of the engine's run of the
// tests: the engine's own account, and what the tests printed. What they
// printed comes from the code under review, and is trusted no more than it.
func testInputs(run *reviewer.TestRun) []agent.Input {
	if run == nil {
		return []agent.Input{{Kind: agent.KindTestResult, Source: "engine", Title: "The tests",
			Text: "The project has no test command for this repository: the engine ran no tests."}}
	}
	verdict := "passed"
	if run.Err != nil {
		verdict = "failed: " + run.Err.Error()
	}
	output := run.Output
	if len(output) > maxTestOutputChars {
		output = fmt.Sprintf("(the first %d characters are left out)\n", len(output)-maxTestOutputChars) + output[len(output)-maxTestOutputChars:]
	}
	return []agent.Input{
		{Kind: agent.KindTestResult, Source: "engine", Title: "The tests",
			Text: fmt.Sprintf("The engine ran `%s` in the pull request's worktree. It %s.", run.Command, verdict)},
		{Kind: agent.KindTestResult, Source: "test output", Title: "What the tests printed", Quotes: []string{guard.Agent},
			Text: output, MaxChars: maxTestOutputChars + 100},
	}
}

// rulesFor are the project's rules that apply to files. They are read from
// the project, not from the worktree: a rule the change itself edits is not
// the rule it is held to.
func (s *ReviewStep) rulesFor(files []string) []agent.Input {
	all, err := rules.LoadAll(s.Root)
	if err != nil {
		return nil
	}
	var in []agent.Input
	for _, r := range rules.For(all, files...) {
		in = append(in, agent.Input{Kind: agent.KindRules, Source: r.File, Title: r.Title, Text: r.Text})
	}
	return in
}

package engine

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/agent"
	"github.com/silver2dream/ai-workflow-kit/internal/confined"
	"github.com/silver2dream/ai-workflow-kit/internal/gitlock"
	"github.com/silver2dream/ai-workflow-kit/internal/guard"
	"github.com/silver2dream/ai-workflow-kit/internal/jittest"
	"github.com/silver2dream/ai-workflow-kit/internal/lanenote"
	"github.com/silver2dream/ai-workflow-kit/internal/reviewer"
)

// The tests written of a pull request's change, for its review to have a
// second check (review.jittest; design.md §5.8, 3.3f). An agent of its own
// writes them, the tester: in the lane's worktree, with tools, in its
// container where the agents run in containers. The engine believes none
// of what the tester says of them: it takes the new test files it finds,
// runs the project's tests itself, judges each written test by its name in
// that run, and puts the worktree back as the pull request has it.

// WrittenTests are a project's settings of the tests written from a change.
type WrittenTests struct {
	// Enabled turns them on (review.jittest.enabled).
	Enabled bool
	// Max is how many test files the tester may write; 0 is no limit: it
	// writes what the change needs.
	Max int
	// Redos is how often, for one version of a pull request, the reviewer
	// may send the tests back to the tester.
	Redos int
}

//go:embed tester_instructions.md
var testerInstructions string

// testerSchema is the tester's answer: what it wrote. Every field is
// required, and an empty string stands for one left out, as in the review's.
const testerSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["tests", "summary"],
  "properties": {
    "tests": {
      "type": "array",
      "description": "one entry per test file you wrote",
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["file", "names", "checks", "suspects"],
        "properties": {
          "file": {"type": "string", "description": "the file's path from the worktree's root, with forward slashes"},
          "names": {"type": "array", "items": {"type": "string"}, "description": "the name of every test in the file, as the test runner prints it"},
          "checks": {"type": "string", "description": "what the tests of the file verify, in a sentence"},
          "suspects": {"type": "string", "description": "empty, or, for a test left failing, what is wrong with the change"}
        }
      }
    },
    "summary": {"type": "string", "description": "what the tests cover, and what could not be tested and why"}
  }
}`

// testerAnswer is the tester's answer.
type testerAnswer struct {
	Tests []struct {
		File     string   `json:"file"`
		Names    []string `json:"names"`
		Checks   string   `json:"checks"`
		Suspects string   `json:"suspects"`
	} `json:"tests"`
	Summary string `json:"summary"`
}

// writtenRule names the engine's check of what a tester left in a worktree.
const writtenRule = "tester/1#only-new-tests"

// writtenFile is where the tests written of a lane's pull request are kept,
// with the version they are of: a review of the same version that starts
// again takes them from here, and has the tester write none.
type writtenFile struct {
	Head   string          `json:"head"`
	Result *jittest.Result `json:"result"`
}

func writtenPath(root string, issue int) string {
	return filepath.Join(filepath.Dir(agent.RunDir(root, issue, 0)), "written-tests.json")
}

func keepWritten(root string, issue int, head string, r *jittest.Result) {
	path := writtenPath(root, issue)
	data, err := json.MarshalIndent(writtenFile{Head: head, Result: r}, "", "  ")
	if err != nil || os.MkdirAll(filepath.Dir(path), 0o755) != nil {
		return
	}
	_ = os.WriteFile(path, data, 0o644)
}

// writtenOf are the tests written of this version of a lane's pull request,
// when there are some.
func writtenOf(root string, issue int, head string) *jittest.Result {
	data, err := os.ReadFile(writtenPath(root, issue))
	if err != nil {
		return nil
	}
	var f writtenFile
	if json.Unmarshal(data, &f) != nil || f.Head == "" || f.Head != head {
		return nil
	}
	return f.Result
}

// hostGit runs git in a lane's worktree, in the repository's lock.
func hostGit(ctx context.Context, dir string, args ...string) (string, error) {
	return gitlock.Output(ctx, dir, 2*time.Minute, args...)
}

// testerRound is one round of the tester for a review: the first, or the
// one after the reviewer sent the tests back.
type testerRound struct {
	// round is 1 for the first tests of a version, 2 for the first redo.
	round int
	// why is the reviewer's reason for sending the tests back; "" for the
	// first round.
	why string
	// before is what the earlier round wrote, for the tester to be told.
	before *jittest.Result
}

// written has the tester write tests of the lane's change, and the engine
// run and judge them. It returns the result: with an Error and no tests
// when there are none this round (a language tests are not written for, a
// tester that failed or broke its rule): the review goes on without them,
// and its comment says why. How often the version's tests were sent back is
// the caller's to set. An error is the engine stopping, or (an unchecked
// one) what the tester was to read could not be checked: the review is made
// again, and nothing is kept for the version.
func (s *ReviewStep) written(ctx context.Context, lane Lane, rc *reviewer.ReviewContext, diff string, run *reviewer.TestRun,
	settings reviewer.ReviewSettings, dir string, w testerRound) (*jittest.Result, error) {
	start := s.now()
	none := func(format string, args ...any) (*jittest.Result, error) {
		return &jittest.Result{Error: fmt.Sprintf(format, args...), Duration: s.now().Sub(start)}, nil
	}
	framework, example, rules, ok := jittest.Convention(rc.Language)
	if !ok {
		return none("tests are not written for the language %q", rc.Language)
	}
	if strings.TrimSpace(rc.TestCommand) == "" {
		return none("the project has no test command for this repository, so written tests could not be run")
	}
	wt := rc.WorktreePath
	// The worktree is the pull request's version and nothing else, before
	// and after: what a build left there is not taken for the tester's.
	restore := func() {
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Minute)
		defer cancel()
		if clean, err := jittest.Clean(rctx, s.git, wt); err != nil || !clean {
			if err := jittest.Restore(rctx, s.git, wt); err != nil {
				s.logf("#%d: the worktree could not be put back after the tester: %v", lane.Issue, err)
			}
		}
	}
	restore()
	defer restore()

	projects := jittest.TestProjects(wt, rc.Language)
	if jittest.NeedsTestProject(rc.Language) && len(projects) == 0 {
		return none("the project has no .NET test project to put written tests into")
	}
	c, err := agent.Build(agent.Tester, s.testerInputs(lane, rc, diff, run, w, framework, example, rules, projects), true)
	if err != nil {
		return nil, err
	}
	unanswered, err := s.Screen.Context(ctx, s.Root, lane.Issue, c)
	if err != nil {
		return nil, err
	}
	schema := json.RawMessage(testerSchema)
	if c.Untrusted {
		if schema, err = agent.SuspiciousSchema(schema); err != nil {
			return nil, err
		}
	}
	runDir := filepath.Join(dir, "tester-"+strconv.Itoa(w.round))
	env := agent.Envelope{
		Profile: s.Tester, Dir: wt, Prompt: c.Prompt, Schema: schema,
		StateRoot: s.Root, Issue: lane.Issue, RunDir: filepath.Join(runDir, "run"), Protected: s.Protected,
	}
	if err := agent.SaveEnvelope(runDir, env, c, s.now().UTC()); err != nil {
		return none("what the tester is given could not be kept: %v", err)
	}
	guard.Record(s.Root, c.Verdicts, lane.Issue)
	if unanswered != "" {
		// Not "no tests this round": the version is to be tested once the
		// classifier answers again, so the review is made again.
		return nil, unchecked(uncheckedNote("tester", unanswered))
	}
	if c.Blocked() {
		return none("the guard stopped what the tester was to read: %s", guard.Summary(guard.Blocking(c.Verdicts)))
	}
	res := s.Agents.Run(ctx, env)
	if s.Spent != nil {
		s.Spent(SpendOf(lane.Issue, SpendTester, env.Profile, res.Usage))
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if res.Status != agent.StatusOK {
		return none("the tester ended %s: %s", res.Status, res.Error)
	}
	guard.Record(s.Root, c.SuspiciousVerdicts(c.Suspicious(res.Output, res.Text)), lane.Issue)
	var answer testerAnswer
	if err := json.Unmarshal(res.Output, &answer); err != nil {
		return none("the tester's answer could not be read: %v", err)
	}

	// What it left in the worktree, as git and the files say.
	found, err := jittest.Collect(ctx, s.git, wt, rc.Language, s.Written.Max)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return none("what the tester left in the worktree could not be read: %v", err)
	}
	if len(found.Touched) > 0 {
		reason := "the tester changed files of the pull request (" + strings.Join(found.Touched, ", ") + "): it may write new test files only, and none of its tests is taken"
		guard.Record(s.Root, []guard.Verdict{{
			Result: guard.Block, Class: guard.Security, Stage: guard.StageOutput, Rule: writtenRule,
			Source: fmt.Sprintf("PR #%d, the tester", lane.PR), Reason: reason,
		}}, lane.Issue)
		return none("%s", reason)
	}
	var refused []string
	for _, r := range found.Refused {
		refused = append(refused, r.Name)
	}
	if err := jittest.Remove(wt, refused); err != nil {
		return none("what the tester left beside its tests could not be removed: %v", err)
	}
	if len(found.Tests) == 0 {
		why := "the tester wrote no test"
		if len(found.Refused) > 0 {
			why += " that is taken (" + refusals(found.Refused) + ")"
		}
		return none("%s", why)
	}
	// What the tester said of each file it wrote; a file it did not name
	// has no tests named, and counts for nothing.
	said := map[string]int{}
	for i, t := range answer.Tests {
		said[filepath.ToSlash(filepath.Clean(strings.TrimSpace(t.File)))] = i
	}
	tests := found.Tests
	var names []string
	for i := range tests {
		names = append(names, tests[i].Filename)
		if j, ok := said[filepath.ToSlash(filepath.Clean(tests[i].Filename))]; ok {
			tests[i].Names, tests[i].Checks, tests[i].Suspects = answer.Tests[j].Names, answer.Tests[j].Checks, answer.Tests[j].Suspects
		}
		// A copy for the record: the file itself is removed below.
		_ = confined.MkdirAll(runDir, filepath.Join(runDir, "written", filepath.Dir(filepath.FromSlash(tests[i].Filename))), 0o755)
		_ = confined.WriteFile(runDir, filepath.Join(runDir, "written", filepath.FromSlash(tests[i].Filename)), []byte(tests[i].Content), 0o644)
	}

	// The engine's own run, with the written tests in the worktree.
	r := s.test(ctx, lane.Issue, wt, rc.TestCommand, rc.Language, settings.TestTimeout)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	var result *jittest.Result
	if errors.Is(r.Err, context.DeadlineExceeded) {
		result = jittest.Judge(nil, jittest.TestRun{})
		result.Generated, result.Skipped = len(tests), len(tests)
		result.Error = "the project's tests ran out of time with the written tests in the worktree: none of them counts"
	} else {
		passed, failed := reviewer.ParseTestResults(r.Output)
		judged := jittest.TestRun{Output: r.Output, Err: r.Err, Passed: passed, Failed: failed}
		// The run made before the tester wrote: what this run has more is
		// the tester's, whatever it said of it.
		if run != nil {
			was, wasFailed := reviewer.ParseTestResults(run.Output)
			judged.Before = &jittest.TestRun{Output: run.Output, Err: run.Err, Passed: was, Failed: wasFailed}
		}
		result = jittest.Judge(tests, judged)
	}
	result.Summary = strings.TrimSpace(answer.Summary)
	result.Duration = s.now().Sub(start)
	if len(found.Refused) > 0 {
		s.logf("#%d: of what the tester wrote, not taken: %s", lane.Issue, refusals(found.Refused))
	}
	if err := jittest.Remove(wt, names); err != nil {
		s.logf("#%d: the written tests could not all be removed: %v", lane.Issue, err)
	}
	return result, nil
}

func refusals(refused []jittest.Refusal) string {
	var said []string
	for _, r := range refused {
		said = append(said, r.Name+": "+r.Why)
	}
	return strings.Join(said, "; ")
}

// testerInputs are what the tester is given: its instructions, the ticket
// and the owner's notes on it, the project's rules for the files the change
// touches, the change, what the engine's run of the project's tests said,
// and, when the reviewer sent its tests back, the reviewer's reason and what
// came of the tests it wrote before.
func (s *ReviewStep) testerInputs(lane Lane, rc *reviewer.ReviewContext, diff string, run *reviewer.TestRun, w testerRound,
	framework, example, rules string, projects []string) []agent.Input {
	in := []agent.Input{
		{Kind: agent.KindInstructions, Source: "awkit", Title: "Your task", Text: s.testerInstructionsFor(lane, rc, w, framework, example, rules, projects)},
		{Kind: agent.KindTicket, Source: fmt.Sprintf("issue #%d", lane.Issue), Title: "The ticket", Text: rc.Ticket},
	}
	if notes := lanenote.Text(s.Root, lane.Issue); notes != "" {
		in = append(in, agent.Input{Kind: agent.KindOwnerNote, Source: fmt.Sprintf("issue #%d, the owner's notes", lane.Issue), Title: "The owner's notes on the ticket", Text: notes})
	}
	in = append(in, s.rulesFor(reviewer.ChangedPaths(diff))...)
	in = append(in, agent.Input{Kind: agent.KindDiff, Source: fmt.Sprintf("PR #%d", lane.PR), Title: "The change", Text: diff, MaxChars: maxDiffChars})
	in = append(in, testInputs(run)...)
	if w.why != "" {
		text := "The reviewer sent the tests you wrote before back to you, for this reason:\n\n" + w.why
		if w.before != nil {
			text += "\n\nWhat came of those tests (they are gone from the worktree):\n\n" + writtenAccount(w.before, 0)
		}
		in = append(in, agent.Input{Kind: agent.KindReview, Source: fmt.Sprintf("PR #%d, the reviewer", lane.PR), Title: "Why your tests were sent back", Text: text})
	}
	return in
}

func (s *ReviewStep) testerInstructionsFor(lane Lane, rc *reviewer.ReviewContext, w testerRound, framework, example, rules string, projects []string) string {
	where := ""
	if len(projects) > 0 {
		where = " A test builds only in a test project: put each file in one of these folders, and nowhere else: `" + strings.Join(projects, "`, `") + "`."
	}
	text := strings.NewReplacer(
		"{{pr}}", strconv.Itoa(lane.PR),
		"{{issue}}", strconv.Itoa(lane.Issue),
		"{{how_many}}", howMany(s.Written.Max),
		"{{framework}}", framework,
		"{{rules}}", rules,
		"{{example}}", example,
		"{{projects}}", where,
		"{{command}}", rc.TestCommand,
		"{{test_names}}", testNames(rc.Language),
	).Replace(strings.TrimSpace(testerInstructions))
	if w.why != "" {
		text += "\n\n## The reviewer sent your tests back\n\nYou wrote tests of this version before, and the reviewer sent them back: its reason, and what came of those tests, are given below. Write the tests again with that in mind. The files you wrote before are gone."
	}
	return text
}

// howMany is what the tester is told of how much to write: what it takes to
// test the change through, within the number of files the project sets when
// it sets one.
func howMany(max int) string {
	if max > 0 {
		return fmt.Sprintf("The project takes %d test files at most: write as many tests in them as that takes, the ones that matter most first.", max)
	}
	return "Write as many files, and as many tests in each, as that takes."
}

// writtenAccount is what a person, the reviewer or the tester is told of
// the written tests: how each did, what it checks, what the run said of one
// that failed, and each file as it was written. source is how much of each
// file is given; 0 gives none.
func writtenAccount(r *jittest.Result, source int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d test file(s): %d passed, %d failed, %d did not count", r.Generated, r.Passed, r.Failed, r.Skipped)
	if r.Unplaced > 0 {
		fmt.Fprintf(&b, "; %d more failure(s) with them in the worktree, in no file the engine can tell", r.Unplaced)
	}
	if r.Dismissed > 0 {
		fmt.Fprintf(&b, ", %d left out by the reviewer", r.Dismissed)
	}
	b.WriteString(".\n")
	if r.Error != "" {
		b.WriteString(r.Error + "\n")
	}
	if r.Summary != "" {
		b.WriteString("\nThe tester's account: " + r.Summary + "\n")
	}
	for _, o := range r.Tests {
		state := o.State
		if state == jittest.StateSkipped {
			state = "did not count"
		}
		fmt.Fprintf(&b, "\n### `%s`: %s\n", o.Label(), state)
		if len(o.Test.Names) > 0 && !o.Unplaced {
			b.WriteString("Tests: " + strings.Join(o.Test.Names, ", ") + "\n")
		}
		if o.Test.Checks != "" {
			b.WriteString("Checks: " + o.Test.Checks + "\n")
		}
		if o.Test.Suspects != "" {
			b.WriteString("The tester believes the change is at fault: " + o.Test.Suspects + "\n")
		}
		if o.Error != "" {
			b.WriteString("What the engine's run said:\n" + o.Error + "\n")
		}
		if o.Note != "" {
			b.WriteString("The engine's note: " + o.Note + "\n")
		}
		if source > 0 && o.Test.Content != "" {
			content := o.Test.Content
			if len(content) > source {
				content = content[:source] + "\n(the rest of the file is left out)"
			}
			b.WriteString("```\n" + strings.TrimRight(content, "\n") + "\n```\n")
		}
	}
	return b.String()
}

// How much of the written tests the reviewer is given: of each file, and in
// all.
const (
	maxWrittenFileChars = 6000
	maxWrittenChars     = 40000
)

// writtenInputs are what the reviewer is told of the written tests: the
// engine's count of them, and each test with what it checks, how it did and
// its source. The tests and the tester's words are an agent's, and are
// trusted no more than that.
func writtenInputs(r *jittest.Result) []agent.Input {
	if r == nil {
		return nil
	}
	if len(r.Tests) == 0 {
		return []agent.Input{{Kind: agent.KindTestResult, Source: "engine", Title: "The tests another agent was to write of this change",
			Text: "There are none for this version: " + r.Error + "."}}
	}
	return []agent.Input{{
		Kind: agent.KindTestResult, Source: "the tester's tests, run by the engine", Title: "The tests another agent wrote of this change",
		Quotes: []string{guard.Agent}, MaxChars: maxWrittenChars,
		Text: "Another agent, the tester, wrote these tests of the change, and the engine ran the project's tests with them in the worktree. They are not part of the pull request.\n\n" +
			writtenAccount(r, maxWrittenFileChars),
	}}
}

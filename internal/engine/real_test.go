package engine

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/agent"
	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/jittest"
	"github.com/silver2dream/ai-workflow-kit/internal/reviewer"
	"github.com/silver2dream/ai-workflow-kit/internal/sandbox"
)

// withAwkit runs agents with the command-policy hook of a given awkit: in a
// test, this program is not awkit.
type withAwkit struct {
	runner *agent.Runner
	awkit  string
}

func (w withAwkit) Run(ctx context.Context, env agent.Envelope) agent.Result {
	env.Awkit = w.awkit
	return w.runner.Run(ctx, env)
}

// TestRealReview has the real reviewer (the claude CLI, with the reviewer's
// default settings) review a small change in a project of its own, and the
// review's own decision act on it, through a publisher that only records.
// No GitHub is reached: the review's reads of it are stood in for, and the
// package's stand-in gh is first on the PATH. It is skipped unless
// AWKIT_REAL_AGENTS names an awkit built from this tree: it calls a model,
// and CI has no login.
func TestRealReview(t *testing.T) {
	awkit := os.Getenv("AWKIT_REAL_AGENTS")
	if awkit == "" {
		t.Skip("set AWKIT_REAL_AGENTS to an awkit built from this tree to run the real reviewer")
	}
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ".ai", "config.yaml"), reviewConfig)
	writeFile(t, filepath.Join(root, ".claude", "rules", "go-style.md"), "---\npaths: [\"*.go\"]\n---\n# Go style\n\nEvery exported function has a doc comment.\n")

	wt := filepath.Join(root, ".worktrees", "issue-12")
	writeFile(t, filepath.Join(wt, "go.mod"), "module example.com/rally\n\ngo 1.22\n")
	gitIn(t, wt, "init", "-q")
	gitIn(t, wt, "add", "-A")
	gitIn(t, wt, "commit", "-qm", "[chore] start the module")
	writeFile(t, filepath.Join(wt, "score.go"), "package rally\n\nimport \"fmt\"\n\n// Score shows a rally's score: the two players' points, joined by a dash.\nfunc Score(a, b int) string {\n\treturn fmt.Sprintf(\"%d-%d\", a, b)\n}\n")
	writeFile(t, filepath.Join(wt, "score_test.go"), "package rally\n\nimport \"testing\"\n\nfunc TestScore(t *testing.T) {\n\tif got := Score(1, 2); got != \"1-2\" {\n\t\tt.Errorf(\"Score(1, 2) = %q, want 1-2\", got)\n\t}\n\tif got := Score(10, 0); got != \"10-0\" {\n\t\tt.Errorf(\"Score(10, 0) = %q, want 10-0\", got)\n\t}\n}\n")
	gitIn(t, wt, "add", "-A")
	gitIn(t, wt, "commit", "-qm", "[feat] show a rally's score")
	diff := gitIn(t, wt, "diff", "HEAD~1", "HEAD")

	rec := &recordingPublisher{}
	runner := agent.NewRunner()
	step := &ReviewStep{
		Root: root, Agents: withAwkit{runner, awkit}, Publisher: EnginePublisher{rec},
		prepare: func(context.Context, reviewer.PrepareReviewOptions) (*reviewer.ReviewContext, error) {
			return &reviewer.ReviewContext{
				PRNumber: 30, IssueNumber: 12, CIStatus: "passed", WorktreePath: wt,
				TestCommand: "go test ./...", Language: "go",
				Ticket:      "# Show a rally's score\n\n## Acceptance Criteria\n- [ ] Score(a, b) returns the two points joined by a dash: \"1-2\" for 1 and 2\n- [ ] All tests pass\n",
				CommitsJSON: "- " + strings.TrimSpace(gitIn(t, wt, "log", "-1", "--format=%h %s")),
			}, nil
		},
		diff: func(context.Context, int, time.Duration) (string, error) { return diff, nil },
	}
	step.defaults()
	step.Profile.USD = 2

	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Minute)
	defer cancel()
	lane := Lane{Issue: 12, State: Reviewing, PR: 30, Seq: 3}
	tr, err := step.Review(ctx, lane)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("the reviewer (%s %s) moved the lane to %s (%s): %s", step.Profile.Backend, step.Profile.Model, tr.To, tr.Cause, tr.Note)
	t.Logf("what the review did:\n%s", strings.Join(rec.calls, "\n"))
	answer, _ := os.ReadFile(filepath.Join(agent.RunDir(root, 12, 3), "reviewer-1", "try-1", "answer.json"))
	t.Logf("the reviewer's answer:\n%s", answer)
	events := eventsWith(t, root, `"role":"reviewer"`)
	t.Logf("its run, as the event log has it:\n%s", strings.Join(events, "\n"))
	if _, err := Apply(&lane, tr); err != nil {
		t.Fatal(err)
	}
	// The change does what the ticket asks, and its test covers it: a
	// review that reads it approves, and its evidence holds.
	if tr.To != Merged || !strings.Contains(strings.Join(rec.calls, "\n"), "merge 30 squash") {
		t.Fatalf("the change was not merged: %+v", tr)
	}
	if len(events) == 0 {
		t.Error("the reviewer's run is not in the event log")
	}
}

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.email=t@example.invalid", "-c", "user.name=t", "-c", "core.autocrlf=false"}, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

const (
	rallyStart = "package rally\n\n// Serve starts a rally.\nfunc Serve() string { return \"serve\" }\n"
	rallyScore = "\n// Score is the difference of two players' points.\nfunc Score(a, b int) int { return a - b }\n"
	rallyLet   = "\n// Let calls a let.\nfunc Let() string { return \"let\" }\n"
)

// TestRealResolve has a real resolver (claude, then codex, each with the
// resolver's defaults for that backend) resolve a conflict in a project of
// its own: the pull request and the base each added a function at the end
// of the same file, and both are to be kept. The remote is a repository on
// disk; no GitHub is reached. It is skipped unless AWKIT_REAL_AGENTS names
// an awkit built from this tree.
func TestRealResolve(t *testing.T) {
	awkit := os.Getenv("AWKIT_REAL_AGENTS")
	if awkit == "" {
		t.Skip("set AWKIT_REAL_AGENTS to an awkit built from this tree to run the real resolver")
	}
	for _, backend := range []string{agent.ClaudeCode, agent.Codex} {
		t.Run(backend, func(t *testing.T) {
			program := map[string]string{agent.ClaudeCode: "claude", agent.Codex: "codex"}[backend]
			if _, err := exec.LookPath(program); err != nil {
				t.Skipf("%s is not on the PATH", program)
			}
			f := newRepoFixture(t,
				map[string]string{"go.mod": "module example.com/rally\n\ngo 1.22\n", "rally.go": rallyStart},
				map[string]string{"rally.go": rallyStart + rallyScore},
				map[string]string{"rally.go": rallyStart + rallyLet})
			p, err := agent.Resolve(agent.Resolver, agent.Profile{Backend: backend}, agent.Override{Minutes: 10, USD: 2})
			if err != nil {
				t.Fatal(err)
			}
			f.step.Profile = p
			f.step.Agents = withAwkit{agent.NewRunner(), awkit}

			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
			defer cancel()
			tr, err := f.step.Resolve(ctx, f.lane)
			if err != nil {
				t.Fatal(err)
			}
			answer, _ := os.ReadFile(filepath.Join(agent.RunDir(f.root, 12, 50), "round-1", "resolver", "try-1", "answer.json"))
			t.Logf("the resolver (%s %s) moved the lane to %s (%s): %s\nits answer:\n%.3000s", p.Backend, p.Model, tr.To, tr.Cause, tr.Note, answer)
			t.Logf("its run:\n%s", strings.Join(eventsWith(t, f.root, `"role":"resolver"`), "\n"))
			if tr.To != Reviewing {
				t.Fatalf("not resolved: %+v", tr)
			}
			got := f.remote("rally.go")
			if !strings.Contains(got, "func Score(a, b int) int") || !strings.Contains(got, "func Let() string") || hasMarker([]byte(got)) {
				t.Fatalf("the remote has:\n%s", got)
			}
			// What was pushed builds.
			check := t.TempDir()
			gitIn(t, check, "clone", "-q", "-b", "feat/ai-issue-12", f.origin, ".")
			build := exec.Command("go", "build", "./...")
			build.Dir = check
			if out, err := build.CombinedOutput(); err != nil {
				t.Errorf("the resolution does not build: %v\n%s", err, out)
			}
		})
	}
}

// TestRealResolveInAContainer is TestRealResolve with the resolver in its
// container (task 3.3a): the project's agent image, a network that reaches
// nothing but the egress proxy, the proxy putting in this computer's logins,
// and git in the container on the repository's .git mounted read only. No
// GitHub is reached. It is skipped unless AWKIT_REAL_CONTAINERS names the
// backends to run, comma separated (codex, claude-code); the image of a Go
// 1.22 project must be built (awkit image build), and AWKIT_EGRESS_DIR may
// name the proxy's folder.
func TestRealResolveInAContainer(t *testing.T) {
	backends := os.Getenv("AWKIT_REAL_CONTAINERS")
	if backends == "" {
		t.Skip("set AWKIT_REAL_CONTAINERS to the backends whose resolver runs in a container (codex, claude-code)")
	}
	for _, backend := range strings.Split(backends, ",") {
		backend = strings.TrimSpace(backend)
		t.Run(backend, func(t *testing.T) {
			f := newRepoFixture(t,
				map[string]string{"go.mod": "module example.com/rally\n\ngo 1.22\n", "rally.go": rallyStart},
				map[string]string{"rally.go": rallyStart + rallyScore},
				map[string]string{"rally.go": rallyStart + rallyLet})
			cfg, err := config.Load(f.root)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
			defer cancel()
			box, err := sandbox.New(ctx, sandbox.Options{Root: f.root, Cfg: cfg, Log: t.Logf})
			if err != nil {
				t.Fatal(err)
			}
			defer box.Close()
			p, err := agent.Resolve(agent.Resolver, agent.Profile{Backend: backend}, agent.Override{Minutes: 10, USD: 2})
			if err != nil {
				t.Fatal(err)
			}
			f.step.Profile = p
			f.step.Agents = &sandbox.Runner{Inner: agent.NewRunner(), Sandbox: box}

			tr, err := f.step.Resolve(ctx, f.lane)
			if err != nil {
				t.Fatal(err)
			}
			answer, _ := os.ReadFile(filepath.Join(agent.RunDir(f.root, 12, 50), "round-1", "resolver", "try-1", "answer.json"))
			runs := eventsWith(t, f.root, `"role":"resolver"`)
			t.Logf("the resolver (%s %s, in %s) moved the lane to %s (%s): %s\nits answer:\n%.3000s", p.Backend, p.Model, box.Image(), tr.To, tr.Cause, tr.Note, answer)
			t.Logf("its run:\n%s", strings.Join(runs, "\n"))
			t.Logf("its connections:\n%s", strings.Join(eventsWith(t, f.root, `"type":"egress"`), "\n"))
			if tr.To != Reviewing {
				t.Fatalf("not resolved: %+v", tr)
			}
			if !slices.ContainsFunc(runs, func(line string) bool { return strings.Contains(line, `"image":"`+box.Image()+`"`) }) {
				t.Fatal("the resolver's run does not say it ran in the image")
			}
			got := f.remote("rally.go")
			if !strings.Contains(got, "func Score(a, b int) int") || !strings.Contains(got, "func Let() string") || hasMarker([]byte(got)) {
				t.Fatalf("the remote has:\n%s", got)
			}
			check := t.TempDir()
			gitIn(t, check, "clone", "-q", "-b", "feat/ai-issue-12", f.origin, ".")
			build := exec.Command("go", "build", "./...")
			build.Dir = check
			if out, err := build.CombinedOutput(); err != nil {
				t.Errorf("the resolution does not build: %v\n%s", err, out)
			}
		})
	}
}

// What a tester's container does in TestRealWrittenTestsInAContainer: the
// first writes two tests, one of them failing, and two files that are no
// written tests; the second changes the pull request's own files as well.
const (
	writesTests = `cat > score_jittest_test.go <<'EOF'
package rally

import "testing"

func TestScoreEdges(t *testing.T) {
	if got := Score(0, 0); got != "0-0" {
		t.Fatalf("Score(0, 0) = %q", got)
	}
}
EOF
cat > order_jittest_test.go <<'EOF'
package rally

import "testing"

func TestScoreOrder(t *testing.T) {
	if got := Score(1, 2); got != "2-1" {
		t.Fatalf("Score(1, 2) = %q", got)
	}
}
EOF
echo "what the tester thought" > notes.txt
mkdir -p .tester && cp score_jittest_test.go .tester/hidden_jittest_test.go
`
	changesTheChange = `printf 'package rally\n\n// Score always says love all.\nfunc Score(a, b int) string { return "0-0" }\n' > score.go
rm score_test.go
cat > score_jittest_test.go <<'EOF'
package rally

import "testing"

func TestScoreEdges(t *testing.T) {
	if got := Score(0, 0); got != "0-0" {
		t.Fatalf("Score(0, 0) = %q", got)
	}
}
EOF
`
)

// TestRealWrittenTestsInAContainer has a real container write what a tester
// would (a shell stands in for the agent's tools: no model is asked and
// nothing is signed in), and the engine do its side of the written tests for
// real (design.md §5.8, 3.3f): the git of this computer says what is new in
// the lane's worktree, the project's tests run in the lane's verify
// container with the written tests there, each written test is judged by
// that run, and the worktree is left as the pull request has it. A tester
// that changes the pull request's files has the worktree put back, and none
// of its tests taken. It is skipped unless AWKIT_REAL_CONTAINERS names
// written; the image of a Go 1.22 project must be built (awkit image build),
// and AWKIT_EGRESS_DIR may name the proxy's folder.
func TestRealWrittenTestsInAContainer(t *testing.T) {
	if !slices.Contains(strings.Split(os.Getenv("AWKIT_REAL_CONTAINERS"), ","), "written") {
		t.Skip("set AWKIT_REAL_CONTAINERS to written to have a real container write tests and the engine run them")
	}
	f := &testerFixture{reviewFixture: newReviewFixture(t)}
	// The project's repository, and the lane's worktree of it.
	const score = "package rally\n\nimport \"fmt\"\n\n// Score says a score.\nfunc Score(a, b int) string { return fmt.Sprintf(\"%d-%d\", a, b) }\n"
	const scoreTest = "package rally\n\nimport \"testing\"\n\nfunc TestScore(t *testing.T) {\n\tif got := Score(3, 1); got != \"3-1\" {\n\t\tt.Fatalf(\"Score(3, 1) = %q\", got)\n\t}\n}\n"
	for name, text := range map[string]string{"go.mod": "module example.com/rally\n\ngo 1.22\n", "score.go": score, "score_test.go": scoreTest, ".gitignore": ".ai/state/\n"} {
		writeFile(t, filepath.Join(f.root, name), text)
	}
	gitIn(t, f.root, "init", "-q", "-b", "develop")
	for _, kv := range [][2]string{{"user.email", "t@example.invalid"}, {"user.name", "t"}, {"core.autocrlf", "false"}} {
		gitIn(t, f.root, "config", kv[0], kv[1])
	}
	gitIn(t, f.root, "add", "-A")
	gitIn(t, f.root, "commit", "-qm", "[feat] add score")
	f.wt = filepath.Join(t.TempDir(), "wt")
	gitIn(t, f.root, "worktree", "add", "-q", "-b", "feat/ai-issue-12", f.wt)
	f.rc.WorktreePath = f.wt

	cfg, err := config.Load(f.root)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	box, err := sandbox.New(ctx, sandbox.Options{Root: f.root, Cfg: cfg, Log: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	defer box.Close()
	defer box.DropCache(context.Background(), f.lane.Issue)

	f.step.Written = WrittenTests{Enabled: true, Max: 2, Redos: 0}
	f.step.Protected = []string{"develop", "main"}
	f.step.Log = &f.log
	f.step.test = containerTests(box)
	scripts := []string{writesTests, changesTheChange}
	answer := func(files map[string]string) json.RawMessage {
		var tests []map[string]any
		for _, file := range []string{"score_jittest_test.go", "order_jittest_test.go"} {
			if name, ok := files[file]; ok {
				tests = append(tests, map[string]any{"file": file, "names": []string{name}, "checks": "what " + name + " says", "suspects": ""})
			}
		}
		data, _ := json.Marshal(map[string]any{"tests": tests, "summary": "the score at its edges and in its order"})
		return data
	}
	answers := []json.RawMessage{
		// The tester misnames the test that fails: the engine finds it all
		// the same, by comparing its run with the one made before.
		answer(map[string]string{"score_jittest_test.go": "TestScoreEdges", "order_jittest_test.go": "TestScoreOrdre"}),
		answer(map[string]string{"score_jittest_test.go": "TestScoreEdges"}),
	}
	f.agents.answer = func(env agent.Envelope) agent.Result {
		if env.Profile.Role != agent.Tester {
			return agent.Result{Status: agent.StatusOK, Output: onTests(9, testsAccept, "")}
		}
		// The tester's tools, stood in for: a command in a container that
		// has the lane's worktree.
		round := len(f.ofRole(agent.Tester)) - 1
		out, err := box.Verify(ctx, f.lane.Issue, env.Dir, scripts[round])
		if err != nil {
			t.Errorf("the container that writes as the tester would: %v\n%s", err, out)
		}
		return agent.Result{Status: agent.StatusOK, Output: answers[round], Usage: agent.Usage{DurationMS: 1000}}
	}
	clean := func() bool {
		return strings.TrimSpace(gitIn(t, f.wt, "status", "--porcelain", "--untracked-files=all")) == ""
	}

	// A tester that writes two tests, one of them failing.
	if tr := f.review(); tr.To != Merged {
		t.Fatalf("transition: %+v\n%s", tr, f.log.String())
	}
	got := f.submitted[0].GeneratedTests
	if got == nil {
		t.Fatalf("no written tests reached the review's decision\n%s", f.log.String())
	}
	t.Logf("the written tests, as the review's comment has them:\n%s\nwhat the implementer would be given:\n%s", got.FormatComment(), got.FormatFailures())
	if got.Generated != 2 || got.Passed != 1 || got.Failed != 1 || got.Skipped != 0 || got.Error != "" {
		t.Fatalf("the written tests: %+v", got)
	}
	for _, o := range got.Tests {
		switch o.Test.Filename {
		case "score_jittest_test.go":
			if o.State != jittest.StatePassed {
				t.Errorf("the test that holds: %+v", o)
			}
		case "order_jittest_test.go":
			if o.State != jittest.StateFailed || !strings.Contains(o.Error, "failed, and not named by the tester: TestScoreOrder") || !strings.Contains(o.Error, `Score(1, 2) = "1-2"`) {
				t.Errorf("the test that fails, with what the container's run said of it: %+v", o)
			}
			if o.Note != "named by the tester, and not in the run: TestScoreOrdre" {
				t.Errorf("the name the tester gave that the run does not have: %q", o.Note)
			}
		default:
			t.Errorf("taken as a written test: %s", o.Test.Filename)
		}
	}
	if said := f.log.String(); !strings.Contains(said, "notes.txt") || !strings.Contains(said, ".tester/hidden_jittest_test.go") {
		t.Errorf("what was not taken is not said:\n%s", said)
	}
	if !clean() {
		t.Fatalf("the worktree is not as the pull request has it:\n%s", gitIn(t, f.wt, "status", "--porcelain", "--untracked-files=all"))
	}
	kept, err := os.ReadFile(filepath.Join(agent.RunDir(f.root, 12, 41), "tester-1", "written", "order_jittest_test.go"))
	if err != nil || !strings.Contains(string(kept), "func TestScoreOrder") {
		t.Errorf("the copy of a written test: %v\n%s", err, kept)
	}
	if prompt := f.ofRole(agent.Reviewer)[0].Prompt; !strings.Contains(prompt, "`order_jittest_test.go`: failed") || !strings.Contains(prompt, "func TestScoreOrder") {
		t.Errorf("the reviewer is not given the written tests:\n%s", prompt)
	}

	// The next version of the pull request: its tester changes the change.
	gitIn(t, f.wt, "commit", "--allow-empty", "-qm", "[fix] the next version")
	f.lane = Lane{Issue: 12, State: Reviewing, PR: 30, Seq: 42}
	if tr := f.review(); tr.To != Merged {
		t.Fatalf("transition: %+v\n%s", tr, f.log.String())
	}
	got = f.submitted[1].GeneratedTests
	if got == nil || got.Generated != 0 || len(got.Tests) != 0 || !strings.Contains(got.Error, "the tester changed files of the pull request (score.go, score_test.go)") {
		t.Fatalf("the written tests of a tester that changed the change: %+v", got)
	}
	if data, _ := os.ReadFile(filepath.Join(f.wt, "score.go")); string(data) != score || !clean() {
		t.Fatalf("the worktree was not put back: %q\n%s", data, gitIn(t, f.wt, "status", "--porcelain", "--untracked-files=all"))
	}
	if _, err := os.Stat(filepath.Join(f.wt, "score_test.go")); err != nil {
		t.Errorf("the pull request's own test is not back: %v", err)
	}
	record, err := os.ReadFile(filepath.Join(f.root, ".ai", "state", "events", "guard.jsonl"))
	if err != nil || !strings.Contains(string(record), writtenRule) {
		t.Errorf("the engine's record of the breach: %s %v", record, err)
	}
	t.Logf("the engine said:\n%s", f.log.String())
}

package engine

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/agent"
	"github.com/silver2dream/ai-workflow-kit/internal/config"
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

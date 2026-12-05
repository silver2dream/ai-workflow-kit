package jittest

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"sort"
	"strings"

	"github.com/silver2dream/ai-workflow-kit/internal/confined"
	"github.com/silver2dream/ai-workflow-kit/internal/repo"
)

// The tests of a pull request's change can be written by an agent of their
// own, the tester, which works in the lane's worktree with tools (design.md
// §5.8, 3.3f). What it leaves there is not believed as it stands: the engine
// takes only new test files named as generated tests are, runs the
// project's tests itself, judges each written test by its name in that run,
// and puts the worktree back as the pull request has it. This file is that
// side of it; the agent's run is the engine's.

// MaxTestBytes is the most one written test file may hold.
const MaxTestBytes = 64 << 10

// Marker is what the name of every written test file holds: the files are
// told from the project's own by it, taken and removed.
const Marker = "jittest"

// Convention is what a tester is told of writing tests for a language: the
// framework, an example of where a file goes and how it is named, and the
// rules of that toolchain. ok is false for a language tests cannot be
// written for.
func Convention(language string) (framework, fileExample, instructions string, ok bool) {
	c, ok := conventions[repo.ToolchainOf(language)]
	return c.Framework, c.FileExample, c.Instructions, ok
}

// TestProjects are the folders of a worktree a written test may go into,
// for a toolchain whose tests build only in a test project (.NET): nil for
// the others, which take a test anywhere.
func TestProjects(workDir, language string) []string {
	if !NeedsTestProject(language) {
		return nil
	}
	return findDotnetTestProjects(workDir)
}

// Git runs git in a folder and returns what it printed.
type Git func(ctx context.Context, dir string, args ...string) (string, error)

// Collected is what a tester left in a worktree, as the engine found it.
type Collected struct {
	// Tests are the files taken: new, named as written tests are, test
	// files of the language, files of their own within the size limit.
	Tests []GeneratedTest
	// Touched are the files of the pull request the tester changed or
	// removed: it may write new test files and nothing else.
	Touched []string
	// Refused are the new files that are not taken, each with why; they
	// are removed with the rest.
	Refused []Refusal
}

// Refusal is a new file of the worktree that is not taken as a written
// test, and why.
type Refusal struct {
	Name, Why string
}

// NeedsTestProject says whether a language's tests build only in a test
// project (.NET).
func NeedsTestProject(language string) bool {
	return repo.ToolchainOf(language) == repo.ToolchainDotnet
}

// Collect reads what a tester left in the worktree workDir: git says which
// files are new and which of the pull request's were changed, and each new
// file is read under the worktree. At most max files are taken, in the order
// of their names; a max of 0 takes them all. With .NET, a test is taken only
// from a test project.
func Collect(ctx context.Context, git Git, workDir, language string, max int) (Collected, error) {
	var c Collected
	out, err := git(ctx, workDir, "status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil {
		return c, fmt.Errorf("git status: %w", err)
	}
	var fresh []string
	fields := strings.Split(out, "\x00")
	for i := 0; i < len(fields); i++ {
		entry := fields[i]
		if len(entry) < 4 {
			continue
		}
		state, name := entry[:2], entry[3:]
		if state == "??" {
			fresh = append(fresh, name)
			continue
		}
		c.Touched = append(c.Touched, name)
		// A rename or a copy names the file it came from next.
		if state[0] == 'R' || state[0] == 'C' {
			i++
		}
	}
	sort.Strings(fresh)
	projects := TestProjects(workDir, language)
	dotnet := NeedsTestProject(language)
	for _, name := range fresh {
		refuse := func(why string) { c.Refused = append(c.Refused, Refusal{Name: name, Why: why}) }
		switch {
		case !strings.Contains(strings.ToLower(path.Base(name)), Marker):
			refuse("its name does not hold " + Marker)
			continue
		case hidden(name):
			refuse("its name, or a folder's it is in, starts with a dot")
			continue
		case dotnet && !inAnyDir(name, projects):
			refuse("it is in no test project")
			continue
		case !repo.IsTestFile(name):
			refuse("it is no test file")
			continue
		case max > 0 && len(c.Tests) >= max:
			refuse(fmt.Sprintf("more than the %d that were asked for", max))
			continue
		}
		info, err := confined.Lstat(workDir, name)
		if err != nil || !info.Mode().IsRegular() {
			refuse("it is no file of its own")
			continue
		}
		if info.Size() > MaxTestBytes {
			refuse(fmt.Sprintf("it is larger than %d KB", MaxTestBytes>>10))
			continue
		}
		data, err := confined.ReadFile(workDir, name)
		if err != nil {
			refuse("it could not be read")
			continue
		}
		c.Tests = append(c.Tests, GeneratedTest{Filename: name, Content: string(data)})
	}
	return c, nil
}

// hidden says whether a part of a path has a name that starts with a dot: a
// folder (.git, .github, .ai), or the file itself, which the toolchains pass
// over. No written test is there.
func hidden(name string) bool {
	for _, part := range strings.Split(name, "/") {
		if strings.HasPrefix(part, ".") {
			return true
		}
	}
	return false
}

// Remove removes the named files of a worktree, each under the worktree: a
// file that is gone already is no error.
func Remove(workDir string, names []string) error {
	var failed []error
	for _, name := range names {
		if err := confined.RemoveAll(workDir, name); err != nil {
			failed = append(failed, fmt.Errorf("%s: %w", name, err))
		}
	}
	return errors.Join(failed...)
}

// Restore puts a worktree back as its commit has it: what is tracked as
// committed, and what is neither tracked nor ignored removed (a repository
// an agent left there too).
func Restore(ctx context.Context, git Git, workDir string) error {
	if _, err := git(ctx, workDir, "reset", "--hard", "HEAD"); err != nil {
		return fmt.Errorf("git reset: %w", err)
	}
	if _, err := git(ctx, workDir, "clean", "-ffd"); err != nil {
		return fmt.Errorf("git clean: %w", err)
	}
	return nil
}

// Clean says whether a worktree is as its commit has it.
func Clean(ctx context.Context, git Git, workDir string) (bool, error) {
	out, err := git(ctx, workDir, "status", "--porcelain=v1", "--untracked-files=all")
	if err != nil {
		return false, fmt.Errorf("git status: %w", err)
	}
	return strings.TrimSpace(out) == "", nil
}

// TestRun is the engine's run of the project's tests with the written tests
// in the worktree: what it printed, how it ended, and the tests it names as
// passed and as failed.
type TestRun struct {
	Output         string
	Err            error
	Passed, Failed map[string]bool
}

// The states of a written test.
const (
	StatePassed    = "passed"
	StateFailed    = "failed"
	StateSkipped   = "skipped"
	StateDismissed = "dismissed"
)

// Judge says how each written test did in the engine's run of the project's
// tests, by the names the tester gave of the tests in it: a file with a
// test that failed has failed; one whose tests all passed has passed; one
// with a test the run does not name was not run, and counts for nothing. A
// run that did not build counts for nothing at all: the written tests are
// what broke it, or the change is, and the project's own tests say which.
func Judge(tests []GeneratedTest, run TestRun) *Result {
	r := &Result{Generated: len(tests)}
	if len(tests) == 0 {
		return r
	}
	if isCompileError(run.Output) {
		r.Skipped = len(tests)
		r.Error = "the tests did not build with the written tests in the worktree: none of them counts"
		for _, t := range tests {
			r.Tests = append(r.Tests, TestOutcome{Test: t, State: StateSkipped, Error: "the run did not build"})
		}
		return r
	}
	for _, t := range tests {
		o := TestOutcome{Test: t}
		var failed, missing []string
		for _, name := range t.Names {
			switch {
			case named(run.Failed, name):
				failed = append(failed, name)
			case !named(run.Passed, name):
				missing = append(missing, name)
			}
		}
		switch {
		case len(t.Names) == 0:
			o.State, o.Error = StateSkipped, "the tester named no test in it"
		case len(failed) > 0:
			o.State = StateFailed
			o.Error = "failed: " + strings.Join(failed, ", ")
			if detail := failureOf(run.Output, t.Filename, failed); detail != "" {
				o.Error += "\n" + detail
			}
		case len(missing) > 0:
			o.State, o.Error = StateSkipped, "not in the run: "+strings.Join(missing, ", ")
		default:
			o.State, o.Passed = StatePassed, true
		}
		switch o.State {
		case StatePassed:
			r.Passed++
		case StateFailed:
			r.Failed++
		default:
			r.Skipped++
		}
		r.Tests = append(r.Tests, o)
	}
	return r
}

// How much of a run's output is given for one written test that failed.
const (
	maxFailureLines = 40
	maxFailureChars = 3000
)

// failureOf is what a run printed of a written test that failed: the lines
// that name the file, and what follows each line that names one of the
// tests that failed, up to the next test's.
func failureOf(output, filename string, failed []string) string {
	base := path.Base(filename)
	lines := strings.Split(strings.ReplaceAll(output, "\r\n", "\n"), "\n")
	keep := make([]bool, len(lines))
	names := func(line string) bool {
		plain := strings.ReplaceAll(line, " ", "_")
		for _, name := range failed {
			if strings.Contains(line, name) || strings.Contains(plain, strings.ReplaceAll(name, " ", "_")) {
				return true
			}
		}
		return false
	}
	for i, line := range lines {
		if strings.Contains(line, base) {
			keep[i] = true
		}
		if !names(line) {
			continue
		}
		keep[i] = true
		// What follows it, while it says more of the same test.
		for j := i + 1; j < len(lines) && j <= i+12; j++ {
			next := lines[j]
			if strings.TrimSpace(next) == "" || strings.HasPrefix(next, "--- ") || strings.HasPrefix(next, "=== ") ||
				strings.HasPrefix(next, "PASS") || strings.HasPrefix(next, "FAIL") || strings.HasPrefix(next, "ok ") {
				break
			}
			keep[j] = true
		}
	}
	var out []string
	size := 0
	for i, line := range lines {
		if !keep[i] {
			continue
		}
		if len(out) == maxFailureLines || size+len(line) > maxFailureChars {
			out = append(out, "(more of the run's output is left out)")
			break
		}
		out = append(out, strings.TrimRight(line, " \t"))
		size += len(line)
	}
	return strings.Join(out, "\n")
}

// named says whether a run's set of tests has the test name: as it is, with
// its spaces as underscores (how some runners are read), as the parent of
// a subtest, or as the last part of a longer name (a method of a class, a
// function of a file, a test of a describe block).
func named(set map[string]bool, name string) bool {
	if name = strings.TrimSpace(name); name == "" {
		return false
	}
	plain := strings.ReplaceAll(name, " ", "_")
	for ran := range set {
		if ran == name {
			return true
		}
		r := strings.ReplaceAll(ran, " ", "_")
		if r == plain || strings.HasPrefix(r, plain+"/") {
			return true
		}
		for _, sep := range []string{".", "::", "/"} {
			if strings.HasSuffix(r, sep+plain) {
				return true
			}
		}
	}
	return false
}

// Discount leaves the named written tests out of the count, for the reason
// the reviewer gave: a test that failed is no failure then. A name is a
// file, or a test in it. It says which of the names matched nothing.
func (r *Result) Discount(names []string, why string) (unknown []string) {
	for _, name := range names {
		name = strings.TrimSpace(name)
		found := false
		for i := range r.Tests {
			o := &r.Tests[i]
			if o.Test.Filename != name && path.Base(o.Test.Filename) != name && !slices.Contains(o.Test.Names, name) {
				continue
			}
			found = true
			if o.State == StateDismissed {
				continue
			}
			switch o.State {
			case StatePassed:
				r.Passed--
			case StateFailed:
				r.Failed--
			default:
				r.Skipped--
			}
			o.State, o.Passed, o.Why = StateDismissed, false, why
			r.Dismissed++
		}
		if !found && name != "" {
			unknown = append(unknown, name)
		}
	}
	return unknown
}

// Failures are the written tests that failed and count: what a change is
// sent back for under the block policy.
func (r *Result) Failures() []TestOutcome {
	var failed []TestOutcome
	for _, o := range r.Tests {
		if o.State == StateFailed {
			failed = append(failed, o)
		}
	}
	return failed
}

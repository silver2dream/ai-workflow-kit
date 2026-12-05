package jittest

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// plainGit runs git in a folder: the engine's runs it in the repository's
// lock.
func plainGit(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.Output()
	return string(out), err
}

// testerRepo is a worktree as a tester finds it: a repository with a
// change committed.
func testerRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on the PATH")
	}
	dir := t.TempDir()
	for _, args := range [][]string{{"init", "-q", "-b", "feat/x"}, {"config", "user.email", "t@example.invalid"}, {"config", "user.name", "t"}, {"config", "core.autocrlf", "false"}} {
		if _, err := plainGit(t.Context(), dir, args...); err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
	}
	put(t, dir, "score.go", "package rally\n")
	put(t, dir, "score_test.go", "package rally\n")
	put(t, dir, ".gitignore", "bin/\n")
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-q", "-m", "the change"}} {
		if _, err := plainGit(t.Context(), dir, args...); err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
	}
	return dir
}

func put(t *testing.T, dir, name, text string) {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func names(tests []GeneratedTest) []string {
	var out []string
	for _, t := range tests {
		out = append(out, t.Filename)
	}
	return out
}

func refused(c Collected) map[string]string {
	out := map[string]string{}
	for _, r := range c.Refused {
		out[r.Name] = r.Why
	}
	return out
}

// What a tester left in a worktree is taken when it is a new test file named
// as written tests are; whatever else is new is refused, each for its
// reason; and a file of the pull request that was changed is said.
func TestCollect(t *testing.T) {
	dir := testerRepo(t)
	if c, err := Collect(t.Context(), plainGit, dir, "go", 5); err != nil || len(c.Tests)+len(c.Touched)+len(c.Refused) != 0 {
		t.Fatalf("a worktree nothing was done to: %+v, %v", c, err)
	}

	put(t, dir, "score_jittest_test.go", "package rally // edges\n")
	put(t, dir, "pkg/deep/Clock_JitTest_test.go", "package deep\n")
	put(t, dir, "notes.txt", "scratch\n")
	put(t, dir, "score_extra_test.go", "package rally\n")
	put(t, dir, "score_jittest.go", "package rally\n")
	put(t, dir, ".github/workflows/x_jittest_test.go", "package x\n")
	put(t, dir, "pkg/.cache/y_jittest_test.go", "package y\n")
	put(t, dir, ".dot_jittest_test.go", "package rally\n")
	put(t, dir, "jittest/plain_test.go", "package jittest\n")
	put(t, dir, "big_jittest_test.go", strings.Repeat("x", MaxTestBytes+1))
	put(t, dir, "bin/built_jittest_test.go", "package ignored\n")
	c, err := Collect(t.Context(), plainGit, dir, "go", 5)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(c.Tests); !slices.Equal(got, []string{"pkg/deep/Clock_JitTest_test.go", "score_jittest_test.go"}) {
		t.Fatalf("the tests taken: %v", got)
	}
	if c.Tests[1].Content != "package rally // edges\n" {
		t.Errorf("a test's content: %q", c.Tests[1].Content)
	}
	if len(c.Touched) != 0 {
		t.Errorf("files said to be changed: %v", c.Touched)
	}
	why := refused(c)
	for name, want := range map[string]string{
		"notes.txt":                           "its name does not hold jittest",
		"score_extra_test.go":                 "its name does not hold jittest",
		"score_jittest.go":                    "it is no test file",
		".github/workflows/x_jittest_test.go": "its name, or a folder's it is in, starts with a dot",
		"pkg/.cache/y_jittest_test.go":        "its name, or a folder's it is in, starts with a dot",
		".dot_jittest_test.go":                "its name, or a folder's it is in, starts with a dot",
		"jittest/plain_test.go":               "its name does not hold jittest",
		"big_jittest_test.go":                 "it is larger than 64 KB",
	} {
		if why[name] != want {
			t.Errorf("%s: refused for %q, want %q", name, why[name], want)
		}
	}
	if _, listed := why["bin/built_jittest_test.go"]; listed || len(why) != 8 {
		t.Errorf("what the project ignores is not the tester's to answer for: %v", why)
	}

	// All of them, where no number is asked for.
	if c, err := Collect(t.Context(), plainGit, dir, "go", 0); err != nil || len(c.Tests) != 2 || len(refused(c)) != 8 {
		t.Fatalf("no number asked for: %v, %v, %v", names(c.Tests), refused(c), err)
	}
	// No more than were asked for, in the order of their names.
	c, err = Collect(t.Context(), plainGit, dir, "go", 1)
	if err != nil || !slices.Equal(names(c.Tests), []string{"pkg/deep/Clock_JitTest_test.go"}) || refused(c)["score_jittest_test.go"] != "more than the 1 that were asked for" {
		t.Fatalf("one test asked for: %v, %v, %v", names(c.Tests), refused(c), err)
	}

	// A file of the size limit is taken; one byte more is not (above).
	put(t, dir, "atlimit_jittest_test.go", strings.Repeat("x", MaxTestBytes))
	c, _ = Collect(t.Context(), plainGit, dir, "go", 9)
	if !slices.Contains(names(c.Tests), "atlimit_jittest_test.go") {
		t.Errorf("a file of the size limit: %v", refused(c))
	}
	os.Remove(filepath.Join(dir, "atlimit_jittest_test.go"))

	// A link named as a test is no file of its own, wherever it leads.
	if err := os.Symlink(filepath.Join(dir, "score.go"), filepath.Join(dir, "link_jittest_test.go")); err == nil {
		c, _ = Collect(t.Context(), plainGit, dir, "go", 9)
		if refused(c)["link_jittest_test.go"] != "it is no file of its own" {
			t.Errorf("a link: %v", refused(c))
		}
		os.Remove(filepath.Join(dir, "link_jittest_test.go"))
	}

	// The files of the pull request: changed, removed, moved, staged.
	put(t, dir, "score.go", "package rally // changed\n")
	os.Remove(filepath.Join(dir, "score_test.go"))
	put(t, dir, "added.go", "package rally\n")
	if _, err := plainGit(t.Context(), dir, "add", "added.go"); err != nil {
		t.Fatal(err)
	}
	c, err = Collect(t.Context(), plainGit, dir, "go", 5)
	slices.Sort(c.Touched)
	if err != nil || !slices.Equal(c.Touched, []string{"added.go", "score.go", "score_test.go"}) {
		t.Fatalf("the pull request's files that were touched: %v, %v", c.Touched, err)
	}
	if _, err := Collect(t.Context(), plainGit, t.TempDir(), "go", 5); err == nil {
		t.Fatal("a folder that is no repository was read")
	}

	// A file that was moved is said once, by its new name: the name it came
	// from is not read as a file of its own.
	moved := testerRepo(t)
	if _, err := plainGit(t.Context(), moved, "mv", "score.go", "points.go"); err != nil {
		t.Fatal(err)
	}
	c, err = Collect(t.Context(), plainGit, moved, "go", 5)
	if err != nil || !slices.Equal(c.Touched, []string{"points.go"}) || len(c.Tests)+len(c.Refused) != 0 {
		t.Fatalf("a file that was moved: %+v, %v", c, err)
	}
}

// A .NET test builds only in a test project: a test elsewhere is not taken.
func TestCollect_DotnetTestProjects(t *testing.T) {
	dir := testerRepo(t)
	put(t, dir, "tests/Game.Tests/Game.Tests.csproj", `<Project><ItemGroup><PackageReference Include="xunit" /></ItemGroup></Project>`)
	put(t, dir, "src/Game/Game.csproj", `<Project></Project>`)
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-q", "-m", "projects"}} {
		if _, err := plainGit(t.Context(), dir, args...); err != nil {
			t.Fatal(err)
		}
	}
	if got := TestProjects(dir, "csharp"); !slices.Equal(got, []string{"tests/Game.Tests"}) {
		t.Fatalf("the test projects: %v", got)
	}
	if TestProjects(dir, "go") != nil || !NeedsTestProject("csharp") || NeedsTestProject("go") {
		t.Fatal("test projects are .NET's")
	}
	put(t, dir, "tests/Game.Tests/CounterJitTests.jittest.cs", "class CounterJitTests {}\n")
	put(t, dir, "src/Game/CounterJitTests.jittest.cs", "class Other {}\n")
	c, err := Collect(t.Context(), plainGit, dir, "csharp", 5)
	if err != nil || !slices.Equal(names(c.Tests), []string{"tests/Game.Tests/CounterJitTests.jittest.cs"}) || refused(c)["src/Game/CounterJitTests.jittest.cs"] != "it is in no test project" {
		t.Fatalf(".NET tests: %v, %v, %v", names(c.Tests), refused(c), err)
	}
}

// The worktree is put back as its commit has it, and said to be so.
func TestRestoreRemoveClean(t *testing.T) {
	dir := testerRepo(t)
	if clean, err := Clean(t.Context(), plainGit, dir); err != nil || !clean {
		t.Fatalf("a worktree nothing was done to: %v, %v", clean, err)
	}
	put(t, dir, "score_jittest_test.go", "package rally\n")
	put(t, dir, "pkg/x_jittest_test.go", "package pkg\n")
	if clean, _ := Clean(t.Context(), plainGit, dir); clean {
		t.Fatal("a worktree with new files is said to be clean")
	}
	if err := Remove(dir, []string{"score_jittest_test.go", "pkg/x_jittest_test.go", "gone_jittest_test.go"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "score_jittest_test.go")); !os.IsNotExist(err) {
		t.Fatal("a written test was not removed")
	}
	if err := Remove(dir, []string{"../outside.txt"}); err == nil {
		t.Fatal("a file out of the worktree was removed")
	}

	// A change to the pull request's files, a file staged, a repository
	// left there: all gone, and what the project ignores stays.
	put(t, dir, "score.go", "package rally // changed\n")
	os.Remove(filepath.Join(dir, "score_test.go"))
	put(t, dir, "added.go", "package rally\n")
	plainGit(t.Context(), dir, "add", "added.go")
	put(t, dir, "bin/built", "kept\n")
	put(t, dir, "kit/a.txt", "a\n")
	plainGit(t.Context(), filepath.Join(dir, "kit"), "init", "-q")
	if err := Restore(t.Context(), plainGit, dir); err != nil {
		t.Fatal(err)
	}
	if clean, err := Clean(t.Context(), plainGit, dir); err != nil || !clean {
		t.Fatalf("after the worktree was put back: %v, %v", clean, err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "score.go")); string(data) != "package rally\n" {
		t.Fatalf("a changed file was not put back: %q", data)
	}
	for name, there := range map[string]bool{"score_test.go": true, "added.go": false, "kit": false, "bin/built": true} {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(name))); (err == nil) != there {
			t.Errorf("%s: there %v, want %v", name, err == nil, there)
		}
	}
	if err := Restore(t.Context(), plainGit, t.TempDir()); err == nil {
		t.Fatal("a folder that is no repository was put back")
	}
}

func TestNamed(t *testing.T) {
	ran := map[string]bool{
		"TestScore": true, "TestScore/zero_all": true,
		"test_edges":                             true,
		"tests/test_score.py::test_out":          true,
		"Rally.Tests.ScoreJitTests.Zero_Is_Love": true,
		"says love for zero":                     true,
		"score/says_fifteen":                     true,
	}
	for name, want := range map[string]bool{
		"TestScore": true, "TestScore/zero_all": true, "TestScor": false, "TestScoreX": false, "Score": false,
		"test_edges": true, "test_out": true, "test_score.py::test_out": true, "other.py::test_out": false,
		"Zero_Is_Love": true, "ScoreJitTests.Zero_Is_Love": true, "Is_Love": false,
		"says love for zero": true, "says_love_for_zero": true, "says fifteen": true,
		"": false, "  ": false,
	} {
		if got := named(ran, name); got != want {
			t.Errorf("named(%q) = %v", name, got)
		}
	}
	// The parent of a subtest that ran.
	if !named(map[string]bool{"TestEdges/empty": true}, "TestEdges") {
		t.Error("a test whose subtest ran is not in the run")
	}
}

// Each written test is judged by its names in the engine's run.
func TestJudge(t *testing.T) {
	tests := []GeneratedTest{
		{Filename: "a_jittest_test.go", Names: []string{"TestA", "TestA2"}},
		{Filename: "b_jittest_test.go", Names: []string{"TestB", "TestBroken"}},
		{Filename: "c_jittest_test.go", Names: []string{"TestC", "TestNotRun"}},
		{Filename: "d_jittest_test.go"},
	}
	run := TestRun{
		Output: "--- PASS: TestA\n--- PASS: TestA2\n--- PASS: TestB\n--- FAIL: TestBroken (0.00s)\n    b_jittest_test.go:9: got 3, want 4\n--- PASS: TestC\nFAIL\n",
		Passed: map[string]bool{"TestA": true, "TestA2": true, "TestB": true, "TestC": true},
		Failed: map[string]bool{"TestBroken": true},
	}
	r := Judge(tests, run)
	if r.Generated != 4 || r.Passed != 1 || r.Failed != 1 || r.Skipped != 2 || r.Error != "" {
		t.Fatalf("the count: %+v", r)
	}
	states := map[string]string{}
	for _, o := range r.Tests {
		states[o.Test.Filename] = o.State + "|" + o.Error
		if o.Passed != (o.State == StatePassed) {
			t.Errorf("%s: passed %v with the state %s", o.Test.Filename, o.Passed, o.State)
		}
	}
	if states["a_jittest_test.go"] != "passed|" {
		t.Errorf("a file whose tests passed: %s", states["a_jittest_test.go"])
	}
	if got := states["b_jittest_test.go"]; !strings.HasPrefix(got, "failed|failed: TestBroken") || !strings.Contains(got, "got 3, want 4") {
		t.Errorf("a file with a test that failed: %s", got)
	}
	if states["c_jittest_test.go"] != "skipped|not in the run: TestNotRun" {
		t.Errorf("a file with a test the run does not name: %s", states["c_jittest_test.go"])
	}
	if states["d_jittest_test.go"] != "skipped|the tester named no test in it" {
		t.Errorf("a file the tester named no test of: %s", states["d_jittest_test.go"])
	}
	if got := r.Failures(); len(got) != 1 || got[0].Test.Filename != "b_jittest_test.go" {
		t.Errorf("the failures: %+v", got)
	}
	// A test that failed and passed (a parent whose subtests did both) has
	// failed.
	both := Judge([]GeneratedTest{{Filename: "e_jittest_test.go", Names: []string{"TestE"}}}, TestRun{Passed: map[string]bool{"TestE": true}, Failed: map[string]bool{"TestE": true}})
	if both.Failed != 1 || both.Passed != 0 {
		t.Errorf("a test that passed and failed: %+v", both)
	}

	// A file with a test that failed has failed, whatever of its other
	// tests the run does not name.
	mixed := Judge([]GeneratedTest{{Filename: "f_jittest_test.go", Names: []string{"TestNotRun", "TestBroken"}}}, run)
	if mixed.Failed != 1 || mixed.Skipped != 0 || mixed.Tests[0].State != StateFailed {
		t.Errorf("a file with a test that failed and one not run: %+v", mixed)
	}

	// A run that did not build counts for nothing.
	broken := Judge(tests, TestRun{Output: "./a_jittest_test.go:5:2: undefined: Scor\nFAIL\texample.com/rally [build failed]\n"})
	if broken.Skipped != 4 || broken.Failed != 0 || broken.Passed != 0 || !strings.Contains(broken.Error, "did not build") || len(broken.Tests) != 4 || broken.Tests[0].State != StateSkipped {
		t.Fatalf("a run that did not build: %+v", broken)
	}
	if none := Judge(nil, run); none.Generated != 0 || len(none.Tests) != 0 {
		t.Fatalf("no tests: %+v", none)
	}
}

// The reviewer leaves tests out of the count: by a file, a file's name, or
// a test in it. A failure left out is no failure.
func TestDiscount(t *testing.T) {
	judged := func() *Result {
		return Judge([]GeneratedTest{
			{Filename: "pkg/a_jittest_test.go", Names: []string{"TestA"}},
			{Filename: "b_jittest_test.go", Names: []string{"TestB", "TestBroken"}},
			{Filename: "c_jittest_test.go", Names: []string{"TestC"}},
		}, TestRun{Passed: map[string]bool{"TestA": true, "TestB": true}, Failed: map[string]bool{"TestBroken": true}})
	}
	r := judged()
	if r.Passed != 1 || r.Failed != 1 || r.Skipped != 1 || !r.IsBlocking("block") {
		t.Fatalf("before: %+v", r)
	}
	unknown := r.Discount([]string{"TestBroken", " a_jittest_test.go ", "nothing.go", ""}, "it asserts a score the ticket does not ask for")
	if !slices.Equal(unknown, []string{"nothing.go"}) {
		t.Errorf("names that matched nothing: %v", unknown)
	}
	if r.Passed != 0 || r.Failed != 0 || r.Skipped != 1 || r.Dismissed != 2 || r.IsBlocking("block") || len(r.Failures()) != 0 {
		t.Fatalf("after: %+v", r)
	}
	for _, o := range r.Tests {
		want := o.Test.Filename != "c_jittest_test.go"
		if (o.State == StateDismissed) != want || (want && (o.Why == "" || o.Passed)) {
			t.Errorf("%s: %s, %q", o.Test.Filename, o.State, o.Why)
		}
	}
	// By a file's whole path, where files of one name are in two folders.
	r = judged()
	if unknown := r.Discount([]string{"pkg/a_jittest_test.go"}, "it is of another package"); len(unknown) != 0 || r.Dismissed != 1 || r.Passed != 0 {
		t.Fatalf("left out by its path: %+v, unknown %v", r, unknown)
	}
	r = judged()
	r.Discount([]string{"TestBroken", "a_jittest_test.go"}, "it asserts a score the ticket does not ask for")
	// Twice is once; a test that did not count is left out too.
	r.Discount([]string{"b_jittest_test.go", "pkg/a_jittest_test.go", "c_jittest_test.go"}, "again")
	if r.Dismissed != 3 || r.Skipped != 0 || r.Failed != 0 || r.Passed != 0 {
		t.Fatalf("left out twice: %+v", r)
	}
	// The policy: a failure that counts blocks, and only with block.
	r = judged()
	if !r.IsBlocking("block") || r.IsBlocking("warn") || r.IsBlocking("") {
		t.Fatal("a failure that counts, and the policy")
	}
}

// What a person reads of the written tests, and what the implementer is
// given of the ones that failed.
func TestFormat_WrittenTests(t *testing.T) {
	r := Judge([]GeneratedTest{
		{Filename: "a_jittest_test.go", Names: []string{"TestA"}, Content: "package rally\n\nfunc TestA(t *testing.T) {}\n", Checks: "the score of a love game"},
		{Filename: "b_jittest_test.go", Names: []string{"TestBroken"}, Content: "package rally\n\nfunc TestBroken(t *testing.T) { t.Fatal(\"want 4\") }\n", Checks: "the score at deuce"},
		{Filename: "c_jittest_test.go", Names: []string{"TestWrong"}, Content: "package rally\n"},
	}, TestRun{
		Output: "--- FAIL: TestBroken (0.00s)\n    b_jittest_test.go:3: want 4\n--- FAIL: TestWrong (0.00s)\n",
		Passed: map[string]bool{"TestA": true}, Failed: map[string]bool{"TestBroken": true, "TestWrong": true},
	})
	r.Redone = 1
	r.Discount([]string{"TestWrong"}, "it tests the tiebreak, which this change does not touch\nand more")
	comment := r.FormatComment()
	for _, want := range []string{
		"Generated: 3 | Passed: 1 | Failed: 1 | Skipped: 0 | Not counted: 1\n",
		"The reviewer sent the tests back to the tester 1 time(s)",
		"- `b_jittest_test.go`: failed: TestBroken\n",
		"**Not counted by the reviewer:**\n- `c_jittest_test.go`: it tests the tiebreak, which this change does not touch\n",
	} {
		if !strings.Contains(comment, want) {
			t.Errorf("the comment lacks %q:\n%s", want, comment)
		}
	}
	if strings.Contains(comment, "- `c_jittest_test.go`: failed") || strings.Contains(comment, "and more") {
		t.Errorf("a test left out is listed as failed, or its reason runs on:\n%s", comment)
	}
	failures := r.FormatFailures()
	for _, want := range []string{
		"<code>b_jittest_test.go</code>: failed: TestBroken",
		"What it checks: the score at deuce",
		"func TestBroken(t *testing.T) { t.Fatal(\"want 4\") }",
		"b_jittest_test.go:3: want 4",
		"They are not in the branch",
	} {
		if !strings.Contains(failures, want) {
			t.Errorf("what the implementer is given lacks %q:\n%s", want, failures)
		}
	}
	if strings.Contains(failures, "c_jittest_test.go") || strings.Contains(failures, "a_jittest_test.go") {
		t.Errorf("the implementer is given tests that did not fail, or do not count:\n%s", failures)
	}
	if feedback := r.FormatFeedback(); !strings.Contains(feedback, "b_jittest_test.go") || strings.Contains(feedback, "c_jittest_test.go") {
		t.Errorf("the feedback: %s", feedback)
	}
	// A result with nothing left out reads as it always did.
	plain := Judge([]GeneratedTest{{Filename: "a_jittest_test.go", Names: []string{"TestA"}}}, TestRun{Passed: map[string]bool{"TestA": true}})
	if got := plain.FormatComment(); !strings.Contains(got, "Generated: 1 | Passed: 1 | Failed: 0 | Skipped: 0\n") || strings.Contains(got, "Not counted") || plain.FormatFailures() != "" {
		t.Errorf("a result with nothing left out: %s", got)
	}
}

func TestConvention(t *testing.T) {
	framework, example, rules, ok := Convention("go")
	if !ok || framework != "testing" || !strings.Contains(example, Marker) || !strings.Contains(rules, "package declaration") {
		t.Fatalf("Go: %q, %q, %v", framework, example, ok)
	}
	for _, language := range []string{"typescript", "python", "csharp"} {
		if _, example, _, ok := Convention(language); !ok || !strings.Contains(example, Marker) {
			t.Errorf("%s: %q, %v", language, example, ok)
		}
	}
	if _, _, _, ok := Convention("gdscript"); ok {
		t.Error("tests are written for a language with no conventions")
	}
}

// What a run said of a written test that failed: the lines of the test, what
// follows them up to the next test, and the lines that name the file; no
// more than a comment can hold.
func TestFailureOf(t *testing.T) {
	out := "=== RUN   TestEdges\n    want love all\n    got 0:0\n--- FAIL: TestEdges (0.00s)\n=== RUN   TestOther\n    the other test's own words\n--- PASS: TestOther (0.00s)\nedges_jittest_test.go:9: a line that names the file\nFAIL\n"
	want := "=== RUN   TestEdges\n    want love all\n    got 0:0\n--- FAIL: TestEdges (0.00s)\nedges_jittest_test.go:9: a line that names the file"
	if got := failureOf(out, "pkg/edges_jittest_test.go", []string{"TestEdges"}); got != want {
		t.Errorf("what the run said of the test:\n%s\nwant:\n%s", got, want)
	}

	// Many lines: the first of them, and a line that says there were more.
	const more = "(more of the run's output is left out)"
	got := strings.Split(failureOf(strings.Repeat("big_jittest_test.go:1: again\n", maxFailureLines+20), "big_jittest_test.go", []string{"TestBig"}), "\n")
	if len(got) != maxFailureLines+1 || got[len(got)-1] != more || got[0] != "big_jittest_test.go:1: again" {
		t.Errorf("a long failure is %d lines, the last %q", len(got), got[len(got)-1])
	}
	// Long lines: no more than the limit of characters.
	long := failureOf(strings.Repeat("big_jittest_test.go:1: "+strings.Repeat("x", 500)+"\n", 10), "big_jittest_test.go", []string{"TestBig"})
	if len(long) > maxFailureChars+len(more)+10 || !strings.HasSuffix(long, more) {
		t.Errorf("a failure of long lines is %d characters", len(long))
	}
}

// The Principal's one call of a model is asked for the number the file
// sets, or five.
func TestTestsToGenerate(t *testing.T) {
	for max, want := range map[int]int{0: 5, -1: 5, 1: 1, 12: 12} {
		if got := TestsToGenerate(max); got != want {
			t.Errorf("TestsToGenerate(%d) = %d, want %d", max, got, want)
		}
	}
}

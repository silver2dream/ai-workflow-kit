package jittest

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// before is the engine's run of a project's tests before the tester wrote:
// two tests of the project's own, both passing.
func before() *TestRun {
	return &TestRun{
		Output: "--- PASS: TestScore (0.00s)\n--- PASS: TestSet (0.00s)\nPASS\n",
		Passed: map[string]bool{"TestScore": true, "TestSet": true},
		Failed: map[string]bool{},
	}
}

// with is the run with the written tests in the worktree: the project's own
// tests as before, and what is given more.
func with(passed, failed []string, output string) TestRun {
	run := TestRun{Output: output, Passed: map[string]bool{"TestScore": true, "TestSet": true}, Failed: map[string]bool{}, Before: before()}
	for _, name := range passed {
		run.Passed[name] = true
	}
	for _, name := range failed {
		run.Failed[name] = true
		delete(run.Passed, name)
	}
	if len(failed) > 0 {
		run.Err = errors.New("exit status 1")
	}
	return run
}

func outcomeOf(t *testing.T, r *Result, file string) TestOutcome {
	t.Helper()
	for _, o := range r.Tests {
		if o.Test.Filename == file && !o.Unplaced {
			return o
		}
	}
	t.Fatalf("no outcome of %s in %+v", file, r.Tests)
	return TestOutcome{}
}

func unplacedOf(r *Result) []TestOutcome {
	var out []TestOutcome
	for _, o := range r.Tests {
		if o.Unplaced {
			out = append(out, o)
		}
	}
	return out
}

const (
	edgesFile = "package rally\n\nimport \"testing\"\n\nfunc TestEdges(t *testing.T) {}\n\nfunc TestEdgesOfASet(t *testing.T) {}\n"
	orderFile = "package rally\n\nimport \"testing\"\n\nfunc TestOrder(t *testing.T) {}\n"
)

// A test the tester wrote and did not name is judged all the same: one that
// fails makes its file fail, and one that passes is said to have been left
// unnamed.
func TestJudge_ATestTheTesterDidNotName(t *testing.T) {
	tests := []GeneratedTest{
		{Filename: "edges_jittest_test.go", Names: []string{"TestEdges"}, Content: edgesFile},
		{Filename: "order_jittest_test.go", Names: []string{"TestOrder"}, Content: orderFile},
	}
	// The tester named TestEdges, and not TestEdgesOfASet, which fails.
	r := Judge(tests, with([]string{"TestEdges", "TestOrder"}, []string{"TestEdgesOfASet"},
		"--- PASS: TestEdges (0.00s)\n--- FAIL: TestEdgesOfASet (0.00s)\n    edges_jittest_test.go:9: a set is six games\n--- PASS: TestOrder (0.00s)\nFAIL\n"))
	if r.Generated != 2 || r.Passed != 1 || r.Failed != 1 || r.Skipped != 0 || r.Unplaced != 0 || !r.Failing() || !r.IsBlocking("block") {
		t.Fatalf("the count: %+v", r)
	}
	edges := outcomeOf(t, r, "edges_jittest_test.go")
	if edges.State != StateFailed || edges.Passed || !strings.HasPrefix(edges.Error, "failed, and not named by the tester: TestEdgesOfASet") || !strings.Contains(edges.Error, "a set is six games") {
		t.Errorf("the file with a failing test the tester did not name: %+v", edges)
	}
	if got := outcomeOf(t, r, "order_jittest_test.go"); got.State != StatePassed || got.Note != "" {
		t.Errorf("the other file: %+v", got)
	}

	// Both failing, one named and one not: both are said.
	r = Judge(tests, with([]string{"TestOrder"}, []string{"TestEdges", "TestEdgesOfASet"}, ""))
	if got := outcomeOf(t, r, "edges_jittest_test.go"); got.State != StateFailed || !strings.HasPrefix(got.Error, "failed: TestEdges; failed, and not named by the tester: TestEdgesOfASet") {
		t.Errorf("a named and an unnamed failure: %+v", got)
	}

	// Passing, and not named: the file has passed, and the engine says what
	// was left unsaid.
	r = Judge(tests, with([]string{"TestEdges", "TestEdgesOfASet", "TestOrder"}, nil, ""))
	if r.Passed != 2 || r.Failed != 0 || r.Failing() {
		t.Fatalf("all passing: %+v", r)
	}
	if got := outcomeOf(t, r, "edges_jittest_test.go"); got.Note != "passed, and not named by the tester: TestEdgesOfASet" {
		t.Errorf("the note of a passing test the tester did not name: %q", got.Note)
	}

	// A file the tester named no test of is judged by what the run has of it.
	unnamed := []GeneratedTest{{Filename: "order_jittest_test.go", Content: orderFile}}
	if r = Judge(unnamed, with([]string{"TestOrder"}, nil, "")); r.Passed != 1 || r.Tests[0].State != StatePassed {
		t.Errorf("a file with no test named, whose test passed: %+v", r)
	}
	if r = Judge(unnamed, with(nil, []string{"TestOrder"}, "")); r.Failed != 1 || r.Tests[0].State != StateFailed {
		t.Errorf("a file with no test named, whose test failed: %+v", r)
	}
	if r = Judge(unnamed, with(nil, nil, "")); r.Skipped != 1 || r.Tests[0].Error != "no test of it is in the run" {
		t.Errorf("a file none of whose tests ran: %+v", r)
	}
}

// A name the tester gives that the run does not have changes nothing of
// what the run does have: a file whose tests ran is judged by them, and the
// name is noted; a file none of whose tests ran counts for nothing.
func TestJudge_ANameTheRunDoesNotHave(t *testing.T) {
	tests := []GeneratedTest{{Filename: "order_jittest_test.go", Names: []string{"TestOrdre", "TestOrder"}, Content: orderFile}}
	r := Judge(tests, with([]string{"TestOrder"}, nil, ""))
	if r.Passed != 1 || r.Tests[0].Note != "named by the tester, and not in the run: TestOrdre" {
		t.Errorf("a misspelt name beside one that ran: %+v", r.Tests[0])
	}
	// Misspelt, and the test itself ran: found by the file's own text.
	tests[0].Names = []string{"TestOrdre"}
	if r = Judge(tests, with([]string{"TestOrder"}, nil, "")); r.Passed != 1 || !strings.Contains(r.Tests[0].Note, "not in the run: TestOrdre") || !strings.Contains(r.Tests[0].Note, "passed, and not named by the tester: TestOrder") {
		t.Errorf("a misspelt name, whose test ran: %+v", r.Tests[0])
	}
	if r = Judge(tests, with(nil, []string{"TestOrder"}, "")); r.Failed != 1 {
		t.Errorf("a misspelt name, whose test failed: %+v", r.Tests[0])
	}
	if r = Judge(tests, with(nil, nil, "")); r.Skipped != 1 || r.Tests[0].Error != "not in the run: TestOrdre" {
		t.Errorf("a name the run does not have, and nothing else of the file: %+v", r.Tests[0])
	}
}

// A test the project already had is no test of a written file, whatever the
// tester says: a file that names only such tests has not passed.
func TestJudge_ATestOfTheProjectsOwn(t *testing.T) {
	tests := []GeneratedTest{{Filename: "order_jittest_test.go", Names: []string{"TestScore"}, Content: "package rally\n"}}
	r := Judge(tests, with(nil, nil, ""))
	if r.Passed != 0 || r.Skipped != 1 || r.Tests[0].State != StateSkipped || !strings.Contains(r.Tests[0].Error, "the tester named tests the project already had (TestScore)") {
		t.Fatalf("a file that names a test of the project's own: %+v", r.Tests[0])
	}
	// Beside a test of its own, it is noted.
	tests[0] = GeneratedTest{Filename: "order_jittest_test.go", Names: []string{"TestScore", "TestOrder"}, Content: orderFile}
	if r = Judge(tests, with([]string{"TestOrder"}, nil, "")); r.Passed != 1 || r.Tests[0].Note != "named by the tester, and the project's own: TestScore" {
		t.Errorf("beside a test of its own: %+v", r.Tests[0])
	}
	// A test of the project's own that failed before the tester wrote is not
	// the written tests' failure.
	run := with([]string{"TestOrder"}, []string{"TestSet"}, "")
	run.Before.Failed["TestSet"], run.Before.Err = true, errors.New("exit status 1")
	delete(run.Before.Passed, "TestSet")
	if r = Judge(tests, run); r.Failing() || r.Passed != 1 {
		t.Errorf("a test that failed before too: %+v", r)
	}
}

// A failure that is in no written file the engine can tell counts on its
// own: a test in two files, a test of the project's own that the written
// tests broke, and a run that failed without naming a test.
func TestJudge_AFailureInNoFile(t *testing.T) {
	two := []GeneratedTest{
		{Filename: "a/shared_jittest_test.go", Names: []string{"TestA"}, Content: "package a\n\nfunc TestA(t *testing.T) {}\nfunc TestShared(t *testing.T) {}\n"},
		{Filename: "b/shared_jittest_test.go", Names: []string{"TestB"}, Content: "package b\n\nfunc TestB(t *testing.T) {}\nfunc TestShared(t *testing.T) {}\n"},
	}
	r := Judge(two, with([]string{"TestA", "TestB"}, []string{"TestShared"}, "ok  \texample.com/other\t0.01s\n\n--- FAIL: TestShared (0.00s)\n    shared_jittest_test.go:4: no\n"))
	if r.Generated != 2 || r.Passed != 2 || r.Failed != 0 || r.Unplaced != 1 || !r.Failing() || !r.IsBlocking("block") || r.IsBlocking("warn") {
		t.Fatalf("a failing test in two files: %+v", r)
	}
	loose := unplacedOf(r)
	if len(loose) != 1 || loose[0].State != StateFailed || !slices.Equal(loose[0].Test.Names, []string{"TestShared"}) || !strings.Contains(loose[0].Error, "is in no file the tester named") || !strings.Contains(loose[0].Error, "--- FAIL: TestShared") {
		t.Fatalf("the failure in no file: %+v", loose)
	}
	if got := r.Failures(); len(got) != 1 || !got[0].Unplaced {
		t.Errorf("the failures: %+v", got)
	}
	if strings.Contains(loose[0].Error, "example.com/other") || !strings.Contains(loose[0].Error, "shared_jittest_test.go:4: no") {
		t.Errorf("what the run said of it is not the test's own lines: %q", loose[0].Error)
	}

	// A test of the project's own that passed before, and fails with the
	// written tests in the worktree.
	one := []GeneratedTest{{Filename: "order_jittest_test.go", Names: []string{"TestOrder"}, Content: orderFile}}
	r = Judge(one, with([]string{"TestOrder"}, []string{"TestSet"}, "--- FAIL: TestSet (0.00s)\n"))
	if r.Passed != 1 || r.Unplaced != 1 || !strings.Contains(unplacedOf(r)[0].Error, "a test the project already had: it passed before the written tests were in the worktree") {
		t.Fatalf("a test of the project's own that the written tests broke: %+v", r.Tests)
	}

	// A run that failed, and passed before, of which no failing test is
	// read: it counts.
	run := with([]string{"TestOrder"}, nil, "something the engine cannot read\nexit status 3\n")
	run.Err = errors.New("exit status 3")
	r = Judge(one, run)
	if r.Unplaced != 1 || !r.Failing() || !strings.Contains(unplacedOf(r)[0].Error, "failed with the written tests in the worktree, and passed before them") || !strings.Contains(unplacedOf(r)[0].Error, "exit status 3") {
		t.Fatalf("a failed run that names no failing test: %+v", r.Tests)
	}
	// One that failed before too says nothing of the written tests.
	run.Before.Err = errors.New("exit status 1")
	if r = Judge(one, run); r.Failing() {
		t.Errorf("a run that failed before the tester wrote: %+v", r.Tests)
	}
	// And a failed run whose failure is known is counted once.
	if r = Judge(one, with(nil, []string{"TestOrder"}, "")); r.Failed != 1 || r.Unplaced != 0 {
		t.Errorf("a failure that is placed: %+v", r)
	}
}

// A subtest that fails is its parent's failure, counted once and placed by
// the parent's name; a name is found as a word of its own, not inside a
// longer one.
func TestJudge_SubtestsAndWholeWords(t *testing.T) {
	tests := []GeneratedTest{
		{Filename: "edges_jittest_test.go", Content: "package rally\n\nfunc TestEdges(t *testing.T) { t.Run(\"zero all\", func(t *testing.T) {}) }\n"},
		{Filename: "order_jittest_test.go", Content: "package rally\n\nfunc TestEdgesOfOrder(t *testing.T) {}\n"},
	}
	r := Judge(tests, with([]string{"TestEdgesOfOrder"}, []string{"TestEdges", "TestEdges/zero_all"}, "--- FAIL: TestEdges/zero_all (0.00s)\n"))
	if r.Failed != 1 || r.Passed != 1 || r.Unplaced != 0 || len(r.Tests) != 2 {
		t.Fatalf("a failing subtest: %+v", r)
	}
	if got := outcomeOf(t, r, "edges_jittest_test.go"); got.State != StateFailed || !strings.HasPrefix(got.Error, "failed, and not named by the tester: TestEdges\n") {
		t.Errorf("the file of the failing subtest: %+v", got)
	}
	// A parent whose subtests did both, passed and failed, has failed: the
	// note names the subtest that passed, and does not say the parent did.
	both := with([]string{"TestEdgesOfOrder", "TestEdges/love_all"}, []string{"TestEdges", "TestEdges/zero_all"}, "")
	both.Passed["TestEdges"] = true
	r = Judge(tests, both)
	if got := outcomeOf(t, r, "edges_jittest_test.go"); r.Failed != 1 || got.State != StateFailed || got.Note != "passed, and not named by the tester: TestEdges/love_all" {
		t.Errorf("a test that passed and failed: %+v", got)
	}
	for name, want := range map[string]bool{"TestEdges": true, "TestEdgesOf": false, "Edges": false, "TestEdges/zero_all": true, "pkg.TestEdges": true, "rally::TestEdges": true, "suite > TestEdges": true, "t": false, "T": false} {
		if got := holds(tests[0].Content, name); got != want {
			t.Errorf("holds(%q) = %v", name, got)
		}
	}
	if holds("it(\"says love for zero\", () => {})", "score > says love for zero") != true || holds("", "TestEdges") {
		t.Error("a name with spaces, and a file with nothing in it")
	}
}

// The reviewer leaves a failure that is in no file out of the count by its
// test's name; and what a person and the implementer read says it.
func TestJudge_AFailureInNoFileIsLeftOutAndSaid(t *testing.T) {
	tests := []GeneratedTest{
		{Filename: "a/shared_jittest_test.go", Names: []string{"TestA"}, Content: "package a\n\nfunc TestA(t *testing.T) {}\nfunc TestShared(t *testing.T) {}\n", Checks: "a"},
		{Filename: "b/shared_jittest_test.go", Names: []string{"TestB"}, Content: "package b\n\nfunc TestB(t *testing.T) {}\nfunc TestShared(t *testing.T) {}\n"},
	}
	judged := func() *Result {
		return Judge(tests, with([]string{"TestB"}, []string{"TestA", "TestShared"}, "--- FAIL: TestA (0.00s)\n--- FAIL: TestShared (0.00s)\n    shared_jittest_test.go:4: no\n"))
	}
	r := judged()
	comment := r.FormatComment()
	for _, want := range []string{
		"Generated: 2 | Passed: 1 | Failed: 1 | Skipped: 0 | Failed, in no file: 1",
		"- `a/shared_jittest_test.go`: failed: TestA",
		"- `TestShared (in no written file the engine can tell)`: failed: TestShared (it failed with the written tests in the worktree and not before, and is in no file the tester named)",
	} {
		if !strings.Contains(comment, want) {
			t.Errorf("the comment has no %q:\n%s", want, comment)
		}
	}
	failures := r.FormatFailures()
	for _, want := range []string{
		"<code>a/shared_jittest_test.go</code>: failed: TestA",
		"<code>TestShared (in no written file the engine can tell)</code>",
		"The other files that were written, and were in the worktree when the tests ran:",
		"<details><summary><code>b/shared_jittest_test.go</code></summary>",
		"func TestB(t *testing.T) {}",
	} {
		if !strings.Contains(failures, want) {
			t.Errorf("what the implementer is given has no %q:\n%s", want, failures)
		}
	}
	if strings.Count(failures, "package a\n") != 1 {
		t.Errorf("a file is given twice:\n%s", failures)
	}
	if feedback := r.FormatFeedback(); !strings.Contains(feedback, "TestShared (in no written file the engine can tell): failed: TestShared") {
		t.Errorf("the feedback: %s", feedback)
	}

	// Left out by the test's name: no failure of its own is left, and the
	// file's failure stays.
	if unknown := r.Discount([]string{"TestShared"}, "it tests what the ticket does not ask"); len(unknown) != 0 || r.Unplaced != 0 || r.Dismissed != 1 || r.Failed != 1 || !r.Failing() {
		t.Fatalf("left out: %+v, unknown %v", r, unknown)
	}
	if comment = r.FormatComment(); !strings.Contains(comment, "- `TestShared (in no written file the engine can tell)`: it tests what the ticket does not ask") || strings.Contains(comment, "Failed, in no file") {
		t.Errorf("the comment after it was left out:\n%s", comment)
	}
	r.Discount([]string{"TestA", "TestShared"}, "again")
	if r.Failing() || r.IsBlocking("block") || r.Dismissed != 2 || r.Unplaced != 0 {
		t.Fatalf("all left out: %+v", r)
	}
	// A file's name does not leave out a failure that is in no file.
	r = judged()
	if unknown := r.Discount([]string{"."}, "x"); !slices.Equal(unknown, []string{"."}) || r.Unplaced != 1 {
		t.Errorf("a failure in no file was left out by a file's name: %+v, %v", r, unknown)
	}
	// Only failures in no file, and no file failed: the feedback and the
	// failures are given all the same.
	only := Judge(tests[1:], with([]string{"TestB"}, []string{"TestSet"}, "--- FAIL: TestSet (0.00s)\n"))
	if only.Failed != 0 || only.Unplaced != 1 || only.FormatFeedback() == "" || !strings.Contains(only.FormatFailures(), "<code>b/shared_jittest_test.go</code>") || !strings.Contains(only.FormatComment(), "**Failed:**") {
		t.Errorf("a result whose only failure is in no file:\n%s\n%s", only.FormatComment(), only.FormatFailures())
	}
}

// Without a run made before the tester wrote, the names the tester gave are
// what there is to go by.
func TestJudge_WithoutARunBefore(t *testing.T) {
	tests := []GeneratedTest{{Filename: "edges_jittest_test.go", Names: []string{"TestEdges"}, Content: edgesFile}}
	run := with([]string{"TestEdges"}, []string{"TestEdgesOfASet"}, "")
	run.Before = nil
	if r := Judge(tests, run); r.Passed != 1 || r.Failed != 0 || r.Unplaced != 0 || r.Tests[0].Note != "" {
		t.Errorf("judged by the names alone: %+v", r)
	}
}

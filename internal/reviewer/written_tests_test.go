package reviewer

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/analyzer"
	"github.com/silver2dream/ai-workflow-kit/internal/jittest"
)

// writtenCase is a review of a project that has tests written of a change,
// under the policy given, with the tests the engine's tester wrote.
func writtenCase(t *testing.T, policy string, pub *recordingPublisher, written *jittest.Result) SubmitReviewOptions {
	t.Helper()
	opts := reviewCase(t, false, pub)
	path := filepath.Join(opts.StateRoot, ".ai", "config.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Replace(string(data), "  human_feedback: false\n", "  human_feedback: false\n  jittest: {enabled: true, failure_policy: "+policy+"}\n", 1)
	if text == string(data) {
		t.Fatal("the configuration has no review section to turn the written tests on in")
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	opts.EngineGenerates, opts.GeneratedTests = true, written
	// The tests are the engine's: generating them here is the mistake.
	orig := runJiT
	t.Cleanup(func() { runJiT = orig })
	runJiT = func(context.Context, jittest.Input, analyzer.JiTTestConfig) (*jittest.Result, error) {
		t.Error("tests were generated on this computer in a review the engine's tester writes for")
		return nil, nil
	}
	return opts
}

func judged() *jittest.Result {
	return jittest.Judge([]jittest.GeneratedTest{
		{Filename: "love_jittest_test.go", Names: []string{"TestLove"}, Content: "package main\n\nfunc TestLove(t *testing.T) {}\n"},
		{Filename: "deuce_jittest_test.go", Names: []string{"TestDeuce"}, Checks: "the score at deuce", Content: "package main\n\nfunc TestDeuce(t *testing.T) { t.Fatal(\"want 40-40\") }\n"},
	}, jittest.TestRun{
		Output: "--- PASS: TestLove\n--- FAIL: TestDeuce (0.00s)\n    deuce_jittest_test.go:3: want 40-40\n",
		Passed: map[string]bool{"TestLove": true}, Failed: map[string]bool{"TestDeuce": true},
	})
}

// A written test that failed and counts sends the change back to the
// implementer under the block policy: as a review that asks for changes
// does, with the test as it was written and what the run said of it.
func TestSubmitReview_AWrittenTestThatFailed(t *testing.T) {
	pub := &recordingPublisher{}
	res, err := SubmitReview(context.Background(), writtenCase(t, "block", pub, judged()))
	if err != nil || res.Result != "changes_requested" || res.Next != NextRework || res.Reason != "1 of the 2 test files written from the change failed" {
		t.Fatalf("result: %+v, %v\ncalls:\n%s", res, err, joined(pub))
	}
	want := []string{"comment-pr 30", "request-changes 30 9", "labels 12 +ai-task -pr-ready", "comment-issue 12 ## AWK Review 不通過：另寫的測試失敗"}
	if joined(pub) != strings.Join(want, "\n") {
		t.Errorf("calls:\n%s\nwant:\n%s", joined(pub), strings.Join(want, "\n"))
	}
	if len(pub.bodies) != 2 {
		t.Fatalf("%d comments", len(pub.bodies))
	}
	if review := pub.bodies[0]; !strings.Contains(review, "### JiT Test Results\nGenerated: 2 | Passed: 1 | Failed: 1 | Skipped: 0\n") || !strings.Contains(review, "- `deuce_jittest_test.go`: failed: TestDeuce") {
		t.Errorf("the review's comment does not say what came of the written tests:\n%s", review)
	}
	for _, said := range []string{
		"review.jittest.failure_policy: block",
		"<code>deuce_jittest_test.go</code>: failed: TestDeuce",
		"What it checks: the score at deuce",
		"func TestDeuce(t *testing.T) { t.Fatal(\"want 40-40\") }",
		"deuce_jittest_test.go:3: want 40-40",
		"PR: #30",
	} {
		if !strings.Contains(pub.bodies[1], said) {
			t.Errorf("what the implementer is told lacks %q:\n%s", said, pub.bodies[1])
		}
	}
	if strings.Contains(pub.bodies[1], "love_jittest_test.go") {
		t.Errorf("the implementer is given a test that passed:\n%s", pub.bodies[1])
	}
}

// Under the warn policy, with the failing test left out by the reviewer, and
// with no written tests at all, the review's own verdict stands.
func TestSubmitReview_WrittenTestsThatDoNotSendBack(t *testing.T) {
	leftOut := judged()
	leftOut.Discount([]string{"TestDeuce"}, "the ticket asks for no score at deuce")
	for name, c := range map[string]struct {
		policy  string
		written *jittest.Result
		comment []string
		lacks   string
	}{
		"the warn policy":            {"warn", judged(), []string{"Failed: 1", "- `deuce_jittest_test.go`: failed: TestDeuce"}, "Not counted"},
		"left out by the reviewer":   {"block", leftOut, []string{"Failed: 0 | Skipped: 0 | Not counted: 1", "**Not counted by the reviewer:**\n- `deuce_jittest_test.go`: the ticket asks for no score at deuce"}, "- `deuce_jittest_test.go`: failed"},
		"no test this round":         {"block", &jittest.Result{Error: "the tester ended failed: timed out"}, nil, "JiT Test Results"},
		"none written for the round": {"block", nil, nil, "JiT Test Results"},
	} {
		pub := &recordingPublisher{}
		res, err := SubmitReview(context.Background(), writtenCase(t, c.policy, pub, c.written))
		if err != nil || res.Result != "merged" || res.Next != NextMerged {
			t.Errorf("%s: %+v, %v\ncalls:\n%s", name, res, err, joined(pub))
			continue
		}
		if strings.Contains(joined(pub), "request-changes") || len(pub.bodies) == 0 {
			t.Errorf("%s: calls:\n%s", name, joined(pub))
			continue
		}
		for _, said := range c.comment {
			if !strings.Contains(pub.bodies[0], said) {
				t.Errorf("%s: the review's comment lacks %q:\n%s", name, said, pub.bodies[0])
			}
		}
		if strings.Contains(pub.bodies[0], c.lacks) {
			t.Errorf("%s: the review's comment says %q:\n%s", name, c.lacks, pub.bodies[0])
		}
	}
}

// Without the engine's word that the tests are its own (the Principal's
// workflow), they are generated here, as before, and a failure under the
// block policy has the review tried again.
func TestSubmitReview_ThePrincipalsGeneratedTests(t *testing.T) {
	pub := &recordingPublisher{}
	opts := writtenCase(t, "block", pub, nil)
	opts.EngineGenerates = false
	ran := 0
	runJiT = func(context.Context, jittest.Input, analyzer.JiTTestConfig) (*jittest.Result, error) {
		ran++
		return &jittest.Result{Generated: 1, Failed: 1, Tests: []jittest.TestOutcome{{Test: jittest.GeneratedTest{Filename: "x_jittest_test.go"}, Error: "boom"}}}, nil
	}
	res, err := SubmitReview(context.Background(), opts)
	if err != nil || ran != 1 || res.Result != "review_blocked" || res.Next != NextReviewRetry {
		t.Fatalf("result: %+v, %v, generated %d times\ncalls:\n%s", res, err, ran, joined(pub))
	}
}

// A test that failed with the written tests in the worktree, and that is in
// no file the engine can tell, sends the change back under the block policy
// as a file's failure does: the implementer is given it, and the files that
// were written.
func TestSubmitReview_AFailureInNoWrittenFile(t *testing.T) {
	loose := func() *jittest.Result {
		return jittest.Judge([]jittest.GeneratedTest{
			{Filename: "love_jittest_test.go", Names: []string{"TestLove"}, Content: "package main\n\nfunc TestLove(t *testing.T) { score = 0 }\n"},
		}, jittest.TestRun{
			Output: "--- PASS: TestLove\n--- FAIL: TestScore (0.00s)\n    score_test.go:5: got 0-0\n",
			Passed: map[string]bool{"TestLove": true}, Failed: map[string]bool{"TestScore": true},
			Before: &jittest.TestRun{Passed: map[string]bool{"TestScore": true}, Failed: map[string]bool{}},
		})
	}
	if r := loose(); r.Failed != 0 || r.Unplaced != 1 || r.Passed != 1 {
		t.Fatalf("the written tests: %+v", r)
	}
	pub := &recordingPublisher{}
	res, err := SubmitReview(context.Background(), writtenCase(t, "block", pub, loose()))
	if err != nil || res.Result != "changes_requested" || res.Next != NextRework ||
		res.Reason != "0 of the 1 test files written from the change failed, and 1 test(s) failed with them in the worktree that are in no file the engine can tell" {
		t.Fatalf("result: %+v, %v\ncalls:\n%s", res, err, joined(pub))
	}
	if len(pub.bodies) != 2 {
		t.Fatalf("%d comments", len(pub.bodies))
	}
	if review := pub.bodies[0]; !strings.Contains(review, "Generated: 1 | Passed: 1 | Failed: 0 | Skipped: 0 | Failed, in no file: 1") {
		t.Errorf("the review's comment:\n%s", review)
	}
	for _, said := range []string{
		"<code>TestScore (in no written file the engine can tell)</code>: failed: TestScore (a test the project already had: it passed before the written tests were in the worktree)",
		"score_test.go:5: got 0-0",
		"The other files that were written, and were in the worktree when the tests ran:",
		"func TestLove(t *testing.T) { score = 0 }",
	} {
		if !strings.Contains(pub.bodies[1], said) {
			t.Errorf("what the implementer is told lacks %q:\n%s", said, pub.bodies[1])
		}
	}

	// Under the warn policy it is said, and the review's verdict stands;
	// left out by the reviewer under block, it sends nothing back.
	pub = &recordingPublisher{}
	if res, err := SubmitReview(context.Background(), writtenCase(t, "warn", pub, loose())); err != nil || res.Result != "merged" || !strings.Contains(pub.bodies[0], "Failed, in no file: 1") {
		t.Errorf("under warn: %+v, %v", res, err)
	}
	leftOut := loose()
	leftOut.Discount([]string{"TestScore"}, "the written test sets a variable the project's own test reads")
	pub = &recordingPublisher{}
	if res, err := SubmitReview(context.Background(), writtenCase(t, "block", pub, leftOut)); err != nil || res.Result != "merged" || strings.Contains(joined(pub), "request-changes") {
		t.Errorf("left out by the reviewer: %+v, %v\ncalls:\n%s", res, err, joined(pub))
	}
}

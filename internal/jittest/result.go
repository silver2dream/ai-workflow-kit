package jittest

import (
	"fmt"
	"strings"
)

// FormatComment formats the JiTTest result as a markdown comment for PR review.
func (r *Result) FormatComment() string {
	var b strings.Builder

	b.WriteString("### JiT Test Results\n")
	b.WriteString(fmt.Sprintf("Generated: %d | Passed: %d | Failed: %d | Skipped: %d",
		r.Generated, r.Passed, r.Failed, r.Skipped))
	if r.Unplaced > 0 {
		b.WriteString(fmt.Sprintf(" | Failed, in no file: %d", r.Unplaced))
	}
	if r.Dismissed > 0 {
		b.WriteString(fmt.Sprintf(" | Not counted: %d", r.Dismissed))
	}
	b.WriteString("\n")
	if r.Redone > 0 {
		b.WriteString(fmt.Sprintf("\nThe reviewer sent the tests back to the tester %d time(s); these are the ones written last.\n", r.Redone))
	}

	if r.Error != "" {
		b.WriteString(fmt.Sprintf("\n**Error:** %s\n", r.Error))
	}

	if r.Failing() {
		b.WriteString("\n**Failed:**\n")
		for _, t := range r.Tests {
			if t.counts() && !t.Passed && t.Error != "" {
				b.WriteString(fmt.Sprintf("- `%s`: %s\n", t.label(), firstLine(t.Error)))
			}
		}
	}
	if r.Dismissed > 0 {
		b.WriteString("\n**Not counted by the reviewer:**\n")
		for _, t := range r.Tests {
			if t.State == StateDismissed {
				b.WriteString(fmt.Sprintf("- `%s`: %s\n", t.label(), firstLine(t.Why)))
			}
		}
	}

	b.WriteString("\n> JiT tests are independent tests generated from the PR diff. They do not enter the codebase.\n")

	return b.String()
}

// FormatFeedback formats JiT test failures for injection into Worker prompts.
// This is used when failure_policy=block and the Worker needs to retry.
func (r *Result) FormatFeedback() string {
	if !r.Failing() {
		return ""
	}

	var b strings.Builder
	b.WriteString("Previous JiT test failures:\n")
	for _, t := range r.Tests {
		if t.counts() && !t.Passed && t.Error != "" {
			b.WriteString(fmt.Sprintf("- %s: %s\n", t.label(), t.Error))
		}
	}
	return b.String()
}

// FormatFailures is what the implementer is given of the written tests that
// failed and count: each test's file as it was written and what the run
// said of it, so that the failure can be made to happen again. The files
// themselves are gone from the worktree.
func (r *Result) FormatFailures() string {
	failed := r.Failures()
	if len(failed) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("These tests were written from your change by another agent, and failed when the engine ran them. They are not in the branch; each is given here as it was written.\n")
	shown, unplaced := map[string]bool{}, false
	for _, t := range failed {
		b.WriteString(fmt.Sprintf("\n<details><summary><code>%s</code>: %s</summary>\n\n", t.label(), firstLine(t.Error)))
		if t.Test.Checks != "" {
			b.WriteString("What it checks: " + t.Test.Checks + "\n\n")
		}
		if t.Unplaced {
			unplaced = true
		} else {
			shown[t.Test.Filename] = true
			b.WriteString("```\n" + strings.TrimRight(t.Test.Content, "\n") + "\n```\n\n")
		}
		if rest := strings.TrimSpace(strings.TrimPrefix(t.Error, firstLine(t.Error))); rest != "" {
			b.WriteString("What the run said:\n\n```\n" + rest + "\n```\n\n")
		}
		b.WriteString("</details>\n")
	}
	// A failure that is in no file the engine can tell is in one of the
	// written files all the same, or was brought about by them: the ones
	// not given above are given here, so that it can be made to happen.
	if unplaced {
		var rest []TestOutcome
		for _, t := range r.Tests {
			if !t.Unplaced && !shown[t.Test.Filename] && t.Test.Content != "" {
				rest = append(rest, t)
			}
		}
		if len(rest) > 0 {
			b.WriteString("\nThe other files that were written, and were in the worktree when the tests ran:\n")
			for _, t := range rest {
				b.WriteString(fmt.Sprintf("\n<details><summary><code>%s</code></summary>\n\n```\n%s\n```\n\n</details>\n", t.Test.Filename, strings.TrimRight(t.Test.Content, "\n")))
			}
		}
	}
	return b.String()
}

// counts says whether a test's outcome is one of the count: a test the
// reviewer left out is not.
func (t TestOutcome) counts() bool { return t.State != StateDismissed && t.State != StateSkipped }

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return line
}

// IsBlocking returns true if the result should block merge based on the failure policy.
func (r *Result) IsBlocking(failurePolicy string) bool {
	return failurePolicy == "block" && r.Failing()
}

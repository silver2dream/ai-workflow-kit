package analyzer

import (
	"testing"
)

func TestActionConstants(t *testing.T) {
	// Ensure action constants have expected values
	actions := map[string]string{
		"ActionDispatchWorker": ActionDispatchWorker,
		"ActionCheckResult":    ActionCheckResult,
		"ActionReviewPR":       ActionReviewPR,
		"ActionAllComplete":    ActionAllComplete,
		"ActionNone":           ActionNone,
	}

	expected := map[string]string{
		"ActionDispatchWorker": "dispatch_worker",
		"ActionCheckResult":    "check_result",
		"ActionReviewPR":       "review_pr",
		"ActionAllComplete":    "all_complete",
		"ActionNone":           "none",
	}

	for name, got := range actions {
		want := expected[name]
		if got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
}

func TestMergeIssueConstants(t *testing.T) {
	if MergeIssueConflict != "conflict" {
		t.Errorf("MergeIssueConflict = %q, want %q", MergeIssueConflict, "conflict")
	}
	if MergeIssueRebase != "rebase" {
		t.Errorf("MergeIssueRebase = %q, want %q", MergeIssueRebase, "rebase")
	}
}

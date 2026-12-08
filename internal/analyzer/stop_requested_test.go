package analyzer

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/stopmark"
)

// Once a stop was asked for, nothing more is handed out: the engine asks
// Precheck before each round. The reason is the marker's when it is one a
// run ends with, and the user's otherwise; no round is counted and GitHub is
// not asked.
func TestPrecheck_AStopWasAskedFor(t *testing.T) {
	for _, tc := range []struct {
		name, marker, want string
	}{
		{"awkit stop", "STOP requested by awkit stop\nReason: user_stopped\n", "user_stopped"},
		{"a marker made by hand", "", "user_stopped"},
		{"the run was already ended for a reason", "STOP requested by stop-workflow\nReason: needs_human_review\n", "needs_human_review"},
		{"a reason nobody knows", "Reason: because\n", "user_stopped"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := stopmark.Path(dir)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(tc.marker), 0o644); err != nil {
				t.Fatal(err)
			}

			mock := NewMockGitHubClient()
			config := defaultTestConfig()
			// Work is waiting, and is not handed out.
			mock.PendingIssues = []Issue{{Number: 7, Body: "```yaml awk-ticket\nschema: 1\nrepo: root\n```"}}
			mock.IssuesByLabel[config.GitHub.Labels.InProgress] = []Issue{{Number: 3}}

			decision := newTestAnalyzer(dir, config, mock).Precheck()
			if decision == nil || decision.NextAction != ActionNone || decision.ExitReason != tc.want || decision.IssueNumber != 0 {
				t.Errorf("Precheck = %+v, want none with the reason %q", decision, tc.want)
			}
			if len(mock.Calls) != 0 {
				t.Errorf("GitHub was asked: %v", mock.Calls)
			}
			if _, err := os.Stat(filepath.Join(dir, ".ai", "state", "loop_count")); !os.IsNotExist(err) {
				t.Errorf("an iteration was counted (err %v)", err)
			}
			if _, present := stopmark.Read(dir); !present {
				t.Error("Precheck removed the marker; the run still has to see it")
			}
		})
	}

	// Without the marker there is nothing to stop for, and the round is
	// counted.
	dir := t.TempDir()
	if decision := newTestAnalyzer(dir, defaultTestConfig(), NewMockGitHubClient()).Precheck(); decision != nil {
		t.Errorf("without a marker: %+v, want nothing", decision)
	}
	if count, err := os.ReadFile(filepath.Join(dir, ".ai", "state", "loop_count")); err != nil || string(count) != "1" {
		t.Errorf("the round counted: %q, %v", count, err)
	}
}

func TestReasonStopRequested(t *testing.T) {
	if ReasonStopRequested != "user_stopped" {
		t.Errorf("ReasonStopRequested = %q; a run ends with user_stopped", ReasonStopRequested)
	}
}

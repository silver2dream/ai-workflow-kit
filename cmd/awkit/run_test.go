package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/analyzer"
	"github.com/silver2dream/ai-workflow-kit/internal/layout"
	"github.com/silver2dream/ai-workflow-kit/internal/stopmark"
	"github.com/silver2dream/ai-workflow-kit/internal/worker"
)

func TestWorkflowLabelSpecs(t *testing.T) {
	labels := analyzer.DefaultLabels()
	specs := workflowLabelSpecs(labels)

	byName := make(map[string]worker.LabelSpec, len(specs))
	for _, s := range specs {
		byName[s.Name] = s
	}

	// Every state-machine label the workflow relies on must have a spec, or it
	// won't be created and gh edits against it will fail with 'not found'.
	want := []string{
		labels.Task, labels.InProgress, labels.PRReady, labels.WorkerFailed,
		labels.NeedsHumanReview, labels.ReviewFailed, labels.MergeConflict,
		labels.NeedsRebase, labels.Completed,
	}
	for _, name := range want {
		s, ok := byName[name]
		if !ok {
			t.Errorf("label %q has no spec", name)
			continue
		}
		if len(s.Color) != 6 {
			t.Errorf("label %q color %q must be 6-hex", name, s.Color)
		}
		if s.Description == "" {
			t.Errorf("label %q has an empty description", name)
		}
	}
}

// A run can be limited to an open issue that is a ticket, and to nothing else.
func TestRunTicketProblem(t *testing.T) {
	tests := []struct {
		name        string
		info        worker.IssueInfo
		wantProblem string
	}{
		{"an open ticket", worker.IssueInfo{Number: 7, State: "OPEN", Labels: []string{"bug", "ai-task"}}, ""},
		{"a ticket in any state of the workflow", worker.IssueInfo{Number: 7, State: "OPEN", Labels: []string{"ai-task", "pr-ready"}}, ""},
		{"a closed ticket", worker.IssueInfo{Number: 7, State: "CLOSED", Labels: []string{"ai-task"}}, "issue #7 is closed"},
		{"an issue that is not a ticket", worker.IssueInfo{Number: 7, State: "OPEN", Labels: []string{"bug"}}, "issue #7 is not a ticket: it does not carry the `ai-task` label"},
		{"an issue without labels", worker.IssueInfo{Number: 7, State: "OPEN"}, "is not a ticket"},
	}
	for _, tt := range tests {
		got := runTicketProblem(&tt.info, "ai-task")
		if (tt.wantProblem == "") != (got == "") || !strings.Contains(got, tt.wantProblem) {
			t.Errorf("%s: problem = %q, want %q", tt.name, got, tt.wantProblem)
		}
	}
	// The label is the project's own.
	custom := worker.IssueInfo{Number: 7, State: "OPEN", Labels: []string{"work-item"}}
	if got := runTicketProblem(&custom, "work-item"); got != "" {
		t.Errorf("a ticket under the project's own label was refused: %q", got)
	}
	if got := runTicketProblem(&custom, "ai-task"); !strings.Contains(got, "`ai-task` label") {
		t.Errorf("problem = %q, want it to name the label that is missing", got)
	}
}

// What a run starts from, once its checks have passed. cmdRun makes this one
// call between the checks and the lock; here is what the call has to leave
// behind. Left out, the first round ends the run (the marker of the last
// one), or the run stops at a limit the last run reached (the count of its
// rounds).
func TestStartRun(t *testing.T) {
	dir := t.TempDir()

	// What the last run left behind.
	if err := stopmark.Write(dir, "awkit stop", "needs_human_review"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(layout.State(dir, "loop_count"), []byte("37"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := startRun(dir); err != nil {
		t.Fatalf("startRun: %v", err)
	}

	if reason, present := stopmark.Read(dir); present {
		t.Errorf("the STOP marker of the last run is still there (%q)", reason)
	}
	if got, err := os.ReadFile(layout.State(dir, "loop_count")); err != nil || string(got) != "0" {
		t.Errorf("loop_count = %q (%v), want 0", got, err)
	}
	if info, err := os.Stat(layout.Logs(dir)); err != nil || !info.IsDir() {
		t.Errorf("the log directory is not there: %v", err)
	}

	// A project the run cannot write to: it says what it could not do.
	blocked := filepath.Join(t.TempDir(), "a-file")
	if err := os.WriteFile(blocked, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := startRun(blocked); err == nil {
		t.Error("a run started in a project whose state cannot be written")
	}
}

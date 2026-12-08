package status

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/kickoff"
)

func TestCollect_NoFiles(t *testing.T) {
	tmpDir := t.TempDir()

	report, err := Collect(tmpDir, Options{})
	if err != nil {
		t.Fatalf("Collect returned error: %v", err)
	}

	if report.Run.State != "no_lock" {
		t.Fatalf("Run.State = %q, want %q", report.Run.State, "no_lock")
	}
	if report.Control.StopPresent {
		t.Fatal("StopPresent should be false when STOP file is missing")
	}
	if len(report.Suggestions) != 0 || len(report.Warnings) != 0 {
		t.Fatalf("a project where nothing ran: suggestions %q, warnings %q", report.Suggestions, report.Warnings)
	}
}

func TestCollect_LockRunning(t *testing.T) {
	tmpDir := t.TempDir()

	lockPath := filepath.Join(tmpDir, ".ai", "state", "kickoff.lock")
	if err := os.MkdirAll(filepath.Dir(lockPath), 0755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}

	info := kickoff.LockInfo{
		PID:       os.Getpid(),
		StartTime: time.Now(),
		Hostname:  "test-host",
	}
	data, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		t.Fatalf("MarshalIndent failed: %v", err)
	}
	if err := os.WriteFile(lockPath, data, 0644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

	report, err := Collect(tmpDir, Options{})
	if err != nil {
		t.Fatalf("Collect returned error: %v", err)
	}

	if report.Run.State != "running" {
		t.Fatalf("Run.State = %q, want %q", report.Run.State, "running")
	}
	if report.Run.ProcessAlive == nil || !*report.Run.ProcessAlive {
		t.Fatalf("Run.ProcessAlive = %v, want true", report.Run.ProcessAlive)
	}
}

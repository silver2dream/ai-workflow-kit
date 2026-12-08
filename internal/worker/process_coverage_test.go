package worker

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// ---------------------------------------------------------------------------
// WritePIDFile / ReadPIDFile / CleanupPIDFile
// ---------------------------------------------------------------------------

func TestCov_ReadPIDFile_InvalidJSON(t *testing.T) {
	dir := t.TempDir()
	pidDir := filepath.Join(dir, ".ai", "state", "pids")
	os.MkdirAll(pidDir, 0700)
	os.WriteFile(filepath.Join(pidDir, "issue-1.json"), []byte("not json"), 0600)

	_, err := ReadPIDFile(dir, 1)
	if err == nil {
		t.Error("expected error for invalid JSON")
	}
}

func TestCov_PIDFileJSON(t *testing.T) {
	now := time.Now()
	info := &PIDFile{
		PID:         9999,
		StartTime:   now.Unix(),
		IssueNumber: 10,
		SessionID:   "sess-123",
		StartedAt:   now,
	}

	data, err := json.Marshal(info)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}

	var loaded PIDFile
	if err := json.Unmarshal(data, &loaded); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}

	if loaded.PID != 9999 {
		t.Errorf("PID mismatch: %d", loaded.PID)
	}
}

// ---------------------------------------------------------------------------
// IsProcessRunning / IsProcessRunningByPID
// ---------------------------------------------------------------------------

func TestCov_IsProcessRunningByPID_InvalidPID(t *testing.T) {
	if IsProcessRunningByPID(0) {
		t.Error("expected false for PID 0")
	}
	if IsProcessRunningByPID(-1) {
		t.Error("expected false for negative PID")
	}
}

func TestCov_IsProcessRunningByPID_CurrentProcess(t *testing.T) {
	pid := os.Getpid()
	if !IsProcessRunningByPID(pid) {
		t.Error("expected current process to be running")
	}
}

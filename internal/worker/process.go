package worker

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// PIDFile tracks worker process for crash recovery
type PIDFile struct {
	PID         int       `json:"pid"`
	StartTime   int64     `json:"start_time"` // Unix timestamp
	IssueNumber int       `json:"issue_number"`
	SessionID   string    `json:"session_id"`
	StartedAt   time.Time `json:"started_at"`
}

// ReadPIDFile reads worker PID info
func ReadPIDFile(stateRoot string, issueNumber int) (*PIDFile, error) {
	pidPath := filepath.Join(stateRoot, ".ai", "state", "pids", fmt.Sprintf("issue-%d.json", issueNumber))
	data, err := os.ReadFile(pidPath)
	if err != nil {
		return nil, err
	}

	var info PIDFile
	if err := json.Unmarshal(data, &info); err != nil {
		return nil, fmt.Errorf("failed to parse PID file: %w", err)
	}

	return &info, nil
}

// IsProcessRunningByPID checks if a process is running by PID only
// Less reliable due to PID reuse, use IsProcessRunning when possible
func IsProcessRunningByPID(pid int) bool {
	if pid <= 0 {
		return false
	}
	return isProcessRunningOS(pid, 0)
}

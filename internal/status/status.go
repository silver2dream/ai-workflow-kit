package status

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/kickoff"
	"github.com/silver2dream/ai-workflow-kit/internal/stopmark"
)

type Options struct {
	Now time.Time
}

type Report struct {
	TimestampUTC string      `json:"timestamp_utc"`
	Root         string      `json:"root"`
	Config       ConfigInfo  `json:"config"`
	Run          RunInfo     `json:"run"`
	Control      ControlInfo `json:"control"`
	Suggestions  []string    `json:"suggestions,omitempty"`
	Warnings     []string    `json:"warnings,omitempty"`
}

type ConfigInfo struct {
	RulesKit    []string `json:"rules_kit,omitempty"`
	RulesCustom []string `json:"rules_custom,omitempty"`
}

type RunInfo struct {
	State        string      `json:"state"`
	LockFile     string      `json:"lock_file"`
	LockCorrupt  bool        `json:"lock_corrupt,omitempty"`
	PID          int         `json:"pid,omitempty"`
	ProcessAlive *bool       `json:"process_alive,omitempty"`
	StartTime    string      `json:"start_time,omitempty"`
	Hostname     string      `json:"hostname,omitempty"`
	Session      SessionInfo `json:"session"`
}

type SessionInfo struct {
	File         string         `json:"file"`
	SessionID    string         `json:"session_id,omitempty"`
	StartedAt    string         `json:"started_at,omitempty"`
	LogFile      string         `json:"log_file,omitempty"`
	EndedAt      string         `json:"ended_at,omitempty"`
	ExitReason   string         `json:"exit_reason,omitempty"`
	ActionsCount int            `json:"actions_count,omitempty"`
	LastAction   *SessionAction `json:"last_action,omitempty"`
}

type SessionAction struct {
	Type      string         `json:"type"`
	Timestamp string         `json:"timestamp"`
	Data      map[string]any `json:"data,omitempty"`
}

type ControlInfo struct {
	StopPresent bool   `json:"stop_present"`
	StopFile    string `json:"stop_file"`
	LoopCount   *int   `json:"loop_count,omitempty"`
}

type rawSessionFile struct {
	SessionID    string `json:"session_id"`
	StartedAt    string `json:"started_at"`
	PID          int    `json:"pid"`
	PIDStartTime int64  `json:"pid_start_time"`
}

type rawSessionLog struct {
	SessionID  string          `json:"session_id"`
	StartedAt  string          `json:"started_at"`
	EndedAt    string          `json:"ended_at,omitempty"`
	ExitReason string          `json:"exit_reason,omitempty"`
	Actions    []SessionAction `json:"actions"`
}

func Collect(root string, opts Options) (Report, error) {
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}

	report := Report{
		TimestampUTC: now.UTC().Format(time.RFC3339),
		Root:         root,
		Run: RunInfo{
			State:    "unknown",
			LockFile: filepath.Join(root, ".ai", "state", "kickoff.lock"),
			Session: SessionInfo{
				File: filepath.Join(root, ".ai", "state", "principal", "session.json"),
			},
		},
		Control: ControlInfo{
			StopFile: stopmark.Path(root),
		},
	}

	warnings := make([]string, 0, 4)

	// -------------------------
	// Run state from lock file
	// -------------------------
	lockInfo, lockErr := readLockInfo(report.Run.LockFile)
	switch {
	case errors.Is(lockErr, os.ErrNotExist):
		report.Run.State = "no_lock"
	case lockErr != nil:
		report.Run.State = "lock_corrupt"
		report.Run.LockCorrupt = true
		warnings = append(warnings, fmt.Sprintf("cannot read lock file: %s", report.Run.LockFile))
	default:
		report.Run.PID = lockInfo.PID
		report.Run.StartTime = lockInfo.StartTime.UTC().Format(time.RFC3339)
		report.Run.Hostname = lockInfo.Hostname
		alive := kickoff.ProcessAlive(lockInfo.PID)
		report.Run.ProcessAlive = &alive
		if alive {
			report.Run.State = "running"
		} else {
			report.Run.State = "stale_lock"
		}
	}

	// -------------------------
	// Control files
	// -------------------------
	report.Control.StopPresent = fileExists(report.Control.StopFile)

	if loopCount, err := readIntFile(filepath.Join(root, ".ai", "state", "loop_count")); err == nil {
		report.Control.LoopCount = &loopCount
	}

	// -------------------------
	// Config info (rules/agents)
	// -------------------------
	report.Config = collectConfigInfo(root)

	// -------------------------
	// The run's session (named the Principal's: see internal/session)
	// -------------------------
	if sessionFile, err := readSessionFile(report.Run.Session.File); err == nil {
		report.Run.Session.SessionID = sessionFile.SessionID
		report.Run.Session.StartedAt = sessionFile.StartedAt
		report.Run.Session.LogFile = filepath.Join(root, ".ai", "state", "principal", "sessions", sessionFile.SessionID+".json")

		if sessionLog, err := readSessionLog(report.Run.Session.LogFile); err == nil {
			report.Run.Session.EndedAt = sessionLog.EndedAt
			report.Run.Session.ExitReason = sessionLog.ExitReason
			report.Run.Session.ActionsCount = len(sessionLog.Actions)
			if len(sessionLog.Actions) > 0 {
				last := sessionLog.Actions[len(sessionLog.Actions)-1]
				report.Run.Session.LastAction = &last
			}
		}
	}

	// -------------------------
	// Suggestions / warnings
	// -------------------------
	suggestions := make([]string, 0, 6)

	if report.Control.StopPresent {
		suggestions = append(suggestions, "The last run left its STOP marker; `awkit run` clears it and goes on.")
	}

	if report.Run.State == "stale_lock" {
		suggestions = append(suggestions, "Stale lock detected; rerun `awkit run` (it will auto-clear stale lock), or delete `.ai/state/kickoff.lock` if needed.")
	}

	if report.Run.State == "running" {
		suggestions = append(suggestions, "A run is going: `awkit status` shows its lanes, and `awkit stop` asks it to stop.")
	}

	report.Suggestions = suggestions
	report.Warnings = warnings
	return report, nil
}

func readLockInfo(path string) (*kickoff.LockInfo, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var info kickoff.LockInfo
	if err := json.Unmarshal(data, &info); err != nil {
		return nil, err
	}
	return &info, nil
}

func readSessionFile(path string) (*rawSessionFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var session rawSessionFile
	if err := json.Unmarshal(data, &session); err != nil {
		return nil, err
	}
	return &session, nil
}

func readSessionLog(path string) (*rawSessionLog, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var log rawSessionLog
	if err := json.Unmarshal(data, &log); err != nil {
		return nil, err
	}
	if log.Actions == nil {
		log.Actions = []SessionAction{}
	}
	return &log, nil
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func readIntFile(path string) (int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	s := strings.TrimSpace(string(data))
	if s == "" {
		return 0, fmt.Errorf("empty int file: %s", path)
	}
	i, err := strconv.Atoi(s)
	if err != nil {
		return 0, err
	}
	return i, nil
}

func collectConfigInfo(root string) ConfigInfo {
	// What is shown is what is in effect: the rules a file that names none
	// still gets are listed.
	cfg, err := config.Load(root)
	if err != nil {
		return ConfigInfo{}
	}
	return ConfigInfo{RulesKit: cfg.Rules.Kit, RulesCustom: cfg.Rules.Custom}
}

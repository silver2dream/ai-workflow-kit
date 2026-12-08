// Package session keeps the session of a run: when it started and ended, and
// why it ended. A run's session is named the Principal's (principal-*.json,
// the component principal) after the workflow that had it first; the
// engine's runs keep the name, which old records and the workbench read them
// by (design.md §14, task 5.5).
package session

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/layout"
)

// Manager handles session lifecycle operations.
// It is safe for concurrent use.
type Manager struct {
	StateRoot string
}

// logMu keeps the session logs' reads and writes (read, change, write back)
// from running into each other. It is the package's, not a manager's: a
// manager is made for each call, and the engine's lanes run side by side.
var logMu sync.Mutex

// NewManager creates a new session manager
func NewManager(stateRoot string) *Manager {
	if stateRoot == "" {
		stateRoot = resolveStateRoot()
	}
	return &Manager{StateRoot: stateRoot}
}

// SessionStateDir returns the path to the session state directory
func (m *Manager) SessionStateDir() string {
	return filepath.Join(m.StateRoot, ".ai", "state", "principal")
}

// SessionFile returns the path to the current session file
func (m *Manager) SessionFile() string {
	return filepath.Join(m.SessionStateDir(), "session.json")
}

// SessionsDir returns the path to the sessions directory
func (m *Manager) SessionsDir() string {
	return filepath.Join(m.SessionStateDir(), "sessions")
}

// ResultsDir returns the path to the results directory
func (m *Manager) ResultsDir() string {
	return layout.Results(m.StateRoot)
}

// GenerateSessionID generates a unique session ID
// Format: <role>-<YYYYMMDD>-<HHMMSS>-<random_hex_8>
func GenerateSessionID(role string) string {
	timestamp := time.Now().UTC().Format("20060102-150405")
	randomBytes := make([]byte, 4)
	_, _ = rand.Read(randomBytes)
	randomHex := hex.EncodeToString(randomBytes)
	return fmt.Sprintf("%s-%s-%s", role, timestamp, randomHex)
}

// resolveStateRoot returns the main worktree root
func resolveStateRoot() string {
	// Honor AI_STATE_ROOT if set
	if root := os.Getenv("AI_STATE_ROOT"); root != "" {
		return root
	}

	// Use git common dir to find main worktree root
	cmd := exec.Command("git", "rev-parse", "--path-format=absolute", "--git-common-dir")
	output, err := cmd.Output()
	if err == nil {
		commonDir := strings.TrimSpace(string(output))
		if commonDir != "" {
			return filepath.Dir(commonDir)
		}
	}

	// Fallback to git toplevel
	cmd = exec.Command("git", "rev-parse", "--show-toplevel")
	output, err = cmd.Output()
	if err == nil {
		return strings.TrimSpace(string(output))
	}

	// Final fallback to current directory
	wd, _ := os.Getwd()
	return wd
}

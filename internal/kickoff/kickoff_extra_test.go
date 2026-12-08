package kickoff

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/layout"
)

// =============================================================================
// LockManager – additional cases
// =============================================================================

// TestLockManager_LockInfoContainsPIDAndHostname verifies the JSON written
// by Acquire includes the current PID and a non-empty hostname.
func TestLockManager_LockInfoContainsPIDAndHostname(t *testing.T) {
	tmpDir := t.TempDir()
	lockFile := filepath.Join(tmpDir, "pid-host.lock")

	lock := NewLockManager(lockFile)
	if err := lock.Acquire(); err != nil {
		t.Fatalf("Acquire failed: %v", err)
	}
	defer lock.Release()

	data, err := os.ReadFile(lockFile)
	if err != nil {
		t.Fatalf("reading lock file: %v", err)
	}

	var info LockInfo
	if err := json.Unmarshal(data, &info); err != nil {
		t.Fatalf("unmarshal lock info: %v", err)
	}

	if info.PID != os.Getpid() {
		t.Errorf("PID = %d, want %d", info.PID, os.Getpid())
	}
	if info.Hostname == "" {
		t.Error("Hostname should not be empty")
	}
	if info.StartTime.IsZero() {
		t.Error("StartTime should not be zero")
	}
}

// TestLockManager_IsStale_CurrentPID verifies that a lock held by the
// current process is NOT reported as stale.
func TestLockManager_IsStale_CurrentPID(t *testing.T) {
	tmpDir := t.TempDir()
	lockFile := filepath.Join(tmpDir, "current.lock")

	lock := NewLockManager(lockFile)
	if err := lock.Acquire(); err != nil {
		t.Fatalf("Acquire: %v", err)
	}
	defer lock.Release()

	if lock.IsStale() {
		t.Error("Lock held by current process must not be stale")
	}
}

// TestLockManager_IsStale_NoFile verifies IsStale returns false when the
// lock file does not exist (can't read → not stale).
func TestLockManager_IsStale_NoFile(t *testing.T) {
	tmpDir := t.TempDir()
	lockFile := filepath.Join(tmpDir, "absent.lock")

	lock := NewLockManager(lockFile)
	if lock.IsStale() {
		t.Error("IsStale should return false when lock file does not exist")
	}
}

// TestLockManager_IsStale_UnreadableFile verifies IsStale returns false when
// the lock file exists but contains invalid JSON (unreadable content).
func TestLockManager_IsStale_UnreadableFile(t *testing.T) {
	tmpDir := t.TempDir()
	lockFile := filepath.Join(tmpDir, "corrupt.lock")

	if err := os.MkdirAll(tmpDir, 0700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(lockFile, []byte("not-json"), 0600); err != nil {
		t.Fatalf("write corrupt lock: %v", err)
	}

	lock := NewLockManager(lockFile)
	// readLockInfo will fail → IsStale returns false
	if lock.IsStale() {
		t.Error("IsStale should return false when lock file is unreadable/corrupt")
	}
}

// TestLockManager_AcquireAfterCorrupt verifies that Acquire succeeds when
// the existing lock file contains corrupt JSON (cannot determine PID).
func TestLockManager_AcquireAfterCorrupt(t *testing.T) {
	tmpDir := t.TempDir()
	lockFile := filepath.Join(tmpDir, "corrupt2.lock")

	if err := os.WriteFile(lockFile, []byte("{bad json}"), 0600); err != nil {
		t.Fatalf("write corrupt lock: %v", err)
	}

	lock := NewLockManager(lockFile)
	if err := lock.Acquire(); err != nil {
		t.Fatalf("Acquire after corrupt lock should succeed: %v", err)
	}
	defer lock.Release()

	// Verify the new lock has valid content
	info, err := lock.readLockInfo()
	if err != nil {
		t.Fatalf("readLockInfo after re-acquire: %v", err)
	}
	if info.PID != os.Getpid() {
		t.Errorf("PID = %d, want %d", info.PID, os.Getpid())
	}
}

// =============================================================================
// Config.Validate – additional cases
// =============================================================================

// TestConfig_Validate_SingleRepoType confirms "single-repo" is a valid type.
func TestConfig_Validate_SingleRepoType(t *testing.T) {
	cfg := &Config{
		Project: ProjectConfig{Name: "proj", Type: "single-repo"},
		Git:     GitConfig{IntegrationBranch: "main"},
	}
	errs := cfg.Validate()
	if len(errs) != 0 {
		t.Errorf("single-repo should be valid, got errors: %v", errs)
	}
}

// TestConfig_Validate_MultipleErrors verifies that all errors are collected
// rather than stopping at the first one.
func TestConfig_Validate_MultipleErrors(t *testing.T) {
	cfg := &Config{
		Project: ProjectConfig{}, // missing name and type
		// missing integration_branch
	}
	errs := cfg.Validate()
	if len(errs) < 3 {
		t.Errorf("expected at least 3 errors (name, type, branch), got %d: %v", len(errs), errs)
	}
}

// TestConfig_ValidatePaths_EmptyRepos confirms ValidatePaths with no repos
// returns zero errors.
func TestConfig_ValidatePaths_EmptyRepos(t *testing.T) {
	tmpDir := t.TempDir()
	cfg := &Config{Repos: nil}
	errs := cfg.ValidatePaths(tmpDir)
	if len(errs) != 0 {
		t.Errorf("empty repos should produce no path errors, got: %v", errs)
	}
}

// TestConfig_ValidatePaths_MissingRepoPath confirms a missing repo path is
// flagged with the correct field name.
func TestConfig_ValidatePaths_MissingRepoPath(t *testing.T) {
	tmpDir := t.TempDir()
	cfg := &Config{
		Repos: []RepoConfig{
			{Name: "backend", Path: "does-not-exist/"},
		},
	}
	errs := cfg.ValidatePaths(tmpDir)
	if len(errs) == 0 {
		t.Fatal("expected an error for non-existent repo path")
	}
	if errs[0].Field != "repos[0].path" {
		t.Errorf("Field = %q, want repos[0].path", errs[0].Field)
	}
}

// =============================================================================
// ValidationError.Error – edge cases
// =============================================================================

// TestValidationError_WithExpected ensures the Expected string appears in
// the formatted message with the correct format.
func TestValidationError_WithExpected(t *testing.T) {
	ve := ValidationError{
		Field:    "project.type",
		Message:  "invalid value: bad",
		Expected: "monorepo or single-repo",
	}
	got := ve.Error()
	if !strings.Contains(got, "expected:") {
		t.Errorf("Error() should contain 'expected:', got %q", got)
	}
	if !strings.Contains(got, "monorepo or single-repo") {
		t.Errorf("Error() should contain the Expected value, got %q", got)
	}
}

// TestValidationError_WithoutExpected ensures absence of Expected omits the
// "(expected: …)" suffix.
func TestValidationError_WithoutExpected(t *testing.T) {
	ve := ValidationError{
		Field:   "project.name",
		Message: "required field is missing",
	}
	got := ve.Error()
	if strings.Contains(got, "expected:") {
		t.Errorf("Error() should NOT contain 'expected:' when Expected is empty, got %q", got)
	}
	if !strings.Contains(got, "project.name") {
		t.Errorf("Error() should contain the field name, got %q", got)
	}
}

// =============================================================================
// FanInManager – additional cases
// =============================================================================

// =============================================================================
// OutputFormatter – ColorizeLogLine
// =============================================================================

// TestOutputFormatter_Success_WithColors verifies ANSI codes are present when
// colours are enabled.
func TestOutputFormatter_Success_WithColors(t *testing.T) {
	var buf bytes.Buffer
	f := &OutputFormatter{writer: &buf, useColors: true}
	f.Success("all good")

	out := buf.String()
	if !strings.Contains(out, colorGreen) {
		t.Error("Success with colors should contain green ANSI code")
	}
	if !strings.Contains(out, "all good") {
		t.Error("Success should contain the message")
	}
}

// TestOutputFormatter_Error_WithColors verifies ANSI codes are present when
// colours are enabled.
func TestOutputFormatter_Error_WithColors(t *testing.T) {
	var buf bytes.Buffer
	f := &OutputFormatter{writer: &buf, useColors: true}
	f.Error("something broke")

	out := buf.String()
	if !strings.Contains(out, colorRed) {
		t.Error("Error with colors should contain red ANSI code")
	}
}

// TestOutputFormatter_Warning_WithColors verifies ANSI codes appear for warnings.
func TestOutputFormatter_Warning_WithColors(t *testing.T) {
	var buf bytes.Buffer
	f := &OutputFormatter{writer: &buf, useColors: true}
	f.Warning("watch out")

	out := buf.String()
	if !strings.Contains(out, colorYellow) {
		t.Error("Warning with colors should contain yellow ANSI code")
	}
}

// =============================================================================
// OutputParser – tailer callback paths
// =============================================================================

// =============================================================================
// SignalHandler – SetExecutor / SetFanInManager / Cleanup with nil components
// =============================================================================

// =============================================================================
// RotatingLogger – concurrent writes and FilePath after close
// =============================================================================

// TestRotatingLogger_ConcurrentWrites verifies the logger does not panic or
// corrupt when multiple goroutines write simultaneously.
func TestRotatingLogger_ConcurrentWrites(t *testing.T) {
	tmpDir := t.TempDir()
	logger, err := NewRotatingLogger(tmpDir)
	if err != nil {
		t.Fatalf("NewRotatingLogger: %v", err)
	}
	defer logger.Close()

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			logger.Write([]byte("concurrent log line\n"))
		}()
	}
	wg.Wait()
}

// TestRotatingLogger_FilePathAfterClose verifies FilePath returns empty string
// after Close.
func TestRotatingLogger_FilePathAfterClose(t *testing.T) {
	tmpDir := t.TempDir()
	logger, err := NewRotatingLogger(tmpDir)
	if err != nil {
		t.Fatalf("NewRotatingLogger: %v", err)
	}

	if logger.FilePath() == "" {
		t.Error("FilePath should be non-empty before Close")
	}

	logger.Close()

	if logger.FilePath() != "" {
		t.Error("FilePath should be empty after Close")
	}
}

// =============================================================================
// LogTailer – StopAndWait completes without deadlock
// =============================================================================

// =============================================================================
// LogLine struct
// =============================================================================

// =============================================================================
// Preflight – CheckRepoPaths with empty repo list
// =============================================================================

// TestPreflightChecker_CheckRepoPaths_EmptyRepos verifies that an empty repo
// list causes CheckRepoPaths to pass (nothing to validate).
func TestPreflightChecker_CheckRepoPaths_EmptyRepos(t *testing.T) {
	tmpDir := t.TempDir()
	aiConfigDir := filepath.Dir(layout.Config(tmpDir))
	os.MkdirAll(aiConfigDir, 0755)
	configPath := layout.Config(tmpDir)

	checker := NewPreflightChecker(configPath, "")
	checker.config = &Config{Repos: []RepoConfig{}}

	result := checker.CheckRepoPaths()
	if !result.Passed {
		t.Errorf("empty repos should pass CheckRepoPaths: %s", result.Message)
	}
}

// =============================================================================
// CheckPermissions / CheckAgents (preflight.go)
// =============================================================================

func TestCheckPermissions_MissingAll(t *testing.T) {
	dir := t.TempDir()
	// Build a config path that resolves to dir as stateRoot:
	// configPath = dir/.ai/config/workflow.yaml
	// stateRoot = filepath.Dir(filepath.Dir(filepath.Dir(configPath))) = dir
	configPath := layout.Config(dir)
	os.MkdirAll(filepath.Dir(configPath), 0755)

	p := NewPreflightChecker(configPath, "lock.pid")
	result := p.CheckPermissions()
	// Should pass (non-fatal) even when permissions are missing
	if !result.Passed {
		t.Errorf("CheckPermissions should always pass (non-fatal), got: %s", result.Message)
	}
	if result.Name != "Permissions" {
		t.Errorf("Name = %q, want 'Permissions'", result.Name)
	}
}

func TestCheckAgents_MissingAll(t *testing.T) {
	dir := t.TempDir()
	configPath := layout.Config(dir)
	os.MkdirAll(filepath.Dir(configPath), 0755)

	p := NewPreflightChecker(configPath, "lock.pid")
	result := p.CheckAgents()
	// Should pass (non-fatal) even when agents are missing
	if !result.Passed {
		t.Errorf("CheckAgents should always pass (non-fatal), got: %s", result.Message)
	}
	if result.Name != "Agents" {
		t.Errorf("Name = %q, want 'Agents'", result.Name)
	}
}

func TestCheckAgents_AllPresent(t *testing.T) {
	dir := t.TempDir()
	configPath := layout.Config(dir)
	os.MkdirAll(filepath.Dir(configPath), 0755)

	// Create both agent files
	agentsDir := filepath.Join(dir, ".claude", "agents")
	os.MkdirAll(agentsDir, 0755)
	for _, name := range []string{"pr-reviewer.md", "conflict-resolver.md"} {
		os.WriteFile(filepath.Join(agentsDir, name), []byte("agent content"), 0644)
	}

	p := NewPreflightChecker(configPath, "lock.pid")
	result := p.CheckAgents()
	if !result.Passed {
		t.Errorf("CheckAgents with all present should pass: %s", result.Message)
	}
	if result.Warning {
		t.Errorf("CheckAgents with all present should not warn: %s", result.Message)
	}
}

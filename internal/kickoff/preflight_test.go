package kickoff

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/layout"
	"github.com/silver2dream/ai-workflow-kit/internal/stopmark"
)

// TestPreflightChecker_RunAll tests all pre-flight checks
// Now includes: gh CLI, gh auth, claude CLI, codex CLI, git status, stop marker, lock, config, PTY
func TestPreflightChecker_RunAll(t *testing.T) {
	// Skip if gh CLI is not installed (CI environment may not have it)
	if _, err := exec.LookPath("gh"); err != nil {
		t.Skip("Skipping test: gh CLI not installed")
	}

	// Create temp directory
	tmpDir, err := os.MkdirTemp("", "preflight-test-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	// Create valid config
	// configPath must be nested under .ai/config/ so baseDir() resolves to tmpDir
	aiConfigDir := filepath.Dir(layout.Config(tmpDir))
	if err := os.MkdirAll(aiConfigDir, 0755); err != nil {
		t.Fatalf("Failed to create .ai/config dir: %v", err)
	}
	configPath := layout.Config(tmpDir)
	configContent := `version: "1.0"
project:
  name: test-project
  type: single-repo
repos:
  - name: test-repo
    type: root
    path: ./
git:
  integration_branch: feat/test
`
	if err := os.WriteFile(configPath, []byte(configContent), 0644); err != nil {
		t.Fatalf("Failed to write config: %v", err)
	}

	lockFile := filepath.Join(tmpDir, "kickoff.lock")

	checker := NewPreflightChecker(configPath, lockFile)
	results, err := checker.RunAll()

	// May fail due to gh auth or git status - that's expected in test environment
	// Just verify we get results
	if len(results) == 0 {
		t.Error("RunAll should return at least some results")
	}

	// Verify expected checks are present
	expectedChecks := map[string]bool{
		"gh CLI":             false,
		"gh Auth":            false,
		"claude CLI":         false,
		"codex CLI":          false,
		"Git Status":         false,
		"Stop Marker":        false,
		"Lock File":          false,
		"Config":             false,
		"Repo Paths":         false,
		"Integration Branch": false,
		"GitHub Repo":        false,
		"PTY":                false,
	}

	for _, result := range results {
		if _, ok := expectedChecks[result.Name]; ok {
			expectedChecks[result.Name] = true
		}
	}

	// Check that at least gh CLI check was performed (first check)
	if !expectedChecks["gh CLI"] {
		t.Error("gh CLI check should be performed")
	}

	// If we got an error, it should be from one of the expected checks
	if err != nil {
		t.Logf("RunAll returned error (expected in test env): %v", err)
	}
}

// TestPreflightChecker_CheckGhCLI tests gh CLI check
func TestPreflightChecker_CheckGhCLI(t *testing.T) {
	checker := NewPreflightChecker("", "")
	result := checker.CheckGhCLI()

	// Result depends on whether gh is installed
	if _, err := exec.LookPath("gh"); err != nil {
		if result.Passed {
			t.Error("CheckGhCLI should fail when gh is not installed")
		}
	} else {
		if !result.Passed {
			t.Errorf("CheckGhCLI should pass when gh is installed: %s", result.Message)
		}
	}
}

// TestPreflightChecker_CheckClaudeCLI tests claude CLI check
func TestPreflightChecker_CheckClaudeCLI(t *testing.T) {
	checker := NewPreflightChecker("", "")
	result := checker.CheckClaudeCLI()

	// Result depends on whether claude is installed
	if _, err := exec.LookPath("claude"); err != nil {
		if result.Passed {
			t.Error("CheckClaudeCLI should fail when claude is not installed")
		}
	} else {
		if !result.Passed {
			t.Errorf("CheckClaudeCLI should pass when claude is installed: %s", result.Message)
		}
	}
}

// TestPreflightChecker_CheckCodexCLI tests codex CLI check (warning only)
func TestPreflightChecker_CheckCodexCLI(t *testing.T) {
	checker := NewPreflightChecker("", "")
	result := checker.CheckCodexCLI()

	// Codex check should always pass (it's a warning only)
	if !result.Passed {
		t.Errorf("CheckCodexCLI should always pass (warning only): %s", result.Message)
	}

	// If codex is not installed, should have warning flag
	if _, err := exec.LookPath("codex"); err != nil {
		if !result.Warning {
			t.Error("CheckCodexCLI should set Warning flag when codex is not installed")
		}
	}
}

// The STOP marker ends the run that is going. It does not stand in the way of
// the next one: every run ends with it, a finished one too, and a run that
// refused to start over it had to be forced each time. The check says the
// marker is there and why, and changes nothing: a dry run leaves the project
// as it is.
func TestPreflightChecker_CheckStopMarker(t *testing.T) {
	tmpDir := t.TempDir()
	oldWd, _ := os.Getwd()
	if err := os.Chdir(tmpDir); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(oldWd)

	checker := NewPreflightChecker("", "")

	if result := checker.CheckStopMarker(); !result.Passed || result.Warning {
		t.Errorf("no marker: %+v, want a plain pass", result)
	}

	if err := stopmark.Write(".", "stop-workflow", "needs_human_review"); err != nil {
		t.Fatal(err)
	}
	result := checker.CheckStopMarker()
	if !result.Passed || !result.Warning || !strings.Contains(result.Message, "needs_human_review") || !strings.Contains(result.Message, "clears") {
		t.Errorf("the marker of a run that stopped: %+v, want a warning that names the reason and says the run clears it", result)
	}
	if _, present := stopmark.Read("."); !present {
		t.Error("the check removed the marker; a dry run must change nothing")
	}

	if err := os.WriteFile(stopmark.Path("."), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if result := checker.CheckStopMarker(); !result.Passed || !result.Warning {
		t.Errorf("a marker made by hand: %+v, want a warning and no failure", result)
	}
}

// TestPreflightChecker_CheckLockFile tests lock file checking
func TestPreflightChecker_CheckLockFile(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "preflight-lock-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	lockFile := filepath.Join(tmpDir, "kickoff.lock")
	checker := NewPreflightChecker("", lockFile)

	// Test 1: No lock file exists
	result := checker.CheckLockFile()
	if !result.Passed {
		t.Errorf("CheckLockFile should pass when no lock exists: %s", result.Message)
	}

	// Test 2: Stale lock file (non-existent PID)
	staleContent := `{"pid": 999999999, "start_time": "2020-01-01T00:00:00Z", "hostname": "test"}`
	if err := os.WriteFile(lockFile, []byte(staleContent), 0644); err != nil {
		t.Fatalf("Failed to write stale lock: %v", err)
	}

	result = checker.CheckLockFile()
	if !result.Passed {
		t.Errorf("CheckLockFile should pass for stale lock: %s", result.Message)
	}
}

// TestPreflightChecker_CheckConfig tests config validation
func TestPreflightChecker_CheckConfig(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "preflight-config-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	tests := []struct {
		name       string
		config     string
		shouldPass bool
	}{
		{
			name: "valid config",
			config: `version: "1.0"
project:
  name: test
  type: single-repo
repos:
  - name: test
    type: root
    path: ./
git:
  integration_branch: feat/test
specs:
  path: .ai/specs
`,
			shouldPass: true,
		},
		{
			name: "missing project name",
			config: `version: "1.0"
project:
  type: single-repo
repos:
  - name: test
    type: root
    path: ./
git:
  integration_branch: feat/test
`,
			shouldPass: false,
		},
		{
			name:       "invalid yaml",
			config:     `invalid: yaml: content`,
			shouldPass: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			configPath := filepath.Join(tmpDir, "workflow.yaml")
			if err := os.WriteFile(configPath, []byte(tt.config), 0644); err != nil {
				t.Fatalf("Failed to write config: %v", err)
			}

			checker := NewPreflightChecker(configPath, "")
			result := checker.CheckConfig()

			if result.Passed != tt.shouldPass {
				t.Errorf("CheckConfig() passed=%v, want %v: %s", result.Passed, tt.shouldPass, result.Message)
			}
		})
	}
}

// TestPreflightChecker_CheckConfig_FileNotFound tests missing config
func TestPreflightChecker_CheckConfig_FileNotFound(t *testing.T) {
	checker := NewPreflightChecker("/nonexistent/path/workflow.yaml", "")
	result := checker.CheckConfig()

	if result.Passed {
		t.Error("CheckConfig should fail for missing file")
	}
}

// TestPreflightChecker_CheckPTY tests PTY availability check
func TestPreflightChecker_CheckPTY(t *testing.T) {
	checker := NewPreflightChecker("", "")
	result := checker.CheckPTY()

	// PTY check should always pass (fallback available)
	if !result.Passed {
		t.Errorf("CheckPTY should pass (fallback available): %s", result.Message)
	}
}

// TestPreflightChecker_Config tests config retrieval
func TestPreflightChecker_Config(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "preflight-getconfig-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	configPath := filepath.Join(tmpDir, "workflow.yaml")
	configContent := `version: "1.0"
project:
  name: my-project
  type: single-repo
repos:
  - name: test
    type: root
    path: ./
git:
  integration_branch: feat/test
specs:
  path: .ai/specs
`
	if err := os.WriteFile(configPath, []byte(configContent), 0644); err != nil {
		t.Fatalf("Failed to write config: %v", err)
	}

	checker := NewPreflightChecker(configPath, "")

	// Config should be nil before CheckConfig
	if checker.Config() != nil {
		t.Error("Config should be nil before CheckConfig")
	}

	// Run CheckConfig
	checker.CheckConfig()

	// Config should be set after CheckConfig
	cfg := checker.Config()
	if cfg == nil {
		t.Fatal("Config should not be nil after CheckConfig")
	}

	if cfg.Project.Name != "my-project" {
		t.Errorf("Config project name = %q, want %q", cfg.Project.Name, "my-project")
	}
}

// TestNewPreflightChecker tests checker creation
func TestNewPreflightChecker(t *testing.T) {
	checker := NewPreflightChecker("/path/to/config.yaml", "/path/to/lock")

	if checker == nil {
		t.Fatal("NewPreflightChecker returned nil")
	}

	if checker.configPath != "/path/to/config.yaml" {
		t.Errorf("configPath = %q, want %q", checker.configPath, "/path/to/config.yaml")
	}

	if checker.lockFile != "/path/to/lock" {
		t.Errorf("lockFile = %q, want %q", checker.lockFile, "/path/to/lock")
	}
}

// TestCheckRepoPaths tests repo path validation
func TestCheckRepoPaths(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "preflight-repopaths-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	aiConfigDir := filepath.Dir(layout.Config(tmpDir))
	os.MkdirAll(aiConfigDir, 0755)
	configPath := layout.Config(tmpDir)

	t.Run("valid_paths", func(t *testing.T) {
		// Create the repo directory
		os.MkdirAll(filepath.Join(tmpDir, "backend"), 0755)

		checker := NewPreflightChecker(configPath, "")
		checker.config = &Config{
			Repos: []RepoConfig{{Name: "backend", Path: "backend/", Type: "directory"}},
		}

		result := checker.CheckRepoPaths()
		if !result.Passed {
			t.Errorf("should pass with valid paths: %s", result.Message)
		}
	})

	t.Run("missing_paths", func(t *testing.T) {
		checker := NewPreflightChecker(configPath, "")
		checker.config = &Config{
			Repos: []RepoConfig{{Name: "missing-repo", Path: "does-not-exist/", Type: "directory"}},
		}

		result := checker.CheckRepoPaths()
		if result.Passed {
			t.Error("should fail with missing repo path")
		}
		if !strings.Contains(result.Message, "does-not-exist") {
			t.Errorf("message should mention missing path: %s", result.Message)
		}
	})

	t.Run("nil_config", func(t *testing.T) {
		checker := NewPreflightChecker(configPath, "")
		checker.config = nil

		result := checker.CheckRepoPaths()
		if result.Passed {
			t.Error("should fail with nil config")
		}
	})
}

// TestCheckIntegrationBranch tests integration branch existence check
func TestCheckIntegrationBranch(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Skipping test: git not installed")
	}

	t.Run("nil_config", func(t *testing.T) {
		checker := NewPreflightChecker("", "")
		checker.config = nil

		result := checker.CheckIntegrationBranch()
		if !result.Passed {
			t.Errorf("should pass (warning) with nil config: %s", result.Message)
		}
		if !result.Warning {
			t.Error("should be a warning with nil config")
		}
	})

	t.Run("empty_branch", func(t *testing.T) {
		checker := NewPreflightChecker("", "")
		checker.config = &Config{Git: GitConfig{IntegrationBranch: ""}}

		result := checker.CheckIntegrationBranch()
		if !result.Passed {
			t.Errorf("should pass (warning) with empty branch: %s", result.Message)
		}
		if !result.Warning {
			t.Error("should be a warning with empty branch")
		}
	})

	t.Run("nonexistent_branch", func(t *testing.T) {
		// Create a temp git repo
		tmpDir, err := os.MkdirTemp("", "preflight-branch-*")
		if err != nil {
			t.Fatalf("Failed to create temp dir: %v", err)
		}
		defer os.RemoveAll(tmpDir)

		cmd := exec.Command("git", "init")
		cmd.Dir = tmpDir
		cmd.Run()
		cmd = exec.Command("git", "config", "user.email", "test@test.com")
		cmd.Dir = tmpDir
		cmd.Run()
		cmd = exec.Command("git", "config", "user.name", "Test")
		cmd.Dir = tmpDir
		cmd.Run()
		os.WriteFile(filepath.Join(tmpDir, "f.txt"), []byte("x"), 0644)
		cmd = exec.Command("git", "add", ".")
		cmd.Dir = tmpDir
		cmd.Run()
		cmd = exec.Command("git", "commit", "-m", "init")
		cmd.Dir = tmpDir
		cmd.Run()

		oldWd, _ := os.Getwd()
		os.Chdir(tmpDir)
		defer os.Chdir(oldWd)

		checker := NewPreflightChecker("", "")
		checker.config = &Config{Git: GitConfig{IntegrationBranch: "feat/does-not-exist"}}

		result := checker.CheckIntegrationBranch()
		if !result.Passed {
			t.Errorf("should pass (warning) for missing branch: %s", result.Message)
		}
		if !result.Warning {
			t.Error("should be a warning for missing branch")
		}
	})
}

// TestCheckGitHubRepo tests GitHub repo accessibility check
func TestCheckGitHubRepo(t *testing.T) {
	t.Run("always_passes_or_warns", func(t *testing.T) {
		checker := NewPreflightChecker("", "")

		result := checker.CheckGitHubRepo()
		// Should always pass (either with info or warning)
		if !result.Passed {
			t.Errorf("CheckGitHubRepo should always pass (warning-only): %s", result.Message)
		}
	})
}

// ============================================================
// Tests migrated from test_preflight.py
// Property 6: Preflight Execution for All Types
// Property 13: Remote Accessibility Verification
// Property 27: Submodule Detached HEAD Handling
// ============================================================

// ValidateRepoType validates that repo type is one of the allowed values.
// This is a helper function for testing that mirrors the Python implementation.
func ValidateRepoType(repoType string) bool {
	switch repoType {
	case "root", "directory", "submodule":
		return true
	default:
		return false
	}
}

// TestValidRepoTypes tests all valid repo types are recognized.
// Property 6: Preflight Execution for All Types
func TestValidRepoTypes(t *testing.T) {
	validTypes := []string{"root", "directory", "submodule"}

	for _, repoType := range validTypes {
		t.Run("valid_"+repoType, func(t *testing.T) {
			if !ValidateRepoType(repoType) {
				t.Errorf("ValidateRepoType(%q) should return true", repoType)
			}
		})
	}
}

// TestInvalidRepoTypes tests invalid repo types are rejected.
func TestInvalidRepoTypes(t *testing.T) {
	invalidTypes := []string{"invalid", "unknown", "", "ROOT", "Directory"}

	for _, repoType := range invalidTypes {
		t.Run("invalid_"+repoType, func(t *testing.T) {
			if ValidateRepoType(repoType) {
				t.Errorf("ValidateRepoType(%q) should return false", repoType)
			}
		})
	}
}

// TestPreflightCheckGitClean tests git working tree clean check
func TestPreflightCheckGitClean(t *testing.T) {
	// Skip if git is not installed
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Skipping test: git not installed")
	}

	tmpDir, err := os.MkdirTemp("", "preflight-git-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	// Initialize git repo
	cmd := exec.Command("git", "init")
	cmd.Dir = tmpDir
	if err := cmd.Run(); err != nil {
		t.Fatalf("Failed to init git repo: %v", err)
	}

	// Configure git
	cmd = exec.Command("git", "config", "user.email", "test@test.com")
	cmd.Dir = tmpDir
	cmd.Run()
	cmd = exec.Command("git", "config", "user.name", "Test User")
	cmd.Dir = tmpDir
	cmd.Run()

	// Create initial commit
	testFile := filepath.Join(tmpDir, "README.md")
	if err := os.WriteFile(testFile, []byte("# Test"), 0644); err != nil {
		t.Fatalf("Failed to write file: %v", err)
	}
	cmd = exec.Command("git", "add", ".")
	cmd.Dir = tmpDir
	cmd.Run()
	cmd = exec.Command("git", "commit", "-m", "Initial commit")
	cmd.Dir = tmpDir
	cmd.Run()

	// Save current directory and change to temp dir
	oldWd, _ := os.Getwd()
	os.Chdir(tmpDir)
	defer os.Chdir(oldWd)

	checker := NewPreflightChecker("", "")

	t.Run("clean_repo", func(t *testing.T) {
		result := checker.CheckGitClean()
		if !result.Passed {
			t.Errorf("CheckGitClean should pass for clean repo: %s", result.Message)
		}
	})

	t.Run("dirty_repo", func(t *testing.T) {
		// Create uncommitted file
		dirtyFile := filepath.Join(tmpDir, "dirty.txt")
		if err := os.WriteFile(dirtyFile, []byte("uncommitted"), 0644); err != nil {
			t.Fatalf("Failed to write dirty file: %v", err)
		}
		defer os.Remove(dirtyFile)

		result := checker.CheckGitClean()
		if result.Passed {
			t.Error("CheckGitClean should fail for dirty repo")
		}
		if result.Message == "" || result.Message == "Working directory clean" {
			t.Error("CheckGitClean should include error message for dirty repo")
		}
	})
}

// TestPreflightDirectoryExists tests directory existence check
func TestPreflightDirectoryExists(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "preflight-dir-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	t.Run("existing_directory", func(t *testing.T) {
		// Create subdirectory
		subDir := filepath.Join(tmpDir, "backend")
		if err := os.MkdirAll(subDir, 0755); err != nil {
			t.Fatalf("Failed to create subdir: %v", err)
		}

		// Check directory exists
		info, err := os.Stat(subDir)
		if err != nil {
			t.Errorf("Directory should exist: %v", err)
		}
		if !info.IsDir() {
			t.Error("Path should be a directory")
		}
	})

	t.Run("nonexistent_directory", func(t *testing.T) {
		nonexistent := filepath.Join(tmpDir, "nonexistent")
		_, err := os.Stat(nonexistent)
		if !os.IsNotExist(err) {
			t.Error("Nonexistent directory should return error")
		}
	})
}

// TestPreflightSubmoduleCheck tests submodule detection
func TestPreflightSubmoduleCheck(t *testing.T) {
	// Skip if git is not installed
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Skipping test: git not installed")
	}

	tmpDir, err := os.MkdirTemp("", "preflight-submodule-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	t.Run("directory_with_git", func(t *testing.T) {
		// Create directory with .git (simulates submodule)
		subDir := filepath.Join(tmpDir, "backend")
		if err := os.MkdirAll(subDir, 0755); err != nil {
			t.Fatalf("Failed to create subdir: %v", err)
		}

		cmd := exec.Command("git", "init")
		cmd.Dir = subDir
		if err := cmd.Run(); err != nil {
			t.Fatalf("Failed to init git in subdir: %v", err)
		}

		// Check .git exists
		gitPath := filepath.Join(subDir, ".git")
		if _, err := os.Stat(gitPath); os.IsNotExist(err) {
			t.Error(".git should exist in initialized git directory")
		}
	})

	t.Run("directory_without_git", func(t *testing.T) {
		// Create directory without .git
		plainDir := filepath.Join(tmpDir, "frontend")
		if err := os.MkdirAll(plainDir, 0755); err != nil {
			t.Fatalf("Failed to create plain dir: %v", err)
		}

		gitPath := filepath.Join(plainDir, ".git")
		if _, err := os.Stat(gitPath); !os.IsNotExist(err) {
			t.Error("Plain directory should not have .git")
		}
	})
}

// TestPreflightSubmoduleDetachedHead tests submodule detached HEAD detection
// Property 27: Submodule Detached HEAD Handling
func TestPreflightSubmoduleDetachedHead(t *testing.T) {
	// Skip if git is not installed
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Skipping test: git not installed")
	}

	tmpDir, err := os.MkdirTemp("", "preflight-detached-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	// Initialize git repo
	cmd := exec.Command("git", "init")
	cmd.Dir = tmpDir
	if err := cmd.Run(); err != nil {
		t.Fatalf("Failed to init git repo: %v", err)
	}

	// Configure git
	cmd = exec.Command("git", "config", "user.email", "test@test.com")
	cmd.Dir = tmpDir
	cmd.Run()
	cmd = exec.Command("git", "config", "user.name", "Test User")
	cmd.Dir = tmpDir
	cmd.Run()

	// Create initial commit
	testFile := filepath.Join(tmpDir, "README.md")
	if err := os.WriteFile(testFile, []byte("# Test"), 0644); err != nil {
		t.Fatalf("Failed to write file: %v", err)
	}
	cmd = exec.Command("git", "add", ".")
	cmd.Dir = tmpDir
	cmd.Run()
	cmd = exec.Command("git", "commit", "-m", "Initial commit")
	cmd.Dir = tmpDir
	cmd.Run()

	t.Run("on_branch", func(t *testing.T) {
		// Check if on a branch (not detached)
		cmd := exec.Command("git", "symbolic-ref", "-q", "HEAD")
		cmd.Dir = tmpDir
		err := cmd.Run()
		if err != nil {
			t.Error("Should be on a branch, not detached HEAD")
		}
	})

	t.Run("detached_head", func(t *testing.T) {
		// Get current HEAD SHA
		cmd := exec.Command("git", "rev-parse", "HEAD")
		cmd.Dir = tmpDir
		output, err := cmd.Output()
		if err != nil {
			t.Fatalf("Failed to get HEAD SHA: %v", err)
		}
		headSHA := strings.TrimSpace(string(output))

		// Checkout the SHA to create detached HEAD
		cmd = exec.Command("git", "checkout", headSHA)
		cmd.Dir = tmpDir
		if err := cmd.Run(); err != nil {
			t.Fatalf("Failed to checkout SHA: %v", err)
		}

		// Check if in detached HEAD state
		cmd = exec.Command("git", "symbolic-ref", "-q", "HEAD")
		cmd.Dir = tmpDir
		err = cmd.Run()
		if err == nil {
			t.Error("Should be in detached HEAD state")
		}
	})
}

// TestPreflightCheckGitStatus tests git status porcelain output
func TestPreflightCheckGitStatus(t *testing.T) {
	// Skip if git is not installed
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Skipping test: git not installed")
	}

	tmpDir, err := os.MkdirTemp("", "preflight-status-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	// Initialize git repo
	cmd := exec.Command("git", "init")
	cmd.Dir = tmpDir
	if err := cmd.Run(); err != nil {
		t.Fatalf("Failed to init git repo: %v", err)
	}

	// Configure git
	cmd = exec.Command("git", "config", "user.email", "test@test.com")
	cmd.Dir = tmpDir
	cmd.Run()
	cmd = exec.Command("git", "config", "user.name", "Test User")
	cmd.Dir = tmpDir
	cmd.Run()

	// Create initial commit
	testFile := filepath.Join(tmpDir, "README.md")
	if err := os.WriteFile(testFile, []byte("# Test"), 0644); err != nil {
		t.Fatalf("Failed to write file: %v", err)
	}
	cmd = exec.Command("git", "add", ".")
	cmd.Dir = tmpDir
	cmd.Run()
	cmd = exec.Command("git", "commit", "-m", "Initial commit")
	cmd.Dir = tmpDir
	cmd.Run()

	t.Run("clean_status", func(t *testing.T) {
		cmd := exec.Command("git", "status", "--porcelain")
		cmd.Dir = tmpDir
		output, err := cmd.Output()
		if err != nil {
			t.Fatalf("Failed to get git status: %v", err)
		}
		if len(strings.TrimSpace(string(output))) != 0 {
			t.Error("Clean repo should have empty git status --porcelain output")
		}
	})

	t.Run("dirty_status", func(t *testing.T) {
		// Create uncommitted file
		dirtyFile := filepath.Join(tmpDir, "new_file.txt")
		if err := os.WriteFile(dirtyFile, []byte("content"), 0644); err != nil {
			t.Fatalf("Failed to write file: %v", err)
		}
		defer os.Remove(dirtyFile)

		cmd := exec.Command("git", "status", "--porcelain")
		cmd.Dir = tmpDir
		output, err := cmd.Output()
		if err != nil {
			t.Fatalf("Failed to get git status: %v", err)
		}
		if len(strings.TrimSpace(string(output))) == 0 {
			t.Error("Dirty repo should have non-empty git status --porcelain output")
		}
		if !strings.Contains(string(output), "new_file.txt") {
			t.Error("Git status should contain the new file name")
		}
	})
}

// TestPreflightRepoTypeChecks tests repo type-specific preflight checks
// Property 6: Preflight Execution for All Types
func TestPreflightRepoTypeChecks(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "preflight-repotype-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	t.Run("root_type", func(t *testing.T) {
		// Root type: path should be "./" or empty
		repoType := "root"
		repoPath := "./"

		if !ValidateRepoType(repoType) {
			t.Error("root should be a valid repo type")
		}
		if repoPath != "./" && repoPath != "" && repoPath != "." {
			t.Error("root type typically has path './' or empty")
		}
	})

	t.Run("directory_type", func(t *testing.T) {
		// Directory type: path should point to existing directory
		repoType := "directory"
		subDir := filepath.Join(tmpDir, "backend")
		if err := os.MkdirAll(subDir, 0755); err != nil {
			t.Fatalf("Failed to create subdir: %v", err)
		}

		if !ValidateRepoType(repoType) {
			t.Error("directory should be a valid repo type")
		}

		info, err := os.Stat(subDir)
		if err != nil {
			t.Errorf("Directory should exist: %v", err)
		}
		if !info.IsDir() {
			t.Error("Path should be a directory")
		}
	})

	t.Run("submodule_type", func(t *testing.T) {
		// Submodule type: path should point to git repo
		repoType := "submodule"
		if !ValidateRepoType(repoType) {
			t.Error("submodule should be a valid repo type")
		}
	})
}

func TestWritePermissionResult(t *testing.T) {
	// A writer passes.
	if r := writePermissionResult("owner/repo", true, "alice"); !r.Passed {
		t.Errorf("writer should pass preflight, got %+v", r)
	}

	// Read-only fails, with a message that names the account + repo and tells the
	// user exactly how to fix it — so they never have to watch the loop spin.
	r := writePermissionResult("owner/repo", false, "bob")
	if r.Passed {
		t.Fatal("read-only access must FAIL preflight")
	}
	for _, want := range []string{"bob", "owner/repo", "GH_TOKEN"} {
		if !strings.Contains(r.Message, want) {
			t.Errorf("message must contain %q for it to be actionable, got: %q", want, r.Message)
		}
	}
}

// The check of the implementer's CLI names the backend the configuration
// names: agents.implementer's, or the one of the key it had before. It runs
// before the configuration is checked, and used to look at codex whatever the
// file said.
func TestCheckCodexCLI_ChecksTheConfiguredBackend(t *testing.T) {
	write := func(content string) string {
		t.Helper()
		dir := t.TempDir()
		path := layout.Config(dir)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if content != "" {
			if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return path
	}
	tests := []struct {
		name, content, want, program string
	}{
		{"claude-code", "agents: {implementer: {backend: claude-code}}\n", "claude CLI (the implementer's backend: claude-code)", "claude"},
		{"codex", "agents: {implementer: {backend: codex}}\n", "codex CLI (the implementer's backend: codex)", "codex"},
		{"agy", "agents: {implementer: {backend: agy}}\n", "agy CLI (the implementer's backend: agy)", "agy"},
		{"claude-code, under the key of before", "worker: {backend: claude-code}\n", "claude CLI (the implementer's backend: claude-code)", "claude"},
		{"both keys: the new one counts", "agents: {implementer: {backend: codex}}\nworker: {backend: claude-code}\n", "codex CLI (the implementer's backend: codex)", "codex"},
		{"no backend named", "project: {name: demo}\n", "codex CLI (the implementer's backend: codex)", "codex"},
		{"a file that is not valid", "worker: [claude-code\n", "codex CLI (the implementer's backend: codex)", "codex"},
		{"no file", "", "codex CLI (the implementer's backend: codex)", "codex"},
	}
	for _, tt := range tests {
		checker := NewPreflightChecker(write(tt.content), "")
		result := checker.CheckCodexCLI()
		if result.Name != tt.want || !result.Passed {
			t.Errorf("%s: the check is %q (passed %v), want %q and never fatal", tt.name, result.Name, result.Passed, tt.want)
		}
		// The program that is looked for is the one of that backend, whether
		// it is installed here or not.
		if !strings.HasPrefix(result.Message, tt.program+" ") {
			t.Errorf("%s: the check says %q, want it to have looked for %s", tt.name, result.Message, tt.program)
		}
	}

	// Once the configuration is loaded, it is the one that is asked.
	checker := NewPreflightChecker(write("worker: {backend: codex}\n"), "")
	loaded := &Config{}
	loaded.Agents.Implementer.Backend, loaded.Worker.Backend = "claude-code", "codex"
	checker.config = loaded
	if result := checker.CheckCodexCLI(); result.Name != "claude CLI (the implementer's backend: claude-code)" {
		t.Errorf("with a loaded configuration the check is %q", result.Name)
	}

	// A program that is not installed is a warning, never a reason to stop.
	t.Setenv("PATH", "")
	for backend, program := range map[string]string{"claude-code": "claude", "codex": "codex", "agy": "agy"} {
		result := NewPreflightChecker(write("worker: {backend: "+backend+"}\n"), "").CheckCodexCLI()
		if !result.Passed || !result.Warning || result.Message != program+" not installed (the tickets cannot be written)" {
			t.Errorf("%s without its program: %+v, want a warning that names %s", backend, result, program)
		}
	}
}

// originAndClone makes a repository with a commit on main, and a clone of it
// to work in. The test's working directory is the clone.
func originAndClone(t *testing.T) (origin, clone string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	previous, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	origin, clone = t.TempDir(), filepath.Join(t.TempDir(), "clone")
	t.Cleanup(func() { _ = os.Chdir(previous) })

	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.invalid",
			"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.invalid")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git(origin, "init", "-q", "-b", "main")
	git(origin, "commit", "-q", "--allow-empty", "-m", "first")
	git(origin, "branch", "develop")
	git(filepath.Dir(clone), "clone", "-q", origin, clone)
	git(clone, "branch", "only-here")
	if err := os.Chdir(clone); err != nil {
		t.Fatal(err)
	}
	return origin, clone
}

// A Worker's worktree is branched from the integration branch and its pull
// request is opened against it. The check asks the remote, and stops the run
// with what to do when the branch is not there. It said "will be created on
// first push" and let the run start; the first ticket then failed.
func TestCheckIntegrationBranch_AsksTheRemote(t *testing.T) {
	originAndClone(t)
	check := func(branch string) CheckResult {
		checker := NewPreflightChecker("", "")
		checker.config = &Config{Git: GitConfig{IntegrationBranch: branch}}
		return checker.CheckIntegrationBranch()
	}

	for _, branch := range []string{"main", "develop"} {
		if got := check(branch); !got.Passed || got.Warning || !strings.Contains(got.Message, `"`+branch+`"`) {
			t.Errorf("a branch that is on origin (%s): %+v, want a pass that names it", branch, got)
		}
	}

	onlyHere := check("only-here")
	if onlyHere.Passed || !strings.Contains(onlyHere.Message, "git push -u origin only-here") {
		t.Errorf("a branch that is only here: %+v, want a failure that says to push it", onlyHere)
	}

	nowhere := check("feat/example")
	if nowhere.Passed || !strings.Contains(nowhere.Message, "git branch feat/example") || !strings.Contains(nowhere.Message, "git.integration_branch") {
		t.Errorf("a branch that is nowhere: %+v, want a failure that says how to create it, or to name another", nowhere)
	}
	if strings.Contains(nowhere.Message, "will be created") {
		t.Errorf("the check still promises that the branch will appear: %s", nowhere.Message)
	}
}

// When origin cannot be asked, the check does not stop the run on a guess:
// the checks of the remote itself say what is wrong with it.
func TestCheckIntegrationBranch_WhenTheRemoteCannotBeAsked(t *testing.T) {
	_, clone := originAndClone(t)
	if out, err := exec.Command("git", "-C", clone, "remote", "remove", "origin").CombinedOutput(); err != nil {
		t.Fatalf("git remote remove: %v\n%s", err, out)
	}
	for _, branch := range []string{"only-here", "feat/example"} {
		checker := NewPreflightChecker("", "")
		checker.config = &Config{Git: GitConfig{IntegrationBranch: branch}}
		got := checker.CheckIntegrationBranch()
		if !got.Passed || !got.Warning || !strings.Contains(got.Message, "has to be on origin") {
			t.Errorf("without a remote (%s): %+v, want a warning that says where the branch has to be", branch, got)
		}
	}
}

// A run lives in GitHub issues and pull requests. A project that is not a
// repository, or has no remote named origin, is told so and how to change
// it, where the checks of the remote said "offline or no remote configured"
// and went on.
func TestCheckGitRemote(t *testing.T) {
	_, clone := originAndClone(t)
	checker := NewPreflightChecker("", "")

	if got := checker.CheckGitRemote(); !got.Passed || !strings.Contains(got.Message, "origin is ") {
		t.Errorf("a clone: %+v, want a pass that names the remote", got)
	}

	if out, err := exec.Command("git", "-C", clone, "remote", "rename", "origin", "upstream").CombinedOutput(); err != nil {
		t.Fatalf("git remote rename: %v\n%s", err, out)
	}
	if got := checker.CheckGitRemote(); got.Passed || !strings.Contains(got.Message, "git remote add origin") {
		t.Errorf("a repository whose remote is not called origin: %+v, want a failure that says how to add it", got)
	}

	outside := t.TempDir()
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(outside))
	if err := os.Chdir(outside); err != nil {
		t.Fatal(err)
	}
	if got := checker.CheckGitRemote(); got.Passed || !strings.Contains(got.Message, "not a git repository") {
		t.Errorf("a directory that is no repository: %+v, want a failure that says so", got)
	}
}

// Which checks stop a run. A missing remote and a missing integration branch
// do: every ticket fails without them, and a run that started all the same
// spent its retries on each ticket before it said so.
func TestPreflightSteps_WhichStopARun(t *testing.T) {
	stops := map[string]bool{}
	var order []string
	for _, step := range NewPreflightChecker("", "").steps() {
		stops[step.name] = step.fatal
		order = append(order, step.name)
	}
	want := map[string]bool{
		"gh CLI": true, "gh auth": true, "claude CLI": true, "implementer backend": false,
		"git remote": true, "git": true, "stop marker": false, "lock": true,
		"config": true, "repo paths": true, "integration branch": true,
		"GitHub repo": false, "repo write access": true,
		"PTY": false, "permissions": false, "agents": false,
	}
	if !reflect.DeepEqual(stops, want) {
		t.Errorf("the checks that stop a run:\n%v\nwant\n%v", stops, want)
	}
	// The tools before what is asked of them, the configuration before what
	// it names.
	before := func(a, b string) {
		t.Helper()
		ia, ib := -1, -1
		for i, name := range order {
			if name == a {
				ia = i
			}
			if name == b {
				ib = i
			}
		}
		if ia < 0 || ib < 0 || ia > ib {
			t.Errorf("%q is not checked before %q: %v", a, b, order)
		}
	}
	before("gh CLI", "gh auth")
	before("gh auth", "repo write access")
	before("git remote", "integration branch")
	before("config", "repo paths")
	before("config", "integration branch")
}

// A run stops at the first check that fails and stops it, names the check,
// and makes none after it. A check that only warns does not stop it.
func TestRunSteps(t *testing.T) {
	var made []string
	step := func(name string, passed, fatal bool) preflightStep {
		return preflightStep{name: name, fatal: fatal, check: func() CheckResult {
			made = append(made, name)
			return CheckResult{Name: name, Passed: passed, Message: name + " said so"}
		}}
	}

	results, err := runSteps([]preflightStep{step("first", true, true), step("second", false, false), step("third", false, true), step("fourth", true, true)})
	if err == nil || err.Error() != "third check failed: third said so" {
		t.Errorf("err = %v, want the third check named", err)
	}
	if !reflect.DeepEqual(made, []string{"first", "second", "third"}) || len(results) != 3 {
		t.Errorf("checks made: %v (%d results), want the first three", made, len(results))
	}

	made = nil
	results, err = runSteps([]preflightStep{step("first", true, true), step("second", false, false), step("third", true, true)})
	if err != nil || len(results) != 3 || results[1].Passed {
		t.Errorf("a check that only warns: err = %v, results = %+v", err, results)
	}
}

// A configuration that is valid passes whatever else its file holds, and the
// check says how many of the file's keys nothing reads: whoever set one takes
// it to be in force. A label under another name is not valid, since half of
// the workflow writes the name it knows.
func TestCheckConfig_KeysNothingReadsAndRenamedLabels(t *testing.T) {
	const base = "project: {name: demo, type: single-repo}\ngit: {integration_branch: main}\n"
	check := func(content string) CheckResult {
		t.Helper()
		path := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return NewPreflightChecker(path, "").CheckConfig()
	}

	for content, want := range map[string]string{
		base:                                "Valid config for project: demo",
		base + "specs: {path: .ai/specs}\n": "Valid config for project: demo (1 key is read by nothing: awkit validate names them)",
		base + "audit: {}\nescalation: {triggers: [], retry_count: 1}\n": "Valid config for project: demo (2 keys are read by nothing: awkit validate names them)",
		// The keys that have another name now are read, and said.
		base + "worker: {backend: codex}\n":                                                "Valid config for project: demo (1 key has another name now: awkit upgrade moves them, awkit validate names them)",
		base + "worker: {backend: codex}\ntimeouts: {codex_minutes: 40}\naudit: {}\n":      "Valid config for project: demo (1 key is read by nothing: awkit validate names them) (2 keys have another name now: awkit upgrade moves them, awkit validate names them)",
		base + "agents: {implementer: {backend: codex}}\nworker: {knowledge_graph: off}\n": "Valid config for project: demo",
	} {
		if got := check(content); !got.Passed || got.Message != want {
			t.Errorf("%q: passed %v, %q; want it to pass with %q", content, got.Passed, got.Message, want)
		}
	}

	got := check(base + "github: {labels: {task: todo}}\n")
	if got.Passed || !strings.Contains(got.Message, "github.labels.task: the label cannot be renamed") {
		t.Errorf("a renamed label: passed %v, %q; want the check to fail and say which label", got.Passed, got.Message)
	}
}

// A checker put In a project's folder asks git about that project, not about
// the folder awkit runs in: the workbench checks projects it was not started
// in, and this package's own folder is a git repository with an origin.
func TestPreflightChecker_In(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	bare := t.TempDir()
	r := NewPreflightChecker(layout.Config(bare), layout.State(bare, "kickoff.lock")).In(bare).CheckGitRemote()
	if r.Passed || !strings.Contains(r.Message, "not a git repository") {
		t.Errorf("a folder that is no repository: %+v", r)
	}

	repo := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", "https://example.com/rally.git"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	p := NewPreflightChecker(layout.Config(repo), layout.State(repo, "kickoff.lock")).In(repo)
	if r := p.CheckGitRemote(); !r.Passed || r.Message != "origin is https://example.com/rally.git" {
		t.Errorf("the project's origin: %+v", r)
	}
	if r := p.CheckGitClean(); !r.Passed {
		t.Errorf("an empty repository is clean: %+v", r)
	}
	if err := os.WriteFile(filepath.Join(repo, "new.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := p.CheckGitClean(); r.Passed {
		t.Errorf("a file not committed in the project: %+v", r)
	}

	if err := stopmark.Write(repo, "stop-workflow", "needs_human_review"); err != nil {
		t.Fatal(err)
	}
	if r := p.CheckStopMarker(); !r.Warning || !strings.Contains(r.Message, "needs_human_review") {
		t.Errorf("the project's STOP marker: %+v", r)
	}
	if p.baseDir() != repo {
		t.Errorf("baseDir = %q, want %q", p.baseDir(), repo)
	}
}

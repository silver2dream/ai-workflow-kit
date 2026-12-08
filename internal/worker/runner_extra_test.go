package worker

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// ---------------------------------------------------------------------------
// isValidGitRef
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// isValidRepoPath
// ---------------------------------------------------------------------------

func TestIsValidRepoPath_Valid(t *testing.T) {
	valid := []string{
		"backend",
		"frontend",
		"my-service",
		"subdir/nested",
		"some-repo",
	}
	for _, p := range valid {
		t.Run(p, func(t *testing.T) {
			if !isValidRepoPath(p) {
				t.Errorf("isValidRepoPath(%q) = false, want true", p)
			}
		})
	}
}

func TestIsValidRepoPath_Invalid(t *testing.T) {
	invalid := []string{
		"",
		"../escape",
		"a/../../b",
		"with..dots",
	}
	for _, p := range invalid {
		t.Run(fmt.Sprintf("%q", p), func(t *testing.T) {
			if isValidRepoPath(p) {
				t.Errorf("isValidRepoPath(%q) = true, want false", p)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// buildWorkerStartExtra
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// buildWorkerCompleteExtra
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// resolveSpecName / resolveTaskLine
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// resolveTimeout
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// resolveRepoConfig
// ---------------------------------------------------------------------------

func TestResolveRepoConfig_NilConfig(t *testing.T) {
	repoType, repoPath := resolveRepoConfig(nil, "backend")
	if repoType != "directory" {
		t.Errorf("repoType = %q, want %q", repoType, "directory")
	}
	if repoPath != "./" {
		t.Errorf("repoPath = %q, want %q", repoPath, "./")
	}
}

func TestResolveRepoConfig_FoundRepo(t *testing.T) {
	cfg := &workflowConfig{
		Repos: []workflowRepo{
			{Name: "backend", Type: "submodule", Path: "services/backend"},
		},
	}
	repoType, repoPath := resolveRepoConfig(cfg, "backend")
	if repoType != "submodule" {
		t.Errorf("repoType = %q, want %q", repoType, "submodule")
	}
	if repoPath != "services/backend" {
		t.Errorf("repoPath = %q, want %q", repoPath, "services/backend")
	}
}

func TestResolveRepoConfig_NotFound(t *testing.T) {
	cfg := &workflowConfig{
		Repos: []workflowRepo{
			{Name: "frontend", Type: "directory", Path: "web"},
		},
	}
	repoType, repoPath := resolveRepoConfig(cfg, "backend")
	if repoType != "directory" {
		t.Errorf("repoType = %q, want %q", repoType, "directory")
	}
	if repoPath != "./" {
		t.Errorf("repoPath = %q, want %q", repoPath, "./")
	}
}

func TestResolveRepoConfig_DefaultsWhenEmpty(t *testing.T) {
	cfg := &workflowConfig{
		Repos: []workflowRepo{
			{Name: "api"}, // no Type or Path
		},
	}
	repoType, repoPath := resolveRepoConfig(cfg, "api")
	if repoType != "directory" {
		t.Errorf("default repoType = %q, want %q", repoType, "directory")
	}
	if repoPath != "./" {
		t.Errorf("default repoPath = %q, want %q", repoPath, "./")
	}
}

// ---------------------------------------------------------------------------
// loadWorkflowConfig
// ---------------------------------------------------------------------------

func TestLoadWorkflowConfig_ValidYAML(t *testing.T) {
	dir := t.TempDir()
	yaml := `repos:
  - name: backend
    type: directory
    path: backend
    language: go
git:
  integration_branch: develop
  release_branch: main
`
	configPath := filepath.Join(dir, "workflow.yaml")
	if err := os.WriteFile(configPath, []byte(yaml), 0644); err != nil {
		t.Fatal(err)
	}

	cfg, err := loadWorkflowConfig(configPath)
	if err != nil {
		t.Fatalf("loadWorkflowConfig: %v", err)
	}
	if len(cfg.Repos) != 1 || cfg.Repos[0].Name != "backend" {
		t.Errorf("repos = %v, want backend", cfg.Repos)
	}
	if cfg.Git.IntegrationBranch != "develop" {
		t.Errorf("integration_branch = %q, want %q", cfg.Git.IntegrationBranch, "develop")
	}
}

func TestLoadWorkflowConfig_MissingFile(t *testing.T) {
	_, err := loadWorkflowConfig("/nonexistent/path/workflow.yaml")
	if err == nil {
		t.Error("expected error for missing file, got nil")
	}
}

func TestLoadWorkflowConfig_InvalidYAML(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "workflow.yaml")
	if err := os.WriteFile(configPath, []byte("not: valid: yaml: ["), 0644); err != nil {
		t.Fatal(err)
	}
	_, err := loadWorkflowConfig(configPath)
	if err == nil {
		t.Error("expected error for invalid YAML, got nil")
	}
}

// ---------------------------------------------------------------------------
// cleanupIndexLocks
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// resetFailCount (runner-local version)
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// loadAttemptInfo
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// AttemptGuard
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// TraceRecorder
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// DispatchOutput.FormatBashOutput
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// DispatchLogger
// ---------------------------------------------------------------------------

package generate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/layout"
)

func TestConfigValidate(t *testing.T) {
	tests := []struct {
		name       string
		config     Config
		wantErrors int
	}{
		{
			name: "valid config",
			config: Config{
				Project: ProjectConfig{Name: "test-project", Type: "monorepo"},
				Git:     GitConfig{IntegrationBranch: "develop"},
				Repos: []RepoConfig{
					{Name: "backend", Path: "backend/", Type: "directory"},
				},
			},
			wantErrors: 0,
		},
		{
			name:       "empty config",
			config:     Config{},
			wantErrors: 3, // project.name, project.type, git.integration_branch
		},
		{
			name: "invalid project type",
			config: Config{
				Project: ProjectConfig{Name: "test", Type: "invalid"},
				Git:     GitConfig{IntegrationBranch: "develop"},
			},
			wantErrors: 1,
		},
		{
			name: "invalid repo type",
			config: Config{
				Project: ProjectConfig{Name: "test", Type: "monorepo"},
				Git:     GitConfig{IntegrationBranch: "develop"},
				Repos: []RepoConfig{
					{Name: "backend", Path: "backend/", Type: "invalid"},
				},
			},
			wantErrors: 1,
		},
		{
			name: "missing repo name",
			config: Config{
				Project: ProjectConfig{Name: "test", Type: "monorepo"},
				Git:     GitConfig{IntegrationBranch: "develop"},
				Repos: []RepoConfig{
					{Path: "backend/", Type: "directory"},
				},
			},
			wantErrors: 1,
		},
		{
			name: "missing repo path",
			config: Config{
				Project: ProjectConfig{Name: "test", Type: "monorepo"},
				Git:     GitConfig{IntegrationBranch: "develop"},
				Repos: []RepoConfig{
					{Name: "backend", Type: "directory"},
				},
			},
			wantErrors: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			errors := tt.config.Validate()
			if len(errors) != tt.wantErrors {
				t.Errorf("Validate() got %d errors, want %d", len(errors), tt.wantErrors)
				for _, e := range errors {
					t.Logf("  error: %s", e.Error())
				}
			}
		})
	}
}

func TestValidationErrorString(t *testing.T) {
	tests := []struct {
		name     string
		err      ValidationError
		contains string
	}{
		{
			name:     "with expected",
			err:      ValidationError{Field: "project.type", Message: "invalid", Expected: "monorepo"},
			contains: "expected: monorepo",
		},
		{
			name:     "without expected",
			err:      ValidationError{Field: "project.name", Message: "required"},
			contains: "project.name: required",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := tt.err.Error()
			if !strings.Contains(result, tt.contains) {
				t.Errorf("Error() = %q, want to contain %q", result, tt.contains)
			}
		})
	}
}

func TestBuildContext(t *testing.T) {
	tests := []struct {
		name           string
		config         *Config
		wantSubmodules bool
		wantDirs       bool
		wantSingleRepo bool
	}{
		{
			name: "monorepo with submodules",
			config: &Config{
				Project: ProjectConfig{Type: "monorepo"},
				Repos: []RepoConfig{
					{Type: "submodule"},
				},
			},
			wantSubmodules: true,
		},
		{
			name: "monorepo with directories",
			config: &Config{
				Project: ProjectConfig{Type: "monorepo"},
				Repos: []RepoConfig{
					{Type: "directory"},
				},
			},
			wantDirs: true,
		},
		{
			name: "single repo",
			config: &Config{
				Project: ProjectConfig{Type: "single-repo"},
				Repos: []RepoConfig{
					{Type: "root"},
				},
			},
			wantSingleRepo: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := buildContext(t.TempDir(), tt.config)
			if ctx.HasSubmodules != tt.wantSubmodules {
				t.Errorf("HasSubmodules = %v, want %v", ctx.HasSubmodules, tt.wantSubmodules)
			}
			if ctx.HasDirectories != tt.wantDirs {
				t.Errorf("HasDirectories = %v, want %v", ctx.HasDirectories, tt.wantDirs)
			}
			if ctx.IsSingleRepo != tt.wantSingleRepo {
				t.Errorf("IsSingleRepo = %v, want %v", ctx.IsSingleRepo, tt.wantSingleRepo)
			}
		})
	}
}

func TestLoadConfig(t *testing.T) {
	// Create temp dir
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "workflow.yaml")

	// Write test config
	configContent := `
project:
  name: test-project
  type: monorepo
git:
  integration_branch: develop
  release_branch: main
repos:
  - name: backend
    path: backend/
    type: directory
    language: go
    verify:
      build: go build ./...
      test: go test ./...
`
	if err := os.WriteFile(configPath, []byte(configContent), 0644); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	config, err := loadConfig(configPath)
	if err != nil {
		t.Fatalf("loadConfig() error = %v", err)
	}

	if config.Project.Name != "test-project" {
		t.Errorf("Project.Name = %q, want %q", config.Project.Name, "test-project")
	}
	if config.Git.IntegrationBranch != "develop" {
		t.Errorf("Git.IntegrationBranch = %q, want %q", config.Git.IntegrationBranch, "develop")
	}
	if len(config.Repos) != 1 {
		t.Errorf("len(Repos) = %d, want 1", len(config.Repos))
	}

	// Check defaults
	if config.Git.ReleaseBranch != "main" {
		t.Errorf("Git.ReleaseBranch = %q, want %q", config.Git.ReleaseBranch, "main")
	}
}

func TestLoadConfigNotFound(t *testing.T) {
	_, err := loadConfig("/nonexistent/path/workflow.yaml")
	if err == nil {
		t.Error("loadConfig() expected error for nonexistent file")
	}
}

func TestGenerateDryRun(t *testing.T) {
	tmpDir := t.TempDir()

	// Setup config
	configDir := filepath.Dir(layout.Config(tmpDir))
	if err := os.MkdirAll(configDir, 0755); err != nil {
		t.Fatalf("failed to create config dir: %v", err)
	}

	configContent := `
project:
  name: test-project
  type: single-repo
git:
  integration_branch: develop
repos:
  - name: root
    path: ./
    type: root
    language: go
    verify:
      build: go build ./...
      test: go test ./...
`
	if err := os.WriteFile(layout.Config(tmpDir), []byte(configContent), 0644); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	result, err := Generate(Options{
		StateRoot: tmpDir,
		DryRun:    true,
	})
	if err != nil {
		t.Fatalf("Generate() error = %v", err)
	}

	if len(result.GeneratedFiles) == 0 {
		t.Error("Generate() returned no files in dry-run mode")
	}

	// Verify files were NOT created in dry-run mode
	claudePath := filepath.Join(tmpDir, "CLAUDE.md")
	if _, err := os.Stat(claudePath); err == nil {
		t.Error("CLAUDE.md should not exist in dry-run mode")
	}
}

func TestGenerateCreatesFiles(t *testing.T) {
	tmpDir := t.TempDir()

	// Setup config
	configDir := filepath.Dir(layout.Config(tmpDir))
	if err := os.MkdirAll(configDir, 0755); err != nil {
		t.Fatalf("failed to create config dir: %v", err)
	}

	configContent := `
project:
  name: test-project
  type: single-repo
git:
  integration_branch: develop
  release_branch: main
repos:
  - name: root
    path: ./
    type: root
    language: go
    verify:
      build: go build ./...
      test: go test ./...
rules:
  kit:
    - git-workflow
`
	if err := os.WriteFile(layout.Config(tmpDir), []byte(configContent), 0644); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	result, err := Generate(Options{
		StateRoot: tmpDir,
	})
	if err != nil {
		t.Fatalf("Generate() error = %v", err)
	}

	if len(result.GeneratedFiles) == 0 {
		t.Error("Generate() returned no files")
	}

	// Verify files were created
	expectedFiles := []string{
		filepath.Join(tmpDir, "CLAUDE.md"),
		filepath.Join(tmpDir, "AGENTS.md"),
		filepath.Join(layout.KitRules(tmpDir), "git-workflow.md"),
	}

	for _, f := range expectedFiles {
		if _, err := os.Stat(f); os.IsNotExist(err) {
			t.Errorf("expected file not created: %s", f)
		}
	}
}

func TestGenerateRequiresStateRoot(t *testing.T) {
	_, err := Generate(Options{})
	if err == nil {
		t.Error("Generate() expected error when StateRoot is empty")
	}
}

// TestGenerateAgentsMdIncludesGuardrails verifies that installed projects
// receive the Worker guardrail sections (anti-rationalization table, red
// flags, severity-tagged feedback) and the plan.md requirement.
func TestGenerateAgentsMdIncludesGuardrails(t *testing.T) {
	tmpDir := t.TempDir()

	configDir := filepath.Dir(layout.Config(tmpDir))
	if err := os.MkdirAll(configDir, 0755); err != nil {
		t.Fatalf("failed to create config dir: %v", err)
	}

	configContent := `
version: "1.2"
project:
  name: test-project
  type: single-repo
git:
  integration_branch: develop
  release_branch: main
repos:
  - name: root
    path: ./
    type: root
    language: go
    verify:
      build: go build ./...
      test: go test ./...
rules:
  kit:
    - git-workflow
`
	if err := os.WriteFile(layout.Config(tmpDir), []byte(configContent), 0644); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	if _, err := Generate(Options{StateRoot: tmpDir}); err != nil {
		t.Fatalf("Generate() error = %v", err)
	}

	data, err := os.ReadFile(filepath.Join(tmpDir, "AGENTS.md"))
	if err != nil {
		t.Fatalf("failed to read generated AGENTS.md: %v", err)
	}
	content := string(data)

	wantSections := []string{
		"## Common Rationalizations (READ BEFORE SHORTCUTTING)",
		"## Red Flags (signs your work is going off-rails)",
		"## Responding to severity-tagged feedback",
		"### 4. Implementation plan (REQUIRED before coding)",
		"### 5. Review feedback handling",
		"**Critical:**",
		"**Important:**",
	}
	for _, want := range wantSections {
		if !strings.Contains(content, want) {
			t.Errorf("generated AGENTS.md missing section: %q", want)
		}
	}
	// The Worker is no longer handed a spec's design document.
	for _, gone := range []string{"DESIGN CONTEXT", "design.md", "tasks.md"} {
		if strings.Contains(content, gone) {
			t.Errorf("generated AGENTS.md still mentions %q", gone)
		}
	}
}

func TestGenerateValidationFailure(t *testing.T) {
	tmpDir := t.TempDir()

	// Setup invalid config (missing required fields)
	configDir := filepath.Dir(layout.Config(tmpDir))
	if err := os.MkdirAll(configDir, 0755); err != nil {
		t.Fatalf("failed to create config dir: %v", err)
	}

	configContent := `
project:
  name: ""
  type: invalid
`
	if err := os.WriteFile(layout.Config(tmpDir), []byte(configContent), 0644); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	_, err := Generate(Options{StateRoot: tmpDir})
	if err == nil {
		t.Error("Generate() expected validation error")
	}
	if !strings.Contains(err.Error(), "validation failed") {
		t.Errorf("error should mention validation: %v", err)
	}
}

// TestConfigValidation_YAMLSyntaxError tests that malformed YAML fails to parse
func TestConfigValidation_YAMLSyntaxError(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "workflow.yaml")

	// Write malformed YAML (invalid indentation and syntax)
	malformedYAML := `
project:
  name: test
  type: monorepo
  invalid yaml here: [unclosed bracket
git
  integration_branch: develop
`
	if err := os.WriteFile(configPath, []byte(malformedYAML), 0644); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	_, err := loadConfig(configPath)
	if err == nil {
		t.Error("loadConfig() expected error for malformed YAML")
	}
}

// TestConfigValidation_MissingProject tests that missing project section fails validation
func TestConfigValidation_MissingProject(t *testing.T) {
	config := Config{
		Git: GitConfig{IntegrationBranch: "develop"},
		Repos: []RepoConfig{
			{Name: "backend", Path: "backend/", Type: "directory"},
		},
	}

	errors := config.Validate()
	if len(errors) < 2 {
		t.Errorf("Validate() got %d errors, want at least 2 (project.name, project.type)", len(errors))
	}

	// Check that project.name and project.type errors are present
	var hasNameErr, hasTypeErr bool
	for _, e := range errors {
		if e.Field == "project.name" {
			hasNameErr = true
		}
		if e.Field == "project.type" {
			hasTypeErr = true
		}
	}
	if !hasNameErr {
		t.Error("expected error for project.name")
	}
	if !hasTypeErr {
		t.Error("expected error for project.type")
	}
}

// TestConfigValidation_MissingRepos tests that an empty repos section is handled
func TestConfigValidation_MissingRepos(t *testing.T) {
	config := Config{
		Project: ProjectConfig{Name: "test", Type: "monorepo"},
		Git:     GitConfig{IntegrationBranch: "develop"},
		Repos:   nil, // empty repos
	}

	// Config with no repos should still pass validation
	// (repos being empty is valid - just means no repo-specific validation)
	errors := config.Validate()
	if len(errors) != 0 {
		t.Errorf("Validate() got %d errors, want 0 for config with no repos", len(errors))
		for _, e := range errors {
			t.Logf("  error: %s", e.Error())
		}
	}
}

// TestConfigValidation_InvalidRepoType tests that invalid repo type fails validation
func TestConfigValidation_InvalidRepoType(t *testing.T) {
	tests := []struct {
		name     string
		repoType string
		wantErr  bool
	}{
		{"valid root", "root", false},
		{"valid directory", "directory", false},
		{"valid submodule", "submodule", false},
		{"invalid type", "invalid_type", true},
		{"empty type", "", false}, // empty is allowed (not validated)
		{"typo in type", "directry", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config := Config{
				Project: ProjectConfig{Name: "test", Type: "monorepo"},
				Git:     GitConfig{IntegrationBranch: "develop"},
				Repos: []RepoConfig{
					{Name: "backend", Path: "backend/", Type: tt.repoType},
				},
			}

			errors := config.Validate()
			hasRepoTypeErr := false
			for _, e := range errors {
				if strings.Contains(e.Field, "repos[0].type") {
					hasRepoTypeErr = true
					break
				}
			}

			if tt.wantErr && !hasRepoTypeErr {
				t.Errorf("expected repo type validation error for type %q", tt.repoType)
			}
			if !tt.wantErr && hasRepoTypeErr {
				t.Errorf("unexpected repo type validation error for type %q", tt.repoType)
			}
		})
	}
}

// TestConfigValidation_ValidConfig tests that a complete valid config passes validation
func TestConfigValidation_ValidConfig(t *testing.T) {
	config := Config{
		Project: ProjectConfig{Name: "test-project", Type: "monorepo"},
		Git: GitConfig{
			IntegrationBranch: "develop",
			ReleaseBranch:     "main",
		},
		Repos: []RepoConfig{
			{
				Name:     "backend",
				Path:     "backend/",
				Type:     "directory",
				Language: "go",
				Verify: VerifyConfig{
					Build: "go build ./...",
					Test:  "go test ./...",
				},
			},
			{
				Name:     "frontend",
				Path:     "frontend/",
				Type:     "directory",
				Language: "typescript",
				Verify: VerifyConfig{
					Build: "npm run build",
					Test:  "npm test",
				},
			},
		},
		Rules: RulesConfig{
			Kit:    []string{"git-workflow"},
			Custom: []string{},
		},
	}

	errors := config.Validate()
	if len(errors) != 0 {
		t.Errorf("Validate() got %d errors, want 0 for valid config", len(errors))
		for _, e := range errors {
			t.Logf("  error: %s", e.Error())
		}
	}
}

// TestConfigValidation_RootTypePath tests that root type validation works correctly
func TestConfigValidation_RootTypePath(t *testing.T) {
	// Note: Current implementation doesn't validate root type path constraint
	// This test documents current behavior and can be updated if path validation is added
	config := Config{
		Project: ProjectConfig{Name: "test", Type: "single-repo"},
		Git:     GitConfig{IntegrationBranch: "develop"},
		Repos: []RepoConfig{
			{Name: "root", Path: "./", Type: "root"},
		},
	}

	errors := config.Validate()
	if len(errors) != 0 {
		t.Errorf("Validate() got %d errors, want 0 for valid root config", len(errors))
	}
}

// TestLoadConfig_YAMLSyntaxVariants tests various YAML syntax issues
func TestLoadConfig_YAMLSyntaxVariants(t *testing.T) {
	tests := []struct {
		name    string
		yaml    string
		wantErr bool
	}{
		{
			name: "valid minimal",
			yaml: `
project:
  name: test
  type: single-repo
git:
  integration_branch: develop
repos:
  - name: root
    path: ./
    type: root
`,
			wantErr: false,
		},
		{
			name: "unclosed bracket in value",
			yaml: `
project:
  name: "test [unclosed"
git:
  integration_branch: develop
`,
			// Unquoted brackets are parsed as strings, quoted brackets are fine
			wantErr: false,
		},
		{
			name: "invalid indentation",
			yaml: `
project:
name: test
  type: monorepo
`,
			wantErr: true,
		},
		{
			name: "duplicate key",
			yaml: `
project:
  name: test
  name: duplicate
  type: monorepo
`,
			// Go YAML library treats duplicate keys as an error
			wantErr: true,
		},
		{
			name: "tabs in indentation",
			yaml: "project:\n\tname: test\n",
			// Go YAML library doesn't allow tabs for indentation
			wantErr: true,
		},
		{
			name:    "completely malformed",
			yaml:    `:::invalid:::yaml`,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			configPath := filepath.Join(tmpDir, "workflow.yaml")
			if err := os.WriteFile(configPath, []byte(tt.yaml), 0644); err != nil {
				t.Fatalf("failed to write config: %v", err)
			}

			_, err := loadConfig(configPath)
			if tt.wantErr && err == nil {
				t.Error("loadConfig() expected error")
			}
			if !tt.wantErr && err != nil {
				t.Errorf("loadConfig() unexpected error: %v", err)
			}
		})
	}
}

// TestConfigValidation_MultipleErrors tests that multiple validation errors are reported
func TestConfigValidation_MultipleErrors(t *testing.T) {
	config := Config{
		Project: ProjectConfig{Name: "", Type: "invalid-type"},
		Git:     GitConfig{IntegrationBranch: ""},
		Repos: []RepoConfig{
			{Name: "", Path: "", Type: "invalid"},
		},
	}

	errors := config.Validate()
	// Should have at least:
	// - project.name missing
	// - project.type invalid
	// - git.integration_branch missing
	// - repos[0].name missing
	// - repos[0].path missing
	// - repos[0].type invalid
	if len(errors) < 5 {
		t.Errorf("Validate() got %d errors, want at least 5", len(errors))
		for _, e := range errors {
			t.Logf("  error: %s", e.Error())
		}
	}
}

// =============================================================================
// Path Traversal Prevention Tests (migrated from test_config_validation_extended.py)
// Property 15: Path Traversal Prevention
// =============================================================================

func TestValidateRepoPath_RejectDoubleDotPath(t *testing.T) {
	// Test paths with .. are rejected (Req 22.1)
	isValid, err := ValidateRepoPath("directory", "../outside")

	if isValid {
		t.Fatal("ValidateRepoPath should reject path with ..")
	}
	if !strings.Contains(err, "Path traversal") {
		t.Errorf("Error should mention path traversal, got: %s", err)
	}
}

func TestValidateRepoPath_RejectEmbeddedDoubleDot(t *testing.T) {
	// Test paths with embedded .. are rejected (Req 22.2)
	isValid, err := ValidateRepoPath("directory", "backend/../../../etc")

	if isValid {
		t.Fatal("ValidateRepoPath should reject path with embedded ..")
	}
	if !strings.Contains(err, "Path traversal") {
		t.Errorf("Error should mention path traversal, got: %s", err)
	}
}

func TestValidateRepoPath_AcceptValidPath(t *testing.T) {
	// Test valid paths are accepted
	isValid, err := ValidateRepoPath("directory", "backend/internal")

	if !isValid {
		t.Fatalf("ValidateRepoPath should accept valid path, got error: %s", err)
	}
	if err != "" {
		t.Errorf("Error should be empty for valid path, got: %s", err)
	}
}

func TestValidateRepoPath_RootTypeRequiresDotPath(t *testing.T) {
	// Test root type requires ./ or . path (Req 9.3)
	isValid, err := ValidateRepoPath("root", "backend")

	if isValid {
		t.Fatal("ValidateRepoPath should reject non-dot path for root type")
	}
	if !strings.Contains(err, "Root type path must be") {
		t.Errorf("Error should mention root type path requirement, got: %s", err)
	}
}

func TestValidateRepoPath_RootTypeAcceptsDot(t *testing.T) {
	// Test root type accepts . path
	isValid, err := ValidateRepoPath("root", ".")

	if !isValid {
		t.Fatalf("ValidateRepoPath should accept '.' for root type, got error: %s", err)
	}
}

func TestValidateRepoPath_RootTypeAcceptsDotSlash(t *testing.T) {
	// Test root type accepts ./ path
	isValid, err := ValidateRepoPath("root", "./")

	if !isValid {
		t.Fatalf("ValidateRepoPath should accept './' for root type, got error: %s", err)
	}
}

// =============================================================================
// Submodule Config Validation Tests (migrated from test_config_validation_extended.py)
// Property 7: Config Validation Completeness
// =============================================================================

func TestValidateSubmoduleConfig_MissingGitmodules(t *testing.T) {
	// Test missing .gitmodules is detected (Req 1.5)
	isValid, errors := ValidateSubmoduleConfig("backend", "", true)

	if isValid {
		t.Fatal("ValidateSubmoduleConfig should reject missing .gitmodules")
	}

	hasMissingError := false
	for _, e := range errors {
		if strings.Contains(e, "Missing .gitmodules") {
			hasMissingError = true
			break
		}
	}
	if !hasMissingError {
		t.Errorf("Errors should mention missing .gitmodules, got: %v", errors)
	}
}

func TestValidateSubmoduleConfig_PathNotInGitmodules(t *testing.T) {
	// Test path not in .gitmodules is detected (Req 9.1)
	gitmodules := `[submodule "frontend"]
    path = frontend
    url = https://github.com/test/frontend.git
`
	isValid, errors := ValidateSubmoduleConfig("backend", gitmodules, true)

	if isValid {
		t.Fatal("ValidateSubmoduleConfig should reject path not in .gitmodules")
	}

	hasNotFoundError := false
	for _, e := range errors {
		if strings.Contains(e, "not found in .gitmodules") {
			hasNotFoundError = true
			break
		}
	}
	if !hasNotFoundError {
		t.Errorf("Errors should mention path not found, got: %v", errors)
	}
}

func TestValidateSubmoduleConfig_MissingGitDirectory(t *testing.T) {
	// Test missing .git is detected (Req 9.2)
	gitmodules := `[submodule "backend"]
    path = backend
    url = https://github.com/test/backend.git
`
	isValid, errors := ValidateSubmoduleConfig("backend", gitmodules, false)

	if isValid {
		t.Fatal("ValidateSubmoduleConfig should reject missing .git")
	}

	hasNoGitError := false
	for _, e := range errors {
		if strings.Contains(e, "no .git") {
			hasNoGitError = true
			break
		}
	}
	if !hasNoGitError {
		t.Errorf("Errors should mention no .git, got: %v", errors)
	}
}

func TestValidateSubmoduleConfig_ValidConfig(t *testing.T) {
	// Test valid submodule config passes
	gitmodules := `[submodule "backend"]
    path = backend
    url = https://github.com/test/backend.git
`
	isValid, errors := ValidateSubmoduleConfig("backend", gitmodules, true)

	if !isValid {
		t.Fatalf("ValidateSubmoduleConfig should accept valid config, got errors: %v", errors)
	}
	if len(errors) != 0 {
		t.Errorf("Errors should be empty for valid config, got: %v", errors)
	}
}

// =============================================================================
// Directory Git File Warning Tests
// =============================================================================

func TestCheckDirectoryHasGitFile_WithGitFile(t *testing.T) {
	// Test warning when directory has .git file (Req 9.4)
	hasWarning, warning := CheckDirectoryHasGitFile("backend", true)

	if !hasWarning {
		t.Fatal("CheckDirectoryHasGitFile should return warning when has .git file")
	}
	if !strings.Contains(warning, "WARNING") {
		t.Errorf("Warning should contain 'WARNING', got: %s", warning)
	}
	if !strings.Contains(warning, "might be a submodule") {
		t.Errorf("Warning should mention 'might be a submodule', got: %s", warning)
	}
}

func TestCheckDirectoryHasGitFile_WithoutGitFile(t *testing.T) {
	// Test no warning when directory has no .git file
	hasWarning, warning := CheckDirectoryHasGitFile("backend", false)

	if hasWarning {
		t.Fatal("CheckDirectoryHasGitFile should not return warning when no .git file")
	}
	if warning != "" {
		t.Errorf("Warning should be empty, got: %s", warning)
	}
}

// =============================================================================
// Submodule Remote Validation Tests (migrated from test_config_validation_extended.py)
// Property 18: Submodule Remote Validation
// =============================================================================

func TestValidateSubmoduleRemote_MatchingURLs(t *testing.T) {
	// Test matching URLs pass validation (Req 26.1)
	isValid, err := ValidateSubmoduleRemote(
		"backend",
		"https://github.com/test/backend.git",
		"https://github.com/test/backend.git",
	)

	if !isValid {
		t.Fatalf("ValidateSubmoduleRemote should accept matching URLs, got error: %s", err)
	}
	if err != "" {
		t.Errorf("Error should be empty for matching URLs, got: %s", err)
	}
}

func TestValidateSubmoduleRemote_MatchingURLsWithoutGitSuffix(t *testing.T) {
	// Test URLs match even without .git suffix
	isValid, err := ValidateSubmoduleRemote(
		"backend",
		"https://github.com/test/backend.git",
		"https://github.com/test/backend",
	)

	if !isValid {
		t.Fatalf("ValidateSubmoduleRemote should accept URLs with/without .git suffix, got error: %s", err)
	}
}

func TestValidateSubmoduleRemote_MismatchedURLs(t *testing.T) {
	// Test mismatched URLs fail validation (Req 26.2)
	isValid, err := ValidateSubmoduleRemote(
		"backend",
		"https://github.com/test/backend.git",
		"https://github.com/other/backend.git",
	)

	if isValid {
		t.Fatal("ValidateSubmoduleRemote should reject mismatched URLs")
	}
	if !strings.Contains(err, "mismatch") {
		t.Errorf("Error should mention mismatch, got: %s", err)
	}
}

func TestValidateSubmoduleRemote_MissingGitmodulesURL(t *testing.T) {
	// Test missing .gitmodules URL fails (Req 26.3)
	isValid, err := ValidateSubmoduleRemote(
		"backend",
		"",
		"https://github.com/test/backend.git",
	)

	if isValid {
		t.Fatal("ValidateSubmoduleRemote should reject missing .gitmodules URL")
	}
	if !strings.Contains(err, "No URL found in .gitmodules") {
		t.Errorf("Error should mention no URL in .gitmodules, got: %s", err)
	}
}

func TestValidateSubmoduleRemote_MissingActualRemote(t *testing.T) {
	// Test missing actual remote fails (Req 26.4)
	isValid, err := ValidateSubmoduleRemote(
		"backend",
		"https://github.com/test/backend.git",
		"",
	)

	if isValid {
		t.Fatal("ValidateSubmoduleRemote should reject missing actual remote")
	}
	if !strings.Contains(err, "No remote URL configured") {
		t.Errorf("Error should mention no remote URL configured, got: %s", err)
	}
}

// =============================================================================
// Custom Agents Validation Tests
// =============================================================================

// =============================================================================
// InstallAgentsDir Tests
// =============================================================================

// =============================================================================
// ValidateCustomRules Tests
// =============================================================================

func TestValidateCustomRules_FileNotFound(t *testing.T) {
	tmpDir := t.TempDir()

	rules := RulesConfig{
		Custom: []string{"nonexistent-rule"},
	}

	warnings := validateCustomRules(tmpDir, rules)
	if len(warnings) == 0 {
		t.Error("expected warning for missing rule file")
	}
	hasNotFound := false
	for _, w := range warnings {
		if strings.Contains(w, "not found") {
			hasNotFound = true
		}
	}
	if !hasNotFound {
		t.Errorf("expected 'not found' warning, got: %v", warnings)
	}
}

// A rule file holds rules. It is not asked for a `Role:` and a `Goal:` line,
// as the rule examples of earlier kits had: a file of requirements and checks
// has neither. An empty file is still worth a word.
func TestValidateCustomRules_AsksForNoRoleOrGoal(t *testing.T) {
	tmpDir := t.TempDir()
	rulesDir := layout.Rules(tmpDir)
	if err := os.MkdirAll(rulesDir, 0755); err != nil {
		t.Fatalf("mkdir error: %v", err)
	}
	if err := os.WriteFile(filepath.Join(rulesDir, "backend.md"), []byte("# Backend Rules\n\n- Errors are handled or returned.\n"), 0644); err != nil {
		t.Fatalf("write error: %v", err)
	}
	if err := os.WriteFile(filepath.Join(rulesDir, "empty.md"), []byte(" \n\n"), 0644); err != nil {
		t.Fatalf("write error: %v", err)
	}

	if warnings := validateCustomRules(tmpDir, RulesConfig{Custom: []string{"backend"}}); len(warnings) != 0 {
		t.Errorf("a rule file of plain rules: %v, want no warning", warnings)
	}
	warnings := validateCustomRules(tmpDir, RulesConfig{Custom: []string{"empty"}})
	if len(warnings) != 1 || !strings.Contains(warnings[0], "'empty' is empty") {
		t.Errorf("an empty rule file: %v, want one warning that says so", warnings)
	}
}

func TestValidateCustomRules_Valid(t *testing.T) {
	tmpDir := t.TempDir()
	rulesDir := layout.Rules(tmpDir)
	if err := os.MkdirAll(rulesDir, 0755); err != nil {
		t.Fatalf("mkdir error: %v", err)
	}

	rulePath := filepath.Join(rulesDir, "good-rule.md")
	content := "# Good Rule\n\nRole: Senior Engineer\nGoal: Write good code\n"
	if err := os.WriteFile(rulePath, []byte(content), 0644); err != nil {
		t.Fatalf("write error: %v", err)
	}

	rules := RulesConfig{
		Custom: []string{"good-rule"},
	}

	warnings := validateCustomRules(tmpDir, rules)
	if len(warnings) != 0 {
		t.Errorf("expected no warnings for valid rule, got: %v", warnings)
	}
}

// =============================================================================
// LoadConfig Agents Default Tests
// =============================================================================

// =============================================================================
// Path Validation by Repo Type (Table-Driven Tests)
// =============================================================================

func TestValidateRepoPath_AllRepoTypes(t *testing.T) {
	tests := []struct {
		name        string
		repoType    string
		repoPath    string
		expectValid bool
	}{
		{"root with ./", "root", "./", true},
		{"root with .", "root", ".", true},
		{"root with backend", "root", "backend", false},
		{"directory with backend", "directory", "backend", true},
		{"directory with nested path", "directory", "libs/shared", true},
		{"directory with path traversal", "directory", "../outside", false},
		{"submodule with backend", "submodule", "backend", true},
		{"submodule with nested path", "submodule", "libs/shared", true},
		{"submodule with path traversal", "submodule", "../outside", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			isValid, _ := ValidateRepoPath(tt.repoType, tt.repoPath)
			if isValid != tt.expectValid {
				t.Errorf("ValidateRepoPath(%q, %q) = %v, want %v",
					tt.repoType, tt.repoPath, isValid, tt.expectValid)
			}
		})
	}
}

// The subagents earlier awkit wrote for agents.custom go: the Principal's
// session started them, and nothing awkit runs now does. A subagent the
// project put there itself stays, and so does a file that is no subagent:
// the agents directory is Claude Code's before it is AWK's. A project with no
// agents directory is not given one.
func TestRemoveGeneratedAgents(t *testing.T) {
	agentsDir := filepath.Join(t.TempDir(), "agents")
	if err := removeGeneratedAgents(agentsDir, progress{quiet: true}); err != nil {
		t.Fatalf("no agents directory: %v", err)
	}
	if _, err := os.Stat(agentsDir); !os.IsNotExist(err) {
		t.Fatalf("an agents directory was made (err %v)", err)
	}

	files := map[string]string{
		"sec-check.md": "---\nname: sec-check\ndescription: Security\ntools: Read\nmodel: haiku\n---\n\n" + GeneratedAgentMark + "\n\nYou are the **sec-check** agent.\n",
		"designer.md":  "---\nname: designer\ndescription: The project's own\n---\n\nNot from the configuration.\n",
		"notes.txt":    "not a subagent, though it quotes " + GeneratedAgentMark + "\n",
	}
	if err := os.MkdirAll(agentsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(agentsDir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := removeGeneratedAgents(agentsDir, progress{quiet: true}); err != nil {
		t.Fatalf("removeGeneratedAgents: %v", err)
	}
	if _, err := os.Stat(filepath.Join(agentsDir, "sec-check.md")); !os.IsNotExist(err) {
		t.Errorf("the subagent awkit wrote is still there (err %v)", err)
	}
	for _, kept := range []string{"designer.md", "notes.txt"} {
		if content, err := os.ReadFile(filepath.Join(agentsDir, kept)); err != nil || string(content) != files[kept] {
			t.Errorf("%s was changed or removed (err %v):\n%s", kept, err, content)
		}
	}
}

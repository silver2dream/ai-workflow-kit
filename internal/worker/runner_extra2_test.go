package worker

import (
	"strings"
	"testing"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/ghutil"
)

// ---------------------------------------------------------------------------
// resolveRepoConfig
// ---------------------------------------------------------------------------

func TestResolveRepoConfig2_NilConfig(t *testing.T) {
	repoType, repoPath := resolveRepoConfig(nil, "backend")
	if repoType != "directory" {
		t.Errorf("repoType = %q, want directory", repoType)
	}
	if repoPath != "./" {
		t.Errorf("repoPath = %q, want ./", repoPath)
	}
}

func TestResolveRepoConfig2_NotFound(t *testing.T) {
	cfg := &workflowConfig{
		Repos: []workflowRepo{
			{Name: "backend", Type: "root", Path: "backend/"},
		},
	}
	repoType, repoPath := resolveRepoConfig(cfg, "notexist")
	if repoType != "directory" {
		t.Errorf("repoType = %q, want directory", repoType)
	}
	if repoPath != "./" {
		t.Errorf("repoPath = %q, want ./", repoPath)
	}
}

func TestResolveRepoConfig_Found(t *testing.T) {
	cfg := &workflowConfig{
		Repos: []workflowRepo{
			{Name: "backend", Type: "submodule", Path: "backend/"},
		},
	}
	repoType, repoPath := resolveRepoConfig(cfg, "backend")
	if repoType != "submodule" {
		t.Errorf("repoType = %q, want submodule", repoType)
	}
	if repoPath != "backend/" {
		t.Errorf("repoPath = %q, want backend/", repoPath)
	}
}

func TestResolveRepoConfig_DefaultsApplied(t *testing.T) {
	// Repo exists but type and path are empty — defaults should apply
	cfg := &workflowConfig{
		Repos: []workflowRepo{
			{Name: "api", Type: "", Path: ""},
		},
	}
	repoType, repoPath := resolveRepoConfig(cfg, "api")
	if repoType != "directory" {
		t.Errorf("repoType = %q, want directory", repoType)
	}
	if repoPath != "./" {
		t.Errorf("repoPath = %q, want ./", repoPath)
	}
}

// ---------------------------------------------------------------------------
// getConfigVerifyCommands
// ---------------------------------------------------------------------------

func TestGetConfigVerifyCommands_NilConfig(t *testing.T) {
	cmds := getConfigVerifyCommands(nil, "backend")
	if cmds != nil {
		t.Errorf("expected nil for nil config, got %v", cmds)
	}
}

func TestGetConfigVerifyCommands_RepoNotFound(t *testing.T) {
	cfg := &workflowConfig{
		Repos: []workflowRepo{{Name: "backend", Verify: workflowRepoVerify{Build: "go build ./..."}}},
	}
	cmds := getConfigVerifyCommands(cfg, "frontend")
	if len(cmds) != 0 {
		t.Errorf("expected 0 commands for missing repo, got %v", cmds)
	}
}

func TestGetConfigVerifyCommands_BothCommands(t *testing.T) {
	cfg := &workflowConfig{
		Repos: []workflowRepo{
			{
				Name: "backend",
				Verify: workflowRepoVerify{
					Build: "go build ./...",
					Test:  "go test ./...",
				},
			},
		},
	}
	cmds := getConfigVerifyCommands(cfg, "backend")
	if len(cmds) != 2 {
		t.Fatalf("expected 2 commands, got %v", cmds)
	}
	if cmds[0] != "go build ./..." {
		t.Errorf("cmds[0] = %q, want go build ./...", cmds[0])
	}
	if cmds[1] != "go test ./..." {
		t.Errorf("cmds[1] = %q, want go test ./...", cmds[1])
	}
}

func TestGetConfigVerifyCommands_OnlyBuild(t *testing.T) {
	cfg := &workflowConfig{
		Repos: []workflowRepo{
			{Name: "api", Verify: workflowRepoVerify{Build: "make build"}},
		},
	}
	cmds := getConfigVerifyCommands(cfg, "api")
	if len(cmds) != 1 || cmds[0] != "make build" {
		t.Errorf("expected [make build], got %v", cmds)
	}
}

// ---------------------------------------------------------------------------
// inferSetupCommand
// ---------------------------------------------------------------------------

func TestInferSetupCommand_NodeDefault(t *testing.T) {
	cmd := inferSetupCommand("node", "")
	if !strings.Contains(cmd, "npm") {
		t.Errorf("node with no pm = %q, want npm", cmd)
	}
}

func TestInferSetupCommand_NodeYarn(t *testing.T) {
	cmd := inferSetupCommand("node", "yarn")
	if !strings.Contains(cmd, "yarn") {
		t.Errorf("node + yarn = %q, want yarn", cmd)
	}
}

func TestInferSetupCommand_NodePnpm(t *testing.T) {
	cmd := inferSetupCommand("node", "pnpm")
	if !strings.Contains(cmd, "pnpm") {
		t.Errorf("node + pnpm = %q, want pnpm", cmd)
	}
}

func TestInferSetupCommand_TypeScript(t *testing.T) {
	cmd := inferSetupCommand("typescript", "")
	if !strings.Contains(cmd, "npm") {
		t.Errorf("typescript = %q, want npm", cmd)
	}
}

func TestInferSetupCommand_React(t *testing.T) {
	cmd := inferSetupCommand("react", "")
	if !strings.Contains(cmd, "npm") {
		t.Errorf("react = %q, want npm", cmd)
	}
}

func TestInferSetupCommand_Python(t *testing.T) {
	cmd := inferSetupCommand("python", "")
	if !strings.Contains(cmd, "pip") {
		t.Errorf("python = %q, want pip", cmd)
	}
}

func TestInferSetupCommand_Django(t *testing.T) {
	cmd := inferSetupCommand("django", "")
	if !strings.Contains(cmd, "pip") {
		t.Errorf("django = %q, want pip", cmd)
	}
}

func TestInferSetupCommand_DotNet(t *testing.T) {
	cmd := inferSetupCommand("dotnet", "")
	if cmd != "dotnet restore" {
		t.Errorf("dotnet = %q, want 'dotnet restore'", cmd)
	}
}

func TestInferSetupCommand_CSharp(t *testing.T) {
	cmd := inferSetupCommand("csharp", "")
	if cmd != "dotnet restore" {
		t.Errorf("csharp = %q, want 'dotnet restore'", cmd)
	}
}

func TestInferSetupCommand_Go(t *testing.T) {
	cmd := inferSetupCommand("go", "")
	if cmd != "" {
		t.Errorf("go = %q, want empty (no setup needed)", cmd)
	}
}

func TestInferSetupCommand_Rust(t *testing.T) {
	cmd := inferSetupCommand("rust", "")
	if cmd != "" {
		t.Errorf("rust = %q, want empty (no setup needed)", cmd)
	}
}

func TestInferSetupCommand_Generic(t *testing.T) {
	cmd := inferSetupCommand("generic", "")
	if cmd != "" {
		t.Errorf("generic = %q, want empty", cmd)
	}
}

func TestInferSetupCommand_Unknown(t *testing.T) {
	cmd := inferSetupCommand("cobol", "")
	if cmd != "" {
		t.Errorf("unknown language = %q, want empty", cmd)
	}
}

func TestInferSetupCommand_CaseInsensitive(t *testing.T) {
	cmd := inferSetupCommand("Python", "")
	if !strings.Contains(cmd, "pip") {
		t.Errorf("Python (caps) = %q, want pip", cmd)
	}
}

// ---------------------------------------------------------------------------
// getSetupCommand
// ---------------------------------------------------------------------------

func TestGetSetupCommand_NilConfig(t *testing.T) {
	cmd := getSetupCommand(nil, "api")
	if cmd != "" {
		t.Errorf("nil config = %q, want empty", cmd)
	}
}

func TestGetSetupCommand_RepoNotFound(t *testing.T) {
	cfg := &workflowConfig{
		Repos: []workflowRepo{{Name: "backend", Language: "go"}},
	}
	cmd := getSetupCommand(cfg, "notexist")
	if cmd != "" {
		t.Errorf("missing repo = %q, want empty", cmd)
	}
}

func TestGetSetupCommand_ExplicitSetup(t *testing.T) {
	cfg := &workflowConfig{
		Repos: []workflowRepo{
			{Name: "backend", Verify: workflowRepoVerify{Setup: "make deps"}},
		},
	}
	cmd := getSetupCommand(cfg, "backend")
	if cmd != "make deps" {
		t.Errorf("explicit setup = %q, want 'make deps'", cmd)
	}
}

func TestGetSetupCommand_InferredFromLanguage(t *testing.T) {
	cfg := &workflowConfig{
		Repos: []workflowRepo{
			{Name: "web", Language: "react"},
		},
	}
	cmd := getSetupCommand(cfg, "web")
	if !strings.Contains(cmd, "npm") {
		t.Errorf("inferred from react language = %q, want npm", cmd)
	}
}

// ---------------------------------------------------------------------------
// extractTitleLine
// ---------------------------------------------------------------------------

func TestExtractTitleLine_Simple(t *testing.T) {
	content := "# My Title\nBody here"
	got := extractTitleLine(content)
	if got != "My Title" {
		t.Errorf("extractTitleLine = %q, want 'My Title'", got)
	}
}

func TestExtractTitleLine_NoTitle(t *testing.T) {
	content := "Just a body\nNo heading here"
	got := extractTitleLine(content)
	if got != "" {
		t.Errorf("extractTitleLine with no heading = %q, want empty", got)
	}
}

func TestExtractTitleLine_EmptyTitle(t *testing.T) {
	content := "# \nBody"
	got := extractTitleLine(content)
	if got != "" {
		t.Errorf("extractTitleLine with empty heading = %q, want empty", got)
	}
}

func TestExtractTitleLine_MultipleHeadings(t *testing.T) {
	content := "# First\n# Second\n"
	got := extractTitleLine(content)
	if got != "First" {
		t.Errorf("extractTitleLine with multiple headings = %q, want 'First'", got)
	}
}

func TestExtractTitleLine_CarriageReturn(t *testing.T) {
	content := "# Title\r\nBody"
	got := extractTitleLine(content)
	if got != "Title" {
		t.Errorf("extractTitleLine with CRLF = %q, want 'Title'", got)
	}
}

// ---------------------------------------------------------------------------
// buildWorkDirInstruction
// ---------------------------------------------------------------------------

func TestBuildWorkDirInstruction_Directory(t *testing.T) {
	got := buildWorkDirInstruction("directory", "backend/", "/tmp/worktree", "backend")
	if !strings.Contains(got, "MONOREPO") {
		t.Errorf("directory type = %q, should contain MONOREPO", got)
	}
	if !strings.Contains(got, "/tmp/worktree") {
		t.Errorf("should contain workDir /tmp/worktree, got %q", got)
	}
}

func TestBuildWorkDirInstruction_Submodule(t *testing.T) {
	got := buildWorkDirInstruction("submodule", "backend/", "/tmp/worktree", "backend")
	if !strings.Contains(got, "SUBMODULE") {
		t.Errorf("submodule type = %q, should contain SUBMODULE", got)
	}
}

func TestBuildWorkDirInstruction_Root(t *testing.T) {
	// root type returns empty string
	got := buildWorkDirInstruction("root", "./", "/tmp/worktree", "root")
	if got != "" {
		t.Errorf("root type = %q, want empty", got)
	}
}

func TestBuildWorkDirInstruction_PathTraversal(t *testing.T) {
	// Path traversal should fall back to repoName
	got := buildWorkDirInstruction("directory", "../../etc", "/tmp/worktree", "backend")
	if strings.Contains(got, "../../") {
		t.Errorf("path traversal not sanitized, got %q", got)
	}
}

// ---------------------------------------------------------------------------
// buildRetryConfig
// ---------------------------------------------------------------------------

func TestBuildRetryConfig_Defaults(t *testing.T) {
	cfg := buildRetryConfig(workflowTimeouts{})
	def := ghutil.DefaultRetryConfig()
	if cfg.MaxAttempts != def.MaxAttempts {
		t.Errorf("MaxAttempts = %d, want %d (default)", cfg.MaxAttempts, def.MaxAttempts)
	}
}

func TestBuildRetryConfig_CustomRetryCount(t *testing.T) {
	cfg := buildRetryConfig(workflowTimeouts{GHRetryCount: 7})
	if cfg.MaxAttempts != 7 {
		t.Errorf("MaxAttempts = %d, want 7", cfg.MaxAttempts)
	}
}

func TestBuildRetryConfig_CustomBaseDelay(t *testing.T) {
	cfg := buildRetryConfig(workflowTimeouts{GHRetryBaseDelay: 5})
	want := 5 * time.Second
	if cfg.BaseDelay != want {
		t.Errorf("BaseDelay = %v, want %v", cfg.BaseDelay, want)
	}
}

func TestBuildRetryConfig_ZeroValuesUseDefaults(t *testing.T) {
	cfg := buildRetryConfig(workflowTimeouts{GHRetryCount: 0, GHRetryBaseDelay: 0})
	def := ghutil.DefaultRetryConfig()
	if cfg.MaxAttempts != def.MaxAttempts {
		t.Errorf("zero GHRetryCount should use default MaxAttempts, got %d", cfg.MaxAttempts)
	}
	if cfg.BaseDelay != def.BaseDelay {
		t.Errorf("zero GHRetryBaseDelay should use default BaseDelay, got %v", cfg.BaseDelay)
	}
}

// ---------------------------------------------------------------------------
// IssueResult / LoadResult / WriteResultAtomic
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// ExecutionTrace.GetStartedAtTime
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// ReadFailCount / ResetFailCount
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// ReadConsecutiveFailures / ResetConsecutiveFailures
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// LoadTrace
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// workerLogger
// ---------------------------------------------------------------------------

// A Godot project in this kit is a Godot .NET project, whatever name the
// config gives the language.
func TestInferSetupCommand_EveryDotnetLanguageName(t *testing.T) {
	for _, language := range []string{"C#", "cs", "godot", " CSharp "} {
		if cmd := inferSetupCommand(language, ""); cmd != "dotnet restore" {
			t.Errorf("language %q = %q, want 'dotnet restore'", language, cmd)
		}
	}
	// A language the kit does not know says what it needs in verify.setup.
	for _, language := range []string{"generic", "gdscript", "rust", ""} {
		if cmd := inferSetupCommand(language, ""); cmd != "" {
			t.Errorf("language %q = %q, want no inferred setup", language, cmd)
		}
	}
}

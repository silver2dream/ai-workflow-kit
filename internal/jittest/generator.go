package jittest

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/silver2dream/ai-workflow-kit/internal/claudecli"
	"github.com/silver2dream/ai-workflow-kit/internal/confined"
)

// GenerateInput provides everything needed for LLM-based test generation.
type GenerateInput struct {
	Diff        string            // unified diff content
	SourceFiles map[string]string // filepath → content (diff-referenced source files, no tests)
	Language    string            // "go", "typescript", "python", etc.
	MaxTests    int               // max number of tests to generate
	Model       string            // LLM model ID
	WorkDir     string            // worktree root
	// TestProjects are the directories a generated file may go into, for a
	// toolchain whose tests compile only inside a test project (.NET).
	TestProjects []string
}

// getDiffFunc is a function variable for getting PR diffs. Replaceable in tests.
var getDiffFunc = GetDiff

// claudeRunner is a function variable for invoking the Claude CLI.
// Replaced in tests to avoid real LLM calls.
var claudeRunner = runClaude

// GenerateTests invokes the Claude CLI to generate JiT tests from a PR diff.
// It writes a prompt to a temp file, passes it via stdin to `claude --print`,
// then parses the output into []GeneratedTest.
func GenerateTests(ctx context.Context, input GenerateInput) ([]GeneratedTest, error) {
	if input.Diff == "" {
		return nil, fmt.Errorf("empty diff, nothing to generate tests for")
	}
	if !Supported(input.Language) {
		return nil, fmt.Errorf("JiT tests are not available for language %q", input.Language)
	}

	prompt := buildPrompt(input)

	output, err := claudeRunner(ctx, prompt, input.Model, input.WorkDir)
	if err != nil {
		return nil, fmt.Errorf("claude CLI failed: %w", err)
	}

	tests := parseGeneratedTests(output)
	if len(tests) == 0 {
		return nil, fmt.Errorf("no tests parsed from LLM output")
	}

	return tests, nil
}

// DiffBase names what a pull request's changes are compared with: the branch
// it goes to as the remote has it, or the local branch of that name when
// there is no such remote branch in this repository.
func DiffBase(ctx context.Context, workDir, branch string) string {
	remote := "origin/" + branch
	cmd := exec.CommandContext(ctx, "git", "rev-parse", "--verify", "--quiet", remote+"^{commit}")
	cmd.Dir = workDir
	if err := cmd.Run(); err == nil {
		return remote
	}
	return branch
}

// GetDiff runs git diff to obtain the unified diff between base and head branches.
func GetDiff(ctx context.Context, workDir, baseBranch, headBranch string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", "diff", baseBranch+"..."+headBranch)
	cmd.Dir = workDir
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git diff failed: %w", err)
	}
	return string(out), nil
}

// ReadSourceFiles reads the content of diff-referenced source files from the worktree.
// Test files (*_test.go, *.test.ts, etc.) are excluded to maintain independence.
func ReadSourceFiles(workDir string, diffContent string) map[string]string {
	files := parseDiffFiles(diffContent)
	sources := make(map[string]string, len(files))

	for _, f := range files {
		// Under the worktree: a changed file that is a link out of it is
		// not sent to the model as the project's source (3.3e).
		content, err := confined.ReadFile(workDir, filepath.FromSlash(f))
		if err != nil {
			continue // skip unreadable files
		}
		// Limit file size to avoid huge prompts (128KB per file)
		if len(content) > 128*1024 {
			content = content[:128*1024]
		}
		sources[f] = string(content)
	}

	return sources
}

// runClaude invokes `claude --print --model <model> --max-turns 1` with the prompt via stdin.
func runClaude(ctx context.Context, prompt, model, workDir string) (string, error) {
	if _, err := exec.LookPath("claude"); err != nil {
		return "", fmt.Errorf("claude CLI not found in PATH")
	}

	args := claudecli.OneShotArgs(model)

	cmd := exec.CommandContext(ctx, "claude", args...)
	cmd.Dir = workDir
	cmd.Stdin = strings.NewReader(prompt)

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return "", fmt.Errorf("claude CLI timed out")
		}
		return "", fmt.Errorf("claude exited with error: %w (stderr: %s)", err, stderr.String())
	}

	return stdout.String(), nil
}

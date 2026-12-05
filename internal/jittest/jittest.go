package jittest

import (
	"context"
	"fmt"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/analyzer"
	"github.com/silver2dream/ai-workflow-kit/internal/repo"
)

// Input provides all information needed to run JiT tests for a PR.
type Input struct {
	PRNumber    int
	IssueNumber int
	WorkDir     string // worktree path
	BaseBranch  string // e.g. "main" or "feat/example"
	HeadBranch  string // e.g. "feat/ai-issue-42"
	Language    string // e.g. "go", "typescript", "python"
	TestCommand string // e.g. "go test ./..."
}

// GeneratedTest represents a single test file produced by the LLM.
type GeneratedTest struct {
	Filename string // e.g. "config_jittest_test.go"
	Content  string // complete test file content
	Target   string // target function name being tested
	// Names are the tests in the file as the test runner names them, and
	// Checks what they verify: what the tester said of a file it wrote
	// (tester.go). The engine judges the file by its names.
	Names  []string `json:"names,omitempty"`
	Checks string   `json:"checks,omitempty"`
	// Suspects is, for a test the tester left failing, what it believes is
	// wrong with the change.
	Suspects string `json:"suspects,omitempty"`
}

// TestOutcome represents the result of executing a single generated test.
type TestOutcome struct {
	Test   GeneratedTest
	Passed bool
	Output string // stdout+stderr from test execution
	Error  string // error message if failed
	// State is how a test the tester wrote did (StatePassed and the
	// others); Why is the reviewer's reason for a test left out of the
	// count. Both are empty for the tests of the Principal's workflow.
	State string `json:"state,omitempty"`
	Why   string `json:"why,omitempty"`
	// Note is what the engine found of a file that the tester did not say,
	// or said and the run does not bear out; it changes no count.
	Note string `json:"note,omitempty"`
	// Unplaced marks a failure that is in no written file the engine can
	// tell: a test that failed with the written tests in the worktree and
	// not before. It has no file; its test is in Test.Names.
	Unplaced bool `json:"unplaced,omitempty"`
}

// Result holds the outcome of a complete JiTTest run.
type Result struct {
	Generated int           `json:"generated"`
	Passed    int           `json:"passed"`
	Failed    int           `json:"failed"`
	Skipped   int           `json:"skipped"`
	Tests     []TestOutcome `json:"tests,omitempty"`
	Error     string        `json:"error,omitempty"`
	Duration  time.Duration `json:"duration"`
	// Dismissed are the tests the reviewer left out of the count; Redone is
	// how often the reviewer sent this version's tests back to the tester;
	// Summary is what the tester said of its tests.
	Dismissed int    `json:"dismissed,omitempty"`
	Redone    int    `json:"redone,omitempty"`
	Summary   string `json:"summary,omitempty"`
	// Unplaced counts the failures that are in no written file the engine
	// can tell (TestOutcome.Unplaced). They count as failures, beside the
	// files: Generated, Passed, Failed and Skipped are of the files.
	Unplaced int `json:"unplaced,omitempty"`
}

// Failing says whether a written test failed and counts: in a file, or in
// none the engine can tell.
func (r *Result) Failing() bool { return r.Failed > 0 || r.Unplaced > 0 }

// TestsToGenerate is how many tests the Principal's one call of a model is
// asked for: the configuration's number, or five when it sets none. The
// engine's tester is given no number then (tester.go): it writes what the
// change needs.
func TestsToGenerate(max int) int {
	if max > 0 {
		return max
	}
	return 5
}

// Run executes the full JiTTest pipeline: generate → execute → cleanup → report.
// This is the top-level entry point called from the review pipeline.
// Returns a Result even on partial failure (e.g. LLM timeout returns skipped tests).
func Run(ctx context.Context, input Input, cfg analyzer.JiTTestConfig) (*Result, error) {
	if !cfg.IsEnabled() {
		return nil, fmt.Errorf("jittest is not enabled")
	}

	start := time.Now()

	// A language without test conventions of its own is skipped: tests written
	// to another language's conventions would only fail to build.
	if !Supported(input.Language) {
		return &Result{Error: fmt.Sprintf("JiT tests are not available for language %q", input.Language), Duration: time.Since(start)}, nil
	}

	// A .NET test compiles only inside a test project.
	var testProjects []string
	if repo.ToolchainOf(input.Language) == repo.ToolchainDotnet {
		testProjects = findDotnetTestProjects(input.WorkDir)
		if len(testProjects) == 0 {
			return &Result{Error: "no .NET test project to put JiT tests into", Duration: time.Since(start)}, nil
		}
	}

	// Step 1: Get diff
	diff, err := getDiffFunc(ctx, input.WorkDir, input.BaseBranch, input.HeadBranch)
	if err != nil {
		return &Result{Error: fmt.Sprintf("failed to get diff: %v", err), Duration: time.Since(start)}, nil
	}
	if diff == "" {
		return &Result{Error: "empty diff", Duration: time.Since(start)}, nil
	}

	// Step 2: Read source files referenced in diff
	sourceFiles := ReadSourceFiles(input.WorkDir, diff)

	// Step 3: Generate tests via LLM
	genInput := GenerateInput{
		Diff:         diff,
		SourceFiles:  sourceFiles,
		Language:     input.Language,
		MaxTests:     TestsToGenerate(cfg.MaxTests),
		Model:        cfg.Model,
		WorkDir:      input.WorkDir,
		TestProjects: testProjects,
	}

	tests, err := GenerateTests(ctx, genInput)
	if err != nil {
		return &Result{
			Error:    fmt.Sprintf("generation failed: %v", err),
			Duration: time.Since(start),
		}, nil
	}

	// Step 4: Execute tests in worktree (cleanup is handled by RunTests). A
	// file the model put outside the test projects is not written at all.
	runnable, misplaced := tests, []TestOutcome(nil)
	if len(testProjects) > 0 {
		runnable = nil
		for _, test := range tests {
			if inAnyDir(test.Filename, testProjects) {
				runnable = append(runnable, test)
				continue
			}
			misplaced = append(misplaced, TestOutcome{Test: test, Error: "not inside a test project"})
		}
	}
	result := RunTests(ctx, input.WorkDir, runnable, input.TestCommand)
	result.Generated += len(misplaced)
	result.Skipped += len(misplaced)
	result.Tests = append(result.Tests, misplaced...)
	result.Duration = time.Since(start)

	return result, nil
}

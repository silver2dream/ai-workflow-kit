package worker

import (
	"strings"
	"testing"
)

// GenerateWorkDirInstruction generates work directory instruction for worker prompt.
// This is an exported wrapper for testing the internal buildWorkDirInstruction function.
// Property 9: Worker Prompt Contains Repo Context
func GenerateWorkDirInstruction(repoType, repoPath, workDir string) string {
	// Use repoPath as repoName for simplicity in tests
	return buildWorkDirInstruction(repoType, repoPath, workDir, repoPath)
}

// TestWorkerPromptRepoContext tests worker prompt contains repo context.
// Property 9: Worker Prompt Contains Repo Context
func TestWorkerPromptRepoContext(t *testing.T) {
	t.Run("root_type_no_special_instructions", func(t *testing.T) {
		// Test root type has no special path instructions (Req 10.1)
		instruction := GenerateWorkDirInstruction("root", "./", "/worktree")

		if instruction != "" {
			t.Errorf("Expected empty instruction for root type, got '%s'", instruction)
		}
	})

	t.Run("directory_type_has_work_dir", func(t *testing.T) {
		// Test directory type includes WORK_DIR path (Req 10.2)
		workDir := "/worktree/backend"
		instruction := GenerateWorkDirInstruction("directory", "backend", workDir)

		if !strings.Contains(instruction, workDir) {
			t.Errorf("Expected instruction to contain work_dir '%s'", workDir)
		}
		if !strings.Contains(instruction, "Working directory:") {
			t.Error("Expected instruction to contain 'Working directory:'")
		}
	})

	t.Run("directory_type_has_path_relativity", func(t *testing.T) {
		// Test directory type explains path relativity (Req 10.4)
		instruction := GenerateWorkDirInstruction("directory", "backend", "/worktree/backend")

		if !strings.Contains(instruction, "relative to the worktree root") {
			t.Error("Expected instruction to explain path relativity")
		}
		if !strings.Contains(instruction, "backend/") {
			t.Error("Expected instruction to contain repo path 'backend/'")
		}
	})

	t.Run("directory_type_has_example", func(t *testing.T) {
		// Test directory type includes example path
		instruction := GenerateWorkDirInstruction("directory", "backend", "/worktree/backend")

		if !strings.Contains(instruction, "Example:") {
			t.Error("Expected instruction to contain example")
		}
		if !strings.Contains(instruction, "backend/") {
			t.Error("Expected instruction to contain 'backend/' in example")
		}
	})

	t.Run("submodule_type_has_work_dir", func(t *testing.T) {
		// Test submodule type includes WORK_DIR path (Req 10.3)
		workDir := "/worktree/libs/shared"
		instruction := GenerateWorkDirInstruction("submodule", "libs/shared", workDir)

		if !strings.Contains(instruction, workDir) {
			t.Errorf("Expected instruction to contain work_dir '%s'", workDir)
		}
		if !strings.Contains(instruction, "Working directory:") {
			t.Error("Expected instruction to contain 'Working directory:'")
		}
	})

	t.Run("submodule_type_has_warning", func(t *testing.T) {
		// Test submodule type has warning about file boundary (Req 10.5)
		instruction := GenerateWorkDirInstruction("submodule", "libs/shared", "/worktree/libs/shared")

		if !strings.Contains(instruction, "WARNING") {
			t.Error("Expected instruction to contain 'WARNING'")
		}
		if !strings.Contains(instruction, "Do NOT modify files outside") {
			t.Error("Expected instruction to warn about file boundary")
		}
	})

	t.Run("submodule_type_has_boundary_info", func(t *testing.T) {
		// Test submodule type specifies boundary
		instruction := GenerateWorkDirInstruction("submodule", "libs/shared", "/worktree/libs/shared")

		if !strings.Contains(instruction, "libs/shared/") {
			t.Error("Expected instruction to specify boundary path")
		}
		if !strings.Contains(instruction, "All changes must be within") {
			t.Error("Expected instruction to contain boundary requirement")
		}
	})
}

// TestWorkerPromptEdgeCases tests edge cases for worker prompt generation.
func TestWorkerPromptEdgeCases(t *testing.T) {
	t.Run("unknown_repo_type_returns_empty", func(t *testing.T) {
		// Test unknown repo type returns empty instruction
		instruction := GenerateWorkDirInstruction("unknown", "path", "/worktree")

		if instruction != "" {
			t.Errorf("Expected empty instruction for unknown repo type, got '%s'", instruction)
		}
	})

	t.Run("empty_repo_path", func(t *testing.T) {
		// Test empty repo path is handled
		// Note: The Go implementation falls back to repoName when repoPath is empty
		instruction := GenerateWorkDirInstruction("directory", "", "/worktree")

		if !strings.Contains(instruction, "Working directory:") {
			t.Error("Expected instruction to contain 'Working directory:'")
		}
	})

	t.Run("nested_repo_path", func(t *testing.T) {
		// Test nested repo path is handled
		instruction := GenerateWorkDirInstruction("submodule", "libs/shared/core", "/worktree/libs/shared/core")

		if !strings.Contains(instruction, "libs/shared/core") {
			t.Error("Expected instruction to contain nested path 'libs/shared/core'")
		}
	})
}

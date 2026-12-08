package jittest

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/silver2dream/ai-workflow-kit/internal/confined"
	"github.com/silver2dream/ai-workflow-kit/internal/repo"
)

// testConventions is what the model is told about writing tests for a
// toolchain.
type testConventions struct {
	Framework string
	// FileExample shows where a generated file goes and how it is named. The
	// name holds "jittest": that is how the files are found and removed
	// after the run.
	FileExample  string
	Instructions string
}

// conventions holds the toolchains JiT tests can be generated for.
var conventions = map[string]testConventions{
	repo.ToolchainGo: {
		Framework:   "testing",
		FileExample: "path/to/file_jittest_test.go",
		Instructions: `- Use Go's "testing" package. Do NOT use testify or other external packages.
- Each test file must have the correct package declaration matching the directory.
- Use table-driven tests where appropriate.
- Test function names must start with "Test" and use descriptive names.`,
	},
	repo.ToolchainNode: {
		Framework:   "vitest or jest (whichever the project uses)",
		FileExample: "path/to/file.jittest.test.ts",
		Instructions: `- Use vitest or jest (whichever the project uses).
- Use describe/it blocks with clear descriptions.
- Import from relative paths matching the project structure.
- Give the file the extension the project's own tests have (.ts or .js).`,
	},
	repo.ToolchainPython: {
		Framework:   "pytest",
		FileExample: "path/to/test_file_jittest.py",
		Instructions: `- Use pytest conventions. Function names must start with "test_".
- Use assert statements, not unittest.TestCase.`,
	},
	repo.ToolchainDotnet: {
		Framework:   "xUnit (or the framework the test project already references)",
		FileExample: "path/to/Project.Tests/CounterJitTests.jittest.cs",
		Instructions: `- Use the test framework the test project already references. For xUnit that is [Fact], and [Theory] with [InlineData].
- A test file compiles only inside a test project. Put every file in one of the test projects listed below, and nowhere else.
- Use a file-scoped namespace and add the using directives the file needs.
- Name each class <Subject>JitTests, so that it cannot clash with a test class that already exists.`,
	},
}

// dotnetTestProject recognizes a test project by what it references.
var dotnetTestProject = regexp.MustCompile(`(?i)Microsoft\.NET\.Test\.Sdk|Include="(xunit|nunit|MSTest)`)

// findDotnetTestProjects returns the directories of the worktree's .NET test
// projects, relative to it and with forward slashes. A generated test only
// compiles inside one of them.
func findDotnetTestProjects(workDir string) []string {
	var dirs []string
	_ = filepath.Walk(workDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info.IsDir() {
			switch info.Name() {
			case ".git", ".ai", ".worktrees", ".godot", "bin", "obj", "node_modules":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(info.Name(), ".csproj") {
			return nil
		}
		content, readErr := confined.ReadFile(workDir, path)
		if readErr != nil || !dotnetTestProject.Match(content) {
			return nil
		}
		if rel, relErr := filepath.Rel(workDir, filepath.Dir(path)); relErr == nil {
			dirs = append(dirs, filepath.ToSlash(rel))
		}
		return nil
	})
	sort.Strings(dirs)
	return dirs
}

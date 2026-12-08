package jittest

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// Every toolchain's example file name holds "jittest": the cleanup finds the
// generated files by that name.
func TestConventions_ExampleFileNamesAreFoundByTheCleanup(t *testing.T) {
	for toolchain, conv := range conventions {
		if !strings.Contains(filepath.Base(conv.FileExample), "jittest") {
			t.Errorf("%s: the example %q would not be cleaned up", toolchain, conv.FileExample)
		}
		if conv.Framework == "" || conv.Instructions == "" {
			t.Errorf("%s: the model is told nothing about the framework", toolchain)
		}
	}
}

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

const (
	testCsproj = `<Project Sdk="Microsoft.NET.Sdk">
  <ItemGroup>
    <PackageReference Include="Microsoft.NET.Test.Sdk" Version="18.11.0" />
    <PackageReference Include="xunit" Version="2.9.3" />
  </ItemGroup>
</Project>
`
	libraryCsproj = `<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup>
    <TargetFramework>net8.0</TargetFramework>
  </PropertyGroup>
</Project>
`
)

func TestFindDotnetTestProjects(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "frontend/tests/Game.Core.Tests/Game.Core.Tests.csproj", testCsproj)
	writeFile(t, dir, "frontend/tests/Legacy/Legacy.csproj", `<Project><ItemGroup><PackageReference Include="NUnit" Version="4.0.0" /></ItemGroup></Project>`)
	writeFile(t, dir, "frontend/src/Game.Core/Game.Core.csproj", libraryCsproj)
	writeFile(t, dir, "frontend/game/Game.csproj", `<Project Sdk="Godot.NET.Sdk/4.7.1"></Project>`)
	// Copies of project files in build output and tool directories are not projects.
	writeFile(t, dir, "frontend/tests/Game.Core.Tests/obj/Copy.csproj", testCsproj)
	writeFile(t, dir, "frontend/game/.godot/mono/Temp.csproj", testCsproj)
	writeFile(t, dir, ".worktrees/issue-1/tests/X.Tests/X.Tests.csproj", testCsproj)

	got := findDotnetTestProjects(dir)

	want := []string{"frontend/tests/Game.Core.Tests", "frontend/tests/Legacy"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("test projects = %v, want %v", got, want)
	}
	if got := findDotnetTestProjects(t.TempDir()); len(got) != 0 {
		t.Errorf("an empty worktree has test projects %v", got)
	}
}

func TestInAnyDir(t *testing.T) {
	dirs := []string{"tests/Game.Core.Tests"}
	for name, want := range map[string]bool{
		"tests/Game.Core.Tests/Counter.jittest.cs":           true,
		"tests/Game.Core.Tests/Sub/Counter.jittest.cs":       true,
		"./tests/Game.Core.Tests/Counter.jittest.cs":         true,
		`tests\Game.Core.Tests\Counter.jittest.cs`:           filepath.Separator == '\\',
		"tests/Game.Core.Tests.Extra/Counter.jittest.cs":     false,
		"src/Game.Core/Counter.jittest.cs":                   false,
		"tests/Game.Core.Tests/../../src/Counter.jittest.cs": false,
		"tests/Game.Core.Tests":                              false,
		"":                                                   false,
	} {
		if got := inAnyDir(name, dirs); got != want {
			t.Errorf("inAnyDir(%q) = %v, want %v", name, got, want)
		}
	}
	// A test project at the root of the worktree takes any file.
	if !inAnyDir("Counter.jittest.cs", []string{"."}) {
		t.Error("a project at the worktree root should accept a file at the root")
	}
}

func TestIsCompileError_CSharp(t *testing.T) {
	for output, want := range map[string]bool{
		`C:\work\tests\CounterJitTests.jittest.cs(7,13): error CS0103: The name 'counter' does not exist in the current context`: true,
		"Build FAILED.": true,
		// A failing test is not a compile error.
		"  Failed Game.Core.Tests.CounterJitTests.Adds [1 ms]\n  Error Message:\n   Assert.Equal() Failure": false,
		"error CSV file could not be read": false,
	} {
		if got := isCompileError(output); got != want {
			t.Errorf("isCompileError(%q) = %v, want %v", output, got, want)
		}
	}
}

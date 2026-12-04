package reviewer

import (
	"os"
	"path/filepath"
	"testing"
)

// The review's evidence is looked for in the worktree's test files. A test
// file that is a link out of the worktree is not the project's: what it
// names is not read, and the assertion it would have shown is missing.
func TestVerifyAssertions_ALinkOutOfTheWorktree(t *testing.T) {
	const test = "package main\n\nimport \"testing\"\n\nfunc TestFeatureA(t *testing.T) {\n\tassert.Equal(t, expected, actual)\n}\n"
	asked := []CriteriaVerification{{TestName: "TestFeatureA", Assertion: "assert.Equal"}}

	own := t.TempDir()
	os.WriteFile(filepath.Join(own, "main_test.go"), []byte(test), 0o644)
	if err := VerifyAssertions(own, asked); err != nil {
		t.Fatalf("a test file of the worktree's own: %v", err)
	}

	wt, home := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(home, "main_test.go"), []byte(test), 0o644)
	if err := os.Symlink(filepath.Join(home, "main_test.go"), filepath.Join(wt, "main_test.go")); err != nil {
		t.Skipf("this computer makes no symbolic link here: %v", err)
	}
	if err := VerifyAssertions(wt, asked); err == nil {
		t.Fatal("an assertion was found in a file that is a link out of the worktree")
	}
}

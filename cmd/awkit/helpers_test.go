package main

import (
	"os"
	"strings"
	"testing"
)

// ---------------------------------------------------------------------------
// formatDuration (run.go)
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// fileExists (run.go)
// ---------------------------------------------------------------------------

func TestFileExists_ExistingFile(t *testing.T) {
	dir := t.TempDir()
	f, err := os.CreateTemp(dir, "test")
	if err != nil {
		t.Fatalf("CreateTemp: %v", err)
	}
	f.Close()

	if !fileExists(f.Name()) {
		t.Errorf("fileExists(%q) = false, want true", f.Name())
	}
}

func TestFileExists_NonExistentFile(t *testing.T) {
	if fileExists("/nonexistent/path/file.txt") {
		t.Error("fileExists for non-existent file should return false")
	}
}

func TestFileExists_ExistingDir(t *testing.T) {
	dir := t.TempDir()
	if !fileExists(dir) {
		t.Errorf("fileExists(dir) = false, want true")
	}
}

// ---------------------------------------------------------------------------
// getEnvInt (run.go)
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// plural (hooks.go)
// ---------------------------------------------------------------------------

func TestPlural_One(t *testing.T) {
	if plural(1) != "" {
		t.Errorf("plural(1) = %q, want empty", plural(1))
	}
}

func TestPlural_Zero(t *testing.T) {
	if plural(0) != "s" {
		t.Errorf("plural(0) = %q, want 's'", plural(0))
	}
}

func TestPlural_Many(t *testing.T) {
	if plural(5) != "s" {
		t.Errorf("plural(5) = %q, want 's'", plural(5))
	}
}

// ---------------------------------------------------------------------------
// resolveRepo (main.go)
// ---------------------------------------------------------------------------

func TestResolveRepo_FlagOverridesEnv(t *testing.T) {
	t.Setenv("AWKIT_REPO", "env-owner/env-repo")
	got := resolveRepo("flag-owner/flag-repo")
	if got != "flag-owner/flag-repo" {
		t.Errorf("resolveRepo(flag) = %q, want flag-owner/flag-repo", got)
	}
}

func TestResolveRepo_EnvUsedWhenNoFlag(t *testing.T) {
	t.Setenv("AWKIT_REPO", "env-owner/env-repo")
	got := resolveRepo("")
	if got != "env-owner/env-repo" {
		t.Errorf("resolveRepo('') with env = %q, want env-owner/env-repo", got)
	}
}

func TestResolveRepo_DefaultWhenNoneSet(t *testing.T) {
	t.Setenv("AWKIT_REPO", "")
	got := resolveRepo("")
	if got == "" {
		t.Error("resolveRepo should return default repo when nothing set")
	}
}

// ---------------------------------------------------------------------------
// updateCommand (main.go)
// ---------------------------------------------------------------------------

func TestUpdateCommand_ContainsRepo(t *testing.T) {
	cmd := updateCommand("myowner/myrepo")
	if !strings.Contains(cmd, "myowner/myrepo") {
		t.Errorf("updateCommand() should contain repo, got: %q", cmd)
	}
}

func TestUpdateCommand_EmptyRepo_UsesDefault(t *testing.T) {
	cmd := updateCommand("")
	if cmd == "" {
		t.Error("updateCommand('') should return non-empty command")
	}
}

func TestUpdateCommand_ContainsInstallScript(t *testing.T) {
	cmd := updateCommand("owner/repo")
	if !strings.Contains(cmd, "install") {
		t.Errorf("updateCommand should reference install script, got: %q", cmd)
	}
}

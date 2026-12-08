package worker

import (
	"strings"
	"testing"
)

// ---------------------------------------------------------------------------
// FindSensitiveMatches additional cases (security.go)
// ---------------------------------------------------------------------------

func TestFindSensitiveMatches_GithubToken(t *testing.T) {
	diff := "+GITHUB_TOKEN=ghp_1234567890abcdef"
	matches := findSensitiveMatches(diff, nil)
	if len(matches) == 0 {
		t.Error("findSensitiveMatches should detect GITHUB_TOKEN pattern")
	}
}

func TestFindSensitiveMatches_RSAPrivateKey(t *testing.T) {
	diff := "+-----BEGIN RSA PRIVATE KEY-----"
	matches := findSensitiveMatches(diff, nil)
	if len(matches) == 0 {
		t.Error("findSensitiveMatches should detect RSA private key pattern")
	}
}

func TestFindSensitiveMatches_AWSSecretKey(t *testing.T) {
	diff := "+AWS_SECRET_ACCESS_KEY=abc123"
	matches := findSensitiveMatches(diff, nil)
	if len(matches) == 0 {
		t.Error("findSensitiveMatches should detect AWS_SECRET_ACCESS_KEY pattern")
	}
}

func TestFindSensitiveMatches_AccessToken(t *testing.T) {
	diff := `+access_token: "Bearer xyz123"`
	matches := findSensitiveMatches(diff, nil)
	if len(matches) == 0 {
		t.Error("findSensitiveMatches should detect access_token pattern")
	}
}

// ---------------------------------------------------------------------------
// NormalizePath additional cases (security.go)
// ---------------------------------------------------------------------------

func TestNormalizePath_MixedSlashes(t *testing.T) {
	got := normalizePath(`src\dir/file.go`)
	if strings.Contains(got, "\\") {
		t.Errorf("normalizePath should convert all backslashes, got: %q", got)
	}
}

func TestNormalizePath_MultipleTrailingSlashes(t *testing.T) {
	got := normalizePath("src/dir/")
	if strings.HasSuffix(got, "/") {
		t.Errorf("normalizePath should remove trailing slash, got: %q", got)
	}
}

// ---------------------------------------------------------------------------
// FindProtectedChanges additional cases (security.go)
// ---------------------------------------------------------------------------

func TestFindProtectedChanges_CommandsViolation(t *testing.T) {
	files := []string{".claude/hooks/run.sh"}
	violations := findProtectedChanges(files, "")
	if len(violations) == 0 {
		t.Error("findProtectedChanges should detect a path under .claude/ as violation")
	}
}

func TestFindProtectedChanges_PartialMatch(t *testing.T) {
	// File that partially matches but doesn't start with protected path
	files := []string{"other/.claude/skills/deploy.sh"}
	violations := findProtectedChanges(files, "")
	// This should NOT be a violation (it doesn't start with .claude/)
	if len(violations) != 0 {
		t.Errorf("partial path match should not be a violation, got: %v", violations)
	}
}

// ---------------------------------------------------------------------------
// SplitLines additional cases (security.go)
// ---------------------------------------------------------------------------

func TestSplitLines_AllEmpty(t *testing.T) {
	input := "\n\n\n"
	got := splitLines(input)
	if len(got) != 0 {
		t.Errorf("splitLines with all empty lines should return empty, got: %v", got)
	}
}

func TestSplitLines_SingleLine(t *testing.T) {
	input := "single.go"
	got := splitLines(input)
	if len(got) != 1 {
		t.Errorf("splitLines single line = %v (len=%d), want 1", got, len(got))
	}
	if got[0] != "single.go" {
		t.Errorf("splitLines single = %q, want 'single.go'", got[0])
	}
}

// ---------------------------------------------------------------------------
// SaveTicketFile (ticket.go) — additional coverage
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// ReadFailCount additional cases (result.go)
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// WriteResultAtomic — new coverage
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// BuildCommitMessage additional cases (commit.go)
// ---------------------------------------------------------------------------

func TestBuildCommitMessage_AllCaps(t *testing.T) {
	got := BuildCommitMessage("[FEAT] ADD FEATURE")
	// type should be lowercase
	if strings.HasPrefix(got, "[FEAT]") {
		t.Errorf("BuildCommitMessage should normalize type to lowercase, got: %q", got)
	}
}

func TestBuildCommitMessage_OnlySpaces(t *testing.T) {
	got := BuildCommitMessage("   ")
	if got == "" {
		t.Error("BuildCommitMessage with spaces should not return empty")
	}
}

func TestBuildCommitMessage_WithDash(t *testing.T) {
	got := BuildCommitMessage("[fix] handle-edge-case")
	if !strings.Contains(got, "handle-edge-case") {
		t.Errorf("BuildCommitMessage should preserve dashes in subject, got: %q", got)
	}
}

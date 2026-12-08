package reviewer

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/layout"
)

// ---------------------------------------------------------------------------
// GetReviewSettings
// ---------------------------------------------------------------------------

func TestGetReviewSettings_Defaults_NoFile(t *testing.T) {
	dir := t.TempDir()
	settings := GetReviewSettings(dir)
	if settings.ScoreThreshold != 7 {
		t.Errorf("ScoreThreshold = %d, want 7 (default)", settings.ScoreThreshold)
	}
	if settings.MergeStrategy != "squash" {
		t.Errorf("MergeStrategy = %q, want 'squash' (default)", settings.MergeStrategy)
	}
}

func TestGetReviewSettings_FromConfig(t *testing.T) {
	dir := t.TempDir()
	cfgDir := filepath.Dir(layout.Config(dir))
	os.MkdirAll(cfgDir, 0755)

	yaml := `review:
  score_threshold: 9
  merge_strategy: merge
`
	os.WriteFile(layout.Config(dir), []byte(yaml), 0644)

	settings := GetReviewSettings(dir)
	if settings.ScoreThreshold != 9 {
		t.Errorf("ScoreThreshold = %d, want 9", settings.ScoreThreshold)
	}
	if settings.MergeStrategy != "merge" {
		t.Errorf("MergeStrategy = %q, want 'merge'", settings.MergeStrategy)
	}
}

func TestGetReviewSettings_InvalidMergeStrategy(t *testing.T) {
	dir := t.TempDir()
	cfgDir := filepath.Dir(layout.Config(dir))
	os.MkdirAll(cfgDir, 0755)

	yaml := `review:
  score_threshold: 5
  merge_strategy: invalid_strategy
`
	os.WriteFile(layout.Config(dir), []byte(yaml), 0644)

	settings := GetReviewSettings(dir)
	if settings.ScoreThreshold != 5 {
		t.Errorf("ScoreThreshold = %d, want 5", settings.ScoreThreshold)
	}
	// Invalid strategy should fall back to default "squash"
	if settings.MergeStrategy != "squash" {
		t.Errorf("MergeStrategy = %q, want 'squash' (default for invalid strategy)", settings.MergeStrategy)
	}
}

func TestGetReviewSettings_ValidStrategies(t *testing.T) {
	for _, strategy := range []string{"squash", "merge", "rebase"} {
		t.Run(strategy, func(t *testing.T) {
			dir := t.TempDir()
			cfgDir := filepath.Dir(layout.Config(dir))
			os.MkdirAll(cfgDir, 0755)

			yaml := "review:\n  merge_strategy: " + strategy + "\n"
			os.WriteFile(layout.Config(dir), []byte(yaml), 0644)

			settings := GetReviewSettings(dir)
			if settings.MergeStrategy != strategy {
				t.Errorf("MergeStrategy = %q, want %q", settings.MergeStrategy, strategy)
			}
		})
	}
}

func TestGetReviewSettings_InvalidYAML(t *testing.T) {
	dir := t.TempDir()
	cfgDir := filepath.Dir(layout.Config(dir))
	os.MkdirAll(cfgDir, 0755)
	os.WriteFile(layout.Config(dir), []byte("not: valid: yaml: ["), 0644)

	// Should return defaults on invalid YAML
	settings := GetReviewSettings(dir)
	if settings.ScoreThreshold != 7 {
		t.Errorf("ScoreThreshold = %d, want 7 (default)", settings.ScoreThreshold)
	}
}

// ---------------------------------------------------------------------------
// ReviewContext.FormatOutput
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// ReviewContext.ToJSON
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// cleanupWorktree (no actual git worktree, just tests the "not exists" path)
// ---------------------------------------------------------------------------

func TestCleanupWorktree_NonExistentWorktree(t *testing.T) {
	dir := t.TempDir()
	// Worktree doesn't exist — should return nil (no-op)
	err := cleanupWorktree(dir, 999)
	if err != nil {
		t.Errorf("cleanupWorktree with non-existent worktree should not error, got: %v", err)
	}
}

// The review runs the tests again with the time limit the configuration
// gives a build or a test command: the one the Worker's runner has for the
// same command. It had five minutes whatever the project said.
func TestSubmitReviewOptions_FillDefaults(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Dir(layout.Config(dir)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(layout.Config(dir), []byte("timeouts: {verify_minutes: 25}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := GetReviewSettings(dir).TestTimeout; got != 25*time.Minute {
		t.Errorf("the review's limit for the tests = %v, want the configured 25m", got)
	}
	if got := GetReviewSettings(t.TempDir()).TestTimeout; got != 10*time.Minute {
		t.Errorf("without a configuration = %v, want 10m", got)
	}

	opts := SubmitReviewOptions{StateRoot: dir}
	opts.fillDefaults()
	if opts.TestTimeout != 25*time.Minute || opts.GHTimeout != 60*time.Second || opts.ScoreThreshold != 7 || opts.MergeStrategy != "squash" {
		t.Errorf("what was left open = %+v; want the tests' limit from the configuration, 60s for gh, 7, squash", opts)
	}

	set := SubmitReviewOptions{StateRoot: dir, TestTimeout: time.Minute, GHTimeout: time.Second, ScoreThreshold: 5, MergeStrategy: "rebase"}
	set.fillDefaults()
	if set.TestTimeout != time.Minute || set.GHTimeout != time.Second || set.ScoreThreshold != 5 || set.MergeStrategy != "rebase" {
		t.Errorf("what the caller set = %+v; want it kept", set)
	}
}

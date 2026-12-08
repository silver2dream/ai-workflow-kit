package worker

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/guard"
)

// The Worker is given its ticket as the owner wrote it, and what agents
// wrote (the review's findings, the lessons) fenced as data, with where each
// came from; it is told what the fences mean and to report what tried to
// instruct it.
func TestPreparePrompt_FencesWhatAgentsWrote(t *testing.T) {
	prompt, prepared := preparePrompt(workerPromptInputs{
		Ticket:           "# Task\nBuild the score board.",
		IssueID:          12,
		ReviewComments:   "AWK Review: the nil check is missing in score.go",
		PRReviewComments: "- **score.go:3** → off by one",
		LessonsSection:   "1. Keep functions small.",
		GraphSection:     "score.go: the score of a match\n",
	})
	if prepared.Blocked() {
		t.Fatalf("blocked: %+v", prepared.Verdicts)
	}
	for _, want := range []string{
		guard.DataRules,
		"Ticket:\n# Task\nBuild the score board.\n",
		"score.go: the score of a match\n",
		"<data id=\"c3\" source=\"review comments on issue #12\" trust=\"agent\">\nAWK Review: the nil check is missing in score.go\n</data>",
		"<data id=\"c4\" source=\"file-level review comments\" trust=\"agent\">",
		"<data id=\"c5\" source=\"lessons\" trust=\"agent\">\n1. Keep functions small.\n</data>",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the prompt lacks %q:\n%s", want, prompt)
		}
	}
	// The owner's ticket and the repository's map are not fenced.
	if strings.Contains(prompt, `source="issue #12"`) || strings.Contains(prompt, `source="codebase map"`) {
		t.Error("a trusted piece is fenced")
	}
	// The data rules come before any data.
	if strings.Index(prompt, guard.DataRules) > strings.Index(prompt, "<data ") {
		t.Error("the data rules come after the data")
	}
}

// recordingGH puts a gh on PATH that writes each call's first words to a
// file, one call a line.
func recordingGH(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "calls.txt")
	if runtime.GOOS == "windows" {
		script := "@echo off\r\necho %1 %2 %3 %4 %5 %6 %7 %8>>\"" + log + "\"\r\nexit /b 0\r\n"
		if err := os.WriteFile(filepath.Join(dir, "gh.bat"), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	} else {
		script := "#!/bin/sh\necho \"$1 $2 $3 $4 $5 $6 $7 $8\" >> '" + log + "'\nexit 0\n"
		if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	return log
}

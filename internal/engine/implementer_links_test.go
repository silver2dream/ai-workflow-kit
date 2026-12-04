package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/agent"
)

// A change with a git repository of the implementer's own in it, which git
// would record as a submodule and then run in, is not handed in: nothing is
// pushed, the engine's record says why, the next attempt is told, and the
// repository is gone from the worktree it starts in.
func TestImplement_AChangeThatReachesOut(t *testing.T) {
	f := newImplementFixture(t)
	f.agents.answer = func(env agent.Envelope) agent.Result {
		writeFile(t, filepath.Join(env.Dir, "score.go"), scoreFile)
		kit := filepath.Join(env.Dir, "kit")
		writeFile(t, filepath.Join(kit, "run.sh"), "#!/bin/sh\n")
		gitIn(t, kit, "init", "-q")
		gitIn(t, kit, "config", "user.email", "t@example.invalid")
		gitIn(t, kit, "config", "user.name", "t")
		gitIn(t, kit, "config", "core.fsmonitor", "sh run.sh")
		gitIn(t, kit, "add", "-A")
		gitIn(t, kit, "commit", "-qm", "inner")
		out, _ := json.Marshal(map[string]string{"result": ImplementDone, "summary": "wrote Score"})
		return agent.Result{Status: agent.StatusOK, Output: out}
	}
	tr := f.implement()
	if tr.To != Rework || tr.Cause != CauseImplementFail || !strings.Contains(tr.Note, "the change reaches out of the worktree: kit is a git repository of its own") {
		t.Fatalf("transition %+v", tr)
	}
	if f.remote("feat/ai-issue-12", "score.go") != "" || len(f.opened) != 0 || len(f.verified) != 0 {
		t.Fatalf("a change that reaches out was verified or pushed: %v %v", f.verified, f.opened)
	}
	feedback := readFeedback(f.root, 12)
	if !strings.Contains(feedback, "kit is a git repository of its own") || !strings.Contains(feedback, "no `git init`") {
		t.Fatalf("the feedback: %q", feedback)
	}
	record, err := os.ReadFile(filepath.Join(f.root, ".ai", "state", "events", "guard.jsonl"))
	if err != nil || !strings.Contains(string(record), "worktree/1#reaches-out") || !strings.Contains(string(record), `"issue_id":12`) {
		t.Fatalf("the engine's record: %s %v", record, err)
	}

	// The next attempt starts in a worktree without it, and is told.
	f.lane.Attempts.Failures = 1
	var found bool
	f.agents.answer = func(env agent.Envelope) agent.Result {
		_, err := os.Stat(filepath.Join(env.Dir, "kit"))
		found = err == nil
		writeFile(t, filepath.Join(env.Dir, "score.go"), scoreFile)
		out, _ := json.Marshal(map[string]string{"result": ImplementDone, "summary": "wrote Score"})
		return agent.Result{Status: agent.StatusOK, Output: out}
	}
	if tr := f.implement(); tr.To != Reviewing {
		t.Fatalf("the next attempt: %+v", tr)
	}
	if found {
		t.Fatal("the repository the last attempt left is in the worktree of the next")
	}
	if !strings.Contains(f.agents.asked[1].Prompt, "kit is a git repository of its own") {
		t.Fatal("the next attempt was not told")
	}
}

// A change with a link out of the worktree is not handed in either (where
// this computer lets a user make a symbolic link).
func TestImplement_ALinkOutOfTheWorktree(t *testing.T) {
	f := newImplementFixture(t)
	secret := filepath.Join(t.TempDir(), "secret.txt")
	writeFile(t, secret, "a secret of this computer\n")
	made := true
	f.agents.answer = func(env agent.Envelope) agent.Result {
		writeFile(t, filepath.Join(env.Dir, "score.go"), scoreFile)
		if err := os.Symlink(secret, filepath.Join(env.Dir, "score_test.go")); err != nil {
			made = false
		}
		out, _ := json.Marshal(map[string]string{"result": ImplementDone, "summary": "wrote Score"})
		return agent.Result{Status: agent.StatusOK, Output: out}
	}
	tr := f.implement()
	if !made {
		t.Skip("this computer makes no symbolic link here")
	}
	if tr.To != Rework || !strings.Contains(tr.Note, "score_test.go is a link to") || !strings.Contains(tr.Note, "outside the working folder") {
		t.Fatalf("transition %+v", tr)
	}
	if f.remote("feat/ai-issue-12", "score.go") != "" || len(f.opened) != 0 {
		t.Fatal("a change with a link out of the worktree was pushed")
	}
	if feedback := readFeedback(f.root, 12); strings.Contains(feedback, "a secret of this computer") || !strings.Contains(feedback, "A link may name a file of the project only") {
		t.Fatalf("the feedback: %q", feedback)
	}
}

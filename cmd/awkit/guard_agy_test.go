package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/guard"
)

// agyAnswer is what the agy hook printed.
type agyAnswer struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
}

func runGuardAgy(t *testing.T, input string, env map[string]string, policy guard.Policy, stateRoot string) (int, agyAnswer) {
	t.Helper()
	var out bytes.Buffer
	code := guardAgy(strings.NewReader(input), &out, func(name string) string { return env[name] }, policy, stateRoot)
	var a agyAnswer
	if err := json.Unmarshal(out.Bytes(), &a); err != nil || strings.Count(out.String(), "\n") != 1 {
		t.Fatalf("not agy's answer: %q (%v)", out.String(), err)
	}
	return code, a
}

// agy's hook (design.md §5.5, "設計（5.2）"): the run's policy from the
// environment agy was started with, the answer in agy's words with exit
// status 0, a refusal recorded with the issue of the worktree; a call with no
// role, or one that cannot be read, is refused.
func TestGuardTool_Agy(t *testing.T) {
	root := t.TempDir()
	cwd := filepath.Join(root, ".worktrees", "issue-12")
	call := func(name string, args map[string]any) string {
		data, _ := json.Marshal(map[string]any{"toolCall": map[string]any{"id": "toolu_01", "name": name, "args": args}, "cwd": cwd, "conversationId": "c", "hookEventName": "PreToolUse"})
		return string(data)
	}
	env := map[string]string{"AWKIT_GUARD_ROLE": "implementer", "AWKIT_GUARD_STATE_ROOT": root, "AWKIT_GUARD_PROTECT": "stable\nmain"}

	if code, a := runGuardAgy(t, call("run_command", map[string]any{"CommandLine": "go test ./..."}), env, guard.Policy{}, ""); code != 0 || a.Decision != "allow" || a.Reason != "" {
		t.Errorf("an allowed call: %d %+v", code, a)
	}
	code, a := runGuardAgy(t, call("run_command", map[string]any{"CommandLine": "git push origin stable"}), env, guard.Policy{}, "")
	if code != 0 || a.Decision != "deny" || !strings.HasPrefix(a.Reason, "AWK guard: ") || !strings.Contains(a.Reason, "tool-policy/1#") {
		t.Errorf("a push: %d %+v", code, a)
	}
	events, err := os.ReadFile(filepath.Join(root, ".ai", "state", "events", "guard.jsonl"))
	if err != nil || !strings.Contains(string(events), `"issue_id":12`) || !strings.Contains(string(events), `implementer agy run_command`) {
		t.Errorf("events = %s, %v", events, err)
	}
	// The branches the environment names are protected.
	if _, a := runGuardAgy(t, call("run_command", map[string]any{"CommandLine": "git push origin HEAD:stable"}), env, guard.Policy{}, ""); a.Decision != "deny" {
		t.Errorf("a push to a branch of the environment: %+v", a)
	}
	// The web, and a read of agy's login.
	for name, args := range map[string]map[string]any{
		"search_web": {"query": "x"},
		"read_file":  {"Path": filepath.Join("C:", "Users", "a", ".gemini", "oauth_creds.json")},
	} {
		if _, a := runGuardAgy(t, call(name, args), env, guard.Policy{}, ""); a.Decision != "deny" {
			t.Errorf("%s: %+v", name, a)
		}
	}
	// The options outrank the environment.
	if _, a := runGuardAgy(t, call("write_file", map[string]any{"Path": filepath.Join(cwd, ".ai", "x")}), env, guard.Policy{Role: "implementer", AllowControl: true}, root); a.Decision != "allow" {
		t.Errorf("the options' policy: %+v", a)
	}

	// No role: nothing is allowed. A call that cannot be read is refused.
	if code, a := runGuardAgy(t, call("read_file", map[string]any{"Path": "a.go"}), nil, guard.Policy{}, ""); code != 0 || a.Decision != "deny" || !strings.Contains(a.Reason, "not started by awkit with a role") {
		t.Errorf("no role: %d %+v", code, a)
	}
	for _, input := range []string{"", "not json", `{"toolCall":{}}`} {
		if code, a := runGuardAgy(t, input, env, guard.Policy{}, ""); code != 0 || a.Decision != "deny" || !strings.Contains(a.Reason, "cannot be read") {
			t.Errorf("%q: %d %+v", input, code, a)
		}
	}
}

// The command takes --format agy, and refuses a format it does not know.
func TestGuardTool_Formats(t *testing.T) {
	code, out := runGuard(t, `{}`, "--format", "gemini")
	if code != 2 || !strings.Contains(out, `no format "gemini" (claude or agy)`) {
		t.Errorf("an unknown format: %d %q", code, out)
	}
	t.Setenv("AWKIT_GUARD_ROLE", "")
	stdout := captureStdout(t, func() {
		code, _ = runGuard(t, `{"toolCall":{"name":"finish","args":{}}}`, "--format", "agy", "--role", "implementer")
	})
	if code != 0 || strings.TrimSpace(stdout) != `{"decision":"allow"}` {
		t.Errorf("--format agy: %d %q", code, stdout)
	}
}

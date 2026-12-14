package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/agycli"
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

// Each call the hook asks the policy about is put on the run's record, when
// agy was started with one (design.md §5.5, 5.2b): allowed or refused, with
// its step. A call that cannot be put on it is not allowed.
func TestGuardTool_AgyRecordsWhatItChecked(t *testing.T) {
	root := t.TempDir()
	record := filepath.Join(t.TempDir(), agycli.CheckedFile)
	call := func(name string, step int, args map[string]any) string {
		data, _ := json.Marshal(map[string]any{"toolCall": map[string]any{"name": name, "args": args}, "cwd": root, "stepIdx": step})
		return string(data)
	}
	env := map[string]string{"AWKIT_GUARD_ROLE": "implementer", "AWKIT_GUARD_STATE_ROOT": root, agycli.EnvChecked: record}
	if _, a := runGuardAgy(t, call("write_file", 2, map[string]any{"Path": filepath.Join(root, "a.go")}), env, guard.Policy{}, ""); a.Decision != "allow" {
		t.Fatalf("a write: %+v", a)
	}
	if _, a := runGuardAgy(t, call("run_command", 4, map[string]any{"CommandLine": "git push origin main"}), env, guard.Policy{}, ""); a.Decision != "deny" {
		t.Fatalf("a push: %+v", a)
	}
	data, err := os.ReadFile(record)
	got := agycli.ReadChecked(data)
	if err != nil || len(got) != 2 {
		t.Fatalf("the record: %+v, %v", got, err)
	}
	// Each with what it was given, as the record of model calls keeps a
	// tool's input: agy says it to its hook alone. A refused one says why.
	if c := got[0]; c.Step != 2 || c.Tool != "write_file" || !c.Allowed || c.Input["path"] != filepath.Join(root, "a.go") || c.Why != "" {
		t.Errorf("the write: %+v", c)
	}
	if c := got[1]; c.Step != 4 || c.Tool != "run_command" || c.Allowed || c.Input["command"] != "git push origin main" || c.Why == "" {
		t.Errorf("the push: %+v", c)
	}
	// A call that cannot be read is no call, and is not on it.
	if _, a := runGuardAgy(t, "not json", env, guard.Policy{}, ""); a.Decision != "deny" {
		t.Errorf("an unreadable call: %+v", a)
	}
	if data, _ := os.ReadFile(record); len(agycli.ReadChecked(data)) != 2 {
		t.Errorf("the record after an unreadable call:\n%s", data)
	}
	// A record that cannot be written: the call is not allowed.
	env[agycli.EnvChecked] = filepath.Join(t.TempDir(), "no", "folder", "record.jsonl")
	code, a := runGuardAgy(t, call("write_file", 2, map[string]any{"Path": filepath.Join(root, "a.go")}), env, guard.Policy{}, "")
	if code != 0 || a.Decision != "deny" || !strings.Contains(a.Reason, "could not be put on the run's record") {
		t.Errorf("no record: %d %+v", code, a)
	}
	// An agy started with none has none written.
	delete(env, agycli.EnvChecked)
	if _, a := runGuardAgy(t, call("write_file", 2, map[string]any{"Path": filepath.Join(root, "a.go")}), env, guard.Policy{}, ""); a.Decision != "allow" {
		t.Errorf("no record asked for: %+v", a)
	}
}

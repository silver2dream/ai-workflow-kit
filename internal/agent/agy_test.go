package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// agyEvents is what agy writes on its standard output with --output-format
// stream-json: an init event, the steps, and the result, as a run of agy
// 1.5.25 wrote them (design.md §5.5, "設計（5.2）").
func agyEvents(result map[string]any) string {
	init, _ := json.Marshal(map[string]any{"event": "init", "conversation_id": result["conversation_id"], "init": map[string]any{"agent": "awk-read", "permission_mode": "always-proceed", "tools": []string{"finish", "read_file", "run_command"}}})
	step, _ := json.Marshal(map[string]any{"event": "step_update", "step_update": map[string]any{"step_type": "agent_response"}})
	final, _ := json.Marshal(map[string]any{"event": "result", "result": result})
	return string(init) + "\n" + string(step) + "\n" + string(final) + "\n"
}

func agyResult(extra map[string]any) map[string]any {
	r := map[string]any{
		"conversation_id": "9af3a302-6e3e-4b5a-be68-82b96e6dca86", "status": "SUCCESS", "response": `{"count":4}` + "\n",
		"duration_seconds": 10.4, "num_turns": 2,
		"usage": map[string]any{"input_tokens": 21007, "output_tokens": 361, "thinking_tokens": 337, "cache_read_tokens": 5000, "total_tokens": 21368},
	}
	for k, v := range extra {
		r[k] = v
	}
	return r
}

// A role on agy is run with awkit's agy folder, the agent of its tools (with
// finish when its answer has a schema), the prompt as one message on standard
// input, the run's policy in its environment for the folder's hook; the
// answer is the result's, its usage counted, its conversation not kept.
func TestRun_Agy(t *testing.T) {
	// The answer of a schema is the one finish handed in, whatever agy's
	// response says beside it.
	stdout := agyEvents(agyResult(map[string]any{"structured_output": map[string]any{"count": 4}, "response": "I counted the letters.\n"}))
	r, dir := fake(t, fakeReply{Stdout: stdout})
	folder := filepath.Join(dir, "agy")
	kept := filepath.Join(folder, "antigravity-cli", "brain", "9af3a302-6e3e-4b5a-be68-82b96e6dca86")
	if err := os.MkdirAll(kept, 0o755); err != nil {
		t.Fatal(err)
	}
	env := envelope(t, Reviewer, Agy, countSchema)
	env.Profile.Model, env.Profile.Effort = "gemini-4-neon-high", "high"
	env.Prompt = "the secret prompt"
	env.AllowControl = true
	env.RunDir = t.TempDir()
	res := r.Run(context.Background(), env)
	if res.Status != StatusOK || string(res.Output) != `{"count":4}` || res.Tries != 1 {
		t.Fatalf("result: %+v", res)
	}
	if res.Usage.Turns != 2 || res.Usage.InputTokens != 21007 || res.Usage.CachedTokens != 5000 || res.Usage.OutputTokens != 361 || res.Usage.CostUSD != 0 {
		t.Errorf("usage: %+v", res.Usage)
	}
	c := calls(t, dir)
	if len(c) != 1 {
		t.Fatalf("%d calls", len(c))
	}
	want := []string{"--gemini_dir", folder, "--input-format", "stream-json", "--output-format", "stream-json", "--agent", "awk-read-json", "--model", "gemini-4-neon-high", "--effort", "high", "--json-schema", countSchema}
	if !slices.Equal(c[0].Args, want) {
		t.Errorf("args:\n%q\nwant\n%q", c[0].Args, want)
	}
	var message struct {
		Event   string
		Message struct{ Content string }
	}
	if err := json.Unmarshal([]byte(c[0].Stdin), &message); err != nil || message.Event != "user" || message.Message.Content != "the secret prompt" || !strings.HasSuffix(c[0].Stdin, "\n") || c[0].Dir != env.Dir {
		t.Errorf("stdin %q (%v), dir %s", c[0].Stdin, err, c[0].Dir)
	}
	// The run's policy, for the hook; none of the person's secrets.
	if c[0].Guard["AWKIT_GUARD_ROLE"] != "implementer" || c[0].Guard["AWKIT_GUARD_STATE_ROOT"] != env.StateRoot || c[0].Guard["AWKIT_GUARD_PROTECT"] != "develop\nmain" || c[0].Guard["AWKIT_GUARD_ALLOW_CONTROL"] != "1" {
		t.Errorf("the policy: %v", c[0].Guard)
	}
	// The run's files: what agy was given, and all it said.
	given, _ := os.ReadFile(filepath.Join(env.RunDir, "try-1", "agy-run.json"))
	if !strings.Contains(string(given), `"agent": "awk-read-json"`) || !strings.Contains(string(given), "AWKIT_GUARD_ALLOW_CONTROL=1") {
		t.Errorf("agy-run.json:\n%s", given)
	}
	if said, _ := os.ReadFile(filepath.Join(env.RunDir, "try-1", "answer.jsonl")); string(said) != stdout {
		t.Errorf("answer.jsonl:\n%s", said)
	}
	if slices.Contains(c[0].Env, "GITHUB_TOKEN") || slices.Contains(c[0].Env, "ANTHROPIC_API_KEY") || slices.Contains(c[0].Env, "OPENAI_API_KEY") {
		t.Errorf("env: %v", c[0].Env)
	}
	// The folder: the hook with this awkit, the agent of the reviewer's tools.
	hooks, _ := os.ReadFile(filepath.Join(folder, "config", "hooks.json"))
	agent, _ := os.ReadFile(filepath.Join(folder, "config", "agents", "awk-read-json", "agent.md"))
	if !strings.Contains(string(hooks), `\"C:/tools/awkit.exe\" guard tool --format agy`) || !strings.Contains(string(agent), "tools: [read_file, finish]") {
		t.Errorf("the folder:\n%s\n%s", hooks, agent)
	}
	if _, err := os.Stat(kept); !os.IsNotExist(err) {
		t.Errorf("the conversation is kept: %v", err)
	}
	if !slices.Contains(res.Expanded.Unenforced, "a command-policy check that crashes or times out lets the call through (agy's own hooks fail open)") {
		t.Errorf("unenforced: %v", res.Expanded.Unenforced)
	}
	record := readEvents(t, env.StateRoot)
	if !strings.Contains(record, `"backend":"agy"`) || strings.Contains(record, "the secret prompt") {
		t.Errorf("the run on record:\n%s", record)
	}
}

// Each tool level has its agent; a role with no tools runs in an empty
// folder of its own, where it reads no project's instructions.
func TestRun_AgyLevels(t *testing.T) {
	for _, c := range []struct {
		role  Role
		agent string
	}{
		{Implementer, "awk-shell"}, {Resolver, "awk-shell"}, {Tester, "awk-shell"}, {Judge, "awk-none"},
	} {
		r, dir := fake(t, fakeReply{Stdout: agyEvents(agyResult(map[string]any{"response": "fine"}))})
		env := envelope(t, c.role, Agy, "")
		if res := r.Run(context.Background(), env); res.Status != StatusOK || res.Text != "fine" {
			t.Fatalf("%s: %+v", c.role, res)
		}
		got := calls(t, dir)[0]
		if i := slices.Index(got.Args, "--agent"); i < 0 || got.Args[i+1] != c.agent || slices.Contains(got.Args, "--json-schema") || slices.Contains(got.Args, "--model") {
			t.Errorf("%s: %q", c.role, got.Args)
		}
		if c.role == Judge && (got.Dir == "" || filepath.Base(got.Dir) != "work") {
			t.Errorf("the judge ran in %s", got.Dir)
		}
	}
	// A level with no agent of agy's is refused.
	if _, err := (agyAdapter{}).prepare(Envelope{Profile: Profile{Role: Implementer, Tools: "all"}}, runFiles{dir: t.TempDir()}); err == nil {
		t.Error("tools of no level")
	}
}

// What ends a run on agy: an error result, no result, an agy that lacks
// what it is given, a container, a spend limit it cannot keep.
func TestRun_AgyEnds(t *testing.T) {
	r, _ := fake(t, fakeReply{Stdout: agyEvents(agyResult(map[string]any{"status": "ERROR", "error": "authentication required", "response": ""})), Exit: 1})
	if res := r.Run(context.Background(), envelope(t, Judge, Agy, "")); res.Status != StatusFailed || !strings.Contains(res.Error, "agy ended with ERROR: authentication required") {
		t.Errorf("an error result: %+v", res)
	}
	r, _ = fake(t, fakeReply{Stdout: "Error: secret keyring is locked\n", Exit: 3})
	if res := r.Run(context.Background(), envelope(t, Judge, Agy, "")); res.Status != StatusFailed || !strings.Contains(res.Error, "secret keyring is locked") {
		t.Errorf("no result: %+v", res)
	}

	r, dir := fake(t, fakeReply{Stdout: agyEvents(agyResult(nil))})
	agyMissing = func() []string { return []string{"--gemini_dir"} }
	if res := r.Run(context.Background(), envelope(t, Reviewer, Agy, "")); res.Status != StatusRefused || !strings.Contains(res.Error, "it lacks --gemini_dir): update agy") {
		t.Errorf("an agy that lacks an option: %+v", res)
	}
	agyMissing = func() []string { return nil }
	env := envelope(t, Implementer, Agy, "")
	env.Container = &Container{}
	if _, err := (agyAdapter{}).prepare(env, runFiles{dir: t.TempDir()}); err == nil || !strings.Contains(err.Error(), "agy runs on this computer only") {
		t.Errorf("a container: %v", err)
	}
	if len(calls(t, dir)) != 0 {
		t.Error("agy ran")
	}

	r, _ = fake(t, fakeReply{Stdout: agyEvents(agyResult(map[string]any{"response": "fine"}))})
	env = envelope(t, Implementer, Agy, "")
	env.Profile.USD = 2
	if res := r.Run(context.Background(), env); !slices.Contains(res.Expanded.Unenforced, "the spend limit (agy reports no cost): only the time limit holds") {
		t.Errorf("a spend limit: %v", res.Expanded.Unenforced)
	}
}

// agy takes the efforts it names; the others are refused.
func TestResolve_AgyEfforts(t *testing.T) {
	for _, effort := range []string{"low", "medium", "high", "xhigh", "max"} {
		if _, err := Resolve(Implementer, Profile{Backend: Codex}, Override{Backend: Agy, Effort: effort}); err != nil {
			t.Errorf("%s: %v", effort, err)
		}
	}
	if _, err := Resolve(Implementer, Profile{Backend: Codex}, Override{Backend: Agy, Effort: "minimal"}); err == nil || !strings.Contains(err.Error(), "not one agy takes (low, medium, high, xhigh, max)") {
		t.Errorf("minimal: %v", err)
	}
}

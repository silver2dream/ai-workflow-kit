package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/agycli"
	"github.com/silver2dream/ai-workflow-kit/internal/guard"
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

// agyToolEvents is a run's output with tool steps in it: each step is said
// twice, as agy says it when it starts and when it ends.
func agyToolEvents(result map[string]any, steps ...agycli.ToolStep) string {
	var b strings.Builder
	for _, step := range steps {
		for _, state := range []string{"ACTIVE", "DONE"} {
			line, _ := json.Marshal(map[string]any{"event": "step_update", "step_update": map[string]any{
				"step_type": "tool", "step_index": step.Step, "tool_name": step.Tool, "state": state,
				"tool_info": map[string]any{"name": step.Tool},
			}})
			b.Write(line)
			b.WriteByte('\n')
		}
	}
	return b.String() + agyEvents(result)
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
	// The hook is told where the run's record of checked calls is: in the
	// run's files.
	if got, want := c[0].Guard[agycli.EnvChecked], filepath.Join(env.RunDir, "try-1", agycli.CheckedFile); got != want {
		t.Errorf("the record of checked calls: %q, want %q", got, want)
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
	if len(res.Expanded.Unenforced) != 1 || !strings.Contains(res.Expanded.Unenforced[0], "agy runs its hooks only while its service's experiments say so") || !strings.Contains(res.Expanded.Unenforced[0], "is not kept when a call is missing") {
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
	if len(calls(t, dir)) != 0 {
		t.Error("agy ran")
	}

	r, _ = fake(t, fakeReply{Stdout: agyEvents(agyResult(map[string]any{"response": "fine"}))})
	env := envelope(t, Implementer, Agy, "")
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

// In a container agy is given the folder the sandbox wrote for it there,
// whose hook asks this computer: nothing of this computer's agy is asked or
// written, and the run's policy is not in its environment (design.md §5.5,
// "設計（5.2b）").
func TestRun_AgyInAContainer(t *testing.T) {
	_, dir := fake(t)
	agyMissing = func() []string { return []string{"--gemini_dir"} } // this computer's agy is not the container's
	prepared := false
	orig := agyPrepare
	agyPrepare = func(string, string) error { prepared = true; return nil }
	t.Cleanup(func() { agyPrepare = orig })
	env := envelope(t, Implementer, Agy, countSchema)
	env.Profile.Model, env.Profile.USD = "gemini-4-neon-high", 1
	env.Container = &Container{}
	files := runFiles{dir: t.TempDir()}
	inv, err := (agyAdapter{}).prepare(env, files)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"--gemini_dir", "/awkit/agy", "--input-format", "stream-json", "--output-format", "stream-json", "--agent", "awk-shell-json", "--model", "gemini-4-neon-high", "--json-schema", countSchema}
	if !slices.Equal(inv.args, want) || len(inv.env) != 0 || prepared {
		t.Errorf("args %q, env %v, this computer's folder written: %v", inv.args, inv.env, prepared)
	}
	if !strings.Contains(inv.stdin, `"content":"count the letters of lane"`) || len(inv.unenforced) != 2 {
		t.Errorf("stdin %q, unenforced %v", inv.stdin, inv.unenforced)
	}
	if given, _ := files.read("agy-run.json"); !strings.Contains(string(given), `"hook": "node /awkit/agy/hook.js"`) || !strings.Contains(string(given), `"agy_folder": "/awkit/agy"`) {
		t.Errorf("agy-run.json:\n%s", given)
	}
	if _, err := os.Stat(filepath.Join(dir, "agy")); !os.IsNotExist(err) {
		t.Error("this computer's agy folder was made")
	}
	// The image's agy, by its name there, whatever runs agy here.
	spec, command := containerOf(env, inv, t.TempDir(), "awkit-agent-x-1")
	if command[0] != "agy" || !slices.Equal(command[1:], want) || spec.Name != "awkit-agent-x-1" {
		t.Errorf("the container's command: %q", command)
	}
}

// A run on agy is held to the record of the tool calls its hook asked the
// policy about: every tool step its output names must be on it, but the ones
// that read and write nothing. A step that is missing fails the run,
// whatever it answered, and is a verdict on record (design.md §5.5, 5.2b).
func TestRun_AgyHeldToItsCheckedCalls(t *testing.T) {
	steps := []agycli.ToolStep{{Step: 2, Tool: "write_file"}, {Step: 4, Tool: "run_command"}, {Step: 6, Tool: "finish"}, {Step: 7, Tool: "update_steps"}}
	stdout := agyToolEvents(agyResult(map[string]any{"response": "done"}), steps...)
	both := []agycli.Checked{{Step: 2, Tool: "write_file", Allowed: true}, {Step: 4, Tool: "run_command", Allowed: false}}
	for _, c := range []struct {
		why     string
		checked []agycli.Checked
		missing string // "" is a run that is kept
	}{
		{"every call that needs it was checked, one of them refused", both, ""},
		{"no call was checked: its hooks did not run", nil, "2 tool call(s) the command policy was not asked about (step 2 write_file, step 4 run_command)"},
		{"one call was not", both[:1], "1 tool call(s) the command policy was not asked about (step 4 run_command)"},
		{"the tool of another step", []agycli.Checked{both[0], {Step: 4, Tool: "write_file", Allowed: true}}, "(step 4 run_command)"},
		{"the step of another call", []agycli.Checked{both[0], {Step: 5, Tool: "run_command", Allowed: true}}, "(step 4 run_command)"},
	} {
		r, _ := fake(t, fakeReply{Stdout: stdout, Checked: c.checked})
		env := envelope(t, Implementer, Agy, "")
		env.RunDir = t.TempDir()
		res := r.Run(context.Background(), env)
		verdicts, _ := os.ReadFile(filepath.Join(env.StateRoot, ".ai", "state", "events", "guard.jsonl"))
		if c.missing == "" {
			if res.Status != StatusOK || res.Text != "done" || len(verdicts) != 0 {
				t.Errorf("%s: %+v\n%s", c.why, res, verdicts)
			}
			continue
		}
		if res.Status != StatusFailed || !strings.Contains(res.Error, "the implementer made "+strings.TrimPrefix(c.missing, "(")) && !strings.Contains(res.Error, c.missing) || !strings.Contains(res.Error, "agy did not run its hook for them, so the run is not kept") {
			t.Errorf("%s: %+v", c.why, res)
		}
		if !strings.Contains(string(verdicts), guard.UncheckedRule) || !strings.Contains(string(verdicts), `"issue_id":12`) || !strings.Contains(string(verdicts), "implementer agy") {
			t.Errorf("%s: the verdict on record:\n%s", c.why, verdicts)
		}
	}
	// A run with no tool step has nothing to be held to.
	r, _ := fake(t, fakeReply{Stdout: agyEvents(agyResult(map[string]any{"response": "fine"}))})
	if res := r.Run(context.Background(), envelope(t, Judge, Agy, "")); res.Status != StatusOK {
		t.Errorf("no tool step: %+v", res)
	}
	// A run that failed by itself and was not all checked says the calls.
	r, _ = fake(t, fakeReply{Stdout: agyToolEvents(agyResult(map[string]any{"status": "ERROR", "error": "quota"}), steps[0]), Exit: 1})
	if res := r.Run(context.Background(), envelope(t, Implementer, Agy, "")); res.Status != StatusFailed || !strings.Contains(res.Error, "step 2 write_file") {
		t.Errorf("a failed run with an unchecked call: %+v", res)
	}
}

// In a container the record is the one this computer kept as it answered
// the container's hook: what the container wrote in the run's files is not
// read, and is written over.
func TestAgy_UncheckedInAContainer(t *testing.T) {
	stdout := []byte(agyToolEvents(agyResult(nil), agycli.ToolStep{Step: 2, Tool: "write_file"}, agycli.ToolStep{Step: 4, Tool: "run_command"}))
	forged := agycli.EncodeChecked([]agycli.Checked{{Step: 2, Tool: "write_file", Allowed: true}, {Step: 4, Tool: "run_command", Allowed: true}})
	files := runFiles{dir: t.TempDir()}
	if err := files.write(agycli.CheckedFile, forged); err != nil {
		t.Fatal(err)
	}
	taken := 0
	c := &Container{Checked: func() []agycli.Checked {
		taken++
		return []agycli.Checked{{Step: 2, Tool: "write_file", Allowed: true}}
	}}
	if missing := (agyAdapter{}).unchecked(stdout, files, c); !slices.Equal(missing, []string{"step 4 run_command"}) || taken != 1 {
		t.Errorf("missing %v, taken %d times", missing, taken)
	}
	if kept, _ := files.read(agycli.CheckedFile); string(kept) != string(agycli.EncodeChecked([]agycli.Checked{{Step: 2, Tool: "write_file", Allowed: true}})) {
		t.Errorf("the record kept:\n%s", kept)
	}
	// A container whose hook nothing kept a record of: every call is missing.
	if missing := (agyAdapter{}).unchecked(stdout, files, &Container{}); len(missing) != 2 {
		t.Errorf("no record: %v", missing)
	}
	// On this computer the record is the file the hook wrote.
	if err := files.write(agycli.CheckedFile, forged); err != nil {
		t.Fatal(err)
	}
	if missing := (agyAdapter{}).unchecked(stdout, files, nil); len(missing) != 0 {
		t.Errorf("the hook's file: %v", missing)
	}
	if missing := (agyAdapter{}).unchecked(stdout, runFiles{dir: t.TempDir()}, nil); len(missing) != 2 {
		t.Errorf("no file: %v", missing)
	}
}

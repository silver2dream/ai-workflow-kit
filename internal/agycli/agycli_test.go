package agycli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// The folder awkit gives agy: the hook with this awkit for every tool, an
// agent of each tool level (with finish for an answer of a schema), and agy
// reviewing nothing itself. What already says it is not written again.
func TestPrepare(t *testing.T) {
	dir := t.TempDir()
	// This system's path of an awkit; the hook names it with forward slashes
	// (C:\tools\awkit.exe on Windows, where agy runs the hook's command in
	// PowerShell).
	awkit := filepath.FromSlash("C:/tools/awkit.exe")
	if err := Prepare(dir, awkit); err != nil {
		t.Fatal(err)
	}
	var hooks map[string]struct {
		PreToolUse []struct {
			Matcher string
			Hooks   []struct {
				Type, Command string
				Timeout       int
			}
		}
	}
	data, err := os.ReadFile(filepath.Join(dir, "config", "hooks.json"))
	if err != nil || json.Unmarshal(data, &hooks) != nil {
		t.Fatalf("hooks.json: %v\n%s", err, data)
	}
	h := hooks["awkit-command-policy"].PreToolUse
	if len(hooks) != 1 || len(h) != 1 || h[0].Matcher != "*" || h[0].Hooks[0].Command != `"C:/tools/awkit.exe" guard tool --format agy` || h[0].Hooks[0].Timeout != 30 || h[0].Hooks[0].Type != "command" {
		t.Errorf("hooks.json:\n%s", data)
	}
	settings, _ := os.ReadFile(filepath.Join(dir, "antigravity-cli", "settings.json"))
	var s map[string]any
	if json.Unmarshal(settings, &s) != nil || s["toolPermission"] != "always-proceed" || len(s) != 1 {
		t.Errorf("settings.json:\n%s", settings)
	}
	for agent, tools := range map[string]string{
		"awk-none": "[]", "awk-none-json": "[finish]", "awk-read": "[read_file]", "awk-read-json": "[read_file, finish]",
		"awk-edit": "[read_file, edit_file, write_file]", "awk-shell": "[read_file, edit_file, write_file, run_command]",
		"awk-shell-json": "[read_file, edit_file, write_file, run_command, finish]",
	} {
		data, err := os.ReadFile(filepath.Join(dir, "config", "agents", agent, "agent.md"))
		text := string(data)
		if err != nil || !strings.HasPrefix(text, "---\nname: "+agent+"\n") || !strings.Contains(text, "\ntools: "+tools+"\n") {
			t.Errorf("%s: %v\n%s", agent, err, text)
		}
		if none := strings.HasPrefix(agent, "awk-none"); strings.Contains(text, "excludeDefaultComponents: true") != none {
			t.Errorf("%s: the default components:\n%s", agent, text)
		}
	}

	// Written again with the same awkit, nothing changes; with another, the
	// hook names it.
	hooksFile := filepath.Join(dir, "config", "hooks.json")
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(hooksFile, old, old); err != nil {
		t.Fatal(err)
	}
	if err := Prepare(dir, awkit); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(hooksFile); !st.ModTime().Equal(old) {
		t.Error("a file that says it already was written again")
	}
	if err := Prepare(dir, "/usr/local/bin/awkit"); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(hooksFile); !strings.Contains(string(data), `\"/usr/local/bin/awkit\" guard tool --format agy`) {
		t.Errorf("another awkit:\n%s", data)
	}
	entries, _ := os.ReadDir(filepath.Join(dir, "config"))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".awkit-") {
			t.Errorf("a temporary file is left: %s", e.Name())
		}
	}
	// A folder that cannot be written is said.
	blocked := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocked, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Prepare(blocked, "awkit"); err == nil || !strings.Contains(err.Error(), "awkit's agy folder cannot be written") {
		t.Errorf("a folder that is a file: %v", err)
	}
}

// The folder is the user's configuration folder's awkit/agy, or the one the
// environment names.
func TestDir(t *testing.T) {
	t.Setenv(DirEnv, "")
	dir, err := Dir()
	if base, berr := os.UserConfigDir(); err != nil || berr != nil || dir != filepath.Join(base, "awkit", "agy") {
		t.Errorf("Dir = %q, %v", dir, err)
	}
	other := t.TempDir()
	t.Setenv(DirEnv, other)
	if dir, err := Dir(); err != nil || dir != other {
		t.Errorf("Dir = %q, %v; want %q", dir, err, other)
	}
	// A folder named from where awkit started is that folder wherever agy
	// runs (a role's worktree, or an empty folder of its own).
	t.Chdir(other)
	t.Setenv(DirEnv, "agy-here")
	if dir, err := Dir(); err != nil || dir != filepath.Join(other, "agy-here") {
		t.Errorf("Dir of a relative folder = %q, %v", dir, err)
	}
}

// One run's arguments, and the prompt as agy reads it on standard input.
func TestArgsAndMessage(t *testing.T) {
	got := Args("/home/a/awkit/agy", Agent(AgentRead, true), "gemini-4-neon-high", "high", []byte(`{"type":"object"}`))
	want := []string{"--gemini_dir", "/home/a/awkit/agy", "--input-format", "stream-json", "--output-format", "stream-json", "--agent", "awk-read-json", "--model", "gemini-4-neon-high", "--effort", "high", "--json-schema", `{"type":"object"}`}
	if !slices.Equal(got, want) {
		t.Errorf("Args = %q", got)
	}
	if got := Args("d", Agent(AgentNone, false), "", "", nil); !slices.Equal(got, []string{"--gemini_dir", "d", "--input-format", "stream-json", "--output-format", "stream-json", "--agent", "awk-none"}) {
		t.Errorf("Args with nothing given = %q", got)
	}
	msg := Message("say \"hi\"\nand go")
	var m struct {
		Event   string
		Message struct{ Content string }
	}
	if err := json.Unmarshal(msg, &m); err != nil || m.Event != "user" || m.Message.Content != "say \"hi\"\nand go" || !strings.HasSuffix(string(msg), "}\n") || strings.Count(string(msg), "\n") != 1 {
		t.Errorf("Message = %q (%v)", msg, err)
	}
}

// The result is the last result event; the steps before it, and lines that
// are no event, are passed over.
func TestReadResult(t *testing.T) {
	out := "warning: something\n" +
		`{"event":"init","conversation_id":"abc-123","init":{"agent":"awk-none"}}` + "\n" +
		`{"event":"step_update","step_update":{"step_type":"agent_response"}}` + "\n" +
		`{"event":"result","result":{"conversation_id":"abc-123","status":"SUCCESS","response":"first","usage":{"input_tokens":1}}}` + "\n" +
		`{"event":"result","result":{"conversation_id":"abc-123","status":"SUCCESS","response":"{\"n\":1}\n","structured_output":{"n":1},"num_turns":2,"usage":{"input_tokens":418,"output_tokens":23,"thinking_tokens":21,"cache_read_tokens":7,"total_tokens":441}}}` + "\n" +
		// Another event with a field of that name is not the run's result.
		`{"event":"step_update","result":{"status":"ERROR","response":"a tool's"}}` + "\n"
	r, err := ReadResult([]byte(out))
	if err != nil {
		t.Fatal(err)
	}
	if r.ConversationID != "abc-123" || r.Status != StatusSuccess || r.NumTurns != 2 || string(r.Structured()) != `{"n":1}` || r.Usage.InputTokens != 418 || r.Usage.OutputTokens != 23 || r.Usage.CacheReadTokens != 7 {
		t.Errorf("result: %+v", r)
	}
	if _, err := ReadResult([]byte("Error: secret keyring is locked\n{\"event\":\"init\"}\n")); !errors.Is(err, ErrNoResult) {
		t.Errorf("no result: %v", err)
	}
	none, _ := ReadResult([]byte(`{"event":"result","result":{"status":"SUCCESS","structured_output":null}}`))
	if none.Structured() != nil {
		t.Error("a null structured output is one")
	}
	for raw, said := range map[string]string{
		`"authentication required"`:              "authentication required",
		`{"message":"quota exhausted","code":8}`: "quota exhausted",
		`{"code":8}`:                             `{"code":8}`,
		`null`:                                   "no error said",
		``:                                       "no error said",
	} {
		if got := (Result{Error: json.RawMessage(raw)}).Said(); got != said {
			t.Errorf("Said(%s) = %q, want %q", raw, got, said)
		}
	}
}

// A run's conversation is taken out of the folder; a name that is no
// conversation's touches nothing.
func TestForget(t *testing.T) {
	dir := t.TempDir()
	id := "9af3a302-6e3e-4b5a-be68-82b96e6dca86"
	brain := filepath.Join(dir, "antigravity-cli", "brain", id)
	other := filepath.Join(dir, "antigravity-cli", "brain", "11111111-2222")
	conv := filepath.Join(dir, "antigravity-cli", "conversations", id+".pb")
	for _, p := range []string{filepath.Join(brain, "x"), filepath.Join(other, "x"), conv} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	Forget(dir, id)
	if _, err := os.Stat(brain); !os.IsNotExist(err) {
		t.Error("the brain is kept")
	}
	if _, err := os.Stat(conv); !os.IsNotExist(err) {
		t.Error("the conversation is kept")
	}
	if _, err := os.Stat(other); err != nil {
		t.Error("another conversation was taken out")
	}
	for _, id := range []string{"", "..", "../brain", "*"} {
		Forget(dir, id)
	}
	if _, err := os.Stat(other); err != nil {
		t.Error("a name that is no conversation's took one out")
	}
}

// The options a run needs are looked for in agy's help: --gemini_dir in
// `agy help acp`'s.
func TestMissingIn(t *testing.T) {
	help := "Usage of agy.exe:\n  --agent  Agent\n  --input-format  Input\n  --json-schema  Schema\n  --output-format  Output\n" +
		"Usage: agy.exe acp [flags]\n  --gemini-dir  Path\n  --gemini_dir  Path\n"
	if got := MissingIn(help); len(got) != 0 {
		t.Errorf("missing %v", got)
	}
	if got := MissingIn(strings.Replace(help, "--gemini_dir", "--gemini-dir2", 1)); !slices.Equal(got, []string{"--gemini_dir"}) {
		t.Errorf("without --gemini_dir: %v", got)
	}
	// A word that holds the option is not it.
	if got := MissingIn("--agents --input-formats"); !slices.Contains(got, "--agent") || !slices.Contains(got, "--input-format") {
		t.Errorf("a longer word: %v", got)
	}
	was := helpTextFunc
	t.Cleanup(func() { helpTextFunc = was })
	helpTextFunc = func() string { return help }
	if got := Missing(); len(got) != 0 {
		t.Errorf("Missing = %v", got)
	}
}

// A run's policy goes to the hook in the environment, and comes back as it
// went; branches are a line each.
func TestPolicyEnv(t *testing.T) {
	p := Policy{Role: "implementer", StateRoot: `D:\p`, Protected: []string{"develop", "release/1.0"}, AllowControl: true}
	env := map[string]string{}
	for _, kv := range p.Env() {
		name, value, _ := strings.Cut(kv, "=")
		env[name] = value
	}
	back := PolicyFromEnv(func(name string) string { return env[name] })
	if back.Role != p.Role || back.StateRoot != p.StateRoot || !slices.Equal(back.Protected, p.Protected) || !back.AllowControl {
		t.Errorf("back: %+v from %v", back, env)
	}
	p.AllowControl = false
	if slices.ContainsFunc(p.Env(), func(kv string) bool { return strings.HasPrefix(kv, EnvAllowControl) }) {
		t.Error("allow-control is said when it is not")
	}
	if none := PolicyFromEnv(func(string) string { return "" }); none.Role != "" || len(none.Protected) != 0 || none.AllowControl {
		t.Errorf("no environment: %+v", none)
	}
}

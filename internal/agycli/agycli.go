// Package agycli is the agy CLI (Google Antigravity's coding agent, on
// Gemini's models) as awkit runs it (design.md §5.5, "設計（5.2）"): with a
// folder of awkit's own for its settings (--gemini_dir), an agent of the
// role's tools, a hook that holds every tool call to awkit's command policy,
// the prompt on standard input and the answer read from its last event.
//
// The person's own agy settings (~/.gemini) are not read: their rules,
// skills, plugins, hooks and MCP servers are no part of a run. The login is
// the system's credential store, which the folder does not change.
package agycli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Program is the agy CLI's command.
var Program = "agy"

// DirEnv names a folder in place of awkit's agy folder: for tests, and for a
// person who keeps awkit's files elsewhere.
const DirEnv = "AWKIT_AGY_DIR"

// Dir is awkit's agy folder: the user's configuration folder's awkit/agy,
// beside the egress proxy's.
func Dir() (string, error) {
	if dir := os.Getenv(DirEnv); dir != "" {
		return filepath.Abs(dir)
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("the user's configuration folder cannot be found for awkit's agy folder: %w", err)
	}
	return filepath.Join(base, "awkit", "agy"), nil
}

// The agents of each tool level, by name: what agy gives a run is its
// agent's tools and no other. A "-json" one also has finish, through which
// agy hands in an answer of a schema (--json-schema): without it there is
// no structured answer.
const (
	AgentNone  = "awk-none"
	AgentRead  = "awk-read"
	AgentEdit  = "awk-edit"
	AgentShell = "awk-shell"
	jsonSuffix = "-json"
)

// agentTools are the tools of each agent, in agy's names for them.
var agentTools = map[string][]string{
	AgentNone:  {},
	AgentRead:  {"read_file"},
	AgentEdit:  {"read_file", "edit_file", "write_file"},
	AgentShell: {"read_file", "edit_file", "write_file", "run_command"},
}

// agentWords are what each agent is told it is for.
var agentWords = map[string]string{
	AgentNone:  "Answers from what it is given. It has no tools.",
	AgentRead:  "Reads the files of its workspace and answers. It changes nothing and runs nothing.",
	AgentEdit:  "Reads and changes the files of its workspace. It runs nothing.",
	AgentShell: "Reads and changes the files of its workspace, and runs commands there.",
}

// Agent is the agent of a level, with finish when the answer has a schema.
func Agent(level string, schema bool) string {
	if schema {
		return level + jsonSuffix
	}
	return level
}

// Levels are the agents' levels, from none to the shell.
var Levels = []string{AgentNone, AgentRead, AgentEdit, AgentShell}

// The environment variables the hook reads the run's policy from: each run
// carries its own, while the folder and its hook are shared. A call with no
// role is refused.
const (
	EnvRole         = "AWKIT_GUARD_ROLE"
	EnvStateRoot    = "AWKIT_GUARD_STATE_ROOT"
	EnvAllowControl = "AWKIT_GUARD_ALLOW_CONTROL"
)

// Policy is a run's policy, as its environment gives the hook.
type Policy struct {
	Role         string
	StateRoot    string
	AllowControl bool
}

// Env is the policy as environment variables.
func (p Policy) Env() []string {
	env := []string{EnvRole + "=" + p.Role, EnvStateRoot + "=" + p.StateRoot}
	if p.AllowControl {
		env = append(env, EnvAllowControl+"=1")
	}
	return env
}

// PolicyFromEnv reads a run's policy from the environment.
func PolicyFromEnv(getenv func(string) string) Policy {
	return Policy{Role: getenv(EnvRole), StateRoot: getenv(EnvStateRoot), AllowControl: getenv(EnvAllowControl) == "1"}
}

// HookTimeoutSeconds bounds one check of a tool call.
const HookTimeoutSeconds = 30

// prepareMu keeps one awkit from writing the folder twice at once.
var prepareMu sync.Mutex

// Prepare writes the folder's files: the hook that checks every tool call
// with this awkit (awkit, by its full path), the agents, and the settings
// that leave the checking to the hook. A file that already says it is not
// written again, and one that is written is written whole: runs that start
// meanwhile read the old or the new, never half.
func Prepare(dir, awkit string) error {
	files, err := folderFiles(HookCommand(awkit))
	if err != nil {
		return err
	}
	return writeFolder(dir, files)
}

// writeFolder writes the files of an agy folder, each whole and only when it
// differs.
func writeFolder(dir string, files map[string][]byte) error {
	prepareMu.Lock()
	defer prepareMu.Unlock()
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if err := writeIfChanged(filepath.Join(dir, filepath.FromSlash(name)), files[name]); err != nil {
			return fmt.Errorf("awkit's agy folder cannot be written: %w", err)
		}
	}
	return nil
}

// folderFiles are the folder's files by their paths in it; hook is the
// command that checks every tool call.
func folderFiles(hook string) (map[string][]byte, error) {
	files := map[string][]byte{}
	hooks := map[string]any{
		"awkit-command-policy": map[string]any{
			"PreToolUse": []any{map[string]any{
				"matcher": "*",
				"hooks":   []any{map[string]any{"type": "command", "command": hook, "timeout": HookTimeoutSeconds}},
			}},
		},
	}
	data, err := json.MarshalIndent(hooks, "", "  ")
	if err != nil {
		return nil, err
	}
	files["config/hooks.json"] = append(data, '\n')
	// agy reviews nothing itself: the hook is the one gate.
	files["antigravity-cli/settings.json"] = []byte("{\n  \"toolPermission\": \"always-proceed\"\n}\n")
	for _, level := range Levels {
		for _, schema := range []bool{false, true} {
			name := Agent(level, schema)
			tools := append([]string{}, agentTools[level]...)
			if schema {
				tools = append(tools, "finish")
			}
			var b strings.Builder
			fmt.Fprintf(&b, "---\nname: %s\ndescription: %s\ntools: [%s]\n", name, agentWords[level], strings.Join(tools, ", "))
			if level == AgentNone {
				// No built-in prompt sections or tools: it answers from the
				// prompt it is given, and reads no project's instructions.
				b.WriteString("excludeDefaultComponents: true\n")
			}
			b.WriteString("---\nYou are an agent of awkit's workflow. Do the task you are given, as it says.\n")
			files["config/agents/"+name+"/agent.md"] = []byte(b.String())
		}
	}
	return files, nil
}

// HookCommand is the hook's command line: this awkit, by its full path, so
// that the check does not depend on which awkit, if any, is first on PATH.
func HookCommand(awkit string) string {
	return `"` + filepath.ToSlash(awkit) + `" guard tool --format agy`
}

func writeIfChanged(path string, data []byte) error {
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".awkit-*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}

// Args are the arguments of one run: awkit's folder, the prompt as one
// message on standard input, the events of the run on standard output, the
// agent, and the model, effort and schema it was given.
func Args(dir, agent, model, effort string, schema []byte) []string {
	args := []string{"--gemini_dir", dir, "--input-format", "stream-json", "--output-format", "stream-json", "--agent", agent}
	if model != "" {
		args = append(args, "--model", model)
	}
	if effort != "" {
		args = append(args, "--effort", effort)
	}
	if len(schema) > 0 {
		args = append(args, "--json-schema", string(schema))
	}
	return args
}

// Message is the prompt as the one message agy reads on standard input.
func Message(prompt string) []byte {
	data, _ := json.Marshal(map[string]any{"event": "user", "message": map[string]any{"content": prompt}})
	return append(data, '\n')
}

// Result is what agy's last event says of the run.
type Result struct {
	ConversationID   string          `json:"conversation_id"`
	Status           string          `json:"status"`
	Response         string          `json:"response"`
	Error            json.RawMessage `json:"error"`
	StructuredOutput json.RawMessage `json:"structured_output"`
	NumTurns         int             `json:"num_turns"`
	Usage            struct {
		InputTokens  int `json:"input_tokens"`
		OutputTokens int `json:"output_tokens"`
		// CacheReadTokens are counted apart from InputTokens; OutputTokens
		// has the thinking in it.
		CacheReadTokens int `json:"cache_read_tokens"`
	} `json:"usage"`
}

// StatusSuccess is the status of a run that answered.
const StatusSuccess = "SUCCESS"

// Said is what the result says went wrong: its error, or its status.
func (r Result) Said() string {
	var text string
	if json.Unmarshal(r.Error, &text) == nil && strings.TrimSpace(text) != "" {
		return strings.TrimSpace(text)
	}
	var obj struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(r.Error, &obj) == nil && obj.Message != "" {
		return obj.Message
	}
	if len(r.Error) > 0 && string(r.Error) != "null" {
		return string(r.Error)
	}
	return "no error said"
}

// Structured is the answer of a schema, when it has one.
func (r Result) Structured() json.RawMessage {
	if len(r.StructuredOutput) == 0 || string(r.StructuredOutput) == "null" {
		return nil
	}
	return r.StructuredOutput
}

// Thinking is how many of a run's output tokens were thinking: what each of
// its answering steps says it thought, added up. False when no step said.
func Thinking(stdout []byte) (int, bool) {
	total, said := 0, false
	for _, line := range bytes.Split(stdout, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		var event struct {
			Event string `json:"event"`
			Step  *struct {
				Type  string `json:"step_type"`
				State string `json:"state"`
				Usage *struct {
					Thinking *int `json:"thinking_tokens"`
				} `json:"usage"`
			} `json:"step_update"`
		}
		if json.Unmarshal(line, &event) != nil || event.Event != "step_update" || event.Step == nil {
			continue
		}
		if s := event.Step; s.Type == "agent_response" && s.State == "DONE" && s.Usage != nil && s.Usage.Thinking != nil {
			total += *s.Usage.Thinking
			said = true
		}
	}
	return total, said
}

// ErrNoResult is a run whose events end with no result.
var ErrNoResult = errors.New("agy ended with no result")

// ReadResult reads the run's result from its events: the last "result"
// event of standard output.
func ReadResult(stdout []byte) (Result, error) {
	var last *Result
	for _, line := range bytes.Split(stdout, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		var event struct {
			Event  string `json:"event"`
			Result *Result
		}
		if json.Unmarshal(line, &event) != nil || event.Event != "result" || event.Result == nil {
			continue
		}
		last = event.Result
	}
	if last == nil {
		return Result{}, ErrNoResult
	}
	return *last, nil
}

// conversationID is what a conversation of agy is named by.
var conversationID = regexp.MustCompile(`^[0-9a-fA-F-]{8,64}$`)

// Forget takes a run's conversation out of the folder: a run keeps no
// transcript, as Claude Code's keeps no session.
func Forget(dir, id string) {
	if !conversationID.MatchString(id) {
		return
	}
	data := filepath.Join(dir, "antigravity-cli")
	os.RemoveAll(filepath.Join(data, "brain", id))
	if matches, err := filepath.Glob(filepath.Join(data, "conversations", id+"*")); err == nil {
		for _, m := range matches {
			os.RemoveAll(m)
		}
	}
}

// The options a run needs of agy. --gemini_dir is named by `agy help acp`
// alone, and taken by every mode.
var (
	runOptions    = []string{"--input-format", "--output-format", "--json-schema", "--agent"}
	folderOptions = []string{"--gemini_dir"}
)

var (
	helpOnce sync.Once
	helpText string
)

// helpTextFunc is `agy --help` and `agy help acp`, read once a process. A
// variable, so tests can give their own.
var helpTextFunc = func() string {
	helpOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		var b strings.Builder
		for _, args := range [][]string{{"--help"}, {"help", "acp"}} {
			out, _ := exec.CommandContext(ctx, Program, args...).CombinedOutput()
			b.Write(out)
			b.WriteByte('\n')
		}
		helpText = b.String()
	})
	return helpText
}

// Missing are the options this computer's agy lacks of those a run needs:
// none means it can be held to a role's settings.
func Missing() []string {
	return MissingIn(helpTextFunc())
}

// MissingIn are the options a help text of agy lacks.
func MissingIn(help string) []string {
	var missing []string
	for _, option := range append(append([]string{}, runOptions...), folderOptions...) {
		if !regexp.MustCompile(`(^|\s)` + regexp.QuoteMeta(option) + `(\s|=|,|$)`).MatchString(help) {
			missing = append(missing, option)
		}
	}
	return missing
}

// Efforts are the efforts agy takes (--effort); a model may take fewer.
var Efforts = []string{"low", "medium", "high", "xhigh", "max"}

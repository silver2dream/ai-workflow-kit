package agycli

import (
	"bytes"
	"encoding/json"
	"os"
	"time"
)

// agy in an agent's container (design.md §5.5, "設計（5.2b）"): the folder it
// is given there, with a placeholder for its login and a hook that asks this
// computer's command policy through the egress proxy.

// ContainerDir is where a container has its agy folder.
const ContainerDir = "/awkit/agy"

// containerHook is the hook's script in the container's folder, and
// ContainerHookCommand how agy runs it there: on the Node the agent image
// has.
const (
	containerHook        = "hook.js"
	ContainerHookCommand = "node " + ContainerDir + "/" + containerHook
)

// LoginFile is where agy keeps its login in its folder when it is told to
// keep it in a file (ForceFileLogin), which a container's agy is: there is
// no credential store there.
const (
	LoginFile      = "antigravity-cli/antigravity-oauth-token"
	ForceFileLogin = "AGY_CLI_FORCE_FILE_TOKEN_STORAGE"
)

// ContainerReadOnly are the files and folders of a container's agy folder
// the container may not change: what holds its tool calls to the command
// policy, and what it may do. agy writes the rest of the folder (its
// conversations, its log).
var ContainerReadOnly = []string{containerHook, "config/hooks.json", "config/agents", "antigravity-cli/settings.json"}

// PrepareContainer writes the agy folder of one container in dir: the agents
// and settings of Prepare, the hook that asks this computer (RemoteHookScript),
// and a login that is a placeholder: its tokens are the word placeholder, and
// it expires a year from now, so that agy never tries to renew it there.
func PrepareContainer(dir, placeholder string, now time.Time) error {
	files, err := folderFiles(ContainerHookCommand)
	if err != nil {
		return err
	}
	files[containerHook] = []byte(RemoteHookScript)
	login, err := json.Marshal(map[string]any{
		"token": map[string]any{
			"access_token": placeholder, "token_type": "Bearer", "refresh_token": placeholder,
			"expiry": now.Add(365 * 24 * time.Hour).UTC().Format(time.RFC3339),
		},
		"auth_method":    "consumer",
		"id_token_email": "placeholder@awkit.invalid",
	})
	if err != nil {
		return err
	}
	files[LoginFile] = append(login, '\n')
	return writeFolder(dir, files)
}

// ContainerEnv is what a container's agy is told besides the proxy: to keep
// its login in its folder's file, to trust the proxy's authority (ca, as the
// container has it), and not to update itself.
func ContainerEnv(ca string) []string {
	return []string{ForceFileLogin + "=1", "AGY_CA_CERT=" + ca, "AGY_CLI_DISABLE_AUTO_UPDATE=true"}
}

// RemoteHookScript is the hook a container's agy runs before each tool
// call: it sends the call it is given to the egress proxy at egress:3128
// (egress.HookPath), whose session checks it with the dispatch's policy, and
// answers as agy reads a hook: {"decision": "allow"} or a deny with the
// reason, always with exit status 0. A call whose check cannot be reached,
// does not answer or fails is denied: agy lets a call through when its hook
// fails, so the script must not. It runs on the Node the agent image has for
// the CLIs, and asks the relay directly: the proxy variables are not for it.
const RemoteHookScript = `"use strict";
const http = require("http");
let said = false;
const answer = (decision, reason) => {
  if (said) return;
  said = true;
  const out = { decision };
  if (reason) out.reason = "AWK guard: " + reason;
  process.stdout.write(JSON.stringify(out) + "\n", () => process.exit(0));
};
const refuse = (reason) => answer("deny", reason);
process.on("uncaughtException", () => refuse("the check failed, so the call is not allowed"));
let input = "";
process.stdin.setEncoding("utf8");
process.stdin.on("data", (chunk) => { input += chunk; });
process.stdin.on("end", () => {
  const req = http.request({ host: "egress", port: 3128, path: "/awkit/hook", method: "POST",
    headers: { "Content-Type": "application/json", "Content-Length": Buffer.byteLength(input) }, timeout: 25000 }, (res) => {
    let body = "";
    res.setEncoding("utf8");
    res.on("data", (chunk) => { body += chunk; });
    res.on("end", () => {
      let checked;
      try { checked = JSON.parse(body); } catch (e) { return refuse("the check did not answer, so the call is not allowed"); }
      if (res.statusCode === 200 && checked && checked.allow === true) return answer("allow");
      refuse((checked && checked.reason) || "the call is not allowed");
    });
  });
  req.on("timeout", () => req.destroy(new Error("timeout")));
  req.on("error", () => refuse("the check cannot be reached, so the call is not allowed"));
  req.end(input);
});
`

// The record of the tool calls of a run the command policy was asked about
// (design.md §5.5, 5.2b): agy runs its hook only while its service's
// experiments say so, and lets a call through when the hook fails, so a run
// is held to it after the fact. Every tool step agy's output names must
// have its line here, or the run is not kept.
const (
	// CheckedFile is the record, in the run's files.
	CheckedFile = "agy-checked.jsonl"
	// EnvChecked names the record to the hook of an agy on this computer.
	EnvChecked = "AWKIT_GUARD_CHECKED"
)

// Checked is one tool call the policy was asked about: its step in the
// conversation, the tool, whether it was allowed and why not, and its input
// as the record of model calls keeps it (picked and masked, package calls):
// agy says a tool's input to its hook alone.
type Checked struct {
	Step    int               `json:"step"`
	Tool    string            `json:"tool"`
	Allowed bool              `json:"allowed"`
	Why     string            `json:"why,omitempty"`
	Input   map[string]string `json:"input,omitempty"`
}

// AppendChecked adds a call to the record at path.
func AppendChecked(path string, c Checked) error {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(EncodeChecked([]Checked{c}))
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return err
}

// EncodeChecked is a record of calls, a line each.
func EncodeChecked(calls []Checked) []byte {
	var b bytes.Buffer
	for _, c := range calls {
		line, _ := json.Marshal(c)
		b.Write(line)
		b.WriteByte('\n')
	}
	return b.Bytes()
}

// ReadChecked reads a record; a line that is not one is no call.
func ReadChecked(data []byte) []Checked {
	var calls []Checked
	for _, line := range bytes.Split(data, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		var c Checked
		if json.Unmarshal(line, &c) == nil && c.Tool != "" {
			calls = append(calls, c)
		}
	}
	return calls
}

// ToolStep is a tool call agy's output names: its step and its tool.
type ToolStep struct {
	Step int
	Tool string
}

// ToolSteps are the tool calls of a run, as its events on standard output
// name them: each step once, in the order they came.
func ToolSteps(stdout []byte) []ToolStep {
	var steps []ToolStep
	seen := map[ToolStep]bool{}
	for _, line := range bytes.Split(stdout, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		var event struct {
			Event string `json:"event"`
			Step  *struct {
				Type  string `json:"step_type"`
				Index int    `json:"step_index"`
				Tool  string `json:"tool_name"`
			} `json:"step_update"`
		}
		if json.Unmarshal(line, &event) != nil || event.Event != "step_update" || event.Step == nil || event.Step.Type != "tool" || event.Step.Tool == "" {
			continue
		}
		step := ToolStep{Step: event.Step.Index, Tool: event.Step.Tool}
		if !seen[step] {
			seen[step] = true
			steps = append(steps, step)
		}
	}
	return steps
}

// Unchecked are the steps the record has no line of. exempt says which tools
// need none: the ones that read and write nothing, which the policy lets
// through whatever they say.
func Unchecked(steps []ToolStep, checked []Checked, exempt func(tool string) bool) []ToolStep {
	have := map[ToolStep]bool{}
	for _, c := range checked {
		have[ToolStep{Step: c.Step, Tool: c.Tool}] = true
	}
	var missing []ToolStep
	for _, s := range steps {
		if !have[s] && (exempt == nil || !exempt(s.Tool)) {
			missing = append(missing, s)
		}
	}
	return missing
}

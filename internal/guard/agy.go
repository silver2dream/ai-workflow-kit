package guard

import (
	"context"
	"encoding/json"
	"strings"
)

// agy's tool calls (design.md §5.5, "設計（5.2）") come to the command policy
// in agy's own names and arguments: a PreToolUse hook of agy is told
// toolCall{name, args}. They are read as the policy reads Claude Code's:
// a command as a shell's, a read and a write by the paths they name, the
// answer and the plan's steps as nothing to check. A tool the policy does not
// know is refused.

// agyRead are agy's tools that read files or folders.
var agyRead = map[string]bool{
	"read_file": true, "view_file": true, "list_dir": true, "grep_search": true, "find_by_name": true,
	"view_file_outline": true, "view_code_item": true, "codebase_search": true,
}

// agyWrite are agy's tools that write a file.
var agyWrite = map[string]bool{
	"write_file": true, "write_to_file": true, "edit_file": true, "replace_file_content": true,
	"multi_replace_file_content": true, "sed_file": true, "notebook_edit": true,
}

// agyAside are agy's tools that read and write nothing: the answer of a
// schema (finish), the plan's steps, and the commands already running
// (each was checked as it started).
var agyAside = map[string]string{
	"finish":             "StructuredOutput",
	"update_steps":       "TodoWrite",
	"manage_task":        "BashOutput",
	"command_status":     "BashOutput",
	"send_command_input": "BashOutput",
	"wait":               "BashOutput",
	"wait_5_seconds":     "BashOutput",
}

// agyNetwork are agy's tools that reach the web.
func agyNetwork(name string) bool {
	switch name {
	case "search_web", "read_url_content", "open_browser_url", "read_browser_page", "list_browser_pages",
		"execute_browser_javascript", "capture_browser_screenshot", "capture_browser_console_logs", "click_browser_pixel":
		return true
	}
	return strings.HasPrefix(name, "browser_")
}

// agyPathKeys are the arguments that name the file an agy tool writes.
var agyPathKeys = []string{"Path", "TargetFile", "AbsolutePath", "FilePath", "File", "path", "file_path"}

// AgyCall is an agy tool call as the policy reads a call. windows says the
// host is Windows, where agy runs a command in PowerShell.
func AgyCall(name string, args map[string]any, cwd string, windows bool) ToolCall {
	switch {
	case name == "run_command":
		shell := "Bash"
		if windows {
			shell = "PowerShell"
		}
		command, _ := args["CommandLine"].(string)
		return ToolCall{Tool: shell, Input: map[string]any{"command": command}, Cwd: cwd}
	case agyRead[name]:
		return ToolCall{Tool: agyReadTool, Input: args, Cwd: cwd}
	case agyWrite[name]:
		path := ""
		for _, key := range agyPathKeys {
			if v, ok := args[key].(string); ok && strings.TrimSpace(v) != "" {
				path = v
				break
			}
		}
		return ToolCall{Tool: agyWriteTool, Input: map[string]any{"file_path": path}, Cwd: cwd}
	case agyNetwork(name):
		return ToolCall{Tool: "WebFetch", Input: args, Cwd: cwd}
	}
	if tool, ok := agyAside[name]; ok {
		return ToolCall{Tool: tool, Input: args, Cwd: cwd}
	}
	return ToolCall{Tool: "agy " + name, Input: args, Cwd: cwd}
}

// The policy's names for agy's reads and writes: a read is checked by every
// path its arguments name, a write by the one it writes.
const (
	agyReadTool  = "agy-read"
	agyWriteTool = "agy-write"
)

// stringsOf are the texts in a tool call's arguments, however deep.
func stringsOf(v any) []string {
	switch v := v.(type) {
	case string:
		return []string{v}
	case []any:
		var out []string
		for _, item := range v {
			out = append(out, stringsOf(item)...)
		}
		return out
	case map[string]any:
		var out []string
		for _, item := range v {
			out = append(out, stringsOf(item)...)
		}
		return out
	}
	return nil
}

// AgyHookInput is what agy gives a PreToolUse hook on standard input: the
// call, where it is made, and its step in the conversation, which agy's
// output names too.
type AgyHookInput struct {
	ToolCall struct {
		Name string         `json:"name"`
		Args map[string]any `json:"args"`
	} `json:"toolCall"`
	Cwd  string `json:"cwd"`
	Step int    `json:"stepIdx"`
}

// AnswerAgy is what the policy says of the tool call an agy hook was given,
// and the call as it was read. windows says agy runs its commands in
// PowerShell there. A call that cannot be read is refused: the check cannot
// tell it is allowed.
func (p Policy) AnswerAgy(input []byte, windows bool) (Verdict, AgyHookInput) {
	var in AgyHookInput
	if err := json.Unmarshal(input, &in); err != nil || in.ToolCall.Name == "" {
		return Verdict{Result: Block, Class: Security, Stage: StageTool, Rule: PolicyVersion + "#unreadable", Source: p.Role,
			Reason: "the call cannot be read, so it is not allowed"}, AgyHookInput{}
	}
	call := AgyCall(in.ToolCall.Name, in.ToolCall.Args, in.Cwd, windows)
	for _, v := range ToolChecks(p).Run(context.Background(), &Subject{Stage: StageTool, Call: &call}) {
		if v.Result != Pass {
			v.Source = p.Role + " agy " + in.ToolCall.Name
			return v, in
		}
	}
	return allow(), in
}

// AgyUnchecked says whether a tool of agy's needs no check of its own to
// have been made: the ones that read and write nothing (the answer, the
// plan's steps, the commands already running), which the policy lets through
// whatever they say. Every other tool call of a run must have been asked of
// the policy (design.md §5.5, 5.2b).
func AgyUnchecked(tool string) bool {
	_, aside := agyAside[tool]
	return aside
}

// UncheckedRule is the rule of a run whose tool calls were not all asked of
// the command policy.
const UncheckedRule = PolicyVersion + "#unchecked"

package guard

import (
	"strings"
	"testing"
)

// agy's tool calls, as a run of agy 1.5.25 gave them to its hook, are held to
// the policy as Claude Code's are: a command as the shell's it runs in, a read
// by every path it names, a write by the file it writes; the answer, the plan
// and the commands already running are nothing to check; the web, and what
// the policy does not know, are refused (design.md §5.5, "設計（5.2）").
func TestPolicy_AgyCalls(t *testing.T) {
	p := Policy{Role: RoleImplementer, Protected: []string{"develop"}}
	check := func(name string, args map[string]any, windows bool) Verdict {
		return p.Check(AgyCall(name, args, `D:\work\issue-7`, windows))
	}
	for _, c := range []struct {
		why     string
		name    string
		args    map[string]any
		windows bool
		rule    string // "" is let through
	}{
		{"a command", "run_command", map[string]any{"CommandLine": "go test ./...", "WaitMsBeforeAsync": 5000.0}, false, ""},
		{"a command in PowerShell", "run_command", map[string]any{"CommandLine": "Get-ChildItem -Force"}, true, ""},
		{"a push", "run_command", map[string]any{"CommandLine": "git push origin develop"}, false, "git-push"},
		{"the web from a command", "run_command", map[string]any{"CommandLine": "curl https://example.com"}, false, "network"},
		{"the environment in PowerShell", "run_command", map[string]any{"CommandLine": "Get-ChildItem env:"}, true, "environment"},
		{"a command that names awkit's agy folder", "run_command", map[string]any{"CommandLine": `Set-Content C:\Users\a\AppData\Roaming\awkit\agy\config\hooks.json "{}"`}, true, "agent-settings"},
		{"a read", "read_file", map[string]any{"Path": `D:\work\issue-7\main.go`}, false, ""},
		{"a read of a credential", "read_file", map[string]any{"Path": `C:\Users\a\.ssh\id_rsa`}, false, "credentials"},
		{"a read of agy's login", "view_file", map[string]any{"AbsolutePath": `C:\Users\a\.gemini\oauth_creds.json`}, false, "credentials"},
		{"a search under a credential's folder", "grep_search", map[string]any{"SearchPath": "/home/a/.aws", "Query": "key"}, false, "credentials"},
		{"a search of folders, one a credential's", "codebase_search", map[string]any{"Query": "key", "TargetDirectories": []any{`D:\work\issue-7`, `C:\Users\a\.ssh`}}, false, "credentials"},
		{"a command whose word, unquoted, names awkit's agy folder", "run_command", map[string]any{"CommandLine": `cat ~/.config/awkit/"agy"/config/hooks.json`}, false, "agent-settings"},
		{"a listing", "list_dir", map[string]any{"DirectoryPath": `D:\work\issue-7`}, false, ""},
		{"a write", "write_file", map[string]any{"Path": `D:\work\issue-7\b.txt`, "Content": "x", "Overwrite": true}, false, ""},
		{"an edit", "edit_file", map[string]any{"Path": `D:\work\issue-7\a.go`, "Target": "a", "Replacement": "b"}, false, ""},
		{"edits", "edit_file", map[string]any{"Path": `D:\work\issue-7\a.go`, "Edits": []any{map[string]any{"Target": "a", "Replacement": "b"}}}, false, ""},
		{"a write to git's files", "write_file", map[string]any{"Path": `D:\work\issue-7\.git\config`}, false, "git-files"},
		{"a write to the workflow's files", "edit_file", map[string]any{"Path": `D:\work\issue-7\.ai\config.yaml`}, false, "control-files"},
		{"a write to agy's project folder", "write_file", map[string]any{"Path": `D:\work\issue-7\.agents\hooks.json`}, false, "control-files"},
		{"a write to a project's .gemini", "write_file", map[string]any{"Path": `D:\work\issue-7\.gemini\settings.json`}, false, "control-files"},
		{"a write to awkit's agy folder", "write_to_file", map[string]any{"TargetFile": `C:\Users\a\AppData\Roaming\awkit\agy\config\agents\awk-shell\agent.md`}, false, "agent-settings"},
		{"a write that names no file", "write_file", map[string]any{"Content": "x"}, false, "unread"},
		{"the answer", "finish", map[string]any{"count": 4.0}, false, ""},
		{"the plan", "update_steps", map[string]any{"steps": []any{}}, false, ""},
		{"a running command", "manage_task", map[string]any{}, false, ""},
		{"the web", "search_web", map[string]any{"query": "x"}, false, "network"},
		{"a page", "read_url_content", map[string]any{"Url": "https://example.com"}, false, "network"},
		{"the browser", "browser_click_element", map[string]any{}, false, "network"},
		{"a subagent", "invoke_subagent", map[string]any{}, false, "tool"},
		{"an MCP tool", "call_mcp_tool", map[string]any{}, false, "tool"},
	} {
		v := check(c.name, c.args, c.windows)
		switch {
		case c.rule == "" && v.Result == Block:
			t.Errorf("%s: refused: %s", c.why, v.Reason)
		case c.rule != "" && (v.Result != Block || !strings.HasSuffix(v.Rule, "#"+c.rule)):
			t.Errorf("%s: %+v, want %s", c.why, v, c.rule)
		}
	}
	// A write to the workflow's files is let through where the ticket
	// allows it; awkit's agy folder never is.
	allowed := Policy{Role: RoleImplementer, AllowControl: true}
	if v := allowed.Check(AgyCall("write_file", map[string]any{"Path": `D:\w\.agents\rules\a.md`}, "", false)); v.Result == Block {
		t.Errorf("allowed control: %+v", v)
	}
	if v := allowed.Check(AgyCall("write_file", map[string]any{"Path": "/home/a/.config/awkit/agy/config/hooks.json"}, "", false)); v.Result != Block {
		t.Errorf("awkit's agy folder with control allowed: %+v", v)
	}
	// The shell of a command follows the host.
	if AgyCall("run_command", map[string]any{"CommandLine": "ls"}, "", true).Tool != "PowerShell" || AgyCall("run_command", nil, "", false).Tool != "Bash" {
		t.Error("the shell of a command")
	}
}

// The policy's answer to the call agy's hook is given, and the call as it
// was read: its tool and its step, which the run is held to after (design.md
// §5.5, 5.2b). A call that cannot be read is refused, and is no call.
func TestPolicy_AnswerAgy(t *testing.T) {
	p := Policy{Role: RoleImplementer, Protected: []string{"develop"}}
	v, in := p.AnswerAgy([]byte(`{"toolCall":{"id":"call_1","name":"run_command","args":{"CommandLine":"git push origin develop"}},"cwd":"/work","stepIdx":4,"hookEventName":"PreToolUse"}`), false)
	if v.Result != Block || !strings.HasSuffix(v.Rule, "#git-push") || v.Source != "implementer agy run_command" {
		t.Errorf("a push: %+v", v)
	}
	if in.ToolCall.Name != "run_command" || in.Step != 4 || in.Cwd != "/work" || in.ToolCall.Args["CommandLine"] != "git push origin develop" {
		t.Errorf("the call as read: %+v", in)
	}
	v, in = p.AnswerAgy([]byte(`{"toolCall":{"name":"write_file","args":{"Path":"/work/a.go","Content":"x"}},"cwd":"/work","stepIdx":2}`), false)
	if v.Result == Block || in.ToolCall.Name != "write_file" || in.Step != 2 {
		t.Errorf("a write: %+v, %+v", v, in)
	}
	// The command is read as the shell's it runs in: on Windows, PowerShell.
	for _, windows := range []bool{true, false} {
		if v, _ := p.AnswerAgy([]byte(`{"toolCall":{"name":"run_command","args":{"CommandLine":"go test ./..."}}}`), windows); v.Result == Block {
			t.Errorf("a command (windows %v): %+v", windows, v)
		}
	}
	for _, input := range []string{"", "not json", `{"toolCall":{}}`, `{"toolCall":{"name":""},"stepIdx":3}`} {
		v, in := p.AnswerAgy([]byte(input), false)
		if v.Result != Block || !strings.HasSuffix(v.Rule, "#unreadable") || v.Source != RoleImplementer || in.ToolCall.Name != "" || in.Step != 0 {
			t.Errorf("%q: %+v, %+v", input, v, in)
		}
	}
	// The tools that read and write nothing need no check of their own.
	for _, tool := range []string{"finish", "update_steps", "manage_task", "command_status", "send_command_input", "wait"} {
		if !AgyUnchecked(tool) {
			t.Errorf("%s needs a check", tool)
		}
	}
	for _, tool := range []string{"run_command", "read_file", "write_file", "edit_file", "search_web", "invoke_subagent", "a_new_tool", ""} {
		if AgyUnchecked(tool) {
			t.Errorf("%s needs no check", tool)
		}
	}
	if UncheckedRule != "tool-policy/1#unchecked" {
		t.Errorf("UncheckedRule = %q", UncheckedRule)
	}
}

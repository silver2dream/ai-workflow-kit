package agent

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"

	modelcalls "github.com/silver2dream/ai-workflow-kit/internal/calls"
	"github.com/silver2dream/ai-workflow-kit/internal/claudecli"
	"github.com/silver2dream/ai-workflow-kit/internal/guard"
)

// claudeAdapter runs the Claude Code CLI: one `claude --print` with the
// settings the runtime writes for the run and no others (not the person's,
// not the project's), the tools of the role's level and no more, every tool
// call held to the command policy by a PreToolUse hook, nothing asked, no
// session kept, and what it does said as it does it (its events, the last of
// them its result): the tools it uses go on the record of model calls as it
// uses them.
type claudeAdapter struct{}

// What is asked of the claude CLI and of this awkit: variables for tests.
var (
	claudeProgram   = "claude"
	claudeSupports  = claudecli.Supports
	claudeMentions  = claudecli.Mentions
	claudeAtLeast   = claudecli.AtLeast
	awkitExecutable = os.Executable
)

// claudeTools are the tools of each level. A name this CLI does not have is
// passed over by it.
var claudeTools = map[Tools][]string{
	NoTools:    {},
	ReadTools:  {"Read", "Grep", "Glob", "LS"},
	EditTools:  {"Read", "Grep", "Glob", "LS", "Edit", "Write", "MultiEdit", "NotebookEdit", "TodoWrite"},
	ShellTools: {"Read", "Grep", "Glob", "LS", "Edit", "Write", "MultiEdit", "NotebookEdit", "TodoWrite", "Bash", "PowerShell", "BashOutput", "KillShell"},
}

// claudeDenied are refused by the CLI itself, before the hook.
var claudeDenied = map[Tools][]string{
	ShellTools: {"WebFetch", "WebSearch", "Bash(gh:*)", "Bash(git push:*)", "Bash(curl:*)", "Bash(wget:*)"},
}

func (claudeAdapter) prepare(env Envelope, files runFiles) (invocation, error) {
	p := env.Profile
	var missing, unenforced []string
	for _, option := range []string{"--output-format", "--verbose", "--settings", "--setting-sources", "--tools"} {
		if !env.claudeSupports(option) {
			missing = append(missing, option)
		}
	}
	if !env.claudeMentions("dontAsk") {
		missing = append(missing, "the dontAsk permission mode")
	}
	if len(missing) > 0 {
		return invocation{}, fmt.Errorf("this claude CLI cannot be held to the %s's settings (it lacks %s): update Claude Code", p.Role, strings.Join(missing, ", "))
	}

	tools := claudeTools[p.Tools]
	settings := map[string]any{
		"permissions": map[string]any{"allow": tools, "deny": append([]string{"WebFetch", "WebSearch"}, claudeDenied[p.Tools]...)},
	}
	if p.Tools != NoTools {
		hook, err := policyHook(env)
		if env.Container != nil {
			// In a container the hook asks the host, through the proxy.
			script := files.path("hook.js")
			if err := files.write("hook.js", []byte(guard.RemoteHookScript)); err != nil {
				return invocation{}, err
			}
			hook, err = guard.Hook{Remote: files.inside(env, script)}, nil
		}
		if err != nil {
			return invocation{}, err
		}
		block := env.claudeAtLeast(2, 1, 295)
		if !block {
			unenforced = append(unenforced, "a command-policy check that fails or times out lets the call through (Claude Code before 2.1.295)")
		}
		settings["hooks"] = map[string]any{"PreToolUse": []any{hook.PreToolUse(block)}}
	}
	data, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return invocation{}, err
	}
	settingsFile := files.path("claude-settings.json")
	if err := files.write("claude-settings.json", data); err != nil {
		return invocation{}, err
	}

	args := append([]string{"--print"}, claudecli.StreamArgs...)
	if p.Model != "" {
		args = append(args, "--model", p.Model)
	}
	if p.Effort != "" {
		if env.claudeSupports("--effort") {
			args = append(args, "--effort", p.Effort)
		} else {
			unenforced = append(unenforced, "effort "+p.Effort+" (no --effort)")
		}
	}
	args = append(args, "--settings", settingsFile, "--setting-sources", "")
	if env.claudeSupports("--strict-mcp-config") {
		args = append(args, "--strict-mcp-config")
	} else {
		unenforced = append(unenforced, "MCP servers outside the run's settings (no --strict-mcp-config)")
	}
	args = append(args, "--permission-mode", "dontAsk", "--tools", strings.Join(tools, ","))
	if env.claudeSupports("--no-session-persistence") {
		args = append(args, "--no-session-persistence")
	}
	if p.USD > 0 {
		if env.claudeSupports("--max-budget-usd") {
			args = append(args, "--max-budget-usd", strconv.FormatFloat(p.USD, 'f', -1, 64))
		} else {
			unenforced = append(unenforced, "the spend limit while it runs (no --max-budget-usd): checked after the run")
		}
	}
	prompt := env.Prompt
	if env.Schema != nil {
		if env.claudeSupports("--json-schema") {
			args = append(args, "--json-schema", string(compact(env.Schema)))
		} else {
			unenforced = append(unenforced, "the answer's schema in the CLI (no --json-schema): checked by the runtime")
			prompt += "\n\nAnswer with only a JSON value that matches this JSON Schema:\n" + string(env.Schema)
		}
	}
	return invocation{program: claudeProgram, args: args, stdin: prompt, settings: data, unenforced: unenforced}, nil
}

// policyHook is the command-policy hook: this awkit's `guard tool`, or the
// one the envelope names, with the role's policy, the project, and its
// branches.
func policyHook(env Envelope) (guard.Hook, error) {
	exe := env.Awkit
	if exe == "" {
		self, err := awkitExecutable()
		if err != nil {
			return guard.Hook{}, fmt.Errorf("awkit cannot find itself for the command-policy hook: %w", err)
		}
		exe = self
	}
	return guard.Hook{Awkit: exe, Role: env.Profile.guardRole(), StateRoot: env.StateRoot, AllowControl: env.AllowControl}, nil
}

// parse reads the run's result, the last of its events, and how its time
// went. The events are kept in events.jsonl and the result in answer.json,
// as it was kept before the CLI said its events.
func (claudeAdapter) parse(stdout, stderr []byte, files runFiles) (answer, error) {
	_ = files.write("events.jsonl", stdout)
	stream, err := claudecli.ReadStream(stdout)
	if err != nil {
		return answer{}, fmt.Errorf("the claude CLI did not answer with its result: %s", head(stdout, stderr))
	}
	r := stream.Result
	if raw := resultLine(stream); raw != nil {
		_ = files.write("answer.json", raw)
	}
	a := answer{
		text: r.Result,
		usage: Usage{
			Turns: r.NumTurns, InputTokens: r.Usage.InputTokens + r.Usage.CacheCreationTokens,
			CachedTokens: r.Usage.CacheReadTokens, OutputTokens: r.Usage.OutputTokens, CostUSD: r.TotalCostUSD,
		},
		denials: len(r.PermissionDenials),
	}
	if n, ok := r.Thinking(); ok {
		a.thinking = &n
	}
	if ph := stream.Phases; ph.Known {
		a.phases = &modelcalls.Phases{Thinking: &ph.Thinking, Writing: &ph.Writing, Tools: &ph.Tools}
	}
	if len(r.StructuredOutput) > 0 && string(r.StructuredOutput) != "null" {
		a.output = r.StructuredOutput
	}
	switch {
	case strings.Contains(r.Subtype, "budget"):
		a.budget = true
	case r.IsError || (r.Subtype != "" && r.Subtype != "success"):
		a.failed = fmt.Sprintf("the claude CLI ended with %s: %s", r.Subtype, strings.TrimSpace(r.Result))
	}
	return a, nil
}

// resultLine is the result's own line, as the CLI wrote it.
func resultLine(s claudecli.Stream) []byte {
	for i := len(s.Events) - 1; i >= 0; i-- {
		if s.Events[i].Type == "result" {
			return append(s.Events[i].Raw(), '\n')
		}
	}
	return nil
}

// head is the start of what a CLI said, for an error about it.
func head(stdout, stderr []byte) string {
	said := strings.TrimSpace(string(stdout))
	if said == "" {
		said = strings.TrimSpace(string(stderr))
	}
	if r := []rune(said); len(r) > 300 {
		said = string(r[:300]) + "…"
	}
	if said == "" {
		return "nothing"
	}
	return said
}

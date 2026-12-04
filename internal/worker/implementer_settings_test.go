package worker

import (
	"reflect"
	"testing"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/config"
)

// The Principal's Worker is set as the implementer is (agents.implementer):
// the backend that writes has its model and effort, Codex too; what only the
// Worker reads stays where it was (worker.claude_code.max_turns and
// dangerously_skip_permissions).
func TestRegistryFor_TheImplementersSettings(t *testing.T) {
	backends := func(cfg *workflowConfig) (*CodexBackend, *ClaudeCodeBackend) {
		t.Helper()
		reg := registryFor(cfg)
		codex, err := reg.Get("codex")
		if err != nil {
			t.Fatal(err)
		}
		claude, err := reg.Get("claude-code")
		if err != nil {
			t.Fatal(err)
		}
		return codex.(*CodexBackend), claude.(*ClaudeCodeBackend)
	}

	// Claude Code writes, under the new key.
	cfg := &workflowConfig{}
	cfg.Agents.Implementer = config.AgentRole{Backend: "claude-code", Model: "opus", Effort: "high"}
	cfg.Worker.ClaudeCode = config.ClaudeCode{Model: "haiku", Effort: "low", MaxTurns: 30, DangerouslySkipPermissions: true}
	codex, claude := backends(cfg)
	if claude.Model != "opus" || claude.Effort != "high" || claude.MaxTurns != 30 || !claude.DangerouslySkipPermissions {
		t.Errorf("Claude Code = %+v, want the implementer's opus and high, with the Worker's 30 turns", claude)
	}
	if codex.Model != "" || codex.Effort != "" {
		t.Errorf("Codex, which does not write, = %+v", codex)
	}

	// Codex writes, with a model and an effort of its own.
	cfg = &workflowConfig{}
	cfg.Agents.Implementer = config.AgentRole{Backend: "codex", Model: "gpt-5-codex", Effort: "medium"}
	cfg.Worker.ClaudeCode = config.ClaudeCode{Model: "opus", Effort: "max"}
	codex, claude = backends(cfg)
	if codex.Model != "gpt-5-codex" || codex.Effort != "medium" {
		t.Errorf("Codex = %+v, want the implementer's model and effort", codex)
	}
	if claude.Model != "opus" || claude.Effort != "max" {
		t.Errorf("Claude Code, which does not write, = %+v", claude)
	}
	want := []string{"exec", "--json", "-m", "gpt-5-codex", "-c", "model_reasoning_effort=medium"}
	if got := codex.withModel([]string{"exec", "--json"}); !reflect.DeepEqual(got, want) {
		t.Errorf("codex's arguments = %q, want %q", got, want)
	}
	if got := NewCodexBackend().withModel([]string{"exec"}); !reflect.DeepEqual(got, []string{"exec"}) {
		t.Errorf("codex's arguments with nothing set = %q", got)
	}

	// The keys of before are read where the new one says nothing.
	cfg = &workflowConfig{}
	cfg.Worker.Backend = "claude-code"
	cfg.Worker.ClaudeCode = config.ClaudeCode{Model: "opus", Effort: "xhigh"}
	if _, claude = backends(cfg); claude.Model != "opus" || claude.Effort != "xhigh" {
		t.Errorf("Claude Code under the keys of before = %+v", claude)
	}
	if got := cfg.Implementer().Backend; got != "claude-code" {
		t.Errorf("the backend under the key of before = %q", got)
	}
}

// One attempt at writing has the implementer's time: agents.implementer's
// minutes, or the timeout it was before; a time the caller set stays.
func TestFillTimes(t *testing.T) {
	cfg := &workflowConfig{}
	cfg.Agents.Implementer.Minutes = 45
	cfg.Timeouts = workflowTimeouts{CodexMinutes: 20, GitSeconds: 8}
	var opts RunIssueOptions
	opts.fillTimes(cfg)
	if opts.CodexTimeout != 45*time.Minute || opts.GitTimeout != 8*time.Second {
		t.Errorf("times = %v, %v; want the implementer's 45m and the configured 8s", opts.CodexTimeout, opts.GitTimeout)
	}

	cfg = &workflowConfig{}
	cfg.Timeouts = workflowTimeouts{CodexMinutes: 20}
	opts = RunIssueOptions{}
	opts.fillTimes(cfg)
	if opts.CodexTimeout != 20*time.Minute {
		t.Errorf("under the key of before = %v, want 20m", opts.CodexTimeout)
	}

	opts = RunIssueOptions{CodexTimeout: 3 * time.Minute}
	opts.fillTimes(cfg)
	if opts.CodexTimeout != 3*time.Minute {
		t.Errorf("the caller's time = %v, want it kept", opts.CodexTimeout)
	}

	opts = RunIssueOptions{}
	opts.fillTimes(&workflowConfig{})
	if opts.CodexTimeout != 30*time.Minute {
		t.Errorf("with nothing configured = %v, want 30m", opts.CodexTimeout)
	}
}

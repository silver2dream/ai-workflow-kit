package agent

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/silver2dream/ai-workflow-kit/internal/agycli"
)

// agyAdapter runs the agy CLI (Google Antigravity; design.md §5.5,
// "設計（5.2）"): one run with awkit's own agy folder (none of the person's
// settings), the agent of the role's tools and no more, every tool call held
// to the command policy by the folder's hook (the role's policy in the run's
// environment), agy reviewing nothing itself, the prompt on standard input,
// and the answer read from its last event. Its conversation is not kept.
type agyAdapter struct{}

// What is asked of agy and of the folder: variables for tests.
var (
	agyDir     = agycli.Dir
	agyPrepare = agycli.Prepare
	agyMissing = agycli.Missing
)

// agyLevels are the agents of the tool levels.
var agyLevels = map[Tools]string{
	NoTools:    agycli.AgentNone,
	ReadTools:  agycli.AgentRead,
	EditTools:  agycli.AgentEdit,
	ShellTools: agycli.AgentShell,
}

func (agyAdapter) prepare(env Envelope, files runFiles) (invocation, error) {
	p := env.Profile
	if env.Container != nil {
		return invocation{}, fmt.Errorf("the %s cannot run on agy in a container: agy runs on this computer only, for now (isolation: host)", p.Role)
	}
	if missing := agyMissing(); len(missing) > 0 {
		return invocation{}, fmt.Errorf("this agy cannot be held to the %s's settings (it lacks %s): update agy (agy update)", p.Role, strings.Join(missing, ", "))
	}
	level, ok := agyLevels[p.Tools]
	if !ok {
		return invocation{}, fmt.Errorf("the %s's tools %q have no agy agent", p.Role, p.Tools)
	}
	dir, err := agyDir()
	if err != nil {
		return invocation{}, err
	}
	hook, err := policyHook(env)
	if err != nil {
		return invocation{}, err
	}
	if err := agyPrepare(dir, hook.Awkit); err != nil {
		return invocation{}, err
	}
	agent := agycli.Agent(level, env.Schema != nil)
	var schema []byte
	if env.Schema != nil {
		schema = compact(env.Schema)
	}
	args := agycli.Args(dir, agent, p.Model, p.Effort, schema)
	policy := agycli.Policy{Role: hook.Role, StateRoot: hook.StateRoot, Protected: hook.Protected, AllowControl: hook.AllowControl}

	unenforced := []string{}
	if p.Tools != NoTools {
		unenforced = append(unenforced, "a command-policy check that crashes or times out lets the call through (agy's own hooks fail open)")
	}
	if p.USD > 0 {
		unenforced = append(unenforced, "the spend limit (agy reports no cost): only the time limit holds")
	}
	settings, err := json.MarshalIndent(map[string]any{
		"agy_folder": dir, "agent": agent, "hook": agycli.HookCommand(hook.Awkit), "policy": policy.Env(),
	}, "", "  ")
	if err != nil {
		return invocation{}, err
	}
	_ = files.write("agy-run.json", settings)
	return invocation{program: agycli.Program, args: args, stdin: string(agycli.Message(env.Prompt)), env: policy.Env(), settings: settings, unenforced: unenforced}, nil
}

func (agyAdapter) parse(stdout, stderr []byte, files runFiles) (answer, error) {
	_ = files.write("answer.jsonl", stdout)
	r, err := agycli.ReadResult(stdout)
	if err != nil {
		return answer{}, fmt.Errorf("agy did not answer with its result: %s", head(stdout, stderr))
	}
	if dir, err := agyDir(); err == nil {
		agycli.Forget(dir, r.ConversationID)
	}
	a := answer{
		text:   r.Response,
		output: r.Structured(),
		usage: Usage{
			Turns: r.NumTurns, InputTokens: r.Usage.InputTokens, CachedTokens: r.Usage.CacheReadTokens, OutputTokens: r.Usage.OutputTokens,
		},
	}
	if r.Status != agycli.StatusSuccess {
		a.failed = fmt.Sprintf("agy ended with %s: %s", r.Status, r.Said())
	}
	return a, nil
}

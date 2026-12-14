package agent

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/silver2dream/ai-workflow-kit/internal/agycli"
	"github.com/silver2dream/ai-workflow-kit/internal/guard"
)

// agyAdapter runs the agy CLI (Google Antigravity; design.md §5.5,
// "設計（5.2）"): one run with awkit's own agy folder (none of the person's
// settings), the agent of the role's tools and no more, every tool call held
// to the command policy by the folder's hook (the role's policy in the run's
// environment), agy reviewing nothing itself, the prompt on standard input,
// and the answer read from its last event. Its conversation is not kept.
//
// In a container (design.md §5.5, "設計（5.2b）") the folder is the one the
// sandbox wrote for it there (agycli.ContainerDir): its login a placeholder
// the egress proxy swaps for the one this computer's agy shows, its hook one
// that asks this computer's policy through the proxy. The agy is the image's,
// of the version awkit pins.
//
// A run is held, when it ends, to the record of the tool calls the policy
// was asked about (unchecked): agy runs its hooks only while its service's
// experiments say so, and lets a call through when a hook fails.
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
	level, ok := agyLevels[p.Tools]
	if !ok {
		return invocation{}, fmt.Errorf("the %s's tools %q have no agy agent", p.Role, p.Tools)
	}
	agent := agycli.Agent(level, env.Schema != nil)
	var schema []byte
	if env.Schema != nil {
		schema = compact(env.Schema)
	}
	unenforced := []string{}
	if p.Tools != NoTools {
		unenforced = append(unenforced, agyUnheld)
	}
	if p.USD > 0 {
		unenforced = append(unenforced, "the spend limit (agy reports no cost): only the time limit holds")
	}
	if env.Container != nil {
		settings, err := json.MarshalIndent(map[string]any{
			"agy_folder": agycli.ContainerDir, "agent": agent, "hook": agycli.ContainerHookCommand,
		}, "", "  ")
		if err != nil {
			return invocation{}, err
		}
		_ = files.write("agy-run.json", settings)
		return invocation{
			program: agycli.Program, args: agycli.Args(agycli.ContainerDir, agent, p.Model, p.Effort, schema),
			stdin: string(agycli.Message(env.Prompt)), settings: settings, unenforced: unenforced,
		}, nil
	}
	if missing := agyMissing(); len(missing) > 0 {
		return invocation{}, fmt.Errorf("this agy cannot be held to the %s's settings (it lacks %s): update agy (agy update)", p.Role, strings.Join(missing, ", "))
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
	args := agycli.Args(dir, agent, p.Model, p.Effort, schema)
	policy := agycli.Policy{Role: hook.Role, StateRoot: hook.StateRoot, AllowControl: hook.AllowControl}
	// The hook puts each call it checks on the run's record.
	told := append(policy.Env(), agycli.EnvChecked+"="+files.path(agycli.CheckedFile))
	settings, err := json.MarshalIndent(map[string]any{
		"agy_folder": dir, "agent": agent, "hook": agycli.HookCommand(hook.Awkit), "policy": told,
	}, "", "  ")
	if err != nil {
		return invocation{}, err
	}
	_ = files.write("agy-run.json", settings)
	return invocation{program: agycli.Program, args: args, stdin: string(agycli.Message(env.Prompt)), env: told, settings: settings, unenforced: unenforced}, nil
}

// agyUnheld is what awkit cannot hold agy to as a call is made.
const agyUnheld = "a tool call agy's hook does not check goes through as it is made (agy runs its hooks only while its service's experiments say so, and lets a call through when a hook fails): the run is held to the record of its checked calls after, and is not kept when a call is missing from it"

// unchecked are the tool calls of a run the command policy was not asked
// about, as "step 4 run_command": none when every one agy's output names is
// on the record of checked calls. In a container the record is the one this
// computer kept as it answered the container's hook (what the container
// wrote in the run's files is not read); on this computer it is the file the
// hook wrote.
func (agyAdapter) unchecked(stdout []byte, files runFiles, c *Container) []string {
	var calls []agycli.Checked
	if c != nil {
		if c.Checked != nil {
			calls = c.Checked()
		}
		_ = files.write(agycli.CheckedFile, agycli.EncodeChecked(calls))
	} else if data, err := files.read(agycli.CheckedFile); err == nil {
		calls = agycli.ReadChecked(data)
	}
	var missing []string
	for _, step := range agycli.Unchecked(agycli.ToolSteps(stdout), calls, guard.AgyUnchecked) {
		missing = append(missing, fmt.Sprintf("step %d %s", step.Step, step.Tool))
	}
	return missing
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
	if n, ok := agycli.Thinking(stdout); ok {
		a.thinking = &n
	}
	if r.Status != agycli.StatusSuccess {
		a.failed = fmt.Sprintf("agy ended with %s: %s", r.Status, r.Said())
	}
	return a, nil
}

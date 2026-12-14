package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"

	"github.com/silver2dream/ai-workflow-kit/internal/agycli"
	"github.com/silver2dream/ai-workflow-kit/internal/calls"
	"github.com/silver2dream/ai-workflow-kit/internal/guard"
)

func usageGuard() {
	fmt.Fprint(os.Stderr, `Check a tool call an agent is about to make (a Claude Code PreToolUse hook)

Usage:
  awkit guard tool --role <role> [--protect <branch>]... [--allow-control] [--state-root <dir>]
  awkit guard tool --format agy

The call comes on standard input, as Claude Code gives it to a PreToolUse
hook. A call the role's policy refuses ends with exit status 2 and the reason
on standard error, which Claude Code gives the agent; the verdict is written
to the project's events. A call that cannot be read is refused.

Roles:
  implementer   who writes a ticket: the engine's implementer. The engine's
                other roles with tools have policies of their own, given to
                them in the settings they are started with

With --format agy the call comes as agy gives it to a PreToolUse hook, and
the answer is agy's: {"decision": "allow"} or {"decision": "deny", "reason":
...} on standard output, exit status 0. The role and the rest come from the
environment awkit started agy with (AWKIT_GUARD_ROLE, AWKIT_GUARD_STATE_ROOT,
AWKIT_GUARD_PROTECT, AWKIT_GUARD_ALLOW_CONTROL) where no option gives them;
a call with no role is refused.

Options:
  --format <format>    claude (the default) or agy
  --protect <branch>   A branch nothing is pushed to (repeatable); main,
                       master, develop and trunk always are
  --allow-control      The ticket allows changes to .claude and .ai
  --state-root <dir>   The project, where verdicts are recorded (default: the
                       repository of the call's directory)

awkit writes this hook into the settings it gives each agent; it is not run by hand.

  awkit guard egress serve ...   runs the egress proxy of the agents'
                                 containers by itself (awkit guard egress --help)
`)
}

type stringList []string

func (s *stringList) String() string     { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error { *s = append(*s, v); return nil }

// hookInput is what Claude Code gives a PreToolUse hook on standard input.
type hookInput struct {
	ToolName  string         `json:"tool_name"`
	ToolInput map[string]any `json:"tool_input"`
	Cwd       string         `json:"cwd"`
}

func cmdGuard(args []string) int {
	if len(args) > 0 && args[0] == "egress" {
		return cmdGuardEgress(args[1:])
	}
	if len(args) == 0 || args[0] != "tool" {
		usageGuard()
		if len(args) > 0 && (args[0] == "--help" || args[0] == "-h") {
			return 0
		}
		return 2
	}
	fs := flag.NewFlagSet("guard tool", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.Usage = usageGuard
	role := fs.String("role", "", "")
	format := fs.String("format", "claude", "")
	stateRoot := fs.String("state-root", "", "")
	allowControl := fs.Bool("allow-control", false, "")
	if err := fs.Parse(args[1:]); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}

	if *format == "agy" {
		return guardAgy(os.Stdin, os.Stdout, os.Getenv, guard.Policy{Role: *role, AllowControl: *allowControl}, *stateRoot)
	}
	if *format != "claude" {
		fmt.Fprintf(os.Stderr, "AWK guard: no format %q (claude or agy)\n", *format)
		return 2
	}
	refuse := func(reason string) int {
		fmt.Fprintln(os.Stderr, "AWK guard: "+reason)
		return 2
	}
	data, err := io.ReadAll(io.LimitReader(os.Stdin, 4<<20))
	if err != nil {
		return refuse("the call cannot be read: " + err.Error())
	}
	var in hookInput
	if err := json.Unmarshal(data, &in); err != nil || in.ToolName == "" {
		return refuse("the call cannot be read, so it is not allowed")
	}
	policy := guard.Policy{Role: *role, AllowControl: *allowControl}
	verdict := policy.Check(guard.ToolCall{Tool: in.ToolName, Input: in.ToolInput, Cwd: in.Cwd})
	if verdict.Result != guard.Block {
		return 0
	}
	root := *stateRoot
	if root == "" {
		root = guard.ProjectRoot(in.Cwd)
	}
	guard.Record(root, []guard.Verdict{verdict}, guard.IssueOfDir(in.Cwd))
	return refuse(verdict.Reason + " (" + verdict.Rule + "). If the task needs it, say so in your answer instead.")
}

// guardWindows says whether agy runs its commands in PowerShell here. A
// variable for tests.
var guardWindows = runtime.GOOS == "windows"

// guardAgy checks a tool call of agy (design.md §5.5, "設計（5.2）"): it
// answers in agy's words, always with exit status 0, so that agy reads a
// refusal as one and not as a hook that failed, which it would let through.
// The policy is the options', or the run's environment's where they give no
// role; a call with no role, or one that cannot be read, is refused.
func guardAgy(stdin io.Reader, stdout io.Writer, getenv func(string) string, policy guard.Policy, stateRoot string) int {
	answer := func(decision, reason string) int {
		out := map[string]string{"decision": decision}
		if reason != "" {
			out["reason"] = "AWK guard: " + reason
		}
		data, _ := json.Marshal(out)
		fmt.Fprintln(stdout, string(data))
		return 0
	}
	if policy.Role == "" {
		run := agycli.PolicyFromEnv(getenv)
		policy = guard.Policy{Role: run.Role, AllowControl: run.AllowControl}
		if stateRoot == "" {
			stateRoot = run.StateRoot
		}
	}
	if policy.Role == "" {
		return answer("deny", "this agy was not started by awkit with a role to hold its calls to, so no call is allowed")
	}
	data, err := io.ReadAll(io.LimitReader(stdin, 4<<20))
	if err != nil {
		return answer("deny", "the call cannot be read: "+err.Error())
	}
	verdict, in := policy.AnswerAgy(data, guardWindows)
	if in.ToolCall.Name == "" {
		return answer("deny", "the call cannot be read, so it is not allowed")
	}
	// The run's record of the calls the policy was asked about: the run is
	// held to it when it ends (design.md §5.5, 5.2b). A call that cannot
	// be put on record is not allowed: the run would not be kept for it.
	if record := getenv(agycli.EnvChecked); record != "" {
		input, _ := calls.ToolInput(in.ToolCall.Args)
		checked := agycli.Checked{Step: in.Step, Tool: in.ToolCall.Name, Allowed: verdict.Result != guard.Block, Input: input}
		if !checked.Allowed {
			checked.Why = verdict.Reason
		}
		if err := agycli.AppendChecked(record, checked); err != nil {
			return answer("deny", "the check of the call could not be put on the run's record, so it is not allowed")
		}
	}
	if verdict.Result != guard.Block {
		return answer("allow", "")
	}
	if stateRoot == "" {
		stateRoot = guard.ProjectRoot(in.Cwd)
	}
	guard.Record(stateRoot, []guard.Verdict{verdict}, guard.IssueOfDir(in.Cwd))
	return answer("deny", verdict.Reason+" ("+verdict.Rule+"). If the task needs it, say so in your answer instead.")
}

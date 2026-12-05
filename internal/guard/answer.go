package guard

import (
	"context"
	"encoding/json"
)

// HookInput is what Claude Code gives a PreToolUse hook on standard input.
type HookInput struct {
	ToolName  string         `json:"tool_name"`
	ToolInput map[string]any `json:"tool_input"`
	Cwd       string         `json:"cwd"`
}

// Answer is what the policy says of the tool call a hook was given. A call
// that cannot be read is refused: the check cannot tell it is allowed.
func (p Policy) Answer(input []byte) Verdict {
	var in HookInput
	if err := json.Unmarshal(input, &in); err != nil || in.ToolName == "" {
		return Verdict{Result: Block, Class: Security, Stage: StageTool, Rule: PolicyVersion + "#unreadable", Source: p.Role,
			Reason: "the call cannot be read, so it is not allowed"}
	}
	call := ToolCall{Tool: in.ToolName, Input: in.ToolInput, Cwd: in.Cwd}
	// The checks of a call (ToolChecks): the first that does not pass is
	// the answer.
	found := ToolChecks(p).Run(context.Background(), &Subject{Stage: StageTool, Call: &call})
	for _, v := range found {
		if v.Result != Pass {
			return v
		}
	}
	return allow()
}

// RemoteHookScript is the hook a container's Claude Code runs (Hook.Remote):
// it sends the call it is given to the egress proxy at egress:3128, whose
// session checks it with the dispatch's policy, and exits 2 with the reason
// when the call is refused, the answer cannot be read, or the proxy cannot be
// reached. It runs on the Node the agent image has for the CLIs, and asks
// the relay directly: the proxy variables are not for it.
const RemoteHookScript = `"use strict";
const http = require("http");
const refuse = (reason) => { process.stderr.write("AWK guard: " + reason + "\n"); process.exit(2); };
// Claude Code blocks a call only on exit 2: a script that fails any other
// way would let it through.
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
      let answer;
      try { answer = JSON.parse(body); } catch (e) { refuse("the check did not answer, so the call is not allowed"); }
      if (res.statusCode === 200 && answer && answer.allow === true) process.exit(0);
      refuse((answer && answer.reason) || "the call is not allowed");
    });
  });
  req.on("timeout", () => req.destroy(new Error("timeout")));
  req.on("error", () => refuse("the check cannot be reached, so the call is not allowed"));
  req.end(input);
});
`

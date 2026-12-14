package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/calls"
)

// toolsRecord is a project whose record has an implementer's call of ticket
// 7: it ran the tests for five minutes, failed to build three times, was
// refused a push and read lane.go five times.
func toolsRecord(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	c := calls.Begin(calls.With(calls.In(context.Background(), root), calls.For{Source: calls.SourceEngine, Issue: 7, Role: "implementer"}), "claude-code", calls.ModeAgent, "opus", "")
	at := time.Now().Add(-time.Hour)
	seq := 0
	use := func(name, key, value, status string, took time.Duration, why string) {
		seq++
		tool := calls.Tool{Seq: seq, Name: name, Input: map[string]string{key: value}, At: at.Add(time.Duration(seq) * time.Minute)}
		c.Begun(tool)
		ended := tool.At.Add(took)
		tool.Ended, tool.Status, tool.Error = &ended, status, why
		if name == "Bash" && status != calls.ToolDenied {
			exit := 0
			if status == calls.ToolError {
				exit = 127
			}
			tool.Exit = &exit
		}
		c.Done(tool)
	}
	use("Bash", calls.InputCommand, "go test ./...", calls.ToolOK, 5*time.Minute, "")
	for range 3 {
		use("Bash", calls.InputCommand, "cd web && npm run build", calls.ToolError, 10*time.Second, "sh: vite: not found\nexit status 127")
	}
	use("Bash", calls.InputCommand, "git push origin main", calls.ToolDenied, 0, "the command policy does not allow this command")
	for range 5 {
		use("Read", calls.InputPath, "internal/engine/lane.go", calls.ToolOK, 20*time.Millisecond, "")
	}
	c.End(calls.Ended{Status: calls.StatusOK})
	return root, c.ID()
}

// A call shows its tools; the tools are added up by the tool, the file and
// the command; and what they show could be done better is found.
func TestCmdCalls_Tools(t *testing.T) {
	root, id := toolsRecord(t)

	code, out, errOut := runCallsCmd(t, "show", id, "--state-root", root)
	if code != 0 {
		t.Fatalf("show = %d: %s", code, errOut)
	}
	for _, want := range []string{"Tools (10):", "go test ./...", "5m0s", "error exit 127", "sh: vite: not found exit status 127", "denied", "the command policy does not allow this command", "internal/engine/lane.go"} {
		if !strings.Contains(out, want) {
			t.Errorf("show lacks %q:\n%s", want, out)
		}
	}

	code, out, errOut = runCallsCmd(t, "stats", "--by", "command", "--state-root", root)
	if code != 0 {
		t.Fatalf("stats --by command = %d: %s", code, errOut)
	}
	for _, want := range []string{"COMMAND", "USES", "LONGEST", "go test", "npm run", "git push"} {
		if !strings.Contains(out, want) {
			t.Errorf("stats --by command lacks %q:\n%s", want, out)
		}
	}
	if strings.Index(out, "go test") > strings.Index(out, "npm run") {
		t.Errorf("the command that took longest is not first:\n%s", out)
	}

	code, out, _ = runCallsCmd(t, "stats", "--by", "path", "--json", "--state-root", root)
	var byPath struct {
		By     string            `json:"by"`
		Groups []calls.ToolGroup `json:"groups"`
	}
	if code != 0 || json.Unmarshal([]byte(out), &byPath) != nil || byPath.By != "path" || len(byPath.Groups) != 1 || byPath.Groups[0].Key != "internal/engine/lane.go" || byPath.Groups[0].Uses != 5 {
		t.Errorf("stats --by path --json = %d: %s", code, out)
	}
	// Of a ticket with no call: no tool, not every call's.
	if code, out, _ := runCallsCmd(t, "stats", "--by", "tool", "--issue", "99", "--state-root", root); code != 0 || !strings.Contains(out, "No tool on record.") {
		t.Errorf("stats of a ticket with no call = %d: %s", code, out)
	}

	code, out, errOut = runCallsCmd(t, "findings", "--state-root", root)
	if code != 0 {
		t.Fatalf("findings = %d: %s", code, errOut)
	}
	for _, want := range []string{
		"slow tool: go test — 1 call(s)\n  1 use(s), 5m0s in all, the longest 5m0s",
		"failing tool: npm run — 1 call(s)\n  failed 3 time(s)\n  why: sh: vite: not found",
		"denied tool: git push — 1 call(s)\n  refused 1 time(s)\n  why: the command policy does not allow this command",
		"reread file: internal/engine/lane.go — 1 call(s)\n  read 5 time(s)",
		"calls: " + id,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("findings lack %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "$0.00") {
		t.Errorf("a finding of tools has a cost:\n%s", out)
	}
	if code, out, _ := runCallsCmd(t, "findings", "--issue", "99", "--state-root", root); code != 0 || !strings.Contains(out, "Nothing the calls show") {
		t.Errorf("findings of a ticket with no call = %d: %s", code, out)
	}
}

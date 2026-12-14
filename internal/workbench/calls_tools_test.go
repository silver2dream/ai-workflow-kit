package workbench

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/calls"
)

// recordTools puts two agent calls on the project's record: one of ticket 7
// that ran the tests for five minutes, read a file and was refused a push,
// and one of ticket 8 still building. It returns their ids.
func recordTools(t *testing.T, root string) (done, building string) {
	t.Helper()
	ctx := calls.In(context.Background(), root)
	at := time.Now().Add(-10 * time.Minute)
	use := func(c *calls.Call, seq int, name, key, value string, from time.Duration) calls.Tool {
		tool := calls.Tool{Seq: seq, Name: name, Input: map[string]string{key: value}, At: at.Add(from)}
		c.Begun(tool)
		return tool
	}
	end := func(c *calls.Call, tool calls.Tool, status string, took time.Duration, why string) {
		ended := tool.At.Add(took)
		tool.Ended, tool.Status, tool.Error = &ended, status, why
		c.Done(tool)
	}

	c := calls.Begin(calls.With(ctx, calls.For{Source: calls.SourceEngine, Issue: 7, Role: "implementer"}), "claude-code", calls.ModeAgent, "opus", "")
	end(c, use(c, 1, "Bash", calls.InputCommand, "go test ./...", 0), calls.ToolOK, 5*time.Minute, "")
	end(c, use(c, 2, "Read", calls.InputPath, "go.mod", 5*time.Minute), calls.ToolOK, 20*time.Millisecond, "")
	end(c, use(c, 3, "Bash", calls.InputCommand, "git push origin main", 6*time.Minute), calls.ToolDenied, 0, "the command policy does not allow this command")
	c.End(calls.Ended{Status: calls.StatusOK})

	b := calls.Begin(calls.With(ctx, calls.For{Source: calls.SourceEngine, Issue: 8, Role: "implementer"}), "claude-code", calls.ModeAgent, "opus", "")
	end(b, use(b, 1, "Read", calls.InputPath, "web/package.json", 7*time.Minute), calls.ToolOK, 10*time.Millisecond, "")
	use(b, 2, "Bash", calls.InputCommand, "cd web && npm run build", 8*time.Minute)
	return c.ID(), b.ID()
}

// The page is told the tools each call used, the one each call under way is
// using now, what the tools show could be done better, and the tools added up
// by the tool, the file and the command; only of the calls its query holds.
func TestCalls_Tools(t *testing.T) {
	s, root, base := added(t, nil)
	done, building := recordTools(t, root)
	alive := true
	s.opts.Alive = func(int, time.Time) bool { return alive }

	// One call's tools, in the order they were used.
	one := decode[CallView](t, do(t, s, http.MethodGet, base+"/calls/"+done, ""))
	if len(one.Tools) != 3 || one.Tools[0].Name != "Bash" || one.Tools[0].MS != 300_000 || one.Tools[1].Input[calls.InputPath] != "go.mod" {
		t.Fatalf("the tools of a call that ended: %+v", one.Tools)
	}
	if push := one.Tools[2]; push.Status != calls.ToolDenied || push.Error == "" {
		t.Errorf("the push: %+v", push)
	}
	under := decode[CallView](t, do(t, s, http.MethodGet, base+"/calls/"+building, ""))
	if len(under.Tools) != 2 || under.Tools[1].Status != calls.ToolRunning {
		t.Errorf("the tools of a call under way: %+v", under.Tools)
	}

	// The list: the tool under way now, and the findings of the tools.
	view := decode[CallsView](t, do(t, s, http.MethodGet, base+"/calls", ""))
	if now, ok := view.Now[building]; !ok || now.Input[calls.InputCommand] != "cd web && npm run build" || len(view.Now) != 1 {
		t.Errorf("now = %+v", view.Now)
	}
	found := map[string]calls.Finding{}
	for _, f := range view.Findings {
		found[f.Kind+"|"+f.Key] = f
	}
	if f, ok := found[calls.FindingSlowTool+"|go test"]; !ok || f.Uses != 1 || f.Longest != 300_000 || len(f.Calls) != 1 || f.Calls[0] != done {
		t.Errorf("the slow test: %+v (findings %+v)", f, view.Findings)
	}
	if f, ok := found[calls.FindingDeniedTool+"|git push"]; !ok || f.Why[0] != "the command policy does not allow this command" {
		t.Errorf("the refused push: %+v", f)
	}
	// Of ticket 7 only, nothing runs now.
	if v := decode[CallsView](t, do(t, s, http.MethodGet, base+"/calls?issue=7", "")); len(v.Now) != 0 {
		t.Errorf("now, of ticket 7: %+v", v.Now)
	}

	// Added up.
	byTool := decode[ToolStatsView](t, do(t, s, http.MethodGet, base+"/calls/tools", ""))
	if byTool.By != "tool" || len(byTool.Groups) != 2 || byTool.Groups[0].Key != "Bash" || byTool.Groups[0].Uses != 3 || byTool.Groups[0].Denied != 1 || byTool.Groups[0].Calls != 2 {
		t.Errorf("by tool: %+v", byTool)
	}
	byCommand := decode[ToolStatsView](t, do(t, s, http.MethodGet, base+"/calls/tools?by=command", ""))
	keys := map[string]calls.ToolGroup{}
	for _, g := range byCommand.Groups {
		keys[g.Key] = g
	}
	if len(keys) != 3 || keys["go test"].MS != 300_000 || keys["git push"].Denied != 1 || keys["npm run"].Uses != 1 {
		t.Errorf("by command: %+v", byCommand.Groups)
	}
	if v := decode[ToolStatsView](t, do(t, s, http.MethodGet, base+"/calls/tools?by=path&issue=7", "")); len(v.Groups) != 1 || v.Groups[0].Key != "go.mod" {
		t.Errorf("by path, of ticket 7: %+v", v.Groups)
	}
	// A query that holds no call has no tool, not every call's.
	if v := decode[ToolStatsView](t, do(t, s, http.MethodGet, base+"/calls/tools?issue=99", "")); v.Groups == nil || len(v.Groups) != 0 {
		t.Errorf("of a ticket with no call: %+v", v.Groups)
	}
	if v := decode[CallsView](t, do(t, s, http.MethodGet, base+"/calls?issue=99", "")); len(v.Findings) != 0 || len(v.Now) != 0 {
		t.Errorf("findings and tools of a ticket with no call: %+v, %+v", v.Findings, v.Now)
	}
	for _, bad := range []string{"by=role", "by=command&since=yesterday"} {
		if w := do(t, s, http.MethodGet, base+"/calls/tools?"+bad, ""); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", bad, w.Code)
		}
	}

	// The process of the call under way is gone: so is its tool.
	alive = false
	if lost := decode[CallView](t, do(t, s, http.MethodGet, base+"/calls/"+building, "")); lost.Tools[1].Status != calls.ToolLost {
		t.Errorf("the tool of a call whose process is gone: %+v", lost.Tools[1])
	}
	if v := decode[CallsView](t, do(t, s, http.MethodGet, base+"/calls", "")); len(v.Now) != 0 {
		t.Errorf("now, with no call under way: %+v", v.Now)
	}
}

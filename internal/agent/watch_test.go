package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/agycli"
	modelcalls "github.com/silver2dream/ai-workflow-kit/internal/calls"
)

// watchSample gives a watcher a sample's lines, a second apart, and returns
// the tools on the record.
func watchSample(t *testing.T, w watcher, root, id, path string) []modelcalls.Tool {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 0, 64<<10), 16<<20)
	for scanner.Scan() {
		at = at.Add(time.Second)
		w.line(scanner.Bytes(), at)
	}
	w.end(false)
	return toolsOn(t, root, id, false)
}

// toolsOn reads the tools on the record at root: of the call of id, or of
// every call when id is "". running says whether the calls under way still
// run.
func toolsOn(t *testing.T, root, id string, running bool) []modelcalls.Tool {
	t.Helper()
	var alive modelcalls.Alive
	if running {
		alive = func(int, time.Time) bool { return true }
	}
	records, err := modelcalls.Read(root, modelcalls.Query{}, alive)
	if err != nil {
		t.Fatal(err)
	}
	if id != "" {
		records = slices.DeleteFunc(records, func(r modelcalls.Record) bool { return r.ID != id })
	}
	tools, err := modelcalls.ToolsOf(root, records)
	if err != nil {
		t.Fatal(err)
	}
	return tools
}

// toolLines counts the lines of tools on the record at root.
func toolLines(t *testing.T, root string) int {
	t.Helper()
	n := 0
	err := filepath.WalkDir(modelcalls.Dir(root), func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".jsonl") {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, line := range bytes.Split(data, []byte("\n")) {
			var l struct{ Kind string }
			if json.Unmarshal(line, &l) == nil && l.Kind == modelcalls.KindTool {
				n++
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func recordedCall(t *testing.T) (string, *modelcalls.Call) {
	t.Helper()
	root := t.TempDir()
	return root, modelcalls.Begin(modelcalls.In(context.Background(), root), ClaudeCode, modelcalls.ModeAgent, "", "")
}

// Claude's tools, from a measured run: their input, how each ended, at the
// events' own times; the refused ones with what refused them.
func TestWatch_Claude(t *testing.T) {
	root, c := recordedCall(t)
	tools := watchSample(t, claudeAdapter{}.watch(c, runFiles{}, Envelope{}), root, c.ID(), "../claudecli/testdata/tools.jsonl")
	if len(tools) != 5 {
		t.Fatalf("tools: %+v", tools)
	}
	read, echo, ls, write, grep := tools[0], tools[1], tools[2], tools[3], tools[4]
	if read.Name != "Read" || read.Input[modelcalls.InputPath] != "/work/notes.txt" || read.Status != modelcalls.ToolOK || read.MS != 175 || read.ResultBytes == 0 {
		t.Errorf("the read: %+v", read)
	}
	if echo.Input[modelcalls.InputCommand] != "echo measured" || echo.Status != modelcalls.ToolOK || echo.MS != 1001 {
		t.Errorf("the echo: %+v", echo)
	}
	if ls.Status != modelcalls.ToolDenied || ls.DeniedBy != "rule" || ls.Error != "Permission to use Bash with command ls has been denied." {
		t.Errorf("refused by a rule: %+v", ls)
	}
	if write.Status != modelcalls.ToolDenied || write.DeniedBy != "mode" || len(write.Error) > 504 {
		t.Errorf("refused by the mode: %+v", write)
	}
	if grep.Input[modelcalls.InputPattern] != "two" || grep.Seq != 5 {
		t.Errorf("the grep: %+v", grep)
	}
	if s := modelcalls.Summary(tools); s.Count != 5 || s.Denied != 2 || s.Failed != 0 {
		t.Errorf("summary: %+v", s)
	}

	// The hook refused the command.
	root, c = recordedCall(t)
	tools = watchSample(t, claudeAdapter{}.watch(c, runFiles{}, Envelope{}), root, c.ID(), "../claudecli/testdata/hook.jsonl")
	if len(tools) != 2 || tools[0].DeniedBy != "hook" || !strings.Contains(tools[0].Error, "the command policy does not allow this command") || tools[1].Status != modelcalls.ToolOK {
		t.Errorf("the hook: %+v", tools)
	}
}

// codex's tools, from a run on this computer: its items have no times, so a
// tool took from the line that began it to the line that ended it.
func TestWatch_Codex(t *testing.T) {
	root, c := recordedCall(t)
	tools := watchSample(t, codexAdapter{}.watch(c, runFiles{}, Envelope{}), root, c.ID(), "testdata/codex-events.jsonl")
	if len(tools) != 8 {
		t.Fatalf("tools: %d", len(tools))
	}
	first := tools[0]
	if first.Name != "Bash" || first.Native != "command_execution" || !strings.Contains(first.Input[modelcalls.InputCommand], "rg --files") || first.Status != modelcalls.ToolOK || first.Exit == nil || *first.Exit != 0 || first.MS != 1000 || first.ResultBytes != 2038 {
		t.Errorf("the first command: %+v", first)
	}
	failed := 0
	for _, tool := range tools {
		if tool.Status == modelcalls.ToolError {
			failed++
			if tool.Exit == nil || *tool.Exit == 0 || tool.Error == "" {
				t.Errorf("a failed command: %+v", tool)
			}
		}
	}
	if failed != 2 {
		t.Errorf("%d failed, want the two that exited 127 and 1", failed)
	}

	// A file change of two files is two uses; a search; one declined.
	root, c = recordedCall(t)
	w := codexAdapter{}.watch(c, runFiles{}, Envelope{})
	at := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	for i, line := range []string{
		`{"type":"item.started","item":{"id":"item_1","type":"file_change","changes":[{"path":"a.go","kind":"update"},{"path":"b.go","kind":"add"}],"status":"in_progress"}}`,
		`{"type":"item.completed","item":{"id":"item_1","type":"file_change","changes":[{"path":"a.go","kind":"update"},{"path":"b.go","kind":"add"}],"status":"completed"}}`,
		`{"type":"item.completed","item":{"id":"item_2","type":"web_search","query":"go 1.27 release notes"}}`,
		`{"type":"item.started","item":{"id":"item_3","type":"command_execution","command":"rm -rf /","status":"in_progress"}}`,
		`{"type":"item.completed","item":{"id":"item_3","type":"command_execution","command":"rm -rf /","aggregated_output":"","exit_code":null,"status":"declined"}}`,
		`{"type":"item.completed","item":{"id":"item_4","type":"agent_message","text":"done"}}`,
	} {
		w.line([]byte(line), at.Add(time.Duration(i)*time.Second))
	}
	w.end(false)
	tools = toolsOn(t, root, c.ID(), false)
	if len(tools) != 4 || tools[0].Name != "Edit" || tools[0].Input[modelcalls.InputPath] != "a.go" || tools[1].Input[modelcalls.InputPath] != "b.go" || tools[0].MS != 1000 {
		t.Fatalf("the change: %+v", tools)
	}
	if tools[2].Name != "WebSearch" || tools[2].Input[modelcalls.InputQuery] != "go 1.27 release notes" || tools[2].MS != 0 {
		t.Errorf("the search: %+v", tools[2])
	}
	if tools[3].Status != modelcalls.ToolDenied || tools[3].DeniedBy != "sandbox" {
		t.Errorf("the declined command: %+v", tools[3])
	}
}

// agy's tools: their times from its steps' lines, their input from what its
// hook was given, kept on the run's record of checked calls; a refused one
// as the policy refused it.
func TestWatch_Agy(t *testing.T) {
	root, c := recordedCall(t)
	files := runFiles{dir: t.TempDir()}
	record := agycli.EncodeChecked([]agycli.Checked{
		{Step: 2, Tool: "read_file", Allowed: true, Input: map[string]string{modelcalls.InputPath: "a.txt"}},
		{Step: 4, Tool: "run_command", Allowed: false, Why: "git push is not allowed", Input: map[string]string{modelcalls.InputCommand: "git push origin main"}},
	})
	if err := files.write(agycli.CheckedFile, record); err != nil {
		t.Fatal(err)
	}
	w := agyAdapter{}.watch(c, files, Envelope{})
	at := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	for i, line := range []string{
		`{"event":"step_update","step_update":{"step_type":"tool","step_index":2,"tool_name":"read_file","state":"ACTIVE"}}`,
		`{"event":"step_update","step_update":{"step_type":"tool","step_index":2,"tool_name":"read_file","state":"DONE","duration_seconds":0.25}}`,
		`{"event":"step_update","step_update":{"step_type":"tool","step_index":4,"tool_name":"run_command","state":"ACTIVE"}}`,
		`{"event":"step_update","step_update":{"step_type":"tool","step_index":4,"tool_name":"run_command","state":"ERROR"}}`,
		`{"event":"step_update","step_update":{"step_type":"tool","step_index":6,"tool_name":"write_file","state":"ACTIVE"}}`,
	} {
		w.line([]byte(line), at.Add(time.Duration(i)*time.Second))
	}
	w.end(true)
	tools := toolsOn(t, root, c.ID(), false)
	if len(tools) != 3 {
		t.Fatalf("tools: %+v", tools)
	}
	// Written once the run is over, each is written once: not as running
	// first, which no one could have seen.
	if n := toolLines(t, root); n != 3 {
		t.Errorf("agy's tools took %d lines of the record", n)
	}
	if r := tools[0]; r.Name != "Read" || r.Native != "read_file" || r.Input[modelcalls.InputPath] != "a.txt" || r.Status != modelcalls.ToolOK || r.MS != 250 {
		t.Errorf("the read: %+v", r)
	}
	if p := tools[1]; p.Name != "Bash" || p.Status != modelcalls.ToolDenied || p.DeniedBy != "policy" || p.Error != "git push is not allowed" || p.Input[modelcalls.InputCommand] != "git push origin main" {
		t.Errorf("the push: %+v", p)
	}
	if s := tools[2]; s.Name != "Write" || s.Status != modelcalls.ToolStopped {
		t.Errorf("the write under way when the run was stopped: %+v", s)
	}
}

// claudeEvent is an event of the Claude CLI at a time.
func claudeEvent(kind, at, content string) string {
	return `{"type":"` + kind + `","timestamp":"` + at + `","message":{"content":[` + content + `]}}`
}

// A run's tools are on the record as it uses them: a tool under way is there
// while the run goes on, and how it ended once it has; the call says how many
// it used. A run stopped while a tool is under way leaves it stopped.
func TestRun_ToolsAsTheyAreUsed(t *testing.T) {
	use := claudeEvent("assistant", "2026-12-14T12:00:00.000Z", `{"type":"tool_use","id":"toolu_1","name":"Bash","input":{"command":"go test ./..."}}`)
	result := claudeEvent("user", "2026-12-14T12:02:30.000Z", `{"type":"tool_result","tool_use_id":"toolu_1","content":"ok  \tlane\t0.1s"}`)
	r, _ := fake(t, fakeReply{
		Lines:  []fakeLine{{Text: use, SleepMS: 1500}, {Text: result}},
		Stdout: claudeJSON(map[string]any{"result": "done", "num_turns": 2}),
	})
	env := envelope(t, Implementer, ClaudeCode, "")
	done := make(chan Result, 1)
	go func() { done <- r.Run(context.Background(), env) }()

	// While the run goes on, the test is under way on the record.
	deadline := time.Now().Add(20 * time.Second)
	var under []modelcalls.Tool
	for time.Now().Before(deadline) {
		under = toolsOn(t, env.StateRoot, "", true)
		if len(under) == 1 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if len(under) != 1 || under[0].Input[modelcalls.InputCommand] != "go test ./..." {
		t.Fatalf("no tool under way while the run goes on: %+v", under)
	}
	res := <-done
	if res.Status != StatusOK {
		t.Fatalf("result: %+v", res)
	}
	tools := toolsOn(t, env.StateRoot, "", false)
	if len(tools) != 1 || tools[0].Status != modelcalls.ToolOK || tools[0].MS != 150_000 {
		t.Errorf("once it ended: %+v", tools)
	}
	all, _ := modelcalls.Read(env.StateRoot, modelcalls.Query{}, nil)
	if len(all) != 1 || all[0].Tools == nil || all[0].Tools.Count != 1 {
		t.Errorf("the call: %+v", all)
	}

	// Stopped while a tool is under way.
	r, _ = fake(t, fakeReply{Lines: []fakeLine{{Text: use, SleepMS: 30_000}}})
	env = envelope(t, Implementer, ClaudeCode, "")
	ctx, cancel := context.WithCancel(context.Background())
	done = make(chan Result, 1)
	go func() { done <- r.Run(ctx, env) }()
	deadline = time.Now().Add(20 * time.Second)
	for under = nil; len(under) != 1 && time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		under = toolsOn(t, env.StateRoot, "", true)
	}
	if len(under) != 1 {
		t.Fatalf("no tool under way before the run was stopped: %+v", under)
	}
	cancel()
	<-done
	tools = toolsOn(t, env.StateRoot, "", false)
	if len(tools) != 1 || tools[0].Status != modelcalls.ToolStopped || tools[0].Ended == nil {
		t.Errorf("a tool under way when the run was stopped: %+v", tools)
	}
}

// What a CLI says beyond what is kept of its head is not lost: its last lines
// (its result) are kept, after a line that says the middle is left out.
func TestLimitedBuffer_KeepsTheEnd(t *testing.T) {
	var b limitedBuffer
	b.max, b.tail = 100, 60
	head := strings.Repeat("h", 90) + "\n"
	middle := strings.Repeat("m\n", 500)
	end := `{"type":"result","result":"kept"}` + "\n"
	for _, part := range []string{head, middle, end} {
		if n, err := b.Write([]byte(part)); err != nil || n != len(part) {
			t.Fatal(n, err)
		}
	}
	got := string(b.Bytes())
	if !strings.HasPrefix(got, strings.Repeat("h", 90)) || !strings.HasSuffix(got, end) || !strings.Contains(got, "the middle of it is left out") || len(got) > 100+60+100 {
		t.Errorf("kept %d bytes:\n%s", len(got), got)
	}
	var small limitedBuffer
	small.max, small.tail = 100, 60
	_, _ = small.Write([]byte("short\n"))
	if string(small.Bytes()) != "short\n" {
		t.Errorf("what fits: %q", small.Bytes())
	}
	// Written a little at a time, far past what is kept, as a CLI writes:
	// the tail is the last of it, from a whole line, and the tail held is
	// never more than twice what is kept.
	var long limitedBuffer
	long.max, long.tail = 10, 64
	for i := range 5000 {
		line := fmt.Sprintf("line %04d\n", i)
		if _, err := long.Write([]byte(line)); err != nil {
			t.Fatal(err)
		}
		if len(long.last) > 2*long.tail {
			t.Fatalf("the tail held grew to %d bytes", len(long.last))
		}
	}
	kept := string(long.Bytes())
	if !strings.HasSuffix(kept, "line 4999\n") || strings.Contains(kept, "line 4990") || !strings.Contains(kept, "line 4994\nline 4995") {
		t.Errorf("the tail of a long run:\n%s", kept)
	}
}

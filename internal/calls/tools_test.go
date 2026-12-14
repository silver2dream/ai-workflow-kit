package calls

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A tool's use is written as it begins and again as it ends; read, the later
// line stands for it. One still running whose call has ended was lost.
func TestTools_BegunDoneAndRead(t *testing.T) {
	root := t.TempDir()
	at := time.Date(2026, 12, 14, 12, 0, 0, 0, time.Local)
	clock(t, at)
	c := Begin(In(context.Background(), root), "claude-code", ModeAgent, "opus", "")
	read := Tool{Seq: 1, Name: "Read", Input: map[string]string{InputPath: "go.mod"}, At: at}
	c.Begun(read)
	test := Tool{Seq: 2, Name: "Bash", Input: map[string]string{InputCommand: "go test ./..."}, At: at.Add(time.Second)}
	c.Begun(test)

	running := func(int, time.Time) bool { return true }
	toolsOf := func(alive Alive) []Tool {
		t.Helper()
		records, err := Read(root, Query{}, alive)
		if err != nil {
			t.Fatal(err)
		}
		tools, err := ToolsOf(root, records)
		if err != nil {
			t.Fatal(err)
		}
		return tools
	}

	// Under way: both run.
	tools := toolsOf(running)
	if len(tools) != 2 || tools[0].Status != ToolRunning || tools[1].Status != ToolRunning {
		t.Fatalf("under way: %+v", tools)
	}
	// Their process is gone: they were lost with it.
	if gone := toolsOf(nil); gone[0].Status != ToolLost || gone[1].Status != ToolLost {
		t.Errorf("the tools of a call whose process is gone: %+v", gone)
	}
	// The read ends; the test runs on.
	end := at.Add(300 * time.Millisecond)
	read.Ended, read.Status, read.ResultBytes = &end, ToolOK, 120
	c.Done(read)
	tools = toolsOf(running)
	if tools[0].Status != ToolOK || tools[0].MS != 300 || tools[0].ResultBytes != 120 || tools[1].Status != ToolRunning {
		t.Errorf("one ended: %+v", tools)
	}
	if tools[0].V != Version || tools[0].Kind != KindTool || tools[0].Call != c.ID() {
		t.Errorf("a tool's line: %+v", tools[0])
	}
	// The call ends with the test still running: it was lost.
	c.End(Ended{})
	tools = toolsOf(running)
	if tools[1].Status != ToolLost {
		t.Errorf("a tool of a call that ended: %+v", tools[1])
	}
	// Only the tools of the calls asked about are read: none of another
	// call, none of no call. The calls are not taken for tools.
	if other, _ := ToolsOf(root, []Record{{ID: "another"}}); len(other) != 0 {
		t.Errorf("another call's tools: %+v", other)
	}
	if none, _ := ToolsOf(root, nil); none != nil {
		t.Errorf("the tools of no call: %+v", none)
	}
	// A line is a tool's by its kind, however its JSON is spaced (another
	// writer's, or one a person put right by hand).
	spaced := `{"v": 2, "kind": "tool", "call": "spaced", "seq": 1, "at": "2026-12-14T12:00:00Z", "tool": "Read", "status": "ok"}` + "\n"
	if err := os.WriteFile(filepath.Join(Dir(root), "2026-12-14", "spaced.jsonl"), []byte(spaced), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, _ := ToolsOf(root, []Record{{ID: "spaced", Kind: KindCall, Status: StatusOK}}); len(got) != 1 || got[0].Name != "Read" {
		t.Errorf("a tool's line spaced otherwise: %+v", got)
	}
	if all, _ := Read(root, Query{}, nil); len(all) != 1 || all[0].ID != c.ID() {
		t.Errorf("the calls: %+v", all)
	}
	if s := Summary(tools); s == nil || s.Count != 2 || s.Failed != 0 {
		t.Errorf("summary: %+v", s)
	}
	if Summary(nil) != nil {
		t.Error("the summary of no tool")
	}
}

// What a person reads of a tool's input: the command, the path, the pattern,
// the address, the query, by the names the backends give them; the input
// whole when none; each cut short, and masked.
func TestToolInput(t *testing.T) {
	for _, tt := range []struct {
		name  string
		input map[string]any
		want  map[string]string
	}{
		{"claude's Bash", map[string]any{"command": "go test ./...", "description": "Run the tests"}, map[string]string{InputCommand: "go test ./..."}},
		{"claude's Read", map[string]any{"file_path": "/work/go.mod"}, map[string]string{InputPath: "/work/go.mod"}},
		{"claude's Grep", map[string]any{"pattern": "TODO", "path": "internal"}, map[string]string{InputPattern: "TODO", InputPath: "internal"}},
		{"agy's run_command", map[string]any{"CommandLine": "go vet ./..."}, map[string]string{InputCommand: "go vet ./..."}},
		{"agy's read_file", map[string]any{"Path": "a.txt"}, map[string]string{InputPath: "a.txt"}},
		{"a fetch", map[string]any{"url": "https://example.com", "prompt": "x"}, map[string]string{InputURL: "https://example.com"}},
		{"a todo list", map[string]any{"todos": []any{"a", "b"}}, map[string]string{InputOther: `{"todos":["a","b"]}`}},
	} {
		got, _ := ToolInput(tt.input)
		if len(got) != len(tt.want) {
			t.Errorf("%s: %v", tt.name, got)
			continue
		}
		for k, v := range tt.want {
			if got[k] != v {
				t.Errorf("%s: %s = %q, want %q", tt.name, k, got[k], v)
			}
		}
	}
	if got, _ := ToolInput(nil); got != nil {
		t.Errorf("no input: %v", got)
	}
	long, _ := ToolInput(map[string]any{"command": strings.Repeat("中", 3000)})
	if len(long[InputCommand]) > maxInput+len("…") || !strings.HasSuffix(long[InputCommand], "…") {
		t.Errorf("a long command is %d bytes", len(long[InputCommand]))
	}
	masked, n := ToolInput(map[string]any{"command": "curl -H 'Authorization: Bearer sk-ant-api03-" + strings.Repeat("a", 90) + "' https://x"})
	if n == 0 || strings.Contains(masked[InputCommand], "aaaaaaaaaa") {
		t.Errorf("a credential in a command: %q, %d masked", masked[InputCommand], n)
	}
	said, _ := ToolSaid(strings.Repeat("x", 2000))
	if len(said) > maxToolError+len("…") {
		t.Errorf("what a tool said is %d bytes", len(said))
	}
}

// A command is what it runs, with its subcommand: without the shell around
// it, and of what it chains, the first that does not set up the others.
func TestCommandHead(t *testing.T) {
	for in, want := range map[string]string{
		"go test ./...":                                             "go test",
		"go test -race ./internal/...":                              "go test",
		`/bin/bash -lc "pwd; rg --files"`:                           "pwd",
		"/bin/bash -lc 'go build ./...'":                            "go build",
		"cd web && npm run build":                                   "npm run",
		"export PATH=/usr/local/go/bin:$PATH; go test ./... -run X": "go test",
		"cat AGENTS.md .claude/rules/*.md":                          "cat",
		"git push origin main":                                      "git push",
		"rg -n 'go-version' .github | head":                         "rg",
		"ls":                                                        "ls",
		"ls -la":                                                    "ls",
		"python3 script.py":                                         "python3",
		"   ":                                                       "",
	} {
		if got := CommandHead(in); got != want {
			t.Errorf("CommandHead(%q) = %q, want %q", in, got, want)
		}
	}
}

// Tools are added up by the tool, the file, the command, the longest first.
func TestToolStats(t *testing.T) {
	at := time.Date(2026, 12, 14, 12, 0, 0, 0, time.Local)
	use := func(call string, name, key, value, status string, ms int64) Tool {
		return Tool{Call: call, Name: name, Input: map[string]string{key: value}, Status: status, MS: ms, At: at}
	}
	tools := []Tool{
		use("a", "Bash", InputCommand, "go test ./...", ToolOK, 300_000),
		use("a", "Bash", InputCommand, "go test -race ./x", ToolError, 200_000),
		use("b", "Bash", InputCommand, "go test ./...", ToolOK, 100_000),
		use("b", "Bash", InputCommand, "git push", ToolDenied, 5),
		use("a", "Read", InputPath, "go.mod", ToolOK, 30),
		use("a", "Read", InputPath, "go.mod", ToolOK, 20),
	}
	byCommand := ToolStats(tools, "command")
	if len(byCommand) != 2 || byCommand[0].Key != "go test" || byCommand[0].Uses != 3 || byCommand[0].Failed != 1 || byCommand[0].Calls != 2 || byCommand[0].Longest != 300_000 || byCommand[0].MS != 600_000 {
		t.Errorf("by command: %+v", byCommand)
	}
	if byCommand[1].Key != "git push" || byCommand[1].Denied != 1 {
		t.Errorf("the refused: %+v", byCommand[1])
	}
	byTool := ToolStats(tools, "tool")
	if len(byTool) != 2 || byTool[0].Key != "Bash" || byTool[1].Key != "Read" || byTool[1].Uses != 2 {
		t.Errorf("by tool: %+v", byTool)
	}
	byPath := ToolStats(tools, "path")
	if len(byPath) != 1 || byPath[0].Key != "go.mod" || byPath[0].Uses != 2 {
		t.Errorf("by path: %+v", byPath)
	}
}

// What the tools show could be done better: a command that takes long, one
// that fails again and again, one refused, a file read again and again in a
// call.
func TestFindings_Tools(t *testing.T) {
	at := time.Date(2026, 12, 14, 12, 0, 0, 0, time.Local)
	var tools []Tool
	add := func(call, name, key, value, status string, ms int64, err string) {
		tools = append(tools, Tool{Call: call, Seq: len(tools) + 1, Name: name, Input: map[string]string{key: value}, Status: status, MS: ms, Error: err, At: at.Add(time.Duration(len(tools)) * time.Minute)})
	}
	add("a", "Bash", InputCommand, "go test ./...", ToolOK, 5*60_000, "")
	add("b", "Bash", InputCommand, "go test -race ./internal/engine", ToolOK, 4*60_000, "")
	add("a", "Bash", InputCommand, "go build ./...", ToolOK, 30_000, "")
	for range 3 {
		add("a", "Bash", InputCommand, "npm run build", ToolError, 10_000, "sh: vite: not found")
	}
	add("b", "Bash", InputCommand, "npm run lint", ToolError, 1000, "lint failed")
	add("a", "Bash", InputCommand, "git push origin main", ToolDenied, 5, "the command policy does not allow this command")
	for range 5 {
		add("a", "Read", InputPath, "internal/engine/lane.go", ToolOK, 20, "")
	}
	for range 4 {
		add("b", "Read", InputPath, "go.mod", ToolOK, 20, "")
	}
	found := Findings(nil, tools, func(Record) Step { return Step{} })
	byKey := map[string]Finding{}
	for _, f := range found {
		byKey[f.Kind+"|"+f.Key] = f
	}
	if f := byKey["slow tool|go test"]; f.Uses != 2 || len(f.Calls) != 2 || f.Longest != 5*60_000 || f.MS != 9*60_000 {
		t.Errorf("slow: %+v", f)
	}
	if _, ok := byKey["slow tool|go build"]; ok {
		t.Error("a quick command is slow")
	}
	if f := byKey["failing tool|npm run"]; f.Uses != 4 || len(f.Why) != 2 || f.Why[0] != "lint failed" {
		t.Errorf("failing: %+v", f)
	}
	if f := byKey["denied tool|git push"]; f.Uses != 1 || f.Why[0] != "the command policy does not allow this command" {
		t.Errorf("denied: %+v", f)
	}
	if f := byKey["reread file|internal/engine/lane.go"]; f.Uses != 5 || len(f.Calls) != 1 {
		t.Errorf("reread: %+v", f)
	}
	if _, ok := byKey["reread file|go.mod"]; ok {
		t.Error("a file read four times is found")
	}
}

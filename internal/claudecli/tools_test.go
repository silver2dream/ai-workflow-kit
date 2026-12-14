package claudecli

import (
	"bufio"
	"bytes"
	"strings"
	"testing"
	"time"
)

// read follows a sample's uses of tools, an event at a time.
func read(t *testing.T, name string) (begun, ended []ToolUse, open []ToolUse) {
	t.Helper()
	var r ToolReader
	scanner := bufio.NewScanner(bytes.NewReader(sample(t, name)))
	scanner.Buffer(make([]byte, 0, 64<<10), 16<<20)
	arrived := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	for scanner.Scan() {
		e, ok := ParseEvent(scanner.Bytes())
		if !ok {
			continue
		}
		arrived = arrived.Add(time.Second)
		b, d := r.Add(e, arrived)
		begun, ended = append(begun, b...), append(ended, d...)
	}
	return begun, ended, r.Open()
}

// The run of the sample: it read a file, ran a command, had one command
// refused by a rule and one by the mode, and grepped.
func TestToolReader(t *testing.T) {
	begun, ended, open := read(t, "tools.jsonl")
	if len(begun) != 5 || len(ended) != 5 || len(open) != 0 {
		t.Fatalf("%d begun, %d ended, %d open", len(begun), len(ended), len(open))
	}
	names := []string{}
	for _, u := range ended {
		names = append(names, u.Name)
	}
	if strings.Join(names, " ") != "Read Bash Bash Bash Grep" {
		t.Errorf("tools: %v", names)
	}
	file, echo, ls, write, grep := ended[0], ended[1], ended[2], ended[3], ended[4]
	if file.Seq != 1 || grep.Seq != 5 || file.Input["file_path"] != "/work/notes.txt" || file.IsError || file.DeniedBy != "" || file.ResultBytes == 0 {
		t.Errorf("the read: %+v", file)
	}
	// The times are the events' own: the call was asked, its result came.
	if file.Ended == nil || file.Ended.Sub(file.At) != 175*time.Millisecond {
		t.Errorf("the read took %v", file.Ended.Sub(file.At))
	}
	if echo.Input["command"] != "echo measured" || echo.IsError || echo.DeniedBy != "" || echo.Ended.Sub(echo.At) != time.Second+1*time.Millisecond {
		t.Errorf("the echo: %+v, %v", echo, echo.Ended.Sub(echo.At))
	}
	if ls.DeniedBy != "rule" || !ls.IsError || ls.Said != "Permission to use Bash with command ls has been denied." {
		t.Errorf("the command a rule refused: %+v", ls)
	}
	if write.DeniedBy != "mode" || !strings.HasPrefix(write.Said, "Permission to use Bash has been denied because Claude Code is running in don't ask mode.") {
		t.Errorf("the command the mode refused: %+v", write)
	}
	if grep.Input["pattern"] != "two" || grep.IsError {
		t.Errorf("the grep: %+v", grep)
	}

	// A hook refused the command; the read it let through.
	_, ended, _ = read(t, "hook.jsonl")
	if len(ended) != 2 {
		t.Fatalf("hook: %d ended", len(ended))
	}
	bash, read2 := ended[0], ended[1]
	if bash.Name != "Bash" || bash.DeniedBy != "hook" || bash.Said != "the command policy does not allow this command" {
		t.Errorf("the command the hook refused: %+v", bash)
	}
	if read2.Name != "Read" || read2.DeniedBy != "" || read2.IsError {
		t.Errorf("the read the hook let through: %+v", read2)
	}
	// The two were asked in one turn: each took from its own asking.
	if bash.At.After(read2.At) || !bash.Ended.Before(*read2.Ended) {
		t.Errorf("two asked together: %v–%v and %v–%v", bash.At, bash.Ended, read2.At, read2.Ended)
	}

	// The answer of a schema comes through the CLI's own tool: no tool of
	// the agent's.
	begun, ended, open = read(t, "schema.jsonl")
	if len(begun)+len(ended)+len(open) != 0 {
		t.Errorf("the schema's answer is taken for a tool: %+v %+v", begun, ended)
	}

	// A run stopped before a tool's result came: the use is open.
	var r ToolReader
	e, _ := ParseEvent([]byte((`{"type":"assistant","timestamp":"2026-12-14T11:00:00.000Z","message":{"content":[{"type":"tool_use","id":"toolu_x","name":"Bash","input":{"command":"go test ./..."}}]}}`)))
	b, _ := r.Add(e, time.Now())
	if len(b) != 1 || len(r.Open()) != 1 || r.Open()[0].Input["command"] != "go test ./..." {
		t.Errorf("a use under way: %+v %+v", b, r.Open())
	}
}

// Of what the CLI says of a hook that refused a tool, what the hook said: not
// the CLI's words before it, nor the hook's command (awkit's, by its exit
// status, as a real run of claude 2.1.332 said it).
func TestHookReason(t *testing.T) {
	for said, want := range map[string]string{
		`PreToolUse:Bash hook error: ["C:/tools/awkit.exe" guard tool --role implementer --state-root "C:/work/p"]: AWK guard: git push is the engine's to do, not an agent's (git-push).`: "AWK guard: git push is the engine's to do, not an agent's (git-push).",
		"PreToolUse:Bash hook error: the command policy does not allow this command":                                                                                                       "the command policy does not allow this command",
		"PreToolUse:Bash hook error: [awkit guard tool]: ":                                                                                                                                 "PreToolUse:Bash hook error: [awkit guard tool]: ",
		"Permission to use Bash has been denied.":                                                                                                                                          "Permission to use Bash has been denied.",
	} {
		if got := hookReason(said); got != want {
			t.Errorf("hookReason(%q) = %q, want %q", said, got, want)
		}
	}
}

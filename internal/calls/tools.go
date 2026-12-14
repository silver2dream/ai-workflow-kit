package calls

import (
	"bufio"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/silver2dream/ai-workflow-kit/internal/guard"
)

// An agent uses tools within a call: each use is a line of its own, written
// as it begins (running) and again as it ends, with the call's id and its
// place in the call (seq). Read, the later line of a use stands for it
// (docs/developer/specs/model-calls, "設計與實作（M2）").

// KindTool is the kind of a tool's line.
const KindTool = "tool"

// How a tool's use ended.
const (
	ToolRunning = "running"
	ToolOK      = "ok"
	ToolError   = "error"
	ToolDenied  = "denied"
	// ToolStopped: its call was stopped before the tool's result came.
	ToolStopped = "stopped"
	// ToolLost: its call ended, or its process did, with no result of it.
	ToolLost = "lost"
)

// The input of a tool, as far as a person reads it: these keys, each at most
// maxInput bytes; what a tool takes that none of them names is its whole
// input, as JSON, under "input".
const (
	InputCommand = "command"
	InputPath    = "path"
	InputPattern = "pattern"
	InputURL     = "url"
	InputQuery   = "query"
	InputOther   = "input"
	maxInput     = 4 << 10
	maxToolError = 500
)

// Tool is one use of a tool within a call.
type Tool struct {
	V    int    `json:"v"`
	Kind string `json:"kind"`
	// Call is the call's id; Seq the use's place in it, from 1.
	Call string `json:"call"`
	Seq  int    `json:"seq"`
	// At is when it began; Ended and MS when it ended and what it took.
	At    time.Time  `json:"at"`
	Ended *time.Time `json:"ended,omitempty"`
	MS    int64      `json:"ms,omitempty"`
	// Name is the tool, by the names Claude Code gives them (Bash, Read,
	// Edit…); Native the backend's own name, when it is another.
	Name   string            `json:"tool"`
	Native string            `json:"native,omitempty"`
	Input  map[string]string `json:"input,omitempty"`
	Status string            `json:"status"`
	// DeniedBy says what refused it: a permission rule, the permission
	// mode, the command policy's hook, or the policy as agy's hook asked it.
	DeniedBy    string `json:"denied_by,omitempty"`
	ResultBytes int    `json:"result_bytes,omitempty"`
	Exit        *int   `json:"exit,omitempty"`
	Error       string `json:"error,omitempty"`
	// Parent is the tool use of a subagent this one is within.
	Parent string `json:"parent,omitempty"`
	// Redacted counts the credentials and personal data masked in its
	// input and error.
	Redacted int `json:"redacted,omitempty"`
}

// Target is what a tool was used on, in a line: its command, path, pattern,
// address or query; its input when none.
func (t Tool) Target() string {
	for _, key := range []string{InputCommand, InputPath, InputPattern, InputURL, InputQuery, InputOther} {
		if v := t.Input[key]; v != "" {
			return v
		}
	}
	return ""
}

// ToolInput picks out of a tool's input what a person reads: a command, a
// path, a pattern, an address, a query, by the names the backends give them;
// the whole input, as JSON, when it holds none of them. Each is cut to
// maxInput bytes. It returns how many credentials and pieces of personal data
// it masked.
func ToolInput(input map[string]any) (map[string]string, int) {
	if len(input) == 0 {
		return nil, 0
	}
	keys := map[string][]string{
		InputCommand: {"command", "cmd", "commandline", "command_line"},
		InputPath:    {"file_path", "path", "filepath", "notebook_path", "absolutepath", "targetfile", "directorypath", "dir"},
		InputPattern: {"pattern", "glob", "regex", "searchpattern"},
		InputURL:     {"url", "uri"},
		InputQuery:   {"query", "q"},
	}
	lower := map[string]any{}
	for k, v := range input {
		lower[strings.ToLower(k)] = v
	}
	out := map[string]string{}
	for key, names := range keys {
		for _, name := range names {
			if v, ok := lower[name]; ok {
				if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
					out[key] = s
					break
				}
			}
		}
	}
	if len(out) == 0 {
		data, err := json.Marshal(input)
		if err != nil {
			return nil, 0
		}
		out[InputOther] = string(data)
	}
	masked := 0
	for k, v := range out {
		red, found := guard.Redact(v)
		masked += len(found)
		out[k] = cut(red, maxInput)
	}
	return out, masked
}

// ToolSaid is what a failed or refused tool said, as the record keeps it: at
// most maxToolError bytes, its credentials and personal data masked.
func ToolSaid(said string) (string, int) {
	red, found := guard.Redact(strings.TrimSpace(said))
	return cut(red, maxToolError), len(found)
}

// cut is s at most n bytes, ending on a whole character.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s + "…"
}

// Begun writes that a tool's use began, in the record of the call.
func (c *Call) Begun(t Tool) {
	if c == nil || c.root == "" {
		return
	}
	t.V, t.Kind, t.Call, t.Status = Version, KindTool, c.rec.ID, ToolRunning
	t.Ended, t.MS = nil, 0
	_ = writeLine(c.root, t.At, t)
}

// Done writes how a tool's use ended, in the record of the call.
func (c *Call) Done(t Tool) {
	if c == nil || c.root == "" {
		return
	}
	t.V, t.Kind, t.Call = Version, KindTool, c.rec.ID
	if t.Ended != nil && t.MS == 0 {
		t.MS = t.Ended.Sub(t.At).Milliseconds()
	}
	_ = writeLine(c.root, t.At, t)
}

// ToolsOf reads the tools the calls of records used, in the order they were
// used: each use as its last line says. A use still running whose call no
// longer runs (it ended, or its process is gone: the call's status says) was
// lost. No call, no tool.
func ToolsOf(root string, records []Record) ([]Tool, error) {
	if len(records) == 0 {
		return nil, nil
	}
	want := make(map[string]bool, len(records))
	running := map[string]bool{}
	for _, r := range records {
		want[r.ID] = true
		if r.Status == Running {
			running[r.ID] = true
		}
	}
	type key struct {
		call string
		seq  int
	}
	uses := map[key]Tool{}
	err := filepath.WalkDir(Dir(root), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if d.IsDir() {
			if path == BodiesDir(root) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".jsonl") {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		scanner := bufio.NewScanner(f)
		scanner.Buffer(make([]byte, 0, 64<<10), 8<<20)
		for scanner.Scan() {
			// Every line is read as JSON: a line is a tool's by its kind,
			// however the JSON is spaced.
			var t Tool
			if json.Unmarshal(scanner.Bytes(), &t) != nil || t.Kind != KindTool || t.Call == "" {
				continue
			}
			if !want[t.Call] {
				continue
			}
			k := key{t.Call, t.Seq}
			// A use's ending stands for its beginning, wherever each is.
			if had, ok := uses[k]; ok && had.Status != ToolRunning && t.Status == ToolRunning {
				continue
			}
			uses[k] = t
		}
		return scanner.Err()
	})
	if err != nil {
		return nil, err
	}
	out := make([]Tool, 0, len(uses))
	for _, t := range uses {
		if t.Status == ToolRunning && !running[t.Call] {
			t.Status = ToolLost
		}
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].At.Equal(out[j].At) {
			return out[i].At.Before(out[j].At)
		}
		if out[i].Call != out[j].Call {
			return out[i].Call < out[j].Call
		}
		return out[i].Seq < out[j].Seq
	})
	return out, nil
}

// ToolGroup is what the uses of one key of tools took.
type ToolGroup struct {
	Key    string `json:"key"`
	Uses   int    `json:"uses"`
	Failed int    `json:"failed"`
	Denied int    `json:"denied"`
	// MS is what the uses that ended took; Longest the longest of them.
	MS      int64 `json:"ms"`
	Longest int64 `json:"longest"`
	// Calls counts the calls they were used in.
	Calls int `json:"calls"`
}

// The keys tools are added up by.
var ToolKeys = []string{"tool", "path", "command"}

// ToolKeyOf is the key a tool's use is added up by: the tool; the file it
// was used on; the command it ran, by its first two words (go test, npm run).
// "" when it has none.
func ToolKeyOf(t Tool, by string) string {
	switch by {
	case "tool":
		return t.Name
	case "path":
		return t.Input[InputPath]
	case "command":
		return CommandHead(t.Input[InputCommand])
	}
	return ""
}

// CommandHead is what a command is, for adding commands up: the program it
// runs, with its subcommand when it has one (go test, npm run, git push);
// without the shell around it (bash -lc, powershell -Command), and of the
// commands it chains (a; b, a && b, a | b), the first that is not a cd or an
// export setting up the others.
func CommandHead(command string) string {
	c := strings.TrimSpace(command)
	for _, shell := range []string{"/bin/bash -lc ", "bash -lc ", "/bin/sh -c ", "sh -c ", "powershell -Command ", "pwsh -Command ", "cmd /c "} {
		if rest, ok := strings.CutPrefix(c, shell); ok {
			c = strings.Trim(strings.TrimSpace(rest), `"'`)
		}
	}
	for _, part := range commandParts(c) {
		fields := strings.Fields(part)
		if len(fields) == 0 || fields[0] == "cd" || fields[0] == "export" || fields[0] == "set" {
			continue
		}
		if len(fields) > 1 && subcommand(fields[1]) {
			return fields[0] + " " + fields[1]
		}
		return fields[0]
	}
	return ""
}

// commandParts are the commands a command line chains, in order.
func commandParts(c string) []string {
	var parts []string
	for _, line := range strings.Split(c, "\n") {
		for _, sep := range []string{"&&", "||", ";", "|"} {
			line = strings.ReplaceAll(line, sep, "\x00")
		}
		parts = append(parts, strings.Split(line, "\x00")...)
	}
	return parts
}

// subcommand says whether a word after a program is its subcommand (test,
// run, push), not an argument: lowercase letters, digits and dashes, not
// starting with a dash.
func subcommand(word string) bool {
	if word == "" || word[0] == '-' {
		return false
	}
	for _, r := range word {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
			return false
		}
	}
	return true
}

// ToolStats adds tools' uses up by a key, the ones that took longest first;
// uses with no key are left out.
func ToolStats(tools []Tool, by string) []ToolGroup {
	groups := map[string]*ToolGroup{}
	calls := map[string]map[string]bool{}
	for _, t := range tools {
		key := ToolKeyOf(t, by)
		if key == "" {
			continue
		}
		g := groups[key]
		if g == nil {
			g = &ToolGroup{Key: key}
			groups[key] = g
			calls[key] = map[string]bool{}
		}
		g.Uses++
		switch t.Status {
		case ToolError:
			g.Failed++
		case ToolDenied:
			g.Denied++
		}
		g.MS += t.MS
		g.Longest = max(g.Longest, t.MS)
		calls[key][t.Call] = true
	}
	out := make([]ToolGroup, 0, len(groups))
	for key, g := range groups {
		g.Calls = len(calls[key])
		out = append(out, *g)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].MS != out[j].MS {
			return out[i].MS > out[j].MS
		}
		if out[i].Uses != out[j].Uses {
			return out[i].Uses > out[j].Uses
		}
		return out[i].Key < out[j].Key
	})
	return out
}

// Summary is what a call's uses of tools come to, for its line.
func Summary(tools []Tool) *Tools {
	if len(tools) == 0 {
		return nil
	}
	s := &Tools{Count: len(tools)}
	for _, t := range tools {
		switch t.Status {
		case ToolDenied:
			s.Denied++
		case ToolError:
			s.Failed++
		}
	}
	return s
}

package agent

import (
	"bytes"
	"encoding/json"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/agycli"
	modelcalls "github.com/silver2dream/ai-workflow-kit/internal/calls"
	"github.com/silver2dream/ai-workflow-kit/internal/claudecli"
)

// A run's tools are on the record of model calls as they are used: the
// runtime reads the CLI's output a line at a time, as it comes, and the
// adapter's watcher turns the lines into tools that began and ended
// (docs/developer/specs/model-calls, "設計與實作（M2）").

// watcher reads a run's output as it comes.
type watcher interface {
	// line is a line of the output, which came at at.
	line(data []byte, at time.Time)
	// end is called once the run is over (stopped says it was stopped): the
	// uses still open are ended, and every use of the run is returned.
	end(stopped bool) []modelcalls.Tool
}

// lineSplitter gives a watcher the lines of what is written to it, each as
// it is ended, with the time it came.
type lineSplitter struct {
	w       watcher
	now     func() time.Time
	pending []byte
}

func (s *lineSplitter) Write(p []byte) (int, error) {
	s.pending = append(s.pending, p...)
	for {
		i := bytes.IndexByte(s.pending, '\n')
		if i < 0 {
			break
		}
		line := bytes.TrimRight(s.pending[:i], "\r")
		if len(bytes.TrimSpace(line)) > 0 {
			s.w.line(line, s.now())
		}
		s.pending = s.pending[i+1:]
	}
	// A line longer than any event is not held on to.
	if len(s.pending) > 64<<20 {
		s.pending = s.pending[:0]
	}
	return len(p), nil
}

// flush gives the watcher what was written after the last line break.
func (s *lineSplitter) flush() {
	if len(bytes.TrimSpace(s.pending)) > 0 {
		s.w.line(bytes.TrimRight(s.pending, "\r"), s.now())
	}
	s.pending = nil
}

// uses keeps a run's uses of tools: what was written of each, in order.
type uses struct {
	mu   sync.Mutex
	call *modelcalls.Call
	all  []modelcalls.Tool
	open map[int]int // seq -> index in all, of the uses under way
}

func (u *uses) begin(t modelcalls.Tool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.open == nil {
		u.open = map[int]int{}
	}
	t.Status = modelcalls.ToolRunning
	u.open[t.Seq] = len(u.all)
	u.all = append(u.all, t)
	u.call.Begun(t)
}

func (u *uses) done(t modelcalls.Tool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if i, ok := u.open[t.Seq]; ok {
		delete(u.open, t.Seq)
		u.all[i] = t
	} else {
		u.all = append(u.all, t)
	}
	u.call.Done(t)
}

// finish ends the uses still open, stopped or lost, at at, and returns them
// all.
func (u *uses) finish(stopped bool, at time.Time) []modelcalls.Tool {
	u.mu.Lock()
	open := make([]int, 0, len(u.open))
	for _, i := range u.open {
		open = append(open, i)
	}
	u.mu.Unlock()
	sort.Ints(open)
	for _, i := range open {
		u.mu.Lock()
		t := u.all[i]
		u.mu.Unlock()
		t.Status = modelcalls.ToolLost
		if stopped {
			t.Status = modelcalls.ToolStopped
		}
		end := at
		t.Ended = &end
		t.MS = end.Sub(t.At).Milliseconds()
		u.done(t)
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]modelcalls.Tool(nil), u.all...)
}

// toolOf is a use as the record keeps it: its input picked and masked.
func toolOf(seq int, name, native string, input map[string]any, at time.Time) modelcalls.Tool {
	picked, masked := modelcalls.ToolInput(input)
	return modelcalls.Tool{Seq: seq, Name: name, Native: native, Input: picked, At: at, Redacted: masked}
}

// ended is a use with how it ended.
func ended(t modelcalls.Tool, at time.Time, status, deniedBy, said string, bytes int, exit *int) modelcalls.Tool {
	end := at
	t.Ended, t.MS = &end, max(0, end.Sub(t.At).Milliseconds())
	t.Status, t.DeniedBy, t.ResultBytes, t.Exit = status, deniedBy, bytes, exit
	if said != "" && (status == modelcalls.ToolError || status == modelcalls.ToolDenied) {
		var masked int
		t.Error, masked = modelcalls.ToolSaid(said)
		t.Redacted += masked
	}
	return t
}

// claudeWatcher follows a Claude CLI's events: a tool begins when the model
// asks for it and ends when its result comes, at the events' own times.
type claudeWatcher struct {
	uses
	reader claudeToolReader
	last   time.Time
}

// claudeToolReader is the stream's reader of tools (package claudecli).
type claudeToolReader = claudecli.ToolReader

func (claudeAdapter) watch(c *modelcalls.Call, _ runFiles, _ Envelope) watcher {
	return &claudeWatcher{uses: uses{call: c}}
}

func (w *claudeWatcher) line(data []byte, at time.Time) {
	e, ok := claudecli.ParseEvent(data)
	if !ok {
		return
	}
	w.last = at
	begun, done := w.reader.Add(e, at)
	for _, u := range begun {
		t := toolOf(u.Seq, u.Name, "", u.Input, u.At)
		t.Parent = u.Parent
		w.begin(t)
	}
	for _, u := range done {
		t := toolOf(u.Seq, u.Name, "", u.Input, u.At)
		t.Parent = u.Parent
		status := modelcalls.ToolOK
		switch {
		case u.DeniedBy != "":
			status = modelcalls.ToolDenied
		case u.IsError:
			status = modelcalls.ToolError
		}
		w.done(ended(t, *u.Ended, status, u.DeniedBy, u.Said, u.ResultBytes, nil))
	}
}

func (w *claudeWatcher) end(stopped bool) []modelcalls.Tool {
	at := w.last
	if at.IsZero() {
		at = time.Now()
	}
	return w.finish(stopped, at)
}

// codexNames are the Claude Code names of codex's items.
var codexNames = map[string]string{
	"command_execution": "Bash",
	"file_change":       "Edit",
	"mcp_tool_call":     "MCP",
	"web_search":        "WebSearch",
}

// codexWatcher follows codex's events: its items have no times, so a tool
// begins and ends when its line came.
type codexWatcher struct {
	uses
	seq   int
	items map[string][]int // the item's id -> the seqs of its uses
	last  time.Time
}

func (codexAdapter) watch(c *modelcalls.Call, _ runFiles, _ Envelope) watcher {
	return &codexWatcher{uses: uses{call: c}, items: map[string][]int{}}
}

// codexItem is the part of an item of codex's events a tool's use is read
// from.
type codexItem struct {
	ID               string `json:"id"`
	Type             string `json:"type"`
	Command          string `json:"command"`
	AggregatedOutput string `json:"aggregated_output"`
	ExitCode         *int   `json:"exit_code"`
	Status           string `json:"status"`
	Changes          []struct {
		Path string `json:"path"`
		Kind string `json:"kind"`
	} `json:"changes"`
	Server string          `json:"server"`
	Tool   string          `json:"tool"`
	Query  string          `json:"query"`
	Error  json.RawMessage `json:"error"`
}

// inputs are the inputs of an item's uses: one, or one a file it changed.
func (it codexItem) inputs() []map[string]any {
	switch it.Type {
	case "command_execution":
		return []map[string]any{{"command": it.Command}}
	case "file_change":
		var out []map[string]any
		for _, c := range it.Changes {
			out = append(out, map[string]any{"path": c.Path, "kind": c.Kind})
		}
		if len(out) == 0 {
			out = append(out, map[string]any{})
		}
		return out
	case "mcp_tool_call":
		return []map[string]any{{"server": it.Server, "tool": it.Tool}}
	case "web_search":
		return []map[string]any{{"query": it.Query}}
	}
	return nil
}

func (w *codexWatcher) line(data []byte, at time.Time) {
	var e struct {
		Type string     `json:"type"`
		Item *codexItem `json:"item"`
	}
	if json.Unmarshal(data, &e) != nil || e.Item == nil {
		return
	}
	w.last = at
	it := *e.Item
	name, ok := codexNames[it.Type]
	if !ok {
		return // a message, its reasoning, its list of things to do
	}
	switch e.Type {
	case "item.started":
		if _, began := w.items[it.ID]; began {
			return
		}
		for _, input := range it.inputs() {
			w.seq++
			w.items[it.ID] = append(w.items[it.ID], w.seq)
			w.begin(toolOf(w.seq, name, it.Type, input, at))
		}
	case "item.completed":
		seqs, began := w.items[it.ID]
		inputs := it.inputs()
		if !began {
			// Done in one line: it began as it ended.
			for range inputs {
				w.seq++
				seqs = append(seqs, w.seq)
			}
			w.items[it.ID] = seqs
		}
		status, deniedBy := modelcalls.ToolOK, ""
		switch {
		case it.Status == "declined":
			status, deniedBy = modelcalls.ToolDenied, "sandbox"
		case it.Status == "failed", it.ExitCode != nil && *it.ExitCode != 0:
			status = modelcalls.ToolError
		}
		said := it.AggregatedOutput
		if len(it.Error) > 0 && string(it.Error) != "null" {
			said = string(it.Error)
		}
		for i, seq := range seqs {
			input := map[string]any{}
			if i < len(inputs) {
				input = inputs[i]
			}
			began := at
			w.mu.Lock()
			if j, ok := w.open[seq]; ok {
				began = w.all[j].At
			}
			w.mu.Unlock()
			t := toolOf(seq, name, it.Type, input, began)
			w.done(ended(t, at, status, deniedBy, said, len(it.AggregatedOutput), it.ExitCode))
		}
	}
}

func (w *codexWatcher) end(stopped bool) []modelcalls.Tool {
	at := w.last
	if at.IsZero() {
		at = time.Now()
	}
	return w.finish(stopped, at)
}

// agyNames are the Claude Code names of agy's tools.
var agyNames = map[string]string{
	"read_file":    "Read",
	"view_file":    "Read",
	"write_file":   "Write",
	"edit_file":    "Edit",
	"replace_file": "Edit",
	"run_command":  "Bash",
	"list_dir":     "LS",
	"grep_search":  "Grep",
	"find_by_name": "Glob",
}

// agyStep is a tool's step of an agy run, as its output says it.
type agyStep struct {
	index    int
	tool     string
	at       time.Time
	ended    *time.Time
	failed   bool
	duration float64
}

// agyWatcher follows agy's steps: a tool's step begins when its line says
// it is active and ends when a line says it is done (or failed). Its input
// is in what agy's hook was given, which the hook keeps on the run's record
// of checked calls: so the uses are written once the run is over, with the
// times their lines came.
type agyWatcher struct {
	call    *modelcalls.Call
	files   runFiles
	env     Envelope
	steps   map[int]*agyStep
	order   []int
	last    time.Time
	checked func() []agycli.Checked
}

func (agyAdapter) watch(c *modelcalls.Call, files runFiles, env Envelope) watcher {
	w := &agyWatcher{call: c, files: files, env: env, steps: map[int]*agyStep{}}
	w.checked = func() []agycli.Checked {
		if env.Container != nil {
			if env.Container.Checked != nil {
				return env.Container.Checked()
			}
			return nil
		}
		if data, err := files.read(agycli.CheckedFile); err == nil {
			return agycli.ReadChecked(data)
		}
		return nil
	}
	return w
}

func (w *agyWatcher) line(data []byte, at time.Time) {
	var e struct {
		Event string `json:"event"`
		Step  *struct {
			Type     string  `json:"step_type"`
			Index    int     `json:"step_index"`
			Tool     string  `json:"tool_name"`
			State    string  `json:"state"`
			Duration float64 `json:"duration_seconds"`
		} `json:"step_update"`
	}
	if json.Unmarshal(data, &e) != nil || e.Event != "step_update" || e.Step == nil || e.Step.Type != "tool" || e.Step.Tool == "" {
		return
	}
	w.last = at
	s, ok := w.steps[e.Step.Index]
	if !ok {
		s = &agyStep{index: e.Step.Index, tool: e.Step.Tool, at: at}
		w.steps[e.Step.Index] = s
		w.order = append(w.order, e.Step.Index)
	}
	switch strings.ToUpper(e.Step.State) {
	case "DONE", "ERROR", "FAILED", "CANCELED", "CANCELLED":
		if s.ended == nil {
			end := at
			s.ended = &end
			s.failed = strings.ToUpper(e.Step.State) != "DONE"
			s.duration = e.Step.Duration
		}
	}
}

func (w *agyWatcher) end(stopped bool) []modelcalls.Tool {
	checks := map[int]agycli.Checked{}
	for _, c := range w.checked() {
		checks[c.Step] = c
	}
	at := w.last
	if at.IsZero() {
		at = time.Now()
	}
	u := uses{call: w.call}
	for seq, index := range w.order {
		s := w.steps[index]
		name, ok := agyNames[s.tool]
		if !ok {
			name = s.tool
		}
		c := checks[index]
		t := modelcalls.Tool{Seq: seq + 1, Name: name, Native: s.tool, Input: c.Input, At: s.at}
		if name == s.tool {
			t.Native = ""
		}
		// Written once the run is over, each use is written once, as it
		// ended.
		switch {
		case c.Tool != "" && !c.Allowed:
			u.done(ended(t, endOf(s, at), modelcalls.ToolDenied, "policy", c.Why, 0, nil))
		case s.ended == nil:
			status := modelcalls.ToolLost
			if stopped {
				status = modelcalls.ToolStopped
			}
			u.done(ended(t, at, status, "", "", 0, nil))
		case s.failed:
			u.done(ended(t, endOf(s, at), modelcalls.ToolError, "", "", 0, nil))
		default:
			u.done(ended(t, endOf(s, at), modelcalls.ToolOK, "", "", 0, nil))
		}
	}
	return u.finish(stopped, at)
}

// endOf is when a step ended: what agy says it took, from when its first line
// came, when it says; when its last line came, when not.
func endOf(s *agyStep, last time.Time) time.Time {
	if s.duration > 0 {
		return s.at.Add(time.Duration(s.duration * float64(time.Second)))
	}
	if s.ended != nil {
		return *s.ended
	}
	return last
}

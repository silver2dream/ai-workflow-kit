package calls

import (
	"math"
	"slices"
	"sort"
	"strings"
)

// Findings are what the record shows could be done better: answers that were
// of no use, steps that think at length, calls that take long, documents
// carried into question after question, steps asked again. Each is found by a
// fixed rule (the limits below), with its numbers and the calls it rests on,
// so that a person can look at them (docs/developer/specs/council-time,
// "可以改善的地方").

// The kinds of a finding.
const (
	// FindingWasted: answers of no use, by why.
	FindingWasted = "wasted"
	// FindingThinking: a kind of step whose output is mostly thinking.
	FindingThinking = "thinking"
	// FindingLong: calls of a kind of step that took long, one at a time.
	FindingLong = "long"
	// FindingInputs: a document carried into many questions.
	FindingInputs = "inputs"
	// FindingAgain: a kind of step asked again, or for what its answer left
	// undone.
	FindingAgain = "again"
	// FindingSlowTool: a command, or a tool, that took long at a time.
	FindingSlowTool = "slow tool"
	// FindingFailingTool: a command, or a tool, that failed again and again.
	FindingFailingTool = "failing tool"
	// FindingDeniedTool: a command, or a tool, an agent was refused.
	FindingDeniedTool = "denied tool"
	// FindingRereadFile: a file a call read again and again.
	FindingRereadFile = "reread file"
)

// ToolFinding says whether a kind of finding is of the uses of tools: of
// their time and how they ended, not of the calls' cost.
func ToolFinding(kind string) bool {
	switch kind {
	case FindingSlowTool, FindingFailingTool, FindingDeniedTool, FindingRereadFile:
		return true
	}
	return false
}

// The limits of the rules.
const (
	// A kind of step thinks at length when at least this share of its
	// output is thinking, over at least thinkingMinMS of calls.
	thinkingShare = 0.5
	thinkingMinMS = 10 * 60 * 1000
	// A call is long from longMS.
	longMS = 15 * 60 * 1000
	// A document weighs on the questions when it is carried into at least
	// inputsMinCalls of them, inputsMinBytes in all.
	inputsMinCalls = 3
	inputsMinBytes = 200 * 1000
	// A tool is slow from slowToolMS at a time; one fails again and again
	// from failingToolUses failures; a call reads a file again and again
	// from rereadFileUses reads of it.
	slowToolMS      = 2 * 60 * 1000
	failingToolUses = 3
	rereadFileUses  = 5
)

// Step is what a call's step is, for the findings: its kind (a step of a
// meeting, or the role of an engine's agent), and whether it asked again for
// an answer that could not be used (Again) or for what an answer left undone
// (Rest).
type Step struct {
	Kind  string
	Again bool
	Rest  bool
}

// Finding is one thing the record shows could be done better.
type Finding struct {
	Kind string `json:"kind"`
	// Key is what it is about: why the answers were of no use, the kind of
	// step, the document.
	Key string `json:"key"`
	// Calls are the calls it rests on, the latest first.
	Calls []string `json:"calls"`
	// MS, USD and UnknownUSD are what those calls took.
	MS         int64   `json:"ms"`
	USD        float64 `json:"usd"`
	UnknownUSD int     `json:"unknown_usd"`
	// Why are the reasons the answers were of no use, each once.
	Why []string `json:"why,omitempty"`
	// Thinking and Output are the thinking and the output of the calls
	// (thinking).
	Thinking int64 `json:"thinking,omitempty"`
	Output   int64 `json:"output,omitempty"`
	// Bytes is how much of the document the questions carried (inputs).
	Bytes int64 `json:"bytes,omitempty"`
	// Uses are the uses of the tool or the file it is about, and Longest
	// the longest of them (the findings of tools).
	Uses    int   `json:"uses,omitempty"`
	Longest int64 `json:"longest,omitempty"`
}

// finding gathers the calls of one finding.
type finding struct {
	Finding
	seen map[string]bool
}

func (f *finding) add(r Record) {
	if f.seen == nil {
		f.seen = map[string]bool{}
	}
	if f.seen[r.ID] {
		return
	}
	f.seen[r.ID] = true
	f.Calls = append(f.Calls, r.ID)
	f.MS += r.MS
	if r.Usage != nil && r.Usage.USDKnown {
		f.USD += r.Usage.USD
	} else {
		// One that said nothing of its use, or was lost before it ended.
		f.UnknownUSD++
	}
}

func (f *finding) why(text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	if i := strings.IndexByte(text, '\n'); i >= 0 {
		text = text[:i]
	}
	for _, w := range f.Why {
		if w == text {
			return
		}
	}
	f.Why = append(f.Why, text)
}

// Findings are what the records and their uses of tools show could be done
// better, the ones that took the most time first. stepOf says what each
// call's step is.
func Findings(records []Record, tools []Tool, stepOf func(Record) Step) []Finding {
	groups := map[[2]string]*finding{}
	get := func(kind, key string) *finding {
		k := [2]string{kind, key}
		if groups[k] == nil {
			groups[k] = &finding{Finding: Finding{Kind: kind, Key: key}}
		}
		return groups[k]
	}
	// The latest first: what a person looks at first.
	ordered := append([]Record(nil), records...)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].At.After(ordered[j].At) })

	type carried struct {
		calls []Record
		bytes int64
	}
	inputs := map[string]*carried{}
	var inputOrder []string
	for _, r := range ordered {
		step := stepOf(r)
		if wasted, why := Wasted(r); wasted {
			f := get(FindingWasted, why)
			f.add(r)
			switch {
			case r.Outcome != nil && !r.Outcome.Used:
				f.why(r.Outcome.Why)
			default:
				f.why(r.Error)
			}
		}
		if r.Usage != nil && r.Usage.Thinking != nil && step.Kind != "" {
			f := get(FindingThinking, step.Kind)
			f.add(r)
			f.Thinking += int64(*r.Usage.Thinking)
			f.Output += int64(r.Usage.Output)
		}
		if r.MS >= longMS && r.Status != Running {
			get(FindingLong, step.Kind).add(r)
		}
		if step.Again || step.Rest {
			get(FindingAgain, step.Kind).add(r)
		}
		for _, file := range r.Files {
			c := inputs[file.Path]
			if c == nil {
				c = &carried{}
				inputs[file.Path] = c
				inputOrder = append(inputOrder, file.Path)
			}
			c.calls = append(c.calls, r)
			c.bytes += int64(file.Bytes)
		}
	}
	for _, path := range inputOrder {
		c := inputs[path]
		if len(c.calls) < inputsMinCalls || c.bytes < inputsMinBytes {
			continue
		}
		f := get(FindingInputs, path)
		for _, r := range c.calls {
			f.add(r)
		}
		f.Bytes = c.bytes
	}

	var out []Finding
	for k, f := range groups {
		if k[0] == FindingThinking && (float64(f.Thinking) < thinkingShare*float64(f.Output) || f.MS < thinkingMinMS || f.Output == 0) {
			continue
		}
		f.USD = math.Round(f.USD*1e6) / 1e6
		out = append(out, f.Finding)
	}
	out = append(out, toolFindings(tools)...)
	sort.Slice(out, func(i, j int) bool {
		if out[i].MS != out[j].MS {
			return out[i].MS > out[j].MS
		}
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		return out[i].Key < out[j].Key
	})
	return out
}

// toolKey is what a use of a tool is about, for the findings: the command it
// ran, by its first words; the tool, when it ran none.
func toolKey(t Tool) string {
	if head := CommandHead(t.Input[InputCommand]); head != "" {
		return head
	}
	return t.Name
}

// toolFinding gathers the uses of one finding of tools.
type toolFinding struct {
	Finding
	calls map[string]bool
}

func (f *toolFinding) add(t Tool) {
	if f.calls == nil {
		f.calls = map[string]bool{}
	}
	if !f.calls[t.Call] {
		f.calls[t.Call] = true
		f.Calls = append(f.Calls, t.Call)
	}
	f.Uses++
	f.MS += t.MS
	f.Longest = max(f.Longest, t.MS)
}

func (f *toolFinding) why(text string) {
	text = strings.TrimSpace(text)
	if i := strings.IndexByte(text, '\n'); i >= 0 {
		text = text[:i]
	}
	if text == "" || slices.Contains(f.Why, text) {
		return
	}
	f.Why = append(f.Why, text)
}

// toolFindings are what the uses of tools show could be done better: a
// command or a tool that took long, failed again and again, or was refused;
// a file a call read again and again. The latest uses first.
func toolFindings(tools []Tool) []Finding {
	ordered := append([]Tool(nil), tools...)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].At.After(ordered[j].At) })
	groups := map[[2]string]*toolFinding{}
	get := func(kind, key string) *toolFinding {
		k := [2]string{kind, key}
		if groups[k] == nil {
			groups[k] = &toolFinding{Finding: Finding{Kind: kind, Key: key}}
		}
		return groups[k]
	}
	failures := map[string]int{}
	reads := map[[2]string][]Tool{}
	for _, t := range ordered {
		key := toolKey(t)
		if t.MS >= slowToolMS && t.Status != ToolRunning {
			get(FindingSlowTool, key).add(t)
		}
		switch t.Status {
		case ToolError:
			failures[key]++
			f := get(FindingFailingTool, key)
			f.add(t)
			f.why(t.Error)
		case ToolDenied:
			f := get(FindingDeniedTool, key)
			f.add(t)
			f.why(t.Error)
		}
		if t.Name == "Read" && t.Input[InputPath] != "" {
			k := [2]string{t.Call, t.Input[InputPath]}
			reads[k] = append(reads[k], t)
		}
	}
	for k, uses := range reads {
		if len(uses) < rereadFileUses {
			continue
		}
		f := get(FindingRereadFile, k[1])
		for _, t := range uses {
			f.add(t)
		}
	}
	var out []Finding
	for k, f := range groups {
		if k[0] == FindingFailingTool && failures[k[1]] < failingToolUses {
			continue
		}
		out = append(out, f.Finding)
	}
	return out
}

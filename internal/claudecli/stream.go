package claudecli

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"time"
)

// StreamArgs are the flags that have the CLI say what it does as it does it:
// one JSON event a line, the last of them its result
// (`--output-format stream-json`, which `--print` takes only with
// `--verbose`). Measured on claude 2.1.332 (docs/developer/specs/council-time,
// "量到的").
var StreamArgs = []string{"--output-format", "stream-json", "--verbose"}

// Result is the CLI's result: the last event of a stream, and the whole of
// what `--output-format json` writes.
type Result struct {
	Type             string          `json:"type"`
	Subtype          string          `json:"subtype"`
	IsError          bool            `json:"is_error"`
	Result           string          `json:"result"`
	StructuredOutput json.RawMessage `json:"structured_output"`
	NumTurns         int             `json:"num_turns"`
	DurationMS       int64           `json:"duration_ms"`
	TotalCostUSD     float64         `json:"total_cost_usd"`
	Usage            struct {
		InputTokens         int `json:"input_tokens"`
		OutputTokens        int `json:"output_tokens"`
		CacheReadTokens     int `json:"cache_read_input_tokens"`
		CacheCreationTokens int `json:"cache_creation_input_tokens"`
		// OutputDetails says how many of the output tokens were thinking;
		// a CLI too old to say leaves it out.
		OutputDetails *struct {
			ThinkingTokens int `json:"thinking_tokens"`
		} `json:"output_tokens_details"`
	} `json:"usage"`
	PermissionDenials []json.RawMessage `json:"permission_denials"`
}

// Thinking is how many of the result's output tokens were thinking; false
// when the CLI did not say.
func (r Result) Thinking() (int, bool) {
	if r.Usage.OutputDetails == nil {
		return 0, false
	}
	return r.Usage.OutputDetails.ThinkingTokens, true
}

// Phases are how a run's time went, as its events say, in milliseconds: the
// model thinking (what the CLI says each thinking block took), the model
// writing (answers and the input of tools: from the event before each such
// block to its end, so a turn that does not think first counts the wait for
// its first token here), and waiting for tools (from the model handing its
// tool calls to their results coming back). Known says the run's events had
// times to read them from.
type Phases struct {
	Thinking, Writing, Tools int64
	Known                    bool
}

// Stream is what a run's events say: its result, and how its time went.
type Stream struct {
	Result Result
	Phases Phases
	// Events are the events read, in order; a line that is no event is left
	// out.
	Events []Event
}

// Event is one line of the stream, as far as it is read.
type Event struct {
	Type    string `json:"type"`
	Subtype string `json:"subtype"`
	// Timestamp is when the CLI wrote it: assistant and user events have it.
	Timestamp *time.Time `json:"timestamp"`
	// ThinkingMS is what a thinking block took.
	ThinkingMS int64 `json:"thinking_duration_ms"`
	// ParentToolUseID names the tool call of a subagent an event is of.
	ParentToolUseID string `json:"parent_tool_use_id"`
	// Message is an assistant's or a user's message. The CLI's "message" is
	// that object there, and a sentence in a permission_denied event
	// (DeniedMessage).
	Message *Message        `json:"-"`
	Said    json.RawMessage `json:"message"`
	// ToolUseResult is what a tool gave back, as the CLI reads it, and
	// ToolResultMeta what the permission rules decided of each call.
	ToolUseResult  json.RawMessage  `json:"tool_use_result"`
	ToolResultMeta []ToolResultMeta `json:"tool_result_meta"`
	// Of a permission_denied event: the tool and why.
	ToolName           string `json:"tool_name"`
	ToolUseID          string `json:"tool_use_id"`
	DecisionReasonType string `json:"decision_reason_type"`
	DeniedMessage      string `json:"-"`
	raw                []byte
}

// Raw is the event's line as the CLI wrote it.
func (e Event) Raw() []byte { return e.raw }

// Message is the message of an assistant or user event.
type Message struct {
	Content []Block `json:"content"`
}

// Block is a block of a message: thinking, text, a tool call (tool_use), or
// its result (tool_result).
type Block struct {
	Type string `json:"type"`
	// Of a tool call.
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
	// Of a tool's result.
	ToolUseID string          `json:"tool_use_id"`
	IsError   bool            `json:"is_error"`
	Content   json.RawMessage `json:"content"`
	// Of text.
	Text string `json:"text"`
}

// ToolResultMeta is what the CLI says of a tool call's permission.
type ToolResultMeta struct {
	ID                 string `json:"id"`
	NonExecutionKind   string `json:"non_execution_kind"`
	PermissionDecision struct {
		Decision   string `json:"decision"`
		Source     string `json:"source"`
		ReasonType string `json:"reason_type"`
	} `json:"permission_decision"`
}

// ErrNoResult is a stream that ends with no result.
var ErrNoResult = errors.New("the claude CLI's events end with no result")

// ParseEvent reads one line of a stream; false when it is no event.
func ParseEvent(line []byte) (Event, bool) {
	line = bytes.TrimSpace(line)
	if len(line) == 0 || line[0] != '{' {
		return Event{}, false
	}
	var e Event
	if json.Unmarshal(line, &e) != nil || e.Type == "" {
		return Event{}, false
	}
	if said := bytes.TrimSpace(e.Said); len(said) > 0 {
		switch said[0] {
		case '{':
			var m Message
			if json.Unmarshal(said, &m) == nil {
				e.Message = &m
			}
		case '"':
			_ = json.Unmarshal(said, &e.DeniedMessage)
		}
	}
	e.Said = nil
	e.raw = append([]byte(nil), line...)
	return e, true
}

// ReadStream reads a run's events: its result (the last result event) and
// how its time went. A stream with no result is ErrNoResult, with what was
// read of it.
func ReadStream(stdout []byte) (Stream, error) {
	var s Stream
	var found bool
	var timer PhaseTimer
	scanner := bufio.NewScanner(bytes.NewReader(stdout))
	scanner.Buffer(make([]byte, 0, 64<<10), 64<<20)
	for scanner.Scan() {
		e, ok := ParseEvent(scanner.Bytes())
		if !ok {
			continue
		}
		s.Events = append(s.Events, e)
		timer.Add(e)
		if e.Type == "result" {
			var r Result
			if json.Unmarshal(e.raw, &r) == nil {
				s.Result, found = r, true
			}
		}
	}
	s.Phases = timer.Phases()
	if !found {
		return s, ErrNoResult
	}
	return s, nil
}

// ReadResult reads the CLI's result from what it wrote: a stream of events,
// or the one JSON object of `--output-format json`.
func ReadResult(stdout []byte) (Result, error) {
	var r Result
	if json.Unmarshal(bytes.TrimSpace(stdout), &r) == nil && r.Type == "result" {
		return r, nil
	}
	s, err := ReadStream(stdout)
	return s.Result, err
}

// PhaseTimer adds a run's time up as its events come, into Phases: the time
// between two events with times goes to what the later one is. Events are
// given in the order the CLI wrote them.
type PhaseTimer struct {
	phases Phases
	last   *time.Time
}

// Add takes the next event of the run.
func (t *PhaseTimer) Add(e Event) {
	if e.Timestamp == nil || e.Message == nil || (e.Type != "assistant" && e.Type != "user") {
		return
	}
	at := *e.Timestamp
	if t.last == nil {
		// Before the first event: starting, and the first request. A
		// thinking block's own time is known all the same.
		if e.Type == "assistant" && e.ThinkingMS > 0 && hasBlock(e, "thinking") {
			t.phases.Thinking += e.ThinkingMS
		}
		t.phases.Known = true
		t.last = &at
		return
	}
	gap := at.Sub(*t.last).Milliseconds()
	if gap < 0 {
		gap = 0
	}
	switch {
	case e.Type == "user":
		t.phases.Tools += gap
	case hasBlock(e, "thinking"):
		// What the block took is thinking; the rest of the gap is the
		// wait for the model, which none of the three is.
		t.phases.Thinking += e.ThinkingMS
	default:
		t.phases.Writing += gap
	}
	t.last = &at
}

// Phases is what the events taken so far say.
func (t *PhaseTimer) Phases() Phases { return t.phases }

func hasBlock(e Event, kind string) bool {
	for _, b := range e.Message.Content {
		if b.Type == kind {
			return true
		}
	}
	return false
}

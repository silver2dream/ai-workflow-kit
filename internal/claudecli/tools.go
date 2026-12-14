package claudecli

import (
	"encoding/json"
	"strings"
	"time"
)

// structuredOutput is the CLI's own tool for an answer held to a schema: the
// answer, not a tool the agent used.
const structuredOutput = "StructuredOutput"

// ToolUse is a use of a tool, as the stream says: what was asked (a tool_use
// block) and, once its result came, how it ended (a tool_result block, what
// the permission rules decided of it, and a permission_denied event when it
// was refused).
type ToolUse struct {
	// Seq is its place among the run's uses, from 1.
	Seq   int
	ID    string
	Name  string
	Input map[string]any
	// Parent is the tool use of a subagent it is within.
	Parent string
	At     time.Time
	Ended  *time.Time
	// IsError says its result is an error; DeniedBy, when it was refused,
	// what refused it: a permission rule, the permission mode, a hook.
	IsError  bool
	DeniedBy string
	// Said is what its result said when it failed or was refused.
	Said        string
	ResultBytes int
}

// ToolReader follows a run's uses of tools as its events come.
type ToolReader struct {
	open   map[string]*ToolUse
	order  []string
	denied map[string]string
	seq    int
}

// Add takes the next event of the run, which came at arrived (used when the
// event has no time of its own), and returns the uses it began and the ones
// it ended.
func (r *ToolReader) Add(e Event, arrived time.Time) (begun, ended []ToolUse) {
	if r.open == nil {
		r.open, r.denied = map[string]*ToolUse{}, map[string]string{}
	}
	at := arrived
	if e.Timestamp != nil {
		at = *e.Timestamp
	}
	switch {
	case e.Type == "system" && e.Subtype == "permission_denied":
		// It comes before the result: what it says is kept for it.
		r.denied[e.ToolUseID] = e.DeniedMessage
	case e.Type == "assistant" && e.Message != nil:
		for _, b := range e.Message.Content {
			if b.Type != "tool_use" || b.ID == "" || b.Name == structuredOutput {
				continue
			}
			var input map[string]any
			_ = json.Unmarshal(b.Input, &input)
			r.seq++
			u := &ToolUse{Seq: r.seq, ID: b.ID, Name: b.Name, Input: input, Parent: e.ParentToolUseID, At: at}
			r.open[b.ID] = u
			r.order = append(r.order, b.ID)
			begun = append(begun, *u)
		}
	case e.Type == "user" && e.Message != nil:
		decisions := map[string]ToolResultMeta{}
		for _, m := range e.ToolResultMeta {
			decisions[m.ID] = m
		}
		for _, b := range e.Message.Content {
			if b.Type != "tool_result" {
				continue
			}
			u, ok := r.open[b.ToolUseID]
			if !ok {
				continue // the StructuredOutput's, or one not asked here
			}
			delete(r.open, b.ToolUseID)
			end := at
			u.Ended = &end
			text := resultText(b.Content)
			u.ResultBytes = len(text)
			u.IsError = b.IsError
			if m, ok := decisions[b.ToolUseID]; ok && m.PermissionDecision.Decision == "reject" {
				u.DeniedBy = m.PermissionDecision.ReasonType
				if u.DeniedBy == "" {
					u.DeniedBy = m.PermissionDecision.Source
				}
			}
			if msg, ok := r.denied[b.ToolUseID]; ok {
				if u.DeniedBy == "" {
					u.DeniedBy = "rule"
				}
				u.Said = msg
			}
			if (u.IsError || u.DeniedBy != "") && u.Said == "" {
				u.Said = text
			}
			if u.DeniedBy == "hook" {
				u.Said = hookReason(u.Said)
			}
			ended = append(ended, *u)
		}
	}
	return begun, ended
}

// hookReason is what a hook that refused a tool said. The CLI puts its own
// words before it, and, for a hook that refused by its exit status (as
// awkit's command policy does), the hook's command as well:
// "PreToolUse:Bash hook error: [<command>]: <what the hook said>". Neither is
// why, and the command, a path of this computer, could push the why past
// what the record keeps of it.
func hookReason(said string) string {
	rest, ok := strings.CutPrefix(said, "PreToolUse:")
	if !ok {
		return said
	}
	const hookError = " hook error: "
	i := strings.Index(rest, hookError)
	if i < 0 {
		return said
	}
	rest = rest[i+len(hookError):]
	if strings.HasPrefix(rest, "[") {
		if j := strings.Index(rest, "]: "); j >= 0 {
			rest = rest[j+len("]: "):]
		}
	}
	if strings.TrimSpace(rest) == "" {
		return said
	}
	return rest
}

// Open are the uses whose result has not come, in the order they began.
func (r *ToolReader) Open() []ToolUse {
	var out []ToolUse
	for _, id := range r.order {
		if u, ok := r.open[id]; ok {
			out = append(out, *u)
		}
	}
	return out
}

// resultText is a tool's result as text: the CLI gives a string, or blocks of
// text.
func resultText(content json.RawMessage) string {
	if len(content) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(content, &s) == nil {
		return s
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(content, &blocks) == nil {
		var b strings.Builder
		for _, block := range blocks {
			b.WriteString(block.Text)
		}
		return b.String()
	}
	return string(content)
}

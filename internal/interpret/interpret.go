// Package interpret turns a person's plain words into a draft of commands
// for the engine (design.md §11, "設計（5.4 白話指令）"; R7, R15). The words
// are typed in the workbench; the interpreter, an agent with no tools, is
// given them, the commands there are and the tickets the engine has, and
// answers with the commands it reads in them, or with why it reads none.
//
// What it answers is a draft and no more: this package checks every command
// of it (a kind there is, a ticket there is, arguments within their bounds),
// and one that does not hold drops the whole draft, with the reason said.
// The person confirms a draft before any of it is given to the engine, by
// the addresses the workbench's buttons use.
package interpret

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"github.com/silver2dream/ai-workflow-kit/internal/calls"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/silver2dream/ai-workflow-kit/internal/agent"
	"github.com/silver2dream/ai-workflow-kit/internal/engine"
	"github.com/silver2dream/ai-workflow-kit/internal/lanenote"
)

//go:embed instructions.md
var instructions string

const (
	// MaxWords is the most of a person's words that are interpreted, in
	// characters.
	MaxWords = 1000
	// MaxCommands is the most commands a draft may have.
	MaxCommands = 20
	// MaxParallel is the most steps at once a draft may set a run to: the
	// most the run page's own control offers (MAX_PARALLEL in
	// web/src/lib/lanes.ts). A number misread from a sentence starts no more
	// agents than a click can.
	MaxParallel = 10
	// maxTitle is the most of a ticket's title the interpreter is told.
	maxTitle = 80
	// maxSaid is the most of the interpreter's explanation, or of its reason
	// for no draft, in characters.
	maxSaid = 600
)

// Kinds are the commands a draft may have, in the order the interpreter is
// told them: those the workbench has a control for on a ticket's sheet and
// on the run page. Starting and stopping a run are not among them.
var Kinds = []string{
	engine.CommandPause, engine.CommandResume, engine.CommandCancel, engine.CommandNote,
	engine.CommandPriority, engine.CommandPin, engine.CommandUnpin,
	engine.CommandHold, engine.CommandRelease,
	engine.CommandApprove, engine.CommandReject,
	engine.CommandParallel,
}

// Command is a command of a draft: an engine command before it is given.
// Only the fields its kind uses are set.
type Command struct {
	Kind string `json:"kind"`
	// Issue is the ticket of a command of one ticket.
	Issue int `json:"issue,omitempty"`
	// Issues are the tickets of a pin or an unpin.
	Issues []int `json:"issues,omitempty"`
	// Note goes with a note (needed), a pause and a reject.
	Note string `json:"note,omitempty"`
	// Priority goes with priority: 1 first to engine.MaxPriority; 0 takes
	// the priority off.
	Priority int `json:"priority"`
	// Parallel goes with set_parallel: the steps at once.
	Parallel int `json:"parallel,omitempty"`
}

// Draft is what the interpreter read in a person's words, checked.
type Draft struct {
	Commands []Command `json:"commands"`
	// Explanation says how the interpreter read the words, for the person.
	Explanation string `json:"explanation"`
}

// Ticket is what the interpreter is told of a ticket, and what a draft's
// commands are checked against.
type Ticket struct {
	Issue int
	Title string
	// State is where its lane is; "" for an open ticket the engine has not
	// taken up yet.
	State   engine.State
	Resolve string
	// Was is the state its lane goes back to (the lane's Resume): it is told
	// of a paused one, as where it was.
	Was engine.State
	// Why is why a lane waits for its owner.
	Why      string
	PR       int
	Priority int
	// Group are the other tickets it is done together with.
	Group []int
	Hold  bool
}

// Situation is what the interpreter is told of the project, beside the
// commands there are.
type Situation struct {
	Tickets []Ticket
	// Going says a run goes now.
	Going bool
}

// Untranslated is the error of words no draft was made of: Reason says why,
// for the person, in their language. The interpreter gave it, or the check
// of its draft did.
type Untranslated struct {
	Reason string
}

func (u *Untranslated) Error() string { return u.Reason }

// Runner runs an agent, as the engine's runner does.
type Runner interface {
	Run(ctx context.Context, env agent.Envelope) agent.Result
}

// Interpreter asks the agent runtime's interpreter.
type Interpreter struct {
	Runner  Runner
	Profile agent.Profile
}

// kindWords say each command, for the interpreter.
var kindWords = map[string]string{
	engine.CommandPause:    "stop work on one ticket until its owner lets it go on; the step it is at is stopped at once. `issue`. `note` may say what the owner wants corrected",
	engine.CommandResume:   "let a ticket that is paused, or that waits for its owner, go on. `issue`",
	engine.CommandCancel:   "drop a ticket: the workflow works on it no more. `issue`",
	engine.CommandNote:     "add what the owner says to a ticket, for the agents that write and review it. `issue`, and `note`: the owner's words about the work",
	engine.CommandPriority: "the order of a ticket. `issue`, and `priority`: 1 (first) to 99; 0 takes its priority off",
	engine.CommandPin:      "have tickets done together, as a group. `issues`: two or more",
	engine.CommandUnpin:    "take tickets out of their group. `issues`: one or more",
	engine.CommandHold:     "have a ticket written and reviewed, and not merged until the owner says. `issue`",
	engine.CommandRelease:  "let a ticket whose merge is held be merged. `issue`",
	engine.CommandApprove:  "approve a high-risk change that waits for its owner's approval. `issue`",
	engine.CommandReject:   "return such a change to be changed. `issue`. `note` may say what to change",
	engine.CommandParallel: "how many steps the run that goes now does at once. `parallel`: 1 or more",
}

// kindNames say each command, for the person: the reasons a draft is not
// taken are theirs to read.
var kindNames = map[string]string{
	engine.CommandPause: "暫停", engine.CommandResume: "接著做", engine.CommandCancel: "取消", engine.CommandNote: "補說明",
	engine.CommandPriority: "優先", engine.CommandPin: "一起做", engine.CommandUnpin: "拿出一起做的組",
	engine.CommandHold: "先別合併", engine.CommandRelease: "可以合併了",
	engine.CommandApprove: "核可", engine.CommandReject: "退回", engine.CommandParallel: "同時做幾件事",
}

// single says whether a kind is a command of one ticket; noted, whether it
// may carry a note.
func single(kind string) bool {
	return kind != engine.CommandPin && kind != engine.CommandUnpin && kind != engine.CommandParallel
}

func noted(kind string) bool {
	return kind == engine.CommandNote || kind == engine.CommandPause || kind == engine.CommandReject
}

// stateWords say where a ticket is, for the interpreter.
func stateWords(t Ticket) string {
	at := func(state engine.State, resolve string) string {
		switch state {
		case engine.Blocked:
			return "waits for a ticket it depends on"
		case engine.Ready:
			return "ready to be written"
		case engine.Implementing:
			if resolve != "" {
				return "its pull request is being brought up to its base"
			}
			return "being written"
		case engine.Checking:
			return "being checked"
		case engine.Reviewing, engine.ReviewRetry:
			return "in review"
		case engine.Rework:
			return "sent back to be written again"
		case engine.AwaitingApproval:
			return "a high-risk change that waits for its owner's approval"
		case engine.Queued:
			return "reviewed, in the queue to be merged"
		case engine.Resolving:
			return "its pull request waits to be brought up to its base"
		case engine.NeedsYou:
			return "waits for its owner"
		case engine.Paused:
			return "paused"
		}
		return string(state)
	}
	switch {
	case t.State == "":
		return "not started: the workflow takes it up when work next starts"
	case t.State == engine.Paused && t.Was != "":
		return "paused (it was: " + at(t.Was, t.Resolve) + ")"
	case t.State == engine.NeedsYou && t.Why != "":
		return "waits for its owner (" + engine.WhyText(t.Why) + ")"
	}
	return at(t.State, t.Resolve)
}

// oneLine is a text on one line, cut to n characters.
func oneLine(text string, n int) string {
	text = strings.Join(strings.Fields(text), " ")
	if r := []rune(text); len(r) > n {
		return string(r[:n]) + "…"
	}
	return text
}

// told is what the interpreter is told of the commands there are and of the
// project's tickets.
func told(s Situation) string {
	var b strings.Builder
	b.WriteString("The commands you may draft. Each is one entry of `commands`, named by its `kind`:\n\n")
	for _, kind := range Kinds {
		fmt.Fprintf(&b, "- `%s`: %s.\n", kind, kindWords[kind])
	}
	b.WriteString("\nWhat no command does, and where the owner does it:\n\n" +
		"- starting or stopping work: the buttons at the top of the workbench's run page (開始工作、收尾後停、立刻停);\n" +
		"- changing the settings (which model, the budgets, how many steps at once by default): the settings page (設定);\n" +
		"- opening a ticket, or changing what a ticket asks: the planning page (規劃與議會), or the issue on GitHub.\n\n")
	if s.Going {
		b.WriteString("Work is going now: a command is taken at once.\n\n")
	} else {
		b.WriteString("No work is going now: a command is kept, and taken when work next starts. `set_parallel` cannot be given.\n\n")
	}
	if len(s.Tickets) == 0 {
		b.WriteString("The workflow has no tickets now.\n")
		return b.String()
	}
	b.WriteString("The tickets. Their numbers are what `issue` and `issues` name:\n\n")
	for _, t := range s.Tickets {
		fmt.Fprintf(&b, "- #%d", t.Issue)
		if title := oneLine(t.Title, maxTitle); title != "" {
			fmt.Fprintf(&b, " \"%s\"", title)
		}
		fmt.Fprintf(&b, ": %s.", stateWords(t))
		if t.PR > 0 {
			fmt.Fprintf(&b, " Its pull request is #%d.", t.PR)
		}
		if t.Priority > 0 {
			fmt.Fprintf(&b, " Priority %d.", t.Priority)
		}
		if len(t.Group) > 0 {
			group := make([]string, len(t.Group))
			for i, n := range t.Group {
				group[i] = fmt.Sprintf("#%d", n)
			}
			fmt.Fprintf(&b, " Done together with %s.", strings.Join(group, ", "))
		}
		if t.Hold {
			b.WriteString(" Its merge is held.")
		}
		b.WriteString("\n")
	}
	return b.String()
}

// schema is the shape of the interpreter's answer. The runtime's schemas
// have no alternatives, so a command has every field, and one its kind does
// not use is zero.
func schema() json.RawMessage {
	kinds := make([]any, len(Kinds))
	for i, k := range Kinds {
		kinds[i] = k
	}
	out, _ := json.Marshal(map[string]any{
		"type": "object",
		"properties": map[string]any{
			"commands": map[string]any{
				"type": "array", "maxItems": MaxCommands,
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"kind":     map[string]any{"type": "string", "enum": kinds},
						"issue":    map[string]any{"type": "integer", "minimum": 0},
						"issues":   map[string]any{"type": "array", "items": map[string]any{"type": "integer", "minimum": 1}},
						"note":     map[string]any{"type": "string", "maxLength": lanenote.MaxText},
						"priority": map[string]any{"type": "integer", "minimum": 0, "maximum": engine.MaxPriority},
						"parallel": map[string]any{"type": "integer", "minimum": 0, "maximum": MaxParallel},
					},
					"required":             []string{"kind", "issue", "issues", "note", "priority", "parallel"},
					"additionalProperties": false,
				},
			},
			"explanation": map[string]any{"type": "string", "maxLength": maxSaid},
			"error":       map[string]any{"type": "string", "maxLength": maxSaid},
		},
		"required":             []string{"commands", "explanation", "error"},
		"additionalProperties": false,
	})
	return out
}

// Draft asks the interpreter what commands a person's words are, and checks
// what it answers. root is the project, where the run of the agent is
// recorded. The error is an *Untranslated when no draft was made of the
// words (its reason is for the person), and another when the interpreter
// could not be asked, or gave no answer.
func (in *Interpreter) Draft(ctx context.Context, root, words string, s Situation) (Draft, error) {
	words = strings.TrimSpace(words)
	switch {
	case words == "":
		return Draft{}, &Untranslated{Reason: "還沒有說要做什麼。"}
	case utf8.RuneCountInString(words) > MaxWords:
		return Draft{}, &Untranslated{Reason: fmt.Sprintf("這段話超過 %d 個字，分幾句說。", MaxWords)}
	}
	c, err := agent.Build(agent.Interpreter, []agent.Input{
		{Kind: agent.KindInstructions, Source: "awkit", Title: "Your task", Text: strings.TrimSpace(instructions)},
		{Kind: agent.KindActions, Source: "awkit", Title: "The commands and the tickets", Text: told(s), MaxChars: 60000},
		{Kind: agent.KindRequest, Source: "the owner, in the workbench", Title: "The owner's words", Text: words, MaxChars: MaxWords + 100},
	}, true)
	if err != nil {
		return Draft{}, fmt.Errorf("the interpreter could not be asked: %w", err)
	}
	ctx = calls.Default(ctx, calls.For{Source: calls.SourceInterpret, Step: "draft"})
	res := in.Runner.Run(ctx, agent.Envelope{Profile: in.Profile, Prompt: c.Prompt, Schema: schema(), StateRoot: root})
	if res.Status != agent.StatusOK {
		if ctx.Err() != nil {
			return Draft{}, ctx.Err()
		}
		return Draft{}, fmt.Errorf("the interpreter (%s) gave no answer: it ended %s: %s", in.Profile.Backend, res.Status, oneLine(res.Error, 300))
	}
	var answer struct {
		Commands    []Command `json:"commands"`
		Explanation string    `json:"explanation"`
		Error       string    `json:"error"`
	}
	if err := json.Unmarshal(res.Output, &answer); err != nil {
		return Draft{}, fmt.Errorf("the interpreter's answer cannot be read: %w", err)
	}
	// It says it reads no commands in the words: whatever else it gave is
	// not looked at.
	if reason := strings.TrimSpace(answer.Error); reason != "" {
		return Draft{}, &Untranslated{Reason: oneLine(reason, maxSaid)}
	}
	commands, problem := Check(answer.Commands, s)
	if problem != "" {
		return Draft{}, &Untranslated{Reason: problem}
	}
	return Draft{Commands: commands, Explanation: oneLine(answer.Explanation, maxSaid)}, nil
}

// Check holds the commands of a draft to what the engine can be given: a
// kind there is, tickets the project has, arguments within their bounds. It
// gives the commands with only the fields each kind uses, and none twice;
// or, where one does not hold, why, for the person: the whole draft is then
// not to be used. Whether a ticket's lane takes a command where it is (a
// pause of one that is paused) is the engine's to say when it is given.
func Check(commands []Command, s Situation) ([]Command, string) {
	switch {
	case len(commands) == 0:
		return nil, "沒有翻出任何指令，也沒有說原因。換個說法再試一次。"
	case len(commands) > MaxCommands:
		return nil, fmt.Sprintf("一次最多 %d 個指令，這句話翻出了 %d 個：分幾句說。", MaxCommands, len(commands))
	}
	known := func(issue int) *Ticket {
		for i := range s.Tickets {
			if s.Tickets[i].Issue == issue {
				return &s.Tickets[i]
			}
		}
		return nil
	}
	var out []Command
	for i, c := range commands {
		if !slices.Contains(Kinds, c.Kind) {
			return nil, fmt.Sprintf("翻出來的第 %d 個指令是「%s」，沒有這種指令，所以整份不用。", i+1, oneLine(c.Kind, 40))
		}
		name := kindNames[c.Kind]
		bad := func(why string) ([]Command, string) {
			return nil, fmt.Sprintf("翻出來的第 %d 個指令（%s）%s，所以整份不用。換個說法再試一次。", i+1, name, why)
		}
		checked := Command{Kind: c.Kind}
		note := strings.TrimSpace(c.Note)
		switch {
		case note != "" && !noted(c.Kind):
			return bad("帶了說明，這種指令不能帶說明")
		case utf8.RuneCountInString(note) > lanenote.MaxText:
			return bad(fmt.Sprintf("的說明超過 %d 個字", lanenote.MaxText))
		case c.Kind == engine.CommandNote && note == "":
			return bad("沒有說明的內容")
		}
		checked.Note = note
		switch {
		case single(c.Kind):
			t := known(c.Issue)
			switch {
			case c.Issue < 1:
				return bad("沒有說是哪一張工單")
			case t == nil:
				return bad(fmt.Sprintf("說的工單 #%d 不在 engine 手上，也不是開著的工單", c.Issue))
			case (c.Kind == engine.CommandApprove || c.Kind == engine.CommandReject) && t.State != engine.AwaitingApproval:
				return bad(fmt.Sprintf("說的工單 #%d 現在沒有在等核可", c.Issue))
			}
			checked.Issue = c.Issue
			if c.Kind == engine.CommandPriority {
				if c.Priority < 0 || c.Priority > engine.MaxPriority {
					return bad(fmt.Sprintf("的優先是 %d：要 1 到 %d，或 0（拿掉）", c.Priority, engine.MaxPriority))
				}
				checked.Priority = c.Priority
			}
		case c.Kind == engine.CommandParallel:
			switch {
			case !s.Going:
				return bad("要有在工作才能改：現在沒有在工作，預設值到設定頁改")
			case c.Parallel < 1 || c.Parallel > MaxParallel:
				return bad(fmt.Sprintf("要同時做 %d 件事：要 1 到 %d", c.Parallel, MaxParallel))
			}
			checked.Parallel = c.Parallel
		default:
			// A pin or an unpin: the tickets, each once, in the order given.
			for _, issue := range c.Issues {
				if known(issue) == nil {
					return bad(fmt.Sprintf("說的工單 #%d 不在 engine 手上，也不是開著的工單", issue))
				}
				if !slices.Contains(checked.Issues, issue) {
					checked.Issues = append(checked.Issues, issue)
				}
			}
			if least := map[string]int{engine.CommandPin: 2, engine.CommandUnpin: 1}[c.Kind]; len(checked.Issues) < least {
				return bad(fmt.Sprintf("至少要 %d 張工單", least))
			}
		}
		if !slices.ContainsFunc(out, func(have Command) bool { return same(have, checked) }) {
			out = append(out, checked)
		}
	}
	return out, ""
}

// same says whether two checked commands are one.
func same(a, b Command) bool {
	return a.Kind == b.Kind && a.Issue == b.Issue && a.Note == b.Note && a.Priority == b.Priority && a.Parallel == b.Parallel && slices.Equal(a.Issues, b.Issues)
}

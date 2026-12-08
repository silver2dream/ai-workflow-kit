package interpret

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/agent"
	"github.com/silver2dream/ai-workflow-kit/internal/engine"
)

// fakeRunner answers the interpreter's run, and keeps what it was asked.
type fakeRunner struct {
	reply  agent.Result
	answer func(agent.Envelope) agent.Result
	asked  []agent.Envelope
}

func (f *fakeRunner) Run(ctx context.Context, env agent.Envelope) agent.Result {
	f.asked = append(f.asked, env)
	if f.answer != nil {
		return f.answer(env)
	}
	return f.reply
}

// says is an answer of the interpreter.
func says(explanation, problem string, commands ...Command) agent.Result {
	if commands == nil {
		commands = []Command{}
	}
	full := make([]map[string]any, len(commands))
	for i, c := range commands {
		issues := c.Issues
		if issues == nil {
			issues = []int{}
		}
		full[i] = map[string]any{"kind": c.Kind, "issue": c.Issue, "issues": issues, "note": c.Note, "priority": c.Priority, "parallel": c.Parallel}
	}
	out, _ := json.Marshal(map[string]any{"commands": full, "explanation": explanation, "error": problem})
	return agent.Result{Status: agent.StatusOK, Output: out}
}

// The project of the tests: lanes in each place a person gives commands of,
// and a ticket the engine has not taken up.
func situation() Situation {
	return Situation{Going: true, Tickets: []Ticket{
		{Issue: 7, Title: "[chore] upgrade the websocket library", State: engine.AwaitingApproval, PR: 17},
		{Issue: 9, Title: "[feat] the spectator list"},
		{Issue: 12, Title: "[feat] the lobby chat", State: engine.Implementing, Priority: 2, Group: []int{13}},
		{Issue: 13, Title: "[feat] the rematch button", State: engine.Paused, Was: engine.Reviewing, PR: 31, Group: []int{12}},
		{Issue: 15, Title: "[fix] round invoices half up", State: engine.Queued, PR: 33, Hold: true},
		{Issue: 20, Title: "[feat] the room code", State: engine.NeedsYou, Why: engine.WhyWorkerFailed},
	}}
}

func interpreter(reply agent.Result) (*Interpreter, *fakeRunner) {
	r := &fakeRunner{reply: reply}
	return &Interpreter{Runner: r, Profile: agent.Defaults(agent.Interpreter, agent.Profile{})}, r
}

// Each kind of command comes out of a draft with the fields its kind uses,
// and no other; the explanation is the interpreter's, on one line.
func TestDraft_EachKind(t *testing.T) {
	in, r := interpreter(says(" 12 暫停並說明、\n13 接著做，其餘照說的做。 ", "",
		Command{Kind: engine.CommandPause, Issue: 12, Note: " 不要動 util.go ", Priority: 5, Parallel: 3, Issues: []int{9}},
		Command{Kind: engine.CommandResume, Issue: 13, Priority: 4},
		Command{Kind: engine.CommandCancel, Issue: 20},
		Command{Kind: engine.CommandNote, Issue: 12, Note: "時間一律用 UTC"},
		Command{Kind: engine.CommandPriority, Issue: 9, Priority: 1, Parallel: 2},
		Command{Kind: engine.CommandPriority, Issue: 12, Priority: 0},
		Command{Kind: engine.CommandPin, Issues: []int{9, 20, 9}, Issue: 12},
		Command{Kind: engine.CommandUnpin, Issues: []int{13}},
		Command{Kind: engine.CommandHold, Issue: 12},
		Command{Kind: engine.CommandRelease, Issue: 15},
		Command{Kind: engine.CommandApprove, Issue: 7},
		Command{Kind: engine.CommandReject, Issue: 7, Note: "版本鎖在 1.4"},
		Command{Kind: engine.CommandParallel, Parallel: 3, Issue: 12, Priority: 9},
	))
	draft, err := in.Draft(context.Background(), "the-project", "  12 先暫停，不要動 util.go；13 接著做……  ", situation())
	if err != nil {
		t.Fatal(err)
	}
	want := []Command{
		{Kind: engine.CommandPause, Issue: 12, Note: "不要動 util.go"},
		{Kind: engine.CommandResume, Issue: 13},
		{Kind: engine.CommandCancel, Issue: 20},
		{Kind: engine.CommandNote, Issue: 12, Note: "時間一律用 UTC"},
		{Kind: engine.CommandPriority, Issue: 9, Priority: 1},
		{Kind: engine.CommandPriority, Issue: 12},
		{Kind: engine.CommandPin, Issues: []int{9, 20}},
		{Kind: engine.CommandUnpin, Issues: []int{13}},
		{Kind: engine.CommandHold, Issue: 12},
		{Kind: engine.CommandRelease, Issue: 15},
		{Kind: engine.CommandApprove, Issue: 7},
		{Kind: engine.CommandReject, Issue: 7, Note: "版本鎖在 1.4"},
		{Kind: engine.CommandParallel, Parallel: 3},
	}
	if len(draft.Commands) != len(want) {
		t.Fatalf("%d commands, want %d: %+v", len(draft.Commands), len(want), draft.Commands)
	}
	for i := range want {
		if !same(draft.Commands[i], want[i]) {
			t.Errorf("command %d: %+v, want %+v", i+1, draft.Commands[i], want[i])
		}
	}
	if draft.Explanation != "12 暫停並說明、 13 接著做，其餘照說的做。" {
		t.Errorf("the explanation: %q", draft.Explanation)
	}
	if len(want) != len(Kinds)+1 {
		t.Errorf("the test has %d commands of %d kinds", len(want), len(Kinds))
	}
	// Every kind has its words for the interpreter and its name for the
	// person.
	for _, kind := range Kinds {
		if kindWords[kind] == "" || kindNames[kind] == "" {
			t.Errorf("the kind %s has no words", kind)
		}
	}
	if len(r.asked) != 1 {
		t.Fatalf("asked %d times", len(r.asked))
	}
}

// What the interpreter is given: its role's settings, the answer's shape,
// the commands there are, what no command does, the tickets with where each
// is, and the owner's words as the owner's (not as data).
func TestDraft_WhatTheInterpreterIsGiven(t *testing.T) {
	in, r := interpreter(says("暫停 12。", "", Command{Kind: engine.CommandPause, Issue: 12}))
	if _, err := in.Draft(context.Background(), "the-project", " 12 先暫停 ", situation()); err != nil {
		t.Fatal(err)
	}
	env := r.asked[0]
	if env.Profile.Role != agent.Interpreter || env.Profile.Tools != agent.NoTools || env.StateRoot != "the-project" || env.Issue != 0 || env.Dir != "" || env.Container != nil {
		t.Errorf("the envelope: %+v", env)
	}
	var schema struct {
		Properties struct {
			Commands struct {
				MaxItems int
				Items    struct {
					Properties struct {
						Kind     struct{ Enum []string }
						Note     struct{ MaxLength int }
						Priority struct{ Minimum, Maximum int }
						Parallel struct{ Minimum, Maximum int }
						Issues   struct{ Items struct{ Minimum int } }
					}
					Required             []string
					AdditionalProperties *bool
				}
			}
			Explanation, Error struct{ MaxLength int }
		}
		Required             []string
		AdditionalProperties *bool
	}
	if err := json.Unmarshal(env.Schema, &schema); err != nil {
		t.Fatal(err)
	}
	item := schema.Properties.Commands.Items
	if !slices.Equal(item.Properties.Kind.Enum, Kinds) || schema.Properties.Commands.MaxItems != 20 || item.Properties.Note.MaxLength != 4000 ||
		item.Properties.Priority.Maximum != 99 || item.Properties.Parallel.Maximum != 10 || item.Properties.Issues.Items.Minimum != 1 ||
		!slices.Equal(item.Required, []string{"kind", "issue", "issues", "note", "priority", "parallel"}) || item.AdditionalProperties == nil || *item.AdditionalProperties ||
		!slices.Equal(schema.Required, []string{"commands", "explanation", "error"}) || schema.AdditionalProperties == nil || *schema.AdditionalProperties ||
		schema.Properties.Explanation.MaxLength != 600 || schema.Properties.Error.MaxLength != 600 {
		t.Errorf("the schema: %s", env.Schema)
	}
	// No kind that starts or stops the run.
	for _, kind := range []string{engine.CommandStop, engine.CommandStopNow} {
		if slices.Contains(Kinds, kind) {
			t.Errorf("a draft may have %s", kind)
		}
	}
	p := env.Prompt
	for _, part := range []string{
		"and you have no tools.", "Do not guess.",
		"- `pause`: stop work on one ticket until its owner lets it go on",
		"- `set_parallel`: how many steps the run that goes now does at once. `parallel`: 1 or more.",
		"- starting or stopping work: the buttons at the top of the workbench's run page",
		"Work is going now: a command is taken at once.",
		"- #7 \"[chore] upgrade the websocket library\": a high-risk change that waits for its owner's approval. Its pull request is #17.\n",
		"- #9 \"[feat] the spectator list\": not started: the workflow takes it up when work next starts.\n",
		"- #12 \"[feat] the lobby chat\": being written. Priority 2. Done together with #13.\n",
		"- #13 \"[feat] the rematch button\": paused (it was: in review). Its pull request is #31. Done together with #12.\n",
		"- #15 \"[fix] round invoices half up\": reviewed, in the queue to be merged. Its pull request is #33. Its merge is held.\n",
		"- #20 \"[feat] the room code\": waits for its owner (the implementer failed as often as it may).\n",
		"The owner's words:\n12 先暫停",
	} {
		if !strings.Contains(p, part) {
			t.Errorf("the prompt has no %q", part)
		}
	}
	for _, kind := range Kinds {
		if !strings.Contains(p, "- `"+kind+"`: "+kindWords[kind]+".\n") {
			t.Errorf("the prompt does not say %s", kind)
		}
	}
	// The owner's words are the owner's: nothing of the prompt is fenced as
	// data.
	if strings.Contains(p, "<data") {
		t.Errorf("a part of the prompt is given as data:\n%s", p)
	}
	// The tickets are told in the order they are given, after the commands.
	if strings.Index(p, "- #7 ") > strings.Index(p, "- #20 ") || strings.Index(p, "- `pause`") > strings.Index(p, "- #7 ") {
		t.Errorf("the order of the prompt:\n%s", p)
	}

	// No run going, and no tickets: said so. A long title is cut, on one
	// line.
	in, r = interpreter(says("", "沒有工單。"))
	_, _ = in.Draft(context.Background(), "the-project", "全部暫停", Situation{})
	if p := r.asked[0].Prompt; !strings.Contains(p, "No work is going now: a command is kept, and taken when work next starts. `set_parallel` cannot be given.") || !strings.Contains(p, "The workflow has no tickets now.") || strings.Contains(p, "The tickets. Their numbers") {
		t.Errorf("no run, no tickets:\n%s", p)
	}
	in, r = interpreter(says("", "沒有。"))
	_, _ = in.Draft(context.Background(), "the-project", "全部暫停", Situation{Tickets: []Ticket{{Issue: 3, Title: "a title\nof two lines " + strings.Repeat("長", 100), State: engine.Ready}}})
	if p := r.asked[0].Prompt; !strings.Contains(p, "- #3 \"a title of two lines "+strings.Repeat("長", 59)+"…\": ready to be written.\n") {
		t.Errorf("a long title:\n%s", p)
	}
	// A title at its most is told whole; a ticket GitHub gave no title of
	// is told by its number alone.
	whole := strings.Repeat("題", 80)
	in, r = interpreter(says("", "沒有。"))
	_, _ = in.Draft(context.Background(), "the-project", "全部暫停", Situation{Tickets: []Ticket{{Issue: 4, Title: whole, State: engine.Ready}, {Issue: 5, State: engine.Ready}, {Issue: 6}}})
	if p := r.asked[0].Prompt; !strings.Contains(p, "- #4 \""+whole+"\": ready to be written.\n") || !strings.Contains(p, "- #5: ready to be written.\n") || !strings.Contains(p, "- #6: not started: the workflow takes it up when work next starts.\n") {
		t.Errorf("a title at its most, and none:\n%s", p)
	}
}

// Where each lane is, in the interpreter's words.
func TestStateWords(t *testing.T) {
	for want, ticket := range map[string]Ticket{
		"waits for a ticket it depends on":                    {State: engine.Blocked},
		"ready to be written":                                 {State: engine.Ready},
		"being written":                                       {State: engine.Implementing},
		"its pull request is being brought up to its base":    {State: engine.Implementing, Resolve: engine.ResolveRebase},
		"being checked":                                       {State: engine.Checking},
		"in review":                                           {State: engine.ReviewRetry},
		"sent back to be written again":                       {State: engine.Rework},
		"its pull request waits to be brought up to its base": {State: engine.Resolving, Resolve: engine.ResolveConflict},
		"waits for its owner":                                 {State: engine.NeedsYou},
		"waits for its owner (GitHub refused the merge)":      {State: engine.NeedsYou, Why: engine.WhyMergeBlocked},
		"paused": {State: engine.Paused},
		"paused (it was: its pull request is being brought up to its base)": {State: engine.Paused, Was: engine.Implementing, Resolve: engine.ResolveConflict},
		"not started: the workflow takes it up when work next starts":       {},
		"sideways": {State: "sideways"},
	} {
		if got := stateWords(ticket); got != want {
			t.Errorf("%+v: %q, want %q", ticket, got, want)
		}
	}
}

// Words no draft is made of: none or too many (the interpreter is not
// asked), and those the interpreter says it reads no commands in. The
// reason is the person's to read.
func TestDraft_NoDraft(t *testing.T) {
	var none *Untranslated
	for name, c := range map[string]struct {
		words string
		reply agent.Result
		want  string
		asked int
	}{
		"no words":      {" \n ", says("x", "", Command{Kind: engine.CommandPause, Issue: 12}), "還沒有說要做什麼。", 0},
		"too many":      {strings.Repeat("字", 1001), says("x", "", Command{Kind: engine.CommandPause, Issue: 12}), "這段話超過 1000 個字，分幾句說。", 0},
		"it reads none": {"把那張弄一下", says("", " 不知道你說的是哪一張工單，\n請說編號。 "), "不知道你說的是哪一張工單， 請說編號。", 1},
		// What it says it cannot read, it is taken at: the commands it gave
		// beside are not looked at.
		"it reads none, and gives commands": {"立刻停", says("", "停止整輪請按執行頁上方的「立刻停」。", Command{Kind: engine.CommandCancel, Issue: 12}), "停止整輪請按執行頁上方的「立刻停」。", 1},
		"a draft that does not hold":        {"暫停 99", says("暫停 99。", "", Command{Kind: engine.CommandPause, Issue: 99}), "翻出來的第 1 個指令（暫停）說的工單 #99 不在 engine 手上，也不是開著的工單，所以整份不用。換個說法再試一次。", 1},
	} {
		in, r := interpreter(c.reply)
		draft, err := in.Draft(context.Background(), "the-project", c.words, situation())
		if !errors.As(err, &none) || none.Reason != c.want || len(draft.Commands) != 0 || len(r.asked) != c.asked {
			t.Errorf("%s: %+v, %v (asked %d times)", name, draft, err, len(r.asked))
		}
	}
	// Words at their most are read.
	in, r := interpreter(says("暫停 12。", "", Command{Kind: engine.CommandPause, Issue: 12}))
	if draft, err := in.Draft(context.Background(), "the-project", strings.Repeat("字", 1000), situation()); err != nil || len(draft.Commands) != 1 || len(r.asked) != 1 {
		t.Errorf("1000 characters: %+v, %v", draft, err)
	}

	// An interpreter that gave no answer, or one that cannot be read, is no
	// reason of the person's: it is said as what it is.
	for name, c := range map[string]struct {
		reply agent.Result
		want  string
	}{
		"it failed":          {agent.Result{Status: agent.StatusFailed, Error: "the CLI is\nnot signed in"}, "the interpreter (claude-code) gave no answer: it ended failed: the CLI is not signed in"},
		"it ran out of time": {agent.Result{Status: agent.StatusTimeout, Error: "2 minutes"}, "the interpreter (claude-code) gave no answer: it ended timeout: 2 minutes"},
		"unreadable":         {agent.Result{Status: agent.StatusOK, Output: json.RawMessage(`["pause"]`)}, "the interpreter's answer cannot be read: json: cannot unmarshal array"},
	} {
		in, _ := interpreter(c.reply)
		_, err := in.Draft(context.Background(), "the-project", "暫停 12", situation())
		if err == nil || errors.As(err, &none) || !strings.HasPrefix(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A request that ended while it was asked is said as that.
	ctx, cancel := context.WithCancel(context.Background())
	r = &fakeRunner{answer: func(agent.Envelope) agent.Result {
		cancel()
		return agent.Result{Status: agent.StatusFailed, Error: "killed"}
	}}
	in = &Interpreter{Runner: r, Profile: agent.Defaults(agent.Interpreter, agent.Profile{})}
	if _, err := in.Draft(ctx, "the-project", "暫停 12", situation()); !errors.Is(err, context.Canceled) {
		t.Errorf("a request that ended: %v", err)
	}
}

// The check of a draft: a command that does not hold drops the draft, and
// the reason names it and says why.
func TestCheck_WhatDoesNotHold(t *testing.T) {
	long := strings.Repeat("長", 4001)
	many := make([]Command, 21)
	for i := range many {
		many[i] = Command{Kind: engine.CommandPriority, Issue: 12, Priority: i + 1}
	}
	notGoing := situation()
	notGoing.Going = false
	for name, c := range map[string]struct {
		commands []Command
		in       Situation
		want     string
	}{
		"no commands":               {nil, situation(), "沒有翻出任何指令，也沒有說原因。換個說法再試一次。"},
		"too many":                  {many, situation(), "一次最多 20 個指令，這句話翻出了 21 個：分幾句說。"},
		"no such kind":              {[]Command{{Kind: engine.CommandPause, Issue: 12}, {Kind: "stop_now"}}, situation(), "翻出來的第 2 個指令是「stop_now」，沒有這種指令，所以整份不用。"},
		"a kind of none":            {[]Command{{Kind: ""}}, situation(), "翻出來的第 1 個指令是「」，沒有這種指令，所以整份不用。"},
		"no ticket":                 {[]Command{{Kind: engine.CommandResume}}, situation(), "翻出來的第 1 個指令（接著做）沒有說是哪一張工單，所以整份不用。"},
		"a ticket there is none of": {[]Command{{Kind: engine.CommandCancel, Issue: 99}}, situation(), "翻出來的第 1 個指令（取消）說的工單 #99 不在 engine 手上，也不是開著的工單，所以整份不用。"},
		"an approval of a ticket that waits for none": {[]Command{{Kind: engine.CommandApprove, Issue: 12}}, situation(), "翻出來的第 1 個指令（核可）說的工單 #12 現在沒有在等核可，所以整份不用。"},
		"a return of a ticket that waits for none":    {[]Command{{Kind: engine.CommandReject, Issue: 20, Note: "改掉"}}, situation(), "翻出來的第 1 個指令（退回）說的工單 #20 現在沒有在等核可，所以整份不用。"},
		"a note with no text":                         {[]Command{{Kind: engine.CommandNote, Issue: 12, Note: "  "}}, situation(), "翻出來的第 1 個指令（補說明）沒有說明的內容，所以整份不用。"},
		"a note too long":                             {[]Command{{Kind: engine.CommandNote, Issue: 12, Note: long}}, situation(), "翻出來的第 1 個指令（補說明）的說明超過 4000 個字，所以整份不用。"},
		"a note where none goes":                      {[]Command{{Kind: engine.CommandResume, Issue: 13, Note: "用 UTC"}}, situation(), "翻出來的第 1 個指令（接著做）帶了說明，這種指令不能帶說明，所以整份不用。"},
		"a note with a group":                         {[]Command{{Kind: engine.CommandPin, Issues: []int{12, 13}, Note: "一起"}}, situation(), "翻出來的第 1 個指令（一起做）帶了說明，這種指令不能帶說明，所以整份不用。"},
		"a priority below none":                       {[]Command{{Kind: engine.CommandPriority, Issue: 12, Priority: -1}}, situation(), "翻出來的第 1 個指令（優先）的優先是 -1：要 1 到 99，或 0（拿掉），所以整份不用。"},
		"a priority past the last":                    {[]Command{{Kind: engine.CommandPriority, Issue: 12, Priority: 100}}, situation(), "翻出來的第 1 個指令（優先）的優先是 100：要 1 到 99，或 0（拿掉），所以整份不用。"},
		"a group of one":                              {[]Command{{Kind: engine.CommandPin, Issues: []int{12, 12}}}, situation(), "翻出來的第 1 個指令（一起做）至少要 2 張工單，所以整份不用。"},
		"a group of none taken out":                   {[]Command{{Kind: engine.CommandUnpin}}, situation(), "翻出來的第 1 個指令（拿出一起做的組）至少要 1 張工單，所以整份不用。"},
		"a group with a ticket there is none of":      {[]Command{{Kind: engine.CommandPin, Issues: []int{12, 98}}}, situation(), "翻出來的第 1 個指令（一起做）說的工單 #98 不在 engine 手上，也不是開著的工單，所以整份不用。"},
		"steps at once with no run going":             {[]Command{{Kind: engine.CommandParallel, Parallel: 2}}, notGoing, "翻出來的第 1 個指令（同時做幾件事）要有在工作才能改：現在沒有在工作，預設值到設定頁改，所以整份不用。"},
		"no steps at once":                            {[]Command{{Kind: engine.CommandParallel}}, situation(), "翻出來的第 1 個指令（同時做幾件事）要同時做 0 件事：要 1 到 10，所以整份不用。"},
		"too many steps at once":                      {[]Command{{Kind: engine.CommandParallel, Parallel: 11}}, situation(), "翻出來的第 1 個指令（同時做幾件事）要同時做 11 件事：要 1 到 10，所以整份不用。"},
		// One that does not hold drops the others with it.
		"the last of three": {[]Command{{Kind: engine.CommandPause, Issue: 12}, {Kind: engine.CommandResume, Issue: 13}, {Kind: engine.CommandHold, Issue: 99}}, situation(), "翻出來的第 3 個指令（先別合併）說的工單 #99"},
	} {
		got, problem := Check(c.commands, c.in)
		if got != nil || !strings.HasPrefix(problem, c.want) {
			t.Errorf("%s: %+v, %q\nwant: %q", name, got, problem, c.want)
		}
	}
}

// The check of a draft: what holds, at the edges of each bound, comes out
// once, with the fields its kind uses.
func TestCheck_WhatHolds(t *testing.T) {
	notGoing := situation()
	notGoing.Going = false
	note := strings.Repeat("長", 4000)
	twenty := make([]Command, 20)
	for i := range twenty {
		twenty[i] = Command{Kind: engine.CommandPriority, Issue: 12, Priority: i + 1}
	}
	if got, problem := Check(twenty, situation()); problem != "" || len(got) != 20 {
		t.Errorf("twenty commands: %d, %q", len(got), problem)
	}
	got, problem := Check([]Command{
		{Kind: engine.CommandPriority, Issue: 12, Priority: 99},
		{Kind: engine.CommandPriority, Issue: 12, Priority: 0},
		{Kind: engine.CommandNote, Issue: 9, Note: note},
		{Kind: engine.CommandPin, Issues: []int{9, 12}},
		{Kind: engine.CommandUnpin, Issues: []int{13}},
		{Kind: engine.CommandPause, Issue: 9},
		{Kind: engine.CommandPause, Issue: 9, Priority: 3},
		{Kind: engine.CommandPause, Issue: 9, Note: "why"},
		{Kind: engine.CommandReject, Issue: 7},
		// A ticket the engine has not taken up takes commands, as the
		// buttons give them; with no run going they are kept.
		{Kind: engine.CommandCancel, Issue: 9},
	}, notGoing)
	if problem != "" {
		t.Fatal(problem)
	}
	want := []Command{
		{Kind: engine.CommandPriority, Issue: 12, Priority: 99},
		{Kind: engine.CommandPriority, Issue: 12},
		{Kind: engine.CommandNote, Issue: 9, Note: note},
		{Kind: engine.CommandPin, Issues: []int{9, 12}},
		{Kind: engine.CommandUnpin, Issues: []int{13}},
		{Kind: engine.CommandPause, Issue: 9},
		{Kind: engine.CommandPause, Issue: 9, Note: "why"},
		{Kind: engine.CommandReject, Issue: 7},
		{Kind: engine.CommandCancel, Issue: 9},
	}
	if len(got) != len(want) {
		t.Fatalf("%d commands, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if !same(got[i], want[i]) {
			t.Errorf("command %d: %+v, want %+v", i+1, got[i], want[i])
		}
	}
	// The steps at once, at their least and their most, while a run goes.
	for _, n := range []int{1, 10} {
		if got, problem := Check([]Command{{Kind: engine.CommandParallel, Parallel: n}}, situation()); problem != "" || len(got) != 1 || got[0].Parallel != n {
			t.Errorf("%d steps at once: %+v, %q", n, got, problem)
		}
	}
	// Two commands are one only when all of them is the same.
	a := Command{Kind: engine.CommandPin, Issues: []int{9, 12}}
	for _, b := range []Command{
		{Kind: engine.CommandUnpin, Issues: []int{9, 12}}, {Kind: engine.CommandPin, Issues: []int{12, 9}}, {Kind: engine.CommandPin, Issues: []int{9, 12}, Issue: 1},
		{Kind: engine.CommandPin, Issues: []int{9, 12}, Note: "x"}, {Kind: engine.CommandPin, Issues: []int{9, 12}, Priority: 1}, {Kind: engine.CommandPin, Issues: []int{9, 12}, Parallel: 1},
	} {
		if same(a, b) {
			t.Errorf("%+v is taken for %+v", b, a)
		}
	}
	if !same(a, Command{Kind: engine.CommandPin, Issues: []int{9, 12}}) {
		t.Error("a command is not itself")
	}
}

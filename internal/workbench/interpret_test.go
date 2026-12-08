package workbench

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/agent"
	"github.com/silver2dream/ai-workflow-kit/internal/engine"
	"github.com/silver2dream/ai-workflow-kit/internal/interpret"
)

// A person's plain words read as commands, from the workbench (design.md
// §11, task 5.4).

// reader plays the interpreter's run: it answers with what reply holds, and
// keeps what it was asked, and until when.
type reader struct {
	mu       sync.Mutex
	reply    agent.Result
	asked    []agent.Envelope
	deadline time.Duration
	// entered and leave, when set, hold a run in the middle: it says it has
	// started, and waits to be let go.
	entered, leave chan struct{}
}

func (r *reader) Run(ctx context.Context, env agent.Envelope) agent.Result {
	r.mu.Lock()
	r.asked = append(r.asked, env)
	if until, ok := ctx.Deadline(); ok {
		r.deadline = time.Until(until)
	}
	reply, entered, leave := r.reply, r.entered, r.leave
	r.mu.Unlock()
	if entered != nil {
		entered <- struct{}{}
		<-leave
	}
	return reply
}

func (r *reader) last() agent.Envelope {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.asked) == 0 {
		return agent.Envelope{}
	}
	return r.asked[len(r.asked)-1]
}

func (r *reader) times() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.asked)
}

func (r *reader) set(reply agent.Result) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reply = reply
}

// drafted is an interpreter's answer.
func drafted(explanation, problem, commands string) agent.Result {
	if commands == "" {
		commands = "[]"
	}
	out, _ := json.Marshal(map[string]any{"commands": json.RawMessage(commands), "explanation": explanation, "error": problem})
	return agent.Result{Status: agent.StatusOK, Output: out}
}

// reading is a workbench with one project, whose interpreter is r; it says
// of which project it was asked.
func reading(t *testing.T, r *reader) (s *Server, root, base string, roots *[]string) {
	t.Helper()
	s, root, base = added(t, openTickets)
	roots = &[]string{}
	s.opts.Interpreter = func(root string) (*interpret.Interpreter, error) {
		*roots = append(*roots, root)
		return &interpret.Interpreter{Runner: r, Profile: agent.Defaults(agent.Interpreter, agent.Profile{})}, nil
	}
	return s, root, base, roots
}

const pause12 = `[{"kind":"pause","issue":12,"issues":[],"note":"不要動 util.go","priority":0,"parallel":0},
	{"kind":"priority","issue":15,"issues":[],"note":"","priority":1,"parallel":0},
	{"kind":"pin","issue":0,"issues":[12,15],"note":"","priority":0,"parallel":0}]`

// The words go to the project's interpreter with the project's tickets: the
// lanes that are not over, where each is, and the open tickets the engine
// has not taken up. The draft comes back checked, and nothing of it is
// given to the engine.
func TestInterpret_TheDraft(t *testing.T) {
	r := &reader{reply: drafted("12 暫停並說明；15 排第一；12、15 一起做。", "", pause12)}
	s, root, base, roots := reading(t, r)
	now := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	writeLane(t, root, engine.Lane{Issue: 12, State: engine.Implementing, Priority: 2, Pinned: now})
	writeLane(t, root, engine.Lane{Issue: 13, State: engine.Paused, Resume: engine.Reviewing, PR: 31, Pinned: now})
	// A lane that is over is no ticket to give a command of, and is in no
	// group.
	writeLane(t, root, engine.Lane{Issue: 14, State: engine.Merged, PR: 32, Pinned: now})
	// A lane whose ticket GitHub does not list among the open ones has no
	// title; one pinned at another time is in another group, here alone.
	writeLane(t, root, engine.Lane{Issue: 16, State: engine.AwaitingApproval, PR: 40, Hold: true, Pinned: now.Add(time.Minute)})
	writeLane(t, root, engine.Lane{Issue: 17, State: engine.NeedsYou, Why: engine.WhyMergeBlocked, Resume: engine.Queued, Resolve: engine.ResolveRebase})
	// A lane whose pull request the resolver works on.
	writeLane(t, root, engine.Lane{Issue: 18, State: engine.Implementing, Resolve: engine.ResolveConflict, PR: 41})
	// The last run ended: none goes.
	ended, _ := json.Marshal(engine.RunInfo{PID: os.Getpid(), Host: "here", Started: time.Now().Add(-time.Hour), Beat: time.Now().Add(-time.Minute), Ended: time.Now().Add(-time.Minute), Reason: "needs_human_review"})
	write(t, root, filepath.ToSlash(engine.RunFile), string(ended))

	w := do(t, s, http.MethodPost, base+"/interpret", `{"text":"  12 先暫停，不要動 util.go；15 排第一，跟 12 一起做  "}`)
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	v := decode[InterpretView](t, w)
	if v.Going || v.Explanation != "12 暫停並說明；15 排第一；12、15 一起做。" || len(v.Commands) != 3 {
		t.Fatalf("the draft: %+v", v)
	}
	if c := v.Commands[0]; c.Kind != engine.CommandPause || c.Issue != 12 || c.Note != "不要動 util.go" {
		t.Errorf("the first command: %+v", c)
	}
	if c := v.Commands[1]; c.Kind != engine.CommandPriority || c.Issue != 15 || c.Priority != 1 {
		t.Errorf("the second command: %+v", c)
	}
	if c := v.Commands[2]; c.Kind != engine.CommandPin || len(c.Issues) != 2 || c.Issues[0] != 12 || c.Issues[1] != 15 {
		t.Errorf("the third command: %+v", c)
	}
	// As the page reads it: a priority of 0 is said, what a kind does not
	// use is left out.
	if body := w.Body.String(); !strings.Contains(body, `{"kind":"pause","issue":12,"note":"不要動 util.go","priority":0}`) || !strings.Contains(body, `{"kind":"pin","issues":[12,15],"priority":0}`) || !strings.Contains(body, `"going":false`) {
		t.Errorf("the answer: %s", body)
	}
	if len(*roots) != 1 || (*roots)[0] != root {
		t.Errorf("the interpreter of %v, want of %s", *roots, root)
	}
	env := r.last()
	if env.StateRoot != root || env.Profile.Role != agent.Interpreter {
		t.Errorf("the envelope: %+v", env)
	}
	p := env.Prompt
	for _, part := range []string{
		"No work is going now: a command is kept, and taken when work next starts.",
		"- #12 \"[feat] a\": being written. Priority 2. Done together with #13.\n",
		"- #13 \"[feat] b\": paused (it was: in review). Its pull request is #31. Done together with #12.\n",
		"- #15 \"[feat] new\": not started: the workflow takes it up when work next starts.\n",
		"- #16: a high-risk change that waits for its owner's approval. Its pull request is #40. Its merge is held.\n",
		"- #17: waits for its owner (GitHub refused the merge).\n",
		"- #18: its pull request is being brought up to its base. Its pull request is #41.\n",
		"The owner's words:\n12 先暫停，不要動 util.go；15 排第一，跟 12 一起做",
	} {
		if !strings.Contains(p, part) {
			t.Errorf("the prompt has no %q", part)
		}
	}
	if strings.Contains(p, "#14") {
		t.Errorf("a lane that is over is told:\n%s", p)
	}
	// A ticket with a lane is told once, as its lane: GitHub's list of the
	// open tickets has it too.
	for _, issue := range []string{"12", "13", "15", "16", "17", "18"} {
		if n := strings.Count(p, "- #"+issue); n != 1 {
			t.Errorf("#%s is told %d times:\n%s", issue, n, p)
		}
	}
	if strings.Contains(p, "#12 \"[feat] a\": not started") || strings.Contains(p, "#13 \"[feat] b\": not started") {
		t.Errorf("a ticket with a lane is told as not started:\n%s", p)
	}
	// In the order of their numbers, the lanes and the tickets without one
	// together.
	at := func(issue string) int { return strings.Index(p, "- #"+issue) }
	if !(at("12") < at("13") && at("13") < at("15") && at("15") < at("16") && at("16") < at("17") && at("17") < at("18")) {
		t.Errorf("the order of the tickets:\n%s", p)
	}
	// The request lasts the role's time and a little: the runtime ends the
	// run first.
	if r.deadline < 2*time.Minute+20*time.Second || r.deadline > 2*time.Minute+30*time.Second {
		t.Errorf("the request ends in %s", r.deadline)
	}
	if pending, err := engine.Pending(root); err != nil || len(pending) != 0 {
		t.Errorf("a draft gave the engine %+v, %v", pending, err)
	}

	// With a run going, the draft says so: its commands are taken at once,
	// and the steps at once can be changed.
	runningEngine(t, root)
	r.set(drafted("同時做 3 件事。", "", `[{"kind":"set_parallel","issue":0,"issues":[],"note":"","priority":0,"parallel":3}]`))
	w = do(t, s, http.MethodPost, base+"/interpret", `{"text":"同時做三件"}`)
	if v := decode[InterpretView](t, w); w.Code != http.StatusOK || !v.Going || len(v.Commands) != 1 || v.Commands[0].Kind != engine.CommandParallel || v.Commands[0].Parallel != 3 {
		t.Errorf("with a run going: %d %s", w.Code, w.Body)
	}
	if p := r.last().Prompt; !strings.Contains(p, "Work is going now: a command is taken at once.") {
		t.Errorf("with a run going:\n%s", p)
	}
}

// What comes back in place of a draft: why the words made none (the
// person's to read, and to say again), and what kept the interpreter from
// being asked or from answering.
func TestInterpret_NoDraft(t *testing.T) {
	r := &reader{reply: drafted("", "不知道你說的是哪一張工單，請說編號。", "")}
	s, root, base, _ := reading(t, r)
	writeLane(t, root, engine.Lane{Issue: 12, State: engine.Implementing})
	post := func(body string, code int, says string) {
		t.Helper()
		w := do(t, s, http.MethodPost, base+"/interpret", body)
		if got := decode[map[string]string](t, w)["error"]; w.Code != code || !strings.Contains(got, says) {
			t.Errorf("%s: %d %q, want %d saying %q", body, w.Code, got, code, says)
		}
	}

	post(`{"words":"暫停 12"}`, http.StatusBadRequest, "the request cannot be read")
	post(`not JSON`, http.StatusBadRequest, "the request cannot be read")
	if r.times() != 0 {
		t.Errorf("a request that cannot be read was given to the interpreter")
	}
	// No words, and too many: the interpreter is not asked.
	post(`{"text":"  "}`, http.StatusUnprocessableEntity, "還沒有說要做什麼。")
	post(`{"text":"`+strings.Repeat("字", interpret.MaxWords+1)+`"}`, http.StatusUnprocessableEntity, "超過 1000 個字")
	if r.times() != 0 {
		t.Errorf("words that are not read were given to the interpreter")
	}
	// It reads no commands in them, and says why.
	post(`{"text":"把那張弄一下"}`, http.StatusUnprocessableEntity, "不知道你說的是哪一張工單，請說編號。")
	// A draft that does not hold is none: a ticket there is none of, an
	// approval of a lane that waits for none, the steps at once of no run.
	r.set(drafted("暫停 99。", "", `[{"kind":"pause","issue":99,"issues":[],"note":"","priority":0,"parallel":0}]`))
	post(`{"text":"暫停 99"}`, http.StatusUnprocessableEntity, "說的工單 #99 不在 engine 手上，也不是開著的工單，所以整份不用。")
	r.set(drafted("核可 12。", "", `[{"kind":"approve","issue":12,"issues":[],"note":"","priority":0,"parallel":0}]`))
	post(`{"text":"核可 12"}`, http.StatusUnprocessableEntity, "工單 #12 現在沒有在等核可")
	r.set(drafted("同時做 2 件事。", "", `[{"kind":"set_parallel","issue":0,"issues":[],"note":"","priority":0,"parallel":2}]`))
	post(`{"text":"同時做兩件"}`, http.StatusUnprocessableEntity, "現在沒有在工作")
	// A lane that is over is no ticket of a command, as its buttons have it.
	writeLane(t, root, engine.Lane{Issue: 14, State: engine.Cancelled})
	r.set(drafted("接著做 14。", "", `[{"kind":"resume","issue":14,"issues":[],"note":"","priority":0,"parallel":0}]`))
	post(`{"text":"14 接著做"}`, http.StatusUnprocessableEntity, "說的工單 #14 不在 engine 手上")

	// The interpreter gave no answer: that is no fault of the words.
	r.set(agent.Result{Status: agent.StatusFailed, Error: "the CLI is not signed in"})
	post(`{"text":"暫停 12"}`, http.StatusBadGateway, "the interpreter (claude-code) gave no answer: it ended failed: the CLI is not signed in")
	// It cannot be set up.
	s.opts.Interpreter = func(string) (*interpret.Interpreter, error) {
		return nil, errors.New("agents.interpreter: no provider \"cheap\"")
	}
	post(`{"text":"暫停 12"}`, http.StatusInternalServerError, "the interpreter cannot be set up: agents.interpreter: no provider \"cheap\"")
	// The lanes cannot be read.
	s.opts.Interpreter = func(string) (*interpret.Interpreter, error) {
		t.Error("the interpreter was set up for lanes that cannot be read")
		return nil, errors.New("not asked")
	}
	write(t, root, engine.LanesDir+"/12.json", "{not a lane")
	post(`{"text":"暫停 12"}`, http.StatusInternalServerError, "the engine's lanes cannot be read")

	if pending, _ := engine.Pending(root); len(pending) != 0 {
		t.Errorf("no draft gave the engine %+v", pending)
	}
}

// One sentence of a project is read at a time: a second is refused while
// the first is read, and taken after; another project's is read beside it.
func TestInterpret_OneAtATime(t *testing.T) {
	r := &reader{reply: drafted("暫停 12。", "", `[{"kind":"pause","issue":12,"issues":[],"note":"","priority":0,"parallel":0}]`), entered: make(chan struct{}), leave: make(chan struct{})}
	s, root, base, _ := reading(t, r)
	writeLane(t, root, engine.Lane{Issue: 12, State: engine.Implementing})
	other := newProject(t)
	if _, err := s.AddProject(other); err != nil {
		t.Fatal(err)
	}
	writeLane(t, other, engine.Lane{Issue: 12, State: engine.Implementing})

	first := make(chan int, 1)
	go func() { first <- do(t, s, http.MethodPost, base+"/interpret", `{"text":"暫停 12"}`).Code }()
	select {
	case <-r.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the first sentence was not read")
	}
	// The second is answered at once; were it read, it would get to the
	// interpreter, and say so here.
	second := make(chan *httptest.ResponseRecorder, 1)
	go func() { second <- do(t, s, http.MethodPost, base+"/interpret", `{"text":"暫停 12"}`) }()
	select {
	case w := <-second:
		if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "another sentence of this project is being read") {
			t.Errorf("a second sentence: %d %s", w.Code, w.Body)
		}
	case <-r.entered:
		t.Error("a second sentence of the project was read while the first was")
	case <-time.After(10 * time.Second):
		t.Fatal("a second sentence was not answered")
	}
	// Another project's sentence is read while it.
	beside := make(chan int, 1)
	go func() {
		beside <- do(t, s, http.MethodPost, "/api/projects/"+projectID(other)+"/interpret", `{"text":"暫停 12"}`).Code
	}()
	select {
	case <-r.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("another project's sentence waited for this one's")
	}
	close(r.leave)
	for _, done := range []chan int{first, beside} {
		select {
		case code := <-done:
			if code != http.StatusOK {
				t.Errorf("a sentence that was read: %d", code)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("a sentence was not answered")
		}
	}
	// Read: the next is taken.
	r.mu.Lock()
	r.entered, r.leave = nil, nil
	r.mu.Unlock()
	if w := do(t, s, http.MethodPost, base+"/interpret", `{"text":"暫停 12"}`); w.Code != http.StatusOK {
		t.Errorf("the next sentence: %d %s", w.Code, w.Body)
	}
	// A sentence that made no draft frees the project as well.
	r.set(drafted("", "不清楚。", ""))
	for i := 0; i < 2; i++ {
		if w := do(t, s, http.MethodPost, base+"/interpret", `{"text":"弄一下"}`); w.Code != http.StatusUnprocessableEntity {
			t.Errorf("a sentence with no draft, time %d: %d %s", i+1, w.Code, w.Body)
		}
	}
}

// The interpreter of a project is the agent runtime's, as the project's
// configuration sets its role up; a configuration that names a provider
// there is none of has none.
func TestInterpret_TheProjectsInterpreter(t *testing.T) {
	root := newProject(t)
	in, err := interpreterOf(root)
	if err != nil {
		t.Fatal(err)
	}
	want := agent.Defaults(agent.Interpreter, agent.Profile{})
	if in.Runner == nil || in.Profile.Role != agent.Interpreter || in.Profile.Backend != want.Backend || in.Profile.Model != want.Model || in.Profile.Minutes != want.Minutes || in.Profile.Tools != agent.NoTools {
		t.Errorf("the interpreter: %+v", in.Profile)
	}

	write(t, root, ".ai/config.yaml", testConfig+`agents:
  interpreter:
    backend: cheap
    model: small-1
providers:
  cheap: {api: openai, base_url: "http://127.0.0.1:1/v1", key_env: AWKIT_TEST_NO_SUCH_KEY, model: small-0}
`)
	in, err = interpreterOf(root)
	if err != nil {
		t.Fatal(err)
	}
	if in.Profile.Backend != "cheap" || in.Profile.Model != "small-1" {
		t.Errorf("the interpreter on a provider: %+v", in.Profile)
	}

	write(t, root, ".ai/config.yaml", testConfig+`agents:
  interpreter:
    backend: nowhere
`)
	if _, err := interpreterOf(root); err == nil || !strings.Contains(err.Error(), "interpreter") {
		t.Errorf("a provider there is none of: %v", err)
	}
	write(t, root, ".ai/config.yaml", "version: [")
	if _, err := interpreterOf(root); err == nil {
		t.Error("a configuration that cannot be read has an interpreter")
	}
	// The server's own, with no stand-in: the same, said to the page.
	s, root, base := added(t, openTickets)
	write(t, root, ".ai/config.yaml", testConfig+`agents:
  interpreter:
    backend: nowhere
`)
	if w := do(t, s, http.MethodPost, base+"/interpret", `{"text":"暫停 12"}`); w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), "the interpreter cannot be set up") {
		t.Errorf("the server's own interpreter: %d %s", w.Code, w.Body)
	}
}

// The server's own interpreter, with no stand-in for it: a project whose
// interpreter is on a provider is asked through that provider, with the
// provider's key and model, and the draft comes back as from any other.
func TestInterpret_ThroughAProviderOfTheProject(t *testing.T) {
	var asked []map[string]any
	var auth []string
	var mu sync.Mutex
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" {
			http.Error(w, "not the API", http.StatusNotFound)
			return
		}
		data, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(data, &body)
		mu.Lock()
		asked = append(asked, body)
		auth = append(auth, r.Header.Get("Authorization"))
		mu.Unlock()
		draft, _ := json.Marshal(map[string]any{"commands": []any{map[string]any{"kind": "pause", "issue": 12, "issues": []int{}, "note": "", "priority": 0, "parallel": 0}}, "explanation": "暫停 #12。", "error": ""})
		out, _ := json.Marshal(map[string]any{
			"model":   "small-1",
			"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": string(draft)}, "finish_reason": "stop"}},
			"usage":   map[string]any{"prompt_tokens": 900, "completion_tokens": 40},
		})
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(out)
	}))
	defer api.Close()
	t.Setenv("AWKIT_TEST_INTERPRETER_KEY", "sk-test-interpreter-0001")

	s, root, base := added(t, openTickets)
	write(t, root, ".ai/config.yaml", testConfig+`agents:
  interpreter:
    backend: cheap
providers:
  cheap: {api: openai, base_url: "`+api.URL+`/v1", key_env: AWKIT_TEST_INTERPRETER_KEY, model: small-1}
`)
	writeLane(t, root, engine.Lane{Issue: 12, State: engine.Implementing})
	w := do(t, s, http.MethodPost, base+"/interpret", `{"text":"12 先暫停"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if v := decode[InterpretView](t, w); len(v.Commands) != 1 || v.Commands[0].Kind != engine.CommandPause || v.Commands[0].Issue != 12 || v.Explanation != "暫停 #12。" {
		t.Errorf("the draft: %+v", v)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(asked) != 1 || auth[0] != "Bearer sk-test-interpreter-0001" || asked[0]["model"] != "small-1" {
		t.Fatalf("the provider was asked %d times, as %v, on %v", len(asked), auth, asked[0]["model"])
	}
	messages, _ := asked[0]["messages"].([]any)
	prompt := ""
	if len(messages) > 0 {
		prompt, _ = messages[0].(map[string]any)["content"].(string)
	}
	if !strings.Contains(prompt, "The owner's words:\n12 先暫停") || !strings.Contains(prompt, "- #12 \"[feat] a\": being written.") {
		t.Errorf("the provider was asked:\n%s", prompt)
	}
	// The run is on record in the project, as the interpreter's, on no ticket.
	events, err := os.ReadFile(filepath.Join(root, ".ai", "state", "events", "agent.jsonl"))
	if err != nil || !strings.Contains(string(events), `"role":"interpreter"`) || !strings.Contains(string(events), `"backend":"cheap"`) || strings.Contains(string(events), `"issue_id"`) {
		t.Errorf("the run on record: %s, %v", events, err)
	}
}

// A command the person gave by confirming a draft says so in who gave it;
// one given with a control of the page does not.
func TestInterpret_TheCommandsOfADraftSaySo(t *testing.T) {
	if engine.ByWorkbench != "the workbench" || engine.ByWords != "the workbench (your words)" {
		// The page reads these two as they are (web/src/lib/engine.ts).
		t.Errorf("who gave a command: %q, %q", engine.ByWorkbench, engine.ByWords)
	}
	s, root, base := added(t, openTickets)
	s.opts.StopWait = 2 * time.Second
	writeLane(t, root, engine.Lane{Issue: 12, State: engine.Implementing})
	writeLane(t, root, engine.Lane{Issue: 13, State: engine.Ready})
	writeLane(t, root, engine.Lane{Issue: 16, State: engine.AwaitingApproval, PR: 40})
	e := runningEngine(t, root)
	for _, c := range []struct{ path, body, kind string }{
		{"/lanes/12/pause", `{"note":"n",`, engine.CommandPause},
		{"/lanes/12/resume", `{`, engine.CommandResume},
		{"/lanes/12/note", `{"note":"n",`, engine.CommandNote},
		{"/lanes/12/priority", `{"priority":1,`, engine.CommandPriority},
		{"/lanes/12/hold", `{`, engine.CommandHold},
		{"/lanes/12/release", `{`, engine.CommandRelease},
		{"/lanes/13/cancel", `{`, engine.CommandCancel},
		{"/lanes/pin", `{"issues":[12,13],`, engine.CommandPin},
		{"/lanes/unpin", `{"issues":[12],`, engine.CommandUnpin},
		{"/engine/parallel", `{"parallel":2,`, engine.CommandParallel},
		{"/lanes/16/approve", `{`, engine.CommandApprove},
		{"/lanes/16/reject", `{"note":"n",`, engine.CommandReject},
	} {
		for words, by := range map[string]string{`"words":true}`: engine.ByWords, `"words":false}`: engine.ByWorkbench} {
			w := do(t, s, http.MethodPost, base+c.path, c.body+words)
			if w.Code != http.StatusOK {
				t.Errorf("%s %s: %d %s", c.path, words, w.Code, w.Body)
				continue
			}
			if v := decode[LaneCommandView](t, w); v.Command.Kind != c.kind || v.Command.By != by {
				t.Errorf("%s %s: the page is told %+v", c.path, words, v.Command)
			}
			if given := e.last(); given.Kind != c.kind || given.By != by {
				t.Errorf("%s %s: the engine was given %+v", c.path, words, given)
			}
		}
	}
}

package workbench

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/council"
	"github.com/silver2dream/ai-workflow-kit/internal/kickoff"
)

// A table of three for the tests: one decides, one plans, each owns a file.
const meetingRoster = `
limits:
  calls: 60
roles:
  - id: owner
    title: Product Owner
    decides: true
    stance: You answer for what is built.
    owns: [docs/product/requirements.md]
  - id: builder
    title: Builder
    plans: true
    stance: You answer for how it is built.
    owns: [docs/tech/architecture.md]
  - id: skeptic
    title: Skeptic
    stance: You look for how it fails.
    owns: [docs/qa/risks.md]
`

// spawned is what the workbench started, in place of awkit.
type spawned struct {
	mu    sync.Mutex
	calls []struct {
		root string
		args []string
		log  string
	}
}

func (s *spawned) spawn(root string, args []string, log string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, struct {
		root string
		args []string
		log  string
	}{root, args, log})
	return 4242, nil
}

func (s *spawned) last() (string, []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.calls) == 0 {
		return "", nil
	}
	c := s.calls[len(s.calls)-1]
	return c.root, c.args
}

// meetingProject is a workbench with a project that has a roster and a plan
// p1 of two topics, whose meeting is in the state given (none when empty).
func meetingProject(t *testing.T, state string) (*Server, string, string, *spawned, *bool) {
	t.Helper()
	s, root, base := added(t, nil)
	write(t, root, ".ai/roster.yaml", meetingRoster)
	write(t, root, "docs/plans/p1/brief.md", "A health endpoint.\n")
	agenda := &council.Agenda{Plan: "p1", Questions: []string{"Who calls it?"}, Topics: []council.Topic{
		{ID: "scope", Title: "What is built", Question: "What does it do?", Lead: "owner", Speakers: []string{"skeptic"}, Writes: []string{"docs/product/requirements.md"}},
		{ID: "build", Title: "How it is built", Question: "How?", Lead: "builder", Speakers: []string{"skeptic"}, Writes: []string{"docs/tech/architecture.md"}},
	}}
	if err := council.SaveAgenda(root, agenda); err != nil {
		t.Fatal(err)
	}
	alive := true
	spawn := &spawned{}
	s.opts.Spawn = spawn.spawn
	s.opts.Alive = func(int, time.Time) bool { return alive }
	if state != "" {
		setLive(t, root, "p1", state)
	}
	return s, root, base, spawn, &alive
}

func setLive(t *testing.T, root, id, state string) {
	t.Helper()
	live := council.Live{PID: 4242, State: state, Topic: 1, Topics: 2, Step: "topic scope skeptic speaks", Speaker: "skeptic", Calls: 3, Limit: 60, Started: liveStarted}
	data, _ := json.Marshal(live)
	write(t, root, ".ai/state/council/"+id+"/live.json", string(data))
}

// A meeting started from the page runs in a process of its own, as awkit
// plan would at the terminal, named before it starts so that the page can
// follow it.
func TestMeetings_Start(t *testing.T) {
	s, root, base, spawn, _ := meetingProject(t, "")
	if w := do(t, s, http.MethodPost, base+"/plans", `{"brief": "  "}`); w.Code != http.StatusBadRequest {
		t.Errorf("an empty brief: %d", w.Code)
	}
	w := do(t, s, http.MethodPost, base+"/plans", `{"brief": "A daily login reward.", "review_agenda": true, "ask": true}`)
	if w.Code != http.StatusAccepted {
		t.Fatalf("start: %d %s", w.Code, w.Body)
	}
	id := decode[map[string]string](t, w)["id"]
	if !strings.HasSuffix(id, "-a-daily-login-reward") {
		t.Errorf("id = %q", id)
	}
	dir, args := spawn.last()
	brief := filepath.Join(council.StateDir(root, id), "brief-from-workbench.md")
	want := []string{"plan", "--name", id, "--brief-file", brief, "--review-agenda", "--ask-in-workbench", "--state-root", root}
	if dir != root || strings.Join(args, "|") != strings.Join(want, "|") {
		t.Errorf("spawned in %s: %v\nwant %v", dir, args, want)
	}
	// The page follows the meeting at once, before it wrote its brief.
	if w := do(t, s, http.MethodGet, base+"/plans/"+id, ""); w.Code != http.StatusOK || decode[PlanDetail](t, w).Brief != "A daily login reward." {
		t.Errorf("a meeting just started: %d %s", w.Code, w.Body)
	}
	if data, _ := os.ReadFile(brief); string(data) != "A daily login reward.\n" {
		t.Errorf("brief = %q", data)
	}
	if spawn.calls[0].log != filepath.Join(council.StateDir(root, id), "meeting.log") {
		t.Errorf("log = %s", spawn.calls[0].log)
	}
	// It is in the list of plans at once too, with the brief it was given:
	// one that could not start is found again there.
	listed := false
	for _, plan := range decode[map[string][]PlanView](t, do(t, s, http.MethodGet, base+"/plans", ""))["plans"] {
		listed = listed || plan.ID == id && plan.Brief == "A daily login reward."
	}
	if !listed {
		t.Errorf("the plan just started is not listed")
	}

	// One meeting at a time in a project.
	setLive(t, root, "p1", council.LiveMeeting)
	if w := do(t, s, http.MethodPost, base+"/plans", `{"brief": "Another thing."}`); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "p1") {
		t.Errorf("a second meeting: %d %s", w.Code, w.Body)
	}
}

// The page sees where a meeting is; a meeting whose process is gone without
// a word is said to have stopped.
func TestMeetings_Detail(t *testing.T) {
	s, root, base, _, alive := meetingProject(t, council.LiveMeeting)
	if _, err := council.Say(root, "p1", "Phones first.", "", time.Now()); err != nil {
		t.Fatal(err)
	}
	write(t, root, ".ai/state/council/p1/transcript.jsonl",
		`{"seq": 1, "step": "moderator sets the agenda", "kind": "agenda", "role": "moderator"}`+"\n"+
			`{"seq": 2, "step": "topic scope owner proposes", "topic": "scope", "kind": "proposal", "role": "owner", "data": {"says": "Build it."}}`+"\n")
	write(t, root, ".ai/state/council/p1/meeting.log", "AWK Plan: 3 roles at the table\nline two\n")

	raw := do(t, s, http.MethodGet, base+"/plans/p1", "").Body.String()
	// The page reads what the council writes by the names JSON gives it.
	for _, want := range []string{`"agenda":{"plan":"p1","questions":["Who calls it?"],"topics":[{"id":"scope"`, `"meeting":{"state":"meeting"`} {
		if !strings.Contains(raw, want) {
			t.Errorf("the detail lacks %s:\n%s", want, raw)
		}
	}
	detail := decode[PlanDetail](t, do(t, s, http.MethodGet, base+"/plans/p1", ""))
	if detail.Brief != "A health endpoint." || detail.Meeting == nil || detail.Meeting.State != council.LiveMeeting || detail.Meeting.Speaker != "skeptic" ||
		detail.Agenda == nil || len(detail.Agenda.Topics) != 2 || len(detail.Words) != 1 || detail.Log != nil {
		t.Errorf("detail = %+v", detail)
	}
	*alive = false
	detail = decode[PlanDetail](t, do(t, s, http.MethodGet, base+"/plans/p1", ""))
	if detail.Meeting.State != meetingStopped || !strings.Contains(detail.Meeting.Note, "gone") || len(detail.Log) != 2 {
		t.Errorf("a meeting whose process is gone = %+v, log %v", detail.Meeting, detail.Log)
	}
	plans := decode[struct {
		Plans []PlanView `json:"plans"`
	}](t, do(t, s, http.MethodGet, base+"/plans", ""))
	if len(plans.Plans) != 1 || plans.Plans[0].Meeting == nil || plans.Plans[0].Meeting.State != meetingStopped {
		t.Errorf("plans = %+v", plans)
	}

	transcript := decode[struct {
		Entries []council.Entry `json:"entries"`
	}](t, do(t, s, http.MethodGet, base+"/plans/p1/transcript?since=1", ""))
	if len(transcript.Entries) != 1 || transcript.Entries[0].Kind != council.EntryProposal {
		t.Errorf("transcript since 1 = %+v", transcript.Entries)
	}
	if w := do(t, s, http.MethodGet, base+"/plans/nothing", ""); w.Code != http.StatusNotFound {
		t.Errorf("a plan that is not there: %d", w.Code)
	}
	if w := do(t, s, http.MethodGet, base+"/plans/..%2F..%2Fx", ""); w.Code != http.StatusNotFound {
		t.Errorf("a path for a plan: %d", w.Code)
	}
}

// The owner says something, and pauses the meeting, from the page.
func TestMeetings_SayAndPause(t *testing.T) {
	s, root, base, _, alive := meetingProject(t, council.LiveMeeting)
	w := do(t, s, http.MethodPost, base+"/plans/p1/say", `{"text": "Phones first.", "question": "Who calls it?"}`)
	if w.Code != http.StatusOK || decode[council.OwnerWord](t, w).ID != "W1" {
		t.Errorf("say: %d %s", w.Code, w.Body)
	}
	if w := do(t, s, http.MethodPost, base+"/plans/p1/say", `{"text": ""}`); w.Code != http.StatusBadRequest {
		t.Errorf("say nothing: %d", w.Code)
	}
	if words, _ := council.Words(root, "p1"); len(words) != 1 || words[0].Question != "Who calls it?" {
		t.Errorf("words = %+v", words)
	}
	if w := do(t, s, http.MethodPost, base+"/plans/p1/pause", ""); w.Code != http.StatusNoContent {
		t.Errorf("pause: %d %s", w.Code, w.Body)
	}
	if _, err := os.Stat(filepath.Join(council.StateDir(root, "p1"), "pause")); err != nil {
		t.Errorf("no pause was asked for: %v", err)
	}
	*alive = false
	if w := do(t, s, http.MethodPost, base+"/plans/p1/pause", ""); w.Code != http.StatusConflict {
		t.Errorf("pause a meeting that is not going on: %d", w.Code)
	}
}

// Going on: once the owner looked at the agenda, or answered the questions,
// the meeting is started again where it stopped.
func TestMeetings_GoOn(t *testing.T) {
	s, root, base, spawn, alive := meetingProject(t, council.LiveMeeting)
	if w := do(t, s, http.MethodPost, base+"/plans/p1/continue", ""); w.Code != http.StatusConflict {
		t.Errorf("go on with a meeting that is going on: %d", w.Code)
	}
	*alive = false
	setLive(t, root, "p1", council.LiveAgenda)
	if w := do(t, s, http.MethodPost, base+"/plans/p1/continue", ""); w.Code != http.StatusAccepted {
		t.Fatalf("go on after the agenda: %d %s", w.Code, w.Body)
	}
	if _, err := os.Stat(filepath.Join(council.StateDir(root, "p1"), "agenda-released")); err != nil {
		t.Error("the agenda was not let go")
	}
	if dir, args := spawn.last(); dir != root || strings.Join(args, " ") != "plan --resume p1 --state-root "+root {
		t.Errorf("spawned: %v", args)
	}

	// The questions wait for their answers.
	setLive(t, root, "p1", council.LiveQuestions)
	write(t, root, ".ai/state/council/p1/questions.json", `["Who calls it?", "How often?"]`)
	before := len(spawn.calls)
	if w := do(t, s, http.MethodPost, base+"/plans/p1/continue", ""); w.Code != http.StatusConflict {
		t.Errorf("go on without the answers: %d", w.Code)
	}
	if w := do(t, s, http.MethodPost, base+"/plans/p1/answers", `{"answers": [{"question": "Who is it?", "answer": "x"}]}`); w.Code != http.StatusBadRequest {
		t.Errorf("an answer to a question nobody asked: %d", w.Code)
	}
	if len(spawn.calls) != before {
		t.Error("the meeting went on without its answers")
	}
	if w := do(t, s, http.MethodPost, base+"/plans/p1/answers", `{"answers": [{"question": "Who calls it?", "answer": "The probe."}, {"question": "How often?", "answer": ""}]}`); w.Code != http.StatusAccepted {
		t.Fatalf("answers: %d %s", w.Code, w.Body)
	}
	if len(spawn.calls) != before+1 {
		t.Error("the meeting did not go on with the answers")
	}
}

// The owner changes the agenda before the meeting holds it: what was taken
// up stays as it was, and an agenda the table cannot hold is not kept.
func TestMeetings_Agenda(t *testing.T) {
	s, root, base, _, alive := meetingProject(t, council.LiveMeeting)
	changed := `{"questions": [], "topics": [
	  {"id": "scope", "title": "What is built, for a phone", "question": "What does it do?", "lead": "owner", "speakers": ["skeptic"], "reads": [], "writes": ["docs/product/requirements.md"]}
	]}`
	if w := do(t, s, http.MethodPut, base+"/plans/p1/agenda", changed); w.Code != http.StatusConflict {
		t.Errorf("change the agenda of a meeting that is going on: %d", w.Code)
	}
	*alive = false
	if w := do(t, s, http.MethodPut, base+"/plans/p1/agenda", strings.Replace(changed, `"lead": "owner"`, `"lead": "nobody"`, 1)); w.Code != http.StatusBadRequest {
		t.Errorf("an agenda the table cannot hold: %d %s", w.Code, w.Body)
	}
	if w := do(t, s, http.MethodPut, base+"/plans/p1/agenda", changed); w.Code != http.StatusOK {
		t.Fatalf("change the agenda: %d %s", w.Code, w.Body)
	}
	if agenda, _ := council.LoadAgenda(root, "p1"); len(agenda.Topics) != 1 || agenda.Topics[0].Title != "What is built, for a phone" {
		t.Errorf("agenda = %+v", agenda)
	}

	// Topic 1 was taken up: it stays.
	write(t, root, ".ai/state/council/p1/record.json", `{"id": "p1", "topics": [{"number": 1, "started": true, "topic":
	  {"id": "scope", "title": "What is built, for a phone", "question": "What does it do?", "lead": "owner", "speakers": ["skeptic"], "reads": [], "writes": ["docs/product/requirements.md"]}}]}`)
	if w := do(t, s, http.MethodPut, base+"/plans/p1/agenda", strings.Replace(changed, "for a phone", "for a watch", 1)); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "taken up already") {
		t.Errorf("change a topic that was taken up: %d %s", w.Code, w.Body)
	}
}

func putWorkList(t *testing.T, root string) {
	t.Helper()
	list := &council.WorkList{Plan: "p1", Tickets: []council.Ticket{
		{Key: "t1", Title: "[chore] set up the module", Repo: "root", Summary: "The module.", Scope: []string{"go.mod"}, Acceptance: []string{"go build passes"}, Paths: []string{"go.mod"}, Risk: "medium"},
		{Key: "t2", Title: "[feat] serve /healthz", Repo: "root", Summary: "The endpoint.", Scope: []string{"handler"}, Acceptance: []string{"answers 200"}, DependsOn: []string{"t1"}, Paths: []string{"internal/health/**"}, Risk: "low"},
	}}
	if err := council.SaveWorkList(root, list); err != nil {
		t.Fatal(err)
	}
}

// The owner changes and drops tickets before approving them; each change is
// kept only when the list would still be approved.
func TestMeetings_Tickets(t *testing.T) {
	s, root, base, _, _ := meetingProject(t, council.LiveFinished)
	putWorkList(t, root)
	w := do(t, s, http.MethodPut, base+"/plans/p1/tickets/t2", `{"title": "[feat] serve /health", "summary": "The endpoint.", "scope": ["handler"], "acceptance": ["answers 200"], "testing": [], "paths": ["internal/health/**"], "risk": "low"}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "[feat] serve /health") {
		t.Errorf("change a ticket: %d %s", w.Code, w.Body)
	}
	if w := do(t, s, http.MethodPut, base+"/plans/p1/tickets/t2", `{"title": "serve it", "summary": "x", "scope": ["a"], "acceptance": ["b"], "testing": [], "paths": ["x/**"], "risk": "low"}`); w.Code != http.StatusBadRequest {
		t.Errorf("a title out of form: %d", w.Code)
	}
	if w := do(t, s, http.MethodDelete, base+"/plans/p1/tickets/t1", ""); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "t2 waits for t1") {
		t.Errorf("drop a ticket another waits for: %d %s", w.Code, w.Body)
	}
	if w := do(t, s, http.MethodDelete, base+"/plans/p1/tickets/t2", ""); w.Code != http.StatusOK {
		t.Errorf("drop a ticket: %d %s", w.Code, w.Body)
	}
	if list, _ := council.LoadWorkList(root, "p1"); len(list.Tickets) != 1 {
		t.Errorf("tickets = %+v", list.Tickets)
	}
}

// The page is told where the decisions that stand and the tickets come from,
// as they stand now: what the record says of the decisions, and the work list
// as the owner left it. A plan held before sources were asked for is told
// nothing of them.
func TestMeetings_Grounding(t *testing.T) {
	s, root, base, _, _ := meetingProject(t, council.LiveFinished)
	list := &council.WorkList{Plan: "p1", Tickets: []council.Ticket{
		{Key: "t1", Title: "[chore] set up the module", Repo: "root", Summary: "The module.", Scope: []string{"go.mod"}, Acceptance: []string{"go build passes"}, Paths: []string{"go.mod"}, Risk: "medium", Sources: []string{"D1"}},
		{Key: "t2", Title: "[feat] serve /healthz", Repo: "root", Summary: "The endpoint.", Scope: []string{"handler"}, Acceptance: []string{"answers 200"}, DependsOn: []string{"t1"}, Paths: []string{"internal/health/**"}, Risk: "low", Sources: []string{"D9", "B1"}},
		{Key: "t3", Title: "[feat] a cache", Repo: "root", Summary: "A cache.", Scope: []string{"cache"}, Acceptance: []string{"it caches"}, Paths: []string{"internal/cache/**"}, Risk: "low"},
	}}
	if err := council.SaveWorkList(root, list); err != nil {
		t.Fatal(err)
	}
	record := func(check string) {
		write(t, root, ".ai/state/council/p1/"+council.RecordFile, `{"id": "p1", "brief": "A health endpoint.", "status": "finished", "answers": [], "words": [], "topics": [], "revisions": [],
 "decisions": [{"id": "D1", "title": "scope", "decision": "Build it.", "rationale": "", "dissent": "", "sources": ["B1"]},
               {"id": "D2", "title": "alerts", "decision": "Page somebody.", "rationale": "", "dissent": ""},
               {"id": "D3", "title": "old", "decision": "Gone.", "rationale": "", "dissent": "", "replaced_by": "D4"}],
 "assumptions": [], "documents": [], "findings": [], "data_open": [], "pages": [], "milestones": [], "tickets": [], "list_objections": [], "later": []`+check+`, "calls": 1, "updated": "2026-12-06T00:00:00Z"}`)
	}

	// No reading of sources on record: the plan was held before they were asked for.
	record("")
	raw := do(t, s, http.MethodGet, base+"/plans/p1", "").Body.String()
	if strings.Contains(raw, `"grounding"`) {
		t.Errorf("a plan held before sources were asked for is given a grounding:\n%s", raw)
	}

	record(`, "source_check": {"read": false, "note": "claude failed: exit status 1"}`)
	raw = do(t, s, http.MethodGet, base+"/plans/p1", "").Body.String()
	// The page reads it by the names JSON gives it.
	for _, want := range []string{
		`"grounding":{"decisions":[{"item":"D1","title":"scope","sources":[{"name":"B1","kind":"brief","there":true,"says":"A health endpoint."}],"state":"ok","unread":"reader"}`,
		`{"item":"D2","title":"alerts","sources":[],"state":"none"}`,
		`{"item":"t2","title":"[feat] serve /healthz","sources":[{"name":"D9","kind":"decision","there":false},{"name":"B1","kind":"brief","there":true,"says":"A health endpoint."}],"state":"missing"}`,
		`"read":false,"note":"claude failed: exit status 1"}`,
	} {
		if !strings.Contains(raw, want) {
			t.Errorf("the detail lacks %s:\n%s", want, raw)
		}
	}
	detail := decode[PlanDetail](t, do(t, s, http.MethodGet, base+"/plans/p1", ""))
	g := detail.Grounding
	// The decision that was replaced is none of them; the tickets are the list's.
	if g == nil || len(g.Decisions) != 2 || len(g.Tickets) != 3 || g.Tickets[0].State != council.GroundedOK || g.Tickets[2].State != council.GroundedNone || detail.ListProblem != "" {
		t.Fatalf("grounding = %+v (list problem %q)", g, detail.ListProblem)
	}

	// A ticket the owner drops is none of them from then on; what the others
	// rest on is as it was. What is marked keeps nothing from being approved.
	if w := do(t, s, http.MethodDelete, base+"/plans/p1/tickets/t3", ""); w.Code != http.StatusOK {
		t.Fatalf("drop a ticket: %d %s", w.Code, w.Body)
	}
	if w := do(t, s, http.MethodPut, base+"/plans/p1/tickets/t2", `{"title": "[feat] serve /health", "summary": "The endpoint.", "scope": ["handler"], "acceptance": ["answers 200"], "testing": [], "paths": ["internal/health/**"], "risk": "low"}`); w.Code != http.StatusOK {
		t.Fatalf("change a ticket: %d %s", w.Code, w.Body)
	}
	detail = decode[PlanDetail](t, do(t, s, http.MethodGet, base+"/plans/p1", ""))
	if g := detail.Grounding; len(g.Tickets) != 2 || g.Tickets[1].Title != "[feat] serve /health" || g.Tickets[1].State != council.GroundedMissing || len(g.Tickets[1].Sources) != 2 || detail.ListProblem != "" {
		t.Errorf("after the owner changed the list: %+v (list problem %q)", detail.Grounding, detail.ListProblem)
	}
}

// Approving from the page is `awkit plan approve --merge-docs` in a process
// of its own: its checks may take a while. The page follows its record; the
// work list is not changed meanwhile, and a second approval is not started.
func TestMeetings_Approve(t *testing.T) {
	s, root, base, spawn, alive := meetingProject(t, council.LiveFinished)
	putWorkList(t, root)
	// What an approval before left is not this one's.
	if err := council.WriteApproval(root, "p1", &council.ApprovalRecord{PID: 1, State: council.ApprovalFailed, Why: "checks"}); err != nil {
		t.Fatal(err)
	}
	if w := do(t, s, http.MethodPost, base+"/plans/p1/approve", ""); w.Code != http.StatusAccepted {
		t.Fatalf("approve: %d %s", w.Code, w.Body)
	}
	dir, args := spawn.last()
	want := []string{"plan", "approve", "p1", "--merge-docs", "--state-root", root}
	if dir != root || strings.Join(args, "|") != strings.Join(want, "|") {
		t.Errorf("spawned in %s: %v\nwant %v", dir, args, want)
	}
	if _, err := council.ReadApproval(root, "p1"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the record of the approval before is still there: %v", err)
	}

	// The process writes where it is: the page shows it.
	if err := council.WriteApproval(root, "p1", &council.ApprovalRecord{PID: 4242, State: council.ApprovalWorking, Step: "checks", PR: 41, URL: "https://github.com/acme/game/pull/41"}); err != nil {
		t.Fatal(err)
	}
	detail := decode[PlanDetail](t, do(t, s, http.MethodGet, base+"/plans/p1", ""))
	if detail.Approval == nil || detail.Approval.State != council.ApprovalWorking || detail.Approval.PR != 41 {
		t.Errorf("approval = %+v", detail.Approval)
	}
	if w := do(t, s, http.MethodPost, base+"/plans/p1/approve", ""); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "being approved already") {
		t.Errorf("a second approval: %d %s", w.Code, w.Body)
	}
	if w := do(t, s, http.MethodDelete, base+"/plans/p1/tickets/t2", ""); w.Code != http.StatusConflict {
		t.Errorf("drop a ticket while it is approved: %d %s", w.Code, w.Body)
	}
	// Its process gone: it stopped, and can be approved again.
	*alive = false
	detail = decode[PlanDetail](t, do(t, s, http.MethodGet, base+"/plans/p1", ""))
	if detail.Approval == nil || detail.Approval.State != "stopped" {
		t.Errorf("approval = %+v", detail.Approval)
	}
	if w := do(t, s, http.MethodPost, base+"/plans/p1/approve", ""); w.Code != http.StatusAccepted {
		t.Errorf("approving again: %d %s", w.Code, w.Body)
	}
	*alive = true

	// Not while a run is going: it would take up the tickets half way.
	lock, _ := json.Marshal(kickoff.LockInfo{PID: os.Getpid(), StartTime: time.Now(), Hostname: "here"})
	write(t, root, ".ai/state/kickoff.lock", string(lock))
	if w := do(t, s, http.MethodPost, base+"/plans/p1/approve", ""); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "a run is going") {
		t.Errorf("approve with a run going: %d %s", w.Code, w.Body)
	}
	if err := os.Remove(filepath.Join(root, ".ai", "state", "kickoff.lock")); err != nil {
		t.Fatal(err)
	}
	// Nor while a meeting of the project writes the documents.
	setLive(t, root, "p1", council.LiveMeeting)
	if w := do(t, s, http.MethodPost, base+"/plans/p1/approve", ""); w.Code != http.StatusConflict {
		t.Errorf("approve while the meeting goes on: %d %s", w.Code, w.Body)
	}
	setLive(t, root, "p1", council.LiveFinished)

	// Once the tickets are issues, they cannot be changed.
	list, _ := council.LoadWorkList(root, "p1")
	list.Tickets[0].Issue = 101
	if err := council.SaveWorkList(root, list); err != nil {
		t.Fatal(err)
	}
	if err := council.WriteApproval(root, "p1", &council.ApprovalRecord{PID: 4242, State: council.ApprovalDone, Step: "done"}); err != nil {
		t.Fatal(err)
	}
	if w := do(t, s, http.MethodPut, base+"/plans/p1/tickets/t1", `{"title": "[chore] x", "summary": "x", "scope": ["a"], "acceptance": ["b"], "testing": [], "paths": ["x/**"], "risk": "low"}`); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "#101") {
		t.Errorf("change a ticket that is an issue: %d %s", w.Code, w.Body)
	}
}

// The stream tells the page when a meeting moves, and not for every prompt
// and answer it keeps.
func TestMeetings_TheStreamFollowsAMeeting(t *testing.T) {
	root := t.TempDir()
	var meeting area
	for _, a := range areas {
		if a.name == "meeting" {
			meeting = a
		}
	}
	before := fingerprint(root, meeting)
	write(t, root, ".ai/state/council/p1/calls/001-x.md", "a prompt")
	write(t, root, ".ai/state/council/p1/answers.json", "{}")
	if fingerprint(root, meeting) != before {
		t.Error("a prompt the meeting keeps was told as a change")
	}
	setLive(t, root, "p1", council.LiveMeeting)
	if fingerprint(root, meeting) == before {
		t.Error("where the meeting is was not told as a change")
	}
	before = fingerprint(root, meeting)
	if err := council.WriteApproval(root, "p1", &council.ApprovalRecord{State: council.ApprovalWorking, Step: "checks"}); err != nil {
		t.Fatal(err)
	}
	if fingerprint(root, meeting) == before {
		t.Error("where an approval is was not told as a change")
	}
}

// The page shows who sits at the table; a project without a roster gets one
// at its first plan.
func TestMeetings_Roster(t *testing.T) {
	s, root, base, _, _ := meetingProject(t, "")
	roster := decode[RosterView](t, do(t, s, http.MethodGet, base+"/roster", ""))
	if roster.Missing || len(roster.Roles) != 3 || roster.Roles[0].ID != "owner" || !roster.Roles[0].Decides || !roster.Roles[1].Plans ||
		roster.Roles[2].Stance != "You look for how it fails." || roster.Calls != 60 || roster.Roles[0].Owns[0] != "docs/product/requirements.md" {
		t.Errorf("roster = %+v", roster)
	}
	// Who answers for each role: the roster's, or its own.
	if roster.Roles[0].Provider != "claude" {
		t.Errorf("a role on the roster's provider: %+v", roster.Roles[0])
	}
	data, err := os.ReadFile(filepath.Join(root, ".ai", "roster.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	write(t, root, ".ai/roster.yaml", strings.Replace(string(data), "    title: Skeptic\n", "    title: Skeptic\n    provider: codex\n", 1))
	if skeptic := decode[RosterView](t, do(t, s, http.MethodGet, base+"/roster", "")).Roles[2]; skeptic.Provider != "codex" || skeptic.Model != "" {
		t.Errorf("a role on codex: %+v", skeptic)
	}
	if err := os.Remove(filepath.Join(root, ".ai", "roster.yaml")); err != nil {
		t.Fatal(err)
	}
	if missing := decode[RosterView](t, do(t, s, http.MethodGet, base+"/roster", "")); !missing.Missing || missing.Roles == nil {
		t.Errorf("no roster = %+v", missing)
	}
	write(t, root, ".ai/roster.yaml", "roles: [")
	if w := do(t, s, http.MethodGet, base+"/roster", ""); w.Code != http.StatusConflict {
		t.Errorf("a roster that cannot be read: %d", w.Code)
	}
}

// The page is told the part of the meeting it is at, or stopped at: the
// owner's review, with the words it is of.
func TestMeetings_ThePartOfTheMeeting(t *testing.T) {
	s, root, base, _, _ := meetingProject(t, "")
	live := council.Live{PID: 4242, State: council.LiveFailed, Topics: 2, Phase: council.PhaseOwner, Words: []string{"W3", "W4"},
		Note: "the meeting stopped at the work list: owner W3, W4 review: context deadline exceeded", Calls: 1, Limit: 60}
	data, _ := json.Marshal(live)
	write(t, root, ".ai/state/council/p1/live.json", string(data))
	meeting := decode[PlanDetail](t, do(t, s, http.MethodGet, base+"/plans/p1", "")).Meeting
	if meeting == nil || meeting.State != council.LiveFailed || meeting.Phase != council.PhaseOwner || strings.Join(meeting.Words, ",") != "W3,W4" || meeting.Topic != 0 {
		t.Errorf("meeting = %+v", meeting)
	}
}

// Stopped at once, a meeting is told to (council.StopNow) and stops by
// itself in a moment; one whose process does not is ended, with what it
// started.
func TestMeetings_StopNow(t *testing.T) {
	s, root, base, _, alive := meetingProject(t, council.LiveMeeting)
	s.opts.StopWait = 2 * time.Second
	var ended []int
	s.opts.Kill = func(pid int) error {
		ended = append(ended, pid)
		*alive = false
		return nil
	}
	mark := filepath.Join(council.StateDir(root, "p1"), "stop-now")
	// The meeting sees the word and stops, as the council does.
	go func() {
		for range 100 {
			if _, err := os.Stat(mark); err == nil {
				live := council.Live{PID: 4242, State: council.LivePaused, StoppedNow: true, Dropped: 2, Topic: 1, Topics: 2, Calls: 3, Limit: 60}
				data, _ := json.Marshal(live)
				write(t, root, ".ai/state/council/p1/live.json", string(data))
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	w := do(t, s, http.MethodPost, base+"/plans/p1/pause", `{"now": true}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"now"`) || len(ended) != 0 {
		t.Fatalf("stop at once: %d %s (ended %v)", w.Code, w.Body, ended)
	}
	meeting := decode[PlanDetail](t, do(t, s, http.MethodGet, base+"/plans/p1", "")).Meeting
	if meeting.State != council.LivePaused || !meeting.StoppedNow || meeting.Dropped != 2 {
		t.Errorf("meeting = %+v", meeting)
	}

	// A meeting that does not stop by itself is ended.
	setLive(t, root, "p1", council.LiveMeeting)
	*alive = true
	s.opts.StopWait = 300 * time.Millisecond
	w = do(t, s, http.MethodPost, base+"/plans/p1/pause", `{"now": true}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"ended"`) || len(ended) != 1 || ended[0] != 4242 {
		t.Errorf("a meeting that did not stop: %d %s (ended %v)", w.Code, w.Body, ended)
	}
	if meeting := decode[PlanDetail](t, do(t, s, http.MethodGet, base+"/plans/p1", "")).Meeting; meeting.State != meetingStopped {
		t.Errorf("after it was ended: %+v", meeting)
	}
	if w := do(t, s, http.MethodPost, base+"/plans/p1/pause", `{"now": true}`); w.Code != http.StatusConflict {
		t.Errorf("a meeting that is not going on: %d", w.Code)
	}
}

// liveStarted is when the meetings of the tests started.
var liveStarted = time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)

// A meeting runs while the process that holds it has run since it started:
// its id given to a process that started after is another process's, and
// the meeting has stopped.
func TestMeetings_AnIDGivenAgain(t *testing.T) {
	s, _, base, _, _ := meetingProject(t, council.LiveMeeting)
	var asked time.Time
	s.opts.Alive = func(pid int, since time.Time) bool {
		asked = since
		return since.Before(liveStarted) // a process that started before the meeting
	}
	detail := decode[PlanDetail](t, do(t, s, http.MethodGet, base+"/plans/p1", ""))
	if !asked.Equal(liveStarted) {
		t.Errorf("asked since %v, want when the meeting started", asked)
	}
	if detail.Meeting == nil || detail.Meeting.State != meetingStopped {
		t.Errorf("a meeting whose id a later process has: %+v", detail.Meeting)
	}
}

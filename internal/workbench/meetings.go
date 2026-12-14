package workbench

import (
	"bufio"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/council"
	"github.com/silver2dream/ai-workflow-kit/internal/layout"
	"github.com/silver2dream/ai-workflow-kit/internal/status"
)

// A plan's meeting is held by `awkit plan`, started from the page in a
// process of its own (spawnAwkit): closing the page or the workbench does not
// end it. The page follows it in the files it keeps (council.ReadLive,
// ReadTranscript, ReadRecord), and takes part in it the way a person at the
// terminal does (council.Say, Pause, ReleaseAgenda, AnswerQuestions).

// MeetingState is where a plan's meeting is.
type MeetingState struct {
	// State is one of the council's (meeting, agenda, questions, paused,
	// finished, failed), or stopped: it said it was meeting, and the process
	// that held it is gone.
	State  string `json:"state"`
	Note   string `json:"note,omitempty"`
	Topic  int    `json:"topic"`
	Topics int    `json:"topics"`
	// Phase is the part of the meeting it is at, or stopped at (the
	// council's Phase…); empty from a meeting before it said so. Words are
	// the owner's words its review is of.
	Phase string   `json:"phase,omitempty"`
	Words []string `json:"words,omitempty"`
	// StoppedNow says the owner stopped it at once; Dropped is how many
	// calls under way were dropped then.
	StoppedNow bool      `json:"stopped_now,omitempty"`
	Dropped    int       `json:"dropped,omitempty"`
	Step       string    `json:"step,omitempty"`
	Speaker    string    `json:"speaker,omitempty"`
	Calls      int       `json:"calls"`
	Limit      int       `json:"limit"`
	Updated    time.Time `json:"updated"`
	// Questions counts the questions that wait for the owner's answers.
	Questions int `json:"questions"`
}

// The state of a meeting whose process is gone without saying it stopped.
const meetingStopped = "stopped"

// meetingOf returns where a plan's meeting is; nil for a plan whose meeting
// left no word of it (one held before meetings said so).
func (s *Server) meetingOf(root, id string) *MeetingState {
	live, err := council.ReadLive(root, id)
	if err != nil {
		return nil
	}
	gone := false
	if live.State == council.LiveMeeting && !s.opts.Alive(live.PID, live.Started) {
		// A process that ends writes how it ended, and goes: it may have
		// done both between the read above and the look at it. What it
		// wrote last is read once more before it is said to have stopped.
		if last, err := council.ReadLive(root, id); err == nil && last.State != council.LiveMeeting {
			live = last
		} else {
			gone = true
		}
	}
	state := &MeetingState{State: live.State, Note: live.Note, Topic: live.Topic, Topics: live.Topics, Phase: live.Phase, Words: live.Words,
		StoppedNow: live.StoppedNow, Dropped: live.Dropped, Step: live.Step, Speaker: live.Speaker, Calls: live.Calls, Limit: live.Limit, Updated: live.Updated}
	if gone {
		state.State = meetingStopped
		state.Note = "the process that held the meeting is gone (it was stopped, or the computer was): go on with it"
	}
	if questions, err := council.Questions(root, id); err == nil {
		state.Questions = len(questions)
	}
	return state
}

// goingOn reports whether a plan's meeting is being held now.
func (s *Server) goingOn(root, id string) bool {
	meeting := s.meetingOf(root, id)
	return meeting != nil && meeting.State == council.LiveMeeting
}

// meetingAnywhere names the plan of the project whose meeting is being held,
// if one is: a project holds one meeting at a time, since every meeting
// writes the decision log and the documents.
func (s *Server) meetingAnywhere(root string) string {
	for _, id := range planIDs(root) {
		if s.goingOn(root, id) {
			return id
		}
	}
	return ""
}

// TicketView is a ticket of a work list, with the issue it became.
type TicketView struct {
	council.Ticket
	Issue int `json:"issue,omitempty"`
}

// PlanDetail is all there is to show of a plan.
type PlanDetail struct {
	ID      string        `json:"id"`
	Brief   string        `json:"brief"`
	Meeting *MeetingState `json:"meeting,omitempty"`
	// Record is what the meeting came to; nil for a plan held before
	// meetings wrote one.
	Record    *council.Record     `json:"record,omitempty"`
	Agenda    *council.Agenda     `json:"agenda,omitempty"`
	Questions []string            `json:"questions"`
	Words     []council.OwnerWord `json:"words"`
	// Milestones and Tickets are the work list as it stands, which the
	// person may have changed; ListProblem says why it would not be approved.
	Milestones  []council.Milestone `json:"milestones"`
	Tickets     []TicketView        `json:"tickets"`
	ListProblem string              `json:"list_problem,omitempty"`
	// Grounding is where the decisions that stand and the tickets come from,
	// as they stand now: which name no source, one that is not there, or one
	// that does not carry them. None for a plan held before sources were
	// asked for. It is shown, and keeps no approval from starting.
	Grounding *council.Grounding `json:"grounding,omitempty"`
	// Approval is where the approval started from the page is.
	Approval *council.ApprovalRecord `json:"approval,omitempty"`
	// Log is the end of what the meeting's process printed, when it is not
	// meeting: why it stopped, when it says so nowhere else.
	Log []string `json:"log,omitempty"`
}

// planIn reports whether a project has a plan: its brief is written, or the
// page just started its meeting, which writes the brief when it starts.
func planIn(root, id string) bool {
	if !council.IsPlanName(id) {
		return false
	}
	if _, err := os.Stat(startedBrief(root, id)); err == nil {
		return true
	}
	_, err := os.Stat(filepath.Join(root, filepath.FromSlash(council.PlansDir), id, "brief.md"))
	return err == nil
}

// plan wraps a handler of one plan of a project: the plan must be there.
func (s *Server) plan(handle func(w http.ResponseWriter, r *http.Request, root, id string)) http.HandlerFunc {
	return s.project(func(w http.ResponseWriter, r *http.Request, root string) {
		id := r.PathValue("plan")
		if !planIn(root, id) {
			writeError(w, http.StatusNotFound, "the project has no plan "+strconv.Quote(id))
			return
		}
		handle(w, r, root, id)
	})
}

// startedBrief is the brief a meeting started from the page is given.
func startedBrief(root, id string) string {
	return filepath.Join(council.StateDir(root, id), "brief-from-workbench.md")
}

func meetingLog(root, id string) string {
	return filepath.Join(council.StateDir(root, id), "meeting.log")
}

// tail returns the last lines of a file, at most n.
func tail(file string, n int) []string {
	f, err := os.Open(file)
	if err != nil {
		return nil
	}
	defer f.Close()
	var lines []string
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
		if len(lines) > n {
			lines = lines[1:]
		}
	}
	return lines
}

func (s *Server) handlePlan(w http.ResponseWriter, r *http.Request, root, id string) {
	detail := PlanDetail{ID: id, Brief: briefOf(root, id), Questions: []string{}, Words: []council.OwnerWord{}, Milestones: []council.Milestone{}, Tickets: []TicketView{}}
	detail.Meeting = s.meetingOf(root, id)
	if record, err := council.ReadRecord(root, id); err == nil {
		detail.Record = record
	}
	if agenda, err := council.LoadAgenda(root, id); err == nil {
		detail.Agenda = agenda
	}
	if questions, err := council.Questions(root, id); err == nil {
		detail.Questions = questions
	}
	if words, err := council.Words(root, id); err == nil {
		detail.Words = words
	}
	if list, err := council.LoadWorkList(root, id); err == nil {
		detail.Milestones = append(detail.Milestones, list.Milestones...)
		for _, ticket := range list.Tickets {
			detail.Tickets = append(detail.Tickets, TicketView{Ticket: ticket, Issue: ticket.Issue})
		}
		if repos, err := council.ProjectRepos(root); err == nil && len(list.Tickets) > 0 {
			if err := council.CheckWorkList(root, id, repos); err != nil {
				detail.ListProblem = err.Error()
			}
		}
	}
	if grounding, err := council.GroundingOf(root, id); err == nil {
		detail.Grounding = grounding
	}
	if detail.Meeting == nil || detail.Meeting.State != council.LiveMeeting {
		detail.Log = tail(meetingLog(root, id), 30)
	}
	detail.Approval = s.approvalOf(root, id)
	if detail.Approval != nil && detail.Approval.State == council.ApprovalWorking {
		// The work list is written as the issues are created; it is not
		// changed from the page meanwhile.
		detail.ListProblem = ""
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) handleTranscript(w http.ResponseWriter, r *http.Request, root, id string) {
	since, _ := strconv.Atoi(r.URL.Query().Get("since"))
	entries, err := council.ReadTranscript(root, id, since)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
}

// maxBrief is how long a brief from the page may be.
const maxBrief = 20000

// startMeeting starts `awkit plan` in a process of its own.
func (s *Server) startMeeting(root, id string, args []string) error {
	_, err := s.opts.Spawn(root, append(append([]string{"plan"}, args...), "--state-root", root), meetingLog(root, id))
	return err
}

func (s *Server) handleStartPlan(w http.ResponseWriter, r *http.Request, root string) {
	var body struct {
		Brief        string `json:"brief"`
		ReviewAgenda bool   `json:"review_agenda"`
		Ask          bool   `json:"ask"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	brief := strings.TrimSpace(body.Brief)
	switch {
	case brief == "":
		writeError(w, http.StatusBadRequest, "say what you want built: the brief is empty")
		return
	case len(brief) > maxBrief:
		writeError(w, http.StatusBadRequest, fmt.Sprintf("the brief is %d characters long; at most %d", len(brief), maxBrief))
		return
	}
	if other := s.meetingAnywhere(root); other != "" {
		writeError(w, http.StatusConflict, "the meeting of plan "+other+" is going on: a project holds one meeting at a time")
		return
	}
	id := council.NewName(root, brief, s.opts.Now())
	file := startedBrief(root, id)
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := os.WriteFile(file, []byte(brief+"\n"), 0o644); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	args := []string{"--name", id, "--brief-file", file}
	if body.ReviewAgenda {
		args = append(args, "--review-agenda")
	}
	if body.Ask {
		args = append(args, "--ask-in-workbench")
	}
	if err := s.startMeeting(root, id, args); err != nil {
		writeError(w, http.StatusInternalServerError, "the meeting cannot be started: "+err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"id": id})
}

func (s *Server) handleSay(w http.ResponseWriter, r *http.Request, root, id string) {
	var body struct {
		Text     string `json:"text"`
		Question string `json:"question"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	word, err := council.Say(root, id, body.Text, body.Question, s.opts.Now())
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, word)
}

// handlePause stops a meeting: after the step it is at, or at once ("now"):
// the meeting cancels the calls under way and says it stopped. A meeting
// whose process does not stop in StopWait is ended, with every process it
// started; it has stopped then, and goes on from where it was.
func (s *Server) handlePause(w http.ResponseWriter, r *http.Request, root, id string) {
	var body struct {
		Now bool `json:"now"`
	}
	if r.ContentLength != 0 {
		if err := readJSON(r, &body); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	meeting := s.meetingOf(root, id)
	if meeting == nil || meeting.State != council.LiveMeeting {
		writeError(w, http.StatusConflict, "the meeting of plan "+id+" is not going on")
		return
	}
	if !body.Now {
		if err := council.Pause(root, id); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	live, err := council.ReadLive(root, id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := council.StopNow(root, id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	deadline := time.Now().Add(s.opts.StopWait)
	for time.Now().Before(deadline) {
		if !s.goingOn(root, id) {
			writeJSON(w, http.StatusOK, map[string]string{"stopped": "now"})
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-time.After(100 * time.Millisecond):
		}
	}
	if s.opts.Alive(live.PID, live.Started) {
		if err := s.opts.Kill(live.PID); err != nil {
			writeError(w, http.StatusInternalServerError, "the meeting did not stop, and its process could not be ended: "+err.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"stopped": "ended"})
}

// goOn starts the meeting of a plan again, where it stopped.
func (s *Server) goOn(w http.ResponseWriter, root, id string) {
	if s.goingOn(root, id) {
		writeError(w, http.StatusConflict, "the meeting of plan "+id+" is going on")
		return
	}
	if other := s.meetingAnywhere(root); other != "" {
		writeError(w, http.StatusConflict, "the meeting of plan "+other+" is going on: a project holds one meeting at a time")
		return
	}
	if meeting := s.meetingOf(root, id); meeting != nil && meeting.State == council.LiveAgenda {
		roster, _, err := council.PlanRoster(root, id)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if err := council.ReleaseAgenda(root, id, roster); err != nil {
			writeError(w, http.StatusBadRequest, "the agenda cannot be held: "+err.Error())
			return
		}
	}
	if err := s.startMeeting(root, id, []string{"--resume", id}); err != nil {
		writeError(w, http.StatusInternalServerError, "the meeting cannot be gone on with: "+err.Error())
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) handleContinue(w http.ResponseWriter, r *http.Request, root, id string) {
	if questions, err := council.Questions(root, id); err == nil && len(questions) > 0 {
		writeError(w, http.StatusConflict, "the meeting waits for the answers to its questions")
		return
	}
	s.goOn(w, root, id)
}

func (s *Server) handleAnswers(w http.ResponseWriter, r *http.Request, root, id string) {
	var body struct {
		Answers []council.OwnerAnswer `json:"answers"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := council.AnswerQuestions(root, id, body.Answers); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.goOn(w, root, id)
}

func (s *Server) handleAgenda(w http.ResponseWriter, r *http.Request, root, id string) {
	var body struct {
		Questions []string        `json:"questions"`
		Topics    []council.Topic `json:"topics"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if s.goingOn(root, id) {
		writeError(w, http.StatusConflict, "the meeting of plan "+id+" is going on: pause it before changing its agenda")
		return
	}
	roster, _, err := council.PlanRoster(root, id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	agenda := &council.Agenda{Plan: id, Questions: body.Questions, Topics: body.Topics}
	// A topic that was taken up stays as it was: going on replays what was
	// said to it, and its documents are written.
	if record, err := council.ReadRecord(root, id); err == nil {
		for _, topic := range record.Topics {
			if !topic.Started {
				continue
			}
			at := topic.Number - 1
			if at >= len(agenda.Topics) || !reflect.DeepEqual(normalTopic(agenda.Topics[at]), normalTopic(topic.Topic)) {
				writeError(w, http.StatusBadRequest, fmt.Sprintf("topic %d (%s) was taken up already: it stays as it was, in its place", topic.Number, topic.Topic.Title))
				return
			}
		}
	}
	if err := council.CheckAgenda(root, agenda, roster); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := council.SaveAgenda(root, agenda); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, agenda)
}

// normalTopic is a topic as it compares: no list is nil.
func normalTopic(topic council.Topic) council.Topic {
	for _, list := range []*[]string{&topic.Speakers, &topic.Reads, &topic.Writes} {
		if *list == nil {
			*list = []string{}
		}
	}
	return topic
}

func (s *Server) handleEditTicket(w http.ResponseWriter, r *http.Request, root, id string) {
	var text council.TicketText
	if err := readJSON(r, &text); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.changeList(w, root, id, func(repos []council.Repo) (*council.WorkList, error) {
		return council.EditTicket(root, id, r.PathValue("key"), text, repos)
	})
}

func (s *Server) handleDeleteTicket(w http.ResponseWriter, r *http.Request, root, id string) {
	s.changeList(w, root, id, func(repos []council.Repo) (*council.WorkList, error) {
		return council.DeleteTicket(root, id, r.PathValue("key"), repos)
	})
}

// changeList changes a plan's work list the way the person asked, while no
// meeting or approval writes it.
func (s *Server) changeList(w http.ResponseWriter, root, id string, change func([]council.Repo) (*council.WorkList, error)) {
	if s.goingOn(root, id) {
		writeError(w, http.StatusConflict, "the meeting of plan "+id+" is going on: its work list is not laid out yet")
		return
	}
	if approval := s.approvalOf(root, id); approval != nil && approval.State == council.ApprovalWorking {
		writeError(w, http.StatusConflict, "plan "+id+" is being approved: its work list is not changed meanwhile")
		return
	}
	repos, err := council.ProjectRepos(root)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	list, err := change(repos)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	tickets := []TicketView{}
	for _, ticket := range list.Tickets {
		tickets = append(tickets, TicketView{Ticket: ticket, Issue: ticket.Issue})
	}
	writeJSON(w, http.StatusOK, map[string]any{"tickets": tickets})
}

// approvalOf returns where the approval of a plan is; nil when it was not
// approved from the page. One that said it was working, and whose process is
// gone, is said to have stopped.
func (s *Server) approvalOf(root, id string) *council.ApprovalRecord {
	record, err := council.ReadApproval(root, id)
	if err != nil {
		return nil
	}
	if record.State == council.ApprovalWorking && !s.opts.Alive(record.PID, record.Started) {
		// As with a meeting: what the process wrote last is read once more.
		if last, err := council.ReadApproval(root, id); err == nil && last.State != council.ApprovalWorking {
			return last
		}
		record.State, record.Why = approvalStopped, "stopped"
		record.Error = "the process that approved the plan is gone (it was stopped, or the computer was): approve again to go on"
	}
	return record
}

// The state of an approval whose process is gone without saying it ended.
const approvalStopped = "stopped"

func approvalLog(root, id string) string {
	return filepath.Join(council.StateDir(root, id), "approval.log")
}

// handleApprove approves a plan's work list as `awkit plan approve
// --merge-docs` does, in a process of its own: the documents go to the
// integration branch through a pull request, whose checks may take a while,
// before the tickets are labelled for a run. The page follows the approval's
// record.
func (s *Server) handleApprove(w http.ResponseWriter, r *http.Request, root, id string) {
	if s.goingOn(root, id) {
		writeError(w, http.StatusConflict, "the meeting of plan "+id+" is going on: its work list is not laid out yet")
		return
	}
	if other := s.meetingAnywhere(root); other != "" {
		writeError(w, http.StatusConflict, "the meeting of plan "+other+" is going on: it writes the documents this approval would merge")
		return
	}
	if approval := s.approvalOf(root, id); approval != nil && approval.State == council.ApprovalWorking {
		writeError(w, http.StatusConflict, "plan "+id+" is being approved already")
		return
	}
	if report, err := status.Collect(root, status.Options{Now: s.opts.Now()}); err == nil && report.Run.State == "running" {
		writeError(w, http.StatusConflict, "a run is going in this project: approve once it has stopped")
		return
	}
	// A record from an approval before is not this one's: the page waits for
	// the new process to write its own.
	_ = os.Remove(filepath.Join(council.StateDir(root, id), council.ApprovalFile))
	if _, err := s.opts.Spawn(root, []string{"plan", "approve", id, "--merge-docs", "--state-root", root}, approvalLog(root, id)); err != nil {
		writeError(w, http.StatusInternalServerError, "the approval cannot be started: "+err.Error())
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// RoleView is a seat at the council's table, as the page shows it.
type RoleView struct {
	ID      string   `json:"id"`
	Title   string   `json:"title"`
	Stance  string   `json:"stance"`
	Owns    []string `json:"owns"`
	Decides bool     `json:"decides,omitempty"`
	Plans   bool     `json:"plans,omitempty"`
	// Provider is who answers for the role, by name: claude, agy, codex or
	// one of the configuration's providers.
	Provider string `json:"provider"`
	Model    string `json:"model,omitempty"`
	Effort   string `json:"effort,omitempty"`
}

// RosterView is who sits at the table, and how far a plan may go.
type RosterView struct {
	// Missing says the project has no roster yet: its first plan writes the
	// one that fits its repos.
	Missing bool       `json:"missing,omitempty"`
	Roles   []RoleView `json:"roles"`
	Topics  int        `json:"topics"`
	Calls   int        `json:"calls"`
}

func (s *Server) handleRoster(w http.ResponseWriter, r *http.Request, root string) {
	file := layout.Roster(root)
	if _, err := os.Stat(file); errors.Is(err, os.ErrNotExist) {
		writeJSON(w, http.StatusOK, RosterView{Missing: true, Roles: []RoleView{}})
		return
	}
	roster, err := council.LoadRoster(file)
	if err != nil {
		writeError(w, http.StatusConflict, fmt.Sprintf("%s cannot be read: %v", council.RosterPath, err))
		return
	}
	view := RosterView{Roles: []RoleView{}, Topics: roster.Limits.Topics, Calls: roster.Limits.Calls}
	for _, role := range roster.Roles {
		owns := role.Owns
		if owns == nil {
			owns = []string{}
		}
		view.Roles = append(view.Roles, RoleView{ID: role.ID, Title: role.Title, Stance: strings.TrimSpace(role.Stance), Owns: owns,
			Decides: role.Decides, Plans: role.Plans, Provider: role.Voice().Provider, Model: role.Voice().Model, Effort: role.Voice().Effort})
	}
	writeJSON(w, http.StatusOK, view)
}

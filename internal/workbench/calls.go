package workbench

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/silver2dream/ai-workflow-kit/internal/calls"
)

// The project's record of model calls (package calls), for the page "AI
// 呼叫" and the meeting page: what each call was for, what it used, how it
// ended, and what it was asked and answered.

// CallsView is the calls a query holds: the newest first, as many as asked,
// with what all of them used.
type CallsView struct {
	Calls []calls.Record `json:"calls"`
	// More counts the older calls the query holds that are left out.
	More   int         `json:"more"`
	Totals calls.Group `json:"totals"`
	// Choices are the values the filters can take, from every call.
	Choices CallChoices `json:"choices"`
}

// CallChoices are what the project's calls were for, by what a filter takes.
type CallChoices struct {
	Sources   []string `json:"sources"`
	Plans     []string `json:"plans"`
	Roles     []string `json:"roles"`
	Models    []string `json:"models"`
	Providers []string `json:"providers"`
	Issues    []int    `json:"issues"`
}

// StatsView is the calls a query holds added up by a key.
type StatsView struct {
	By     string        `json:"by"`
	Groups []calls.Group `json:"groups"`
	Totals calls.Group   `json:"totals"`
}

// CallView is one call, and what it was asked and answered: once, when both
// are kept in one file (a meeting's).
type CallView struct {
	Call   calls.Record `json:"call"`
	Prompt *BodyView    `json:"prompt,omitempty"`
	Answer *BodyView    `json:"answer,omitempty"`
	// Both is the file that holds the prompt and the answer together.
	Both *BodyView `json:"both,omitempty"`
}

// BodyView is the text of a file a call's prompt or answer is kept in.
type BodyView struct {
	Path string `json:"path"`
	Text string `json:"text"`
	// Cut says the text is the file's first maxBody bytes; Missing that the
	// file is not there (pruned, or the meeting's folder removed).
	Cut     bool `json:"cut,omitempty"`
	Missing bool `json:"missing,omitempty"`
}

// maxBody is how much of a prompt or an answer the page is given.
const maxBody = 512 << 10

// queryOf reads a query from the request's parameters.
func (s *Server) queryOf(r *http.Request) (calls.Query, error) {
	v := r.URL.Query()
	q := calls.Query{Source: v.Get("source"), Plan: v.Get("plan"), Role: v.Get("role"), Model: v.Get("model"), Provider: v.Get("provider"), Status: v.Get("status")}
	now := s.opts.Now()
	for _, at := range []struct {
		key  string
		into *calls.Query
		end  bool
	}{{"since", &q, false}, {"until", &q, true}} {
		text := strings.TrimSpace(v.Get(at.key))
		if text == "" {
			continue
		}
		t, err := calls.ParseWhen(text, now)
		if err != nil {
			return q, err
		}
		if at.end {
			at.into.Until = t
		} else {
			at.into.Since = t
		}
	}
	if issue := strings.TrimSpace(v.Get("issue")); issue != "" {
		n, err := strconv.Atoi(issue)
		if err != nil || n <= 0 {
			return q, errors.New("issue is a ticket's number")
		}
		q.Issue = n
	}
	return q, nil
}

func (s *Server) handleCalls(w http.ResponseWriter, r *http.Request, root string) {
	q, err := s.queryOf(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	limit := 200
	if text := r.URL.Query().Get("limit"); text != "" {
		if n, err := strconv.Atoi(text); err == nil && n > 0 && n <= 2000 {
			limit = n
		}
	}
	all, err := calls.Read(root, calls.Query{}, s.opts.Alive)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "the record of model calls cannot be read: "+err.Error())
		return
	}
	view := CallsView{Calls: []calls.Record{}, Choices: choicesOf(all)}
	var held []calls.Record
	for _, rec := range all {
		if q.Holds(rec) {
			held = append(held, rec)
		}
	}
	if totals := calls.Stats(held, ""); len(totals) == 1 {
		view.Totals = totals[0]
	}
	for i := len(held) - 1; i >= 0 && len(view.Calls) < limit; i-- {
		view.Calls = append(view.Calls, held[i])
	}
	view.More = len(held) - len(view.Calls)
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleCallStats(w http.ResponseWriter, r *http.Request, root string) {
	q, err := s.queryOf(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	by := r.URL.Query().Get("by")
	if by == "" {
		by = "role"
	}
	if !slices.Contains(calls.StatKeys, by) {
		writeError(w, http.StatusBadRequest, "calls are added up by "+strings.Join(calls.StatKeys, ", "))
		return
	}
	held, err := calls.Read(root, q, s.opts.Alive)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "the record of model calls cannot be read: "+err.Error())
		return
	}
	view := StatsView{By: by, Groups: calls.Stats(held, by)}
	if totals := calls.Stats(held, ""); len(totals) == 1 {
		view.Totals = totals[0]
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleCall(w http.ResponseWriter, r *http.Request, root string) {
	rec, err := calls.Find(root, r.PathValue("call"), s.opts.Alive)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	view := CallView{Call: rec}
	switch {
	case rec.Prompt != nil && rec.Answer != nil && rec.Prompt.Kept != "" && rec.Prompt.Kept == rec.Answer.Kept:
		view.Both = bodyOf(root, rec.Prompt.Kept)
	default:
		if rec.Prompt != nil && rec.Prompt.Kept != "" {
			view.Prompt = bodyOf(root, rec.Prompt.Kept)
		}
		if rec.Answer != nil && rec.Answer.Kept != "" {
			view.Answer = bodyOf(root, rec.Answer.Kept)
		}
	}
	writeJSON(w, http.StatusOK, view)
}

// bodyOf reads a file a call's prompt or answer is kept in: one in the
// project only, as the record names it.
func bodyOf(root, kept string) *BodyView {
	view := &BodyView{Path: filepath.ToSlash(kept)}
	file := kept
	if !filepath.IsAbs(file) {
		file = filepath.Join(root, filepath.FromSlash(kept))
	}
	rel, err := filepath.Rel(root, file)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		view.Missing = true
		return view
	}
	f, err := os.Open(file)
	if err != nil {
		view.Missing = true
		return view
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxBody+1))
	if err != nil {
		view.Missing = true
		return view
	}
	if len(data) > maxBody {
		data, view.Cut = data[:maxBody], true
	}
	view.Text = strings.ToValidUTF8(string(data), "�")
	return view
}

// choicesOf lists what the calls were for, each value once, sorted.
func choicesOf(all []calls.Record) CallChoices {
	sets := map[string]map[string]bool{}
	add := func(kind, value string) {
		if value == "" {
			return
		}
		if sets[kind] == nil {
			sets[kind] = map[string]bool{}
		}
		sets[kind][value] = true
	}
	issues := map[int]bool{}
	for _, r := range all {
		add("source", r.For.Source)
		add("plan", r.For.Plan)
		add("role", r.For.Role)
		add("model", calls.KeyOf(r, "model"))
		add("provider", r.Provider)
		if r.For.Issue != 0 {
			issues[r.For.Issue] = true
		}
	}
	sorted := func(kind string) []string {
		out := []string{}
		for v := range sets[kind] {
			out = append(out, v)
		}
		slices.Sort(out)
		return out
	}
	choices := CallChoices{Sources: sorted("source"), Plans: sorted("plan"), Roles: sorted("role"), Models: sorted("model"), Providers: sorted("provider"), Issues: []int{}}
	for n := range issues {
		choices.Issues = append(choices.Issues, n)
	}
	slices.Sort(choices.Issues)
	slices.Reverse(choices.Plans)
	return choices
}

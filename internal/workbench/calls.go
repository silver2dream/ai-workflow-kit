package workbench

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/calls"
	"github.com/silver2dream/ai-workflow-kit/internal/council"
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
	// Span is the time from the first of the calls to the end of the last,
	// and how many ran at once at most.
	Span *CallSpan `json:"span,omitempty"`
	// Findings are what the calls and their tools show could be done
	// better.
	Findings []calls.Finding `json:"findings"`
	// Now is the tool each call under way is using, by the call's id: the
	// last of its tools that began and has not ended.
	Now map[string]calls.Tool `json:"now,omitempty"`
	// Choices are the values the filters can take, from every call.
	Choices CallChoices `json:"choices"`
}

// CallSpan is the time a set of calls took from the start of the first to
// the end of the last (or now, for one that runs), and the most of them that
// ran at once. A call that was lost is in neither: when it ended is not
// known.
type CallSpan struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
	MS   int64     `json:"ms"`
	Most int       `json:"most"`
}

// spanOf is the span of calls; nil for none whose time is known.
func spanOf(records []calls.Record, now time.Time) *CallSpan {
	type edge struct {
		at    time.Time
		delta int
	}
	var edges []edge
	span := &CallSpan{}
	for _, r := range records {
		end := now
		switch {
		case r.Ended != nil:
			end = *r.Ended
		case r.Status == calls.Lost:
			continue
		}
		if span.From.IsZero() || r.At.Before(span.From) {
			span.From = r.At
		}
		if end.After(span.To) {
			span.To = end
		}
		edges = append(edges, edge{r.At, 1}, edge{end, -1})
	}
	// Ends before starts at the same moment: one call that follows
	// another is not two at once.
	sort.Slice(edges, func(i, j int) bool {
		if !edges[i].at.Equal(edges[j].at) {
			return edges[i].at.Before(edges[j].at)
		}
		return edges[i].delta < edges[j].delta
	})
	if len(edges) == 0 {
		return nil
	}
	running := 0
	for _, e := range edges {
		running += e.delta
		span.Most = max(span.Most, running)
	}
	span.Most = max(span.Most, 1)
	span.MS = span.To.Sub(span.From).Milliseconds()
	return span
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

// ToolStatsView is the tools of the calls a query holds, added up by a key:
// the tool, the file, the command.
type ToolStatsView struct {
	By     string            `json:"by"`
	Groups []calls.ToolGroup `json:"groups"`
}

// CallView is one call, its tools, and what it was asked and answered: once,
// when both are kept in one file (a meeting's).
type CallView struct {
	Call   calls.Record `json:"call"`
	Tools  []calls.Tool `json:"tools"`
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
	for _, id := range strings.Split(v.Get("ids"), ",") {
		if id = strings.TrimSpace(id); id != "" {
			q.IDs = append(q.IDs, id)
		}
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
	all, err := calls.Read(root, calls.Query{}, calls.Alive(s.opts.Alive))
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
	view.Span = spanOf(held, s.opts.Now())
	tools, err := calls.ToolsOf(root, held)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "the record of model calls cannot be read: "+err.Error())
		return
	}
	view.Findings = calls.Findings(held, tools, council.CallStep)
	if view.Findings == nil {
		view.Findings = []calls.Finding{}
	}
	view.Now = toolsNow(tools)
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
	if !slices.Contains(calls.StatKeys, by) && by != "kind" {
		writeError(w, http.StatusBadRequest, "calls are added up by "+strings.Join(append(slices.Clone(calls.StatKeys), "kind"), ", "))
		return
	}
	held, err := calls.Read(root, q, calls.Alive(s.opts.Alive))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "the record of model calls cannot be read: "+err.Error())
		return
	}
	view := StatsView{By: by}
	if by == "kind" {
		// The kind of a step is the council's to say (package council).
		view.Groups = calls.StatsBy(held, func(r calls.Record) string { return council.CallStep(r).Kind })
	} else {
		view.Groups = calls.Stats(held, by)
	}
	if totals := calls.Stats(held, ""); len(totals) == 1 {
		view.Totals = totals[0]
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleCall(w http.ResponseWriter, r *http.Request, root string) {
	rec, err := calls.Find(root, r.PathValue("call"), calls.Alive(s.opts.Alive))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	tools, err := calls.ToolsOf(root, []calls.Record{rec})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "the record of model calls cannot be read: "+err.Error())
		return
	}
	if tools == nil {
		tools = []calls.Tool{}
	}
	view := CallView{Call: rec, Tools: tools}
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

// toolsNow is the tool each call is using now: of its tools that run, the one
// that began last.
func toolsNow(tools []calls.Tool) map[string]calls.Tool {
	now := map[string]calls.Tool{}
	for _, t := range tools {
		if t.Status != calls.ToolRunning {
			continue
		}
		if had, ok := now[t.Call]; !ok || t.At.After(had.At) {
			now[t.Call] = t
		}
	}
	if len(now) == 0 {
		return nil
	}
	return now
}

// handleCallTools adds the tools of the calls a query holds up by the tool,
// the file or the command.
func (s *Server) handleCallTools(w http.ResponseWriter, r *http.Request, root string) {
	q, err := s.queryOf(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	by := r.URL.Query().Get("by")
	if by == "" {
		by = "tool"
	}
	if !slices.Contains(calls.ToolKeys, by) {
		writeError(w, http.StatusBadRequest, "tools are added up by "+strings.Join(calls.ToolKeys, ", "))
		return
	}
	held, err := calls.Read(root, q, calls.Alive(s.opts.Alive))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "the record of model calls cannot be read: "+err.Error())
		return
	}
	tools, err := calls.ToolsOf(root, held)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "the record of model calls cannot be read: "+err.Error())
		return
	}
	groups := calls.ToolStats(tools, by)
	if groups == nil {
		groups = []calls.ToolGroup{}
	}
	writeJSON(w, http.StatusOK, ToolStatsView{By: by, Groups: groups})
}

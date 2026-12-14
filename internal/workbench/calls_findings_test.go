package workbench

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/calls"
)

// The page is told what the calls show could be done better, how long they
// took from the first to the end of the last and how many ran at once, and
// may ask for some calls by their ids, and for the calls added up by the kind
// of their step.
func TestCalls_FindingsSpanAndKinds(t *testing.T) {
	s, root, base := added(t, nil)
	recordCalls(t, root)

	view := decode[CallsView](t, do(t, s, http.MethodGet, base+"/calls?plan=p1", ""))
	if view.Span == nil || view.Span.Most < 1 || view.Span.MS < 0 || view.Span.From.After(view.Span.To) {
		t.Errorf("span = %+v", view.Span)
	}
	// The failed review is of no use: it is found, with why.
	all := decode[CallsView](t, do(t, s, http.MethodGet, base+"/calls", ""))
	var wasted *calls.Finding
	for i, f := range all.Findings {
		if f.Kind == calls.FindingWasted {
			wasted = &all.Findings[i]
		}
	}
	if wasted == nil || wasted.Key != calls.StatusError || len(wasted.Calls) != 1 || !strings.Contains(wasted.Why[0], "usage limit") {
		t.Errorf("findings = %+v", all.Findings)
	}
	// Two calls by their ids.
	ids := all.Calls[0].ID + "," + all.Calls[2].ID
	if v := decode[CallsView](t, do(t, s, http.MethodGet, base+"/calls?ids="+ids, "")); len(v.Calls) != 2 || v.Totals.Calls != 2 {
		t.Errorf("by ids: %d", len(v.Calls))
	}
	// By the kind of the step: the meeting's documents and review, the
	// engine's reviewer.
	stats := decode[StatsView](t, do(t, s, http.MethodGet, base+"/calls/stats?by=kind", ""))
	keys := map[string]int{}
	for _, g := range stats.Groups {
		keys[g.Key] = g.Calls
	}
	if keys["documents"] != 1 || keys["review"] != 1 || keys["reviewer"] != 1 || stats.Totals.Calls != 3 {
		t.Errorf("by kind: %+v", keys)
	}
}

// How long calls took from the first to the end of the last, and the most of
// them that ran at once: one that ends as another begins is not two at once;
// one that runs counts to now; one lost counts nowhere, since when it ended
// is not known.
func TestSpanOf(t *testing.T) {
	at := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	ended := func(id string, from, to time.Duration) calls.Record {
		end := at.Add(to)
		return calls.Record{ID: id, Kind: calls.KindCall, At: at.Add(from), Ended: &end, Status: calls.StatusOK}
	}
	now := at.Add(time.Hour)
	running := calls.Record{ID: "r", Kind: calls.KindStart, At: at.Add(50 * time.Minute), Status: calls.Running}
	lost := calls.Record{ID: "l", Kind: calls.KindStart, At: at.Add(5 * time.Minute), Status: calls.Lost}
	// Three reread at once (0–20, 2–18, 5–21), one after (21–30), one that
	// runs (50–now), one lost (at 5).
	span := spanOf([]calls.Record{ended("a", 0, 20*time.Minute), ended("b", 2*time.Minute, 18*time.Minute), ended("c", 5*time.Minute, 21*time.Minute), ended("d", 21*time.Minute, 30*time.Minute), running, lost}, now)
	if span.Most != 3 || !span.From.Equal(at) || !span.To.Equal(now) || span.MS != time.Hour.Milliseconds() {
		t.Errorf("span = %+v", span)
	}
	if spanOf(nil, now) != nil || spanOf([]calls.Record{lost}, now) != nil {
		t.Error("the span of no call whose time is known")
	}
	one := spanOf([]calls.Record{ended("a", 0, time.Minute), ended("b", time.Minute, 2*time.Minute)}, now)
	if one.Most != 1 {
		t.Errorf("one after another: %d at once", one.Most)
	}
}

package council

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func init() {
	promptStep = append(promptStep, struct{ marker, step string }{"You check where the decisions and the tickets of a plan come from", "sources"})
}

func TestCleanSources(t *testing.T) {
	for _, c := range []struct {
		in   []string
		want []string
	}{
		{nil, nil},
		{[]string{}, nil},
		{[]string{"B1", "Q2", "W3", "D7", "A4"}, []string{"B1", "Q2", "W3", "D7", "A4"}},
		// Written loosely: lower case, spaces, a number sign, quotes around it.
		{[]string{" d7 ", "b 3", "`A2`", "\"q1\"", "D#12", "'w1'"}, []string{"D7", "B3", "A2", "Q1", "D12", "W1"}},
		// The brief by a word, not by its letter.
		{[]string{"brief line 3", "the brief, line 2", "Brief 1", "brief #4"}, []string{"B3", "B2", "B1", "B4"}},
		// Nothing twice, the order kept, nothing of nothing.
		{[]string{"D7", "B1", "d7", "", "  ", "B1"}, []string{"D7", "B1"}},
		// A path stays a path, written with forward slashes from the root.
		{[]string{"docs/tech/architecture.md", `docs\qa\risks.md`, "./docs/README.md"}, []string{"docs/tech/architecture.md", "docs/qa/risks.md", "docs/README.md"}},
		// What is no name stays as it was written, to be shown as not there.
		{[]string{"the owner said so", "D0", "B", "D7a", "X3"}, []string{"the owner said so", "D0", "B", "D7a", "X3"}},
		// Nor is it made to look like one: a number that starts with a nought, a letter that names nothing.
		{[]string{"b0", "d01", "x3", "q 0"}, []string{"b0", "d01", "x3", "q 0"}},
	} {
		if got := cleanSources(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("cleanSources(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestBriefLines(t *testing.T) {
	got := BriefLines("  Add a health endpoint.  \r\n\r\n- It answers within a second.\n\t\n最後一行\n")
	if want := []string{"Add a health endpoint.", "- It answers within a second.", "最後一行"}; !reflect.DeepEqual(got, want) {
		t.Errorf("BriefLines = %q, want %q", got, want)
	}
	if got := BriefLines(" \n\n"); len(got) != 0 {
		t.Errorf("the lines of an empty brief: %q", got)
	}
}

func TestLoggedDecisions(t *testing.T) {
	log := decisionsHeader + "\n## 2026-11-14, plan a\n\n- **D1 scope**: Build the endpoint only.\r\n  - Why: It is small.\n- **D2**: No title.\n- **A1** Who calls it?\n  - Assumed: A probe.\n- **D12 two words**: With **bold** in it: and a colon.\n"
	got := loggedDecisions(log)
	want := map[string]recorded{
		"D1":  {title: "scope", decision: "Build the endpoint only."},
		"D2":  {decision: "No title."},
		"D12": {title: "two words", decision: "With **bold** in it: and a colon."},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("loggedDecisions = %+v, want %+v", got, want)
	}
	// The assumptions of the log: what each asks, or what it assumes where it asks nothing.
	assumed := loggedAssumptions(log + "- **A2** It is public.\r\n  - If that is wrong: It needs a token.\n- **A10**  Two  words \n")
	if want := map[string]string{"A1": "Who calls it?", "A2": "It is public.", "A10": "Two  words"}; !reflect.DeepEqual(assumed, want) {
		t.Errorf("loggedAssumptions = %q, want %q", assumed, want)
	}
}

// testGrounds is what the sources of the tests below can name.
func testGrounds() grounds {
	return grounds{
		brief:   []string{"Add a health endpoint.", "It answers within a second."},
		answers: []OwnerAnswer{{Question: "Who calls it?", Answer: "A probe,\nevery ten seconds."}, {Question: "Does a person read it?"}},
		words:   []OwnerWord{{ID: "W1", Text: "It has to work\non a phone."}},
		decisions: []DecisionState{
			{Decision: Decision{ID: "D3", Title: "scope", Decision: "Build the endpoint only.", Sources: []string{"B1"}}},
			{Decision: Decision{ID: "D4", Decision: "One Go handler.", Sources: []string{"D3"}}, ReplacedBy: "D6"},
			{Decision: Decision{ID: "D5", Title: "cache", Decision: "Cache the answer."}, Withdrawn: "Nobody asked for it."},
			{Decision: Decision{ID: "D6", Title: "stack", Decision: "Two Go handlers.", Sources: []string{"W1", "D3"}}},
		},
		// The log holds this plan's decisions too, as they were when they were made.
		logged: map[string]recorded{"D1": {title: "an earlier plan's", decision: "Go, not Rust."}, "D3": {title: "scope, as the log has it", decision: "Build the endpoint only."},
			"D4": {title: "stack, before it was replaced", decision: "One Go handler."}},
		assumptions: []AssumptionState{
			{Assumption: Assumption{ID: "A1", Question: "Does a person read it?", Assumption: "Nobody does."}},
			{Assumption: Assumption{ID: "A2", Assumption: "It is public."}, Answer: "No."},
		},
		// On record: this plan's two, and one of an earlier plan.
		assumed: map[string]string{"A1": "Does a person read it?", "A2": "It is public.", "A7": "Who  pays for it?"},
		read: func(doc string) string {
			if doc == "docs/tech/architecture.md" {
				return testArchitecture
			}
			return ""
		},
	}
}

const testArchitecture = "# Architecture\n\nOne Go module, one handler.\n"

// Each kind of source is there or is not, and says what it says.
func TestGrounds_Resolve(t *testing.T) {
	g := testGrounds()
	for _, c := range []struct {
		name string
		want Source
	}{
		{"B1", Source{Kind: SourceBrief, There: true, Says: "Add a health endpoint."}},
		{"B2", Source{Kind: SourceBrief, There: true, Says: "It answers within a second."}},
		{"B3", Source{Kind: SourceBrief}},
		{"Q1", Source{Kind: SourceAnswer, There: true, Says: "Who calls it? → A probe, every ten seconds."}},
		// A question the owner left open is no answer.
		{"Q2", Source{Kind: SourceAnswer}},
		{"Q3", Source{Kind: SourceAnswer}},
		{"W1", Source{Kind: SourceWord, There: true, Says: "It has to work on a phone."}},
		{"W2", Source{Kind: SourceWord}},
		{"D3", Source{Kind: SourceDecision, There: true, Says: "scope"}},
		// A decision with no title says what it decides.
		{"D4", Source{Kind: SourceDecision, There: true, ReplacedBy: "D6", Says: "One Go handler."}},
		{"D5", Source{Kind: SourceDecision, There: true, Withdrawn: "Nobody asked for it.", Says: "cache"}},
		// One of an earlier plan, known from the log alone.
		{"D1", Source{Kind: SourceDecision, There: true, Says: "an earlier plan's"}},
		{"D99", Source{Kind: SourceDecision}},
		{"A1", Source{Kind: SourceAssumption, There: true, Open: true, Says: "Nobody does."}},
		{"A2", Source{Kind: SourceAssumption, There: true, Says: "It is public."}},
		{"A3", Source{Kind: SourceAssumption}},
		// One of an earlier plan, known from the log alone: an assumption
		// still, for all this plan knows.
		{"A7", Source{Kind: SourceAssumption, There: true, Open: true, Says: "Who pays for it?"}},
		{"docs/tech/architecture.md", Source{Kind: SourceDocument, There: true}},
		{"docs/tech/none.md", Source{Kind: SourceDocument}},
		// Neither a name nor a document of the project.
		{"the owner said so", Source{Kind: SourceUnknown}},
		{"../outside.md", Source{Kind: SourceUnknown}},
		{".claude/settings.json", Source{Kind: SourceUnknown}},
		{"backend/main.go", Source{Kind: SourceUnknown}},
	} {
		c.want.Name = c.name
		if got := g.resolve(c.name); got != c.want {
			t.Errorf("resolve(%s) = %+v, want %+v", c.name, got, c.want)
		}
	}
	// A name with nothing behind it names nothing, whatever its number.
	for _, name := range []string{"B0", "Q0", "W0", "D0", "A0"} {
		if got := g.resolve(name); got.There || got.Kind != SourceUnknown {
			t.Errorf("resolve(%s) = %+v", name, got)
		}
	}
	// The last question the owner was asked, answered.
	g.answers = append(g.answers, OwnerAnswer{Question: "Is it public?", Answer: "No."})
	if got := g.resolve("Q3"); !got.There || got.Says != "Is it public? → No." {
		t.Errorf("the last answer: %+v", got)
	}
	// A document that is there and says nothing is no source, and with
	// nothing to read documents with, none is there.
	g.read = func(string) string { return " \n" }
	if got := g.resolve("docs/tech/architecture.md"); got.There || got.Kind != SourceDocument {
		t.Errorf("an empty document: %+v", got)
	}
	g.read = nil
	if got := g.resolve("docs/tech/architecture.md"); got.There || got.Kind != SourceDocument {
		t.Errorf("a document with nobody to ask: %+v", got)
	}
}

// readOnce reads a document once, whatever becomes of it meanwhile.
func TestReadOnce(t *testing.T) {
	reads := map[string]int{}
	read := readOnce(func(doc string) string {
		reads[doc]++
		return fmt.Sprintf("%s, read %d", doc, reads[doc])
	})
	if a, b, c := read("a.md"), read("a.md"), read("b.md"); a != "a.md, read 1" || b != a || c != "b.md, read 1" || reads["a.md"] != 1 {
		t.Errorf("readOnce: %q, %q, %q (%v)", a, b, c, reads)
	}
	// One that is not there is asked for once too.
	none := 0
	read = readOnce(func(string) string { none++; return "" })
	if read("x.md") != "" || read("x.md") != "" || none != 1 {
		t.Errorf("a document that is not there was read %d times", none)
	}
}

// The documents the reader is shown: each whole, in the order the items name
// them, an item with all of its documents or with none.
func TestGrounds_DocumentsToShow(t *testing.T) {
	sizes := map[string]int{"docs/a.md": 40000, "docs/b.md": 40000, "docs/c.md": 40000, "docs/long.md": maxEditable + 1, "docs/whole.md": maxEditable, "docs/d.md": 100, "docs/e.md": 1}
	g := grounds{brief: []string{"A line."}, read: func(doc string) string { return strings.Repeat("x", sizes[doc]) }}
	item := func(name string, sources ...string) Grounded { return g.of(name, name, sources) }
	shown := func(items ...Grounded) (string, map[string]string) {
		order, sums := g.documentsToShow(items)
		if len(order) != len(sums) {
			t.Errorf("%d documents in order, %d with a sum", len(order), len(sums))
		}
		for _, doc := range order {
			if sums[doc] != sumOf(g.document(doc)) {
				t.Errorf("the sum of %s is not the sum of what it says", doc)
			}
		}
		return strings.Join(order, " "), sums
	}

	// In the order they are named, each once; what is no document is none.
	if got, _ := shown(item("t1", "docs/d.md", "B1"), item("t2", "docs/b.md", "docs/d.md"), item("t3", "B1")); got != "docs/d.md docs/b.md" {
		t.Errorf("the documents of three items: %s", got)
	}
	// One as long as the council may change a document is shown; a longer one
	// is not, and neither is what the item names beside it.
	if got, sums := shown(item("t1", "docs/whole.md"), item("t2", "docs/d.md", "docs/long.md"), item("t3", "docs/long.md")); got != "docs/whole.md" {
		t.Errorf("a document that is too long: %s", got)
	} else if item("t1", "docs/whole.md").readable(sums) != true || item("t2", "docs/d.md", "docs/long.md").readable(sums) || item("t3", "docs/long.md").readable(sums) {
		t.Error("which items are read with a document that is too long")
	}
	// What no longer fits in one question is left out with its item. a, b and
	// c are 40000 bytes each, and a question carries 120000: a, then c and b
	// together, fill the room exactly, and nothing more goes in.
	if maxReading != 120000 {
		t.Fatalf("the sizes of this test are for documents of 40000 bytes in a question that carries 120000, not %d", maxReading)
	}
	got, sums := shown(item("t1", "docs/a.md"), item("t2", "docs/c.md", "docs/b.md"), item("t3", "docs/c.md"), item("t4", "docs/b.md", "docs/d.md"), item("t5", "docs/d.md"))
	if got != "docs/a.md docs/c.md docs/b.md" {
		t.Errorf("documents that fill the room: %s", got)
	}
	if !item("t2", "docs/c.md", "docs/b.md").readable(sums) || !item("t3", "docs/c.md").readable(sums) || item("t4", "docs/b.md", "docs/d.md").readable(sums) || item("t5", "docs/d.md").readable(sums) {
		t.Error("with the room full: which items are read")
	}
	// One byte more than the room: the item is left with all it names, and
	// the room is kept for the items after it. t2 would need 80001 of the
	// 80000 left; t3 takes b; t4 would need 40001 of the 40000 left; t5 fits.
	got, sums = shown(item("t1", "docs/a.md"), item("t2", "docs/c.md", "docs/b.md", "docs/e.md"), item("t3", "docs/b.md"), item("t4", "docs/c.md", "docs/e.md"), item("t5", "docs/e.md"))
	if got != "docs/a.md docs/b.md docs/e.md" {
		t.Errorf("items whose documents do not fit: %s", got)
	}
	if item("t2", "docs/c.md", "docs/b.md", "docs/e.md").readable(sums) || item("t4", "docs/c.md", "docs/e.md").readable(sums) || !item("t5", "docs/e.md").readable(sums) {
		t.Error("with items left out: which items are read")
	}
	// A document of an item the reader is not asked about is not shown: one
	// that names nothing that stands, or a document that is not there.
	sizes["docs/gone.md"] = 0
	if got, _ = shown(item("t1", "docs/a.md", "B9"), item("t2", "docs/gone.md", "docs/b.md"), item("t3")); got != "" {
		t.Errorf("the documents of items that are not read: %s", got)
	}
}

// What an item's sources make of it, before and with the reader's word.
func TestGrounds_States(t *testing.T) {
	g := testGrounds()
	for _, c := range []struct {
		sources []string
		state   string
		why     string
	}{
		{nil, GroundedNone, "names no source: it is the table's own"},
		{[]string{" ", ""}, GroundedNone, "names no source: it is the table's own"},
		{[]string{"B1"}, GroundedOK, ""},
		{[]string{"b1", "Q1", "W1", "D3", "A2", "docs/tech/architecture.md"}, GroundedOK, ""},
		// One that is not there among ones that are.
		{[]string{"B1", "D99"}, GroundedMissing, "names what it cannot rest on: D99 is not there"},
		{[]string{"B9", "Q2", "nothing at all"}, GroundedMissing, "names what it cannot rest on: B9 is not there; Q2 is not there; nothing at all is not there"},
		// A decision that no longer stands carries nothing.
		{[]string{"D4"}, GroundedMissing, "names what it cannot rest on: D4 was replaced by D6"},
		{[]string{"D5", "B1"}, GroundedMissing, "names what it cannot rest on: D5 was withdrawn"},
		// Only what is assumed until the owner answers.
		{[]string{"A1"}, GroundedAssumed, "rests only on what is assumed until the owner answers (A1)"},
		// An assumption the owner answered is the owner's word; one among other sources is a source.
		{[]string{"A2"}, GroundedOK, ""},
		{[]string{"A1", "B1"}, GroundedOK, ""},
		// An assumption that is not there is what is wrong, not that it is one.
		{[]string{"A1", "A3"}, GroundedMissing, "names what it cannot rest on: A3 is not there"},
	} {
		got := g.of("t1", "a  ticket", c.sources)
		if got.State != c.state || got.Why() != c.why || got.Marked() != (c.state != GroundedOK) || got.Item != "t1" || got.Title != "a ticket" || got.Sources == nil {
			t.Errorf("of(%q) is %s (%q), want %s (%q): %+v", c.sources, got.State, got.Why(), c.state, c.why, got)
		}
	}

	// The reader's word: on what it read as it stands, and nothing else.
	ticket := Ticket{Key: "t1", Title: "[feat] serve it", Summary: "GET /healthz.", Scope: []string{"handler"}, Acceptance: []string{"it answers 200"}, Sources: []string{"D3"}}
	other := Ticket{Key: "t2", Title: "[chore] the module", Summary: "go.mod.", Sources: []string{"D3", "docs/tech/architecture.md"}}
	none := Ticket{Key: "t3", Title: "[feat] a cache", Summary: "Cache it."}
	guess := Ticket{Key: "t4", Title: "[feat] a page", Summary: "Show it.", Sources: []string{"A1"}}
	tickets := []Ticket{ticket, other, none, guess}
	read := func(check *SourceCheck) map[string]Grounded {
		out := map[string]Grounded{}
		grounding := g.ground(tickets, check)
		for _, item := range append(grounding.Decisions, grounding.Tickets...) {
			out[item.Item] = item
		}
		if check != nil && (grounding.Read != check.Read || grounding.Note != check.Note) {
			t.Errorf("the grounding says read %v (%s), the check %v (%s)", grounding.Read, grounding.Note, check.Read, check.Note)
		}
		return out
	}
	sum := sumOf(ticketShown(ticket))
	if len(sum) != 16 || sum == sumOf(ticketShown(other)) || sum != sumOf(ticketShown(ticket)) {
		t.Fatalf("the sum of a ticket: %q", sum)
	}

	// Nobody read: what is there is all that is known.
	got := read(nil)
	if got["t1"].State != GroundedOK || got["t1"].Unread != UnreadReader || got["t2"].Unread != UnreadReader || got["t3"].State != GroundedNone || got["t3"].Unread != "" ||
		got["t4"].State != GroundedAssumed || got["t4"].Unread != UnreadReader {
		t.Errorf("with no reader: %+v", got)
	}
	// The decisions that stand are the ones that are grounded: D3 and D6.
	if _, replaced := got["D4"]; replaced || got["D3"].State != GroundedOK || got["D6"].State != GroundedOK || len(got) != 6 {
		t.Errorf("the decisions that are grounded: %+v", got)
	}
	got = read(&SourceCheck{Note: "claude failed"})
	if got["t1"].Unread != UnreadReader || got["t1"].State != GroundedOK || got["t2"].Unread != UnreadReader {
		t.Errorf("a reader that did not read: %+v, %+v", got["t1"], got["t2"])
	}

	// Read, and carried.
	check := &SourceCheck{Read: true, Tickets: map[string]SourceReading{"t1": {Sum: sum}, "t4": {Sum: sumOf(ticketShown(guess))}},
		Decisions: map[string]SourceReading{"D3": {Sum: sumOf(decisionShown(g.decisions[0].Decision))}, "D6": {Sum: sumOf(decisionShown(g.decisions[3].Decision)), Point: "nobody asked for\n two handlers"}}}
	got = read(check)
	if got["t1"].State != GroundedOK || got["t1"].Unread != "" || got["t1"].Point != "" {
		t.Errorf("read and carried: %+v", got["t1"])
	}
	// What only an assumption carries stays said, though the reader had no point.
	if got["t4"].State != GroundedAssumed || got["t4"].Unread != "" {
		t.Errorf("read, and resting on an assumption: %+v", got["t4"])
	}
	if got["D3"].State != GroundedOK || got["D3"].Unread != "" {
		t.Errorf("a decision read and carried: %+v", got["D3"])
	}
	if d6 := got["D6"]; d6.State != GroundedUnsupported || d6.Point != "nobody asked for two handlers" || d6.Why() != "is not carried by what it names (W1, D3): nobody asked for two handlers" {
		t.Errorf("a decision the reader found not carried: %+v (%s)", d6, d6.Why())
	}
	// A document the reader was not shown: whatever it said of the item that
	// names it is not used.
	check.Tickets["t2"] = SourceReading{Sum: sumOf(ticketShown(other)), Point: "not carried"}
	if got = read(check); got["t2"].State != GroundedOK || got["t2"].Unread != UnreadDocument || got["t2"].Point != "" {
		t.Errorf("an item that names a document the reader was not shown: %+v", got["t2"])
	}
	check.Documents = map[string]string{"docs/other.md": sumOf(testArchitecture)}
	if got = read(check); got["t2"].Unread != UnreadDocument {
		t.Errorf("an item that names another document than the one shown: %+v", got["t2"])
	}
	// The document was shown, and says what it said: the reader's word is
	// the item's.
	check.Documents = map[string]string{"docs/tech/architecture.md": sumOf(testArchitecture)}
	if got = read(check); got["t2"].State != GroundedUnsupported || got["t2"].Point != "not carried" || got["t2"].Unread != "" {
		t.Errorf("an item that names a document the reader was shown: %+v", got["t2"])
	}
	// The document says something else now: the item was not read as it stands.
	check.Documents["docs/tech/architecture.md"] = sumOf(testArchitecture + "And a cache.\n")
	if got = read(check); got["t2"].State != GroundedOK || got["t2"].Unread != UnreadChanged || got["t2"].Point != "" {
		t.Errorf("an item whose document changed after it was read: %+v", got["t2"])
	}
	// Shown, and the item is not one the reader was asked about.
	check.Documents["docs/tech/architecture.md"] = sumOf(testArchitecture)
	delete(check.Tickets, "t2")
	if got = read(check); got["t2"].Unread != UnreadChanged {
		t.Errorf("an item the reader was not asked about, whose document was shown: %+v", got["t2"])
	}
	// The names of what was not read, by why.
	if grounding := g.ground(tickets, check); !reflect.DeepEqual(grounding.Unread(UnreadChanged), []string{"t2"}) || grounding.Unread(UnreadDocument) != nil || grounding.Unread(UnreadReader) != nil {
		t.Errorf("the items that are not read: changed %v, document %v", grounding.Unread(UnreadChanged), grounding.Unread(UnreadDocument))
	}
	if (*Grounding)(nil).Unread(UnreadChanged) != nil {
		t.Error("the grounding of a plan that has none names something unread")
	}
	check.Documents = nil
	// What names no source is not the reader's to change.
	check.Tickets["t3"] = SourceReading{Sum: sumOf(ticketShown(none)), Point: "not carried"}
	if got = read(check); got["t3"].State != GroundedNone || got["t3"].Unread != "" {
		t.Errorf("an item with no source: %+v", got["t3"])
	}

	// Not carried, by the reader's word.
	check.Tickets["t1"] = SourceReading{Sum: sum, Point: "the decision asks for no cache"}
	if got = read(check); got["t1"].State != GroundedUnsupported || got["t1"].Point != "the decision asks for no cache" || got["t1"].Unread != "" {
		t.Errorf("read and not carried: %+v", got["t1"])
	}
	// The ticket is changed after it was read: what the reader said of it is
	// not said of what it is now.
	for name, change := range map[string]func(*Ticket){
		"its summary":    func(t *Ticket) { t.Summary = "GET /healthz, cached." },
		"its title":      func(t *Ticket) { t.Title = "[feat] serve and cache it" },
		"its scope":      func(t *Ticket) { t.Scope = append(t.Scope, "a cache") },
		"its acceptance": func(t *Ticket) { t.Acceptance = []string{"it answers 200 from the cache"} },
		"its sources":    func(t *Ticket) { t.Sources = []string{"D3", "B1"} },
	} {
		changed := ticket
		changed.Scope = append([]string{}, ticket.Scope...)
		change(&changed)
		tickets[0] = changed
		if got = read(check); got["t1"].State != GroundedOK || got["t1"].Unread != UnreadChanged || got["t1"].Point != "" {
			t.Errorf("a ticket changed in %s after it was read: %+v", name, got["t1"])
		}
	}
	// What a ticket may change and how it is tested is not what the reader read.
	same := ticket
	same.Paths, same.Testing, same.Risk, same.Reads = []string{"backend/**"}, []string{"a test"}, "high", []string{"docs/x.md"}
	tickets[0] = same
	if got = read(check); got["t1"].State != GroundedUnsupported {
		t.Errorf("a ticket changed where the reader did not read: %+v", got["t1"])
	}
	tickets[0] = ticket
	// An item the reader was not asked about is not read.
	delete(check.Tickets, "t1")
	if got = read(check); got["t1"].State != GroundedOK || got["t1"].Unread != UnreadChanged {
		t.Errorf("an item the reader was not asked about: %+v", got["t1"])
	}

	// Which are shown to the owner.
	check.Tickets["t1"] = SourceReading{Sum: sum, Point: "not carried"}
	decisions, marked := g.ground(tickets, check).Marked()
	var names []string
	for _, item := range append(decisions, marked...) {
		names = append(names, item.Item)
	}
	if strings.Join(names, " ") != "D6 t1 t3 t4" {
		t.Errorf("the items shown to the owner: %v", names)
	}
	if d, tk := (*Grounding)(nil).Marked(); d != nil || tk != nil {
		t.Error("the grounding of a plan that has none marks something")
	}
}

const sourcedBrief = "Add a health endpoint to the API server.\n\nIt must answer within a second.\n"

const sourcedWork = `{"milestones": [
  {"key": "m1", "title": "The endpoint answers", "goal": "The smallest thing that shows it works.", "done_when": ["GET /healthz answers 200"]}
], "tickets": [
  {"key": "t1", "title": "[chore] set up the module", "repo": "backend", "summary": "The Go module.", "scope": ["go.mod"], "acceptance": ["go build passes"], "testing": [], "depends_on": [], "paths": ["backend/go.mod", "backend/go.sum"], "risk": "medium", "sources": ["d3"]},
  {"key": "t2", "title": "[feat] serve the health endpoint", "repo": "backend", "summary": "GET /healthz.", "scope": ["handler"], "acceptance": ["GET /healthz answers 200"], "testing": ["a handler test"], "reads": ["docs/tech/architecture.md"], "depends_on": ["t1"], "paths": ["backend/internal/health/**"], "risk": "low", "sources": ["D1", "docs/tech/architecture.md", "D1"]},
  {"key": "t3", "title": "[feat] cache the answer", "repo": "backend", "summary": "A cache in front of it.", "scope": ["cache"], "acceptance": ["the second call is served from memory"], "testing": [], "depends_on": ["t2"], "paths": ["backend/internal/cache/**"], "risk": "low"}
], "later": []}`

// sourced answers like a table that says where its decisions and tickets
// come from: one carried by the brief and an answer, one the table's own,
// one that names a decision that is not there, one that rests on an
// assumption; and a reader that answers with what read gives it.
func sourced(roster *Roster, read func(c call) (string, error)) func(c call) (string, error) {
	base := curious(roster)
	return func(c call) (string, error) {
		switch c.Step {
		case "decide":
			if c.Topic == 2 {
				return block(`{"decisions": [
  {"title": "stack", "decision": "One Go handler.", "rationale": "It is all the endpoint needs.", "dissent": "", "sources": [" d1 ", "brief line 2"]},
  {"title": "cache", "decision": "Cache the answer for a second.", "rationale": "It is cheap.", "dissent": "", "sources": ["D99"]},
  {"title": "page", "decision": "No page shows the answer.", "rationale": "Nobody reads it.", "dissent": "", "sources": ["A1"]}
], "assumptions": [{"question": "Does a person ever read the answer?", "assumption": "Nobody does.", "if_wrong": "Add a page."}]}`), nil
			}
			return block(`{"decisions": [
  {"title": "scope", "decision": "Build the health endpoint only.", "rationale": "It is the smallest thing worth shipping.", "dissent": "", "sources": ["B1", "Q1"]},
  {"title": "alerts", "decision": "Page somebody when it fails.", "rationale": "Somebody should know.", "dissent": ""}
]}`), nil
		case "worklist", "revise", "relist":
			return block(sourcedWork), nil
		case "sources":
			return read(c)
		}
		return base(c)
	}
}

func answering(context.Context, []string) ([]string, error) {
	return []string{"A readiness probe.", "", "No."}, nil
}

func runSourced(t *testing.T, root string, model Model, id string) (*Plan, error) {
	t.Helper()
	opts := Options{Root: root, Roster: mustRoster(t, testRoster), Model: model, Repos: testRepos, Now: fixedNow, Ask: answering, ID: id}
	if id == "" {
		opts.Brief, opts.Name = sourcedBrief, "20261114-sourced"
	}
	return Run(context.Background(), opts)
}

func groundedBy(g *Grounding) map[string]Grounded {
	out := map[string]Grounded{}
	for _, item := range append(append([]Grounded{}, g.Decisions...), g.Tickets...) {
		out[item.Item] = item
	}
	return out
}

// A meeting whose table says where its decisions and tickets come from: the
// roles are told what a source can be, the reader is asked once about the
// ones that name sources that are there, and what it found is on record, in
// the minutes, and with the plan as it stands on disk.
func TestRun_SourcesAreNamedAndRead(t *testing.T) {
	root := t.TempDir()
	roster := mustRoster(t, testRoster)
	model := &table{answer: sourced(roster, func(c call) (string, error) {
		return block(`{"decisions": [{"id": " D3 ", "point": "The brief asks for an answer within a second,\n not for Go."}], "tickets": []}`), nil
	})}
	plan, err := runSourced(t, root, model, "")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	// The deciding role is told what a source can be, by name, and that a
	// decision of the table's own names none.
	decide := model.promptIn(2, "owner", "decide")
	for _, want := range []string{
		"Where each decision comes from. Give every decision its sources: what it rests on, by these names.\n",
		"- a line of the brief:\n    B1  Add a health endpoint to the API server.\n    B2  It must answer within a second.\n",
		"- what the owner answered before the meeting:\n    Q1  Who calls the endpoint, and how often? The owner: A readiness probe.\n    Q3  May the endpoint be reached from outside? The owner: No.\n",
		"- a decision, of this meeting or on record from an earlier plan, by its name: D7\n",
		"- an assumption of this meeting, by its name: A2\n", "- a document of the project, by its path\n",
		"A decision that is the table's own, which nothing the owner said and nothing decided before asks for, names nothing: its sources are an empty list. That is no fault",
		`"sources": ["the name of what it rests on: B2, Q1, D5"]`,
	} {
		if !strings.Contains(decide, want) {
			t.Errorf("the deciding role is not told %q", want)
		}
	}
	// A question the owner left open is no source, and nothing the owner said
	// while the meeting went on is named where there is none.
	if strings.Contains(decide, "    Q2  ") || strings.Contains(decide, "what the owner said while the meeting went on, by its name") {
		t.Error("the deciding role is told of sources that are not there")
	}
	list := model.promptOf("builder", "worklist")
	for _, want := range []string{
		"Where each ticket comes from. Give every ticket its sources: the decisions it carries out, and what else it rests on, by these names.\n",
		"    B2  It must answer within a second.\n", "A ticket for work nothing decided and nothing the owner said asks for names nothing",
		`"sources": ["the name of what the ticket rests on: D7, B2"]`,
	} {
		if !strings.Contains(list, want) {
			t.Errorf("the planning role is not told %q", want)
		}
	}

	// The sources are kept as the names they are.
	var d [5]Decision
	copy(d[:], plan.Decisions)
	if !reflect.DeepEqual(d[0].Sources, []string{"B1", "Q1"}) || d[1].Sources != nil || !reflect.DeepEqual(d[2].Sources, []string{"D1", "B2"}) ||
		!reflect.DeepEqual(d[3].Sources, []string{"D99"}) || !reflect.DeepEqual(d[4].Sources, []string{"A1"}) || d[2].ID != "D3" || len(plan.Decisions) != 5 {
		t.Fatalf("the decisions' sources: %+v", plan.Decisions)
	}
	if !reflect.DeepEqual(plan.Tickets[0].Sources, []string{"D3"}) || !reflect.DeepEqual(plan.Tickets[1].Sources, []string{"D1", "docs/tech/architecture.md"}) || plan.Tickets[2].Sources != nil {
		t.Fatalf("the tickets' sources: %+v", plan.Tickets)
	}
	saved := readFile(t, root, plan.Dir()+"/"+WorkListFile)
	// On disk too, where the owner may change them; a ticket that names none has no line for it.
	if !strings.Contains(saved, "      risk: medium\n      sources:\n        - D3\n") || strings.Count(saved, "sources:") != 2 {
		t.Errorf("the work list on disk does not hold the tickets' sources:\n%s", saved)
	}
	if list, err := LoadWorkList(root, plan.ID); err != nil || !reflect.DeepEqual(list.Tickets[1].Sources, []string{"D1", "docs/tech/architecture.md"}) || list.Tickets[2].Sources != nil {
		t.Errorf("the work list read back: %+v, %v", list, err)
	}

	// The reader is asked once, after the table looked at the list, about the
	// items whose sources are there and shown to it, and no other.
	steps := model.steps()
	if model.count("moderator", "sources") != 1 || steps[len(steps)-1] != "moderator sources" || plan.Calls != len(steps) {
		t.Fatalf("the reader's place among the steps (%d calls counted): %v", plan.Calls, steps)
	}
	asked := model.promptOf("moderator", "sources")
	for _, want := range []string{
		"You check where the decisions and the tickets of a plan come from. You have no opinion on whether the plan is good",
		"The brief of the plan, a line at a time:\nB1  Add a health endpoint to the API server.\nB2  It must answer within a second.\n",
		"What the owner of the project answered before the meeting:\nQ1  Who calls the endpoint, and how often? The owner: A readiness probe.\nQ3  ",
		"D1. scope: Build the health endpoint only.\n    Sources: B1, Q1\n", "D2. alerts: Page somebody when it fails.\n    Sources: (none)\n",
		"D4. cache: Cache the answer for a second.\n    Sources: D99\n",
		"What the meeting assumed where only the owner of the project could say:\nA1. Nobody does. (assumed until the owner says otherwise)\n",
		"t1  [chore] set up the module\n    The Go module.\n    Scope: go.mod\n    Accepted when: go build passes\n    Sources: D3\n",
		"t3  [feat] cache the answer\n    A cache in front of it.\n    Scope: cache\n    Accepted when: the second call is served from memory\n    Sources: (none)\n",
		// The document a ticket names is shown whole, and the ticket is asked about.
		"t2  [feat] serve the health endpoint\n    GET /healthz.\n    Scope: handler\n    Accepted when: GET /healthz answers 200\n    Sources: D1, docs/tech/architecture.md\n",
		"\nThe documents of the project that are named as sources, whole and as they stand:\n===== docs/tech/architecture.md\n# docs/tech/architecture.md\n\nOwner: builder.\n\nWritten by builder.\n===== end of docs/tech/architecture.md\n\nYour task: ",
		"say which are not carried by what they name as their sources.\n- decisions: D1, D3, D5\n- tickets: t1, t2\nThe others are not yours to read",
		"a choice of how something is built is carried by the line that asks for the thing",
		"An assumption carries what it assumes, and a document what it sets out.",
		"Do not look for points",
	} {
		if !strings.Contains(asked, want) {
			t.Errorf("the reader is not told %q:\n%s", want, asked)
		}
	}
	if strings.Contains(asked, "You are the ") || strings.Contains(asked, "What you stand for") {
		t.Error("the reader is given a role's stance")
	}
	// What this meeting decided and assumed is on record too, and is not
	// shown a second time as an earlier plan's.
	if strings.Contains(asked, "Decisions of earlier plans") || strings.Contains(asked, "Assumptions of earlier plans") || strings.Count(asked, "D1. scope") != 1 {
		t.Errorf("the reader is shown this meeting's decisions as an earlier plan's:\n%s", asked)
	}

	// What it found, with the sum of what it read.
	check := plan.Sources
	if check == nil || !check.Read || check.Note != "" || len(check.Decisions) != 3 || len(check.Tickets) != 2 {
		t.Fatalf("the reading: %+v", check)
	}
	// The document a ticket names was shown, and is kept with the sum of what it said.
	architecture := readFile(t, root, "docs/tech/architecture.md")
	if !reflect.DeepEqual(check.Documents, map[string]string{"docs/tech/architecture.md": sumOf(architecture)}) || architecture == "" {
		t.Errorf("the documents the reader was shown: %+v", check.Documents)
	}
	if got := check.Tickets["t2"]; got.Point != "" || got.Sum != sumOf(ticketShown(plan.Tickets[1])) {
		t.Errorf("the reading of t2: %+v", got)
	}
	if got := check.Decisions["D3"]; got.Point != "The brief asks for an answer within a second, not for Go." || got.Sum != sumOf(decisionShown(d[2])) {
		t.Errorf("the finding on D3: %+v", got)
	}
	if got := check.Decisions["D1"]; got.Point != "" || got.Sum != sumOf(decisionShown(d[0])) {
		t.Errorf("the reading of D1: %+v", got)
	}
	if got := check.Tickets["t1"]; got.Point != "" || got.Sum != sumOf(ticketShown(plan.Tickets[0])) {
		t.Errorf("the reading of t1: %+v", got)
	}

	// The plan as it stands on disk says the same as the meeting.
	grounding, err := GroundingOf(root, plan.ID)
	if err != nil || grounding == nil || !grounding.Read || !reflect.DeepEqual(grounding, (&planner{root: root}).groundingOnDisk(t, plan)) {
		t.Fatalf("GroundingOf: %+v, %v", grounding, err)
	}
	by := groundedBy(grounding)
	for item, want := range map[string]struct{ state, unread string }{
		"D1": {GroundedOK, ""}, "D2": {GroundedNone, ""}, "D3": {GroundedUnsupported, ""}, "D4": {GroundedMissing, ""}, "D5": {GroundedAssumed, ""},
		"t1": {GroundedOK, ""}, "t2": {GroundedOK, ""}, "t3": {GroundedNone, ""},
	} {
		if got := by[item]; got.State != want.state || got.Unread != want.unread {
			t.Errorf("%s is %s (unread %q), want %s (unread %q)", item, got.State, got.Unread, want.state, want.unread)
		}
	}
	if len(by) != 8 || len(grounding.Decisions) != 5 || grounding.Decisions[2].Item != "D3" || grounding.Tickets[0].Item != "t1" {
		t.Errorf("the items of the grounding: %+v", grounding)
	}
	if got := by["t2"].Sources; len(got) != 2 || got[0] != (Source{Name: "D1", Kind: SourceDecision, There: true, Says: "scope"}) || got[1] != (Source{Name: "docs/tech/architecture.md", Kind: SourceDocument, There: true}) {
		t.Errorf("the sources of t2: %+v", got)
	}
	if got := by["D1"].Sources; len(got) != 2 || got[0].Says != "Add a health endpoint to the API server." || got[1].Says != "Who calls the endpoint, and how often? → A readiness probe." {
		t.Errorf("what the sources of D1 say: %+v", got)
	}

	// The record has the reading; the minutes say it for a person.
	var record struct {
		Sources *SourceCheck `json:"source_check"`
	}
	if err := json.Unmarshal([]byte(readFile(t, root, ".ai/state/council/"+plan.ID+"/"+RecordFile)), &record); err != nil || !reflect.DeepEqual(record.Sources, check) {
		t.Errorf("the record's reading: %+v, %v", record.Sources, err)
	}
	minutes := readFile(t, root, plan.Dir()+"/minutes.md")
	for _, want := range []string{
		"\n## Where it comes from\n\nWhat each decision that stands and each ticket names as its sources:",
		"Each was checked to be there. Whether they carry what rests on them was read once, by a reader who takes no side.\n",
		"\n| | Rests on | To look at before approving |\n|---|---|---|\n| D1 scope | B1, Q1 |  |\n",
		"| D2 alerts | - | **names no source: it is the table's own** |\n",
		"| D3 stack | D1, B2 | **is not carried by what it names (D1, B2): The brief asks for an answer within a second, not for Go.** |\n",
		"| D4 cache | D99 | **names what it cannot rest on: D99 is not there** |\n",
		"| D5 page | A1 | **rests only on what is assumed until the owner answers (A1)** |\n",
		"| t2 [feat] serve the health endpoint | D1, docs/tech/architecture.md |  |\n",
		"| t3 [feat] cache the answer | - | **names no source: it is the table's own** |\n",
	} {
		if !strings.Contains(minutes, want) {
			t.Errorf("the minutes lack %q", want)
		}
	}
	// Every item with sources that are there was read: none is said not to be.
	if strings.Contains(minutes, "Not read: ") {
		t.Error("the minutes name an item that was not read")
	}
	// The decision log is as it was: later plans read decisions from it.
	if log := readFile(t, root, DecisionsPath); strings.Contains(log, "Sources") || strings.Contains(log, "B1") {
		t.Errorf("the decision log holds sources:\n%s", log)
	}

	// Going on with the plan asks the reader nothing again, and keeps what it found.
	before := len(model.steps())
	again, err := runSourced(t, root, model, plan.ID)
	if err != nil || len(model.steps()) != before || !reflect.DeepEqual(again.Sources, check) {
		t.Fatalf("going on: %v, %d new calls, %+v", err, len(model.steps())-before, again.Sources)
	}

	// The owner changes a ticket the reader read: what it said of it is of
	// what it was, and is said of it no more, in this run and in the next.
	if _, err := EditTicket(root, plan.ID, "t1", TicketText{Title: "[chore] set up the module", Summary: "The Go module, and a linter.", Scope: []string{"go.mod"},
		Acceptance: []string{"go build passes"}, Paths: []string{"backend/go.mod", "backend/go.sum"}, Risk: "medium"}, testRepos); err != nil {
		t.Fatal(err)
	}
	grounding, err = GroundingOf(root, plan.ID)
	if got := groundedBy(grounding)["t1"]; err != nil || got.State != GroundedOK || got.Unread != UnreadChanged || !reflect.DeepEqual(got.Names(), []string{"D3"}) {
		t.Errorf("a ticket the owner changed: %+v, %v", got, err)
	}
	if again, err = runSourced(t, root, model, plan.ID); err != nil || len(model.steps()) != before || again.Tickets[0].Summary != "The Go module, and a linter." {
		t.Fatalf("going on after the owner changed a ticket: %v, %d new calls", err, len(model.steps())-before)
	}
	grounding, _ = GroundingOf(root, plan.ID)
	if got := groundedBy(grounding)["t1"]; got.Unread != UnreadChanged {
		t.Errorf("after going on, the ticket the owner changed is said to be read: %+v", got)
	}
	// A ticket dropped from the list is no item of it.
	if _, err := DeleteTicket(root, plan.ID, "t3", testRepos); err != nil {
		t.Fatal(err)
	}
	if grounding, _ = GroundingOf(root, plan.ID); len(grounding.Tickets) != 2 {
		t.Errorf("the tickets after one was dropped: %+v", grounding.Tickets)
	}

	// The document a ticket names is changed after the reader read it: the
	// ticket was not read as it stands, and is read again when the document
	// says what it said.
	if got := groundedBy(grounding)["t2"]; got.State != GroundedOK || got.Unread != "" {
		t.Fatalf("the ticket that names a document, before the document changed: %+v", got)
	}
	putFile(t, root, "docs/tech/architecture.md", architecture+"\nAnd a queue.\n")
	if got := groundedBy(mustGrounding(t, root, plan.ID))["t2"]; got.State != GroundedOK || got.Unread != UnreadChanged {
		t.Errorf("a ticket whose document changed after it was read: %+v", got)
	}
	if grounding = mustGrounding(t, root, plan.ID); !reflect.DeepEqual(grounding.Unread(UnreadChanged), []string{"t1", "t2"}) || grounding.Unread(UnreadDocument) != nil {
		t.Errorf("the items changed since they were read: %v", grounding.Unread(UnreadChanged))
	}
	putFile(t, root, "docs/tech/architecture.md", architecture)
	if got := groundedBy(mustGrounding(t, root, plan.ID))["t2"]; got.Unread != "" {
		t.Errorf("a ticket whose document says again what it said: %+v", got)
	}
	// The document is gone: what named it rests on what is not there.
	if err := os.Remove(filepath.Join(root, "docs/tech/architecture.md")); err != nil {
		t.Fatal(err)
	}
	if got := groundedBy(mustGrounding(t, root, plan.ID))["t2"]; got.State != GroundedMissing || got.Why() != "names what it cannot rest on: docs/tech/architecture.md is not there" {
		t.Errorf("a ticket whose document is gone: %+v", got)
	}
}

// A document too long to show whole is not shown: the items that name it are
// not read, and it is said that they are not; the others are read.
func TestRun_ADocumentTooLongForTheReader(t *testing.T) {
	root := t.TempDir()
	roster := mustRoster(t, testRoster)
	putFile(t, root, "docs/reference/api.md", strings.Repeat("An endpoint.\n", maxEditable/13+1))
	base := sourced(roster, func(call) (string, error) { return block(`{"decisions": [], "tickets": []}`), nil })
	work := strings.Replace(sourcedWork, `"sources": ["d3"]`, `"sources": ["d3", "docs/reference/api.md"]`, 1)
	if work == sourcedWork {
		t.Fatal("the work list of this test is the one of the others")
	}
	model := &table{answer: func(c call) (string, error) {
		switch c.Step {
		case "worklist", "revise", "relist":
			return block(work), nil
		}
		return base(c)
	}}
	plan, err := runSourced(t, root, model, "")
	if err != nil {
		t.Fatal(err)
	}
	asked := model.promptOf("moderator", "sources")
	if !strings.Contains(asked, "- decisions: D1, D3, D5\n- tickets: t2\nThe others") || strings.Contains(asked, "===== docs/reference/api.md") || !strings.Contains(asked, "===== docs/tech/architecture.md\n") {
		t.Errorf("the reader is asked, with a document too long to show:\n%s", asked[strings.Index(asked, "The tickets of the work list"):])
	}
	if check := plan.Sources; !check.Read || len(check.Documents) != 1 || check.Documents["docs/tech/architecture.md"] == "" || len(check.Tickets) != 1 {
		t.Errorf("the reading: %+v", check)
	}
	grounding := mustGrounding(t, root, plan.ID)
	by := groundedBy(grounding)
	if got := by["t1"]; got.State != GroundedOK || got.Unread != UnreadDocument || !got.Sources[1].There {
		t.Errorf("the ticket that names the long document: %+v", got)
	}
	if got := by["t2"]; got.State != GroundedOK || got.Unread != "" {
		t.Errorf("the ticket that names a document that was shown: %+v", got)
	}
	if !reflect.DeepEqual(grounding.Unread(UnreadDocument), []string{"t1"}) || grounding.Unread(UnreadChanged) != nil {
		t.Errorf("the items that are not read: %v", grounding.Unread(UnreadDocument))
	}
	minutes := readFile(t, root, plan.Dir()+"/minutes.md")
	if !strings.Contains(minutes, "| t3 [feat] cache the answer | - | **names no source: it is the table's own** |\n\nNot read: t1. A document they name is longer than the reader is shown whole, or the documents named are together more than one question carries: their sources are there, and whether they carry them was not read.\n") {
		t.Errorf("the minutes do not say which item was not read:\n%s", minutes[strings.Index(minutes, "## Where it comes from"):])
	}
}

// groundingOnDisk is the grounding of a plan from what the meeting holds,
// with the documents looked for on disk.
func (p *planner) groundingOnDisk(t *testing.T, plan *Plan) *Grounding {
	t.Helper()
	q := &planner{root: p.root}
	return q.groundsOf(plan).ground(plan.Tickets, plan.Sources)
}

// A reader that cannot be asked, or whose answer cannot be used, fails no
// meeting: the plan is finished, and says the sources were not read.
func TestRun_AReaderThatFailsLeavesTheSourcesUnread(t *testing.T) {
	roster := mustRoster(t, testRoster)
	for name, c := range map[string]struct {
		read  func(c call) (string, error)
		calls int
		note  string
	}{
		"the model fails":           {func(call) (string, error) { return "", errors.New("claude failed: exit status 1") }, 1, "claude failed: exit status 1"},
		"an answer that is no JSON": {func(call) (string, error) { return "All of them look fine to me.", nil }, 2, "the answer could not be used: the answer holds no JSON object"},
		"a decision it was not asked": {func(call) (string, error) {
			return block(`{"decisions": [{"id": "D2", "point": "it names nothing"}]}`), nil
		}, 2, `a finding names the decision "D2", which is not one of the decisions to read`},
		"a ticket it was not asked": {func(call) (string, error) { return block(`{"tickets": [{"key": "t3", "point": "x"}]}`), nil }, 2, `a finding names the ticket "t3", which is not one of the tickets to read`},
		"a finding with no point":   {func(call) (string, error) { return block(`{"decisions": [{"id": "D1", "point": " "}]}`), nil }, 2, "the finding on D1 has no point"},
		"a ticket's with no point":  {func(call) (string, error) { return block(`{"tickets": [{"key": "t1", "point": ""}]}`), nil }, 2, "the finding on t1 has no point"},
	} {
		root := t.TempDir()
		model := &table{answer: sourced(roster, c.read)}
		plan, err := runSourced(t, root, model, "")
		if err != nil {
			t.Fatalf("%s: the meeting failed: %v", name, err)
		}
		if len(plan.Tickets) != 3 || plan.Sources == nil || plan.Sources.Read || !strings.Contains(plan.Sources.Note, c.note) || strings.Contains(plan.Sources.Note, "\n") || strings.Contains(plan.Sources.Note, "sources read") ||
			len(plan.Sources.Decisions)+len(plan.Sources.Tickets) != 0 || model.count("moderator", "sources") != c.calls {
			t.Errorf("%s: %+v, asked %d times", name, plan.Sources, model.count("moderator", "sources"))
		}
		grounding, err := GroundingOf(root, plan.ID)
		by := groundedBy(grounding)
		if err != nil || grounding.Read || grounding.Note != plan.Sources.Note || by["D1"].State != GroundedOK || by["D1"].Unread != UnreadReader || by["D2"].State != GroundedNone || by["D4"].State != GroundedMissing {
			t.Errorf("%s: the grounding: %+v, %v", name, grounding, err)
		}
		// The ticket that names a document was not read either, for the same
		// reason, and no document is kept as shown.
		if by["t2"].Unread != UnreadReader || len(plan.Sources.Documents) != 0 || strings.Join(grounding.Unread(UnreadReader), " ") != "D1 D3 D5 t1 t2" {
			t.Errorf("%s: the ticket that names a document: %+v; documents %v; unread %v", name, by["t2"], plan.Sources.Documents, grounding.Unread(UnreadReader))
		}
		if minutes := readFile(t, root, plan.Dir()+"/minutes.md"); !strings.Contains(minutes, "Whether they carry what rests on them was not read: ") || !strings.Contains(minutes, "| D2 alerts | - | **names no source") {
			t.Errorf("%s: the minutes do not say the sources were not read", name)
		}
	}

	// A reader with nothing to say of some and a point on others, for a
	// decision and for a ticket.
	model := &table{answer: sourced(roster, func(call) (string, error) {
		return block(`{"decisions": [{"id": "D5", "point": "an assumption is no wish"}], "tickets": [{"key": "t1", "point": "D3 asks for no module"}]}`), nil
	})}
	plan, err := runSourced(t, t.TempDir(), model, "")
	if err != nil || plan.Sources.Decisions["D5"].Point != "an assumption is no wish" || plan.Sources.Tickets["t1"].Point != "D3 asks for no module" || plan.Sources.Decisions["D1"].Point != "" {
		t.Errorf("findings on a decision and a ticket: %+v, %v", plan.Sources, err)
	}

	// A meeting that is stopped while the reader is asked is stopped, and
	// goes on from there.
	root := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	model = &table{answer: sourced(roster, func(call) (string, error) {
		cancel()
		return "", ctx.Err()
	})}
	plan, err = Run(ctx, Options{Root: root, Roster: roster, Model: model, Repos: testRepos, Now: fixedNow, Ask: answering, Brief: sourcedBrief, Name: "20261114-sourced"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("a meeting stopped at the reader: %v", err)
	}
	model.answer = sourced(roster, func(call) (string, error) { return block(`{"decisions": [], "tickets": []}`), nil })
	before := len(model.steps())
	plan, err = runSourced(t, root, model, plan.ID)
	if err != nil || len(model.steps()) != before+1 || plan.Sources == nil || !plan.Sources.Read || len(plan.Sources.Decisions) != 3 {
		t.Errorf("going on after it was stopped at the reader: %v, %d calls, %+v", err, len(model.steps())-before, plan.Sources)
	}
}

// A plan whose decisions and tickets name no source at all was held before
// sources were asked for: nobody reads them, and nothing of it is marked.
func TestRun_APlanThatNamesNoSourceIsNotMarked(t *testing.T) {
	root := t.TempDir()
	roster := mustRoster(t, testRoster)
	model := &table{answer: agreeable(roster)}
	plan, err := runPlan(t, root, roster, model, "Add a health endpoint.")
	if err != nil {
		t.Fatal(err)
	}
	if plan.Sources != nil || model.count("moderator", "sources") != 0 {
		t.Errorf("a plan that names no source: %+v, the reader asked %d times", plan.Sources, model.count("moderator", "sources"))
	}
	if grounding, err := GroundingOf(root, plan.ID); grounding != nil || err != nil {
		t.Errorf("its grounding: %+v, %v", grounding, err)
	}
	if minutes := readFile(t, root, plan.Dir()+"/minutes.md"); strings.Contains(minutes, "Where it comes from") {
		t.Error("its minutes speak of sources")
	}
	if record := readFile(t, root, ".ai/state/council/"+plan.ID+"/"+RecordFile); strings.Contains(record, "source_check") {
		t.Error("its record has a reading of sources")
	}
	// A plan with no record, and one that is not there.
	if grounding, err := GroundingOf(root, "20261114-none"); grounding != nil || err != nil {
		t.Errorf("the grounding of a plan that is not there: %+v, %v", grounding, err)
	}
	putFile(t, root, ".ai/state/council/20261114-broken/"+RecordFile, "{not json")
	if _, err := GroundingOf(root, "20261114-broken"); err == nil {
		t.Error("a record that cannot be read is no error")
	}
}

// When no item names sources that are all there, nobody is asked, and
// nothing is unread.
func TestRun_NothingForTheReaderToRead(t *testing.T) {
	root := t.TempDir()
	roster := mustRoster(t, testRoster)
	base := agreeable(roster)
	model := &table{answer: func(c call) (string, error) {
		if c.Step == "decide" {
			return block(`{"decisions": [{"title": "scope", "decision": "Build it.", "rationale": "Small.", "dissent": "", "sources": ["D99"]}]}`), nil
		}
		return base(c)
	}}
	plan, err := runPlan(t, root, roster, model, "Add a health endpoint.")
	if err != nil || plan.Sources == nil || !plan.Sources.Read || model.count("moderator", "sources") != 0 {
		t.Fatalf("a plan with nothing for the reader: %v, %+v, asked %d times", err, plan.Sources, model.count("moderator", "sources"))
	}
	grounding, _ := GroundingOf(root, plan.ID)
	if by := groundedBy(grounding); !grounding.Read || by["D1"].State != GroundedMissing || by["t1"].State != GroundedNone {
		t.Errorf("its grounding: %+v", grounding)
	}
}

// After the owner's word the list is laid out again, and its sources are
// read again: the reading of the list that was is not the reading of this
// one. A decision the review makes names the owner's word.
func TestOwner_AWordHasTheSourcesReadAgain(t *testing.T) {
	root := t.TempDir()
	roster := mustRoster(t, testRoster)
	reads := 0
	base := sourced(roster, func(call) (string, error) {
		reads++
		if reads == 1 {
			return block(`{"decisions": [{"id": "D3", "point": "first reading"}], "tickets": []}`), nil
		}
		return block(`{"decisions": [], "tickets": [{"key": "t1", "point": "second reading"}]}`), nil
	})
	model := &table{answer: func(c call) (string, error) {
		switch c.Step {
		case "ownerreview":
			return block(`{"note": "Phones first.", "replace": [{"id": "D1", "title": "scope", "decision": "Build the health endpoint, and show it on a phone.", "rationale": "The owner said so.", "sources": ["w1", "B1"]}],
 "withdraw": [{"id": "D4", "why": "Nobody asked for a cache."}], "add": [{"title": "phone", "decision": "A page for phones.", "rationale": "The owner said so.", "dissent": "", "sources": [" w1"]}],
 "answered": [{"id": "A1", "answer": "Somebody does:\n on a phone."}], "documents": []}`), nil
		case "reread":
			var b strings.Builder
			for _, doc := range rereadAsked(c.Prompt) {
				b.WriteString("<<<DOCUMENT " + doc + ">>>\n# " + doc + "\n\nRead again.\n<<<END>>>\n")
			}
			return b.String(), nil
		}
		return base(c)
	}}
	plan, err := runSourced(t, root, model, "")
	if err != nil || plan.Sources.Decisions["D3"].Point != "first reading" {
		t.Fatalf("the meeting: %v, %+v", err, plan.Sources)
	}
	if _, err := Say(root, plan.ID, "It has to work on a phone.", "", fixedNow()); err != nil {
		t.Fatal(err)
	}
	plan, err = runSourced(t, root, model, plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	// The deciding role is told that its decisions name the owner's word.
	review := model.promptOf("owner", "ownerreview")
	for _, want := range []string{"Where each decision comes from.", "- what the owner said while the meeting went on, by its name above: W1\n",
		"A decision the owner's word makes names that word (W1) among its sources.", `"sources": ["W1", "B2"]`} {
		if !strings.Contains(review, want) {
			t.Errorf("the review is not told %q", want)
		}
	}
	steps := model.steps()
	if reads != 2 || steps[len(steps)-1] != "moderator sources" {
		t.Fatalf("the reader was asked %d times; the steps end in %v", reads, steps[len(steps)-3:])
	}
	// The second reading is the plan's: of the decisions as they stand now.
	if got := plan.Sources; !got.Read || got.Tickets["t1"].Point != "second reading" || got.Decisions["D3"].Point != "" {
		t.Errorf("the reading after the owner's word: %+v", got)
	}
	by := groundedBy(mustGrounding(t, root, plan.ID))
	// D1 was replaced and D4 withdrawn: neither is an item; what named them rests on nothing.
	if _, there := by["D1"]; there {
		t.Error("a decision that was replaced is grounded")
	}
	if _, there := by["D4"]; there {
		t.Error("a decision that was withdrawn is grounded")
	}
	if got := by["D3"]; got.State != GroundedMissing || got.Why() != "names what it cannot rest on: D1 was replaced by D6" {
		t.Errorf("a decision that names one that was replaced: %+v (%s)", got, got.Why())
	}
	// The decisions the review made name the owner's word.
	if got := by["D6"]; got.State != GroundedOK || !reflect.DeepEqual(got.Names(), []string{"W1", "B1"}) || got.Sources[0].Says != "It has to work on a phone." {
		t.Errorf("the decision that replaced D1: %+v", got)
	}
	if got := by["D7"]; got.State != GroundedOK || !reflect.DeepEqual(got.Names(), []string{"W1"}) {
		t.Errorf("the decision the review added: %+v", got)
	}
	// They are kept as the names they are, as a topic's decisions are.
	if made := plan.Revisions[0].Decisions; len(made) != 2 || !reflect.DeepEqual(made[0].Sources, []string{"W1", "B1"}) || !reflect.DeepEqual(made[1].Sources, []string{"W1"}) {
		t.Errorf("the sources of the decisions the review made, as they are kept: %+v", made)
	}
	if got := by["t1"]; got.State != GroundedUnsupported || got.Point != "second reading" {
		t.Errorf("the ticket the second reading found: %+v", got)
	}
	// The assumption the owner answered is the owner's word now: what rests
	// on it alone rests on something said.
	if got := by["D5"]; got.State != GroundedOK || got.Sources[0].Open || got.Sources[0].Says != "Nobody does." {
		t.Errorf("a decision that rests on an assumption the owner answered: %+v", got)
	}
	// The reader is shown what the owner said and answered, and is asked
	// about the decisions the review made with the others.
	asked := model.promptOf("moderator", "sources")
	for _, want := range []string{
		"What the owner said while the meeting went on:\n- W1: It has to work on a phone.\n",
		"D6. scope: Build the health endpoint, and show it on a phone.\n    Sources: W1, B1\n",
		"What the meeting assumed where only the owner of the project could say:\nA1. Nobody does. The owner answered since: Somebody does: on a phone.\n",
		"- decisions: D5, D6, D7\n- tickets: t1\n",
	} {
		if !strings.Contains(asked, want) {
			t.Errorf("the reader after the owner's word is not shown %q:\n%s", want, asked)
		}
	}
	if strings.Contains(asked, "D4. cache") || strings.Contains(asked, "(assumed until the owner says otherwise)") {
		t.Errorf("the reader is shown what no longer holds:\n%s", asked)
	}
	// The minutes, written from what the meeting holds, say the same.
	minutes := readFile(t, root, plan.Dir()+"/minutes.md")
	for _, want := range []string{"| D5 page | A1 |  |\n", "| D6 scope | W1, B1 |  |\n", "| D7 phone | W1 |  |\n", "| D3 stack | D1, B2 | **names what it cannot rest on: D1 was replaced by D6** |\n"} {
		if !strings.Contains(minutes, want) {
			t.Errorf("the minutes after the owner's word lack %q", want)
		}
	}
	if strings.Contains(minutes, "| D1 scope |") || strings.Contains(minutes, "| D4 cache |") {
		t.Error("the minutes ground a decision that no longer stands")
	}
}

// Whether a document that is named is there is looked for on disk: a file
// is, a folder of that name and a file that is not there are not.
func TestGroundingOf_DocumentsOnDisk(t *testing.T) {
	root := t.TempDir()
	putFile(t, root, PlansDir+"/p1/brief.md", "A health endpoint.\n")
	putFile(t, root, "docs/tech/architecture.md", "# Architecture\n")
	putFile(t, root, "docs/folder.md/inside.md", "# Inside\n")
	putFile(t, root, ".ai/state/council/p1/"+RecordFile, `{"id": "p1", "brief": "A health endpoint.", "status": "finished", "answers": [], "words": [], "topics": [], "revisions": [],
 "decisions": [{"id": "D1", "title": "a file", "decision": "x", "rationale": "", "dissent": "", "sources": ["docs/tech/architecture.md"]},
               {"id": "D2", "title": "a folder", "decision": "x", "rationale": "", "dissent": "", "sources": ["docs/folder.md"]},
               {"id": "D3", "title": "nothing", "decision": "x", "rationale": "", "dissent": "", "sources": ["docs/tech/none.md"]}],
 "assumptions": [], "documents": [], "findings": [], "data_open": [], "pages": [], "milestones": [],
 "tickets": [{"key": "t1", "title": "[feat] the record's", "repo": "root", "summary": "", "scope": [], "acceptance": [], "testing": [], "depends_on": [], "paths": [], "risk": "low", "sources": ["D1"]}],
 "list_objections": [], "later": [], "source_check": {"read": true}, "calls": 1, "updated": "2026-12-06T00:00:00Z"}`)
	by := groundedBy(mustGrounding(t, root, "p1"))
	if got := by["D1"]; got.State != GroundedOK || got.Unread != UnreadDocument || !got.Sources[0].There {
		t.Errorf("a document that is a file: %+v", got)
	}
	if got := by["D2"]; got.State != GroundedMissing || got.Sources[0].There || got.Sources[0].Kind != SourceDocument {
		t.Errorf("a folder named as a document: %+v", got)
	}
	if got := by["D3"]; got.State != GroundedMissing || got.Why() != "names what it cannot rest on: docs/tech/none.md is not there" {
		t.Errorf("a document that is not there: %+v", got)
	}
	// With no work list on disk, the tickets are the ones the meeting laid out.
	if got := by["t1"]; got.Title != "[feat] the record's" || got.State != GroundedOK {
		t.Errorf("the tickets of a plan with no work list on disk: %+v", by)
	}
}

func mustGrounding(t *testing.T, root, id string) *Grounding {
	t.Helper()
	grounding, err := GroundingOf(root, id)
	if err != nil || grounding == nil {
		t.Fatalf("GroundingOf: %+v, %v", grounding, err)
	}
	return grounding
}

// A decision of an earlier plan that is named is shown to the reader: it
// reads what a source says, not its name.
func TestRun_AnEarlierPlansDecisionIsShownToTheReader(t *testing.T) {
	root := t.TempDir()
	roster := mustRoster(t, testRoster)
	putFile(t, root, DecisionsPath, decisionsHeader+"\n## 2026-11-01, plan 20261101-first\n\n<!-- plan: 20261101-first -->\n\n### Language\n\n<!-- plan: 20261101-first topic: language -->\n\n- **D1 language**: Go, not Rust.\n  - Why: The team knows it.\n- **D2 hosting**: One server.\n  - Why: It is enough.\n\nAssumed until the owner of the project says otherwise:\n\n- **A1** Who pays for the server?\n  - Assumed: The team does.\n- **A2** Is it public?\n  - Assumed: No.\n")
	base := agreeable(roster)
	model := &table{answer: func(c call) (string, error) {
		switch c.Step {
		case "decide":
			if c.Topic == 2 {
				return block(`{"decisions": [{"title": "cost", "decision": "One small server.", "rationale": "A1.", "dissent": "", "sources": ["A1"]}]}`), nil
			}
			return block(`{"decisions": [{"title": "stack", "decision": "One Go handler.", "rationale": "D1.", "dissent": "", "sources": ["D1"]}]}`), nil
		case "sources":
			return block(`{"decisions": [], "tickets": []}`), nil
		}
		return base(c)
	}}
	plan, err := runPlan(t, root, roster, model, "Add a health endpoint.")
	if err != nil {
		t.Fatal(err)
	}
	asked := model.promptOf("moderator", "sources")
	if !strings.Contains(asked, "Decisions of earlier plans that are named as sources:\nD1. language: Go, not Rust.\n") || strings.Contains(asked, "D2. hosting") || strings.Count(asked, "D1. language") != 1 {
		t.Errorf("the reader is shown of the earlier plan:\n%s", asked)
	}
	// No item names a document: none is announced.
	if strings.Contains(asked, "The documents of the project that are named as sources") || strings.Contains(asked, "=====") {
		t.Errorf("the reader is told of documents where none is named:\n%s", asked)
	}
	// An assumption of the earlier plan that is named is shown too, and no other.
	if !strings.Contains(asked, "Assumptions of earlier plans that are named as sources:\nA1. Who pays for the server?\n") || strings.Contains(asked, "A2. Is it public?") {
		t.Errorf("the reader is shown of the earlier plan's assumptions:\n%s", asked)
	}
	by := groundedBy(mustGrounding(t, root, plan.ID))
	if got := by["D3"]; got.State != GroundedOK || got.Sources[0] != (Source{Name: "D1", Kind: SourceDecision, There: true, Says: "language"}) {
		t.Errorf("a decision that rests on an earlier plan's: %+v", got)
	}
	// What rests on an earlier plan's assumption alone rests on an assumption.
	if got := by["D4"]; got.State != GroundedAssumed || got.Sources[0] != (Source{Name: "A1", Kind: SourceAssumption, There: true, Open: true, Says: "Who pays for the server?"}) {
		t.Errorf("a decision that rests on an earlier plan's assumption: %+v", got)
	}
}

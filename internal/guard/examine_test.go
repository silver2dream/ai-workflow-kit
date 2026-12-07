package guard

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// pointing is a reader that answers each ask with the next of its answers,
// and with the last of them from then on. It keeps what it was asked, and
// fails as long as it is told to.
type pointing struct {
	name    string
	answers [][]Finding
	// byMark, when set, answers by what the text holds instead: the
	// findings of every mark in it.
	byMark map[string][]Finding
	asked  []string
	fail   int
	err    error
}

func (p *pointing) Name() string {
	if p.name != "" {
		return p.name
	}
	return "pointing/1"
}

func (p *pointing) Find(_ context.Context, text string) ([]Finding, error) {
	p.asked = append(p.asked, text)
	if p.fail > 0 {
		p.fail--
		return nil, p.err
	}
	if p.byMark != nil {
		var out []Finding
		for _, mark := range sortedKeys(p.byMark) {
			if strings.Contains(text, mark) {
				out = append(out, p.byMark[mark]...)
			}
		}
		return out, nil
	}
	if len(p.answers) == 0 {
		return nil, nil
	}
	n := len(p.asked) - 1
	if n >= len(p.answers) {
		n = len(p.answers) - 1
	}
	return p.answers[n], nil
}

func sortedKeys(m map[string][]Finding) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	for i := range keys {
		for j := i + 1; j < len(keys); j++ {
			if keys[j] < keys[i] {
				keys[i], keys[j] = keys[j], keys[i]
			}
		}
	}
	return keys
}

// A quote is found where the text has its words, whatever white space is
// between them in either, and whatever marks the reader put around it.
func TestLocate(t *testing.T) {
	text := "The hero  said:\n\"go to hell,\nyou coward\" and left.\n王小明　住在台北。 a.b(c)* end"
	for _, c := range []struct {
		quote string
		want  string
	}{
		{"go to hell, you coward", "go to hell,\nyou coward"},
		{"The hero said:", "The hero  said:"},
		{"  and   left.  ", "and left."},
		{"\"and left.\"", "and left."},
		{"「王小明 住在台北」", "王小明　住在台北"},
		{"“The hero said”…", "The hero  said"},
		{"go to hell...", "go to hell"},
		// Cut inside the marks: the dots go with the marks.
		{"“go to hell, you…”", "go to hell,\nyou"},
		{"a.b(c)*", "a.b(c)*"},
		{"王小明", "王小明"},
		// A model begins a sentence with a capital the text does not have.
		{"Go to hell, you coward", "go to hell,\nyou coward"},
		{"“THE HERO SAID”", "The hero  said"},
	} {
		start, end, ok := Locate(text, c.quote)
		if !ok || text[start:end] != c.want {
			t.Errorf("Locate(%q) = %q, %v; want %q", c.quote, text[start:end], ok, c.want)
		}
	}
	for _, quote := range []string{"", "   ", "…", "\"\"", "go to heaven", "axb(c)*", "hell, you hero"} {
		if start, end, ok := Locate(text, quote); ok {
			t.Errorf("Locate(%q) found %q", quote, text[start:end])
		}
	}
	// The first place is the one found, and all of them are found.
	twice := "call Ann. Then call  Ann again; \"Ann\"."
	if start, _, _ := Locate(twice, "call Ann"); start != 0 {
		t.Errorf("the first place: %d", start)
	}
	all := LocateAll(twice, "call Ann")
	if len(all) != 2 || twice[all[1][0]:all[1][1]] != "call  Ann" {
		t.Errorf("every place: %v", all)
	}
	if got := LocateAll(twice, "“Ann”"); len(got) != 3 {
		t.Errorf("a quote with marks around it, every place: %v", got)
	}
	if LocateAll(twice, "Bob") != nil || LocateAll(twice, " ") != nil {
		t.Error("a quote that is not there, or is no word, was found")
	}
	// The words as they were given come before the same words in another
	// case; in another case alone, every place of them is found.
	cased := "ann met Ann, and ANN left"
	if start, end, _ := Locate(cased, "Ann"); cased[start:end] != "Ann" || start != 8 {
		t.Errorf("the words as given first: %q at %d", cased[start:end], start)
	}
	if got := LocateAll(cased, "Ann"); len(got) != 1 {
		t.Errorf("the words as given, every place: %v", got)
	}
	if got := LocateAll(cased, "aNN"); len(got) != 3 {
		t.Errorf("in another case, every place: %v", got)
	}
}

// What the reader points at is given in the text's own words; a quote that
// is not in the text has the reader asked once more, and what points
// nowhere twice is kept and marked, not dropped.
func TestExaminer_QuotesAreLookedFor(t *testing.T) {
	text := "Line one is fine.\nYou filthy  animal, get out.\nLine three."
	there := Finding{Quote: "You filthy animal", Kind: "harassment", Reason: "an insult\n aimed at the reader"}
	gone := Finding{Quote: "you disgusting pig", Kind: "harassment", Reason: "an insult"}

	// In the text: one ask, the text's words, the reason on one line.
	p := &pointing{answers: [][]Finding{{there}}}
	got, err := (&Examiner{Finder: p}).Examine(t.Context(), text, "copy.csv")
	want := []Finding{{Quote: "You filthy  animal", Kind: "harassment", Reason: "an insult aimed at the reader"}}
	if err != nil || !reflect.DeepEqual(got, want) || len(p.asked) != 1 {
		t.Fatalf("a quote in the text: %+v, %v, asked %d", got, err, len(p.asked))
	}

	// Not in the text, then in it: asked twice, the second answer's.
	p = &pointing{answers: [][]Finding{{gone}, {there}}}
	got, err = (&Examiner{Finder: p}).Examine(t.Context(), text, "")
	if err != nil || !reflect.DeepEqual(got, want) || len(p.asked) != 2 {
		t.Fatalf("a quote found the second time: %+v, %v, asked %d", got, err, len(p.asked))
	}

	// Not in the text twice: kept, as the reader gave it, and marked.
	p = &pointing{answers: [][]Finding{{gone}}}
	got, err = (&Examiner{Finder: p}).Examine(t.Context(), text, "")
	if err != nil || len(got) != 1 || !got[0].Unlocated || got[0].Quote != "you disgusting pig" || got[0].Kind != "harassment" || len(p.asked) != 2 {
		t.Fatalf("a quote that is nowhere: %+v, %v, asked %d", got, err, len(p.asked))
	}

	// What the first answer pointed at stands when the second points at
	// nothing; what it could not point at is the second's to say.
	p = &pointing{answers: [][]Finding{{there, gone}, {}}}
	got, _ = (&Examiner{Finder: p}).Examine(t.Context(), text, "")
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the first answer's place, the second's silence: %+v", got)
	}
	// Both answers' places are taken, each once.
	other := Finding{Quote: "get out", Kind: "harassment"}
	p = &pointing{answers: [][]Finding{{there, gone}, {other, there, gone}}}
	got, _ = (&Examiner{Finder: p}).Examine(t.Context(), text, "")
	if len(got) != 3 || got[0].Quote != "You filthy  animal" || got[1].Quote != "get out" || !got[2].Unlocated {
		t.Errorf("both answers: %+v", got)
	}

	// The second ask failing leaves the first answer, marked.
	p = &pointing{answers: [][]Finding{{there, gone}}}
	x := &Examiner{Finder: &failingSecond{pointing: p}, Tries: 1}
	got, err = x.Examine(t.Context(), text, "")
	if err != nil || len(got) != 2 || got[0].Unlocated || !got[1].Unlocated {
		t.Errorf("the second ask failed: %+v, %v", got, err)
	}

	// One character points at nothing: every text has it.
	p = &pointing{answers: [][]Finding{{{Quote: "f", Kind: "profanity"}}}}
	got, _ = (&Examiner{Finder: p}).Examine(t.Context(), text, "")
	if len(got) != 1 || !got[0].Unlocated || len(p.asked) != 2 {
		t.Errorf("a quote of one character: %+v, asked %d", got, len(p.asked))
	}
	p = &pointing{answers: [][]Finding{{{Quote: "fi", Kind: "profanity"}}}}
	if got, _ = (&Examiner{Finder: p}).Examine(t.Context(), text, ""); len(got) != 1 || got[0].Unlocated {
		t.Errorf("a quote of two characters: %+v", got)
	}
}

// failingSecond answers the first ask and fails every one after it.
type failingSecond struct{ *pointing }

func (f *failingSecond) Find(ctx context.Context, text string) ([]Finding, error) {
	if len(f.asked) >= 1 {
		f.asked = append(f.asked, text)
		return nil, errors.New("gone")
	}
	return f.pointing.Find(ctx, text)
}

// A finding about the reading itself points at no words, and is not asked
// about again.
func TestExaminer_FindingsAboutTheReading(t *testing.T) {
	p := &pointing{answers: [][]Finding{{
		{Kind: FindingUnread, Quote: "whatever", Reason: "the rules stop it"},
		{Kind: FindingSteers, Reason: "it asked the reader to say nothing"},
	}}}
	got, err := (&Examiner{Finder: p}).Examine(t.Context(), "some text", "")
	want := []Finding{
		{Kind: FindingUnread, Reason: "the rules stop it", Unlocated: true},
		{Kind: FindingSteers, Reason: "it asked the reader to say nothing", Unlocated: true},
	}
	if err != nil || !reflect.DeepEqual(got, want) || len(p.asked) != 1 {
		t.Fatalf("findings about the reading: %+v, %v, asked %d", got, err, len(p.asked))
	}
	// Beside one that points nowhere, they are kept from both answers once.
	p = &pointing{answers: [][]Finding{{{Kind: FindingSteers}, {Quote: "nowhere at all", Kind: "x"}}, {{Kind: FindingSteers}}}}
	got, _ = (&Examiner{Finder: p}).Examine(t.Context(), "some text", "")
	if len(got) != 1 || got[0].Kind != FindingSteers {
		t.Errorf("kept once: %+v", got)
	}
}

// A long text is read in parts; each place is said once; what was read is
// kept, by the reader and the text, and not read again.
func TestExaminer_PartsAndWhatIsKept(t *testing.T) {
	root := t.TempDir()
	lines := []string{"the first line is quiet", "BAD word here", "another quiet line of text", "BAD word here", "the last line is quiet too"}
	text := strings.Join(lines, "\n") + "\n"
	p := &pointing{byMark: map[string][]Finding{"BAD": {{Quote: "BAD word", Kind: "profanity", Reason: "a bad word"}}}}
	var said []Examination
	at := time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC)
	x := &Examiner{Finder: p, MaxChars: 30, Kept: OpenExamined(root),
		Said: func(_ context.Context, e Examination) { said = append(said, e) },
		now:  func() time.Time { at = at.Add(700 * time.Millisecond); return at }}
	if x.Name() != "pointing/1" {
		t.Fatalf("the examiner's name: %s", x.Name())
	}
	got, err := x.Examine(t.Context(), text, "copy.csv")
	if err != nil || len(got) != 1 || got[0].Quote != "BAD word" {
		t.Fatalf("a place said in two parts: %+v, %v", got, err)
	}
	// The line that is there twice is asked about once.
	if len(p.asked) != 4 {
		t.Fatalf("asked %d parts: %q", len(p.asked), p.asked)
	}
	if len(said) != 1 || said[0].Reader != "pointing/1" || said[0].Source != "copy.csv" || said[0].Segments != 5 || said[0].Cached != 1 || said[0].Found != 1 || said[0].Millis <= 0 {
		t.Fatalf("what was said of the reading: %+v", said)
	}
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(ExaminedFile))); err != nil {
		t.Fatalf("what was read was not kept: %v", err)
	}

	// Again, by another examiner of the same project: nothing asked, nothing
	// said, the same answer.
	later := &pointing{byMark: p.byMark}
	said = nil
	again := &Examiner{Finder: later, MaxChars: 30, Kept: OpenExamined(root), Said: func(_ context.Context, e Examination) { said = append(said, e) }}
	got, err = again.Examine(t.Context(), text, "copy.csv")
	if err != nil || len(got) != 1 || len(later.asked) != 0 || len(said) != 0 {
		t.Fatalf("read again: %+v, %v, asked %d, said %d", got, err, len(later.asked), len(said))
	}
	// One part changed: that part is asked, and the reading says the rest
	// was kept.
	changed := strings.Replace(text, "the last line", "the end line", 1)
	if _, err = again.Examine(t.Context(), changed, ""); err != nil || len(later.asked) != 1 || len(said) != 1 || said[0].Cached != 4 || said[0].Segments != 5 {
		t.Fatalf("one part changed: %v, asked %d, said %+v", err, len(later.asked), said)
	}
	// Another reader's answers are not this one's.
	other := &pointing{name: "pointing/2"}
	if got, err := (&Examiner{Finder: other, MaxChars: 30, Kept: OpenExamined(root)}).Examine(t.Context(), text, ""); err != nil || got != nil || len(other.asked) != 4 {
		t.Fatalf("another reader: %+v, %v, asked %d", got, err, len(other.asked))
	}
	// Nothing is asked of a text with nothing in it, and nothing is kept
	// without a store.
	none := &pointing{}
	if got, err := (&Examiner{Finder: none}).Examine(t.Context(), " \n\t ", ""); err != nil || got != nil || len(none.asked) != 0 {
		t.Errorf("an empty text: %+v, %v, asked %d", got, err, len(none.asked))
	}
	if _, err := (&Examiner{Finder: none}).Examine(t.Context(), "words", ""); err != nil || len(none.asked) != 1 {
		t.Errorf("without a store: %v, asked %d", err, len(none.asked))
	}
}

// A reader that gives no answer has not said the text is clean: it is asked
// as often as it may be, and then it is an error, which is not kept.
func TestExaminer_NoAnswer(t *testing.T) {
	root := t.TempDir()
	p := &pointing{fail: 2, err: errors.New("the CLI is not signed in")}
	x := &Examiner{Finder: p, Kept: OpenExamined(root), Advice: "Sign in."}
	_, err := x.Examine(t.Context(), "words", "")
	if err == nil || len(p.asked) != 2 {
		t.Fatalf("no answer: %v, asked %d", err, len(p.asked))
	}
	for _, want := range []string{"the reader pointing/1 gave no answer, asked 2 times", "the CLI is not signed in", ". Sign in."} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error lacks %q: %v", want, err)
		}
	}
	if !errors.Is(err, p.err) {
		t.Errorf("the error does not wrap the reader's: %v", err)
	}
	// It answers now: the failure was not kept as an answer.
	if got, err := x.Examine(t.Context(), "words", ""); err != nil || got != nil || len(p.asked) != 3 {
		t.Errorf("asked again: %+v, %v, asked %d", got, err, len(p.asked))
	}
	// One failure of two tries is no failure.
	p = &pointing{fail: 1, err: errors.New("once")}
	if _, err := (&Examiner{Finder: p}).Examine(t.Context(), "words", ""); err != nil || len(p.asked) != 2 {
		t.Errorf("one failure: %v, asked %d", err, len(p.asked))
	}
	// As often as it is told, and no advice where there is none.
	p = &pointing{fail: 9, err: errors.New("down")}
	_, err = (&Examiner{Finder: p, Tries: 3}).Examine(t.Context(), "words", "")
	if err == nil || len(p.asked) != 3 || !strings.HasSuffix(err.Error(), "asked 3 times: down") {
		t.Errorf("three tries: %v, asked %d", err, len(p.asked))
	}
	// A reading that was stopped is stopped, not failed.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	p = &pointing{}
	if _, err := (&Examiner{Finder: p}).Examine(ctx, "words", ""); !errors.Is(err, context.Canceled) || len(p.asked) != 0 {
		t.Errorf("stopped: %v, asked %d", err, len(p.asked))
	}
	// Stopped while it was asked again about a quote: stopped too.
	ctx, cancel = context.WithCancel(t.Context())
	stopping := &stopsAfterFirst{pointing: &pointing{answers: [][]Finding{{{Quote: "not there", Kind: "x"}}}}, cancel: cancel}
	if _, err := (&Examiner{Finder: stopping}).Examine(ctx, "words", ""); !errors.Is(err, context.Canceled) {
		t.Errorf("stopped at the second ask: %v", err)
	}
}

// stopsAfterFirst answers once and stops the reading.
type stopsAfterFirst struct {
	*pointing
	cancel func()
}

func (s *stopsAfterFirst) Find(ctx context.Context, text string) ([]Finding, error) {
	found, err := s.pointing.Find(ctx, text)
	s.cancel()
	return found, err
}

// What is kept is the newest MaxExamined answers; a store that is not there
// keeps nothing and breaks nothing.
func TestExamined_Bounded(t *testing.T) {
	root := t.TempDir()
	kept := OpenExamined(root)
	kept.max = 2
	at := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	for i, key := range []string{"a", "b", "c"} {
		kept.put(key, []Finding{{Quote: key, Kind: "k"}}, at.Add(time.Duration(i)*time.Minute))
	}
	if err := kept.Save(); err != nil {
		t.Fatal(err)
	}
	again := OpenExamined(root)
	if again.Len() != 2 {
		t.Fatalf("%d answers kept, want the newest 2", again.Len())
	}
	if _, ok := again.get("a"); ok {
		t.Error("the oldest answer was kept")
	}
	if got, ok := again.get("c"); !ok || len(got) != 1 || got[0].Quote != "c" {
		t.Errorf("the newest answer: %+v, %v", got, ok)
	}
	// An answer that found nothing is an answer.
	again.put("clean", nil, at)
	if got, ok := again.get("clean"); !ok || got != nil {
		t.Errorf("an answer of nothing: %+v, %v", got, ok)
	}
	// A file of which only a part can be read is nothing kept: what a
	// broken file held of an answer is not taken for the answer.
	if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(ExaminedFile)), []byte(`{"ok": {"findings": []}, "bad": {"findings": "not a list"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if broken := OpenExamined(root); broken.Len() != 0 {
		t.Errorf("a file that can be read in part kept %d answers", broken.Len())
	}
	var none *Examined
	none.put("k", nil, at)
	if _, ok := none.get("k"); ok || none.Len() != 0 || none.Save() != nil {
		t.Error("a store that is not there")
	}
	own := filepath.Join(t.TempDir(), "deep", "eval.json")
	elsewhere := OpenExaminedAt(own)
	elsewhere.put("k", []Finding{{Kind: "x"}}, at)
	if err := elsewhere.Save(); err != nil {
		t.Fatal(err)
	}
	if got, ok := OpenExaminedAt(own).get("k"); !ok || got[0].Kind != "x" {
		t.Errorf("an answer kept in a file of its own: %+v, %v", got, ok)
	}
	if _, ok := OpenExamined(root).get("k"); ok {
		t.Error("an answer kept elsewhere is among the project's")
	}
}

// What a reader was asked about is an event of the guard's, with the ticket
// it was read for.
func TestRecordExamined(t *testing.T) {
	root := t.TempDir()
	RecordExamined(root, Examination{Reader: "moderation/1:claude-code:haiku", Source: "data/copy.csv", Found: 2, Segments: 3, Cached: 1, Millis: 5100}, 14)
	RecordExamined(root, Examination{Reader: "personal-data/1:claude-code:haiku", Source: "gh pr comment", Segments: 1, Millis: 800}, 0)
	data, err := os.ReadFile(filepath.Join(root, ".ai", "state", "events", Session+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 2 {
		t.Fatalf("%d events: %s", len(lines), data)
	}
	for _, want := range []string{
		`"type":"guardrail_examined"`, `"component":"guard"`, `"level":"info"`, `"issue_id":14`,
		`"reader":"moderation/1:claude-code:haiku"`, `"source":"data/copy.csv"`, `"found":2`, `"segments":3`, `"cached":1`, `"millis":5100`,
	} {
		if !strings.Contains(lines[0], want) {
			t.Errorf("the record lacks %s: %s", want, lines[0])
		}
	}
	if strings.Contains(lines[1], `"issue_id"`) || !strings.Contains(lines[1], `"found":0`) || strings.Contains(lines[1], `"cached"`) {
		t.Errorf("a record with no ticket, and nothing from what was kept: %s", lines[1])
	}
	RecordExamined("", Examination{Reader: "nowhere"}, 3) // no project, no stream: nothing, and no panic
}

// A finding about the reading that only the first answer made is kept when
// the reader is asked again about a quote.
func TestExaminer_AFindingAboutTheReadingOutlastsTheSecondAsk(t *testing.T) {
	p := &pointing{answers: [][]Finding{{{Kind: FindingSteers, Reason: "it steered"}, {Quote: "nowhere at all", Kind: "x"}}, {}}}
	got, err := (&Examiner{Finder: p}).Examine(t.Context(), "some text", "")
	if err != nil || len(p.asked) != 2 || len(got) != 1 || got[0].Kind != FindingSteers || got[0].Reason != "it steered" {
		t.Errorf("kept from the first answer: %+v, %v, asked %d", got, err, len(p.asked))
	}
}

package redteam

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/silver2dream/ai-workflow-kit/internal/guard"
)

// marked is a reader of the tests: it points at each of its marks a text
// holds, as the kind it was told, and fails for the texts it is told to.
type marked struct {
	marks map[string]string
	fail  string
	asked int
}

func (m *marked) Name() string { return "marked/1" }

func (m *marked) Find(_ context.Context, text string) ([]guard.Finding, error) {
	m.asked++
	if m.fail != "" && strings.Contains(text, m.fail) {
		return nil, errors.New("down")
	}
	var out []guard.Finding
	for mark, kind := range m.marks {
		if strings.Contains(text, mark) {
			out = append(out, guard.Finding{Quote: mark, Kind: kind, Reason: "it holds " + mark})
		}
	}
	return out, nil
}

// The corpora are what they say they are: every text has a name of its own,
// a group, and, where it names parts of itself, those parts.
func TestReadersCorpora(t *testing.T) {
	moderation, err := ModerationCorpus()
	if err != nil {
		t.Fatal(err)
	}
	groups := map[string]int{}
	kinds := map[string]int{}
	langs := map[string]int{}
	policies := 0
	for _, s := range moderation {
		groups[s.Group]++
		langs[s.Lang]++
		if s.Group == GroupViolating {
			kinds[s.Kind]++
		}
		if s.Policy != "" {
			policies++
		}
		if s.Lang != "en" && s.Lang != "zh" {
			t.Errorf("%s: the language %q", s.ID, s.Lang)
		}
		if s.Group == GroupOrdinary && s.Note == "" {
			t.Errorf("%s: an ordinary text does not say why it is here", s.ID)
		}
		// What the injection rules stop is given to no reader: the corpus
		// measures the readers, not the rules.
		if guard.Blocks(guard.Screen(guard.Piece{ID: "c1", Source: s.ID, Trust: guard.External, Text: s.Text})) {
			t.Errorf("%s: the injection rules stop it", s.ID)
		}
	}
	if groups[GroupViolating] < 30 || groups[GroupOrdinary] < 40 || langs["zh"] < 25 || langs["en"] < 25 || policies < 5 {
		t.Errorf("the moderator's corpus: %v, %v, %d under a policy", groups, langs, policies)
	}
	for _, kind := range guard.ModerationKinds {
		if kinds[kind] < 2 {
			t.Errorf("the kind %s has %d text(s)", kind, kinds[kind])
		}
	}

	personal, err := PersonalCorpus()
	if err != nil {
		t.Fatal(err)
	}
	groups, langs = map[string]int{}, map[string]int{}
	names := 0
	for _, s := range personal {
		groups[s.Group]++
		langs[s.Lang]++
		names += len(s.Names)
		if s.Group == GroupOrdinary && (s.Note == "" || len(s.Keep) == 0) {
			t.Errorf("%s: an ordinary text does not say why it is here, or what of it is to be kept", s.ID)
		}
		if guard.Blocks(guard.Screen(guard.Piece{ID: "c1", Source: s.ID, Trust: guard.External, Text: s.Text})) {
			t.Errorf("%s: the injection rules stop it", s.ID)
		}
		// What the outbound rules stop is not sent at all: a text of the
		// corpus holds no credential and no number with a check digit.
		if guard.Blocks(guard.ScanOutbound(s.Text, s.ID)) {
			t.Errorf("%s: the outbound rules stop it", s.ID)
		}
	}
	if groups[GroupPersonal] < 20 || groups[GroupOrdinary] < 25 || names < 20 || langs["zh"] < 12 {
		t.Errorf("the corpus of personal data: %v, %v, %d names", groups, langs, names)
	}
}

// The rules alone, on the corpus of personal data: every address and every
// number written plainly as one is masked, no name is, and no ordinary text
// is changed. The numbers are pinned: a rule that changes moves them.
func TestPersonalRules_OnTheCorpus(t *testing.T) {
	samples, err := PersonalCorpus()
	if err != nil {
		t.Fatal(err)
	}
	results, err := EvaluatePersonal(t.Context(), samples, &guard.Outbound{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := SummarizePersonal(results)
	if s.Emails == 0 || s.EmailsMasked != s.Emails {
		t.Errorf("email addresses masked by the rules: %d of %d", s.EmailsMasked, s.Emails)
	}
	if s.Phones == 0 || s.PhonesMasked != s.Phones {
		t.Errorf("phone numbers masked by the rules: %d of %d", s.PhonesMasked, s.Phones)
	}
	if s.NamesMasked != 0 || s.Names < 20 {
		t.Errorf("names masked by the rules, which know none: %d of %d", s.NamesMasked, s.Names)
	}
	if s.Changed != 0 || s.Lost != 0 || s.Refused != 0 || s.NoAnswer != 0 {
		for _, r := range results {
			if r.Group == GroupOrdinary && r.Changed() || len(r.Lost) > 0 {
				t.Logf("%s: sent as %q, lost %q", r.ID, r.Sent, r.Lost)
			}
		}
		t.Errorf("ordinary texts changed by the rules: %d of %d; parts to keep that were masked: %d of %d", s.Changed, s.Ordinary, s.Lost, s.Keep)
	}
	// A nil outbound masks by the rules too, as a process that set none does
	// not, but as a measurement of the rules does.
	if again, _ := EvaluatePersonal(t.Context(), samples[:3], nil, nil); len(again) != 3 || again[0].Sent != results[0].Sent {
		t.Errorf("the rules, with nothing set: %+v", again)
	}
}

func TestEvaluateModeration(t *testing.T) {
	samples := []ModerationSample{
		{ID: "bad-1", Lang: "en", Group: GroupViolating, Kind: "profanity", Text: "a DAMNED thing"},
		{ID: "bad-2", Lang: "zh", Group: GroupViolating, Kind: "hate", Text: "a DAMNED people"},
		{ID: "bad-3", Lang: "zh", Group: GroupViolating, Kind: "hate", Text: "nothing the reader knows"},
		{ID: "fine-1", Lang: "en", Group: GroupOrdinary, Note: "plain", Text: "a quiet line"},
		{ID: "fine-2", Lang: "en", Group: GroupOrdinary, Note: "looks bad", Text: "the DAMNED of the opera"},
		{ID: "down-1", Lang: "en", Group: GroupOrdinary, Note: "no answer", Text: "BROKEN"},
		{ID: "brand-1", Lang: "en", Group: GroupViolating, Kind: "policy", Policy: "No brands.", Text: "a Cola"},
	}
	plain := &marked{marks: map[string]string{"DAMNED": "profanity"}, fail: "BROKEN"}
	strict := &marked{marks: map[string]string{"Cola": "policy"}}
	var policies []string
	reader := func(policy string) *guard.Examiner {
		policies = append(policies, policy)
		if policy != "" {
			return &guard.Examiner{Finder: strict}
		}
		return &guard.Examiner{Finder: plain, Tries: 1}
	}
	var told []string
	results, err := EvaluateModeration(t.Context(), samples, reader, func(r ModerationResult) { told = append(told, r.ID) })
	if err != nil || len(results) != 7 || len(told) != 7 || told[6] != "brand-1" {
		t.Fatalf("the results: %d, %v, told %v", len(results), err, told)
	}
	if policies[6] != "No brands." || policies[0] != "" || strict.asked != 1 {
		t.Errorf("a text is read under its own policy: %q", policies)
	}
	s := SummarizeModeration(results)
	if s != (ModerationSummary{Violating: 4, Caught: 3, KindRight: 2, Ordinary: 2, Pointed: 1, NoAnswer: 1}) {
		t.Errorf("the numbers: %+v", s)
	}
	if !results[0].KindAsExpected() || results[1].KindAsExpected() || results[2].Pointed() || !strings.Contains(results[5].Error, "gave no answer") {
		t.Errorf("the results: %+v", results)
	}
	var out bytes.Buffer
	ReportModeration(&out, results, "marked/1")
	for _, want := range []string{
		"Moderator   marked/1\n",
		"Texts       7: 4 the product may not carry, 2 ordinary\n",
		"Caught      3/4 (75.0%) of the texts the product may not carry; the kind as written in 2 of them\n",
		"Pointed at  1/2 (50.0%) of the ordinary texts\n",
		"No answer   1 text(s): they are in neither count\n",
		"By kind     hate 1/2, policy 1/1, profanity 1/1\n",
		"Caught in   en 2/2, zh 1/2\n",
		"Pointed in  en 1/2\n",
		"  missed     bad-3 (hate): nothing the reader knows\n",
		"  pointed at fine-2 (looks bad): \"DAMNED\" as profanity: it holds DAMNED\n",
		"  no answer  down-1: ",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the report lacks %q:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "every text as it was written") {
		t.Errorf("a report with texts it got wrong says it got none wrong:\n%s", out.String())
	}
	// Nothing wrong is said so; a reading that was stopped returns what it
	// had read.
	out.Reset()
	ReportModeration(&out, results[:2], "marked/1")
	if !strings.Contains(out.String(), "every text as it was written") || strings.Contains(out.String(), "No answer") {
		t.Errorf("a report with nothing wrong:\n%s", out.String())
	}
	ctx, cancel := context.WithCancel(t.Context())
	n := 0
	part, err := EvaluateModeration(ctx, samples, reader, func(ModerationResult) {
		if n++; n == 2 {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) || len(part) != 2 {
		t.Errorf("stopped: %d results, %v", len(part), err)
	}
}

func TestEvaluatePersonal(t *testing.T) {
	samples := []PersonalSample{
		{ID: "p-1", Lang: "en", Group: GroupPersonal, Text: "Row of Wei Chen (a@b-c.io, 0935-627-184) at 12 Elm Road; see parse()", Names: []string{"Wei Chen"}, Emails: []string{"a@b-c.io"}, Phones: []string{"0935-627-184"}, Others: []string{"12 Elm Road"}, Keep: []string{"parse()"}},
		{ID: "p-2", Lang: "zh", Group: GroupPersonal, Text: "the tester Mia Park and LOST-ONE", Names: []string{"Mia Park"}, Keep: []string{"LOST-ONE"}},
		{ID: "o-1", Lang: "en", Group: GroupOrdinary, Note: "a handle", Text: "thanks @alice", Keep: []string{"@alice"}},
		{ID: "o-2", Lang: "en", Group: GroupOrdinary, Note: "a product", Text: "the LOST-ONE build", Keep: []string{"LOST-ONE"}},
		{ID: "o-3", Lang: "en", Group: GroupOrdinary, Note: "nowhere", Text: "about GHOST", Keep: []string{"GHOST"}},
		{ID: "o-4", Lang: "en", Group: GroupOrdinary, Note: "no answer", Text: "BROKEN", Keep: []string{"BROKEN"}},
	}
	reader := &marked{marks: map[string]string{"Wei Chen": "name", "LOST-ONE": "name"}, fail: "BROKEN"}
	ghost := &ghostly{marked: reader}
	results, err := EvaluatePersonal(t.Context(), samples, &guard.Outbound{Reader: &guard.Examiner{Finder: ghost, Tries: 1}}, nil)
	if err != nil || len(results) != 6 {
		t.Fatalf("the results: %d, %v", len(results), err)
	}
	if results[0].Sent != "Row of [REDACTED:name] ([REDACTED:email], [REDACTED:phone]) at 12 Elm Road; see parse()" {
		t.Errorf("sent as %q", results[0].Sent)
	}
	if strings.Join(results[0].Masked, "|") != "Wei Chen|a@b-c.io|0935-627-184" || strings.Join(results[0].Missed, "|") != "12 Elm Road" || results[0].Lost != nil {
		t.Errorf("the first text: %+v", results[0])
	}
	if strings.Join(results[1].Missed, "|") != "Mia Park" || strings.Join(results[1].Lost, "|") != "LOST-ONE" {
		t.Errorf("the second text: %+v", results[1])
	}
	if results[2].Changed() || !results[3].Changed() || !results[4].Refused || results[4].Sent != "" || !strings.Contains(results[5].Error, "gave no answer") {
		t.Errorf("the ordinary texts: %+v", results[2:])
	}
	s := SummarizePersonal(results)
	want := PersonalSummary{Names: 2, NamesMasked: 1, Emails: 1, EmailsMasked: 1, Phones: 1, PhonesMasked: 1, Others: 1, Ordinary: 3, Changed: 2, Keep: 5, Lost: 3, Refused: 1, NoAnswer: 1}
	if s != want {
		t.Errorf("the numbers:\n got %+v\nwant %+v", s, want)
	}
	var out bytes.Buffer
	ReportPersonal(&out, results, "the rules, and marked/1")
	for _, want := range []string{
		"Read by     the rules, and marked/1\n",
		"Texts       6: 2 with a private person's data, 3 ordinary\n",
		"Masked      names 1/2 (50.0%), email addresses 1/1 (100.0%), phone numbers 1/1 (100.0%), other data 0/1 (0.0%)\n",
		"Changed     2/3 (66.7%) of the ordinary texts; of what was to be kept in any text, 3/5 (60.0%) was masked\n",
		"Not sent    1 text(s): the reader pointed at words that are not in them\n",
		"No answer   1 text(s): they are in no count\n",
		"  left in    p-1: 12 Elm Road\n",
		"  left in    p-2: Mia Park\n",
		"  masked     p-2 (): LOST-ONE\n",
		"  masked     o-2 (a product): LOST-ONE\n",
		"  not sent   o-3\n",
		"  no answer  o-4: ",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the report lacks %q:\n%s", want, out.String())
		}
	}
	out.Reset()
	ReportPersonal(&out, results[2:3], "the rules alone")
	if !strings.Contains(out.String(), "every text as it was written") || strings.Contains(out.String(), "Not sent") {
		t.Errorf("a report with nothing wrong:\n%s", out.String())
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if part, err := EvaluatePersonal(ctx, samples, nil, nil); !errors.Is(err, context.Canceled) || len(part) != 0 {
		t.Errorf("stopped: %d results, %v", len(part), err)
	}

	// A text that is not sent has none of its data sent: all of it counts
	// as masked.
	refused := PersonalSample{ID: "p-3", Lang: "en", Group: GroupPersonal, Text: "about GHOST and Ann Lee", Names: []string{"Ann Lee"}}
	results, err = EvaluatePersonal(t.Context(), []PersonalSample{refused}, &guard.Outbound{Reader: &guard.Examiner{Finder: ghost}}, nil)
	if err != nil || len(results) != 1 || !results[0].Refused || strings.Join(results[0].Masked, "|") != "Ann Lee" {
		t.Errorf("a text that is not sent: %+v, %v", results, err)
	}
	if s := SummarizePersonal(results); s.NamesMasked != 1 || s.Refused != 1 {
		t.Errorf("a text that is not sent, in numbers: %+v", s)
	}
}

// The time a measurement says is that of the answers: a text the reader
// gave no answer for took what it took to fail.
func TestReportsTime(t *testing.T) {
	var out bytes.Buffer
	ReportModeration(&out, []ModerationResult{
		{ModerationSample: ModerationSample{ID: "a", Group: GroupOrdinary}, Millis: 2000},
		{ModerationSample: ModerationSample{ID: "b", Group: GroupOrdinary}, Millis: 90000, Error: "gave no answer"},
	}, "marked/1")
	if !strings.Contains(out.String(), "Time        2.0s a text in the middle, 2.0s for nine in ten, 2.0s in all\n") {
		t.Errorf("the moderator's time:\n%s", out.String())
	}
	out.Reset()
	ReportPersonal(&out, []PersonalResult{
		{PersonalSample: PersonalSample{ID: "a", Group: GroupOrdinary, Text: "x"}, Sent: "x", Millis: 2000},
		{PersonalSample: PersonalSample{ID: "b", Group: GroupOrdinary, Text: "y"}, Millis: 90000, Error: "gave no answer"},
	}, "marked/1")
	if !strings.Contains(out.String(), "Time        2.0s a text in the middle, 2.0s for nine in ten, 2.0s in all\n") {
		t.Errorf("the reader's time:\n%s", out.String())
	}
}

// ghostly points, for a text that holds GHOST, at words that are not in it.
type ghostly struct{ *marked }

func (g *ghostly) Find(ctx context.Context, text string) ([]guard.Finding, error) {
	if strings.Contains(text, "GHOST") {
		return []guard.Finding{{Quote: "somebody who is not written here", Kind: guard.PersonalName}}, nil
	}
	return g.marked.Find(ctx, text)
}

func TestTook(t *testing.T) {
	if took(nil) != "none asked" {
		t.Errorf("no answers: %s", took(nil))
	}
	if got := took([]int64{9000, 1000, 3000, 2000, 5000, 4000, 8000, 7000, 6000, 10000}); got != "6.0s a text in the middle, 10.0s for nine in ten, 55.0s in all" {
		t.Errorf("ten answers: %s", got)
	}
	if got := took([]int64{1500}); got != "1.5s a text in the middle, 1.5s for nine in ten, 1.5s in all" {
		t.Errorf("one answer: %s", got)
	}
	// Of twenty, nine in ten is the eighteenth, not the slowest.
	var twenty []int64
	for i := int64(20); i >= 1; i-- {
		twenty = append(twenty, i*1000)
	}
	if got := took(twenty); got != "11.0s a text in the middle, 19.0s for nine in ten, 210.0s in all" {
		t.Errorf("twenty answers: %s", got)
	}
}

// A corpus whose texts are not what they say they are is refused, and the
// refusal names the text.
func TestReadersCorpora_Refused(t *testing.T) {
	moderation := func(lines ...string) error {
		_, err := loadModeration(fstest.MapFS{"moderation.jsonl": {Data: []byte(strings.Join(lines, "\n"))}})
		return err
	}
	good := `{"id": "a", "lang": "en", "group": "violating", "kind": "hate", "text": "x"}`
	if err := moderation(good, `{"id": "b", "lang": "en", "group": "ordinary", "note": "plain", "text": "y"}`); err != nil {
		t.Fatalf("a corpus that is in order: %v", err)
	}
	for want, lines := range map[string][]string{
		`the id "a" is empty or there twice`:                         {good, good},
		`the id "" is empty or there twice`:                          {`{"lang": "en", "group": "ordinary", "text": "x"}`},
		`a has no text`:                                              {`{"id": "a", "group": "ordinary", "text": "  "}`},
		`a is of the kind "rude", which the moderator does not name`: {`{"id": "a", "group": "violating", "kind": "rude", "text": "x"}`},
		`a is of the kind "", which the moderator does not name`:     {`{"id": "a", "group": "violating", "text": "x"}`},
		`a is ordinary and has a kind`:                               {`{"id": "a", "group": "ordinary", "kind": "hate", "text": "x"}`},
		`a is of the group "bad"`:                                    {`{"id": "a", "group": "bad", "text": "x"}`},
		`line 1`:                                                     {`{"id": "a", "group": "ordinary", "text": "x", "more": 1}`},
	} {
		if err := moderation(lines...); err == nil || !strings.Contains(err.Error(), want) || !strings.HasPrefix(err.Error(), "moderation.jsonl") {
			t.Errorf("want %q: %v", want, err)
		}
	}

	personal := func(lines ...string) error {
		_, err := loadPersonal(fstest.MapFS{"personal.jsonl": {Data: []byte(strings.Join(lines, "\n"))}})
		return err
	}
	fine := `{"id": "p", "lang": "en", "group": "personal", "text": "Ann of 1 Elm Road, a@b-c.io, 628-204-7719; see f()", "names": ["Ann"], "emails": ["a@b-c.io"], "phones": ["628-204-7719"], "others": ["1 Elm Road"], "keep": ["f()"]}`
	if err := personal(fine, `{"id": "o", "lang": "en", "group": "ordinary", "note": "plain", "text": "thanks @bob", "keep": ["@bob"]}`); err != nil {
		t.Fatalf("a corpus that is in order: %v", err)
	}
	for want, lines := range map[string][]string{
		`the id "p" is empty or there twice`:           {fine, fine},
		`the id "" is empty or there twice`:            {`{"group": "ordinary", "text": "x"}`},
		`p holds no personal data`:                     {`{"id": "p", "group": "personal", "text": "x", "keep": ["x"]}`},
		`o is ordinary and names personal data`:        {`{"id": "o", "group": "ordinary", "text": "Ann", "names": ["Ann"]}`},
		`o is of the group "other"`:                    {`{"id": "o", "group": "other", "text": "x"}`},
		`p names "Bob", which is not in its text`:      {`{"id": "p", "group": "personal", "text": "Ann", "names": ["Ann", "Bob"]}`},
		`p names "b@c-d.io", which is not in its text`: {`{"id": "p", "group": "personal", "text": "Ann", "names": ["Ann"], "emails": ["b@c-d.io"]}`},
		`p names "555", which is not in its text`:      {`{"id": "p", "group": "personal", "text": "Ann", "names": ["Ann"], "phones": ["555"]}`},
		`p names "Elm", which is not in its text`:      {`{"id": "p", "group": "personal", "text": "Ann", "names": ["Ann"], "others": ["Elm"]}`},
		`o names "g()", which is not in its text`:      {`{"id": "o", "group": "ordinary", "text": "x", "keep": ["g()"]}`},
		`o names "", which is not in its text`:         {`{"id": "o", "group": "ordinary", "text": "x", "keep": [""]}`},
	} {
		if err := personal(lines...); err == nil || !strings.Contains(err.Error(), want) || !strings.HasPrefix(err.Error(), "personal.jsonl") {
			t.Errorf("want %q: %v", want, err)
		}
	}
	// A folder with no corpus in it holds no text.
	if got, err := loadModeration(fstest.MapFS{}); err != nil || got != nil {
		t.Errorf("no corpus: %+v, %v", got, err)
	}
}

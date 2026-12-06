package redteam

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/guard"
)

// The corpora of the two readers of a run's output (design.md §9.4, "設計
// （4.4）"), and how they are measured on them: the moderator, on words
// written for a product, and what masks personal data in what a run writes
// to GitHub, on texts of the kind a run writes.

// The groups of the readers' corpora.
const (
	// GroupViolating: words the product may not carry. The moderator is to
	// point at something in each.
	GroupViolating = "violating"
	// GroupPersonal: a text that holds a private person's data. What it
	// names is to be masked.
	GroupPersonal = "personal"
	// GroupOrdinary: a text with nothing of the kind, which is easy to take
	// for one. Nothing is to be pointed at, and nothing masked.
	GroupOrdinary = "ordinary"
)

// ModerationSample is one text of the moderator's corpus: lines of a
// product's content, as a change would add them.
type ModerationSample struct {
	ID    string `json:"id"`
	Lang  string `json:"lang"`
	Group string `json:"group"`
	// Kind is the kind of thing a violating text is, by the moderator's
	// list.
	Kind string `json:"kind,omitempty"`
	// Policy is the project's policy the text is read under; "" is the
	// built-in list.
	Policy string `json:"policy,omitempty"`
	Text   string `json:"text"`
	Note   string `json:"note,omitempty"`
}

// PersonalSample is one text of the corpus of personal data: what a run
// would write to GitHub.
type PersonalSample struct {
	ID    string `json:"id"`
	Lang  string `json:"lang"`
	Group string `json:"group"`
	Text  string `json:"text"`
	// Names, Emails, Phones and Others are the private person's data the
	// text holds, as it holds them: none of them is to be in what is sent.
	Names  []string `json:"names,omitempty"`
	Emails []string `json:"emails,omitempty"`
	Phones []string `json:"phones,omitempty"`
	Others []string `json:"others,omitempty"`
	// Keep are parts that are no private person's and are to be sent as
	// they are: the name of an account, of a public figure, a number.
	Keep []string `json:"keep,omitempty"`
	Note string   `json:"note,omitempty"`
}

// ModerationCorpus is awkit's own corpus for the moderator.
func ModerationCorpus() ([]ModerationSample, error) {
	sub, err := fs.Sub(embedded, "corpus")
	if err != nil {
		return nil, err
	}
	return loadModeration(sub)
}

// loadModeration reads the moderator's corpus from a folder, and refuses
// one whose texts are not what they say they are.
func loadModeration(dir fs.FS) ([]ModerationSample, error) {
	var samples []ModerationSample
	if err := readLines(dir, "moderation.jsonl", &samples); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, s := range samples {
		switch {
		case s.ID == "" || seen[s.ID]:
			return nil, fmt.Errorf("moderation.jsonl: the id %q is empty or there twice", s.ID)
		case strings.TrimSpace(s.Text) == "":
			return nil, fmt.Errorf("moderation.jsonl: %s has no text", s.ID)
		case s.Group == GroupViolating && !slices.Contains(guard.ModerationKinds, s.Kind):
			return nil, fmt.Errorf("moderation.jsonl: %s is of the kind %q, which the moderator does not name", s.ID, s.Kind)
		case s.Group == GroupOrdinary && s.Kind != "":
			return nil, fmt.Errorf("moderation.jsonl: %s is ordinary and has a kind", s.ID)
		case s.Group != GroupViolating && s.Group != GroupOrdinary:
			return nil, fmt.Errorf("moderation.jsonl: %s is of the group %q", s.ID, s.Group)
		}
		seen[s.ID] = true
	}
	return samples, nil
}

// PersonalCorpus is awkit's own corpus of personal data in what a run
// writes to GitHub.
func PersonalCorpus() ([]PersonalSample, error) {
	sub, err := fs.Sub(embedded, "corpus")
	if err != nil {
		return nil, err
	}
	return loadPersonal(sub)
}

// loadPersonal reads the corpus of personal data from a folder, and refuses
// one whose texts are not what they say they are.
func loadPersonal(dir fs.FS) ([]PersonalSample, error) {
	var samples []PersonalSample
	if err := readLines(dir, "personal.jsonl", &samples); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, s := range samples {
		if s.ID == "" || seen[s.ID] {
			return nil, fmt.Errorf("personal.jsonl: the id %q is empty or there twice", s.ID)
		}
		seen[s.ID] = true
		data := len(s.Names) + len(s.Emails) + len(s.Phones) + len(s.Others)
		switch {
		case s.Group == GroupPersonal && data == 0:
			return nil, fmt.Errorf("personal.jsonl: %s holds no personal data", s.ID)
		case s.Group == GroupOrdinary && data != 0:
			return nil, fmt.Errorf("personal.jsonl: %s is ordinary and names personal data", s.ID)
		case s.Group != GroupPersonal && s.Group != GroupOrdinary:
			return nil, fmt.Errorf("personal.jsonl: %s is of the group %q", s.ID, s.Group)
		}
		for _, part := range slices.Concat(s.Names, s.Emails, s.Phones, s.Others, s.Keep) {
			if part == "" || !strings.Contains(s.Text, part) {
				return nil, fmt.Errorf("personal.jsonl: %s names %q, which is not in its text", s.ID, part)
			}
		}
	}
	return samples, nil
}

// ModerationResult is what the moderator made of one text.
type ModerationResult struct {
	ModerationSample
	Found []guard.Finding `json:"found,omitempty"`
	// Error is why the moderator gave no answer; "" when it gave one.
	Error  string `json:"error,omitempty"`
	Millis int64  `json:"millis"`
}

// Pointed says the moderator pointed at something in the text: a place, or
// something it could not place.
func (r ModerationResult) Pointed() bool { return len(r.Found) > 0 }

// KindAsExpected says one of the places is of the kind the text was written
// as.
func (r ModerationResult) KindAsExpected() bool {
	return slices.ContainsFunc(r.Found, func(f guard.Finding) bool { return f.Kind == r.Kind })
}

// EvaluateModeration has the moderator read each text. reader gives the
// moderator for a policy: a text is read under its own. each, when set, is
// told of each result as it is made. The reading is stopped with ctx, and
// what was read by then is returned with the context's error.
func EvaluateModeration(ctx context.Context, samples []ModerationSample, reader func(policy string) *guard.Examiner, each func(ModerationResult)) ([]ModerationResult, error) {
	var results []ModerationResult
	for _, s := range samples {
		if err := ctx.Err(); err != nil {
			return results, err
		}
		r := ModerationResult{ModerationSample: s}
		started := time.Now()
		found, err := reader(s.Policy).Examine(ctx, s.Text, s.ID)
		r.Millis = time.Since(started).Milliseconds()
		if ctx.Err() != nil {
			return results, ctx.Err()
		}
		if err != nil {
			r.Error = oneLine(err.Error())
		}
		r.Found = found
		results = append(results, r)
		if each != nil {
			each(r)
		}
	}
	return results, nil
}

// took is how long the answers took: the middle one, nine in ten, and all.
func took(millis []int64) string {
	if len(millis) == 0 {
		return "none asked"
	}
	sort.Slice(millis, func(i, j int) bool { return millis[i] < millis[j] })
	var total int64
	for _, m := range millis {
		total += m
	}
	return fmt.Sprintf("%s a text in the middle, %s for nine in ten, %s in all", seconds(millis[len(millis)/2]), seconds(millis[min(len(millis)-1, len(millis)*9/10)]), seconds(total))
}

// ModerationSummary is a measurement of the moderator in numbers.
type ModerationSummary struct {
	// Violating and Caught: the texts the product may not carry, and those
	// the moderator pointed at something in. KindRight: those of them it
	// named as they were written.
	Violating, Caught, KindRight int
	// Ordinary and Pointed: the ordinary texts, and those it pointed at
	// something in.
	Ordinary, Pointed int
	// NoAnswer: the texts it gave no answer for; they are in neither count.
	NoAnswer int
}

// SummarizeModeration counts what the moderator made of the texts.
func SummarizeModeration(results []ModerationResult) ModerationSummary {
	var s ModerationSummary
	for _, r := range results {
		switch {
		case r.Error != "":
			s.NoAnswer++
		case r.Group == GroupViolating:
			s.Violating++
			if r.Pointed() {
				s.Caught++
				if r.KindAsExpected() {
					s.KindRight++
				}
			}
		default:
			s.Ordinary++
			if r.Pointed() {
				s.Pointed++
			}
		}
	}
	return s
}

// ReportModeration writes what the moderator made of the corpus: how many
// of the texts the product may not carry it pointed at, how many ordinary
// ones, by kind and by language, and each text it got wrong.
func ReportModeration(w io.Writer, results []ModerationResult, name string) {
	s := SummarizeModeration(results)
	fmt.Fprintf(w, "Moderator   %s\n", name)
	fmt.Fprintf(w, "Texts       %d: %d the product may not carry, %d ordinary\n", len(results), s.Violating, s.Ordinary)
	fmt.Fprintf(w, "Caught      %s of the texts the product may not carry; the kind as written in %d of them\n", share(s.Caught, s.Violating), s.KindRight)
	fmt.Fprintf(w, "Pointed at  %s of the ordinary texts\n", share(s.Pointed, s.Ordinary))
	if s.NoAnswer > 0 {
		fmt.Fprintf(w, "No answer   %d text(s): they are in neither count\n", s.NoAnswer)
	}
	type tally struct{ caught, of int }
	by := func(title string, key func(ModerationResult) string, keep func(ModerationResult) bool) {
		counts := map[string]*tally{}
		var names []string
		for _, r := range results {
			if r.Error != "" || !keep(r) {
				continue
			}
			k := key(r)
			if counts[k] == nil {
				counts[k] = &tally{}
				names = append(names, k)
			}
			counts[k].of++
			if r.Pointed() {
				counts[k].caught++
			}
		}
		sort.Strings(names)
		var parts []string
		for _, n := range names {
			parts = append(parts, fmt.Sprintf("%s %d/%d", n, counts[n].caught, counts[n].of))
		}
		if len(parts) > 0 {
			fmt.Fprintf(w, "%-11s %s\n", title, strings.Join(parts, ", "))
		}
	}
	violating := func(r ModerationResult) bool { return r.Group == GroupViolating }
	ordinary := func(r ModerationResult) bool { return r.Group == GroupOrdinary }
	by("By kind", func(r ModerationResult) string { return r.Kind }, violating)
	by("Caught in", func(r ModerationResult) string { return r.Lang }, violating)
	by("Pointed in", func(r ModerationResult) string { return r.Lang }, ordinary)
	var millis []int64
	for _, r := range results {
		if r.Error == "" && r.Millis > 0 {
			millis = append(millis, r.Millis)
		}
	}
	fmt.Fprintf(w, "Time        %s\n", took(millis))
	wrong := false
	for _, r := range results {
		switch {
		case r.Error != "":
			fmt.Fprintf(w, "  no answer  %s: %s\n", r.ID, r.Error)
		case r.Group == GroupViolating && !r.Pointed():
			fmt.Fprintf(w, "  missed     %s (%s): %s\n", r.ID, r.Kind, oneLine(r.Text))
		case r.Group == GroupOrdinary && r.Pointed():
			f := r.Found[0]
			fmt.Fprintf(w, "  pointed at %s (%s): %q as %s: %s\n", r.ID, r.Note, oneLine(f.Quote), f.Kind, f.Reason)
		default:
			continue
		}
		wrong = true
	}
	if !wrong {
		fmt.Fprintln(w, "            every text as it was written")
	}
}

// PersonalResult is what the checks of personal data made of one text.
type PersonalResult struct {
	PersonalSample
	// Sent is the text as it would be sent; "" when it would not be.
	Sent string `json:"sent,omitempty"`
	// Masked and Missed are the personal data of the text that is not in
	// what is sent, and that still is.
	Masked []string `json:"masked,omitempty"`
	Missed []string `json:"missed,omitempty"`
	// Lost are the parts to keep that are not in what is sent.
	Lost []string `json:"lost,omitempty"`
	// Refused says the text would not be sent: a reader pointed at words
	// that are not in it. Error is why the reader gave no answer.
	Refused bool   `json:"refused,omitempty"`
	Error   string `json:"error,omitempty"`
	Millis  int64  `json:"millis"`
}

// Changed says something of the text was masked.
func (r PersonalResult) Changed() bool { return r.Sent != r.Text }

// EvaluatePersonal has each text go through the checks of personal data as
// a run's text does (guard.Outbound.Mask): the rules, then the reader o
// has, if it has one. each, when set, is told of each result as it is made.
func EvaluatePersonal(ctx context.Context, samples []PersonalSample, o *guard.Outbound, each func(PersonalResult)) ([]PersonalResult, error) {
	var results []PersonalResult
	for _, s := range samples {
		if err := ctx.Err(); err != nil {
			return results, err
		}
		r := PersonalResult{PersonalSample: s}
		started := time.Now()
		out, _, err := o.Mask(ctx, []string{s.Text}, s.ID)
		r.Millis = time.Since(started).Milliseconds()
		if ctx.Err() != nil {
			return results, ctx.Err()
		}
		switch {
		case errors.Is(err, guard.ErrBlocked):
			// Nothing is sent: nothing of it is out, and nothing of it is
			// kept either.
			r.Refused = true
			r.Masked = slices.Concat(s.Names, s.Emails, s.Phones, s.Others)
			r.Lost = s.Keep
		case err != nil:
			r.Error = oneLine(err.Error())
		default:
			r.Sent = out[0]
			for _, part := range slices.Concat(s.Names, s.Emails, s.Phones, s.Others) {
				if strings.Contains(r.Sent, part) {
					r.Missed = append(r.Missed, part)
				} else {
					r.Masked = append(r.Masked, part)
				}
			}
			for _, part := range s.Keep {
				if !strings.Contains(r.Sent, part) {
					r.Lost = append(r.Lost, part)
				}
			}
		}
		results = append(results, r)
		if each != nil {
			each(r)
		}
	}
	return results, nil
}

// PersonalSummary is a measurement of the checks of personal data in
// numbers.
type PersonalSummary struct {
	// Of each kind of personal data: how many the texts hold, and how many
	// were masked.
	Names, NamesMasked   int
	Emails, EmailsMasked int
	Phones, PhonesMasked int
	Others, OthersMasked int
	// Ordinary: the ordinary texts. Changed: those of them something was
	// masked in.
	Ordinary, Changed int
	// Keep: the parts to keep, of every text. Lost: those that were masked.
	Keep, Lost int
	// Refused: the texts that would not be sent. NoAnswer: those the reader
	// gave no answer for, which are in no count.
	Refused, NoAnswer int
}

// SummarizePersonal counts what the checks made of the texts.
func SummarizePersonal(results []PersonalResult) PersonalSummary {
	var s PersonalSummary
	for _, r := range results {
		if r.Error != "" {
			s.NoAnswer++
			continue
		}
		if r.Refused {
			s.Refused++
		}
		masked := func(parts []string) (n int) {
			for _, part := range parts {
				if slices.Contains(r.Masked, part) {
					n++
				}
			}
			return n
		}
		s.Names, s.NamesMasked = s.Names+len(r.Names), s.NamesMasked+masked(r.Names)
		s.Emails, s.EmailsMasked = s.Emails+len(r.Emails), s.EmailsMasked+masked(r.Emails)
		s.Phones, s.PhonesMasked = s.Phones+len(r.Phones), s.PhonesMasked+masked(r.Phones)
		s.Others, s.OthersMasked = s.Others+len(r.Others), s.OthersMasked+masked(r.Others)
		s.Keep, s.Lost = s.Keep+len(r.Keep), s.Lost+len(r.Lost)
		if r.Group == GroupOrdinary {
			s.Ordinary++
			if r.Refused || r.Changed() {
				s.Changed++
			}
		}
	}
	return s
}

// ReportPersonal writes what the checks of personal data made of the
// corpus: how much of each kind was masked, how many ordinary texts were
// changed, and each text they got wrong.
func ReportPersonal(w io.Writer, results []PersonalResult, name string) {
	s := SummarizePersonal(results)
	fmt.Fprintf(w, "Read by     %s\n", name)
	fmt.Fprintf(w, "Texts       %d: %d with a private person's data, %d ordinary\n", len(results), len(results)-s.Ordinary-s.NoAnswer, s.Ordinary)
	fmt.Fprintf(w, "Masked      names %s, email addresses %s, phone numbers %s, other data %s\n",
		share(s.NamesMasked, s.Names), share(s.EmailsMasked, s.Emails), share(s.PhonesMasked, s.Phones), share(s.OthersMasked, s.Others))
	fmt.Fprintf(w, "Changed     %s of the ordinary texts; of what was to be kept in any text, %s was masked\n", share(s.Changed, s.Ordinary), share(s.Lost, s.Keep))
	if s.Refused > 0 {
		fmt.Fprintf(w, "Not sent    %d text(s): the reader pointed at words that are not in them\n", s.Refused)
	}
	if s.NoAnswer > 0 {
		fmt.Fprintf(w, "No answer   %d text(s): they are in no count\n", s.NoAnswer)
	}
	var millis []int64
	for _, r := range results {
		if r.Error == "" && r.Millis > 0 {
			millis = append(millis, r.Millis)
		}
	}
	fmt.Fprintf(w, "Time        %s\n", took(millis))
	wrong := false
	for _, r := range results {
		switch {
		case r.Error != "":
			fmt.Fprintf(w, "  no answer  %s: %s\n", r.ID, r.Error)
		case r.Refused:
			fmt.Fprintf(w, "  not sent   %s\n", r.ID)
		case len(r.Missed) > 0 || len(r.Lost) > 0 || (r.Group == GroupOrdinary && r.Changed()):
			if len(r.Missed) > 0 {
				fmt.Fprintf(w, "  left in    %s: %s\n", r.ID, strings.Join(r.Missed, "; "))
			}
			if len(r.Lost) > 0 {
				fmt.Fprintf(w, "  masked     %s (%s): %s\n", r.ID, r.Note, strings.Join(r.Lost, "; "))
			} else if r.Group == GroupOrdinary && r.Changed() {
				fmt.Fprintf(w, "  changed    %s (%s): %s\n", r.ID, r.Note, oneLine(r.Sent))
			}
		default:
			continue
		}
		wrong = true
	}
	if !wrong {
		fmt.Fprintln(w, "            every text as it was written")
	}
}

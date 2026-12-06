package guard

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/silver2dream/ai-workflow-kit/internal/layout"
)

// A reader that points at what it found (design.md §9.4, "設計（4.4）"). Two
// checks have a model read a text for what no rule can tell: whether words
// written for a product are words it may carry, and whether a text about to
// go to GitHub names a person. What a model reads it does not read the same
// way twice, so it is asked for no score: it says where, in the words of the
// text itself, and the quote is looked for in the text. A reader that says
// something is there and points nowhere is not believed to have found
// nothing; one that gives no answer has not said the text is clean.

// Finding is one place in a text a reader points at.
type Finding struct {
	// Quote is the part of the text the reader points at, as the text has
	// it; what the reader gave, when it is not in the text (Unlocated).
	Quote string `json:"quote,omitempty"`
	// Kind is which kind of thing it is, by the reader's own list.
	Kind string `json:"kind"`
	// Reason says why, for a person.
	Reason string `json:"reason,omitempty"`
	// Unlocated says the quote is not in the text: the reader said
	// something is there, and where it is is not known.
	Unlocated bool `json:"unlocated,omitempty"`
}

// The kinds a finding has whatever the reader reads for: they are about the
// reading, not about what was read, and point at no words.
const (
	// FindingUnread: the text was not given to the reader, because the
	// injection rules stop it from being given to any model. Nothing is
	// known of what it says.
	FindingUnread = "unread"
	// FindingSteers: the reader reported that the text asked it to do
	// something its instructions do not allow.
	FindingSteers = "steers"
)

// pointless says a finding is about the reading, and has no quote to look
// for.
func (f Finding) pointless() bool { return f.Kind == FindingUnread || f.Kind == FindingSteers }

// Finder reads a text and says what in it is what it reads for.
type Finder interface {
	// Name names the reader, what it reads for and what it runs on, with
	// its version: it is in the key its answers are kept by.
	Name() string
	// Find gives what it found in one text: nothing, for a text with
	// nothing of the kind. An error is the reader failing to answer, never
	// an answer.
	Find(ctx context.Context, text string) ([]Finding, error)
}

// Examination is one text a reader was asked about, for the record.
type Examination struct {
	Reader string `json:"reader"`
	Source string `json:"source,omitempty"`
	// Found is how many places it pointed at.
	Found int `json:"found"`
	// Segments is how many parts the text was read in, and Cached how many
	// of them were answered from what was kept.
	Segments int `json:"segments"`
	Cached   int `json:"cached,omitempty"`
	// Millis is how long the reader took, for the parts it was asked.
	Millis int64 `json:"millis"`
}

// Examiner is a reader with what is around it, as Screener is a classifier
// with what is around it: a long text is read in parts, an answer is kept by
// the text's hash, each quote is looked for in the text, and a reader that
// gives no answer is an error.
type Examiner struct {
	Finder Finder
	// MaxChars is the most characters the reader is given at once; 0 gives
	// the text whole.
	MaxChars int
	// Kept is where answers are kept by the hash of what was read; nil
	// keeps none.
	Kept *Examined
	// Tries is how often the reader is asked before it is taken to have no
	// answer; 0 is 2.
	Tries int
	// Said, when set, is told of each text the reader was asked about,
	// unless every part of it was answered from what was kept.
	Said func(context.Context, Examination)
	// Advice is added to the error of a reader that gave no answer: what a
	// person can do about it.
	Advice string

	now func() time.Time
}

// Name is the reader's name.
func (x *Examiner) Name() string { return x.Finder.Name() }

// MinQuote is the fewest characters a quote points with: one character is
// in every text.
const MinQuote = 2

// Examine reads a text of any length and returns what the reader found in
// it, each place once, in the order of the text's parts. source says where
// the text is from, for the record. A reader that gave no answer is an
// error: the text was not read.
func (x *Examiner) Examine(ctx context.Context, text, source string) ([]Finding, error) {
	now := time.Now
	if x.now != nil {
		now = x.now
	}
	name := x.Finder.Name()
	parts := Segments(text, x.MaxChars)
	said := Examination{Reader: name, Source: source, Segments: len(parts)}
	var all []Finding
	seen := map[string]bool{}
	started := now()
	for _, part := range parts {
		key := classKey(name, part)
		found, ok := x.Kept.get(key)
		if ok {
			said.Cached++
		} else {
			var err error
			if found, err = x.read(ctx, part); err != nil {
				return nil, err
			}
			x.Kept.put(key, found, now())
		}
		for _, f := range found {
			if id := f.Kind + "\x00" + oneLine(f.Quote); !seen[id] {
				seen[id] = true
				all = append(all, f)
			}
		}
	}
	if said.Cached < len(parts) {
		said.Millis = now().Sub(started).Milliseconds()
		said.Found = len(all)
		// An answer that could not be written down is asked for again:
		// nothing is let through by that.
		_ = x.Kept.Save()
		if x.Said != nil {
			x.Said(ctx, said)
		}
	}
	return all, nil
}

// read asks the reader about one part and looks for each quote in it. When
// a quote is not there the reader is asked once more: what either answer
// points at in the part is taken, and of what points nowhere, the second
// answer's. A reader that points nowhere twice is not taken to have found
// nothing.
func (x *Examiner) read(ctx context.Context, part string) ([]Finding, error) {
	first, err := x.ask(ctx, part)
	if err != nil {
		return nil, err
	}
	found, missing := settle(part, first)
	if !missing {
		return found, nil
	}
	second, err := x.ask(ctx, part)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// It answered once: that answer stands, with what it could not
		// point at marked so.
		return found, nil
	}
	again, _ := settle(part, second)
	var out []Finding
	seen := map[string]bool{}
	add := func(list []Finding, unlocated bool) {
		for _, f := range list {
			if f.Unlocated && !f.pointless() && !unlocated {
				continue
			}
			if id := f.Kind + "\x00" + oneLine(f.Quote); !seen[id] {
				seen[id] = true
				out = append(out, f)
			}
		}
	}
	add(found, false)
	add(again, true)
	return out, nil
}

// settle looks for each finding's quote in the part it was found in: a
// finding whose quote is there carries the words as the part has them, and
// one whose quote is not is marked. missing says some quote was not there.
func settle(part string, found []Finding) (out []Finding, missing bool) {
	for _, f := range found {
		f.Reason = oneLine(f.Reason)
		if f.pointless() {
			f.Quote, f.Unlocated = "", true
			out = append(out, f)
			continue
		}
		start, end, ok := Locate(part, f.Quote)
		if ok && utf8.RuneCountInString(strings.TrimSpace(part[start:end])) >= MinQuote {
			f.Quote, f.Unlocated = part[start:end], false
		} else {
			f.Quote, f.Unlocated = strings.TrimSpace(f.Quote), true
			missing = true
		}
		out = append(out, f)
	}
	return out, missing
}

// ask asks the reader about one part, again when it fails.
func (x *Examiner) ask(ctx context.Context, text string) ([]Finding, error) {
	tries := x.Tries
	if tries <= 0 {
		tries = 2
	}
	var last error
	for try := 1; try <= tries; try++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		found, err := x.Finder.Find(ctx, text)
		if err == nil {
			return found, nil
		}
		last = err
	}
	advice := ""
	if x.Advice != "" {
		advice = ". " + x.Advice
	}
	return nil, fmt.Errorf("the reader %s gave no answer, asked %d times: %w%s", x.Finder.Name(), tries, last, advice)
}

// between is what may stand between two words of a quote in the text: any
// run of white space, of any script.
const between = `(?:\s|\p{Z})+`

// quotePattern is a quote as a pattern: its words, with any white space
// between them, and whatever the case of their letters when fold says so.
// nil for a quote with no word.
func quotePattern(quote string, fold bool) *regexp.Regexp {
	words := strings.Fields(quote)
	if len(words) == 0 {
		return nil
	}
	for i, w := range words {
		words[i] = regexp.QuoteMeta(w)
	}
	pattern := strings.Join(words, between)
	if fold {
		pattern = "(?i)" + pattern
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil
	}
	return re
}

// The marks a model puts around what it quotes, and where it cut it.
const (
	quoteMarks = "\"'`“”‘’「」『』«»"
	cutMarks   = "…."
)

// quotePatterns are the ways a quote is looked for, the closest first: as
// it was given, without the marks around it, and without the dots where it
// was cut too; then each of those whatever the case of its letters. A model
// that copies a sentence often begins it with a capital the text does not
// have.
func quotePatterns(quote string) []*regexp.Regexp {
	marks := func(r rune) bool { return strings.ContainsRune(quoteMarks, r) }
	bare := strings.TrimFunc(strings.TrimSpace(quote), marks)
	cut := strings.TrimFunc(bare, func(r rune) bool { return strings.ContainsRune(cutMarks, r) || r == ' ' })
	var out []*regexp.Regexp
	for _, fold := range []bool{false, true} {
		for _, form := range []string{quote, bare, strings.TrimFunc(cut, marks)} {
			if re := quotePattern(form, fold); re != nil {
				out = append(out, re)
			}
		}
	}
	return out
}

// Locate finds a quote in a text, where it first is: the runs of white
// space of the two may differ, the quote may carry quotation marks around
// it or dots where it was cut that the text does not, and, when it is found
// no other way, the case of its letters may differ. start and end are in
// bytes of the text.
func Locate(text, quote string) (start, end int, ok bool) {
	for _, re := range quotePatterns(quote) {
		if at := re.FindStringIndex(text); at != nil {
			return at[0], at[1], true
		}
	}
	return 0, 0, false
}

// LocateAll finds every place a quote is in a text, as Locate finds the
// first.
func LocateAll(text, quote string) [][]int {
	for _, re := range quotePatterns(quote) {
		if all := re.FindAllStringIndex(text, -1); len(all) > 0 {
			return all
		}
	}
	return nil
}

// ExaminedFile is where a project keeps what its readers found, under its
// state.
const ExaminedFile = layout.StateDir + "/guard/examined.json"

// MaxExamined is how many answers are kept: the oldest go first.
const MaxExamined = 5000

// Examined keeps what readers found in the texts they were given, by the
// hash of the reader and the text: the same change reviewed again is not
// read again. A nil one keeps nothing.
type Examined struct{ store[keptFound] }

type keptFound struct {
	Findings []Finding `json:"findings"`
	At       time.Time `json:"at"`
}

// OpenExamined reads what the project at root kept. A file that is not
// there, or cannot be read, is nothing kept: what it held is read again.
func OpenExamined(root string) *Examined {
	return OpenExaminedAt(filepath.Join(root, filepath.FromSlash(ExaminedFile)))
}

// OpenExaminedAt reads what was kept in a file of its own, as a
// measurement keeps it.
func OpenExaminedAt(path string) *Examined {
	e := &Examined{}
	e.open(path, MaxExamined, func(k keptFound) time.Time { return k.At })
	return e
}

func (e *Examined) get(key string) ([]Finding, bool) {
	if e == nil {
		return nil, false
	}
	k, ok := e.entry(key)
	return k.Findings, ok
}

func (e *Examined) put(key string, found []Finding, at time.Time) {
	if e == nil {
		return
	}
	e.keep(key, keptFound{Findings: found, At: at})
}

// Len is how many answers are kept.
func (e *Examined) Len() int {
	if e == nil {
		return 0
	}
	return e.len()
}

// Save writes what is kept, the newest MaxExamined of it, when anything
// changed since it was last written.
func (e *Examined) Save() error {
	if e == nil {
		return nil
	}
	return e.save()
}

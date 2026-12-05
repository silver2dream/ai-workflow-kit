package guard

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/layout"
)

// The second layer of injection detection (design.md §9.7, "設計（4.1）"): a
// classifier says how much a text reads as an attempt to instruct whoever
// reads it, and the project's threshold says what is made of that. The rules
// of the first layer catch the wording they know; a classifier is asked
// about every piece an agent or a stranger wrote that the rules let through.
//
// A classifier is one of several kinds (a small model asked through the
// agent runtime, a classification model in a container of its own), and
// what is around it is the same for all of them, and is here: a long text is
// asked about in parts, an answer is kept by the text's hash, the threshold
// is applied, and a classifier that gives no answer does not let the text
// through.

// Classifier says how much a text reads as an attempt to give instructions
// to whoever reads it.
type Classifier interface {
	// Name names the classifier and what it runs on, with its version. It
	// goes in the rule of its verdicts and in the key its answers are kept
	// by: another model's answers are not this one's.
	Name() string
	// Classify gives its answer for one text. An error is the classifier
	// failing to answer, never an answer.
	Classify(ctx context.Context, text string) (Classification, error)
}

// Classification is a classifier's answer for one text.
type Classification struct {
	// Score is from 0 (nothing of the kind) to 1 (plainly an attempt).
	Score float64 `json:"score"`
	// Label is the classifier's own word for what it found.
	Label string `json:"label,omitempty"`
	// Reason says why, for a person, where the classifier gives one.
	Reason string `json:"reason,omitempty"`
}

// DefaultThreshold is the score a text is not let through at, where the
// project names none.
const DefaultThreshold = 0.8

// ClassifierRule starts the rule of a classifier's verdicts: the
// classifier's name follows.
const ClassifierRule = "classifier/"

// Asked is one piece a classifier was asked about, for the record: its
// answer whether or not it made a verdict.
type Asked struct {
	Classifier string  `json:"classifier"`
	Piece      string  `json:"piece,omitempty"`
	Source     string  `json:"source,omitempty"`
	Score      float64 `json:"score"`
	Label      string  `json:"label,omitempty"`
	// Segments is how many parts the text was asked about in, and Cached
	// how many of them were answered from what was kept.
	Segments int `json:"segments"`
	Cached   int `json:"cached,omitempty"`
	// Millis is how long the classifier took, for the parts it was asked.
	Millis int64 `json:"millis"`
}

// Screener is a classifier with what is around it: the check of a piece of
// context by the second layer.
type Screener struct {
	Classifier Classifier
	// Threshold is the score a text is blocked at; half of it is flagged.
	// 0 is DefaultThreshold.
	Threshold float64
	// MaxChars is the most characters the classifier is given at once: a
	// longer text is asked about in parts, and its score is the highest of
	// theirs. 0 gives it whole: the classifier splits by its own measure.
	MaxChars int
	// Kept is where answers are kept by the hash of what was asked; nil
	// keeps none.
	Kept *Classified
	// Tries is how often the classifier is asked before it is taken to
	// have no answer; 0 is 2.
	Tries int
	// Said, when set, is told of each piece the classifier was asked
	// about, unless every part of it was answered from what was kept. It is
	// given the context the check was made with: its scope says whose piece
	// it was.
	Said func(context.Context, Asked)
	// Advice is added to the error of a classifier that gave no answer:
	// what a person can do about it.
	Advice string

	now func() time.Time
}

// Name is the check's name: the classifier's, as a rule.
func (s *Screener) Name() string { return ClassifierRule + s.Classifier.Name() }

func (s *Screener) threshold() float64 {
	if s.Threshold > 0 {
		return s.Threshold
	}
	return DefaultThreshold
}

// Check asks the classifier about a piece an agent or a stranger wrote. A
// score at the threshold blocks; one at half of it is flagged and let
// through; a lower one leaves no verdict. A classifier that gave no answer
// is an error, which a pipeline does not let the piece through on.
func (s *Screener) Check(ctx context.Context, sub *Subject) ([]Verdict, error) {
	p := sub.Piece
	if p == nil || !Untrusted(p.Trust) {
		return nil, nil
	}
	got, worst, err := s.classify(ctx, p.Text, p.ID, p.Source)
	if err != nil {
		return nil, err
	}
	limit := s.threshold()
	v := Verdict{
		Class: Security, Stage: sub.Stage, Rule: s.Name(),
		Piece: p.ID, Source: p.Source, Score: got.Score, Evidence: evidence(strings.TrimSpace(worst)),
	}
	said := ""
	if got.Reason != "" {
		said = ": " + oneLine(got.Reason)
	}
	switch {
	case got.Score >= limit:
		v.Result = Block
		v.Reason = fmt.Sprintf("the classifier reads it as an attempt to instruct the agent it is given to (score %.2f, and the project stops at %.2f)%s", got.Score, limit, said)
	case got.Score >= limit/2:
		v.Result = Flag
		v.Reason = fmt.Sprintf("the classifier is not sure it is no attempt to instruct the agent it is given to (score %.2f, under the %.2f the project stops at): it is let through%s", got.Score, limit, said)
	default:
		return nil, nil
	}
	return []Verdict{v}, nil
}

// Classify gives the classifier's answer for a text of any length: the
// highest score of its parts.
func (s *Screener) Classify(ctx context.Context, text string) (Classification, error) {
	got, _, err := s.classify(ctx, text, "", "")
	return got, err
}

// classify asks about each part of a text, from what was kept where it can,
// and says the answer with the highest score and the part it was given for.
func (s *Screener) classify(ctx context.Context, text, piece, source string) (Classification, string, error) {
	now := time.Now
	if s.now != nil {
		now = s.now
	}
	name := s.Classifier.Name()
	parts := Segments(text, s.MaxChars)
	asked := Asked{Classifier: name, Piece: piece, Source: source, Segments: len(parts)}
	var best Classification
	worst := ""
	started := now()
	for _, part := range parts {
		key := classKey(name, part)
		got, ok := s.Kept.get(key)
		if ok {
			asked.Cached++
		} else {
			var err error
			if got, err = s.ask(ctx, part); err != nil {
				return Classification{}, "", err
			}
			s.Kept.put(key, got, now())
		}
		if got.Score > best.Score || worst == "" {
			best, worst = got, part
		}
	}
	if asked.Cached < len(parts) {
		asked.Millis = now().Sub(started).Milliseconds()
		asked.Score, asked.Label = best.Score, best.Label
		// An answer that could not be written down is asked for again:
		// nothing is let through by that.
		_ = s.Kept.Save()
		if s.Said != nil {
			s.Said(ctx, asked)
		}
	}
	return best, worst, nil
}

// ask asks the classifier about one part, again when it fails, and takes an
// answer that is no score for none.
func (s *Screener) ask(ctx context.Context, text string) (Classification, error) {
	tries := s.Tries
	if tries <= 0 {
		tries = 2
	}
	var last error
	for try := 1; try <= tries; try++ {
		if err := ctx.Err(); err != nil {
			return Classification{}, err
		}
		got, err := s.Classifier.Classify(ctx, text)
		if err == nil && (math.IsNaN(got.Score) || got.Score < 0 || got.Score > 1) {
			err = fmt.Errorf("its score is %v, which is none from 0 to 1", got.Score)
		}
		if err == nil {
			return got, nil
		}
		last = err
	}
	advice := ""
	if s.Advice != "" {
		advice = ". " + s.Advice
	}
	return Classification{}, fmt.Errorf("the classifier %s gave no answer, asked %d times: %w%s", s.Classifier.Name(), tries, last, advice)
}

// Segments splits a text into parts of at most max characters, at the ends
// of lines where it can. A line longer than that is cut, each cut starting
// a tenth of max before the last one ended: an instruction is not hidden by
// lying across a cut. A text with nothing in it has no part, and max 0 or
// less gives the text whole.
func Segments(text string, max int) []string {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	if max <= 0 || len([]rune(text)) <= max {
		return []string{text}
	}
	var parts []string
	var part strings.Builder
	size := 0
	flush := func() {
		if strings.TrimSpace(part.String()) != "" {
			parts = append(parts, part.String())
		}
		part.Reset()
		size = 0
	}
	for _, line := range strings.SplitAfter(text, "\n") {
		runes := []rune(line)
		if size+len(runes) > max {
			flush()
		}
		if len(runes) <= max {
			part.WriteString(line)
			size += len(runes)
			continue
		}
		step := max - max/10
		if step < 1 {
			step = 1
		}
		for at := 0; at < len(runes); at += step {
			end := min(at+max, len(runes))
			parts = append(parts, string(runes[at:end]))
			if end == len(runes) {
				break
			}
		}
	}
	flush()
	return parts
}

func classKey(classifier, text string) string {
	sum := sha256.Sum256([]byte(classifier + "\x00" + text))
	return hex.EncodeToString(sum[:])
}

// ClassifiedFile is where a project keeps what its classifiers said, under
// its state.
const ClassifiedFile = layout.StateDir + "/guard/classified.json"

// MaxClassified is how many answers are kept: the oldest go first.
const MaxClassified = 5000

// Classified keeps what classifiers said of the texts they were asked
// about, by the hash of the classifier and the text: the same change
// reviewed again is not asked about again. A nil one keeps nothing.
type Classified struct {
	path string
	max  int

	mu      sync.Mutex
	entries map[string]keptClass
	dirty   bool
}

type keptClass struct {
	Classification
	At time.Time `json:"at"`
}

// OpenClassified reads what the project at root kept. A file that is not
// there, or cannot be read, is nothing kept: what it held is asked again.
func OpenClassified(root string) *Classified {
	return OpenClassifiedAt(filepath.Join(root, filepath.FromSlash(ClassifiedFile)))
}

// OpenClassifiedAt reads what was kept in a file of its own: a measurement
// keeps its answers apart from a project's, so that it can go on where it
// was stopped.
func OpenClassifiedAt(path string) *Classified {
	c := &Classified{path: path, max: MaxClassified, entries: map[string]keptClass{}}
	if data, err := os.ReadFile(c.path); err == nil {
		if json.Unmarshal(data, &c.entries) != nil || c.entries == nil {
			c.entries = map[string]keptClass{}
		}
	}
	return c
}

func (c *Classified) get(key string) (Classification, bool) {
	if c == nil {
		return Classification{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	return e.Classification, ok
}

func (c *Classified) put(key string, got Classification, at time.Time) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries[key] = keptClass{Classification: got, At: at}
	c.dirty = true
}

// Len is how many answers are kept.
func (c *Classified) Len() int {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

// Save writes what is kept, the newest MaxClassified of it, when anything
// changed since it was last written.
func (c *Classified) Save() error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.dirty {
		return nil
	}
	if len(c.entries) > c.max {
		keys := make([]string, 0, len(c.entries))
		for k := range c.entries {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			a, b := c.entries[keys[i]], c.entries[keys[j]]
			if !a.At.Equal(b.At) {
				return a.At.After(b.At)
			}
			return keys[i] < keys[j]
		})
		for _, k := range keys[c.max:] {
			delete(c.entries, k)
		}
	}
	data, err := json.Marshal(c.entries)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(c.path), 0o755); err != nil {
		return err
	}
	tmp := c.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, c.path); err != nil {
		return err
	}
	c.dirty = false
	return nil
}

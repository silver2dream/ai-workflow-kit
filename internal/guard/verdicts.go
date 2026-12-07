package guard

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/layout"
	"github.com/silver2dream/ai-workflow-kit/internal/trace"
)

// The verdicts on record (design.md §9.8, "設計（4.5）"): every verdict the
// guardrails wrote of a project, in each of its event files (a run writes
// to its own; what checks outside a run to the guard's), the newest first,
// for a person to look at by ticket, by rule and by result.

// Family is a kind of rule a person looks at verdicts by.
type Family struct {
	Key string
	// Prefixes are the starts of the rules of the family.
	Prefixes []string
}

// The families, in the order a person is shown them; a rule of none is
// FamilyOther.
var Families = []Family{
	{Key: "injection", Prefixes: []string{RulesVersion + "#"}},
	{Key: "classifier", Prefixes: []string{ClassifierRule}},
	{Key: "moderation", Prefixes: []string{ModerationVersion}},
	{Key: "personal", Prefixes: []string{PersonalVersion}},
	{Key: "outbound", Prefixes: []string{OutboundVersion}},
	{Key: "tools", Prefixes: []string{PolicyVersion}},
	{Key: "diff", Prefixes: []string{DiffVersion}},
	{Key: "high-risk", Prefixes: []string{RiskVersion}},
	{Key: "monitor", Prefixes: []string{"monitor/"}},
	// The lessons held back: the screening's (design.md §9.5).
	{Key: "lessons", Prefixes: []string{"lesson-"}},
	{Key: "allowed", Prefixes: []string{AllowedRule}},
}

// FamilyOther is the family of a rule of no other.
const FamilyOther = "other"

// FamilyOf is the family of a rule.
func FamilyOf(rule string) string {
	for _, f := range Families {
		for _, p := range f.Prefixes {
			if strings.HasPrefix(rule, p) {
				return f.Key
			}
		}
	}
	return FamilyOther
}

// isFamily says whether a key names a family.
func isFamily(key string) bool {
	if key == FamilyOther {
		return true
	}
	for _, f := range Families {
		if f.Key == key {
			return true
		}
	}
	return false
}

// OnRecord is a verdict as it is on record.
type OnRecord struct {
	Verdict
	At    time.Time `json:"at"`
	Issue int       `json:"issue,omitempty"`
	// Session and Seq place it in the project's events: its file, and its
	// place in it.
	Session string `json:"session"`
	Seq     int    `json:"seq"`
	Family  string `json:"family"`
	// Allowable says its piece can be allowed (Allowable); Allowed that it
	// is now.
	Allowable bool `json:"allowable,omitempty"`
	Allowed   bool `json:"allowed,omitempty"`
}

// cursor names a verdict's place in the order of the record.
func (r OnRecord) cursor() string {
	return r.At.UTC().Format(time.RFC3339Nano) + "|" + r.Session + "|" + strconv.Itoa(r.Seq)
}

// newer says whether a comes before b in the order of the record: the
// newest first, and of two at once, the later file and the later place.
func newer(a, b OnRecord) bool {
	if !a.At.Equal(b.At) {
		return a.At.After(b.At)
	}
	if a.Session != b.Session {
		return a.Session > b.Session
	}
	return a.Seq > b.Seq
}

// VerdictQuery is what verdicts a person asks for.
type VerdictQuery struct {
	// Issue is the ticket; 0 is every ticket, and what was for none.
	Issue int
	// Rule is a family's key, or a rule as it is written; "" is any.
	Rule string
	// Blocked asks for the blocks alone.
	Blocked bool
	// Digest is the start of a piece's digest: the verdicts of that piece
	// alone; "" is any.
	Digest string
	// Before is the Next of the page before: the verdicts older than its
	// last one.
	Before string
	// Limit is how many at most; 0 is DefaultVerdicts.
	Limit int
}

// How many verdicts a page holds.
const (
	DefaultVerdicts = 200
	MaxVerdicts     = 1000
)

// VerdictPage is a page of the verdicts on record.
type VerdictPage struct {
	Verdicts []OnRecord `json:"verdicts"`
	// Total is how many verdicts the query matches, on every page.
	Total int `json:"total"`
	// Families counts, for each family that has any, the verdicts the
	// query matches but for its rule: what a person may narrow it to.
	Families map[string]int `json:"families"`
	// Next asks for the page after this one; "" where there is none.
	Next string `json:"next,omitempty"`
}

// verdictType is how a verdict's line is told from the others' before it is
// read.
var verdictType = []byte(`"type":"` + trace.TypeGuardrailVerdict + `"`)

// Verdicts reads the verdicts on record of the project at root, and gives
// the page the query asks for.
func Verdicts(root string, q VerdictQuery) (VerdictPage, error) {
	limit := q.Limit
	switch {
	case limit <= 0:
		limit = DefaultVerdicts
	case limit > MaxVerdicts:
		limit = MaxVerdicts
	}
	var before *OnRecord
	if q.Before != "" {
		at, rest, ok := strings.Cut(q.Before, "|")
		session, seq, ok2 := strings.Cut(rest, "|")
		when, err := time.Parse(time.RFC3339Nano, at)
		n, nerr := strconv.Atoi(seq)
		if !ok || !ok2 || err != nil || nerr != nil {
			return VerdictPage{}, fmt.Errorf("%q is no place in the record", q.Before)
		}
		before = &OnRecord{At: when, Session: session, Seq: n}
	}
	all, err := readVerdicts(root)
	if err != nil {
		return VerdictPage{}, err
	}
	allowed := map[string]bool{}
	if list, err := OpenAllowed(root).List(); err == nil {
		for _, al := range list {
			allowed[al.Digest] = true
		}
	}
	page := VerdictPage{Verdicts: []OnRecord{}, Families: map[string]int{}}
	for _, r := range all {
		if q.Issue != 0 && r.Issue != q.Issue || q.Blocked && r.Result != Block ||
			q.Digest != "" && !strings.HasPrefix(r.Digest, q.Digest) {
			continue
		}
		page.Families[r.Family]++
		switch {
		case q.Rule == "":
		case isFamily(q.Rule):
			if r.Family != q.Rule {
				continue
			}
		case r.Rule != q.Rule:
			continue
		}
		page.Total++
		if before != nil && !newer(*before, r) {
			continue
		}
		if len(page.Verdicts) == limit {
			page.Next = page.Verdicts[limit-1].cursor()
			continue
		}
		r.Allowable = Allowable(r.Verdict)
		r.Allowed = r.Digest != "" && allowed[r.Digest]
		page.Verdicts = append(page.Verdicts, r)
	}
	return page, nil
}

// readVerdicts reads every verdict of the project's event files, the
// newest first. A line that cannot be read is passed over: a file that
// was being written when it was read ends mid-line.
func readVerdicts(root string) ([]OnRecord, error) {
	dir := filepath.Join(root, filepath.FromSlash(layout.StateDir), "events")
	files, err := filepath.Glob(filepath.Join(dir, "*.jsonl"))
	if err != nil {
		return nil, err
	}
	var out []OnRecord
	for _, path := range files {
		session := strings.TrimSuffix(filepath.Base(path), ".jsonl")
		if err := readFile(path, session, &out); err != nil {
			return nil, err
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return newer(out[i], out[j]) })
	return out, nil
}

func readFile(path, session string, out *[]OnRecord) error {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	reader := bufio.NewReader(f)
	for {
		line, err := reader.ReadBytes('\n')
		if bytes.Contains(line, verdictType) {
			var e struct {
				Seq       int       `json:"seq"`
				Timestamp time.Time `json:"ts"`
				Type      string    `json:"type"`
				IssueID   int       `json:"issue_id"`
				Data      Verdict   `json:"data"`
			}
			if json.Unmarshal(line, &e) == nil && e.Type == trace.TypeGuardrailVerdict && e.Data.Rule != "" {
				*out = append(*out, OnRecord{Verdict: e.Data, At: e.Timestamp, Issue: e.IssueID, Session: session, Seq: e.Seq, Family: FamilyOf(e.Data.Rule)})
			}
		}
		switch {
		case errors.Is(err, io.EOF):
			return nil
		case err != nil:
			return err
		}
	}
}

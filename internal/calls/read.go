package calls

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Unfinished is the status the record gives a call that began and did not
// end: Running while the process that made it is there, Lost when it is
// gone (stopped, or the computer was).
const (
	Running = "running"
	Lost    = "lost"
)

// Query says which calls to read. Its zero value reads every one.
type Query struct {
	Since, Until time.Time
	Source       string
	Plan         string
	Issue        int
	Role         string
	Model        string
	Provider     string
	Status       string
	MinUSD       float64
	// IDs, when set, are the only calls read.
	IDs []string
}

func (q Query) holds(r Record) bool {
	switch {
	case !q.Since.IsZero() && r.At.Before(q.Since):
	case !q.Until.IsZero() && !r.At.Before(q.Until):
	case q.Source != "" && r.For.Source != q.Source:
	case q.Plan != "" && r.For.Plan != q.Plan:
	case q.Issue != 0 && r.For.Issue != q.Issue:
	case q.Role != "" && r.For.Role != q.Role:
	case q.Model != "" && r.Model != q.Model && r.AnsweredBy != q.Model:
	case q.Provider != "" && r.Provider != q.Provider:
	case q.Status != "" && r.Status != q.Status:
	case q.MinUSD > 0 && (r.Usage == nil || r.Usage.USD < q.MinUSD):
	case len(q.IDs) > 0 && !slices.Contains(q.IDs, r.ID):
	default:
		return true
	}
	return false
}

// Alive says whether the process pid runs, and has run since a moment: the
// same process, not another given its id after it ended.
type Alive func(pid int, since time.Time) bool

// Read reads the calls of the project at root that the query holds, in the
// order they began. A call that began and did not end is read from its start
// line, with the status alive says: Running while the process that began it
// is there (and has been since the call began), Lost when it is gone.
func Read(root string, q Query, alive Alive) ([]Record, error) {
	byID := map[string]Record{}
	outcomes := map[string]*Outcome{}
	err := filepath.WalkDir(Dir(root), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if d.IsDir() {
			if path == BodiesDir(root) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".jsonl") {
			return nil
		}
		return readFile(path, byID, outcomes)
	})
	if err != nil {
		return nil, err
	}
	var out []Record
	for id, r := range byID {
		// What became of an answer is said on a line of its own, maybe in
		// another file (a day later): it is put on its call here.
		if o := outcomes[id]; o != nil {
			r.Outcome = o
		}
		if r.Kind == KindStart {
			r.Status = Lost
			if alive != nil && alive(r.By.PID, r.At) {
				r.Status = Running
			}
		}
		if q.holds(r) {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].At.Equal(out[j].At) {
			return out[i].At.Before(out[j].At)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// readFile reads a file of the record: a call's line stands for its start,
// and what became of a call's answer is kept apart, for its call. A line
// that cannot be read (one cut short when its process ended) is passed over.
func readFile(path string, byID map[string]Record, outcomes map[string]*Outcome) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64<<10), 8<<20)
	for scanner.Scan() {
		var r Record
		if json.Unmarshal(scanner.Bytes(), &r) != nil || r.ID == "" {
			continue
		}
		switch r.Kind {
		case KindCall:
			// A record of before 2026-12-14 kept a use of nothing for a call
			// that ended badly and said nothing: it is read as not known.
			if u := r.Usage; u != nil && r.Status != StatusOK && u.Input+u.Cached+u.Output == 0 && u.USD == 0 {
				r.Usage = nil
			}
			byID[r.ID] = r
		case KindStart:
			if _, ended := byID[r.ID]; !ended {
				byID[r.ID] = r
			}
		case KindOutcome:
			if r.Outcome != nil {
				outcomes[r.ID] = r.Outcome
			}
		}
	}
	return scanner.Err()
}

// Find returns the call of an id, or of the start of one when it is the only
// call that starts so.
func Find(root, id string, alive Alive) (Record, error) {
	all, err := Read(root, Query{}, alive)
	if err != nil {
		return Record{}, err
	}
	var found []Record
	for _, r := range all {
		if r.ID == id {
			return r, nil
		}
		if strings.HasPrefix(r.ID, id) {
			found = append(found, r)
		}
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		return Record{}, fmt.Errorf("no call %s in the record", id)
	default:
		return Record{}, fmt.Errorf("%d calls start with %s: give more of the id", len(found), id)
	}
}

// Group is what the calls of one key used.
type Group struct {
	Key    string `json:"key"`
	Calls  int    `json:"calls"`
	Errors int    `json:"errors"`
	// Unfinished counts the calls that are running, or were lost.
	Unfinished int   `json:"unfinished"`
	Input      int64 `json:"input"`
	Cached     int64 `json:"cached"`
	Output     int64 `json:"output"`
	// USD is what the calls whose cost was said cost; UnknownUSD counts the
	// others.
	USD        float64 `json:"usd"`
	UnknownUSD int     `json:"unknown_usd"`
	MS         int64   `json:"ms"`
	Tools      int     `json:"tools"`
	// Thinking is the thinking of the calls that said how much of their
	// output was thinking, and ThinkingOf the output of those calls: the
	// share is the one over the other.
	Thinking   int64 `json:"thinking"`
	ThinkingOf int64 `json:"thinking_of"`
	// The phases of the calls that said them, and PhasedMS the time of
	// those calls.
	ThinkingMS int64 `json:"thinking_ms"`
	WritingMS  int64 `json:"writing_ms"`
	ToolsMS    int64 `json:"tools_ms"`
	PhasedMS   int64 `json:"phased_ms"`
	// Wasted counts the calls whose answer was of no use: it failed, timed
	// out, was stopped or lost, or the one that asked could not use it
	// (Unused of them). WastedMS and WastedUSD are what they took, of the
	// cost that is known.
	Wasted    int     `json:"wasted"`
	Unused    int     `json:"unused"`
	WastedMS  int64   `json:"wasted_ms"`
	WastedUSD float64 `json:"wasted_usd"`
}

// The keys Stats groups by.
var StatKeys = []string{"source", "role", "model", "provider", "status", "day", "plan", "issue", "step"}

// KeyOf is the key a call is grouped by.
func KeyOf(r Record, by string) string {
	switch by {
	case "source":
		return r.For.Source
	case "role":
		return r.For.Role
	case "model":
		if r.AnsweredBy != "" {
			return r.AnsweredBy
		}
		return r.Model
	case "provider":
		return r.Provider
	case "status":
		return r.Status
	case "day":
		return r.At.Local().Format("2006-01-02")
	case "plan":
		return r.For.Plan
	case "issue":
		if r.For.Issue == 0 {
			return ""
		}
		return strconv.Itoa(r.For.Issue)
	case "step":
		return r.For.Step
	}
	return ""
}

// Wasted says whether a call's answer was of no use, and why: it ended
// badly, was lost, or the one that asked could not use it. A call that is
// still running is not.
func Wasted(r Record) (bool, string) {
	switch {
	case r.Status == Running:
		return false, ""
	case r.Status == Lost:
		return true, "lost"
	case r.Status != StatusOK:
		return true, r.Status
	case r.Outcome != nil && !r.Outcome.Used:
		return true, "unused"
	}
	return false, ""
}

// Stats adds the calls up by a key ("" for one total), the most expensive
// first, then the most numerous.
func Stats(records []Record, by string) []Group {
	if by == "" {
		return StatsBy(records, nil)
	}
	return StatsBy(records, func(r Record) string { return KeyOf(r, by) })
}

// StatsBy adds the calls up by what key says of each (nil for one total).
func StatsBy(records []Record, key func(Record) string) []Group {
	groups := map[string]*Group{}
	var order []string
	for _, r := range records {
		key := func() string {
			if key == nil {
				return "all"
			}
			if k := key(r); k != "" {
				return k
			}
			return "(none)"
		}()
		g := groups[key]
		if g == nil {
			g = &Group{Key: key}
			groups[key] = g
			order = append(order, key)
		}
		g.Calls++
		g.MS += r.MS
		switch r.Status {
		case StatusOK:
		case Running, Lost:
			g.Unfinished++
		default:
			g.Errors++
		}
		if r.Tools != nil {
			g.Tools += r.Tools.Count
		}
		if wasted, _ := Wasted(r); wasted {
			g.Wasted++
			g.WastedMS += r.MS
			if r.Outcome != nil && !r.Outcome.Used {
				g.Unused++
			}
			if r.Usage != nil && r.Usage.USDKnown {
				g.WastedUSD += r.Usage.USD
			}
		}
		if p := r.Phases; p != nil {
			g.PhasedMS += r.MS
			for _, part := range []struct {
				ms  *int64
				sum *int64
			}{{p.Thinking, &g.ThinkingMS}, {p.Writing, &g.WritingMS}, {p.Tools, &g.ToolsMS}} {
				if part.ms != nil {
					*part.sum += *part.ms
				}
			}
		}
		if r.Usage == nil {
			if r.Kind == KindCall {
				g.UnknownUSD++
			}
			continue
		}
		g.Input += int64(r.Usage.Input)
		g.Cached += int64(r.Usage.Cached)
		g.Output += int64(r.Usage.Output)
		if r.Usage.Thinking != nil {
			g.Thinking += int64(*r.Usage.Thinking)
			g.ThinkingOf += int64(r.Usage.Output)
		}
		if r.Usage.USDKnown {
			g.USD += r.Usage.USD
		} else {
			g.UnknownUSD++
		}
	}
	out := make([]Group, 0, len(order))
	for _, key := range order {
		g := *groups[key]
		g.USD = math.Round(g.USD*1e6) / 1e6
		g.WastedUSD = math.Round(g.WastedUSD*1e6) / 1e6
		out = append(out, g)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].USD != out[j].USD {
			return out[i].USD > out[j].USD
		}
		return out[i].Calls > out[j].Calls
	})
	return out
}

// Size is how much room the record and the bodies it keeps take.
func Size(root string) (records, bodies int64) {
	_ = filepath.WalkDir(Dir(root), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		if strings.HasPrefix(path, BodiesDir(root)+string(filepath.Separator)) {
			bodies += info.Size()
		} else {
			records += info.Size()
		}
		return nil
	})
	return records, bodies
}

// Prune removes the record of the days before a day, and the bodies kept for
// them, and says how many days' folders went.
func Prune(root string, before time.Time) (int, error) {
	day := before.Local().Format("2006-01-02")
	removed := 0
	for _, dir := range []string{Dir(root), BodiesDir(root)} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return removed, err
		}
		for _, e := range entries {
			if !e.IsDir() || len(e.Name()) != len(day) || e.Name() >= day {
				continue
			}
			if _, err := time.Parse("2006-01-02", e.Name()); err != nil {
				continue
			}
			if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
				return removed, err
			}
			removed++
		}
	}
	return removed, nil
}

// Holds says whether the query holds a call.
func (q Query) Holds(r Record) bool { return q.holds(r) }

// ParseWhen reads a time as a person gives it: a day (2026-12-09), a day and
// a time (2026-12-09T10:00, in this computer's zone), RFC 3339, or a while
// ago (2h, 3d), from now.
func ParseWhen(s string, now time.Time) (time.Time, error) {
	for _, layout := range []string{"2006-01-02", "2006-01-02T15:04", "2006-01-02 15:04"} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t, nil
		}
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	if days, ok := strings.CutSuffix(s, "d"); ok {
		if n, err := strconv.Atoi(days); err == nil && n >= 0 {
			return now.Add(-time.Duration(n) * 24 * time.Hour), nil
		}
	}
	if d, err := time.ParseDuration(s); err == nil && d >= 0 {
		return now.Add(-d), nil
	}
	return time.Time{}, fmt.Errorf("%q is not a time: give 2026-12-09, 2026-12-09T10:00, or a while ago (2h, 3d)", s)
}

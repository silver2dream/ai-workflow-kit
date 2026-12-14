package calls

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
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
	default:
		return true
	}
	return false
}

// Read reads the calls of the project at root that the query holds, in the
// order they began. A call that began and did not end is read from its start
// line, with the status alive says: Running while its process is there, Lost
// when it is gone.
func Read(root string, q Query, alive func(pid int) bool) ([]Record, error) {
	byID := map[string]Record{}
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
		return readFile(path, byID)
	})
	if err != nil {
		return nil, err
	}
	var out []Record
	for _, r := range byID {
		if r.Kind == KindStart {
			r.Status = Lost
			if alive != nil && alive(r.By.PID) {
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

// readFile reads a file of the record: a call's line stands for its start.
// A line that cannot be read (one cut short when its process ended) is
// passed over.
func readFile(path string, byID map[string]Record) error {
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
		}
	}
	return scanner.Err()
}

// Find returns the call of an id, or of the start of one when it is the only
// call that starts so.
func Find(root, id string, alive func(int) bool) (Record, error) {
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

// Stats adds the calls up by a key ("" for one total), the most expensive
// first, then the most numerous.
func Stats(records []Record, by string) []Group {
	groups := map[string]*Group{}
	var order []string
	for _, r := range records {
		key := "all"
		if by != "" {
			key = KeyOf(r, by)
			if key == "" {
				key = "(none)"
			}
		}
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
		if r.Usage == nil {
			if r.Kind == KindCall {
				g.UnknownUSD++
			}
			continue
		}
		g.Input += int64(r.Usage.Input)
		g.Cached += int64(r.Usage.Cached)
		g.Output += int64(r.Usage.Output)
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

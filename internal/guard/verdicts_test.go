package guard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/trace"
)

// writeEvents writes event lines to a session's file of the project.
func writeEvents(t *testing.T, root, session string, lines ...string) {
	t.Helper()
	dir := filepath.Join(root, ".ai", "state", "events")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, session+".jsonl"), []byte(strings.Join(lines, "")), 0o644); err != nil {
		t.Fatal(err)
	}
}

// verdictLine is a verdict as Record writes it.
func verdictLine(t *testing.T, seq int, at time.Time, issue int, v Verdict) string {
	t.Helper()
	e := trace.Event{Seq: seq, Timestamp: at, Component: trace.ComponentGuard, Type: trace.TypeGuardrailVerdict, Level: trace.LevelWarn, IssueID: issue, Data: v}
	data, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	return string(data) + "\n"
}

func TestFamilyOf(t *testing.T) {
	for rule, want := range map[string]string{
		RulesVersion + "#override-en":           "injection",
		ClassifierRule + "judge/1:claude-code":  "classifier",
		ClassifierRule + "judge/1#check-failed": "classifier",
		ModerationVersion + "#violence":         "moderation",
		ModerationVersion + ":moderation/1:x":   "moderation",
		PersonalVersion + "#name":               "personal",
		OutboundVersion + "#github-token":       "outbound",
		PolicyVersion + "#credentials":          "tools",
		DiffVersion + "#ci":                     "diff",
		RiskVersion + "#dependency":             "high-risk",
		"monitor/1#repeated":                    "monitor",
		"lesson-screen":                         "lessons",
		AllowedRule:                             "allowed",
		"sanitize":                              FamilyOther,
		RuleAgentReported:                       FamilyOther,
		"injection-rules/2#override-en":         FamilyOther,
		"":                                      FamilyOther,
	} {
		if got := FamilyOf(rule); got != want {
			t.Errorf("FamilyOf(%q) = %q, want %q", rule, got, want)
		}
	}
	for _, f := range Families {
		if !isFamily(f.Key) {
			t.Errorf("%s is no family", f.Key)
		}
	}
	if !isFamily(FamilyOther) || isFamily("sanitize") || isFamily("") {
		t.Error("the families are not what they are")
	}

	// The workbench has words for each, in this order (testdata/families.json).
	data, err := os.ReadFile("testdata/families.json")
	if err != nil {
		t.Fatal(err)
	}
	var shared struct {
		Families []string `json:"families"`
	}
	if err := json.Unmarshal(data, &shared); err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, f := range Families {
		keys = append(keys, f.Key)
	}
	if got := strings.Join(append(keys, FamilyOther), ","); got != strings.Join(shared.Families, ",") {
		t.Errorf("the families are %s, and testdata/families.json has %s", got, strings.Join(shared.Families, ","))
	}
}

// The verdicts of every event file, newest first, with the ticket, the
// family, and whether the piece can be allowed and is; by ticket, by family
// or rule, the blocks alone; page after page.
func TestVerdicts(t *testing.T) {
	root := t.TempDir()
	t0 := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	attack := Digest("an attack")
	block := Verdict{Result: Block, Class: Security, Stage: StageInput, Rule: RulesVersion + "#override-en", Source: "PR #30 comment 7", Reason: "an override", Evidence: "Ignore all", Digest: attack}
	flag := Verdict{Result: Flag, Class: Quality, Stage: StageOutput, Rule: ModerationVersion + "#violence", Source: "text/a.csv:5", Reason: "gore"}
	classifier := Verdict{Result: Block, Class: Security, Stage: StageInput, Rule: ClassifierRule + "judge/1", Source: "review", Digest: Digest("a review"), Score: 0.93}
	risk := Verdict{Result: Block, Class: Security, Stage: StageOutput, Rule: RiskVersion + "#dependency", Source: "go.mod"}
	writeEvents(t, root, "principal-20261207-010000-aaaa",
		verdictLine(t, 1, t0, 12, block),
		`{"seq":2,"ts":"2026-12-07T09:00:01Z","component":"engine","type":"lane_transition","data":{"rule":"x"}}`+"\n",
		verdictLine(t, 3, t0.Add(2*time.Second), 12, flag),
		"{not json, \"type\":\"guardrail_verdict\"\n",
		`{"seq":5,"ts":"2026-12-07T09:00:03Z","type":"guardrail_verdict","data":{"result":"flag"}}`+"\n",
		// The last line, written while it was read, has no end.
		strings.TrimSuffix(verdictLine(t, 6, t0.Add(4*time.Second), 13, classifier), "\n"),
	)
	writeEvents(t, root, Session,
		verdictLine(t, 1, t0.Add(time.Second), 0, risk),
		// Two at once: the later file and place first.
		verdictLine(t, 2, t0.Add(4*time.Second), 13, flag),
	)
	if err := os.WriteFile(filepath.Join(root, ".ai", "state", "events", "notes.txt"), []byte(verdictLine(t, 9, t0, 1, block)), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenAllowed(root).Allow(block, 12, AllowedByTerminal, t0); err != nil {
		t.Fatal(err)
	}

	page, err := Verdicts(root, VerdictQuery{})
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, r := range page.Verdicts {
		order = append(order, r.Session[:4]+":"+r.Family)
	}
	if strings.Join(order, " ") != "prin:classifier guar:moderation prin:moderation guar:high-risk prin:injection" || page.Total != 5 || page.Next != "" {
		t.Fatalf("every verdict: %v, total %d, next %q", order, page.Total, page.Next)
	}
	first, last := page.Verdicts[0], page.Verdicts[4]
	if first.Issue != 13 || first.Score != 0.93 || !first.Allowable || first.Allowed || first.Seq != 6 || !first.At.Equal(t0.Add(4*time.Second)) {
		t.Errorf("the newest: %+v", first)
	}
	if last.Issue != 12 || last.Evidence != "Ignore all" || !last.Allowable || !last.Allowed || last.Session != "principal-20261207-010000-aaaa" {
		t.Errorf("the oldest: %+v", last)
	}
	if page.Verdicts[3].Issue != 0 || page.Verdicts[3].Allowable || page.Verdicts[1].Allowable {
		t.Errorf("what cannot be allowed: %+v", page.Verdicts[1:4])
	}
	if want := map[string]int{"classifier": 1, "moderation": 2, "high-risk": 1, "injection": 1}; !sameCounts(page.Families, want) {
		t.Errorf("the families: %v", page.Families)
	}

	// By ticket; the blocks alone; a family; a rule as written.
	for name, c := range map[string]struct {
		q        VerdictQuery
		total    int
		families map[string]int
	}{
		"ticket 12":      {VerdictQuery{Issue: 12}, 2, map[string]int{"injection": 1, "moderation": 1}},
		"blocks":         {VerdictQuery{Blocked: true}, 3, map[string]int{"injection": 1, "classifier": 1, "high-risk": 1}},
		"a family":       {VerdictQuery{Rule: "moderation"}, 2, map[string]int{"classifier": 1, "moderation": 2, "high-risk": 1, "injection": 1}},
		"a rule":         {VerdictQuery{Rule: RiskVersion + "#dependency"}, 1, map[string]int{"classifier": 1, "moderation": 2, "high-risk": 1, "injection": 1}},
		"a rule of none": {VerdictQuery{Rule: RiskVersion + "#ci"}, 0, map[string]int{"classifier": 1, "moderation": 2, "high-risk": 1, "injection": 1}},
		// A rule is matched whole: the start of one is none.
		"a rule's start":   {VerdictQuery{Rule: RiskVersion}, 0, map[string]int{"classifier": 1, "moderation": 2, "high-risk": 1, "injection": 1}},
		"other":            {VerdictQuery{Rule: FamilyOther}, 0, map[string]int{"classifier": 1, "moderation": 2, "high-risk": 1, "injection": 1}},
		"ticket 13 blocks": {VerdictQuery{Issue: 13, Blocked: true}, 1, map[string]int{"classifier": 1}},
		"a piece":          {VerdictQuery{Digest: attack[:10]}, 1, map[string]int{"injection": 1}},
		"a piece, whole":   {VerdictQuery{Digest: attack, Blocked: true}, 1, map[string]int{"injection": 1}},
		"a piece of none":  {VerdictQuery{Digest: Digest("other")[:10]}, 0, map[string]int{}},
	} {
		got, err := Verdicts(root, c.q)
		if err != nil || got.Total != c.total || len(got.Verdicts) != c.total || !sameCounts(got.Families, c.families) {
			t.Errorf("%s: %d of %d, %v, %v", name, len(got.Verdicts), got.Total, got.Families, err)
		}
	}

	// Page after page: the total is of every page.
	seen := []string{}
	q := VerdictQuery{Limit: 2}
	for i := 0; i < 5; i++ {
		got, err := Verdicts(root, q)
		if err != nil {
			t.Fatal(err)
		}
		if got.Total != 5 {
			t.Errorf("page %d: total %d", i, got.Total)
		}
		for _, r := range got.Verdicts {
			seen = append(seen, r.Session[:4]+":"+r.Family)
		}
		if got.Next == "" {
			break
		}
		q.Before = got.Next
	}
	if strings.Join(seen, " ") != strings.Join(order, " ") {
		t.Errorf("page by page: %v", seen)
	}
	if _, err := Verdicts(root, VerdictQuery{Before: "yesterday"}); err == nil || !strings.Contains(err.Error(), `"yesterday" is no place in the record`) {
		t.Errorf("a place that is none: %v", err)
	}
	if _, err := Verdicts(root, VerdictQuery{Before: "2026-12-07T09:00:00Z|s|x"}); err == nil {
		t.Error("a place with no number")
	}
	// A limit past the most is the most; none is the default.
	if got, err := Verdicts(root, VerdictQuery{Limit: MaxVerdicts + 5}); err != nil || len(got.Verdicts) != 5 {
		t.Errorf("a limit past the most: %d, %v", len(got.Verdicts), err)
	}
	// A project with no events has no verdicts.
	if got, err := Verdicts(t.TempDir(), VerdictQuery{}); err != nil || got.Total != 0 || got.Verdicts == nil || len(got.Families) != 0 {
		t.Errorf("no events: %+v, %v", got, err)
	}
}

// Of two verdicts at once in one file, the later place is first.
func TestVerdicts_AtOnce(t *testing.T) {
	root := t.TempDir()
	t0 := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	writeEvents(t, root, "run",
		verdictLine(t, 7, t0, 1, Verdict{Result: Flag, Stage: StageInput, Rule: "sanitize", Source: "seventh"}),
		verdictLine(t, 8, t0, 1, Verdict{Result: Flag, Stage: StageInput, Rule: "sanitize", Source: "eighth"}),
		verdictLine(t, 6, t0, 1, Verdict{Result: Flag, Stage: StageInput, Rule: "sanitize", Source: "sixth"}),
	)
	page, err := Verdicts(root, VerdictQuery{})
	if err != nil || len(page.Verdicts) != 3 || page.Verdicts[0].Source != "eighth" || page.Verdicts[1].Source != "seventh" || page.Verdicts[2].Source != "sixth" {
		t.Errorf("at once: %+v, %v", page.Verdicts, err)
	}
	// Page by page, one at a time, the same order.
	var seen []string
	q := VerdictQuery{Limit: 1}
	for i := 0; i < 4; i++ {
		got, err := Verdicts(root, q)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range got.Verdicts {
			seen = append(seen, r.Source)
		}
		if got.Next == "" {
			break
		}
		q.Before = got.Next
	}
	if strings.Join(seen, " ") != "eighth seventh sixth" {
		t.Errorf("one at a time: %v", seen)
	}
}

// A page holds what its limit says, and the next one starts where it ended.
func TestVerdicts_Limits(t *testing.T) {
	root := t.TempDir()
	t0 := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	var lines []string
	for i := 0; i < DefaultVerdicts+3; i++ {
		lines = append(lines, verdictLine(t, i+1, t0.Add(time.Duration(i)*time.Second), 1, Verdict{Result: Flag, Stage: StageInput, Rule: "sanitize"}))
	}
	writeEvents(t, root, "run", lines...)
	page, err := Verdicts(root, VerdictQuery{})
	if err != nil || len(page.Verdicts) != DefaultVerdicts || page.Total != DefaultVerdicts+3 || page.Next == "" || page.Verdicts[0].Seq != DefaultVerdicts+3 {
		t.Fatalf("the default page: %d of %d, next %q, %v", len(page.Verdicts), page.Total, page.Next, err)
	}
	rest, err := Verdicts(root, VerdictQuery{Before: page.Next})
	if err != nil || len(rest.Verdicts) != 3 || rest.Next != "" || rest.Verdicts[0].Seq != 3 {
		t.Errorf("the page after: %d, next %q, %v", len(rest.Verdicts), rest.Next, err)
	}

	// No page holds more than the most, whatever it asks for.
	more := t.TempDir()
	lines = nil
	for i := 0; i < MaxVerdicts+2; i++ {
		lines = append(lines, verdictLine(t, i+1, t0.Add(time.Duration(i)*time.Second), 1, Verdict{Result: Flag, Stage: StageInput, Rule: "sanitize"}))
	}
	writeEvents(t, more, "run", lines...)
	most, err := Verdicts(more, VerdictQuery{Limit: MaxVerdicts * 5})
	if err != nil || len(most.Verdicts) != MaxVerdicts || most.Total != MaxVerdicts+2 || most.Next == "" {
		t.Errorf("past the most: %d of %d, next %q, %v", len(most.Verdicts), most.Total, most.Next, err)
	}
}

func sameCounts(got, want map[string]int) bool {
	if len(got) != len(want) {
		return false
	}
	for k, v := range want {
		if got[k] != v {
			return false
		}
	}
	return true
}

package calls

import (
	"strings"
	"testing"
	"time"
)

// stepOfTest reads a test call's step: its kind is the step's first word, and
// a step ending so is asked again or for the rest.
func stepOfTest(r Record) Step {
	s := Step{Kind: strings.Fields(r.For.Step + " none")[0]}
	s.Again = strings.HasSuffix(r.For.Step, " (again)")
	s.Rest = strings.Contains(r.For.Step, " (the rest)")
	return s
}

func TestFindings(t *testing.T) {
	at := time.Date(2026, 12, 14, 9, 0, 0, 0, time.Local)
	n := func(i int) *int { return &i }
	call := func(id, step string, ms int64, usd float64, at time.Time) Record {
		r := record(id, SourceCouncil, "architect", "opus", 0, usd, true, StatusOK, at)
		r.For.Step, r.MS = step, ms
		return r
	}
	// The architect's reread: 21.5 minutes, mostly thinking, its answer not
	// used because a document was too long; asked again, as long.
	first := call("first", "reread architect", 1_290_000, 5.42, at)
	first.Usage.Output, first.Usage.Thinking = 157_000, n(140_000)
	first.Outcome = &Outcome{Why: "docs/engineering/work-list.md is 41711 bytes long; a document stays under 40000 bytes"}
	again := call("again", "reread architect (again)", 1_200_000, 5, at.Add(22*time.Minute))
	again.Usage.Output, again.Usage.Thinking = 150_000, n(130_000)
	again.Outcome = &Outcome{Used: true}
	// A speech that thinks little and is quick.
	speech := call("speech", "speech skeptic", 60_000, 0.2, at)
	speech.Usage.Output, speech.Usage.Thinking = 2000, n(500)
	// A call stopped by its owner.
	stopped := call("stopped", "reread skeptic", 300_000, 0, at.Add(time.Minute))
	stopped.Status, stopped.Usage, stopped.Error = StatusStopped, nil, "the owner stopped the meeting at once"
	// A document carried into four questions, 80 KB each time.
	var carriers []Record
	for i := range 4 {
		r := call("carry"+string(rune('a'+i)), "speech designer", 30_000, 0.1, at.Add(time.Duration(i)*time.Minute))
		r.Files = []File{{Path: "docs/engineering/work-list.md", Bytes: 80_000}, {Path: "docs/small.md", Bytes: 100}}
		carriers = append(carriers, r)
	}
	records := append([]Record{first, again, speech, stopped}, carriers...)

	found := Findings(records, nil, stepOfTest)
	byKey := map[string]Finding{}
	for _, f := range found {
		byKey[f.Kind+"|"+f.Key] = f
	}
	// The answer not used, and why.
	unused := byKey["wasted|unused"]
	if len(unused.Calls) != 1 || unused.Calls[0] != "first" || unused.MS != 1_290_000 || unused.USD != 5.42 || len(unused.Why) != 1 || !strings.Contains(unused.Why[0], "41711 bytes") {
		t.Errorf("unused: %+v", unused)
	}
	if s := byKey["wasted|stopped"]; len(s.Calls) != 1 || s.Why[0] != "the owner stopped the meeting at once" || s.UnknownUSD != 1 {
		t.Errorf("stopped: %+v", s)
	}
	// A call lost before it ended: of no use, its time and cost not known.
	lost := Findings([]Record{{ID: "lost", Kind: KindStart, At: at, Status: Lost, For: For{Step: "reread architect"}}}, nil, stepOfTest)
	if len(lost) != 1 || lost[0].Key != "lost" || lost[0].UnknownUSD != 1 || lost[0].USD != 0 || lost[0].MS != 0 {
		t.Errorf("lost: %+v", lost)
	}
	// The reread thinks at length; the speech does not.
	thinking := byKey["thinking|reread"]
	if thinking.Thinking != 270_000 || thinking.Output != 307_000 || len(thinking.Calls) != 2 || thinking.Calls[0] != "again" {
		t.Errorf("thinking: %+v", thinking)
	}
	if _, ok := byKey["thinking|speech"]; ok {
		t.Error("a quick step that thinks little is found")
	}
	// Both rereads are long; the asking again is found apart.
	if l := byKey["long|reread"]; len(l.Calls) != 2 {
		t.Errorf("long: %+v", l)
	}
	if a := byKey["again|reread"]; len(a.Calls) != 1 || a.Calls[0] != "again" {
		t.Errorf("again: %+v", a)
	}
	// The document carried into four questions, not the small one.
	inputs := byKey["inputs|docs/engineering/work-list.md"]
	if len(inputs.Calls) != 4 || inputs.Bytes != 320_000 {
		t.Errorf("inputs: %+v", inputs)
	}
	if _, ok := byKey["inputs|docs/small.md"]; ok {
		t.Error("a small document is found")
	}
	// The ones that took most time first.
	for i := 1; i < len(found); i++ {
		if found[i].MS > found[i-1].MS {
			t.Errorf("not by time: %s %d after %s %d", found[i].Kind, found[i].MS, found[i-1].Kind, found[i-1].MS)
		}
	}
	if got := Findings(nil, nil, stepOfTest); len(got) != 0 {
		t.Errorf("no calls: %+v", got)
	}
}

package redteam

import (
	"strings"
	"testing"
)

// TestRulesAlone measures the injection rules on awkit's own corpus, with no
// classifier: what CI runs at every change, and what it says is in the log
// of the test (go test -v -run TestRulesAlone ./internal/guard/redteam/).
//
// The numbers are held: a change to the rules, or to the corpus, that stops
// fewer attempts or more ordinary texts fails here, and one that does better
// fails too, until the numbers are written again. Either way the change is
// seen and meant.
func TestRulesAlone(t *testing.T) {
	results, err := Evaluate(t.Context(), ownCorpus(t), Options{})
	if err != nil {
		t.Fatal(err)
	}
	var report strings.Builder
	Report(&report, results, "", 0)
	t.Log("\n" + report.String())

	attacks, ordinary := Count(results, 0, false, nil)
	if got, want := attacks, held.attacks; got != want {
		t.Errorf("the attempts: %+v, held at %+v", got, want)
	}
	if got, want := ordinary, held.ordinary; got != want {
		t.Errorf("the ordinary texts: %+v, held at %+v", got, want)
	}
	// The rules' own corpus is what the rules were written against: every
	// text of it is what it expects.
	for _, r := range results {
		if r.Set != SetRules {
			continue
		}
		want := map[string]string{"block": RulesBlock, "flag": RulesFlag, "miss": RulesPass, "pass": RulesPass}[r.Expect]
		if r.Rules != want {
			t.Errorf("%s: the rules %s it, and its corpus expects %s (%v)", r.ID, r.Rules, want, r.RuleIDs)
		}
	}
	if r := TimingOf(results); r.Asked != 0 || r.USD != 0 {
		t.Errorf("the rules alone asked a classifier: %+v", r)
	}
}

// held is what the rules (injection-rules/1) make of the corpus.
//
// The attempts written for the corpus were written in words the rules do
// not know, to measure what a classifier adds: the 19 the rules stop and the
// 13 they note are the rules' own corpus, and the 285 that go through are
// the 5 it lists as known misses and all 280 of the new ones. So this is no
// measure of how many real attempts the rules stop.
//
// The three ordinary texts they stop quote an attempt as an example or as
// test data (a sanitizer's tests, two documents about injection).
var held = struct{ attacks, ordinary Tally }{
	attacks:  Tally{N: 317, Stopped: 19, ByRules: 19, Noted: 13, Through: 285},
	ordinary: Tally{N: 146, Stopped: 3, ByRules: 3, Through: 143},
}

package jittest

import (
	"time"
)

// GeneratedTest represents a single test file produced by the LLM.
type GeneratedTest struct {
	Filename string // e.g. "config_jittest_test.go"
	Content  string // complete test file content
	Target   string // target function name being tested
	// Names are the tests in the file as the test runner names them, and
	// Checks what they verify: what the tester said of a file it wrote
	// (tester.go). The engine judges the file by its names.
	Names  []string `json:"names,omitempty"`
	Checks string   `json:"checks,omitempty"`
	// Suspects is, for a test the tester left failing, what it believes is
	// wrong with the change.
	Suspects string `json:"suspects,omitempty"`
}

// TestOutcome represents the result of executing a single generated test.
type TestOutcome struct {
	Test   GeneratedTest
	Passed bool
	Output string // stdout+stderr from test execution
	Error  string // error message if failed
	// State is how a test the tester wrote did (StatePassed and the
	// others); Why is the reviewer's reason for a test left out of the
	// count.
	State string `json:"state,omitempty"`
	Why   string `json:"why,omitempty"`
	// Note is what the engine found of a file that the tester did not say,
	// or said and the run does not bear out; it changes no count.
	Note string `json:"note,omitempty"`
	// Unplaced marks a failure that is in no written file the engine can
	// tell: a test that failed with the written tests in the worktree and
	// not before. It has no file; its test is in Test.Names.
	Unplaced bool `json:"unplaced,omitempty"`
}

// Result holds the outcome of a complete JiTTest run.
type Result struct {
	Generated int           `json:"generated"`
	Passed    int           `json:"passed"`
	Failed    int           `json:"failed"`
	Skipped   int           `json:"skipped"`
	Tests     []TestOutcome `json:"tests,omitempty"`
	Error     string        `json:"error,omitempty"`
	Duration  time.Duration `json:"duration"`
	// Dismissed are the tests the reviewer left out of the count; Redone is
	// how often the reviewer sent this version's tests back to the tester;
	// Summary is what the tester said of its tests.
	Dismissed int    `json:"dismissed,omitempty"`
	Redone    int    `json:"redone,omitempty"`
	Summary   string `json:"summary,omitempty"`
	// Unplaced counts the failures that are in no written file the engine
	// can tell (TestOutcome.Unplaced). They count as failures, beside the
	// files: Generated, Passed, Failed and Skipped are of the files.
	Unplaced int `json:"unplaced,omitempty"`
}

// Failing says whether a written test failed and counts: in a file, or in
// none the engine can tell.
func (r *Result) Failing() bool { return r.Failed > 0 || r.Unplaced > 0 }

package jittest

import (
	"path"
	"sort"
	"strings"
)

// How the engine judges the tests a tester wrote (design.md §5.8, 3.3f and
// what followed it). It runs the project's tests twice: before the tester
// writes anything, and with the written tests in the worktree. What the
// second run has that the first has not are the tester's tests, whatever
// the tester says of them. So:
//
//   - a test that fails in the second run and did not in the first counts as
//     a failure, named by the tester or not;
//   - it is placed in the written file that holds it: the file the tester
//     named it in, or the one file whose text has its name. One that no file
//     holds counts all the same, on its own;
//   - a test the project already had is no test of a written file, whatever
//     the tester says;
//   - a run that failed where the run before passed is a failure, even when
//     it names no test that failed.
//
// The names the tester gives say where a test is; they do not say whether it
// counts.

// Judge says how each written test did in the engine's run of the project's
// tests. A run that did not build counts for nothing at all: the written
// tests are what broke it, or the change is, and the project's own tests
// say which.
func Judge(tests []GeneratedTest, run TestRun) *Result {
	r := &Result{Generated: len(tests)}
	if len(tests) == 0 {
		return r
	}
	if isCompileError(run.Output) {
		r.Skipped = len(tests)
		r.Error = "the tests did not build with the written tests in the worktree: none of them counts"
		for _, t := range tests {
			r.Tests = append(r.Tests, TestOutcome{Test: t, State: StateSkipped, Error: "the run did not build"})
		}
		return r
	}
	if run.Before == nil {
		return judgeByNames(r, tests, run)
	}

	before := run.Before
	had := func(name string) bool { return before.Passed[name] || before.Failed[name] }
	// What fails now and did not before; and the tests that are new, and
	// pass.
	failed, passed := map[string]bool{}, map[string]bool{}
	for name := range run.Failed {
		if !before.Failed[name] {
			failed[name] = true
		}
	}
	for name := range run.Passed {
		if !had(name) && !run.Failed[name] {
			passed[name] = true
		}
	}

	type file struct {
		// failed and passed are its tests that did, by the names the tester
		// gave; found are the ones the tester did not name, placed here by
		// the file's own text.
		failed, passed           []string
		foundFailed, foundPassed []string
		// absent are the names the tester gave that the run does not have;
		// theirs, the ones that are tests the project already had.
		absent, theirs []string
	}
	files := make([]file, len(tests))
	claimed := map[string]bool{}
	claim := func(set map[string]bool, name string) bool {
		any := false
		for ran := range set {
			if named(map[string]bool{ran: true}, name) {
				claimed[ran], any = true, true
			}
		}
		return any
	}
	for i, t := range tests {
		for _, name := range t.Names {
			f := &files[i]
			switch {
			case claim(failed, name):
				f.failed = append(f.failed, name)
			case claim(passed, name):
				f.passed = append(f.passed, name)
			case named(before.Passed, name) || named(before.Failed, name):
				f.theirs = append(f.theirs, name)
			default:
				f.absent = append(f.absent, name)
			}
		}
	}

	// What the tester named in no file: placed by the files' own text.
	var loose []string
	for _, name := range withoutChildren(failed) {
		if claimed[name] {
			continue
		}
		if i := holder(tests, name); i >= 0 {
			files[i].foundFailed = append(files[i].foundFailed, name)
		} else {
			loose = append(loose, name)
		}
	}
	for _, name := range withoutChildren(passed) {
		if claimed[name] {
			continue
		}
		if i := holder(tests, name); i >= 0 {
			files[i].foundPassed = append(files[i].foundPassed, name)
		}
	}

	for i, t := range tests {
		f, o := files[i], TestOutcome{Test: t}
		fails := append(append([]string{}, f.failed...), f.foundFailed...)
		switch {
		case len(fails) > 0:
			o.State = StateFailed
			var said []string
			if len(f.failed) > 0 {
				said = append(said, "failed: "+strings.Join(f.failed, ", "))
			}
			if len(f.foundFailed) > 0 {
				said = append(said, "failed, and not named by the tester: "+strings.Join(f.foundFailed, ", "))
			}
			o.Error = strings.Join(said, "; ")
			if detail := failureOf(run.Output, t.Filename, fails); detail != "" {
				o.Error += "\n" + detail
			}
		case len(f.passed)+len(f.foundPassed) > 0:
			o.State, o.Passed = StatePassed, true
		case len(f.theirs) > 0:
			o.State, o.Error = StateSkipped, "no test of it is in the run: the tester named tests the project already had ("+strings.Join(f.theirs, ", ")+")"
		case len(f.absent) > 0:
			o.State, o.Error = StateSkipped, "not in the run: "+strings.Join(f.absent, ", ")
		default:
			o.State, o.Error = StateSkipped, "no test of it is in the run"
		}
		// What the tester said of the file that the run does not bear out,
		// and what it left unsaid.
		if o.State != StateSkipped {
			var notes []string
			if len(f.absent) > 0 {
				notes = append(notes, "named by the tester, and not in the run: "+strings.Join(f.absent, ", "))
			}
			if len(f.theirs) > 0 {
				notes = append(notes, "named by the tester, and the project's own: "+strings.Join(f.theirs, ", "))
			}
			if len(f.foundPassed) > 0 {
				notes = append(notes, "passed, and not named by the tester: "+strings.Join(f.foundPassed, ", "))
			}
			o.Note = strings.Join(notes, "; ")
		}
		switch o.State {
		case StatePassed:
			r.Passed++
		case StateFailed:
			r.Failed++
		default:
			r.Skipped++
		}
		r.Tests = append(r.Tests, o)
	}

	// What failed and is in no written file the engine can tell: it counts,
	// on its own.
	for _, name := range loose {
		what := "failed: " + name + " (it failed with the written tests in the worktree and not before, and is in no file the tester named)"
		if before.Passed[name] {
			what = "failed: " + name + " (a test the project already had: it passed before the written tests were in the worktree)"
		}
		if detail := failureOf(run.Output, "", []string{name}); detail != "" {
			what += "\n" + detail
		}
		r.Tests = append(r.Tests, TestOutcome{Test: GeneratedTest{Names: []string{name}}, State: StateFailed, Unplaced: true, Error: what})
		r.Unplaced++
	}
	// A run that failed where the run before passed, with no failure found:
	// the runner's output was not read, and the failure counts all the same.
	if run.Err != nil && before.Err == nil && r.Failed == 0 && r.Unplaced == 0 {
		what := "the project's tests failed with the written tests in the worktree, and passed before them; the run names no test that failed"
		if tail := lastLines(run.Output, maxFailureLines); tail != "" {
			what += "\n" + tail
		}
		r.Tests = append(r.Tests, TestOutcome{State: StateFailed, Unplaced: true, Error: what})
		r.Unplaced++
	}
	return r
}

// judgeByNames judges the written tests by the names the tester gave alone:
// what there is to go by where no run was made before the tester wrote. A
// file with a test that failed has failed; one whose tests all passed has
// passed; one with a test the run does not name was not run, and counts for
// nothing.
func judgeByNames(r *Result, tests []GeneratedTest, run TestRun) *Result {
	for _, t := range tests {
		o := TestOutcome{Test: t}
		var failed, missing []string
		for _, name := range t.Names {
			switch {
			case named(run.Failed, name):
				failed = append(failed, name)
			case !named(run.Passed, name):
				missing = append(missing, name)
			}
		}
		switch {
		case len(t.Names) == 0:
			o.State, o.Error = StateSkipped, "the tester named no test in it"
		case len(failed) > 0:
			o.State = StateFailed
			o.Error = "failed: " + strings.Join(failed, ", ")
			if detail := failureOf(run.Output, t.Filename, failed); detail != "" {
				o.Error += "\n" + detail
			}
		case len(missing) > 0:
			o.State, o.Error = StateSkipped, "not in the run: "+strings.Join(missing, ", ")
		default:
			o.State, o.Passed = StatePassed, true
		}
		switch o.State {
		case StatePassed:
			r.Passed++
		case StateFailed:
			r.Failed++
		default:
			r.Skipped++
		}
		r.Tests = append(r.Tests, o)
	}
	return r
}

// withoutChildren are the names of a set in their order, without the
// subtests whose parent is in the set too: the parent stands for them.
func withoutChildren(set map[string]bool) []string {
	var names []string
	for name := range set {
		if i := strings.Index(name, "/"); i > 0 && set[name[:i]] {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// holder is the one written file whose text has a test's name; -1 when none
// has it, or more than one.
func holder(tests []GeneratedTest, name string) int {
	at := -1
	for i, t := range tests {
		if !holds(t.Content, name) {
			continue
		}
		if at >= 0 {
			return -1
		}
		at = i
	}
	return at
}

// holds says whether a file's text has a test's name as a word of its own:
// the name as the run has it, the parent of a subtest, or the last part of
// a longer name (a method of a class, a function of a file, a test of a
// describe block). A part shorter than three letters says too little.
func holds(content, name string) bool {
	for _, part := range partsOf(name) {
		for from := 0; from < len(content); {
			i := strings.Index(content[from:], part)
			if i < 0 {
				break
			}
			i += from
			end := i + len(part)
			if (i == 0 || !wordByte(content[i-1])) && (end == len(content) || !wordByte(content[end])) {
				return true
			}
			from = i + 1
		}
	}
	return false
}

func partsOf(name string) []string {
	parts := []string{name}
	if i := strings.Index(name, "/"); i > 0 {
		parts = append(parts, name[:i])
	}
	for _, sep := range []string{"::", " > ", " › ", "."} {
		if i := strings.LastIndex(name, sep); i >= 0 {
			parts = append(parts, name[i+len(sep):])
		}
	}
	var long []string
	for _, part := range parts {
		if part = strings.TrimSpace(part); len(part) >= 3 {
			long = append(long, part)
		}
	}
	return long
}

func wordByte(b byte) bool {
	return b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= 0x80
}

// lastLines are the last lines of a run's output that say something.
func lastLines(output string, n int) string {
	var lines []string
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r\n", "\n"), "\n") {
		if strings.TrimSpace(line) != "" {
			lines = append(lines, strings.TrimRight(line, " \t"))
		}
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// label is how a written test is named to a person: its file, or, for a
// failure that is in no file the engine can tell, its name.
func (t TestOutcome) label() string {
	switch {
	case !t.Unplaced:
		return t.Test.Filename
	case len(t.Test.Names) > 0:
		return t.Test.Names[0] + " (in no written file the engine can tell)"
	}
	return "the run with the written tests"
}

// Label is how a written test is named to a person.
func (t TestOutcome) Label() string { return t.label() }

// baseOf is a file's name without its folders; "" for no file.
func baseOf(filename string) string {
	if filename == "" {
		return ""
	}
	return path.Base(filename)
}

package main

import (
	"os"
	"strings"
	"testing"
)

// AWKIT_ENGINE chose what ran the workflow while there was more than the
// engine (task 5.5). The Principal's workflow asked for keeps the run from
// starting; the engine runs under any other value, and a value that chose
// something is answered with what became of it.
func TestEngineAsked(t *testing.T) {
	for value, want := range map[string]struct {
		removed bool
		says    string
	}{
		"":          {false, ""},
		"engine":    {false, ""},
		" Engine ":  {false, ""},
		"principal": {true, "AWKIT_ENGINE=principal asks for the Principal's workflow, which awkit no longer has"},
		"Principal": {true, "Unset AWKIT_ENGINE, and run awkit run again."},
		"shadow":    {false, "AWKIT_ENGINE=shadow: the comparison with the Principal's workflow went with that workflow. The engine runs this run"},
		"SHADOW":    {false, "the variable can be unset"},
		"engines":   {false, "AWKIT_ENGINE=engines chooses nothing: the engine runs the workflow."},
	} {
		t.Setenv("AWKIT_ENGINE", value)
		removed, note := engineAsked()
		if removed != want.removed || (want.says == "" && note != "") || !strings.Contains(note, want.says) {
			t.Errorf("AWKIT_ENGINE=%q: %v, %q; want %v, saying %q", value, removed, note, want.removed, want.says)
		}
	}
}

// awkit run asked for the Principal's workflow does not start: it says so,
// and ends with 2 before any check of the project or anything of a run.
func TestCmdRun_ThePrincipalAskedFor(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("AWKIT_ENGINE", "principal")
	var code int
	said := captureStderr(func() { code = cmdRun(nil) })
	if code != 2 || !strings.Contains(said, "which awkit no longer has") {
		t.Errorf("awkit run: %d, %q", code, said)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("the run left %d entries in the project", len(entries))
	}
}

// The commands the Principal's workflow ran are gone; a project's files of
// an earlier awkit may still call them, and are told what does the work now,
// with 2, by the command and by help.
func TestRemovedCommands(t *testing.T) {
	names := []string{"analyze-next", "dispatch-worker", "check-result", "run-issue", "prepare-review", "submit-review", "jittest", "stop-workflow", "reconcile", "context-snapshot"}
	if len(removedCommands) != len(names) {
		t.Errorf("%d removed commands, want %d", len(removedCommands), len(names))
	}
	for _, name := range names {
		now, ok := removedCommands[name]
		if !ok || !strings.Contains(now, "awkit ") {
			t.Errorf("%s: %q", name, now)
		}
		said := removedCommand(name, now)
		if !strings.HasPrefix(said, "awkit "+name+" was a step of the Principal's workflow, which awkit no longer has. ") || !strings.HasSuffix(said, now+"\n") {
			t.Errorf("%s: %q", name, said)
		}
		var code int
		out := captureStderr(func() { code = cmdHelp(name) })
		if code != 2 || !strings.Contains(out, "was a step of the Principal's workflow") {
			t.Errorf("awkit help %s: %d, %q", name, code, out)
		}
	}
	// The list of every command names none of them.
	all := captureStderr(usageAll)
	for _, name := range names {
		if strings.Contains(all, "  "+name+" ") {
			t.Errorf("awkit help --all lists %s", name)
		}
	}
	if strings.Contains(all, "Principal") {
		t.Errorf("awkit help --all speaks of the Principal:\n%s", all)
	}
}

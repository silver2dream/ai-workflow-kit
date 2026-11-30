package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/engine"
)

// awkit lane names one ticket, and what to do with it.
func TestCmdLane_WhatItTakes(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, c := range []struct {
		args []string
		code int
	}{
		{nil, 2},
		{[]string{"--help"}, 0},
		{[]string{"merge", "5"}, 2},
		{[]string{"approve"}, 2},
		{[]string{"approve", "five"}, 2},
		{[]string{"approve", "0"}, 2},
		{[]string{"approve", "5", "6"}, 2},
		{[]string{"approve", "5", "--note", "x"}, 2},
		{[]string{"reject", "--bogus", "5"}, 2},
	} {
		if code := cmdLane(c.args); code != c.code {
			t.Errorf("%v: %d, want %d", c.args, code, c.code)
		}
	}
	// With no run the command waits in the inbox, flags before the issue
	// or after it.
	for _, args := range [][]string{{"reject", "5", "--note", "Pin it."}, {"reject", "--note", "Pin it.", "5"}} {
		if code := cmdLane(args); code != 0 {
			t.Fatalf("%v: %d", args, code)
		}
	}
	pending, err := engine.Pending(".")
	if err != nil || len(pending) != 2 || pending[0].Kind != engine.CommandReject || pending[0].Issue != 5 || pending[0].Args["note"] != "Pin it." || pending[0].By != "awkit lane" {
		t.Errorf("pending: %+v, %v", pending, err)
	}
}

// What awkit lane says: the next run takes it when none goes; what the
// engine answered when one does, or that it has not answered yet.
func TestSendLane(t *testing.T) {
	root := t.TempDir()
	var out bytes.Buffer
	if code := sendLane(&out, root, engine.Command{Kind: engine.CommandApprove, Issue: 7}, false, time.Second); code != 0 ||
		!strings.Contains(out.String(), "No run is going: the engine takes it") {
		t.Errorf("no run: %d %q", code, out.String())
	}
	out.Reset()
	if code := sendLane(&out, root, engine.Command{Kind: engine.CommandApprove, Issue: 7}, true, 50*time.Millisecond); code != 0 ||
		!strings.Contains(out.String(), "it has not answered yet") {
		t.Errorf("no answer: %d %q", code, out.String())
	}
}

// Each subcommand gives its command: the ticket, and what goes with it; or
// says what is wrong with its words.
func TestLaneCommand(t *testing.T) {
	long := strings.Repeat("字", 4001)
	for _, c := range []struct {
		name  string
		words []string
		note  string
		want  string // kind issue args, or the problem
	}{
		{"pause", []string{"5"}, "", "pause 5 map[]"},
		{"pause", []string{"#5"}, "Not util.go.", "pause 5 map[note:Not util.go.]"},
		{"pause", []string{"5"}, long, "the note is longer than 4000 characters"},
		{"resume", []string{"5"}, "", "resume 5 map[]"},
		{"resume", []string{"5"}, "x", "--note goes with reject, pause and note"},
		{"cancel", []string{"5", "6"}, "", "name one ticket by its issue number"},
		{"cancel", nil, "", "name one ticket by its issue number"},
		{"note", []string{"5", "Use", "the", "clock."}, "", "note 5 map[note:Use the clock.]"},
		{"note", []string{"5"}, "Use the clock.", "note 5 map[note:Use the clock.]"},
		{"note", []string{"5"}, "", `say the note: awkit lane note <issue> "what to know"`},
		{"note", []string{"5", " "}, "", `say the note: awkit lane note <issue> "what to know"`},
		{"priority", []string{"5", "2"}, "", "priority 5 map[priority:2]"},
		{"priority", []string{"5", "0"}, "", "priority 5 map[priority:0]"},
		{"priority", []string{"5", "100"}, "", `"100" is no priority: 1 (first) to 99, or 0 for none`},
		{"priority", []string{"5"}, "", "say the priority: 1 (first) to 99, or 0 for none"},
		{"priority", []string{"5", "1", "2"}, "", "say the priority: 1 (first) to 99, or 0 for none"},
		{"pin", []string{"5", "#3", "8"}, "", "pin 0 map[issues:5,3,8]"},
		{"pin", nil, "", "name the tickets by their issue numbers"},
		{"pin", []string{"5", "x"}, "", `"x" is no issue number`},
		{"unpin", []string{"3"}, "", "unpin 0 map[issues:3]"},
		{"hold", []string{"5"}, "", "hold_merge 5 map[]"},
		{"release", []string{"5"}, "", "release_merge 5 map[]"},
		{"parallel", []string{"3"}, "", "set_parallel 0 map[parallel:3]"},
		{"parallel", []string{"0"}, "", `"0" is not a number of steps: 1 or more`},
		{"parallel", nil, "", "say how many steps at once, one number"},
		{"approve", []string{"five"}, "", `"five" is no issue number`},
	} {
		cmd, problem := laneCommand(c.name, laneKinds[c.name], c.words, c.note)
		got := problem
		if problem == "" {
			if cmd.By != "awkit lane" {
				t.Errorf("%s %v: by %q", c.name, c.words, cmd.By)
			}
			got = fmt.Sprintf("%s %d %v", cmd.Kind, cmd.Issue, cmd.Args)
		}
		if got != c.want {
			t.Errorf("%s %v --note %q: %q, want %q", c.name, c.words, c.note, got, c.want)
		}
	}
}

// awkit lane parallel needs a run going; the others wait for the next one.
func TestCmdLane_Parallel(t *testing.T) {
	t.Chdir(t.TempDir())
	if code := cmdLane([]string{"parallel", "3"}); code != 1 {
		t.Errorf("no run: %d", code)
	}
	if pending, _ := engine.Pending("."); len(pending) != 0 {
		t.Errorf("sent with no run: %+v", pending)
	}
	if code := cmdLane([]string{"pin", "3", "--", "4"}); code != 0 {
		t.Errorf("pin: %d", code)
	}
	if code := cmdLane([]string{"note", "3", "--note", "Mind the clock."}); code != 0 {
		t.Errorf("note: %d", code)
	}
	pending, _ := engine.Pending(".")
	if len(pending) != 2 || pending[0].Args["issues"] != "3,4" || pending[1].Args["note"] != "Mind the clock." {
		t.Errorf("pending: %+v", pending)
	}
}

// What awkit lane says the engine answered, of a ticket and of the run.
func TestSendLane_TheAnswer(t *testing.T) {
	root := t.TempDir()
	answer := func(reason string) {
		go func() {
			for {
				pending, _ := engine.Pending(root)
				if len(pending) > 0 {
					c := pending[0]
					data, _ := json.Marshal(engine.Reply{ID: c.ID, Kind: c.Kind, Result: engine.Applied, Reason: reason, At: time.Now()})
					out := filepath.Join(root, filepath.FromSlash(engine.OutboxDir))
					_ = os.MkdirAll(out, 0o755)
					_ = os.WriteFile(filepath.Join(out, ".x"), data, 0o644)
					_ = os.Rename(filepath.Join(out, ".x"), filepath.Join(out, c.ID+".json"))
					_ = os.Remove(filepath.Join(root, filepath.FromSlash(engine.InboxDir), c.ID+".json"))
					return
				}
				time.Sleep(5 * time.Millisecond)
			}
		}()
	}
	var out bytes.Buffer
	answer("its priority is 2")
	if code := sendLane(&out, root, engine.Command{Kind: engine.CommandPriority, Issue: 7}, true, 5*time.Second); code != 0 || out.String() != "#7: its priority is 2.\n" {
		t.Errorf("of a ticket: %d %q", code, out.String())
	}
	out.Reset()
	answer("this run runs up to 3 steps at once")
	if code := sendLane(&out, root, engine.Command{Kind: engine.CommandParallel}, true, 5*time.Second); code != 0 || out.String() != "This run runs up to 3 steps at once.\n" {
		t.Errorf("of the run: %d %q", code, out.String())
	}
	out.Reset()
	answer("")
	if code := sendLane(&out, root, engine.Command{Kind: engine.CommandPin}, true, 5*time.Second); code != 0 || out.String() != "Done.\n" {
		t.Errorf("no reason: %d %q", code, out.String())
	}
}

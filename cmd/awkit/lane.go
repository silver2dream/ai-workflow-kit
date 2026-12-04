package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/silver2dream/ai-workflow-kit/internal/engine"
	"github.com/silver2dream/ai-workflow-kit/internal/lanenote"
)

func usageLane() {
	fmt.Fprint(os.Stderr, `Tell the engine what to do with a ticket

Usage:
  awkit lane approve <issue>
  awkit lane reject <issue> [--note "what to change"]
  awkit lane pause <issue> [--note "what to correct"]
  awkit lane resume <issue>
  awkit lane cancel <issue>
  awkit lane note <issue> "what to know"
  awkit lane priority <issue> <1-99, or 0 for none>
  awkit lane pin <issue> [<issue>...]
  awkit lane unpin <issue> [<issue>...]
  awkit lane hold <issue>
  awkit lane release <issue>
  awkit lane parallel <n>

Commands:
  approve   Approve the high-risk change of a ticket that waits for you: it
            goes to the merge queue.
  reject    Return it to its implementer. The note, when given, goes to the
            next implementer as your word.
  pause     Pause a ticket. What is being done on it stops at once (the
            implementer writing it, its review, its merge), and is done again
            from the start when you resume it. The note says what you paused
            it to correct: the next implementer and review are given it.
  resume    Let a paused ticket go on from where it was; or one that waits
            for you go on, as taking its label off on GitHub would.
  cancel    Stop working on a ticket: what is being done on it stops at
            once, and it is no longer a ticket (its task label is taken
            off). Its pull request is left to you.
  note      Add a note to a ticket: its next implementer and review are given it,
            as your word beside the ticket.
  priority  Set a ticket's priority: 1 goes first, and a ticket without one
            after every ticket with one. It goes to what the ticket waits
            for, and orders the merge queue too. 0 takes it off.
  pin       Pin tickets in a group to be done together: after the tickets
            with a priority, before the others. Pinning again moves them to
            the new group.
  unpin     Take tickets out of their groups.
  hold      Do not merge a ticket yet: it is written and reviewed, and the
            merge queue passes it over until you release it.
  release   Let a held ticket be merged in its turn.
  parallel  Set how many steps the run that goes runs at once, for this run.
            engine.max_parallel in .ai/config.yaml sets it for every run.

The engine takes a command at once when it runs; otherwise when the next
"awkit run" starts. "awkit status" shows the tickets, and what waits for you.
`)
}

// laneKinds are the subcommands of awkit lane, and the commands they give.
var laneKinds = map[string]string{
	"approve":  engine.CommandApprove,
	"reject":   engine.CommandReject,
	"pause":    engine.CommandPause,
	"resume":   engine.CommandResume,
	"cancel":   engine.CommandCancel,
	"note":     engine.CommandNote,
	"priority": engine.CommandPriority,
	"pin":      engine.CommandPin,
	"unpin":    engine.CommandUnpin,
	"hold":     engine.CommandHold,
	"release":  engine.CommandRelease,
	"parallel": engine.CommandParallel,
}

func cmdLane(args []string) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		usageLane()
		if len(args) == 0 {
			return 2
		}
		return 0
	}
	name := args[0]
	kind, ok := laneKinds[name]
	if !ok {
		errorf("awkit lane: unknown command %q (awkit lane --help lists them)\n", name)
		return 2
	}
	fs := flag.NewFlagSet("lane "+name, flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.Usage = usageLane
	note := fs.String("note", "", "")
	// The words may come before the flags, or after them.
	rest := args[1:]
	var words []string
	for len(rest) > 0 {
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		rest = fs.Args()
		if len(rest) > 0 {
			words = append(words, rest[0])
			rest = rest[1:]
		}
	}
	c, problem := laneCommand(name, kind, words, *note)
	if problem != "" {
		errorf("awkit lane %s: %s\n", name, problem)
		return 2
	}
	run, found := engine.ReadRun(".")
	going := found && run.Alive(time.Now())
	if kind == engine.CommandParallel && !going {
		errorf("awkit lane parallel: no run is going. engine.max_parallel in .ai/config.yaml (or the workbench's settings) sets how many steps a run runs at once\n")
		return 1
	}
	return sendLane(os.Stdout, ".", c, going, 10*time.Second)
}

// laneCommand is the command a subcommand gives, from its words and its
// note; or what is wrong with them.
func laneCommand(name, kind string, words []string, note string) (engine.Command, string) {
	c := engine.Command{Kind: kind, By: "awkit lane"}
	issue := func(word string) (int, string) {
		n, err := strconv.Atoi(strings.TrimPrefix(word, "#"))
		if err != nil || n < 1 {
			return 0, fmt.Sprintf("%q is no issue number", word)
		}
		return n, ""
	}
	switch kind {
	case engine.CommandPin, engine.CommandUnpin:
		if len(words) == 0 {
			return c, "name the tickets by their issue numbers"
		}
		var issues []string
		for _, w := range words {
			n, problem := issue(w)
			if problem != "" {
				return c, problem
			}
			issues = append(issues, strconv.Itoa(n))
		}
		c.Args = map[string]string{"issues": strings.Join(issues, ",")}
	case engine.CommandParallel:
		if len(words) != 1 {
			return c, "say how many steps at once, one number"
		}
		if n, err := strconv.Atoi(words[0]); err != nil || n < 1 {
			return c, fmt.Sprintf("%q is not a number of steps: 1 or more", words[0])
		}
		c.Args = map[string]string{"parallel": words[0]}
	default:
		if len(words) == 0 {
			return c, "name one ticket by its issue number"
		}
		n, problem := issue(words[0])
		if problem != "" {
			return c, problem
		}
		c.Issue = n
		words = words[1:]
		switch kind {
		case engine.CommandPriority:
			if len(words) != 1 {
				return c, fmt.Sprintf("say the priority: 1 (first) to %d, or 0 for none", engine.MaxPriority)
			}
			if p, err := strconv.Atoi(words[0]); err != nil || p < 0 || p > engine.MaxPriority {
				return c, fmt.Sprintf("%q is no priority: 1 (first) to %d, or 0 for none", words[0], engine.MaxPriority)
			}
			c.Args = map[string]string{"priority": words[0]}
			words = nil
		case engine.CommandNote:
			if len(words) > 0 && note == "" {
				note, words = strings.Join(words, " "), nil
			}
			if strings.TrimSpace(note) == "" {
				return c, `say the note: awkit lane note <issue> "what to know"`
			}
		}
		if len(words) > 0 {
			return c, "name one ticket by its issue number"
		}
	}
	if note != "" {
		switch kind {
		case engine.CommandReject, engine.CommandPause, engine.CommandNote:
		default:
			return c, "--note goes with reject, pause and note"
		}
		if utf8.RuneCountInString(strings.TrimSpace(note)) > lanenote.MaxText {
			return c, fmt.Sprintf("the note is longer than %d characters", lanenote.MaxText)
		}
		c.Args = map[string]string{"note": note}
	}
	return c, ""
}

// sendLane gives the engine a command, and says what it answered; when no
// run goes, that the next run takes it.
func sendLane(w io.Writer, root string, c engine.Command, going bool, wait time.Duration) int {
	if !going {
		sent, err := engine.Send(root, c)
		if err != nil {
			errorf("could not give the engine the command: %v\n", err)
			return 1
		}
		fmt.Fprintf(w, "No run is going: the engine takes it (%s) when the next one starts. awkit run starts one.\n", sent.ID)
		return 0
	}
	sent, r, answered, err := engine.Ask(root, c, wait)
	if err != nil {
		errorf("could not give the engine the command: %v\n", err)
		return 1
	}
	if !answered {
		fmt.Fprintf(w, "Gave the engine the command (%s); it has not answered yet. awkit status shows the ticket.\n", sent.ID)
		return 0
	}
	if r.Result != engine.Applied {
		errorf("the engine did not take it: %s\n", r.Reason)
		return 1
	}
	switch {
	case c.Issue != 0:
		fmt.Fprintf(w, "#%d: %s.\n", c.Issue, r.Reason)
	case r.Reason != "":
		fmt.Fprintf(w, "%s%s.\n", strings.ToUpper(r.Reason[:1]), r.Reason[1:])
	default:
		fmt.Fprintln(w, "Done.")
	}
	return 0
}

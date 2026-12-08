package engine

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/analyzer"
	"github.com/silver2dream/ai-workflow-kit/internal/lanenote"
	"github.com/silver2dream/ai-workflow-kit/internal/trace"
)

// put records a lane's moves from where it is (from nothing for a lane it
// does not have), as a run before this one left it.
func (f *engineFixture) put(issue int, moves ...Transition) Lane {
	f.t.Helper()
	at := time.Date(2026, 11, 24, 8, 0, 0, 0, time.UTC)
	l := f.e.Journal.Lane(issue)
	for i, m := range moves {
		m.Issue = issue
		if l != nil {
			m.From = l.State
		}
		if m.At.IsZero() {
			m.At = at.Add(time.Duration(i) * time.Minute)
		}
		var err error
		if l, err = f.e.Journal.Record(m); err != nil {
			f.t.Fatal(err)
		}
	}
	return *l
}

// give gives the engine a command with no run going, and says its answer.
func (f *engineFixture) give(c Command) Reply {
	f.t.Helper()
	sent, err := Send(f.e.Root, c)
	if err != nil {
		f.t.Fatal(err)
	}
	f.e.takeCommands(f.t.Context(), anyKind, nil)
	r, ok := ReplyOf(f.e.Root, sent.ID)
	if !ok {
		f.t.Fatalf("%s was not answered", c.Kind)
	}
	return r
}

func (f *engineFixture) comments() string {
	f.gh.mu.Lock()
	defer f.gh.mu.Unlock()
	return strings.Join(f.gh.comments, "\n---\n")
}

// What a person changes of a lane leaves it where it is, and since when:
// its state, why it waits, where a pause goes back to, its place in the
// merge queue. A lane that ends drops them.
func TestLane_WhatAPersonChangesInPlace(t *testing.T) {
	t0 := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	later := t0.Add(time.Hour)
	waits := &Lane{Issue: 5, State: NeedsYou, Why: WhyWorkerFailed, Note: "failed 3 times", PR: 9, Since: t0}
	got, err := Apply(waits, Transition{Issue: 5, From: NeedsYou, To: NeedsYou, Cause: CausePrioritized, Priority: 2, At: later})
	if err != nil || got.Priority != 2 || got.State != NeedsYou || got.Why != WhyWorkerFailed || got.Note != "failed 3 times" || !got.Since.Equal(t0) || got.PR != 9 {
		t.Fatalf("prioritized: %+v, %v", got, err)
	}
	paused := &Lane{Issue: 5, State: Paused, Resume: Reviewing, Since: t0, Approved: "abc"}
	got, err = Apply(paused, Transition{Issue: 5, From: Paused, To: Paused, Cause: CausePinned, Pinned: later, At: later})
	if err != nil || !got.Pinned.Equal(later) || got.Resume != Reviewing || got.Approved != "abc" || !got.Since.Equal(t0) {
		t.Fatalf("pinned: %+v, %v", got, err)
	}
	got, _ = Apply(got, Transition{Issue: 5, From: Paused, To: Paused, Cause: CauseHeld, At: later})
	if !got.Hold || !got.Pinned.Equal(later) {
		t.Fatalf("held: %+v", got)
	}
	got, _ = Apply(got, Transition{Issue: 5, From: Paused, To: Paused, Cause: CauseUnpinned, At: later})
	if !got.Pinned.IsZero() || !got.Hold {
		t.Fatalf("unpinned: %+v", got)
	}
	got, _ = Apply(got, Transition{Issue: 5, From: Paused, To: Paused, Cause: CauseHoldReleased, At: later})
	if got.Hold {
		t.Fatalf("let go: %+v", got)
	}
	got, _ = Apply(got, Transition{Issue: 5, From: Paused, To: Paused, Cause: CausePrioritized, At: later})
	if got.Priority != 0 {
		t.Fatalf("priority taken off: %+v", got)
	}
	for _, c := range []Cause{CausePrioritized, CausePinned, CauseUnpinned, CauseHeld, CauseHoldReleased} {
		if Allowed(Queued, Reviewing, c) || Allowed("", "", c) || Allowed(Merged, Merged, c) || !Allowed(Queued, Queued, c) {
			t.Errorf("%s is allowed where it should not be, or not where it should", c)
		}
	}

	// A lane that ends drops the person's order and hold.
	queued := &Lane{Issue: 5, State: Queued, Priority: 1, Pinned: t0, Hold: true, Since: t0}
	got, err = Apply(queued, Transition{Issue: 5, From: Queued, To: Merged, Cause: CauseMerged, At: later})
	if err != nil || got.Priority != 0 || !got.Pinned.IsZero() || got.Hold {
		t.Errorf("merged: %+v, %v", got, err)
	}
	// One that moves on keeps them.
	got, _ = Apply(queued, Transition{Issue: 5, From: Queued, To: Resolving, Cause: CauseConflicting, At: later})
	if got.Priority != 1 || !got.Pinned.Equal(t0) || !got.Hold {
		t.Errorf("resolving: %+v", got)
	}
}

// A stopped Worker or resolver takes its lane back to where the step began,
// and counts nothing.
func TestLane_Interrupted(t *testing.T) {
	at := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	writing := &Lane{Issue: 5, State: Implementing, Attempts: Attempts{Failures: 1, Reviews: 2}, Since: at}
	got, err := Apply(writing, Transition{Issue: 5, From: Implementing, To: Rework, Cause: CauseInterrupted, At: at})
	if err != nil || got.State != Rework || got.Attempts != writing.Attempts {
		t.Errorf("the Worker stopped: %+v, %v", got, err)
	}
	resolving := &Lane{Issue: 5, State: Implementing, Resolve: ResolveRebase, Approved: "abc", PR: 9, Attempts: Attempts{Conflicts: 1}, Since: at}
	got, err = Apply(resolving, Transition{Issue: 5, From: Implementing, To: Resolving, Cause: CauseInterrupted, At: at})
	if err != nil || got.State != Resolving || got.Resolve != ResolveRebase || got.Approved != "abc" || got.Attempts.Conflicts != 1 {
		t.Errorf("the resolver stopped: %+v, %v", got, err)
	}
	if Allowed(Reviewing, Rework, CauseInterrupted) || Allowed(Queued, Rework, CauseInterrupted) {
		t.Error("only a Worker or a resolver at work is interrupted")
	}
}

// The person's order: a priority first, the lower first; then a group, the
// earlier first; then none. A ticket's order goes down what it waits for.
func TestRanks(t *testing.T) {
	t0 := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	ordered := []rank{{1, time.Time{}}, {2, t0.Add(time.Hour)}, {2, time.Time{}}, {MaxPriority + 1, t0}, {MaxPriority + 1, t0.Add(time.Minute)}, noRank}
	for i := range ordered {
		for j := range ordered {
			want := 0
			switch {
			case i < j:
				want = -1
			case i > j:
				want = 1
			}
			if got := ordered[i].compare(ordered[j]); got != want {
				t.Errorf("%v against %v: %d, want %d", ordered[i], ordered[j], got, want)
			}
		}
	}
	if got := rankOf(&Lane{Priority: MaxPriority + 3}); got != noRank {
		t.Errorf("a priority out of range: %v", got)
	}
	if got := rankOf(nil); got != noRank {
		t.Errorf("no lane: %v", got)
	}

	// #9 waits for #7, which waits for #5; #8 for #6, which is closed; #10
	// and #11 for each other; #12 for #5.
	waits := map[int][]int{9: {7}, 7: {5}, 5: nil, 3: nil, 8: {6}, 10: {11}, 11: {10}, 12: {5}, 13: nil}
	own := map[int]rank{9: {2, time.Time{}}, 3: {1, time.Time{}}, 8: {MaxPriority + 1, t0}, 10: {4, time.Time{}}, 12: {1, time.Time{}}, 13: {MaxPriority + 1, t0}}
	got := ranks(waits, func(issue int) rank {
		if r, ok := own[issue]; ok {
			return r
		}
		return noRank
	})
	want := map[int]rank{
		9: {2, time.Time{}}, 7: {2, time.Time{}}, 5: {1, time.Time{}}, 3: {1, time.Time{}},
		8: {MaxPriority + 1, t0}, 10: {4, time.Time{}}, 11: {4, time.Time{}}, 12: {1, time.Time{}}, 13: {MaxPriority + 1, t0},
	}
	if len(got) != len(want) {
		t.Errorf("ranks of %d tickets, want %d: %v", len(got), len(want), got)
	}
	for issue, r := range want {
		if got[issue] != r {
			t.Errorf("#%d: %v, want %v", issue, got[issue], r)
		}
	}
	if _, ok := got[6]; ok {
		t.Error("a closed ticket was ranked")
	}
}

// The merge queue: a priority first, then when a lane came into it, then
// its number. A held lane keeps its place, and is passed over.
func TestQueue_ThePersonsOrder(t *testing.T) {
	t0 := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	lanes := []Lane{
		{Issue: 4, State: Queued, Since: t0},
		{Issue: 3, State: Queued, Since: t0.Add(time.Minute), Priority: 2},
		{Issue: 2, State: Queued, Since: t0.Add(2 * time.Minute), Priority: 1, Hold: true},
		{Issue: 1, State: Queued, Since: t0, Pinned: t0},
		{Issue: 5, State: Reviewing, Since: t0, Priority: 1},
	}
	var order []int
	for _, l := range queue(lanes) {
		order = append(order, l.Issue)
	}
	if !slices.Equal(order, []int{2, 3, 1, 4}) {
		t.Errorf("queue: %v", order)
	}
	f := newEngineFixture(t)
	for _, l := range lanes {
		moves := []Transition{{To: Reviewing, Cause: CauseImported, PR: 100 + l.Issue, At: l.Since}}
		if l.State == Queued {
			moves = append(moves, Transition{To: Queued, Cause: CauseApproved, At: l.Since})
		}
		if l.Priority != 0 {
			moves = append(moves, Transition{To: l.State, Cause: CausePrioritized, Priority: l.Priority, At: l.Since})
		}
		if l.Hold {
			moves = append(moves, Transition{To: l.State, Cause: CauseHeld, At: l.Since})
		}
		f.put(l.Issue, moves...)
	}
	if d := f.e.queued(); d == nil || d.IssueNumber != 3 || d.NextAction != ActionMerge {
		t.Errorf("merged first: %+v", d)
	}
	v := Look(f.e.Root, nil, time.Now())
	places := map[int]int{}
	for _, l := range v.Lanes {
		places[l.Issue] = l.Queue
	}
	if places[2] != 0 || places[3] != 1 || places[1] != 2 || places[4] != 3 || places[5] != 0 {
		t.Errorf("places: %v", places)
	}
}

// Each command of a lane with no run going: what it does, what it is told
// on GitHub, and what it refuses.
func TestEngine_TheCommandsOfALane(t *testing.T) {
	f := newEngineFixture(t, task(10), task(11, "pr-ready"), task(12, "needs-human-review"), task(13, "needs-human-review"), task(14), task(15))
	f.e.Shadow = nil
	f.put(10, Transition{To: Ready, Cause: CauseOpened})
	f.put(11, Transition{To: Reviewing, Cause: CauseImported, PR: 31})
	f.put(12, Transition{To: Reviewing, Cause: CauseImported, PR: 32}, Transition{To: ReviewRetry, Cause: CauseReviewFailed}, Transition{To: Reviewing, Cause: CauseReviewRetried},
		Transition{To: ReviewRetry, Cause: CauseReviewFailed}, Transition{To: NeedsYou, Cause: CauseEscalated, Why: WhyReviewMaxRetries, Note: "tried 3 times"})
	awaiting(t, f, 13, 33)
	f.put(14, Transition{To: Ready, Cause: CauseOpened}, Transition{To: Cancelled, Cause: CauseCancelled})
	f.put(15, Transition{To: Ready, Cause: CauseOpened}, Transition{To: NeedsYou, Cause: CauseEscalated, Why: WhyDependencyCycle, Note: "a circle"})

	refused := func(c Command, says string) {
		t.Helper()
		if r := f.give(c); r.Result != Rejected || !strings.Contains(r.Reason, says) {
			t.Errorf("%s #%d: %+v, want it refused saying %q", c.Kind, c.Issue, r, says)
		}
	}
	applied := func(c Command, says string) {
		t.Helper()
		if r := f.give(c); r.Result != Applied || r.Reason != says {
			t.Errorf("%s #%d: %+v, want applied saying %q", c.Kind, c.Issue, r, says)
		}
	}
	for _, kind := range []string{CommandPause, CommandResume, CommandCancel, CommandNote, CommandPriority, CommandHold, CommandRelease} {
		refused(Command{Kind: kind, Issue: 99, Args: map[string]string{"note": "x", "priority": "1"}}, "#99 has no lane")
		refused(Command{Kind: kind, Issue: 14, Args: map[string]string{"note": "x", "priority": "1"}}, "#14 is cancelled: its lane is over")
		refused(Command{Kind: kind, Args: map[string]string{"note": "x"}}, "names no ticket")
	}

	// Pause: the lane stops where it is, its labels as they were, and the
	// issue says who paused it and how it goes on; the note is kept.
	applied(Command{Kind: CommandPause, Issue: 11, By: "the workbench", Args: map[string]string{"note": "  Keep the old name.  "}}, "it is paused")
	if l := f.lane(11); l.State != Paused || l.Resume != Reviewing || l.Note != "paused by the workbench" || l.PR != 31 {
		t.Errorf("paused: %+v", l)
	}
	if got := f.gh.labels(11); got != "ai-task,pr-ready" {
		t.Errorf("labels of a paused lane: %s", got)
	}
	if c := f.comments(); !strings.Contains(c, "#11 ## AWK：這張工單暫停了\n\n工作台暫停了它。\n\n") || !strings.Contains(c, "awkit lane resume 11") || strings.Contains(c, "Keep the old name") {
		t.Errorf("comments: %s", c)
	}
	if notes, _ := lanenote.Read(f.e.Root, 11); len(notes) != 1 || notes[0].Kind != lanenote.Paused || notes[0].Text != "Keep the old name." || notes[0].By != "the workbench" {
		t.Errorf("notes: %+v", notes)
	}
	refused(Command{Kind: CommandPause, Issue: 11}, "#11 is paused already")
	refused(Command{Kind: CommandPause, Issue: 12}, "#12 waits for you already (the review could not be completed as often as it may be tried)")
	refused(Command{Kind: CommandPause, Issue: 13}, "#13 waits for your approval")
	refused(Command{Kind: CommandPause, Issue: 10, Args: map[string]string{"note": strings.Repeat("字", lanenote.MaxText+1)}}, "longer than 4000 characters")
	if l := f.lane(10); l.State != Ready {
		t.Errorf("paused with a note too long: %+v", l)
	}

	// Resume: a paused lane goes back to where it was; one that waits for
	// a person goes on as taking its label off would.
	applied(Command{Kind: CommandResume, Issue: 11, By: "awkit lane"}, "it goes on from where it was (reviewing)")
	if l := f.lane(11); l.State != Reviewing || l.Resume != "" || l.Note != "" {
		t.Errorf("resumed: %+v", l)
	}
	if c := f.comments(); !strings.Contains(c, "#11 ## AWK：這張工單接著做了\n\n終端機（`awkit lane`）讓它接著做。") {
		t.Errorf("comments: %s", c)
	}
	// One whose review was tried as often as it may be goes back to review,
	// not to its implementer, and is tried as often again.
	if l := f.lane(12); l.Attempts.Reviews != 1 {
		t.Fatalf("the review was not counted: %+v", l)
	}
	applied(Command{Kind: CommandResume, Issue: 12}, "it goes on (reviewing)")
	if l := f.lane(12); l.State != Reviewing || l.Why != "" || l.Attempts.Reviews != 0 {
		t.Errorf("let go on: %+v", l)
	}
	if got := f.gh.labels(12); got != "ai-task,pr-ready" {
		t.Errorf("labels of a lane let go on: %s", got)
	}
	applied(Command{Kind: CommandResume, Issue: 15}, "it goes on (ready)")

	// A resolution an engine before this one left, paused: it waits to be
	// resolved again, and resuming finds what it resolves.
	f.put(16, Transition{To: Queued, Cause: CauseImported, PR: 36}, Transition{To: Resolving, Cause: CauseConflicting, Resolve: ResolveRebase}, Transition{To: Implementing, Cause: CauseDispatched})
	applied(Command{Kind: CommandPause, Issue: 16}, "it is paused")
	if l := f.lane(16); l.State != Paused || l.Resume != Resolving || l.Resolve != ResolveRebase {
		t.Errorf("a resolution paused: %+v", l)
	}
	applied(Command{Kind: CommandResume, Issue: 16}, "it goes on from where it was (resolving)")
	if l := f.lane(16); l.State != Resolving || l.Resolve != ResolveRebase {
		t.Errorf("a resolution resumed: %+v", l)
	}
	refused(Command{Kind: CommandResume, Issue: 10}, "#10 is ready: only a paused lane, or one that waits for you, is let go on")
	refused(Command{Kind: CommandResume, Issue: 13}, "#13 is awaiting_approval")

	// A note: kept for the next Worker and review, the lane as it is.
	applied(Command{Kind: CommandNote, Issue: 10, By: "the workbench", Args: map[string]string{"note": "Use the shared clock."}}, "kept: the next implementer of #10 is given it, and so is its review")
	if notes, _ := lanenote.Read(f.e.Root, 10); len(notes) != 1 || notes[0].Kind != lanenote.Said || notes[0].Text != "Use the shared clock." {
		t.Errorf("notes: %+v", notes)
	}
	refused(Command{Kind: CommandNote, Issue: 10, Args: map[string]string{"note": "  "}}, "the note has no text")
	refused(Command{Kind: CommandNote, Issue: 10, Args: map[string]string{"note": strings.Repeat("a", lanenote.MaxText+1)}}, "longer than 4000 characters")

	// Priority.
	since := f.lane(11).Since
	applied(Command{Kind: CommandPriority, Issue: 11, Args: map[string]string{"priority": "3"}}, "its priority is 3")
	if l := f.lane(11); l.Priority != 3 || l.State != Reviewing || !l.Since.Equal(since) {
		t.Errorf("prioritized: %+v", l)
	}
	applied(Command{Kind: CommandPriority, Issue: 11, Args: map[string]string{"priority": "3"}}, "its priority was 3 already")
	applied(Command{Kind: CommandPriority, Issue: 11, Args: map[string]string{"priority": " 0 "}}, "its priority is taken off")
	applied(Command{Kind: CommandPriority, Issue: 11, Args: map[string]string{"priority": "0"}}, "it had no priority")
	for _, p := range []string{"", "-1", "100", "first"} {
		refused(Command{Kind: CommandPriority, Issue: 11, Args: map[string]string{"priority": p}}, "it is 1 (first) to 99, or 0 for none")
	}

	// Pin: one group, at one time; a ticket that cannot be pinned keeps
	// the others out too.
	refused(Command{Kind: CommandPin, Args: map[string]string{"issues": "10, 14"}}, "#14 is cancelled")
	if l := f.lane(10); !l.Pinned.IsZero() {
		t.Errorf("pinned with a ticket that cannot be: %+v", l)
	}
	refused(Command{Kind: CommandPin, Args: map[string]string{"issues": "10 x"}}, `"x" is no issue number`)
	refused(Command{Kind: CommandPin, Args: map[string]string{"issues": " , "}}, "the command names no ticket")
	applied(Command{Kind: CommandPin, Args: map[string]string{"issues": "#11, 10 11"}}, "#11 and #10 are done together, after the tickets with a priority")
	if a, b := f.lane(10), f.lane(11); a.Pinned.IsZero() || !a.Pinned.Equal(b.Pinned) {
		t.Errorf("pinned: %+v, %+v", a, b)
	}
	applied(Command{Kind: CommandUnpin, Args: map[string]string{"issues": "10 12"}}, "#10 is in no group now")
	refused(Command{Kind: CommandUnpin, Args: map[string]string{"issues": "10 12"}}, "#10 and #12 are in no group")
	if l := f.lane(11); l.Pinned.IsZero() {
		t.Errorf("#11 left its group: %+v", l)
	}

	// Hold, and let go.
	refused(Command{Kind: CommandRelease, Issue: 11}, "#11 is not held")
	applied(Command{Kind: CommandHold, Issue: 11}, "it is not merged until you let it go")
	refused(Command{Kind: CommandHold, Issue: 11}, "#11 is held already")
	if l := f.lane(11); !l.Hold {
		t.Errorf("held: %+v", l)
	}
	applied(Command{Kind: CommandRelease, Issue: 11}, "it is merged in its turn")

	// Cancel: no longer a ticket; the issue is told, the pull request left.
	applied(Command{Kind: CommandCancel, Issue: 11, By: "the workbench"}, "it is cancelled: it is no longer a ticket")
	if l := f.lane(11); l.State != Cancelled || l.Note != "cancelled by the workbench" || !l.Pinned.IsZero() {
		t.Errorf("cancelled: %+v", l)
	}
	if got := f.gh.labels(11); got != "" {
		t.Errorf("labels of a cancelled lane: %q", got)
	}
	if c := f.comments(); !strings.Contains(c, "#11 ## AWK：這張工單取消了\n\n工作台取消了它。AWK 不再做這張工單，它的工作標籤已經拿掉；要再做，把 `ai-task` 標籤加回去。\n\nPR #31 還開著，要不要關由你決定。") {
		t.Errorf("comments: %s", c)
	}
	applied(Command{Kind: CommandCancel, Issue: 13}, "it is cancelled: it is no longer a ticket")
	if c := f.comments(); strings.Contains(c, "#13 ## AWK：這張工單取消了\n\n專案的主人取消了它") == false {
		t.Errorf("a command by no one: %s", c)
	}

	// What is not a command of the engine.
	refused(Command{Kind: "dance", Issue: 10}, `the engine has no command "dance"`)
}

// The number of steps at once, for this run: told to the run file's keeper;
// refused once the run has ended, or for a number that is none.
func TestEngine_SetParallel(t *testing.T) {
	f := newEngineFixture(t)
	var told []int
	f.e.OnParallel = func(n int) { told = append(told, n) }
	if r := f.give(Command{Kind: CommandParallel, Args: map[string]string{"parallel": "3"}}); r.Result != Applied || r.Reason != "this run runs up to 3 steps at once (engine.max_parallel is left as it is)" {
		t.Errorf("set: %+v", r)
	}
	if f.e.MaxParallel != 3 || !slices.Equal(told, []int{3}) {
		t.Errorf("max %d, told %v", f.e.MaxParallel, told)
	}
	for _, n := range []string{"0", "-2", "", "many"} {
		if r := f.give(Command{Kind: CommandParallel, Args: map[string]string{"parallel": n}}); r.Result != Rejected || !strings.Contains(r.Reason, "it is 1 or more") {
			t.Errorf("%q: %+v", n, r)
		}
	}
	f.e.running = map[int]step{1: {}, 2: {}, 3: {}}
	if r := f.give(Command{Kind: CommandParallel, Args: map[string]string{"parallel": "1"}}); r.Result != Applied || r.Reason != "this run runs up to 1 steps at once; the 3 that run end first (engine.max_parallel is left as it is)" {
		t.Errorf("lowered: %+v", r)
	}
	f.e.running = nil
	f.e.over = true
	if r := f.give(Command{Kind: CommandParallel, Args: map[string]string{"parallel": "2"}}); r.Result != Rejected || !strings.Contains(r.Reason, "the run had ended") {
		t.Errorf("after the run: %+v", r)
	}
	if f.e.MaxParallel != 1 {
		t.Errorf("max %d", f.e.MaxParallel)
	}
}

// What becomes of a lane whose step a person stopped, as the step ends.
func TestEngine_AfterAStop(t *testing.T) {
	pause := &Command{Kind: CommandPause, By: "the workbench"}
	cancel := &Command{Kind: CommandCancel, By: "the workbench"}
	write := analyzer.Decision{NextAction: analyzer.ActionDispatchWorker, IssueNumber: 7}
	resolve := analyzer.Decision{NextAction: analyzer.ActionDispatchWorker, IssueNumber: 7, PRNumber: 30, MergeIssue: ResolveConflict}
	check := analyzer.Decision{NextAction: analyzer.ActionCheckResult, IssueNumber: 7}
	review := analyzer.Decision{NextAction: analyzer.ActionReviewPR, IssueNumber: 7, PRNumber: 30}
	merge := analyzer.Decision{NextAction: ActionMerge, IssueNumber: 7, PRNumber: 30}
	for _, tc := range []struct {
		name     string
		lane     []Transition
		decision analyzer.Decision
		then     *Command
		want     string // state, and where a pause goes back to
		causes   string
	}{
		{"the Worker paused", []Transition{{To: Ready, Cause: CauseOpened}, {To: Implementing, Cause: CauseDispatched}}, write, pause, "paused/rework", "interrupted paused"},
		{"the Worker cancelled", []Transition{{To: Ready, Cause: CauseOpened}, {To: Implementing, Cause: CauseDispatched}}, write, cancel, "cancelled/", "interrupted cancelled"},
		{"the pause taken back", []Transition{{To: Ready, Cause: CauseOpened}, {To: Implementing, Cause: CauseDispatched}}, write, nil, "rework/", "interrupted"},
		{"the Worker done as it was stopped", []Transition{{To: Ready, Cause: CauseOpened}, {To: Implementing, Cause: CauseDispatched}, {To: Reviewing, Cause: CauseImplemented, PR: 30}}, write, pause, "paused/reviewing", "paused"},
		{"the Worker failed out as it was stopped", []Transition{{To: Ready, Cause: CauseOpened}, {To: Implementing, Cause: CauseDispatched}, {To: NeedsYou, Cause: CauseEscalated, Why: WhyWorkerFailed}}, write, pause, "needs_you/", ""},
		{"the resolver paused", []Transition{{To: Queued, Cause: CauseImported, PR: 30}, {To: Resolving, Cause: CauseConflicting, Resolve: ResolveConflict}, {To: Implementing, Cause: CauseDispatched}}, resolve, pause, "paused/resolving", "interrupted paused"},
		{"its result read", []Transition{{To: Implementing, Cause: CauseImported}}, check, pause, "paused/implementing", "paused"},
		{"the review", []Transition{{To: Reviewing, Cause: CauseImported, PR: 30}}, review, pause, "paused/reviewing", "paused"},
		{"the merge held", []Transition{{To: Queued, Cause: CauseImported, PR: 30}}, merge, nil, "queued/", ""},
		{"the merge done as it was cancelled", []Transition{{To: Queued, Cause: CauseImported, PR: 30}, {To: Merged, Cause: CauseMerged}}, merge, cancel, "merged/", ""},
		{"the merge paused", []Transition{{To: Queued, Cause: CauseImported, PR: 30}}, merge, pause, "paused/queued", "paused"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newEngineFixture(t, task(7))
			before := f.put(7, tc.lane...)
			s := step{decision: tc.decision, stopped: true, then: tc.then}
			if err := f.e.afterStop(t.Context(), s, 7); err != nil {
				t.Fatal(err)
			}
			l := f.lane(7)
			if got := string(l.State) + "/" + string(l.Resume); got != tc.want {
				t.Errorf("lane %s, want %s", got, tc.want)
			}
			if l.Attempts != before.Attempts {
				t.Errorf("attempts %+v, were %+v", l.Attempts, before.Attempts)
			}
			var causes []string
			for _, tr := range transitionsOf(t, f.e.Root, 7)[len(tc.lane):] {
				causes = append(causes, string(tr.Cause))
			}
			if got := strings.Join(causes, " "); got != tc.causes {
				t.Errorf("moves: %q, want %q", got, tc.causes)
			}
			if tc.want == "paused/rework" && !strings.Contains(f.comments(), "正在做的那一步已經停下，接著做時從頭再做那一步。") {
				t.Errorf("comments: %s", f.comments())
			}
			if tc.want == "merged/" && !strings.Contains(f.log.String(), "#7: its step ended it (merged) before it stopped; the cancel does nothing") {
				t.Errorf("log: %s", f.log.String())
			}
		})
	}
}

// transitionsOf are a lane's moves, as the event log has them.
func transitionsOf(t *testing.T, root string, issue int) []Transition {
	t.Helper()
	events, err := trace.NewEventReader(root).ReadSession(Session)
	if err != nil {
		t.Fatal(err)
	}
	var out []Transition
	for _, e := range events {
		if e.Type != TypeTransition {
			continue
		}
		if tr, err := transitionOf(e); err == nil && tr.Issue == issue {
			out = append(out, tr)
		}
	}
	return out
}

// A command while the lane's step runs: a pause stops it at once, and the
// lane takes it as the step ends; one that is being stopped is not stopped
// again; a resume takes the pause back; a cancel goes past it.
func TestEngine_ACommandWhileItsStepRuns(t *testing.T) {
	f := newEngineFixture(t, task(7))
	f.put(7, Transition{To: Ready, Cause: CauseOpened}, Transition{To: Implementing, Cause: CauseDispatched})
	stops := 0
	f.e.running = map[int]step{7: {decision: *dispatch(7), stop: func() { stops++ }}}
	if r := f.give(Command{Kind: CommandPause, Issue: 7, Args: map[string]string{"note": "Not that file."}}); r.Result != Applied || r.Reason != "the step it was at (the implementer writing it) is stopped; it pauses as soon as the step has ended" {
		t.Errorf("pause: %+v", r)
	}
	if s := f.e.running[7]; !s.stopped || s.then == nil || s.then.Kind != CommandPause || stops != 1 {
		t.Errorf("step: %+v, stopped %d times", s, stops)
	}
	if l := f.lane(7); l.State != Implementing {
		t.Errorf("moved before its step ended: %+v", l)
	}
	if notes, _ := lanenote.Read(f.e.Root, 7); len(notes) != 1 {
		t.Errorf("the note is kept at once: %+v", notes)
	}
	if r := f.give(Command{Kind: CommandPause, Issue: 7}); r.Result != Rejected || !strings.Contains(r.Reason, "being stopped already, for the pause given before") {
		t.Errorf("paused again: %+v", r)
	}
	if r := f.give(Command{Kind: CommandResume, Issue: 7}); r.Result != Applied || r.Reason != "the pause is taken back; the step it was at stops all the same, and is done again" {
		t.Errorf("resume: %+v", r)
	}
	if s := f.e.running[7]; !s.stopped || s.then != nil {
		t.Errorf("step after the resume: %+v", s)
	}
	if r := f.give(Command{Kind: CommandResume, Issue: 7}); r.Result != Rejected {
		t.Errorf("resumed again: %+v", r)
	}
	if r := f.give(Command{Kind: CommandCancel, Issue: 7}); r.Result != Applied || !strings.Contains(r.Reason, "it is cancelled as soon as the step has ended") {
		t.Errorf("cancel: %+v", r)
	}
	if r := f.give(Command{Kind: CommandCancel, Issue: 7}); r.Result != Rejected || !strings.Contains(r.Reason, "being cancelled already") {
		t.Errorf("cancelled again: %+v", r)
	}
	if r := f.give(Command{Kind: CommandResume, Issue: 7}); r.Result != Rejected || !strings.Contains(r.Reason, "being stopped for the cancel given before") {
		t.Errorf("resumed while cancelled: %+v", r)
	}

	// A hold stops a merge, and no other step.
	g := newEngineFixture(t, task(8), task(9))
	g.put(8, Transition{To: Queued, Cause: CauseImported, PR: 30})
	g.put(9, Transition{To: Reviewing, Cause: CauseImported, PR: 31})
	stopped := map[int]int{}
	g.e.running = map[int]step{
		8: {decision: analyzer.Decision{NextAction: ActionMerge, IssueNumber: 8, PRNumber: 30}, stop: func() { stopped[8]++ }},
		9: {decision: analyzer.Decision{NextAction: analyzer.ActionReviewPR, IssueNumber: 9, PRNumber: 31}, stop: func() { stopped[9]++ }},
	}
	if r := g.give(Command{Kind: CommandHold, Issue: 8}); r.Result != Applied || r.Reason != "it is not merged until you let it go; its merge that ran is stopped" {
		t.Errorf("hold of a merge: %+v", r)
	}
	if r := g.give(Command{Kind: CommandHold, Issue: 9}); r.Result != Applied || r.Reason != "it is not merged until you let it go" {
		t.Errorf("hold of a review: %+v", r)
	}
	if s := g.e.running[8]; !s.stopped || s.then != nil || stopped[8] != 1 || stopped[9] != 0 || g.e.running[9].stopped {
		t.Errorf("steps: %+v, stopped %v", g.e.running, stopped)
	}
	// A pause of the held merge stops it for the pause.
	if r := g.give(Command{Kind: CommandPause, Issue: 8}); r.Result != Applied || !strings.Contains(r.Reason, "the merge of PR #30") {
		t.Errorf("pause of the held merge: %+v", r)
	}
	if s := g.e.running[8]; s.then == nil || s.then.Kind != CommandPause {
		t.Errorf("step: %+v", s)
	}
}

// In a run: a pause stops the Worker at work, the lane pauses where the
// step began, and the run ends for the person; resumed, the ticket is
// written again, and merged. Nothing counts the stopped step as a failure.
func TestEngine_PausedWhileTheWorkerWrites(t *testing.T) {
	p := newParallelFixture(t, 1, apart(1)...)
	p.e.Shadow = nil
	p.e.Poll = 10 * time.Millisecond
	done := p.runAsync(t.Context())
	p.expect("implement #1")
	if _, err := Send(p.e.Root, Command{Kind: CommandPause, Issue: 1, By: "the workbench", Args: map[string]string{"note": "Not in util.go."}}); err != nil {
		t.Fatal(err)
	}
	if r := p.wait(done); r.end != analyzer.ReasonNeedsHumanReview || r.err != nil {
		t.Fatalf("ended %q, %v\n%s", r.end, r.err, p.log.String())
	}
	if l := p.lane(1); l.State != Paused || l.Resume != Rework || l.Attempts.Failures != 0 {
		t.Errorf("lane: %+v", l)
	}
	if !strings.Contains(p.log.String(), "#1: implementing → rework (interrupted)") {
		t.Errorf("log:\n%s", p.log.String())
	}
	if r := p.give(Command{Kind: CommandResume, Issue: 1}); r.Result != Applied {
		t.Fatalf("resume: %+v", r)
	}
	done = p.runAsync(t.Context())
	p.expect("implement #1")
	p.let("implement #1")
	p.expect("review #1")
	p.let("review #1")
	if r := p.wait(done); r.end != EndComplete || r.err != nil {
		t.Fatalf("ended %q, %v\n%s", r.end, r.err, p.log.String())
	}
	if l := p.lane(1); l.State != Merged {
		t.Errorf("lane: %+v", l)
	}
}

// In a run: a review paused goes back to review, and counts no review
// again; a resolution cancelled ends its lane, and the run goes on with the
// others.
func TestEngine_PausedInReviewCancelledInResolution(t *testing.T) {
	p := newParallelFixture(t, 2, apart(1, 2)...)
	p.e.Shadow = nil
	p.e.Poll = 10 * time.Millisecond
	p.answer("implement", goTo(Reviewing, CauseImplemented, func(t *Transition) { t.PR = 100 + t.Issue }))
	done := p.runAsync(t.Context())
	p.expect("implement #1", "implement #2")
	p.gh.mu.Lock()
	p.gh.mergeable[102] = "CONFLICTING"
	p.gh.mu.Unlock()
	p.let("implement #1", "implement #2")
	p.expect("review #1", "resolve #2")
	for _, c := range []Command{{Kind: CommandPause, Issue: 1}, {Kind: CommandCancel, Issue: 2, By: "awkit lane"}} {
		if _, err := Send(p.e.Root, c); err != nil {
			t.Fatal(err)
		}
	}
	if r := p.wait(done); r.end != analyzer.ReasonNeedsHumanReview || r.err != nil {
		t.Fatalf("ended %q, %v\n%s", r.end, r.err, p.log.String())
	}
	if l := p.lane(1); l.State != Paused || l.Resume != Reviewing || l.Attempts.Reviews != 0 {
		t.Errorf("#1: %+v", l)
	}
	if l := p.lane(2); l.State != Cancelled || l.Attempts.Conflicts != 1 {
		t.Errorf("#2: %+v", l)
	}
	var causes []string
	for _, tr := range transitionsOf(t, p.e.Root, 2) {
		causes = append(causes, string(tr.From)+">"+string(tr.To))
	}
	if got := strings.Join(causes, " "); !strings.HasSuffix(got, "implementing>resolving resolving>cancelled") {
		t.Errorf("#2 moved %s", got)
	}
	p.gh.mu.Lock()
	p.gh.mergeable[102] = ""
	p.gh.mu.Unlock()
	if r := p.give(Command{Kind: CommandResume, Issue: 1}); r.Result != Applied {
		t.Fatalf("resume: %+v", r)
	}
	done = p.runAsync(t.Context())
	p.expect("review #1")
	p.let("review #1")
	if r := p.wait(done); r.end != EndComplete || r.err != nil {
		t.Fatalf("ended %q, %v\n%s", r.end, r.err, p.log.String())
	}
}

// In a run: a hold stops the merge of the lane and passes it over; the
// run ends for the person when nothing else is left; let go, it is merged.
func TestEngine_HeldWhileItMerges(t *testing.T) {
	p := newParallelFixture(t, 1, apart(1)...)
	p.e.Shadow = nil
	p.e.Poll = 10 * time.Millisecond
	p.holdMerges = true
	done := p.runAsync(t.Context())
	p.expect("implement #1")
	p.let("implement #1")
	p.expect("review #1")
	p.let("review #1")
	p.expect("merge #1")
	if _, err := Send(p.e.Root, Command{Kind: CommandHold, Issue: 1}); err != nil {
		t.Fatal(err)
	}
	if r := p.wait(done); r.end != analyzer.ReasonNeedsHumanReview || r.err != nil {
		t.Fatalf("ended %q, %v\n%s", r.end, r.err, p.log.String())
	}
	if l := p.lane(1); l.State != Queued || !l.Hold || l.Approved == "" {
		t.Errorf("lane: %+v", l)
	}
	if r := p.give(Command{Kind: CommandRelease, Issue: 1}); r.Result != Applied {
		t.Fatalf("release: %+v", r)
	}
	done = p.runAsync(t.Context())
	p.expect("merge #1")
	p.let("merge #1")
	if r := p.wait(done); r.end != EndComplete || r.err != nil {
		t.Fatalf("ended %q, %v\n%s", r.end, r.err, p.log.String())
	}
}

// The person's order picks the tickets: a priority first, then a group,
// then the number. A command given before the run, of a ticket the run
// takes up, is taken once the ticket has a lane.
func TestEngine_ThePersonsOrderPicks(t *testing.T) {
	p := newParallelFixture(t, 1, apart(1, 2, 3, 4)...)
	p.e.Shadow = nil
	for _, c := range []Command{
		{Kind: CommandPriority, Issue: 3, Args: map[string]string{"priority": "1"}},
		{Kind: CommandPin, Args: map[string]string{"issues": "4 2"}},
	} {
		if _, err := Send(p.e.Root, c); err != nil {
			t.Fatal(err)
		}
	}
	done := p.runAsync(t.Context())
	var order []int
	for range 4 {
		var name string
		select {
		case name = <-p.started:
		case <-time.After(10 * time.Second):
			t.Fatalf("started %v\n%s", order, p.log.String())
		}
		var issue int
		if _, err := fmt.Sscanf(name, "implement #%d", &issue); err != nil {
			t.Fatalf("started %q", name)
		}
		order = append(order, issue)
		p.let(name)
		p.expect(fmt.Sprintf("review #%d", issue))
		p.let(fmt.Sprintf("review #%d", issue))
	}
	if r := p.wait(done); r.end != EndComplete || r.err != nil {
		t.Fatalf("ended %q, %v\n%s", r.end, r.err, p.log.String())
	}
	if !slices.Equal(order, []int{3, 2, 4, 1}) {
		t.Errorf("written in the order %v", order)
	}
}

// The run's number of steps at once, raised while it runs: the next round
// starts the tickets the new number leaves room for.
func TestEngine_ParallelRaisedWhileItRuns(t *testing.T) {
	p := newParallelFixture(t, 1, apart(1, 2, 3)...)
	p.e.Shadow = nil
	p.e.Poll = 10 * time.Millisecond
	done := p.runAsync(t.Context())
	p.expect("implement #1")
	if _, err := Send(p.e.Root, Command{Kind: CommandParallel, Args: map[string]string{"parallel": "3"}}); err != nil {
		t.Fatal(err)
	}
	p.expect("implement #2", "implement #3")
	p.let("implement #1", "implement #2", "implement #3")
	p.expect("review #1", "review #2", "review #3")
	p.let("review #1", "review #2", "review #3")
	if r := p.wait(done); r.end != EndComplete || r.err != nil {
		t.Fatalf("ended %q, %v\n%s", r.end, r.err, p.log.String())
	}
}

// The shadow knows a paused lane, and a held one in the queue.
func TestShadow_APausedLane(t *testing.T) {
	f := newEngineFixture(t, task(12, "pr-ready"), task(13, "pr-ready"))
	f.put(12, Transition{To: Reviewing, Cause: CauseImported, PR: 30}, Transition{To: Paused, Cause: CausePaused})
	f.put(13, Transition{To: Reviewing, Cause: CauseImported, PR: 31}, Transition{To: Queued, Cause: CauseApproved}, Transition{To: Queued, Cause: CauseHeld})
	review := func(issue, pr int) *analyzer.Decision {
		return &analyzer.Decision{NextAction: analyzer.ActionReviewPR, IssueNumber: issue, PRNumber: pr}
	}
	if same, known := f.e.judge(nil, review(12, 30), nil); same || known != KnownPaused {
		t.Errorf("paused: %v %q", same, known)
	}
	if same, known := f.e.judge(nil, review(13, 31), nil); same || known != KnownQueue {
		t.Errorf("held: %v %q", same, known)
	}
	if same, known := f.e.judge(review(12, 30), review(12, 30), nil); !same || known != "" {
		t.Errorf("the same: %v %q", same, known)
	}
}

// The run ends for the person when only paused and held lanes are left.
func TestEngine_ForAPersonWhenPausedOrHeld(t *testing.T) {
	f := newEngineFixture(t)
	f.put(12, Transition{To: Reviewing, Cause: CauseImported, PR: 30}, Transition{To: Queued, Cause: CauseApproved})
	if got := f.e.forAPerson(analyzer.ReasonNoActionableTasks); got != analyzer.ReasonNoActionableTasks {
		t.Errorf("a lane in the queue: %s", got)
	}
	f.put(13, Transition{To: Reviewing, Cause: CauseImported, PR: 31}, Transition{To: Queued, Cause: CauseApproved}, Transition{To: Queued, Cause: CauseHeld})
	if got := f.e.forAPerson(analyzer.ReasonNoActionableTasks); got != analyzer.ReasonNeedsHumanReview {
		t.Errorf("a held lane: %s", got)
	}
}

// The lanes in hand are taken in the person's order, then by number; so
// are the lanes the view lists.
func TestEngine_ThePersonsOrderInHand(t *testing.T) {
	f := newEngineFixture(t, task(5, "pr-ready"), task(6, "pr-ready"), task(7, "pr-ready"))
	f.put(5, Transition{To: Reviewing, Cause: CauseImported, PR: 30})
	f.put(6, Transition{To: Reviewing, Cause: CauseImported, PR: 31})
	f.put(7, Transition{To: Reviewing, Cause: CauseImported, PR: 32}, Transition{To: Reviewing, Cause: CausePrioritized, Priority: 4})
	if d := f.e.inHand(t.Context(), f.e.mergeability()); d == nil || d.NextAction != analyzer.ActionReviewPR || d.IssueNumber != 7 {
		t.Errorf("reviewed first: %+v", d)
	}
	f.put(6, Transition{To: Reviewing, Cause: CausePinned, At: time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC), Pinned: time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)})
	f.put(5, Transition{To: Reviewing, Cause: CausePrioritized, Priority: 4})
	if d := f.e.inHand(t.Context(), f.e.mergeability()); d == nil || d.IssueNumber != 5 {
		t.Errorf("of one priority, the lower number: %+v", d)
	}
	var order []int
	for _, l := range Look(f.e.Root, nil, time.Now()).Lanes {
		order = append(order, l.Issue)
	}
	if !slices.Equal(order, []int{5, 7, 6}) {
		t.Errorf("the view lists %v", order)
	}
}

// A command that changes nothing has the run wait on, and ask GitHub
// nothing; one that moves a lane has it do a round at once.
func TestEngine_NoRoundForACommandThatChangesNothing(t *testing.T) {
	p := newParallelFixture(t, 1, apart(1)...)
	p.e.Shadow = nil
	p.e.Poll = 10 * time.Millisecond
	done := p.runAsync(t.Context())
	p.expect("implement #1")
	listed := func() int {
		p.gh.mu.Lock()
		defer p.gh.mu.Unlock()
		return p.gh.listed
	}
	before := listed()
	refused, err := Send(p.e.Root, Command{Kind: CommandRelease, Issue: 1})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if r, ok := ReplyOf(p.e.Root, refused.ID); ok {
			if r.Result != Rejected {
				t.Fatalf("release: %+v", r)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("not answered")
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	if got := listed(); got != before {
		t.Errorf("a refused command had %d rounds", got-before)
	}
	if _, err := Send(p.e.Root, Command{Kind: CommandPriority, Issue: 1, Args: map[string]string{"priority": "2"}}); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(5 * time.Second)
	for listed() == before {
		if time.Now().After(deadline) {
			t.Fatal("an applied command had no round")
		}
		time.Sleep(5 * time.Millisecond)
	}
	p.let("implement #1")
	p.expect("review #1")
	p.let("review #1")
	if r := p.wait(done); r.end != EndComplete || r.err != nil {
		t.Fatalf("ended %q, %v\n%s", r.end, r.err, p.log.String())
	}
}

// Who gave a command, as the issue's comment says it: a command of a draft
// the person confirmed says it was made of their words.
func TestByWords(t *testing.T) {
	for by, want := range map[string]string{
		"":             "專案的主人",
		"the owner":    "專案的主人",
		ByWorkbench:    "工作台",
		ByWords:        "工作台（照你說的話翻成的指令）",
		"awkit lane":   "終端機（`awkit lane`）",
		"silver2dream": "`silver2dream`",
	} {
		if got := byWords(Command{By: by}); got != want {
			t.Errorf("by %q: %q, want %q", by, got, want)
		}
	}
	if ByWorkbench != "the workbench" || ByWords != "the workbench (your words)" {
		t.Errorf("who gave a command from the workbench: %q, %q", ByWorkbench, ByWords)
	}
}

// A lane let go on goes back to the step that stopped it: review and
// resolution are tried again, a refused merge or checks that did not run are
// reviewed again, anything else is written again.
func TestReleasedTo(t *testing.T) {
	for _, c := range []struct {
		lane    Lane
		to      State
		resolve string
	}{
		{Lane{Why: WhyReviewMaxRetries}, Ready, ""},
		{Lane{Why: WhyDependencyCycle}, Ready, ""},
		{Lane{PR: 1, Why: WhyReviewMaxRetries}, Reviewing, ""},
		{Lane{PR: 1, Why: WhyMergeBlocked}, Reviewing, ""},
		{Lane{PR: 1, Why: WhyChecksStuck}, Reviewing, ""},
		{Lane{PR: 1, Why: WhyConflictRetries}, Resolving, ResolveConflict},
		{Lane{PR: 1, Why: WhyConflictRetries, Resolve: ResolveRebase}, Resolving, ResolveRebase},
		{Lane{PR: 1, Why: WhyWorkerFailed}, Rework, ""},
		{Lane{PR: 1, Why: WhyNeedsHumanReview}, Rework, ""},
		{Lane{PR: 1, Why: WhyCheckRetries}, Rework, ""},
		{Lane{PR: 1, Why: WhyMaintainer}, Rework, ""},
		{Lane{PR: 1, Why: WhyPerson}, Rework, ""},
	} {
		if to, resolve := releasedTo(c.lane); to != c.to || resolve != c.resolve {
			t.Errorf("%+v: %s %q, want %s %q", c.lane, to, resolve, c.to, c.resolve)
		}
	}
}

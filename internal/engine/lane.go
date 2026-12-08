// Package engine is the deterministic engine that takes over from the LLM
// Principal (docs/developer/specs/agent-engine). This file is its unit of
// work: a lane, one ticket on its way from the queue to the integration
// branch, and the states it moves through.
//
// A lane's history is its transitions, kept in the event log; its state is
// what they add up to. GitHub's labels show the state to people
// (labels.go) and are not where it is kept.
package engine

import (
	"fmt"
	"slices"
	"time"
)

// State is where a lane is.
type State string

const (
	// Blocked: a ticket it depends on has not landed.
	Blocked State = "blocked"
	// Ready: it can start, when a place is free.
	Ready State = "ready"
	// Implementing: an implementer works on it, writing the ticket or
	// resolving its pull request's conflict with the base (Resolve says).
	Implementing State = "implementing"
	// Checking: the engine runs the deterministic checks on its change.
	Checking State = "checking"
	// Reviewing: a reviewer reviews its pull request.
	Reviewing State = "reviewing"
	// ReviewRetry: the review could not be completed (the checks failed, its
	// evidence did not hold, the reviewer failed): it is reviewed again.
	ReviewRetry State = "review_retry"
	// Rework: it waits to be implemented again, with what the review or a
	// failure said.
	Rework State = "rework"
	// AwaitingApproval: the change is high risk and waits for the owner.
	AwaitingApproval State = "awaiting_approval"
	// Queued: approved, it waits its turn to be merged.
	Queued State = "queued"
	// Resolving: its pull request conflicts with the base, or is behind it,
	// and waits to be resolved (Resolve says which).
	Resolving State = "resolving"
	// Merged: its pull request is merged; the ticket is closed.
	Merged State = "merged"
	// Completed: done with nothing to merge (the implementer found nothing to
	// change); the ticket is closed.
	Completed State = "completed"
	// NeedsYou: only a person can decide what happens next (Why says why).
	NeedsYou State = "needs_you"
	// Paused: a person paused it; it goes back to Resume.
	Paused State = "paused"
	// Cancelled: a person cancelled it, or closed its ticket.
	Cancelled State = "cancelled"
)

// States lists every state, in the order a lane goes through them.
var States = []State{Blocked, Ready, Implementing, Checking, Reviewing, ReviewRetry, Rework, AwaitingApproval, Queued, Resolving, Merged, Completed, NeedsYou, Paused, Cancelled}

// Terminal says whether a lane is over: nothing moves it but a reopened
// ticket.
func (s State) Terminal() bool {
	return s == Merged || s == Completed || s == Cancelled
}

// Known says whether s is a state of a lane.
func (s State) Known() bool {
	return slices.Contains(States, s)
}

// What resolving does to a pull request.
const (
	ResolveConflict = "conflict"
	ResolveRebase   = "rebase"
)

// Why a lane needs a person. Each is a reason the Principal's workflow
// stops on today (internal/analyzer), or one the engine adds.
const (
	WhyWorkerFailed     = "worker_failed"        // the implementer failed as often as it may
	WhyNeedsHumanReview = "needs_human_review"   // the workflow handed it to a person
	WhyReviewMaxRetries = "review_max_retries"   // the review could not be completed as often as it may
	WhyConflictRetries  = "conflict_max_retries" // the conflict could not be resolved as often as it may
	WhyNoPR             = "no_pr"                // the pull request of a lane that has one cannot be found
	WhyMergeBlocked     = "merge_blocked"        // GitHub refused the merge (protection, checks)
	WhyGuardBlocked     = "guard_blocked"        // a guardrail blocked what the implementer was to read
	WhyGuardOutput      = "guard_output"         // a guardrail blocked what was to be written to GitHub
	WhyInvalidTicket    = "invalid_ticket"       // the ticket's awk-ticket block cannot be read
	WhyDependencyCycle  = "dependency_cycle"     // its dependencies go round in a circle
	WhyPerson           = "person"               // a person marked it on GitHub
	WhyAgentRefused     = "agent_refused"        // an agent's backend cannot be held to its role's settings: it was not run
	WhyWorkerLost       = "worker_lost"          // its ticket says a Worker is at work, and none has left a result in the time a Worker may take
	WhyDiffPolicy       = "diff_policy"          // the change, rebased in the merge queue, breaks the diff policy: a protected file, a secret
	WhyChecksStuck      = "checks_stuck"         // the checks of its pull request did not start, or did not end, in the time they may take
	WhyCheckRetries     = "check_max_retries"    // the merge queue's checks failed on its change as often as they may
	WhyMaintainer       = "maintainer_feedback"  // a maintainer's review is open on its pull request, and nothing was pushed for it since
	WhyBudget           = "budget"               // paused: its ticket's agents spent what the lane's budget allows
	// The anomaly rules (anomaly.go): paused for a person to look.
	WhyRounds        = "too_many_rounds" // it was sent back to its implementer more often than the rule allows
	WhyUsageSpike    = "usage_spike"     // a run of one of its agents used far more than such runs usually do
	WhyGuardRepeated = "guard_repeated"  // one guard rule stopped or flagged what its agents did in step after step
	// The triage of a step's error (triage.go).
	WhyStepError  = "step_error"  // a step of it ended with an error the engine has no move for, and the triage did not have it go on
	WhyTriageSkip = "triage_skip" // the triage of a step's error proposes to leave the ticket out: a person says whether it is
)

// stepErrored says whether a lane waits for a person over a step's error:
// it then knows the state the step was at (Lane.Resume).
func stepErrored(why string) bool { return why == WhyStepError || why == WhyTriageSkip }

// Attempts are the counts a lane's limits are checked against, as the
// Principal's workflow counts them today.
type Attempts struct {
	// Failures counts the implementer's failures since it last succeeded.
	Failures int `json:"failures,omitempty"`
	// Reviews counts the times the review was tried again (ReviewRetry →
	// Reviewing).
	Reviews int `json:"reviews,omitempty"`
	// Conflicts counts the times a conflict of the pull request was sent to
	// be resolved.
	Conflicts int `json:"conflicts,omitempty"`
	// Checks counts the times the merge queue's checks (the tests, CI)
	// failed on the change and sent it back. Only a reopened ticket starts
	// it again: a check that fails now and then would have the lane go round
	// between the queue and its implementer.
	Checks int `json:"checks,omitempty"`
	// Rounds counts the times the lane was sent back to its implementer:
	// the review asked for changes, the checks failed (anomaly.go). A
	// person who lets it go on from the pause it led to starts it again.
	Rounds int `json:"rounds,omitempty"`
	// Triages counts the times the triage of a step's error had the lane go
	// on (triage.go). A person who lets it go on from where such an error
	// left it starts it again.
	Triages int `json:"triages,omitempty"`
}

// Lane is a ticket's way to the integration branch, as its transitions left
// it.
type Lane struct {
	Issue int   `json:"issue"`
	State State `json:"state"`
	// PR is the lane's pull request, once there is one.
	PR int `json:"pr,omitempty"`
	// Resolve is what resolving does (ResolveConflict, ResolveRebase): set
	// while a lane is Resolving, and while an implementer resolves it.
	Resolve string `json:"resolve,omitempty"`
	// Why says why a lane needs a person (the Why constants).
	Why string `json:"why,omitempty"`
	// Note says the same for a person to read, or why a lane was paused or
	// cancelled.
	Note string `json:"note,omitempty"`
	// Resume is the state a paused lane goes back to. For a lane that waits
	// for a person over a step's error (stepErrored), it is the state that
	// step was at: where the person who lets it go on sends it back to
	// (releasedTo).
	Resume State `json:"resume,omitempty"`
	// Approved is the commit of the pull request its review approved: set
	// when the lane enters the merge queue, and kept on its way to the merge
	// (resolving a conflict the queue met, paused, waiting for a person).
	// The queue checks again a head that is not this commit.
	Approved string   `json:"approved,omitempty"`
	Attempts Attempts `json:"attempts"`
	// Priority is the person's order of the lane: 1 first, up to
	// MaxPriority; 0 is none, after every lane that has one.
	Priority int `json:"priority,omitempty"`
	// Pinned is when the person pinned the lane in a group to be done
	// together: the lanes pinned at one time are a group, and an earlier
	// group goes first. Zero is in no group.
	Pinned time.Time `json:"pinned,omitzero"`
	// Hold says the person wants the lane not merged yet: the merge queue
	// passes it over until they let it go.
	Hold bool `json:"hold,omitempty"`
	// Since is when the lane came to its state.
	Since time.Time `json:"since"`
	// Seq is the sequence number, in the event log, of its last transition.
	Seq int `json:"seq"`
}

// Cause is what moved a lane.
type Cause string

const (
	CauseOpened         Cause = "opened"           // a ticket became a lane
	CauseImported       Cause = "imported"         // a ticket the engine did not have became a lane where its labels left it (Infer)
	CauseUnblocked      Cause = "unblocked"        // what it depends on landed
	CauseBlocked        Cause = "blocked"          // something it depends on is open again
	CauseDispatched     Cause = "dispatched"       // an implementer took it
	CauseImplemented    Cause = "implemented"      // the implementer's pull request is up
	CauseNoChanges      Cause = "no_changes"       // the implementer found nothing to change
	CauseImplementFail  Cause = "implement_failed" // the implementer failed, or was lost
	CauseResolveFailed  Cause = "resolve_failed"   // resolving the pull request failed
	CauseChecked        Cause = "checked"          // the engine's checks passed
	CauseCheckFailed    Cause = "check_failed"     // the engine's checks failed
	CauseApproved       Cause = "approved"         // the review approved
	CauseChangesWanted  Cause = "changes_requested"
	CauseReviewFailed   Cause = "review_failed"   // the review could not be completed
	CauseReviewRetried  Cause = "review_retried"  // the review is tried again
	CauseConflicting    Cause = "conflicting"     // the pull request conflicts with the base, or is behind it
	CauseResolved       Cause = "resolved"        // the conflict is resolved
	CauseApprovalNeeded Cause = "approval_needed" // high risk: the owner approves
	CauseOwnerApproved  Cause = "owner_approved"
	CauseOwnerReturned  Cause = "owner_returned"
	CauseMerged         Cause = "merged"
	CauseLanded         Cause = "landed"    // its work landed outside the lane's steps: a person merged it, or an earlier run did
	CauseEscalated      Cause = "escalated" // it needs a person (Why says why)
	CauseReleased       Cause = "released"  // a person took it out of NeedsYou
	CausePaused         Cause = "paused"
	CauseResumed        Cause = "resumed"
	CauseCancelled      Cause = "cancelled"
	CauseReopened       Cause = "reopened" // a closed ticket was opened again
	// A person stopped the step a lane was at (to pause or cancel it): the
	// lane goes back to where the step began, and nothing is counted.
	CauseInterrupted Cause = "interrupted"
	// The triage of a step's error had the lane go on (triage.go): the step
	// is done again, or the change goes back to its implementer.
	CauseTriaged Cause = "triaged"

	// What a person changes of a lane, in the state it is in.
	CausePrioritized  Cause = "prioritized"
	CausePinned       Cause = "pinned"
	CauseUnpinned     Cause = "unpinned"
	CauseHeld         Cause = "held"          // not to be merged until the person lets it go
	CauseHoldReleased Cause = "hold_released" // the person let it go
)

// MaxPriority is the last of the person's priorities: 1 goes first.
const MaxPriority = 99

// inPlace says whether a cause changes something of a lane other than its
// state: the person's order, and their hold.
func inPlace(c Cause) bool {
	switch c {
	case CausePrioritized, CausePinned, CauseUnpinned, CauseHeld, CauseHoldReleased:
		return true
	}
	return false
}

// Transition is one move of a lane: what the event log keeps.
type Transition struct {
	Issue int   `json:"issue"`
	From  State `json:"from,omitempty"` // "" when the lane is opened
	To    State `json:"to"`
	Cause Cause `json:"cause"`
	// PR, Resolve, Why, Note, Priority and Approved set the lane's fields
	// of the same names; zero leaves them as they are, except as Apply says.
	PR       int    `json:"pr,omitempty"`
	Resolve  string `json:"resolve,omitempty"`
	Approved string `json:"approved,omitempty"`
	Why      string `json:"why,omitempty"`
	Note     string `json:"note,omitempty"`
	Priority int    `json:"priority,omitempty"`
	// Pinned is the time of the group a lane is pinned in (CausePinned).
	Pinned time.Time `json:"pinned,omitzero"`
	At     time.Time `json:"at"`
}

// edge is a move the state machine allows.
type edge struct {
	from  State
	to    State
	cause Cause
}

// anyLive stands for every state that is not terminal.
const anyLive State = "*"

// edges are the moves of a lane (design.md §6). A cause from anyLive may
// come from any state that is not terminal.
var edges = []edge{
	{"", Blocked, CauseOpened},
	{"", Ready, CauseOpened},
	{Blocked, Ready, CauseUnblocked},
	{Ready, Blocked, CauseBlocked},
	{Rework, Blocked, CauseBlocked},

	{Ready, Implementing, CauseDispatched},
	{Rework, Implementing, CauseDispatched},
	{Resolving, Implementing, CauseDispatched},

	{Implementing, Checking, CauseImplemented},
	{Implementing, Reviewing, CauseImplemented},
	{Implementing, Completed, CauseNoChanges},
	{Implementing, Rework, CauseImplementFail},
	{Implementing, Resolving, CauseResolveFailed},
	// The Worker found the pull request in conflict with its base, and could
	// not rebase it: the resolver resolves it.
	{Implementing, Resolving, CauseConflicting},
	// A person stopped the Worker, or the resolver: the ticket is written,
	// or the pull request resolved, again.
	{Implementing, Rework, CauseInterrupted},
	{Implementing, Resolving, CauseInterrupted},
	// An implementer that resolved the pull request's conflict, as the
	// Principal's workflow has it done: the pull request is reviewed again.
	// One the merge queue met goes back to the queue, which checks it.
	{Implementing, Reviewing, CauseResolved},
	{Implementing, Queued, CauseResolved},

	{Checking, Reviewing, CauseChecked},
	{Checking, Rework, CauseCheckFailed},

	{Reviewing, Queued, CauseApproved},
	{Reviewing, Merged, CauseMerged},
	{Reviewing, Rework, CauseChangesWanted},
	{Reviewing, ReviewRetry, CauseReviewFailed},
	{ReviewRetry, Reviewing, CauseReviewRetried},
	{Reviewing, Resolving, CauseConflicting},
	{Reviewing, AwaitingApproval, CauseApprovalNeeded},

	{AwaitingApproval, Queued, CauseOwnerApproved},
	{AwaitingApproval, Rework, CauseOwnerReturned},

	{Queued, Merged, CauseMerged},
	{Queued, Resolving, CauseConflicting},
	{Queued, Rework, CauseCheckFailed},
	{Queued, Rework, CauseChangesWanted},
	{Resolving, Queued, CauseResolved},
	{Resolving, Reviewing, CauseResolved},

	// The triage of a step's error (triage.go): the ticket is written again,
	// the pull request resolved again, or the change sent back to its
	// implementer. A review or a merge that is done again stays where it is
	// (Allowed).
	{Implementing, Rework, CauseTriaged},
	{Implementing, Resolving, CauseTriaged},
	{Reviewing, Rework, CauseTriaged},
	{Queued, Rework, CauseTriaged},

	{anyLive, NeedsYou, CauseEscalated},
	{anyLive, Merged, CauseLanded},
	{NeedsYou, Ready, CauseReleased},
	{NeedsYou, Rework, CauseReleased},
	{NeedsYou, Reviewing, CauseReleased},
	{NeedsYou, Resolving, CauseReleased},

	{anyLive, Paused, CausePaused},
	{anyLive, Cancelled, CauseCancelled},

	{Merged, Ready, CauseReopened},
	{Merged, Rework, CauseReopened},
	{Completed, Ready, CauseReopened},
	{Cancelled, Ready, CauseReopened},
	{Cancelled, Rework, CauseReopened},
}

// Allowed says whether the state machine has the move.
func Allowed(from, to State, cause Cause) bool {
	if inPlace(cause) {
		return from == to && from != "" && !from.Terminal()
	}
	if cause == CauseResumed {
		return from == Paused && to != Paused && !to.Terminal() && to.Known()
	}
	if cause == CauseTriaged && from == to {
		// The review, or the merge, is done again from the state it starts
		// in.
		return from == Reviewing || from == Queued
	}
	if cause == CauseImported {
		// A ticket the Principal's workflow, or a person, left somewhere:
		// the lane starts there. A closed ticket is not taken in.
		return from == "" && to.Known() && !to.Terminal() && to != Paused
	}
	for _, e := range edges {
		if e.to != to || e.cause != cause {
			continue
		}
		if e.from == from || (e.from == anyLive && from != "" && !from.Terminal() && from != to) {
			return true
		}
	}
	return false
}

// Apply moves a lane by a transition: the lane it was (nil for a lane that
// is opened) and the one it is now. A move the state machine does not have,
// or one that starts from another state than the lane's, is refused.
func Apply(lane *Lane, t Transition) (*Lane, error) {
	from := State("")
	if lane != nil {
		from = lane.State
	}
	if t.From != from {
		return nil, fmt.Errorf("lane #%d is %s, not %s: %s → %s (%s) does not apply", t.Issue, show(from), show(t.From), show(t.From), t.To, t.Cause)
	}
	if !Allowed(from, t.To, t.Cause) {
		return nil, fmt.Errorf("lane #%d cannot go from %s to %s (%s)", t.Issue, show(from), t.To, t.Cause)
	}
	if t.Cause == CauseResumed && lane.Resume != "" && t.To != lane.Resume {
		return nil, fmt.Errorf("lane #%d was paused in %s, not %s", t.Issue, lane.Resume, t.To)
	}

	next := Lane{Issue: t.Issue}
	if lane != nil {
		next = *lane
	}
	if inPlace(t.Cause) {
		// The lane stays as it is, and where it is since: a lane's place in
		// the merge queue is when it came into it.
		switch t.Cause {
		case CausePrioritized:
			next.Priority = t.Priority
		case CausePinned:
			next.Pinned = t.Pinned
		case CauseUnpinned:
			next.Pinned = time.Time{}
		case CauseHeld:
			next.Hold = true
		case CauseHoldReleased:
			next.Hold = false
		}
		return &next, nil
	}
	if t.Cause == CauseTriaged && t.To == from {
		// The step is done again: the lane stays as it is and where it is
		// since (its place in the merge queue), and the triage is counted.
		next.Attempts.Triages++
		return &next, nil
	}
	next.State = t.To
	next.Since = t.At
	if t.PR != 0 {
		next.PR = t.PR
	}
	if t.Priority != 0 {
		next.Priority = t.Priority
	}
	if t.To.Terminal() {
		// The person's order and hold are for getting the lane done: a
		// ticket opened again starts without them, as its attempts do.
		next.Priority, next.Pinned, next.Hold = 0, time.Time{}, false
	}

	// What a person is told belongs to the state that needs them.
	switch t.To {
	case NeedsYou, Paused, Cancelled, AwaitingApproval:
		next.Why, next.Note = t.Why, t.Note
	default:
		next.Why, next.Note = "", ""
	}
	switch {
	case t.To == Paused:
		next.Resume = from
	case t.To == NeedsYou && stepErrored(t.Why):
		// The state the step that ended with the error was at.
		next.Resume = from
	default:
		next.Resume = ""
	}

	// Resolving, and an implementer at work on a resolution, know what
	// they resolve; nothing else does.
	switch {
	case t.To == Resolving:
		// A lane that comes back to resolving (resumed, released, failed)
		// still resolves what it did.
		if t.Resolve != "" {
			next.Resolve = t.Resolve
		}
		if next.Resolve == "" {
			next.Resolve = ResolveConflict
		}
	case t.To == Implementing && from == Resolving:
	case t.To == Paused || t.To == NeedsYou:
	default:
		next.Resolve = ""
	}

	// The commit the review approved goes with the lane to the merge, and
	// no further.
	switch {
	case t.Approved != "":
		next.Approved = t.Approved
	case t.To == Queued, t.To == Resolving, t.To == Paused, t.To == NeedsYou:
	case t.To == Implementing && from == Resolving:
	default:
		next.Approved = ""
	}

	switch t.Cause {
	case CauseImplementFail:
		next.Attempts.Failures++
	case CauseImplemented, CauseNoChanges, CauseResolved:
		next.Attempts.Failures = 0
	case CauseReviewRetried:
		next.Attempts.Reviews++
	case CauseCheckFailed:
		next.Attempts.Checks++
		next.Attempts.Rounds++
	case CauseChangesWanted:
		next.Attempts.Rounds++
	case CauseTriaged:
		next.Attempts.Triages++
		if from == Reviewing || from == Queued {
			// The change was sent back to its implementer.
			next.Attempts.Rounds++
		}
	case CauseResumed:
		// A person looked at a lane that went round too often: it may go
		// round as often again.
		if lane.Why == WhyRounds {
			next.Attempts.Rounds = 0
		}
	case CauseReleased:
		// A person looked at a review or a resolution that was tried as
		// often as it may be, and let it go on: it is tried as often again.
		switch lane.Why {
		case WhyReviewMaxRetries:
			next.Attempts.Reviews = 0
		case WhyConflictRetries:
			next.Attempts.Conflicts = 0
		case WhyStepError, WhyTriageSkip:
			next.Attempts.Triages = 0
		}
	case CauseConflicting:
		if t.Resolve != ResolveRebase {
			next.Attempts.Conflicts++
		}
	case CauseReopened:
		next.Attempts = Attempts{}
	}
	return &next, nil
}

func show(s State) string {
	if s == "" {
		return "(none)"
	}
	return string(s)
}

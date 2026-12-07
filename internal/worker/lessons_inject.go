package worker

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/guard"
	"github.com/silver2dream/ai-workflow-kit/internal/lessons"
)

// loadLessonsSection selects ticket-relevant lessons, records the injection
// for later hit/miss settlement, and returns the prompt section body.
// Best-effort: any failure returns "" and never blocks the dispatch.
func loadLessonsSection(stateRoot string, issueID int, ticket string, cfg *workflowLessons) string {
	return loadJudgedLessonsSection(context.Background(), stateRoot, issueID, ticket, cfg, nil)
}

// loadJudgedLessonsSection is loadLessonsSection with the project's
// classifier (check) judging each lesson selected before it is given
// (lessons.Picked): nil leaves the rules alone.
func loadJudgedLessonsSection(ctx context.Context, stateRoot string, issueID int, ticket string, cfg *workflowLessons, check guard.Check) string {
	// No configuration at all means the default: the loop is on.
	if cfg != nil && !cfg.IsEnabled() {
		return ""
	}
	// What fails the screening is held back before it reaches the Worker,
	// and stays held back until a person approves it.
	store, err := lessons.LoadForPrompt(stateRoot, issueID)
	if err != nil || len(store.Lessons) == 0 {
		return ""
	}

	// Reuse the knowledge-graph ticket tokenizer for scope signals; the
	// ticket text itself provides category signals.
	q := lessons.Query{
		PathTokens: ticketPathTokens(ticket),
		Categories: lessons.KeywordCategories(ticket),
	}

	topK, maxChars := 0, 0
	if cfg != nil {
		topK = cfg.InjectTopK
		maxChars = cfg.InjectMaxChars
	}
	now := time.Now().UTC()
	selected := lessons.Picked(ctx, stateRoot, issueID, store, check, func(s *lessons.Store) []lessons.Lesson {
		return lessons.Select(s, q, topK, maxChars, now)
	})
	if len(selected) == 0 {
		// Clear any stale attribution from a previous attempt.
		_ = lessons.RecordInjection(stateRoot, issueID, nil)
		return ""
	}

	if err := lessons.RecordInjection(stateRoot, issueID, lessons.IDs(selected)); err != nil {
		fmt.Fprintf(os.Stderr, "[WORKER] warning: failed to record lesson injection: %v\n", err)
	}
	return lessons.FormatForPrompt(selected)
}

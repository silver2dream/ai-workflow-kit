package analyzer

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/layout"
	"github.com/silver2dream/ai-workflow-kit/internal/stopmark"
	"github.com/silver2dream/ai-workflow-kit/internal/workflow"
)

// Constants for loop safety
const (
	MaxLoop                  = 1000
	DefaultMaxReviewAttempts = 3
)

// Analyzer implements workflow decision logic
type Analyzer struct {
	StateRoot string
	Config    *Config
	GHClient  GitHubClientInterface
	GHTimeout time.Duration
	// ReadOnly decides without acting on the decision: no label is
	// changed and no attempt is counted. The engine's shadow decides so
	// (LabelDecision; design.md §5.1).
	ReadOnly bool
	// AttemptsOf, when it is set, counts the attempts in the place of the
	// state files: the engine's shadow gives the counts of its lanes. ok
	// false is no count there, and the file is read.
	AttemptsOf func(kind string, pr int) (count int, ok bool)
	only       int        // the one issue the run is limited to, 0 for every ticket (see LimitTo)
	mu         sync.Mutex // protects loop counter updates
}

// New creates a new Analyzer
func New(stateRoot string, config *Config) *Analyzer {
	if stateRoot == "" {
		stateRoot = "."
	}
	timeout := 30 * time.Second
	return &Analyzer{
		StateRoot: stateRoot,
		Config:    config,
		GHClient:  NewGitHubClient(timeout),
		GHTimeout: timeout,
	}
}

// Precheck is what is decided before any ticket is looked at: a
// configuration that cannot be read, a stop that was asked for, too many
// rounds, too many failures in a row. nil is none of them. It counts the
// round.
func (a *Analyzer) Precheck() *Decision {
	// Check for config
	if a.Config == nil {
		configPath := config.Path(a.StateRoot)
		config, err := LoadConfig(configPath)
		if err != nil {
			// A file that is not there is created; a file that cannot be used
			// is corrected. The run stops either way, and says which.
			reason := ReasonConfigNotFound
			if !os.IsNotExist(err) {
				reason = ReasonConfigInvalid
				fmt.Fprintf(os.Stderr, "[analyzer] error: %v\n", err)
			}
			return &Decision{
				NextAction: ActionNone,
				ExitReason: reason,
			}
		}
		a.Config = config
	}

	// A stop was asked for: nothing more is handed out. This is how a stop
	// reaches a Principal in the middle of its session; the run's own loop
	// looks for the marker only between sessions. The reason is the marker's
	// when `awkit stop-workflow` knows it, and the user's otherwise.
	if reason, stopped := stopmark.Read(a.StateRoot); stopped {
		if !workflow.IsValidExitReason(reason) {
			reason = ReasonStopRequested
		}
		return &Decision{NextAction: ActionNone, ExitReason: reason}
	}

	// Step 0: Loop safety check
	loopCount, err := a.updateLoopCount()
	if err != nil {
		// If we can't update/read loop count, stop to prevent infinite loop
		return &Decision{
			NextAction: ActionNone,
			ExitReason: ReasonLoopCountError,
		}
	}
	if loopCount >= MaxLoop {
		return &Decision{
			NextAction: ActionNone,
			ExitReason: ReasonMaxLoopReached,
		}
	}

	return nil
}

// Candidates is up to max pending tickets that can start, in the order to
// start them, passing over those skip says to (nil passes over none); and
// what was decided past them or instead (Picks). It looks at the tickets as
// NextTicket does, and may change GitHub as it does, for the tickets it
// looks at: with max 1 and nothing passed over, its one ticket, or else its
// Then, is NextTicket's decision.
func (a *Analyzer) Candidates(ctx context.Context, max int, skip Skip, order Order) (Picks, error) {
	if max < 1 {
		return Picks{}, fmt.Errorf("candidates: max is %d; at least one ticket is asked for", max)
	}
	return a.candidates(ctx, 0, max, skip, order), nil
}

// candidates is steps 3 to 5 for up to max tickets.
func (a *Analyzer) candidates(ctx context.Context, apiErrors, max int, skip Skip, order Order) Picks {
	labels := a.Config.GitHub.Labels

	// Step 3: Pick the next tickets among the pending ones: the lowest
	// numbers whose dependencies are done.
	lookup := a.newTicketLookup()
	pendingIssues, err := a.GHClient.ListPendingIssues(ctx, labels)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[analyzer] warning: failed to check pending issues: %v\n", err)
		apiErrors++
	}
	if err == nil {
		picks, lookupErrors := a.walk(ctx, pendingIssues, lookup, max, skip, order)
		apiErrors += lookupErrors
		if len(picks.Tickets) > 0 || picks.Then != nil || len(picks.Skipped) > 0 {
			return picks
		}
	}

	// Step 4: Nothing is left to dispatch. The run is complete once no task
	// issue is open, and no ticket was closed without its work landing.
	openCount, err := a.GHClient.CountOpenIssues(ctx, labels.Task)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[analyzer] warning: failed to count open issues: %v\n", err)
		apiErrors++
	}
	if err == nil && openCount == 0 {
		redo, err := a.falseCompletion(ctx, lookup)
		switch {
		case err != nil:
			fmt.Fprintf(os.Stderr, "[analyzer] warning: failed to check that the closed tickets landed: %v\n", err)
			apiErrors++
		case redo != nil:
			return Picks{Then: redo}
		default:
			return Picks{Then: &Decision{NextAction: ActionAllComplete}}
		}
	}

	// Step 5: No actionable tasks
	// Distinguish between "no tasks found" and "couldn't check due to API errors"
	if apiErrors > 0 {
		return Picks{Then: &Decision{NextAction: ActionNone, ExitReason: ReasonGitHubAPIError}}
	}
	return Picks{Then: &Decision{NextAction: ActionNone, ExitReason: ReasonNoActionableTasks}}
}

// writeFileAtomic writes data to a file atomically using tmp+rename pattern
// This prevents file corruption if the process crashes during write
// Note: On Windows, os.Rename cannot overwrite existing files, so we remove first
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}

	tmpFile := path + ".tmp"
	if err := os.WriteFile(tmpFile, data, perm); err != nil {
		return err
	}

	// Remove target file first for Windows compatibility
	// On Windows, os.Rename fails if destination exists
	_ = os.Remove(path)

	if err := os.Rename(tmpFile, path); err != nil {
		os.Remove(tmpFile) // cleanup on failure
		return err
	}
	return nil
}

// updateLoopCount increments and returns the loop count
// This method is safe for concurrent use.
func (a *Analyzer) updateLoopCount() (int, error) {
	// Lock to prevent concurrent read-modify-write race conditions
	a.mu.Lock()
	defer a.mu.Unlock()

	loopFile := filepath.Join(a.StateRoot, ".ai", "state", "loop_count")

	// Read current count
	data, err := os.ReadFile(loopFile)
	count := 0
	if err == nil {
		count, _ = strconv.Atoi(strings.TrimSpace(string(data)))
	}

	// Increment
	count++

	// Write back atomically
	if err := writeFileAtomic(loopFile, []byte(strconv.Itoa(count)), 0644); err != nil {
		return count, err
	}

	return count, nil
}

// extractPRNumberForIssue extracts PR number from result file, issue body, or branch lookup
// PRNumber is the pull request of a ticket: the one its Worker's result
// names, or the one its body links; 0 when there is none.
func (a *Analyzer) PRNumber(issue int, body string) int {
	return a.extractPRNumberForIssue(issue, body)
}

func (a *Analyzer) extractPRNumberForIssue(issueNumber int, issueBody string) int {
	// Try result file first (most reliable: has pr_url from worker)
	resultFile := layout.Result(a.StateRoot, issueNumber)
	if data, err := os.ReadFile(resultFile); err == nil {
		var result struct {
			PRURL    string `json:"pr_url"`
			PRNumber int    `json:"pr_number"`
		}
		if json.Unmarshal(data, &result) == nil {
			// Try pr_number field first (integer, more reliable)
			if result.PRNumber > 0 {
				return result.PRNumber
			}
			// Fallback to pr_url string parsing
			if result.PRURL != "" {
				if num := ExtractPRNumber(result.PRURL); num > 0 {
					return num
				}
			}
		}
	}

	// Try issue body
	if num := ExtractPRNumber(issueBody); num > 0 {
		return num
	}

	// Fallback: look up PR by branch name convention (feat/ai-issue-{N})
	branchName := fmt.Sprintf("feat/ai-issue-%d", issueNumber)
	if prNum, err := a.GHClient.FindPRByBranch(context.Background(), branchName); err == nil && prNum > 0 {
		return prNum
	}

	return 0
}

// updateIssueLabels is a helper that logs warnings if label operations fail.
// Label operations are non-critical - we log warnings but don't fail the workflow.
func (a *Analyzer) updateIssueLabels(ctx context.Context, issueNumber int, addLabels, removeLabels []string) {
	if a.ReadOnly {
		return
	}
	for _, label := range removeLabels {
		if err := a.GHClient.RemoveLabel(ctx, issueNumber, label); err != nil {
			fmt.Fprintf(os.Stderr, "[analyzer] warning: failed to remove label %q from issue #%d: %v\n", label, issueNumber, err)
		}
	}
	for _, label := range addLabels {
		if err := a.GHClient.AddLabel(ctx, issueNumber, label); err != nil {
			fmt.Fprintf(os.Stderr, "[analyzer] warning: failed to add label %q to issue #%d: %v\n", label, issueNumber, err)
		}
	}
}

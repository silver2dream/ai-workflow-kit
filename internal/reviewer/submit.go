package reviewer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/analyzer"
	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/ghutil"
	"github.com/silver2dream/ai-workflow-kit/internal/gitlock"
	"github.com/silver2dream/ai-workflow-kit/internal/guard"
	"github.com/silver2dream/ai-workflow-kit/internal/jittest"
	"github.com/silver2dream/ai-workflow-kit/internal/lessons"
	"github.com/silver2dream/ai-workflow-kit/internal/session"
	"github.com/silver2dream/ai-workflow-kit/internal/trace"
)

// HookFirer is the interface for firing lifecycle hooks.
type HookFirer interface {
	Fire(ctx context.Context, event string, envVars map[string]string) error
}

// SubmitReviewOptions configures the submit review operation
type SubmitReviewOptions struct {
	PRNumber       int
	IssueNumber    int
	Score          int    // 1-10
	CIStatus       string // "passed" | "failed"
	ReviewBody     string
	StateRoot      string
	WorktreePath   string // Path to worktree for test execution
	TestCommand    string // Command to run tests
	Language       string // Programming language for test name validation
	Ticket         string // Issue body with acceptance criteria
	ScoreThreshold int    // Minimum score to approve (default: 7, from config)
	MergeStrategy  string // Merge strategy: "squash" | "merge" | "rebase" (default: "squash", from config)
	GHTimeout      time.Duration
	TestTimeout    time.Duration
	HookRunner     HookFirer // nil = no hooks
	// Structured, when non-nil, is the agent-submitted structured review:
	// severity counts and criteria verifications come straight from it
	// (no prose parsing), and ReviewBody carries its rendered markdown.
	Structured *StructuredReview
	// Publisher does what the review does outside itself; nil is the
	// Principal's workflow's (the gh CLI and the labels).
	Publisher Publisher
	// TestRun, when non-nil, is the run of the tests the evidence is checked
	// against: one the caller made in the worktree (the engine runs the
	// tests before the review, and gives the reviewer their results). nil
	// runs them here.
	TestRun *TestRun
	// Diff is the pull request's diff, when the caller has read it; "" reads
	// it where it is needed.
	Diff string
	// EngineGenerates says the tests written from the diff (review.jittest)
	// are the caller's: the engine has its tester write them and runs them
	// itself, in a container where the agents are in containers (design.md
	// §5.8, 3.3f), and GeneratedTests is what came of it, nil when there
	// are none. Without it the tests are generated and run here, on this
	// computer, as the Principal's workflow does.
	EngineGenerates bool
	GeneratedTests  *jittest.Result

	// headSHA is the commit checked out in the worktree when the review
	// started: the version this review judges. SubmitReview fills it in
	// before anything can merge or remove the worktree.
	headSHA string

	// Queue leaves the merge to the engine's merge queue: a pull request
	// the review approves is approved on GitHub and not merged, and the
	// result says NextQueued, with the commit approved.
	Queue bool
}

// SubmitReviewResult holds the result of submitting a review
type SubmitReviewResult struct {
	Result string // merged, changes_requested, review_blocked, merge_failed
	Reason string
	// Next is what the ticket does now (the Next constants): what the
	// Principal's workflow reads from the labels the review set.
	Next string
	// NeedsYou says why a person is needed, when Next is NextNeedsYou (the
	// NeedsYou constants).
	NeedsYou string
	// Head is the commit approved, when Next is NextQueued: the one the
	// review's tests ran on.
	Head string
}

// fillDefaults sets what the caller left open. The tests are run again with
// the limit the configuration gives a build or a test command; the review had
// five minutes whatever the project said.
func (opts *SubmitReviewOptions) fillDefaults() {
	if opts.GHTimeout == 0 {
		opts.GHTimeout = 60 * time.Second
	}
	if opts.TestTimeout == 0 {
		opts.TestTimeout = GetReviewSettings(opts.StateRoot).TestTimeout
	}
	if opts.ScoreThreshold <= 0 {
		opts.ScoreThreshold = 7
	}
	if opts.MergeStrategy == "" {
		opts.MergeStrategy = "squash"
	}
}

// SubmitReview submits a PR review and handles the result
func SubmitReview(ctx context.Context, opts SubmitReviewOptions) (result *SubmitReviewResult, err error) {
	if opts.StateRoot == "" {
		return nil, fmt.Errorf("state root is required")
	}
	opts.fillDefaults()
	// What the guard keeps from GitHub is recorded under this project and
	// this ticket, wherever the review was started from.
	ctx = guard.WithScope(ctx, guard.Scope{StateRoot: opts.StateRoot, Issue: opts.IssueNumber})

	// Write review_start event
	trace.WriteEvent(trace.ComponentReviewer, trace.TypeReviewStart, trace.LevelInfo,
		trace.WithPR(opts.PRNumber),
		trace.WithIssue(opts.IssueNumber),
		trace.WithData(map[string]any{
			"score":     opts.Score,
			"ci_status": opts.CIStatus,
		}))

	// Write review_decision event on function return
	defer func() {
		decision := "unknown"
		reason := ""
		if result != nil {
			decision = result.Result
			reason = result.Reason
		}
		level := trace.LevelInfo
		if decision == "changes_requested" || decision == "review_blocked" {
			level = trace.LevelWarn
		}
		if err != nil {
			level = trace.LevelError
		}

		// Build conditions map with optional reason
		conditions := map[string]any{
			"score":     opts.Score,
			"ci_status": opts.CIStatus,
			"pr_number": opts.PRNumber,
		}
		if reason != "" {
			conditions["reason"] = reason
		}

		trace.WriteDecisionEvent(trace.ComponentReviewer, trace.TypeReviewDecision, trace.Decision{
			Rule:       "review score and CI status determines merge decision",
			Conditions: conditions,
			Result:     decision,
		}, trace.WithPR(opts.PRNumber), trace.WithIssue(opts.IssueNumber))

		// Also write review_end event with reason if present
		endData := map[string]any{"result": decision}
		if reason != "" {
			endData["reason"] = reason
		}
		trace.WriteEvent(trace.ComponentReviewer, trace.TypeReviewEnd, level,
			trace.WithPR(opts.PRNumber),
			trace.WithIssue(opts.IssueNumber),
			trace.WithData(endData))

		// Fire post_review hooks (non-blocking, best-effort)
		if opts.HookRunner != nil {
			hookEnv := map[string]string{
				"AWK_PR":       fmt.Sprintf("%d", opts.PRNumber),
				"AWK_ISSUE":    fmt.Sprintf("%d", opts.IssueNumber),
				"AWK_SCORE":    fmt.Sprintf("%d", opts.Score),
				"AWK_DECISION": decision,
			}
			_ = opts.HookRunner.Fire(ctx, "post_review", hookEnv)
		}
	}()

	// Fire pre_review hooks
	if opts.HookRunner != nil {
		hookEnv := map[string]string{
			"AWK_PR":    fmt.Sprintf("%d", opts.PRNumber),
			"AWK_ISSUE": fmt.Sprintf("%d", opts.IssueNumber),
		}
		if err := opts.HookRunner.Fire(ctx, "pre_review", hookEnv); err != nil {
			return nil, fmt.Errorf("pre_review hook aborted: %w", err)
		}
	}

	// Get session ID
	sessionMgr := session.NewManager(opts.StateRoot)
	sessionID := sessionMgr.GetCurrentSessionID()
	if sessionID == "" {
		sessionID = "unknown"
	}

	// Prepare review directory
	reviewDir := filepath.Join(opts.StateRoot, ".ai", "state", "reviews", fmt.Sprintf("pr-%d", opts.PRNumber))
	if err := os.MkdirAll(reviewDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create review directory: %w", err)
	}

	// Save review body
	reviewMDPath := filepath.Join(reviewDir, "review.md")
	_ = os.WriteFile(reviewMDPath, []byte(opts.ReviewBody), 0644)

	// Fetch ticket if not provided
	if opts.Ticket == "" {
		ticket, err := opts.publisher().Ticket(ctx, opts.IssueNumber)
		if err != nil {
			return nil, fmt.Errorf("failed to fetch ticket: %w", err)
		}
		opts.Ticket = ticket
	}

	// Get worktree path if not provided
	if opts.WorktreePath == "" {
		opts.WorktreePath = filepath.Join(opts.StateRoot, ".worktrees", fmt.Sprintf("issue-%d", opts.IssueNumber))
	}
	opts.headSHA = worktreeHeadFunc(opts.WorktreePath)

	// Get test command and language if not provided
	if opts.TestCommand == "" || opts.Language == "" {
		settings := getRepoSettingsFromConfig(opts.StateRoot, opts.WorktreePath)
		if opts.TestCommand == "" {
			opts.TestCommand = settings.TestCommand
		}
		if opts.Language == "" {
			opts.Language = settings.Language
		}
	}

	// JiTTest: run independent tests generated from PR diff (if enabled),
	// or take the ones the engine's tester wrote.
	jitResult := opts.GeneratedTests
	if !opts.EngineGenerates {
		jitResult = runJiTTestIfEnabled(ctx, opts)
	}
	if jitResult != nil {
		fmt.Printf("[REVIEW] JiT Tests — Generated: %d, Passed: %d, Failed: %d, Skipped: %d\n",
			jitResult.Generated, jitResult.Passed, jitResult.Failed, jitResult.Skipped)

		if jitResult.Error != "" {
			fmt.Printf("[REVIEW] JiT Test note: %s\n", jitResult.Error)
		}

		// Record stats (non-blocking)
		if err := jittest.RecordRun(opts.StateRoot, opts.Language, jitResult); err != nil {
			fmt.Fprintf(os.Stderr, "[REVIEW] warning: failed to record JiT stats: %v\n", err)
		}
	}

	// Verify evidence using new test-based verification
	fmt.Printf("[REVIEW] Starting verification...\n")
	fmt.Printf("[REVIEW] Worktree: %s\n", opts.WorktreePath)
	fmt.Printf("[REVIEW] Test Command: %s\n", opts.TestCommand)
	fmt.Printf("[REVIEW] Language: %s\n", opts.Language)

	verifyOpts := VerifyOptions{
		Ticket:       opts.Ticket,
		ReviewBody:   opts.ReviewBody,
		WorktreePath: opts.WorktreePath,
		TestCommand:  opts.TestCommand,
		TestTimeout:  opts.TestTimeout,
		Language:     opts.Language,
	}
	if opts.Structured != nil {
		verifyOpts.Verifications = opts.Structured.ToVerifications()
	}
	verifyOpts.TestRun = opts.TestRun
	verifyReport, verifyErr := VerifyTestEvidenceWithReport(ctx, verifyOpts)

	if verifyErr != nil {
		fmt.Printf("[REVIEW] ❌ Verification failed: %s\n", verifyErr.Message)
		if verifyErr.Details != nil {
			for _, d := range verifyErr.Details {
				fmt.Printf("[REVIEW]   - %s\n", d)
			}
		}
		return handleVerificationFailure(ctx, opts, sessionID, verifyErr)
	}

	// Severity/verdict consistency gate: the numeric score and the
	// severity-tagged findings must tell the same story (system-enforced
	// counterpart of the pr-reviewer prompt contract).
	if severityCheckEnabled(opts.StateRoot) {
		var sevErr *EvidenceError
		if opts.Structured != nil {
			sevErr = ValidateSeverityCounts(opts.Score, opts.ScoreThreshold, opts.Structured.SeverityCounts())
		} else {
			sevErr = ValidateSeverityConsistency(opts.Score, opts.ScoreThreshold, opts.ReviewBody)
		}
		if sevErr != nil {
			fmt.Printf("[REVIEW] ❌ Severity consistency check failed: %s\n", sevErr.Message)
			for _, d := range sevErr.Details {
				fmt.Printf("[REVIEW]   - %s\n", d)
			}
			return handleVerificationFailure(ctx, opts, sessionID, sevErr)
		}
	}

	fmt.Printf("[REVIEW] ✅ All verifications passed\n")

	// Multi-model consensus (review.multi_model): run secondary reviewers on
	// the PR diff and let the weighted consensus replace the primary score
	// for every decision below. The consensus section rides on ReviewBody so
	// approval and rejection comments both carry it.
	if settings := LoadMultiModelSettings(opts.StateRoot); settings != nil {
		fmt.Printf("[REVIEW] Multi-model review: running %d secondary reviewer(s)...\n", len(settings.Reviewers))
		if consensus, section, applied := ApplyMultiModelConsensus(ctx, opts.PRNumber, opts.Score, opts.ReviewBody, settings, opts.GHTimeout); applied {
			fmt.Printf("[REVIEW] Consensus score: %d/10 (primary: %d/10)\n", consensus, opts.Score)
			opts.ReviewBody += "\n\n" + section
			opts.Score = consensus
		}
	}

	// Count criteria for reporting
	criteria := ParseAcceptanceCriteria(opts.Ticket)
	criteriaCount := len(criteria)

	// Post AWK Review Comment. Degraded verification modes are surfaced
	// honestly instead of implying every check ran.
	testsCell := "✅ Passed"
	assertionsCell := "✅ Found"
	metaRow := ""
	if verifyReport != nil {
		if verifyReport.FileLevelOnly {
			testsCell = "✅ Passed (file-level output only)"
			assertionsCell = "⚠️ Skipped — test runner produced no per-test names"
		}
		if n := len(verifyReport.MetaCriteria); n > 0 {
			metaRow = fmt.Sprintf("\n| Meta Criteria | %d (verified by overall test pass only) |", n)
		}
	}

	timestamp := time.Now().UTC().Format(time.RFC3339)
	commentBody := fmt.Sprintf(`<!-- AWK:session:%s -->
🤖 **AWK Review**

| Field | Value |
|-------|-------|
| Reviewer Session | `+"`%s`"+` |
| Review Timestamp | %s |
| CI Status | %s |
| Criteria Verified | %d |
| Tests Executed | %s |
| Assertions Verified | %s |%s
| Score | %d/10 |

%s`, sessionID, sessionID, timestamp, opts.CIStatus, criteriaCount, testsCell, assertionsCell, metaRow, opts.Score, opts.ReviewBody)

	// Append JiT test results if available
	if jitResult != nil && jitResult.Generated > 0 {
		commentBody += "\n\n" + jitResult.FormatComment()
	}

	// Post PR comment (non-critical, log warning if failed). One the guard
	// kept from GitHub is not: a review that cannot be shown is not acted on.
	if err := opts.publisher().CommentPR(ctx, opts.PRNumber, commentBody); err != nil {
		if errors.Is(err, guard.ErrBlocked) {
			return holdForGuard(ctx, opts, err), nil
		}
		fmt.Fprintf(os.Stderr, "[REVIEW] warning: failed to post PR comment: %v\n", err)
	}

	// Check if JiT test failure should block merge
	if jitResult != nil && jitResult.IsBlocking(jitFailurePolicy(opts.StateRoot)) {
		fmt.Printf("[REVIEW] ❌ JiT tests failed with block policy — requesting changes\n")
		if opts.EngineGenerates {
			return sendBackForWrittenTests(ctx, opts, jitResult)
		}
		return handleJiTTestBlock(ctx, opts, sessionID, jitResult)
	}

	// A maintainer's review outranks the automated verdict: a pull request
	// the automated review would approve is not merged over open feedback.
	human, held := applyHumanGate(ctx, opts)
	if held != nil {
		return held, nil
	}

	// Submit GitHub Review
	if opts.Score >= opts.ScoreThreshold {
		// Approve (critical operation - must succeed)
		if err := opts.publisher().Approve(ctx, opts.PRNumber, opts.Score); err != nil {
			return nil, fmt.Errorf("failed to approve PR #%d: %w", opts.PRNumber, err)
		}

		if opts.CIStatus == "passed" {
			// The engine's merge queue merges it, once it is checked again
			// on the integration branch as it is then.
			if opts.Queue {
				if err := SaveApproval(opts.StateRoot, Approval{PR: opts.PRNumber, Issue: opts.IssueNumber, Score: opts.Score, Head: opts.headSHA, At: time.Now().UTC()}); err != nil {
					fmt.Fprintf(os.Stderr, "[REVIEW] warning: the approval could not be kept: %v\n", err)
				}
				return &SubmitReviewResult{Result: "approved", Next: NextQueued, Head: opts.headSHA}, nil
			}

			// Try to merge
			if err := opts.publisher().Merge(ctx, opts.PRNumber, opts.MergeStrategy); err != nil {
				return handleMergeFailure(ctx, opts, sessionID, err)
			}
			followMerge(ctx, opts)
			return &SubmitReviewResult{Result: "merged", Next: NextMerged}, nil
		}

		// Checks that did not run because the pull request conflicts with,
		// or is behind, its base: it is resolved, then reviewed again.
		if opts.CIStatus == "unknown" {
			if state := opts.publisher().MergeState(ctx, opts.PRNumber); state == "DIRTY" || state == "BEHIND" {
				return conflictBeforeChecks(ctx, opts, state), nil
			}
		}

		// CI not passed - treat as changes_requested so Worker fixes CI issues
		// Use review-failed label (not ai-task) to avoid infinite dispatch loop
		ciReason := "CI failed"
		ciStatusDisplay := "❌ 失敗"
		if opts.CIStatus == "unknown" {
			ciReason = "CI status unknown"
			ciStatusDisplay = "⚠️ 無法確認（未自動合併以確保安全）"
		}

		if err := opts.publisher().CommentIssue(ctx, opts.IssueNumber, fmt.Sprintf(`## AWK Review 通過，但 CI 未通過

審查評分: %d/10 ✅

%s

---
**CI 狀態**: %s

請檢查 CI 日誌並修復問題後重新提交。
PR: #%d`, opts.Score, opts.ReviewBody, ciStatusDisplay, opts.PRNumber)); err != nil {
			fmt.Fprintf(os.Stderr, "[REVIEW] warning: failed to post issue comment: %v\n", err)
		}

		if err := opts.publisher().Labels(ctx, opts.IssueNumber, []string{"review-failed"}, []string{"pr-ready"}); err != nil {
			fmt.Fprintf(os.Stderr, "[REVIEW] warning: failed to edit issue labels: %v\n", err)
		}

		// Learning loop: record the CI failure (fire-and-forget)
		closeLearningLoop(ctx, opts, learningOutcome{
			Outcome:    lessons.OutcomeChangesRequested,
			Categories: []string{"ci-failure"},
			Findings:   ciReason,
		})

		return &SubmitReviewResult{Result: "changes_requested", Reason: ciReason, Next: NextReviewRetry}, nil
	}

	// Request changes (critical operation - must succeed)
	if err := opts.publisher().RequestChanges(ctx, opts.PRNumber, opts.Score); err != nil {
		return nil, fmt.Errorf("failed to request changes on PR #%d: %w", opts.PRNumber, err)
	}
	if err := opts.publisher().Labels(ctx, opts.IssueNumber, []string{"ai-task"}, []string{"pr-ready"}); err != nil {
		fmt.Fprintf(os.Stderr, "[REVIEW] warning: failed to edit issue labels: %v\n", err)
	}

	// Open maintainer feedback goes to the Worker in the same round, ahead
	// of the automated findings.
	humanSection := human.sectionForRejection(opts)

	if err := opts.publisher().CommentIssue(ctx, opts.IssueNumber, fmt.Sprintf(`## AWK Review 不通過 (score: %d/10)

%s%s

---
**Worker 請根據以上意見修改後重新提交。**
PR: #%d`, opts.Score, humanSection, opts.ReviewBody, opts.PRNumber)); err != nil {
		fmt.Fprintf(os.Stderr, "[REVIEW] warning: failed to post issue comment: %v\n", err)
	}

	// Learning loop: record the score-based rejection (fire-and-forget)
	closeLearningLoop(ctx, opts, learningOutcome{
		Outcome:  lessons.OutcomeChangesRequested,
		Findings: rejectionFindings(opts),
	})

	return &SubmitReviewResult{Result: "changes_requested", Next: NextRework}, nil
}

func handleVerificationFailure(ctx context.Context, opts SubmitReviewOptions, sessionID string, err *EvidenceError) (*SubmitReviewResult, error) {
	if labelErr := opts.publisher().Labels(ctx, opts.IssueNumber, []string{"review-failed"}, []string{"pr-ready"}); labelErr != nil {
		fmt.Fprintf(os.Stderr, "[REVIEW] warning: failed to edit issue labels: %v\n", labelErr)
	}

	// Record feedback for verification failure (fire-and-forget)
	verifyCategory := "verification"
	switch err.Code {
	case 1:
		verifyCategory = "criteria-mapping"
	case 2:
		verifyCategory = "test-execution"
	case 3:
		verifyCategory = "assertion"
	case 4:
		verifyCategory = "severity-consistency"
	}
	findings := err.Message
	if len(err.Details) > 0 {
		findings += "\n- " + strings.Join(err.Details, "\n- ")
	}
	closeLearningLoop(ctx, opts, learningOutcome{
		Outcome:    lessons.OutcomeReviewBlocked,
		Categories: []string{verifyCategory},
		Findings:   findings,
	})

	var details string
	if err.Details != nil {
		details = "\n```\n"
		for _, d := range err.Details {
			details += "- " + d + "\n"
		}
		details += "```\n"
	}

	failureType := "verification"
	switch err.Code {
	case 1:
		failureType = "criteria/mapping"
	case 2:
		failureType = "test execution"
	case 3:
		failureType = "assertion"
	case 4:
		failureType = "severity consistency"
	}

	if commentErr := opts.publisher().CommentIssue(ctx, opts.IssueNumber, fmt.Sprintf(`## AWK Review blocked

審查驗證失敗（%s）。

PR: #%d

錯誤: %s
%s
已標記 review-failed。下一個 session 的 subagent 將重新審查。
**當前 session 不應重試。**`, failureType, opts.PRNumber, err.Message, details)); commentErr != nil {
		fmt.Fprintf(os.Stderr, "[REVIEW] warning: failed to post issue comment: %v\n", commentErr)
	}

	// Build detailed reason including failed tests
	reason := err.Message
	if len(err.Details) > 0 {
		reason += ": " + strings.Join(err.Details, ", ")
	}

	return &SubmitReviewResult{Result: "review_blocked", Reason: reason, Next: NextReviewRetry}, nil
}

// holdForGuard stops a review whose comment the guard kept from GitHub: what
// it would have written holds what looks like a credential or personal data.
// Nothing is approved or merged; a person looks at the ticket. The issue is
// told why in the guard's words, which name the kind of data, never the data.
func holdForGuard(ctx context.Context, opts SubmitReviewOptions, blocked error) *SubmitReviewResult {
	fmt.Fprintf(os.Stderr, "[REVIEW] the review's comment was not posted: %v\n", blocked)
	if err := opts.publisher().Labels(ctx, opts.IssueNumber, []string{"needs-human-review"}, []string{"pr-ready"}); err != nil {
		fmt.Fprintf(os.Stderr, "[REVIEW] warning: failed to edit issue labels: %v\n", err)
	}
	comment := fmt.Sprintf(`## AWK Review: 審查留言被擋下（需要人工介入）

PR #%d 的審查留言沒有送出：%v

AWK 不會核准或合併一份沒有留下紀錄的審查。請看過這個 PR 與審查紀錄（`+"`awkit events --issue %d`"+`），處理完後移除 needs-human-review 標籤。`,
		opts.PRNumber, blocked, opts.IssueNumber)
	if err := opts.publisher().CommentIssue(ctx, opts.IssueNumber, comment); err != nil {
		fmt.Fprintf(os.Stderr, "[REVIEW] warning: failed to post issue comment: %v\n", err)
	}
	return &SubmitReviewResult{Result: "review_blocked", Reason: blocked.Error(), Next: NextNeedsYou, NeedsYou: NeedsYouGuardOutput}
}

// conflictBeforeChecks is the result of a review whose pull request's checks
// did not run because it conflicts with its base (DIRTY) or is behind it
// (BEHIND): GitHub runs no CI on a pull request it cannot merge, so another
// review would find its CI unknown again, as often as a review is tried. It
// is resolved first, and reviewed again after.
func conflictBeforeChecks(ctx context.Context, opts SubmitReviewOptions, mergeState string) *SubmitReviewResult {
	label, next, what := "merge-conflict", NextResolveConflict, "與 base 衝突，AWK 會先解衝突"
	if mergeState == "BEHIND" {
		label, next, what = "needs-rebase", NextResolveRebase, "落後 base，AWK 會先把它接到 base 上"
	}
	fmt.Fprintf(os.Stderr, "[REVIEW] CI status unknown and mergeStateStatus=%s: PR #%d is resolved before it is reviewed again\n", mergeState, opts.PRNumber)
	message := fmt.Sprintf(`## AWK Review: CI 沒有跑

PR: #%d
mergeStateStatus: `+"`%s`"+`

這個 PR %s，再重新審查。GitHub 不會在不能合併的 PR 上跑 CI，所以現在重審只會再得到「CI 狀態不明」。`, opts.PRNumber, mergeState, what)
	if err := opts.publisher().Labels(ctx, opts.IssueNumber, []string{label}, []string{"pr-ready"}); err != nil {
		fmt.Fprintf(os.Stderr, "[REVIEW] warning: failed to edit issue labels: %v\n", err)
	}
	if err := opts.publisher().CommentIssue(ctx, opts.IssueNumber, message); err != nil {
		fmt.Fprintf(os.Stderr, "[REVIEW] warning: failed to post issue comment: %v\n", err)
	}
	return &SubmitReviewResult{Result: "conflicting", Reason: "its checks did not run: mergeStateStatus " + mergeState, Next: next}
}

func handleMergeFailure(ctx context.Context, opts SubmitReviewOptions, sessionID string, mergeErr error) (*SubmitReviewResult, error) {
	// Get merge state status
	mergeState := opts.publisher().MergeState(ctx, opts.PRNumber)

	// Log the original merge error for debugging
	fmt.Fprintf(os.Stderr, "[REVIEW] merge failed: err=%v, mergeStateStatus=%s, PR=#%d\n", mergeErr, mergeState, opts.PRNumber)

	var label, result, message, next string

	switch mergeState {
	case "DIRTY":
		label = "merge-conflict"
		result = "merge_failed"
		next = NextResolveConflict
		message = fmt.Sprintf(`## AWK Review: Merge Conflict

PR: #%d
mergeStateStatus: `+"`DIRTY`"+`

PR 有 merge conflict。Worker 將自動解決衝突後重新提交。`, opts.PRNumber)

	case "BEHIND":
		label = "needs-rebase"
		result = "merge_failed"
		next = NextResolveRebase
		message = fmt.Sprintf(`## AWK Review: Branch Behind

PR: #%d
mergeStateStatus: `+"`BEHIND`"+`

PR 分支落後 base branch。Worker 將自動 rebase 後重新提交。`, opts.PRNumber)

	default: // BLOCKED or other
		label = "needs-human-review"
		result = "merge_failed"
		next = NextNeedsYou
		message = fmt.Sprintf(`## AWK Review: 合併失敗（需要人工介入）

PR: #%d
mergeStateStatus: `+"`%s`"+`
mergeError: `+"`%v`"+`

PR 被保護規則擋住或有其他問題，需要人工處理。`, opts.PRNumber, mergeState, mergeErr)
	}

	if err := opts.publisher().Labels(ctx, opts.IssueNumber, []string{label}, []string{"pr-ready"}); err != nil {
		fmt.Fprintf(os.Stderr, "[REVIEW] warning: failed to edit issue labels: %v\n", err)
	}
	if err := opts.publisher().CommentIssue(ctx, opts.IssueNumber, message); err != nil {
		fmt.Fprintf(os.Stderr, "[REVIEW] warning: failed to post issue comment: %v\n", err)
	}

	reason := mergeState
	if mergeErr != nil {
		reason = fmt.Sprintf("%s: %v", mergeState, mergeErr)
	}
	res := &SubmitReviewResult{Result: result, Reason: reason, Next: next}
	if next == NextNeedsYou {
		res.NeedsYou = NeedsYouMergeBlocked
	}
	return res, nil
}

// fetchIssueBody fetches the issue body from GitHub
func fetchIssueBody(ctx context.Context, issueNumber int, timeout time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	output, err := ghutil.RunWithRetry(ctx, ghutil.DefaultRetryConfig(), "gh", "issue", "view", strconv.Itoa(issueNumber), "--json", "body", "--jq", ".body")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(output)), nil
}

// GitHub helper functions - all functions now return errors for proper handling

func postPRComment(ctx context.Context, prNumber int, body string, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	_, err := ghutil.RunWithRetry(ctx, ghutil.DefaultRetryConfig(), "gh", "pr", "comment", strconv.Itoa(prNumber), "--body", body)
	return err
}

func postIssueComment(ctx context.Context, issueNumber int, body string, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	_, err := ghutil.RunWithRetry(ctx, ghutil.DefaultRetryConfig(), "gh", "issue", "comment", strconv.Itoa(issueNumber), "--body", body)
	return err
}

func approvePR(ctx context.Context, prNumber, score int, timeout time.Duration) error {
	return reviewPR(ctx, ghutil.RunWithRetry, prNumber, "--approve", fmt.Sprintf("AWK Review: APPROVED (score: %d/10)", score), timeout)
}

func requestChangesPR(ctx context.Context, prNumber, score int, timeout time.Duration) error {
	return reviewPR(ctx, ghutil.RunWithRetry, prNumber, "--request-changes", fmt.Sprintf("AWK Review: CHANGES REQUESTED (score: %d/10)", score), timeout)
}

// ghRunner runs a gh command as ghutil.RunWithRetry does: what it printed
// comes back with its error.
type ghRunner func(ctx context.Context, cfg ghutil.RetryConfig, name string, args ...string) ([]byte, error)

// reviewPR submits the review's verdict on a pull request. GitHub takes
// neither an approval nor a request for changes from a pull request's own
// author, and the Worker and the review often work as one account: the
// verdict is then left as a review comment that says the same. The merge
// that follows an approval says whether the branch wants one from someone
// else (handleMergeFailure).
func reviewPR(ctx context.Context, run ghRunner, prNumber int, verdict, body string, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	pr := strconv.Itoa(prNumber)
	out, err := run(ctx, ghutil.DefaultRetryConfig(), "gh", "pr", "review", pr, verdict, "--body", body)
	if err != nil && ownPullRequest(out) {
		fmt.Fprintf(os.Stderr, "[REVIEW] GitHub takes no %s from the author of PR #%d: the review is left as a comment\n", strings.TrimPrefix(verdict, "--"), prNumber)
		_, err = run(ctx, ghutil.DefaultRetryConfig(), "gh", "pr", "review", pr, "--comment", "--body", body)
	}
	return err
}

// ownPullRequest reports whether GitHub refused a review because its
// account wrote the pull request.
func ownPullRequest(output []byte) bool {
	return strings.Contains(strings.ToLower(string(output)), "your own pull request")
}

func mergePR(ctx context.Context, prNumber int, timeout time.Duration, mergeStrategy ...string) error {
	strategy := ""
	if len(mergeStrategy) > 0 {
		strategy = mergeStrategy[0]
	}
	return mergePRAt(ctx, prNumber, timeout, strategy, "")
}

// runGHMerge runs the gh command of a merge; replaced in tests.
var runGHMerge = ghutil.RunWithRetry

// mergePRAt merges a pull request in the project's way; with a head, only
// while that commit is the pull request's head (--match-head-commit).
func mergePRAt(ctx context.Context, prNumber int, timeout time.Duration, strategy, head string) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var strategyFlag string
	switch strategy {
	case "merge":
		strategyFlag = "--merge"
	case "rebase":
		strategyFlag = "--rebase"
	default:
		strategyFlag = "--squash"
	}

	// gh deletes the pull request's local branch too: a git command of its
	// own, in this repository, which is held to its lock (internal/gitlock).
	args := []string{"pr", "merge", strconv.Itoa(prNumber), strategyFlag, "--delete-branch"}
	if head != "" {
		args = append(args, "--match-head-commit", head)
	}
	err := gitlock.Hold(ctx, ".", func() error {
		_, err := runGHMerge(ctx, ghutil.DefaultRetryConfig(), "gh", args...)
		return err
	})
	if err != nil {
		// Write PR merge failure event
		trace.WriteEvent(trace.ComponentGitHub, trace.TypePRMergeFail, trace.LevelError,
			trace.WithPR(prNumber),
			trace.WithError(err))
		return err
	}

	// Write PR merge success event
	trace.WriteEvent(trace.ComponentGitHub, trace.TypePRMerge, trace.LevelInfo,
		trace.WithPR(prNumber))
	return nil
}

func closeIssue(ctx context.Context, issueNumber int, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	_, err := ghutil.RunWithRetry(ctx, ghutil.DefaultRetryConfig(), "gh", "issue", "close", strconv.Itoa(issueNumber))
	return err
}

func editIssueLabels(ctx context.Context, issueNumber int, addLabels, removeLabels []string, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	args := []string{"issue", "edit", strconv.Itoa(issueNumber)}
	for _, l := range addLabels {
		args = append(args, "--add-label", l)
	}
	for _, l := range removeLabels {
		args = append(args, "--remove-label", l)
	}

	_, err := ghutil.RunWithRetry(ctx, ghutil.DefaultRetryConfig(), "gh", args...)
	return err
}

func getMergeStateStatus(ctx context.Context, prNumber int, timeout time.Duration) string {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	output, err := ghutil.RunWithRetry(ctx, ghutil.DefaultRetryConfig(), "gh", "pr", "view", strconv.Itoa(prNumber),
		"--json", "mergeStateStatus", "--jq", ".mergeStateStatus")
	if err != nil {
		return "unknown"
	}
	return strings.TrimSpace(string(output))
}

func cleanupWorktree(stateRoot string, issueNumber int) error {
	wtDir := filepath.Join(stateRoot, ".worktrees", fmt.Sprintf("issue-%d", issueNumber))
	if info, err := os.Stat(wtDir); err == nil && info.IsDir() {
		if err := gitlock.Run(context.Background(), stateRoot, 0, "worktree", "remove", wtDir, "--force"); err != nil {
			return fmt.Errorf("failed to remove worktree %s: %w", wtDir, err)
		}
	}
	return nil
}

// runJiT generates and runs the JiT tests. Replaced in tests.
var runJiT = jittest.Run

// runJiTTestIfEnabled runs JiT tests if enabled in config.
// Returns nil if disabled or config cannot be loaded (graceful skip).
func runJiTTestIfEnabled(ctx context.Context, opts SubmitReviewOptions) *jittest.Result {
	cfg, err := analyzer.LoadConfig(config.Path(opts.StateRoot))
	if err != nil {
		return nil
	}
	jitCfg := cfg.Review.JiTTest
	if !jitCfg.IsEnabled() {
		return nil
	}
	fmt.Printf("[REVIEW] Running JiT tests...\n")

	// What the pull request changes is what it adds to the branch it goes to.
	baseBranch := jittest.DiffBase(ctx, opts.WorktreePath, cfg.BaseBranch())

	input := jittest.Input{
		PRNumber:    opts.PRNumber,
		IssueNumber: opts.IssueNumber,
		WorkDir:     opts.WorktreePath,
		BaseBranch:  baseBranch,
		HeadBranch:  "HEAD",
		Language:    opts.Language,
		TestCommand: opts.TestCommand,
	}

	jitCtx, cancel := context.WithTimeout(ctx, time.Duration(jitCfg.TimeoutSeconds)*time.Second)
	defer cancel()

	result, err := runJiT(jitCtx, input, jitCfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[REVIEW] JiT test skipped: %v\n", err)
		return nil
	}

	return result
}

// jitFailurePolicy loads the JiTTest failure policy from config.
func jitFailurePolicy(stateRoot string) string {
	cfg, err := analyzer.LoadConfig(config.Path(stateRoot))
	if err != nil {
		return "warn"
	}
	return cfg.Review.JiTTest.FailurePolicy
}

// severityCheckEnabled reports whether the severity/verdict consistency gate
// is enabled (review.severity_consistency, default: true).
func severityCheckEnabled(stateRoot string) bool {
	cfg, err := analyzer.LoadConfig(config.Path(stateRoot))
	if err != nil {
		return true
	}
	return cfg.Review.SeverityCheckEnabled()
}

// sendBackForWrittenTests sends a change back to the implementer for the
// tests the engine's tester wrote of it that failed and count (the block
// policy; design.md §5.8, 3.3f): as a review that asks for changes does,
// with each failing test as it was written and what the run said of it, so
// that the implementer can make the failure happen again. The tests are
// not in the branch.
func sendBackForWrittenTests(ctx context.Context, opts SubmitReviewOptions, result *jittest.Result) (*SubmitReviewResult, error) {
	if err := opts.publisher().RequestChanges(ctx, opts.PRNumber, opts.Score); err != nil {
		return nil, fmt.Errorf("failed to request changes on PR #%d: %w", opts.PRNumber, err)
	}
	if err := opts.publisher().Labels(ctx, opts.IssueNumber, []string{"ai-task"}, []string{"pr-ready"}); err != nil {
		fmt.Fprintf(os.Stderr, "[REVIEW] warning: failed to edit issue labels: %v\n", err)
	}
	reason := fmt.Sprintf("%d of the %d test files written from the change failed", result.Failed, result.Generated)
	if result.Unplaced > 0 {
		reason += fmt.Sprintf(", and %d test(s) failed with them in the worktree that are in no file the engine can tell", result.Unplaced)
	}
	comment := fmt.Sprintf("## AWK Review 不通過：另寫的測試失敗\n\n%s (review.jittest.failure_policy: block).\n\n%s\n---\n**Worker 請根據以上失敗的測試修改後重新提交。**\nPR: #%d",
		reason, result.FormatFailures(), opts.PRNumber)
	if err := opts.publisher().CommentIssue(ctx, opts.IssueNumber, comment); err != nil {
		fmt.Fprintf(os.Stderr, "[REVIEW] warning: failed to post issue comment: %v\n", err)
	}
	closeLearningLoop(ctx, opts, learningOutcome{
		Outcome:    lessons.OutcomeChangesRequested,
		Categories: []string{"jittest"},
		Findings:   result.FormatFeedback(),
	})
	return &SubmitReviewResult{Result: "changes_requested", Reason: reason, Next: NextRework}, nil
}

// handleJiTTestBlock handles JiT test failure in block mode.
func handleJiTTestBlock(ctx context.Context, opts SubmitReviewOptions, sessionID string, result *jittest.Result) (*SubmitReviewResult, error) {
	// Record feedback for re-dispatch
	closeLearningLoop(ctx, opts, learningOutcome{
		Outcome:    lessons.OutcomeChangesRequested,
		Categories: []string{"jittest"},
		Findings:   result.FormatFeedback(),
	})

	// Post comment on issue
	comment := fmt.Sprintf("## AWK Review blocked (JiT Test)\n\nJiT tests failed with block policy.\n\nPR: #%d\n\n%s\n\nMarked review-failed. Worker will be re-dispatched.",
		opts.PRNumber, result.FormatComment())
	if err := opts.publisher().CommentIssue(ctx, opts.IssueNumber, comment); err != nil {
		fmt.Fprintf(os.Stderr, "[REVIEW] warning: failed to post issue comment: %v\n", err)
	}

	// Label issue as review-failed
	cfg, _ := analyzer.LoadConfig(config.Path(opts.StateRoot))
	reviewFailedLabel := "review-failed"
	if cfg != nil && cfg.GitHub.Labels.ReviewFailed != "" {
		reviewFailedLabel = cfg.GitHub.Labels.ReviewFailed
	}
	_ = opts.publisher().Labels(ctx, opts.IssueNumber, []string{reviewFailedLabel}, nil)

	return &SubmitReviewResult{
		Result: "review_blocked",
		Reason: fmt.Sprintf("JiT test failed: %d/%d tests failed", result.Failed, result.Generated),
		Next:   NextReviewRetry,
	}, nil
}

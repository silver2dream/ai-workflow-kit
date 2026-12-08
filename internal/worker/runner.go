package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/ghutil"
	"github.com/silver2dream/ai-workflow-kit/internal/guard"
	"github.com/silver2dream/ai-workflow-kit/internal/layout"
	repocfg "github.com/silver2dream/ai-workflow-kit/internal/repo"
	"github.com/silver2dream/ai-workflow-kit/internal/reviewer"
	"github.com/silver2dream/ai-workflow-kit/internal/ticket"
	"github.com/silver2dream/ai-workflow-kit/internal/util"
)

// The configuration is read by package config, for everyone. These are the
// names the Worker has for it.
type (
	workflowConfig     = config.Config
	workflowWorker     = config.Worker
	workflowClaudeCode = config.ClaudeCode
	workflowRepo       = config.Repo
	workflowRepoVerify = config.Verify
	workflowGit        = config.Git
	workflowEscalation = config.Escalation
	workflowTimeouts   = config.Timeouts
	workflowLessons    = config.Lessons
)

func loadWorkflowConfig(path string) (*workflowConfig, error) {
	return config.LoadFile(path)
}

// resolveRepoConfig returns the type and the path of the repo a ticket names.
// A repo the configuration does not know, or says nothing more about, is a
// directory at the root.
func resolveRepoConfig(cfg *workflowConfig, repoName string) (string, string) {
	repoType, repoPath := "directory", "./"
	if cfg == nil {
		return repoType, repoPath
	}
	if repo := cfg.FindRepo(repoName); repo != nil {
		if repo.Type != "" {
			repoType = repo.Type
		}
		if repo.Path != "" {
			repoPath = repo.Path
		}
	}
	return repoType, repoPath
}

// getConfigVerifyCommands returns the build and test commands the
// configuration gives the repo a ticket names.
func getConfigVerifyCommands(cfg *workflowConfig, repoName string) []string {
	if cfg == nil {
		return nil
	}
	return cfg.GetVerifyCommands(repoName)
}

// getSetupCommand returns the setup command for a repo.
// Explicit verify.setup takes priority; otherwise auto-detect from language/package_manager.
func getSetupCommand(cfg *workflowConfig, repoName string) string {
	if cfg == nil {
		return ""
	}
	repo := cfg.FindRepo(repoName)
	if repo == nil {
		return ""
	}
	if repo.Verify.Setup != "" {
		return repo.Verify.Setup
	}
	return inferSetupCommand(repo.Language, repo.PackageManager)
}

// inferSetupCommand returns a dependency install command based on language and package manager.
func inferSetupCommand(language, packageManager string) string {
	switch repocfg.ToolchainOf(language) {
	case repocfg.ToolchainNode:
		switch strings.ToLower(packageManager) {
		case "yarn":
			return "yarn install --frozen-lockfile 2>/dev/null || yarn install"
		case "pnpm":
			return "pnpm install --frozen-lockfile 2>/dev/null || pnpm install"
		default:
			return "npm ci 2>/dev/null || npm install"
		}
	case repocfg.ToolchainPython:
		return "pip install -r requirements.txt 2>/dev/null || true"
	case repocfg.ToolchainDotnet:
		return "dotnet restore"
	default:
		// Go fetches its modules as it builds; any other language says what
		// it needs in verify.setup.
		return ""
	}
}

// prTitle is what the commit and the pull request of a ticket are titled:
// the issue's title, which the dispatch read from GitHub. A Worker run by hand
// without it takes the ticket's own title heading, and without one
// `issue-<n>`. The body of a ticket written to ticket.md has no title heading:
// it starts with "## Summary", which titled every pull request
// "[chore] summary" while the title was taken from the body.
func prTitle(issueTitle, ticket string, issueID int) string {
	if title := strings.TrimSpace(issueTitle); title != "" {
		return title
	}
	if title := extractTitleLine(ticket); title != "" {
		return title
	}
	return fmt.Sprintf("issue-%d", issueID)
}

// extractTitleLine returns the first title heading of a text, a line
// "# …". A section heading ("## Summary") titles a part of the text, not the
// text.
func extractTitleLine(content string) string {
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimRight(line, "\r")
		if !strings.HasPrefix(line, "# ") && !strings.HasPrefix(line, "#\t") {
			continue
		}
		if title := strings.TrimSpace(line[1:]); title != "" {
			return title
		}
	}
	return ""
}

// workerPromptInputs is everything the Worker prompt is assembled from.
// writePromptFile gathers it (GitHub, design docs, knowledge graph, lessons);
// buildWorkerPrompt only lays it out, so the prompt text can be tested without
// touching the network or the state directory.
type workerPromptInputs struct {
	WorkDirInstruction string
	Ticket             string
	IssueID            int
	GraphSection       string // ticket-relevant slice of the knowledge graph
	ReviewComments     string // earlier AWK Review feedback on the issue
	PRReviewComments   string // file-level comments from the previous review
	LessonsSection     string // distilled lessons relevant to the ticket
	TopCategorySection string // most common rejection categories
	// Paths are the ticket's paths: the change is held to them.
	Paths []string
	// OwnerNotes are what the owner said of the ticket (internal/lanenote).
	OwnerNotes string
	// ScopeFailure is why the last attempt's change was refused for its
	// scope; "" when it was not.
	ScopeFailure string
}

// promptPieces are the pieces of context of a Worker's prompt, each with
// where it came from and how far it is trusted. Every account of the
// workflow is the owner's, so the review comments, which the reviewer agent
// posts, are agent text whoever's name is on them.
func promptPieces(in workerPromptInputs) []guard.Piece {
	var pieces []guard.Piece
	if in.GraphSection != "" {
		pieces = append(pieces, guard.Piece{Source: "codebase map", Trust: guard.Repo, Text: in.GraphSection})
	}
	pieces = append(pieces, guard.Piece{Source: fmt.Sprintf("issue #%d", in.IssueID), Trust: guard.Owner, Text: in.Ticket})
	if in.OwnerNotes != "" {
		pieces = append(pieces, guard.Piece{Source: fmt.Sprintf("the owner's notes on issue #%d", in.IssueID), Trust: guard.Owner, Text: in.OwnerNotes})
	}
	if in.ScopeFailure != "" {
		pieces = append(pieces, guard.Piece{Source: "the scope check of the last attempt", Trust: guard.Agent, Text: in.ScopeFailure})
	}
	if in.ReviewComments != "" {
		pieces = append(pieces, guard.Piece{Source: fmt.Sprintf("review comments on issue #%d", in.IssueID), Trust: guard.Agent, Text: in.ReviewComments})
	}
	if in.PRReviewComments != "" {
		pieces = append(pieces, guard.Piece{Source: "file-level review comments", Trust: guard.Agent, Text: in.PRReviewComments})
	}
	if in.LessonsSection != "" {
		pieces = append(pieces, guard.Piece{Source: "lessons", Trust: guard.Agent, Text: in.LessonsSection})
	}
	if in.TopCategorySection != "" {
		pieces = append(pieces, guard.Piece{Source: "review statistics", Trust: guard.System, Text: in.TopCategorySection})
	}
	return pieces
}

// buildWorkerPrompt lays out the Worker prompt from already gathered inputs.
func buildWorkerPrompt(in workerPromptInputs) string {
	prompt, _ := preparePrompt(in)
	return prompt
}

// preparePrompt runs the input checks over the pieces of a Worker's prompt
// and lays the prompt out: AWK's own instructions as they are, and what an
// agent or a stranger wrote fenced as data.
func preparePrompt(in workerPromptInputs) (string, *guard.Prepared) {
	prepared := guard.Prepare(promptPieces(in))
	piece := func(source string) (guard.Piece, bool) {
		for _, p := range prepared.Pieces {
			if p.Source == source {
				return p, true
			}
		}
		return guard.Piece{}, false
	}
	builder := strings.Builder{}
	builder.WriteString("You are an automated coding agent running inside a git worktree.\n\n")
	builder.WriteString("Repo rules:\n")
	builder.WriteString("- Read and follow AGENTS.md.\n")
	builder.WriteString("- Keep changes minimal and strictly within ticket scope.\n")
	if in.WorkDirInstruction != "" {
		builder.WriteString(in.WorkDirInstruction)
		builder.WriteString("\n")
	}
	builder.WriteString("IMPORTANT: Do NOT run any git commands (commit, push, etc.) or create PRs.\n")
	builder.WriteString("The runner script will handle git operations after you complete the code changes.\n")
	builder.WriteString("Your job is ONLY to:\n")
	builder.WriteString("1. Write/modify code files\n")
	builder.WriteString("2. Run verification commands\n")
	builder.WriteString("3. Report the results\n\n")
	builder.WriteString("============================================================\n")
	builder.WriteString("FORBIDDEN OPERATIONS\n")
	builder.WriteString("============================================================\n")
	builder.WriteString("You MUST NOT:\n")
	builder.WriteString("- Read, write, or access any files in .ai/state/principal/\n")
	builder.WriteString("- Read, write, or access session.json or any session log files\n")
	builder.WriteString("- Access or modify Principal session data\n")
	builder.WriteString("- Forge or manipulate session IDs\n")
	builder.WriteString("- Access audit logs or review data\n")
	builder.WriteString("- Modify the workflow's own files (" + protectedPathList() + ") unless the ticket's `" + ticket.Info + "` block sets `allow_script_changes: true`\n\n")
	builder.WriteString("These paths are reserved for the Principal agent and are protected.\n")
	builder.WriteString("Attempting to access them will result in task failure.\n")
	builder.WriteString("============================================================\n\n")
	builder.WriteString(guard.DataRules)
	builder.WriteString("\n\n")

	if p, ok := piece("codebase map"); ok {
		builder.WriteString("============================================================\n")
		builder.WriteString("CODEBASE MAP\n")
		builder.WriteString("============================================================\n")
		builder.WriteString(guard.Render(p))
		builder.WriteString("============================================================\n\n")
	}

	if p, ok := piece(fmt.Sprintf("issue #%d", in.IssueID)); ok {
		p.Title = "Ticket"
		builder.WriteString(guard.Render(p))
	}

	if len(in.Paths) > 0 {
		builder.WriteString("\n============================================================\n")
		builder.WriteString("WHAT YOU MAY CHANGE\n")
		builder.WriteString("============================================================\n")
		builder.WriteString("Change only files these paths of the ticket match (globs from the project's root; ** is any number of folders). A change that touches any other file is refused, and the work is done again:\n")
		for _, p := range in.Paths {
			builder.WriteString("- " + p + "\n")
		}
	}

	if p, ok := piece(fmt.Sprintf("the owner's notes on issue #%d", in.IssueID)); ok {
		builder.WriteString("\n============================================================\n")
		builder.WriteString("THE OWNER'S NOTES ON THIS TICKET: they come from the ticket's owner; follow them.\n")
		builder.WriteString("============================================================\n")
		p.Title = "The owner's notes"
		builder.WriteString(guard.Render(p))
	}

	if p, ok := piece("the scope check of the last attempt"); ok {
		builder.WriteString("\n============================================================\n")
		builder.WriteString("YOUR LAST ATTEMPT WAS REFUSED: its change touched files outside the ticket's paths. What the check said is in the data block below.\n")
		builder.WriteString("============================================================\n")
		builder.WriteString(guard.Render(p))
		builder.WriteString("============================================================\n")
	}

	if p, ok := piece(fmt.Sprintf("review comments on issue #%d", in.IssueID)); ok {
		builder.WriteString("\n============================================================\n")
		builder.WriteString("PREVIOUS REVIEW FEEDBACK (IMPORTANT - Address these issues!)\n")
		builder.WriteString("The findings of the previous review are in the data block below: fix them in the code.\n")
		builder.WriteString("============================================================\n")
		builder.WriteString(guard.Render(p))
		builder.WriteString("============================================================\n")
	}

	if p, ok := piece("file-level review comments"); ok {
		builder.WriteString("\n============================================================\n")
		builder.WriteString("FILE-LEVEL REVIEW COMMENTS (from previous review):\n")
		builder.WriteString("============================================================\n")
		builder.WriteString(guard.Render(p))
		builder.WriteString("============================================================\n")
	}

	if p, ok := piece("lessons"); ok {
		builder.WriteString("\n============================================================\n")
		builder.WriteString("LESSONS FROM EARLIER REVIEWS: apply the ones that fit this ticket.\n")
		builder.WriteString("============================================================\n")
		builder.WriteString(guard.Render(p))
		builder.WriteString("============================================================\n")
	}
	if p, ok := piece("review statistics"); ok {
		builder.WriteString("\n============================================================\n")
		builder.WriteString(guard.Render(p))
		builder.WriteString("============================================================\n")
	}

	builder.WriteString("\nBEFORE making code changes, create an implementation plan file at:\n")
	builder.WriteString(fmt.Sprintf(layout.RunsDir+"/issue-%d/plan.md\n\n", in.IssueID))
	builder.WriteString("The plan file MUST contain:\n")
	builder.WriteString("- ## Summary — brief description of the approach (1-3 sentences)\n")
	builder.WriteString("- ## Files to modify — list of files and what changes\n")
	builder.WriteString("- ## Key decisions — important implementation decisions and rationale\n")
	builder.WriteString("Keep the plan concise. This will be included in the PR description for reviewers.\n")

	builder.WriteString("\nAfter making changes:\n")
	builder.WriteString("- Run the verification commands (the ticket's, or the defaults in AGENTS.md).\n")
	builder.WriteString("- Do NOT commit or push - the runner will handle that.\n")

	return builder.String(), prepared
}

func buildWorkDirInstruction(repoType, repoPath, workDir, repoName string) string {
	// Use IsRootPath for consistent root path detection
	if util.IsRootPath(repoPath) {
		repoPath = repoName
	} else {
		repoPath = util.NormalizePath(repoPath)
	}

	// Validate repoPath to prevent path traversal attacks
	// - Must not contain ".." components
	// - Must not be an absolute path
	// - Must not contain suspicious characters
	if !isValidRepoPath(repoPath) {
		// Fallback to safe default
		repoPath = repoName
	}

	switch repoType {
	case "directory":
		return fmt.Sprintf("IMPORTANT: You are working in a MONOREPO (directory type).\n- Working directory: %s\n- All file paths should be relative to the worktree root\n- Example: %s/internal/foo.go (not internal/foo.go)\n", workDir, repoPath)
	case "submodule":
		return fmt.Sprintf("IMPORTANT: You are working in a SUBMODULE within a monorepo.\n- Submodule path: %s\n- Working directory: %s\n- WARNING: Do NOT modify files outside the submodule directory!\n- All changes must be within: %s/\n- Files outside this boundary will cause the commit to fail.\n", repoPath, workDir, repoPath)
	default:
		return ""
	}
}

// isValidRepoPath validates that a repo path is safe and does not attempt path traversal.
func isValidRepoPath(repoPath string) bool {
	if repoPath == "" {
		return false
	}

	// Check for absolute paths (Unix and Windows)
	// filepath.IsAbs is platform-dependent: on Windows "/x" and "\x" are
	// drive-relative (not absolute) yet still rooted, so reject any leading
	// separator explicitly to keep behavior identical across platforms.
	if filepath.IsAbs(repoPath) {
		return false
	}
	if repoPath[0] == '/' || repoPath[0] == '\\' {
		return false
	}
	if len(repoPath) >= 2 && repoPath[1] == ':' {
		return false // Windows drive letter like "C:"
	}

	// Check for path traversal attempts
	// Split by both / and \ to handle cross-platform paths
	parts := strings.FieldsFunc(repoPath, func(r rune) bool {
		return r == '/' || r == '\\'
	})

	for _, part := range parts {
		if part == ".." {
			return false
		}
	}

	// Check for suspicious patterns
	if strings.Contains(repoPath, "..") {
		return false
	}

	return true
}

func fetchReviewComments(issueID int, ghTimeout time.Duration) string {
	if _, err := exec.LookPath("gh"); err != nil {
		return ""
	}

	// ghTimeout should be set from workflow.yaml config (timeouts.gh_seconds)
	// or default to 60s in RunIssue. This is a safety fallback.
	if ghTimeout <= 0 {
		ghTimeout = 60 * time.Second
	}

	ctx, cancel := withOptionalTimeout(context.Background(), ghTimeout)
	defer cancel()

	output, err := ghutil.RunWithRetry(ctx, ghutil.DefaultRetryConfig(), "gh", "issue", "view", fmt.Sprintf("%d", issueID), "--json", "comments")
	if err != nil {
		return ""
	}

	var payload struct {
		Comments []issueComment `json:"comments"`
	}
	if err := json.Unmarshal(output, &payload); err != nil {
		return ""
	}

	result, ignored := selectReviewFeedback(payload.Comments)
	if ignored > 0 {
		fmt.Fprintf(os.Stderr, "[WORKER] ignored %d 'AWK Review' comment(s) on issue #%d from accounts without write access\n", ignored, issueID)
	}
	if len(result) > 4000 {
		result = result[len(result)-4000:]
	}
	return result
}

func fetchPRReviewComments(prNumber int, ghTimeout time.Duration) string {
	if prNumber <= 0 {
		return ""
	}
	if _, err := exec.LookPath("gh"); err != nil {
		return ""
	}

	if ghTimeout <= 0 {
		ghTimeout = 60 * time.Second
	}

	ctx, cancel := withOptionalTimeout(context.Background(), ghTimeout)
	defer cancel()

	output, err := ghutil.RunWithRetry(ctx, ghutil.DefaultRetryConfig(), "gh", "api",
		fmt.Sprintf("repos/{owner}/{repo}/pulls/%d/comments", prNumber),
	)
	if err != nil {
		return ""
	}

	var comments []prReviewComment
	if err := json.Unmarshal(output, &comments); err != nil {
		return ""
	}

	// The viewer's login is only needed to vouch for a comment whose author
	// association alone is not enough (an app token, for instance).
	viewer := ""
	for _, c := range comments {
		if !trustedAuthorAssociation(c.AuthorAssociation) {
			viewer = ghViewerLogin(ctx)
			break
		}
	}

	lines, ignored := trustedPRReviewLines(comments, viewer)
	if ignored > 0 {
		fmt.Fprintf(os.Stderr, "[WORKER] ignored %d review comment(s) on PR #%d from accounts without write access\n", ignored, prNumber)
	}
	return formatPRReviewComments(lines)
}

// formatPRReviewComments parses raw tab-delimited PR review comment lines
// and formats them into structured feedback. Each input line has the format:
// path\tline\tbody
func formatPRReviewComments(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}

	lines := strings.Split(raw, "\n")
	builder := strings.Builder{}
	totalLen := 0
	const maxTotal = 4000
	const maxBodyLen = 200

	for _, line := range lines {
		parts := strings.SplitN(line, "\t", 3)
		if len(parts) < 3 {
			continue
		}
		path := strings.TrimSpace(parts[0])
		lineNum := strings.TrimSpace(parts[1])
		body := strings.TrimSpace(parts[2])

		if path == "" || body == "" {
			continue
		}

		// Collapse newlines in body to spaces
		body = strings.Join(strings.Fields(body), " ")

		if len(body) > maxBodyLen {
			body = body[:maxBodyLen] + "..."
		}

		entry := fmt.Sprintf("- **%s:%s** → %s\n", path, lineNum, body)

		if totalLen+len(entry) > maxTotal {
			break
		}
		builder.WriteString(entry)
		totalLen += len(entry)
	}

	return builder.String()
}

func loadTopCategorySummary(stateRoot string) string {
	entries, err := reviewer.LoadFeedback(stateRoot)
	if err != nil || len(entries) == 0 {
		return ""
	}
	return reviewer.FormatTopCategoriesForPrompt(entries, 3)
}

func stageChanges(ctx context.Context, wtDir, repoName string, timeout time.Duration) error {
	if err := runGit(ctx, wtDir, timeout, "add", "-A"); err != nil {
		return err
	}
	if repoName == "root" {
		// What a run leaves behind is never part of a commit, whatever the
		// project's ignore file says. The project's configuration and roster
		// are staged like any other file: a change to them is then checked
		// like a change to any control file, where it used to be dropped
		// without a word.
		_ = runGit(ctx, wtDir, timeout, "reset", "-q", "--", layout.StateDir, ".worktrees")
	}
	return nil
}

// buildPRBody constructs the PR body with optional implementation plan.
func buildPRBody(issueID int, title, plan string) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("Closes #%d\n", issueID))

	if plan != "" {
		b.WriteString("\n## Implementation Plan\n\n")
		b.WriteString(plan)
		b.WriteString("\n")
	}

	b.WriteString("\n## Changes\n\n")
	b.WriteString(title)
	b.WriteString("\n")

	return b.String()
}

func createOrFindPR(ctx context.Context, branch, base, title string, issueID int, timeout time.Duration, retryCfg ghutil.RetryConfig, planContent string) (string, error) {
	if _, err := exec.LookPath("gh"); err != nil {
		return "", fmt.Errorf("gh CLI not found in PATH")
	}

	client := NewGitHubClient(timeout)
	client.Retry = retryCfg
	prInfo, err := client.GetPRByBranch(ctx, branch)
	if err != nil {
		return "", err
	}
	if prInfo != nil && prInfo.URL != "" {
		return prInfo.URL, nil
	}

	body := buildPRBody(issueID, title, planContent)
	prCtx, cancel := withOptionalTimeout(ctx, timeout)
	defer cancel()

	output, err := ghutil.RunWithRetry(prCtx, retryCfg, "gh", "pr", "create",
		"--base", base,
		"--head", branch,
		"--title", title,
		"--body", body,
	)
	if err != nil {
		return "", fmt.Errorf("gh pr create failed: %w", err)
	}

	re := regexp.MustCompile(`https://github\.com/[^\s]+/pull/\d+`)
	match := re.FindString(string(output))
	if match == "" {
		return "", fmt.Errorf("PR not created or URL not found")
	}
	return match, nil
}

func extractTicketValue(content, key string) string {
	key = regexp.QuoteMeta(key)
	patterns := []string{
		fmt.Sprintf(`(?im)^\s*[-*]\s*%s\s*:\s*([^\r\n]+)`, key),
		fmt.Sprintf(`(?im)\*\*%s\*\*\s*:\s*([^\r\n]+)`, key),
	}
	for _, pattern := range patterns {
		re := regexp.MustCompile(pattern)
		if matches := re.FindStringSubmatch(content); len(matches) > 1 {
			return strings.TrimSpace(matches[1])
		}
	}
	return ""
}

func parseBool(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "true", "yes", "1":
		return true
	default:
		return false
	}
}

// buildRetryConfig constructs a ghutil.RetryConfig from workflow.yaml timeout settings.
// Falls back to DefaultRetryConfig values when config fields are zero.
func buildRetryConfig(t workflowTimeouts) ghutil.RetryConfig {
	cfg := ghutil.DefaultRetryConfig()
	if t.GHRetryCount > 0 {
		cfg.MaxAttempts = t.GHRetryCount
	}
	if t.GHRetryBaseDelay > 0 {
		cfg.BaseDelay = time.Duration(t.GHRetryBaseDelay) * time.Second
	}
	return cfg
}

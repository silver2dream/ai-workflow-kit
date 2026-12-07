package worker

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/guard"
)

// What the engine's implementer takes of the Worker (design.md §5.8, 3.3c):
// where a ticket is written, what its prompt is made of besides its
// instructions, how its change is checked, and how the change goes to
// GitHub. The two write a ticket the same way; the Worker's own run does
// not change.

// Target is where a ticket is written.
type Target struct {
	// Repo is the ticket's repo, lowered; RepoType (root, directory,
	// submodule) and RepoPath say where it is in the worktree.
	Repo, RepoType, RepoPath string
	// Branch is the ticket's branch; Base the branch its pull request goes
	// into (the release branch, for a release ticket); Integration the
	// branch a new branch starts from.
	Branch, Base, Integration string
	// Verify are the commands the change is verified with: the ticket's
	// own, or the configuration's build and test of the repo.
	Verify []string
	// Setup installs the repo's dependencies before the ticket is written:
	// verify.setup, or what the repo's language takes; "" for none.
	Setup string
}

// TargetOf is where a ticket is written, as RunIssue finds it: a repo the
// configuration does not have, or a release ticket for another repo than
// the root, is an error.
func TargetOf(stateRoot string, issue int, ticketText string, meta *TicketMetadata) (Target, error) {
	if meta == nil {
		meta = &TicketMetadata{}
	}
	repoName := strings.ToLower(strings.TrimSpace(meta.Repo))
	if repoName == "" {
		repoName = "root"
	}
	cfg, err := loadWorkflowConfig(config.Path(stateRoot))
	if err != nil {
		var old *config.OldLayoutError
		if errors.As(err, &old) {
			return Target{}, err
		}
		cfg = config.Default()
	}
	if !cfg.HasTicketRepo(repoName) {
		return Target{}, fmt.Errorf("repo must be one of: %s (got %q)", strings.Join(cfg.TicketRepos(), ", "), repoName)
	}
	repoType, repoPath := resolveRepoConfig(cfg, repoName)
	if repoName == "root" {
		repoType, repoPath = "root", "./"
	}
	if meta.Release && repoName != "root" {
		return Target{}, fmt.Errorf("release tickets are allowed only for root repo")
	}
	t := Target{
		Repo: repoName, RepoType: repoType, RepoPath: repoPath,
		Branch: fmt.Sprintf("feat/ai-issue-%d", issue), Base: cfg.BaseBranch(), Integration: cfg.BaseBranch(),
	}
	if meta.Release {
		t.Base = cfg.Git.ReleaseBranch
		if t.Base == "" {
			t.Base = "main"
		}
	}
	t.Verify = GetVerificationCommandsForRepo(ticketText, repoName)
	if len(t.Verify) == 0 {
		t.Verify = getConfigVerifyCommands(cfg, repoName)
	}
	t.Setup = getSetupCommand(cfg, repoName)
	return t, nil
}

// Worktree makes the ticket's worktree, or finds it made, as the Worker
// does: its branch, from the integration branch, cleaned of what an earlier
// run left in it.
func (t Target) Worktree(ctx context.Context, stateRoot string, issue int, timeout time.Duration) (*WorktreeInfo, error) {
	return SetupWorktree(ctx, WorktreeOptions{
		StateRoot: stateRoot, IssueID: issue, Branch: t.Branch,
		RepoType: t.RepoType, RepoPath: t.RepoPath, IntegrationBranch: t.Integration, GitTimeout: timeout,
	})
}

// WorkDirInstruction is what the Worker tells its agent of where it works
// in a monorepo, workDir as the agent sees the folder; "" for the root.
func (t Target) WorkDirInstruction(workDir string) string {
	return buildWorkDirInstruction(t.RepoType, t.RepoPath, workDir, t.Repo)
}

// ImplementerInputs are what the Worker's prompt has besides its
// instructions, the ticket and the owner's notes.
type ImplementerInputs struct {
	// CodeMap is the ticket's part of the codebase map (worker.knowledge_graph).
	CodeMap string
	// ReviewComments are the reviews on the issue; PRReviewComments the
	// file-level comments on its pull request.
	ReviewComments, PRReviewComments string
	// Lessons are the lessons that apply to the ticket; Statistics the
	// review's most common findings (feedback).
	Lessons, Statistics string
}

// GatherImplementerInputs gathers them as the Worker does for its prompt.
func GatherImplementerInputs(stateRoot string, issue, pr int, ticketText string, ghTimeout time.Duration) ImplementerInputs {
	return GatherJudgedImplementerInputs(context.Background(), stateRoot, issue, pr, ticketText, ghTimeout, nil)
}

// GatherJudgedImplementerInputs gathers them with the project's classifier
// (check) judging each lesson before it is given (design.md §9.5, 4.6):
// Lessons are then of lessons judged one by one. A nil check is no
// classifier.
func GatherJudgedImplementerInputs(ctx context.Context, stateRoot string, issue, pr int, ticketText string, ghTimeout time.Duration, check guard.Check) ImplementerInputs {
	cfg, err := loadWorkflowConfig(config.Path(stateRoot))
	if err != nil {
		cfg = config.Default()
	}
	in := ImplementerInputs{
		CodeMap:          loadKnowledgeGraphContext(stateRoot, issue, ticketText, &cfg.Worker),
		ReviewComments:   fetchReviewComments(issue, ghTimeout),
		PRReviewComments: fetchPRReviewComments(pr, ghTimeout),
		Lessons:          loadJudgedLessonsSection(ctx, stateRoot, issue, ticketText, &cfg.Lessons, check),
	}
	if cfg.Feedback.IsEnabled() {
		in.Statistics = loadTopCategorySummary(stateRoot)
	}
	return in
}

// StageChanges stages everything the change has in a worktree, as the
// Worker does before it checks it: what a run leaves behind is never part
// of it.
func StageChanges(ctx context.Context, wtDir, repoName string, timeout time.Duration) error {
	return stageChanges(ctx, wtDir, repoName, timeout)
}

// HoldToScope holds a staged change to its ticket's paths, as the Worker
// does: a *ScopeError names the files outside them.
func HoldToScope(ctx context.Context, wtDir, repoType string, paths []string) error {
	return holdToScope(ctx, wtDir, repoType, paths)
}

// RecordDiffSignals records what a staged change's diff suggests of its
// risk, as the Worker does.
func RecordDiffSignals(ctx context.Context, wtDir, stateRoot string, issue int, log func(string, ...interface{})) {
	recordDiffSignals(ctx, wtDir, stateRoot, issue, log)
}

// PRTitle is the title of a ticket's commit and pull request: the issue's,
// or the ticket's first line, as the Worker has it.
func PRTitle(issueTitle, ticketText string, issue int) string {
	return prTitle(issueTitle, ticketText, issue)
}

// CreateOrFindPR finds the open pull request of a branch, or opens one into
// base, as the Worker does: what it writes to GitHub goes through the
// guard's outbound check. It says the pull request's address.
func CreateOrFindPR(ctx context.Context, stateRoot, branch, base, title string, issue int, timeout time.Duration) (string, error) {
	cfg, err := loadWorkflowConfig(config.Path(stateRoot))
	if err != nil {
		cfg = config.Default()
	}
	return createOrFindPR(ctx, branch, base, title, issue, timeout, buildRetryConfig(cfg.Timeouts), "")
}

package worker

import (
	"context"
	"strings"
	"time"
)

// openPROfBranch is the open pull request of a branch, nil when it has none;
// a variable for tests.
var openPROfBranch = func(ctx context.Context, branch string, timeout time.Duration) (*PRInfo, error) {
	return NewGitHubClient(timeout).GetPRByBranch(ctx, branch)
}

// openPRCarryingWork is the address of the branch's open pull request when
// the worktree's branch has commits its base has not: the ticket's change is
// in it. "" when the branch has none of its own, or no open pull request, or
// either cannot be told: then a Worker that changed nothing found nothing to
// change.
func openPRCarryingWork(ctx context.Context, wtDir, branch, base string, gitTimeout, ghTimeout time.Duration) string {
	if branch == "" || base == "" {
		return ""
	}
	gitCtx := ctx
	if gitTimeout > 0 {
		var cancel context.CancelFunc
		gitCtx, cancel = context.WithTimeout(ctx, gitTimeout)
		defer cancel()
	}
	ahead, err := gitOutput(gitCtx, wtDir, "rev-list", "--count", "origin/"+base+"..HEAD")
	if err != nil || strings.TrimSpace(ahead) == "0" || strings.TrimSpace(ahead) == "" {
		return ""
	}
	pr, err := openPROfBranch(ctx, branch, ghTimeout)
	if err != nil || pr == nil || pr.Number == 0 || pr.URL == "" {
		return ""
	}
	if pr.State != "" && !strings.EqualFold(pr.State, "OPEN") {
		return ""
	}
	return pr.URL
}

package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/ghutil"
	"github.com/silver2dream/ai-workflow-kit/internal/trace"
)

// GitHubClient provides GitHub operations via gh CLI
type GitHubClient struct {
	Timeout time.Duration
	Retry   ghutil.RetryConfig
}

// NewGitHubClient creates a new GitHub client
func NewGitHubClient(timeout time.Duration) *GitHubClient {
	if timeout == 0 {
		timeout = 30 * time.Second
	}
	return &GitHubClient{
		Timeout: timeout,
		Retry:   ghutil.DefaultRetryConfig(),
	}
}

// IssueInfo contains basic issue information
type IssueInfo struct {
	Number int      `json:"number"`
	Title  string   `json:"title"`
	Body   string   `json:"body"`
	Labels []string `json:"labels"`
	State  string   `json:"state"` // OPEN, CLOSED
}

// GetIssue fetches issue info from GitHub
func (c *GitHubClient) GetIssue(ctx context.Context, number int) (*IssueInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()

	output, err := ghutil.RunWithRetry(ctx, c.Retry, "gh", "issue", "view", fmt.Sprintf("%d", number), "--json", "number,title,body,labels,state")
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return nil, fmt.Errorf("timeout fetching issue %d", number)
		}
		return nil, fmt.Errorf("gh issue view failed: %s", strings.TrimSpace(string(output)))
	}

	var result struct {
		Number int    `json:"number"`
		Title  string `json:"title"`
		Body   string `json:"body"`
		Labels []struct {
			Name string `json:"name"`
		} `json:"labels"`
		State string `json:"state"`
	}

	if err := json.Unmarshal(output, &result); err != nil {
		return nil, fmt.Errorf("failed to parse issue JSON: %w", err)
	}

	labels := make([]string, len(result.Labels))
	for i, l := range result.Labels {
		labels[i] = l.Name
	}

	return &IssueInfo{
		Number: result.Number,
		Title:  result.Title,
		Body:   result.Body,
		Labels: labels,
		State:  result.State,
	}, nil
}

// EditIssueLabels modifies issue labels
func (c *GitHubClient) EditIssueLabels(ctx context.Context, number int, add, remove []string) error {
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()

	args := []string{"issue", "edit", fmt.Sprintf("%d", number)}

	for _, label := range add {
		args = append(args, "--add-label", label)
	}
	for _, label := range remove {
		args = append(args, "--remove-label", label)
	}

	if len(add) == 0 && len(remove) == 0 {
		return nil // Nothing to do
	}

	output, err := ghutil.RunWithRetry(ctx, c.Retry, "gh", args...)
	if err != nil {
		errMsg := ""
		if ctx.Err() == context.DeadlineExceeded {
			errMsg = fmt.Sprintf("timeout editing issue %d labels", number)
		} else {
			errMsg = fmt.Sprintf("gh issue edit failed: %s", strings.TrimSpace(string(output)))
		}
		// Write label update failure event
		trace.WriteEvent(trace.ComponentGitHub, trace.TypeLabelUpdate, trace.LevelError,
			trace.WithIssue(number),
			trace.WithData(map[string]any{"add": add, "remove": remove}),
			trace.WithErrorString(errMsg))
		return fmt.Errorf("%s", errMsg)
	}

	// Write label update success event
	trace.WriteEvent(trace.ComponentGitHub, trace.TypeLabelUpdate, trace.LevelInfo,
		trace.WithIssue(number),
		trace.WithData(map[string]any{"add": add, "remove": remove}))

	return nil
}

// AddLabel adds a single label to an issue
func (c *GitHubClient) AddLabel(ctx context.Context, number int, label string) error {
	return c.EditIssueLabels(ctx, number, []string{label}, nil)
}

// RemoveLabel removes a single label from an issue
func (c *GitHubClient) RemoveLabel(ctx context.Context, number int, label string) error {
	return c.EditIssueLabels(ctx, number, nil, []string{label})
}

// LabelSpec describes a repository label to ensure exists.
type LabelSpec struct {
	Name        string
	Color       string // 6-hex, no leading '#'; empty lets gh pick one
	Description string
}

// EnsureLabels creates each label, updating an existing one's color/description
// (`gh label create --force` is an upsert). It is best-effort and idempotent: a
// failure on one label is collected and reported but does not stop the others,
// so a permission error surfaces without aborting the workflow. Labels with an
// empty Name are skipped.
func (c *GitHubClient) EnsureLabels(ctx context.Context, repo string, specs []LabelSpec) error {
	var failed []string
	for _, s := range specs {
		if strings.TrimSpace(s.Name) == "" {
			continue
		}
		args := []string{"label", "create", s.Name, "--force"}
		if s.Color != "" {
			args = append(args, "--color", s.Color)
		}
		if s.Description != "" {
			args = append(args, "--description", s.Description)
		}
		if repo != "" {
			args = append(args, "--repo", repo)
		}

		lctx, cancel := context.WithTimeout(ctx, c.Timeout)
		out, err := ghutil.RunWithRetry(lctx, c.Retry, "gh", args...)
		cancel()
		if err != nil {
			failed = append(failed, fmt.Sprintf("%s (%s)", s.Name, strings.TrimSpace(string(out))))
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("could not ensure %d label(s): %s", len(failed), strings.Join(failed, "; "))
	}
	return nil
}

// PRInfo contains basic PR information
type PRInfo struct {
	Number int    `json:"number"`
	URL    string `json:"url"`
	State  string `json:"state"`
}

// GetPRByBranch finds a PR by branch name
func (c *GitHubClient) GetPRByBranch(ctx context.Context, branch string) (*PRInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()

	output, err := ghutil.RunWithRetry(ctx, c.Retry, "gh", "pr", "list", "--head", branch, "--json", "number,url,state", "--limit", "1")
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return nil, fmt.Errorf("timeout listing PRs for branch %s", branch)
		}
		return nil, fmt.Errorf("gh pr list failed: %s", strings.TrimSpace(string(output)))
	}

	var prs []PRInfo
	if err := json.Unmarshal(output, &prs); err != nil {
		return nil, fmt.Errorf("failed to parse PR JSON: %w", err)
	}

	if len(prs) == 0 {
		return nil, nil // No PR found
	}

	return &prs[0], nil
}

// CloseIssue closes an issue
func (c *GitHubClient) CloseIssue(ctx context.Context, number int) error {
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()

	output, err := ghutil.RunWithRetry(ctx, c.Retry, "gh", "issue", "close", strconv.Itoa(number))
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return fmt.Errorf("timeout closing issue %d", number)
		}
		return fmt.Errorf("gh issue close failed: %s", strings.TrimSpace(string(output)))
	}
	return nil
}

// HasLabel checks if an issue has a specific label
func (info *IssueInfo) HasLabel(label string) bool {
	for _, l := range info.Labels {
		if strings.EqualFold(l, label) {
			return true
		}
	}
	return false
}

// IsOpen checks if an issue is open
func (info *IssueInfo) IsOpen() bool {
	return strings.ToUpper(info.State) == "OPEN"
}

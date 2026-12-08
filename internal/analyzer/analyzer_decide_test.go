package analyzer

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/layout"
)

// MockGitHubClient is a mock implementation of GitHubClientInterface for testing
type MockGitHubClient struct {
	// Mock data for responses
	IssuesByLabel       map[string][]Issue
	IssuesByLabelError  map[string]error // Per-label errors for ListIssuesByLabel
	PendingIssues       []Issue
	PendingIssuesError  error // Specific error for ListPendingIssues
	OpenIssueCount      int
	PRMerged            map[int]bool
	PRMergedError       map[int]error
	PRMergeableStatus   map[int]string // PR number -> MERGEABLE/CONFLICTING/UNKNOWN
	PRMergeableError    map[int]error
	PRByBranch          map[string]int // branch name -> PR number
	ClosedIssues        []int
	AddedLabels         map[int][]string
	RemovedLabels       map[int][]string
	ListIssuesError     error
	CountError          error
	AddLabelError       error
	RemoveLabelError    error
	CloseIssueError     error
	ReopenedIssues      []int               // tracks ReopenIssue calls
	Comments            map[int][]string    // tracks CommentIssue calls
	MergedBranches      map[string]bool     // head branch -> has a merged PR
	IssueStatuses       map[int]IssueStatus // every issue GitHub knows; TaskStatuses lists the ones with the task label
	TaskStatuses        map[int]IssueStatus
	MergedBranchesError error
	HasMergedPRError    error
	IssueStatusesError  error
	IssueStatusError    error
	CommentError        error
	ReopenError         error
	MergedUnlisted      map[string]bool // merged, yet too old for the list of merged branches
	Calls               []string        // the status and merge lookups, in order
}

func NewMockGitHubClient() *MockGitHubClient {
	return &MockGitHubClient{
		IssuesByLabel:      make(map[string][]Issue),
		IssuesByLabelError: make(map[string]error),
		PRMerged:           make(map[int]bool),
		PRMergedError:      make(map[int]error),
		PRMergeableStatus:  make(map[int]string),
		PRMergeableError:   make(map[int]error),
		PRByBranch:         make(map[string]int),
		AddedLabels:        make(map[int][]string),
		RemovedLabels:      make(map[int][]string),
		Comments:           make(map[int][]string),
		MergedBranches:     make(map[string]bool),
		IssueStatuses:      make(map[int]IssueStatus),
		TaskStatuses:       make(map[int]IssueStatus),
	}
}

func (m *MockGitHubClient) ListIssuesByLabel(ctx context.Context, label string) ([]Issue, error) {
	// Check per-label errors first
	if err, ok := m.IssuesByLabelError[label]; ok && err != nil {
		return nil, err
	}
	if m.ListIssuesError != nil {
		return nil, m.ListIssuesError
	}
	return m.IssuesByLabel[label], nil
}

func (m *MockGitHubClient) ListPendingIssues(ctx context.Context, labels LabelsConfig) ([]Issue, error) {
	if m.PendingIssuesError != nil {
		return nil, m.PendingIssuesError
	}
	if m.ListIssuesError != nil {
		return nil, m.ListIssuesError
	}
	return m.PendingIssues, nil
}

func (m *MockGitHubClient) CountOpenIssues(ctx context.Context, taskLabel string) (int, error) {
	if m.CountError != nil {
		return 0, m.CountError
	}
	return m.OpenIssueCount, nil
}

func (m *MockGitHubClient) RemoveLabel(ctx context.Context, issueNumber int, label string) error {
	if m.RemoveLabelError != nil {
		return m.RemoveLabelError
	}
	m.RemovedLabels[issueNumber] = append(m.RemovedLabels[issueNumber], label)
	return nil
}

func (m *MockGitHubClient) AddLabel(ctx context.Context, issueNumber int, label string) error {
	if m.AddLabelError != nil {
		return m.AddLabelError
	}
	m.AddedLabels[issueNumber] = append(m.AddedLabels[issueNumber], label)
	return nil
}

func (m *MockGitHubClient) IsPRMerged(ctx context.Context, prNumber int) (bool, error) {
	if err, ok := m.PRMergedError[prNumber]; ok && err != nil {
		return false, err
	}
	return m.PRMerged[prNumber], nil
}

func (m *MockGitHubClient) PRMergeable(ctx context.Context, prNumber int) (string, error) {
	if err, ok := m.PRMergeableError[prNumber]; ok && err != nil {
		return "", err
	}
	if status, ok := m.PRMergeableStatus[prNumber]; ok {
		return status, nil
	}
	return "MERGEABLE", nil // default: a PR is mergeable unless a test says otherwise
}

func (m *MockGitHubClient) CloseIssue(ctx context.Context, issueNumber int) error {
	if m.CloseIssueError != nil {
		return m.CloseIssueError
	}
	m.ClosedIssues = append(m.ClosedIssues, issueNumber)
	return nil
}

func (m *MockGitHubClient) FindPRByBranch(ctx context.Context, branchName string) (int, error) {
	if num, ok := m.PRByBranch[branchName]; ok {
		return num, nil
	}
	return 0, nil
}

func (m *MockGitHubClient) ReopenIssue(ctx context.Context, issueNumber int) error {
	if m.ReopenError != nil {
		return m.ReopenError
	}
	m.ReopenedIssues = append(m.ReopenedIssues, issueNumber)
	return nil
}

func (m *MockGitHubClient) CommentIssue(ctx context.Context, issueNumber int, body string) error {
	if m.CommentError != nil {
		return m.CommentError
	}
	m.Comments[issueNumber] = append(m.Comments[issueNumber], body)
	return nil
}

func (m *MockGitHubClient) MergedIssueBranches(ctx context.Context) (map[string]bool, error) {
	m.Calls = append(m.Calls, "MergedIssueBranches")
	if m.MergedBranchesError != nil {
		return nil, m.MergedBranchesError
	}
	return m.MergedBranches, nil
}

func (m *MockGitHubClient) HasMergedPR(ctx context.Context, branchName string) (bool, error) {
	m.Calls = append(m.Calls, "HasMergedPR "+branchName)
	if m.HasMergedPRError != nil {
		return false, m.HasMergedPRError
	}
	return m.MergedBranches[branchName] || m.MergedUnlisted[branchName], nil
}

func (m *MockGitHubClient) TaskIssueStatuses(ctx context.Context, taskLabel string) (map[int]IssueStatus, error) {
	m.Calls = append(m.Calls, "TaskIssueStatuses")
	if m.IssueStatusesError != nil {
		return nil, m.IssueStatusesError
	}
	return m.TaskStatuses, nil
}

func (m *MockGitHubClient) IssueStatus(ctx context.Context, issueNumber int) (IssueStatus, error) {
	m.Calls = append(m.Calls, fmt.Sprintf("IssueStatus %d", issueNumber))
	if m.IssueStatusError != nil {
		return IssueStatus{}, m.IssueStatusError
	}
	status, ok := m.IssueStatuses[issueNumber]
	if !ok {
		return IssueStatus{}, ErrIssueNotFound
	}
	return status, nil
}

// Helper function to create test analyzer with mock client
func newTestAnalyzer(tmpDir string, config *Config, mockClient *MockGitHubClient) *Analyzer {
	a := New(tmpDir, config)
	a.GHClient = mockClient
	return a
}

// Helper function to create default test config
func defaultTestConfig() *Config {
	return &Config{
		GitHub: GitHubConfig{
			Labels: DefaultLabels(),
		},
	}
}

func TestPrecheck_ConfigNotFound(t *testing.T) {
	tmpDir := t.TempDir()
	mockClient := NewMockGitHubClient()

	// Create analyzer without config - it will try to load from file
	a := newTestAnalyzer(tmpDir, nil, mockClient)

	decision := a.Precheck()
	if decision == nil {
		t.Fatal("Precheck() found nothing")
	}

	if decision.NextAction != ActionNone {
		t.Errorf("NextAction = %q, want %q", decision.NextAction, ActionNone)
	}
	if decision.ExitReason != ReasonConfigNotFound {
		t.Errorf("ExitReason = %q, want %q", decision.ExitReason, ReasonConfigNotFound)
	}
}

// A configuration that is there and cannot be used stops the run under a
// reason of its own, and what is wrong with it is said: "not found" sends a
// person looking for a file that is in its place.
func TestPrecheck_ConfigNotValid(t *testing.T) {
	for name, content := range map[string]string{
		"a value of the wrong kind": "timeouts: {gh_seconds: soon}\n",
		"not YAML":                  "project: [unclosed\n",
	} {
		tmpDir := t.TempDir()
		path := layout.Config(tmpDir)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		a := newTestAnalyzer(tmpDir, nil, NewMockGitHubClient())

		captured, err := os.Create(filepath.Join(t.TempDir(), "stderr"))
		if err != nil {
			t.Fatal(err)
		}
		orig := os.Stderr
		os.Stderr = captured
		decision := a.Precheck()
		os.Stderr = orig
		if closeErr := captured.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
		said, _ := os.ReadFile(captured.Name())

		if decision == nil || decision.NextAction != ActionNone || decision.ExitReason != ReasonConfigInvalid {
			t.Errorf("%s: decision = %+v; want the run to stop with %s", name, decision, ReasonConfigInvalid)
		}
		if !strings.Contains(string(said), layout.ConfigFile+" is not valid: ") {
			t.Errorf("%s: what is wrong with the file is not said: %q", name, said)
		}
		// Nothing was decided from a file that could not be read: no loop was counted.
		if _, err := os.Stat(filepath.Join(tmpDir, ".ai", "state", "loop_count")); !os.IsNotExist(err) {
			t.Errorf("%s: the run went on to count a loop (err = %v)", name, err)
		}
	}
}

func TestPrecheck_MaxLoopReached(t *testing.T) {
	tmpDir := t.TempDir()
	mockClient := NewMockGitHubClient()
	config := defaultTestConfig()

	// Set loop count to max
	stateDir := filepath.Join(tmpDir, ".ai", "state")
	os.MkdirAll(stateDir, 0755)
	os.WriteFile(filepath.Join(stateDir, "loop_count"), []byte("1000"), 0644)

	a := newTestAnalyzer(tmpDir, config, mockClient)
	decision := a.Precheck()
	if decision == nil {
		t.Fatal("Precheck() found nothing")
	}

	if decision.NextAction != ActionNone {
		t.Errorf("NextAction = %q, want %q", decision.NextAction, ActionNone)
	}
	if decision.ExitReason != ReasonMaxLoopReached {
		t.Errorf("ExitReason = %q, want %q", decision.ExitReason, ReasonMaxLoopReached)
	}
}

func TestExtractPRNumberForIssue_PRNumberField(t *testing.T) {
	tmpDir := t.TempDir()
	mockClient := NewMockGitHubClient()
	config := defaultTestConfig()

	a := newTestAnalyzer(tmpDir, config, mockClient)

	// Create result file with pr_number integer field
	resultDir := layout.Results(tmpDir)
	os.MkdirAll(resultDir, 0755)
	resultData, _ := json.Marshal(map[string]any{"pr_number": 999})
	os.WriteFile(filepath.Join(resultDir, "issue-90.json"), resultData, 0644)

	prNumber := a.extractPRNumberForIssue(90, "no PR link")
	if prNumber != 999 {
		t.Errorf("PRNumber = %d, want 999", prNumber)
	}
}

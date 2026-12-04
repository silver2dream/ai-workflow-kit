package worker

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const targetConfig = `version: "1.0"
project:
  name: rally
  type: monorepo
repos:
  - name: backend
    path: services/backend
    type: directory
    language: go
    verify:
      setup: "go mod download"
      build: "go build ./..."
      test: "go test ./..."
  - name: frontend
    path: web
    type: directory
    language: node
    verify:
      build: "npm run build"
      test: "npm test"
git:
  integration_branch: develop
  release_branch: stable
`

func targetTicket(repo string, release bool, verification string) string {
	body := "## Summary\n\nA change.\n\n```yaml awk-ticket\nschema: 2\nrepo: " + repo + "\npaths: [a.go]\nrisk: low\n"
	if release {
		body += "release: true\n"
	}
	body += "```\n"
	if verification != "" {
		body += "\n## Verification\n\n" + verification + "\n"
	}
	return body
}

// Where a ticket is written is where the Worker writes it (RunIssue): the
// repo's folder, the ticket's branch from the integration branch, its pull
// request into the integration branch or, for a release ticket, the release
// branch, and the ticket's checks or the configuration's.
func TestTargetOf(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".ai"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".ai", "config.yaml"), []byte(targetConfig), 0o644); err != nil {
		t.Fatal(err)
	}
	target := func(t *testing.T, body string) Target {
		t.Helper()
		meta, err := ReadTicketMetadata(body)
		if err != nil {
			t.Fatal(err)
		}
		got, err := TargetOf(root, 41, body, meta)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	t.Run("a repo in a folder", func(t *testing.T) {
		got := target(t, targetTicket("Backend", false, ""))
		want := Target{Repo: "backend", RepoType: "directory", RepoPath: "services/backend",
			Branch: "feat/ai-issue-41", Base: "develop", Integration: "develop",
			Verify: []string{"go build ./...", "go test ./..."}, Setup: "go mod download"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got %+v\nwant %+v", got, want)
		}
	})
	// Its setup is the Worker's: what the language takes, when the
	// configuration names none.
	t.Run("the ticket's own checks", func(t *testing.T) {
		got := target(t, targetTicket("frontend", false, "- frontend: `npm run lint` and `npm test -- --run`"))
		if want := []string{"npm run lint", "npm test -- --run"}; !reflect.DeepEqual(got.Verify, want) {
			t.Errorf("verify %q, want %q", got.Verify, want)
		}
		if got.Setup != "npm ci 2>/dev/null || npm install" {
			t.Errorf("setup %q", got.Setup)
		}
	})
	// The configuration has no entry of the root: it is the whole
	// repository all the same, not a folder.
	t.Run("the root", func(t *testing.T) {
		got := target(t, targetTicket("root", false, ""))
		if got.Repo != "root" || got.RepoType != "root" || got.RepoPath != "./" || got.Base != "develop" {
			t.Errorf("got %+v", got)
		}
	})
	t.Run("a release ticket", func(t *testing.T) {
		got := target(t, targetTicket("root", true, ""))
		if got.Base != "stable" || got.Integration != "develop" || got.Branch != "feat/ai-issue-41" {
			t.Errorf("got %+v: its pull request goes into the release branch, its branch starts from develop", got)
		}
	})

	// The awk-ticket block of a release ticket of another repo is not valid
	// (ReadTicketMetadata); a ticket read otherwise is held all the same.
	for name, c := range map[string]struct {
		meta *TicketMetadata
		says string
	}{
		"a repo the project does not have": {&TicketMetadata{Repo: "mobile"}, `repo must be one of: root, backend, frontend (got "mobile")`},
		"a release ticket of another repo": {&TicketMetadata{Repo: "backend", Release: true}, "release tickets are allowed only for root repo"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := TargetOf(root, 41, "", c.meta); err == nil || !strings.Contains(err.Error(), c.says) {
				t.Errorf("err %v, want %q", err, c.says)
			}
		})
	}
}

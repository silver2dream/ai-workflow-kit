package kickoff

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/layout"
)

// What git says has changed is read path by path: a path with spaces as it
// is, a rename by where it went.
func TestChangedPaths(t *testing.T) {
	out := " M main.go\x00?? docs/a b.md\x00R  new.go\x00old.go\x00A  \"q\".txt\x00"
	want := []string{"main.go", "docs/a b.md", "new.go", "\"q\".txt"}
	if got := changedPaths([]byte(out)); !reflect.DeepEqual(got, want) {
		t.Errorf("changedPaths = %q, want %q", got, want)
	}
	if got := changedPaths(nil); got != nil {
		t.Errorf("nothing changed: %q", got)
	}
}

// git runs git in dir.
func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

// The check of the working tree names the paths that have changes, so that a
// person sees which they are; a clean tree is clean; git that cannot be
// asked says what git said.
func TestCheckGitClean_NamesThePaths(t *testing.T) {
	dir := t.TempDir()
	git(t, dir, "init", "-q")
	git(t, dir, "config", "user.email", "test@example.com")
	git(t, dir, "config", "user.name", "test")
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", "first")
	check := func() CheckResult { return NewPreflightChecker("", "").In(dir).CheckGitClean() }

	if r := check(); !GitClean.Is(r.Said) || !r.Passed {
		t.Errorf("a clean tree: %+v", r)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "docs", "a plan.md"), []byte("# plan\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := check()
	if !GitChanges.Is(r.Said) || r.Passed {
		t.Fatalf("a tree with changes: %+v", r)
	}
	if want := (ChangesFacts{Files: []string{"main.go", "docs/"}}); !reflect.DeepEqual(r.Facts, want) {
		t.Errorf("the changes are %+v, want %+v", r.Facts, want)
	}

	notARepository := t.TempDir()
	r = NewPreflightChecker("", "").In(notARepository).CheckGitClean()
	facts, _ := r.Facts.(ErrorFacts)
	if !GitUnreadable.Is(r.Said) || r.Passed || !strings.Contains(facts.Error, "not a git repository") {
		t.Errorf("not a repository: %+v", r)
	}
}

// The roles that run on agy are named by their codes: the page says them in
// its words, the terminal in its own.
func TestCheckAgyCLI_NamesItsUsersByCode(t *testing.T) {
	look, missing := agyLookPath, agyMissing
	t.Cleanup(func() { agyLookPath, agyMissing = look, missing })
	agyLookPath = func(string) (string, error) { return "/usr/local/bin/agy", nil }
	agyMissing = func() []string { return nil }
	const roster = "provider: agy\nroles:\n  - {id: a, decides: true, stance: s}\n  - {id: b, plans: true, stance: s}\n"
	root := agyProject(t, "isolation: host\nagents:\n  implementer: {backend: agy}\n  judge: {backend: agy}\nlessons: {distiller: {provider: agy}}\n", roster)
	check := func() CheckResult { return NewPreflightChecker(layout.Config(root), "").CheckAgyCLI() }
	users := []string{UserImplementer, UserResolver, UserJudge, UserDistiller, UserCouncil}

	if r := check(); !AgyInstalled.Is(r.Said) || !reflect.DeepEqual(r.Facts, AgyFacts{Users: users, Lacks: []string{}}) {
		t.Errorf("installed: %+v", r)
	}
	agyLookPath = func(string) (string, error) { return "", errors.New("not found") }
	if r := check(); !AgyNotInstalled.Is(r.Said) || !reflect.DeepEqual(r.Facts, AgyFacts{Users: users, Lacks: []string{}}) {
		t.Errorf("not installed: %+v", r)
	}
	agyLookPath = func(string) (string, error) { return "agy", nil }
	agyMissing = func() []string { return []string{"--gemini_dir"} }
	if r := check(); !AgyOutdated.Is(r.Said) || !reflect.DeepEqual(r.Facts, AgyFacts{Users: users, Lacks: []string{"--gemini_dir"}}) {
		t.Errorf("an old agy: %+v", r)
	}
}

// Each provider is said with its key's variable, the roles that use it by
// code, and what it answered: one a role uses that does not answer fails,
// one nothing uses is warned of.
func TestCheckProviders_SaysEachOne(t *testing.T) {
	refused := errors.New("it refused the key in CHEAP_KEY (401)")
	reaching(t, map[string]error{"cheap": refused})
	check := func(root string) CheckResult { return NewPreflightChecker(layout.Config(root), "").CheckProviders() }

	r := check(providerProject(t, "agents: {judge: {backend: cheap}}\n", ""))
	want := ProvidersFacts{Providers: []ProviderFacts{
		{Name: "cheap", KeyEnv: "CHEAP_KEY", Users: []string{UserJudge}, Error: refused.Error()},
		{Name: "local", KeyEnv: "LOCAL_KEY", Users: []string{}},
	}}
	if !ProvidersFailing.Is(r.Said) || r.Passed || !reflect.DeepEqual(r.Facts, want) {
		t.Errorf("the judge's does not answer: %+v", r)
	}

	reaching(t, nil)
	if r := check(providerProject(t, "agents: {judge: {backend: cheap}}\n", "")); !ProvidersUnused.Is(r.Said) || !r.Passed || !r.Warning {
		t.Errorf("one that nothing uses: %+v", r)
	}
	const onLocal = "provider: local\nroles:\n  - {id: a, decides: true, stance: s}\n  - {id: b, plans: true, stance: s}\n"
	if r := check(providerProject(t, "agents: {judge: {backend: cheap}}\n", onLocal)); !ProvidersAnswer.Is(r.Said) || !r.Passed || r.Warning {
		t.Errorf("both used, both answer: %+v", r)
	}
}

// The account gh is logged in as is left empty when gh does not say it: the
// page does not show the terminal's English for it.
func TestWritePermissionResult_SaysTheAccount(t *testing.T) {
	r := writePermissionResult("owner/repo", false, "")
	if !WriteReadOnly.Is(r.Said) || r.Facts != (WriteFacts{Repo: "owner/repo"}) || !strings.Contains(r.Message, "the current gh account has read-only access") {
		t.Errorf("read-only, account unknown: %+v", r)
	}
	r = writePermissionResult("owner/repo", true, "alice")
	if !WriteCan.Is(r.Said) || r.Facts != (WriteFacts{Login: "alice", Repo: "owner/repo"}) {
		t.Errorf("a writer: %+v", r)
	}
}

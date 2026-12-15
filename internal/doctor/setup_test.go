package doctor

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/silver2dream/ai-workflow-kit/internal/healthcheck"
	"github.com/silver2dream/ai-workflow-kit/internal/kickoff"
	"github.com/silver2dream/ai-workflow-kit/internal/layout"
)

const workerBackendCheck = "Implementer CLI"

// some is a finding of a kind, with its facts left empty.
func some[F any](k healthcheck.Kind[F]) healthcheck.Said {
	var facts F
	return k.With(facts)
}

// findings are what the fake probe says each check found, by the check's
// name: when it passes, and when it fails.
var findings = map[string][2]healthcheck.Said{
	"gh CLI":               {some(kickoff.GhInstalled), some(kickoff.GhMissing)},
	"gh Auth":              {some(kickoff.GhSignedIn), some(kickoff.GhSignedOut)},
	"claude CLI":           {some(kickoff.ClaudeInstalled), some(kickoff.ClaudeMissing)},
	"Config":               {some(kickoff.ConfigValid), some(kickoff.ConfigInvalid)},
	"Repo Paths":           {some(kickoff.RepoPathsExist), some(kickoff.RepoPathsMissing)},
	"Integration Branch":   {some(kickoff.BranchOnOrigin), some(kickoff.BranchMissing)},
	"GitHub Repo":          {some(kickoff.RepoFound), some(kickoff.RepoUnknown)},
	"Repo Write Access":    {some(kickoff.WriteCan), some(kickoff.WriteReadOnly)},
	"Agent image":          {some(kickoff.ImageBuilt), some(kickoff.ImageNotBuilt)},
	"Agent logins":         {some(kickoff.LoginsBorrowed), some(kickoff.LoginsMissing)},
	"Injection classifier": {some(kickoff.ClassifierJudge), some(kickoff.ClassifierUnknown)},
	"agy CLI":              {some(kickoff.AgyInstalled), some(kickoff.AgyNotInstalled)},
	"Providers":            {some(kickoff.ProvidersAnswer), some(kickoff.ProvidersFailing)},
	"Container runtime":    {some(kickoff.RuncFixed), some(kickoff.RuncBehind)},
	"Git Remote":           {some(kickoff.RemoteOrigin), some(kickoff.RemoteNoOrigin)},
}

// fakeProbe answers the doctor's questions from a table, and writes down
// which ones were asked.
type fakeProbe struct {
	failing  map[string]string // the checks that fail, by name, with their message
	asked    []string
	unclean  bool
	noWorker bool
	// noRuntime: the agents do not run in containers, or docker does not
	// answer, and the runtime's check has nothing to say.
	noRuntime bool
	// providers: the project has providers of other vendors to check.
	providers bool
	agy       bool
	// gitBroken: git cannot be asked about the working tree.
	gitBroken bool
}

func (f *fakeProbe) answer(name string) kickoff.CheckResult {
	f.asked = append(f.asked, name)
	said, ok := findings[name]
	if !ok {
		panic("the fake probe has no finding of " + name)
	}
	if message, ok := f.failing[name]; ok {
		return kickoff.CheckResult{Said: said[1], Message: message}
	}
	return kickoff.CheckResult{Said: said[0], Passed: true, Message: "fine"}
}

func (f *fakeProbe) CheckGhCLI() kickoff.CheckResult     { return f.answer("gh CLI") }
func (f *fakeProbe) CheckGhAuth() kickoff.CheckResult    { return f.answer("gh Auth") }
func (f *fakeProbe) CheckClaudeCLI() kickoff.CheckResult { return f.answer("claude CLI") }
func (f *fakeProbe) CheckConfig() kickoff.CheckResult    { return f.answer("Config") }
func (f *fakeProbe) CheckRepoPaths() kickoff.CheckResult { return f.answer("Repo Paths") }
func (f *fakeProbe) CheckIntegrationBranch() kickoff.CheckResult {
	return f.answer("Integration Branch")
}
func (f *fakeProbe) CheckGitHubRepo() kickoff.CheckResult { return f.answer("GitHub Repo") }
func (f *fakeProbe) CheckRepoWritePermission() kickoff.CheckResult {
	return f.answer("Repo Write Access")
}
func (f *fakeProbe) CheckAgentImage() kickoff.CheckResult  { return f.answer("Agent image") }
func (f *fakeProbe) CheckAgentLogins() kickoff.CheckResult { return f.answer("Agent logins") }
func (f *fakeProbe) CheckClassifier() kickoff.CheckResult {
	return f.answer("Injection classifier")
}
func (f *fakeProbe) CheckAgyCLI() kickoff.CheckResult {
	if !f.agy {
		return kickoff.CheckResult{}
	}
	return f.answer("agy CLI")
}

func (f *fakeProbe) CheckProviders() kickoff.CheckResult {
	if !f.providers {
		return kickoff.CheckResult{}
	}
	return f.answer("Providers")
}
func (f *fakeProbe) CheckContainerRuntime() kickoff.CheckResult {
	if f.noRuntime {
		f.asked = append(f.asked, "Container runtime")
		return kickoff.CheckResult{}
	}
	return f.answer("Container runtime")
}
func (f *fakeProbe) CheckGitRemote() kickoff.CheckResult { return f.answer("Git Remote") }

func (f *fakeProbe) CheckCodexCLI() kickoff.CheckResult {
	f.asked = append(f.asked, "implementer backend")
	facts := kickoff.ImplementerFacts{Backend: "codex", Program: "codex"}
	if f.noWorker {
		return kickoff.CheckResult{Said: kickoff.ImplementerMissing.With(facts), Passed: true, Warning: true, Message: "codex not installed (the tickets cannot be written)"}
	}
	return kickoff.CheckResult{Said: kickoff.ImplementerInstalled.With(facts), Passed: true, Message: "codex installed"}
}

func (f *fakeProbe) CheckGitClean() kickoff.CheckResult {
	f.asked = append(f.asked, "Git Status")
	switch {
	case f.gitBroken:
		return kickoff.CheckResult{Said: kickoff.GitUnreadable.With(kickoff.ErrorFacts{Error: "fatal: not a git repository"}), Message: "Failed to check git status: exit status 128"}
	case f.unclean:
		return kickoff.CheckResult{Said: kickoff.GitChanges.With(kickoff.ChangesFacts{Files: []string{"main.go"}}), Message: "Working directory not clean. Please commit or stash changes."}
	}
	return kickoff.CheckResult{Said: kickoff.GitClean.With(kickoff.NoFacts{}), Passed: true, Message: "Working directory clean"}
}

// totals counts what a list of checks found.
func totals(results []CheckResult) (errors, warnings int) {
	for _, r := range results {
		switch r.Status {
		case "error":
			errors++
		case "warning":
			warnings++
		}
	}
	return errors, warnings
}

func statusOf(results []CheckResult) map[string]string {
	status := map[string]string{}
	for _, r := range results {
		status[r.Name] = r.Status
	}
	return status
}

// A run asks these questions one at a time and stops at the first that
// fails. The doctor asks them all, so that everything that is wrong is said
// at once.
func TestSetupChecks_AsksEverything(t *testing.T) {
	probe := &fakeProbe{}
	results := Setup(probe)

	want := []string{"gh CLI", "gh Auth", "claude CLI", "Config", "implementer backend", "Repo Paths", "Agent image", "Container runtime", "Agent logins", "Injection classifier", "Git Remote", "Integration Branch", "GitHub Repo", "Repo Write Access", "Git Status"}
	if !reflect.DeepEqual(probe.asked, want) {
		t.Errorf("asked %v\nwant  %v", probe.asked, want)
	}
	for _, r := range results {
		if r.Status != "ok" {
			t.Errorf("%s: %s (%s), want ok", r.Name, r.Status, r.Message)
		}
	}
	// A clean working tree is not worth a line.
	if _, said := statusOf(results)["Git Status"]; said {
		t.Error("a clean working tree is reported")
	}
	if errors, warnings := totals(results); errors != 0 || warnings != 0 {
		t.Errorf("totals = %d errors, %d warnings", errors, warnings)
	}
	if _, said := statusOf(results)["Container runtime"]; !said {
		t.Error("what runs the containers is not reported")
	}
	// Where the agents do not run in containers, the runtime's check has
	// nothing to say, and no line is made of it.
	for _, r := range Setup(&fakeProbe{noRuntime: true}) {
		if r.Name == "" || r.Name == "Container runtime" {
			t.Errorf("a line for a check that said nothing: %+v", r)
		}
	}
	// A project with providers has them checked, after the classifier; one
	// with none has no line of them.
	if _, said := statusOf(results)["Providers"]; said {
		t.Error("a line for providers a project has none of")
	}
	with := &fakeProbe{providers: true}
	Setup(with)
	if i := slices.Index(with.asked, "Providers"); i < 0 || with.asked[i-1] != "Injection classifier" {
		t.Errorf("the providers are not asked after the classifier: %v", with.asked)
	}
	// A project that runs a role on agy has agy checked, after the
	// providers; one that runs none has no line of it.
	if _, said := statusOf(results)["agy CLI"]; said {
		t.Error("a line for agy a project does not use")
	}
	with = &fakeProbe{providers: true, agy: true}
	if _, said := statusOf(Setup(with))["agy CLI"]; !said {
		t.Error("no line for agy a project uses")
	}
	if i := slices.Index(with.asked, "agy CLI"); i < 0 || with.asked[i-1] != "Providers" {
		t.Errorf("agy is not asked after the providers: %v", with.asked)
	}
}

// Several things wrong at once are all said, and a question whose answer
// depends on something that failed is not asked.
func TestSetupChecks_SaysAllThatIsWrong(t *testing.T) {
	probe := &fakeProbe{
		failing: map[string]string{
			"gh Auth":            "gh not authenticated. Run: gh auth login",
			"claude CLI":         "claude CLI not installed",
			"Integration Branch": "the branch does not exist",
		},
		unclean:  true,
		noWorker: true,
	}
	results := Setup(probe)
	status := statusOf(results)

	for name, want := range map[string]string{
		"gh CLI":             "ok",
		"gh Auth":            "error",
		"claude CLI":         "error",
		"Config":             "ok",
		"Integration Branch": "error",
		"Git Status":         "warning", // no fault of the project: a run only wants it clean
		workerBackendCheck:   "error",   // every ticket fails without it; a run only warns
	} {
		if status[name] != want {
			t.Errorf("%s is %q, want %q", name, status[name], want)
		}
	}
	// Without a login there is no word on the GitHub side.
	for _, skipped := range []string{"GitHub Repo", "Repo Write Access"} {
		if _, said := status[skipped]; said {
			t.Errorf("%s was asked though gh is not logged in", skipped)
		}
	}
	for _, r := range results {
		switch r.Name {
		case workerBackendCheck:
			if r.Message != "codex not installed: the implementer runs it for every ticket. Install it, or name the other backend (agents.implementer.backend) in "+layout.ConfigFile {
				t.Errorf("the missing backend of the implementer: %q", r.Message)
			}
		case "Git Status":
			if !strings.Contains(r.Message, "git add -A && git commit") {
				t.Errorf("the working tree: %q, want the command that cleans it", r.Message)
			}
		}
	}
	if errors, warnings := totals(results); errors != 4 || warnings != 1 {
		t.Errorf("totals = %d errors, %d warnings; want 4 and 1", errors, warnings)
	}
}

// What cannot be answered is not asked: without gh nothing about GitHub,
// without a configuration nothing about what it names, without a remote
// nothing about what is on it.
func TestSetupChecks_SkipsWhatCannotBeAnswered(t *testing.T) {
	for _, tc := range []struct {
		name    string
		failing string
		skipped []string
		asked   []string
	}{
		{"no gh", "gh CLI", []string{"gh Auth", "GitHub Repo", "Repo Write Access"}, []string{"claude CLI", "Config", "Git Remote", "Integration Branch"}},
		{"no configuration", "Config", []string{"Repo Paths", "Agent image", "Integration Branch"}, []string{"gh Auth", "Git Remote", "GitHub Repo", "Repo Write Access", "implementer backend"}},
		{"no remote", "Git Remote", []string{"Integration Branch", "GitHub Repo", "Repo Write Access"}, []string{"gh Auth", "Config", "Repo Paths"}},
	} {
		probe := &fakeProbe{failing: map[string]string{tc.failing: "not there"}}
		Setup(probe)
		asked := map[string]bool{}
		for _, name := range probe.asked {
			asked[name] = true
		}
		for _, name := range tc.skipped {
			if asked[name] {
				t.Errorf("%s: %s was asked", tc.name, name)
			}
		}
		for _, name := range tc.asked {
			if !asked[name] {
				t.Errorf("%s: %s was not asked", tc.name, name)
			}
		}
	}
}

// Every line the doctor says of what a run needs names its check and what it
// found, as the catalog has it: the workbench says each in its own words.
func TestSetupChecks_SayWhatEachFound(t *testing.T) {
	declared := map[string]bool{}
	for _, e := range healthcheck.Catalog() {
		declared[e.Check+"/"+e.Found] = true
	}
	for _, probe := range []*fakeProbe{
		{providers: true, agy: true},
		{providers: true, agy: true, unclean: true, noWorker: true, failing: map[string]string{"gh Auth": "x", "Agent image": "y", "Providers": "z"}},
		{gitBroken: true},
	} {
		for _, r := range Setup(probe) {
			if !declared[r.ID+"/"+r.Found] {
				t.Errorf("%q says %s/%s, which is not in the catalog", r.Name, r.ID, r.Found)
			}
		}
	}
}

// git that cannot be asked about the working tree is not said to have
// changes: it is said as what it is, with what git said.
func TestSetupChecks_GitThatCannotBeAsked(t *testing.T) {
	var git *CheckResult
	results := Setup(&fakeProbe{gitBroken: true})
	for i := range results {
		if results[i].ID == "git-status" {
			git = &results[i]
		}
	}
	if git == nil {
		t.Fatal("git that cannot be asked is not said")
	}
	if !kickoff.GitUnreadable.Is(git.Said) || git.Status != "warning" {
		t.Errorf("git that cannot be asked: %s/%s (%s)", git.ID, git.Found, git.Status)
	}
	if strings.Contains(git.Message, "has changes") || git.Facts != (kickoff.ErrorFacts{Error: "fatal: not a git repository"}) {
		t.Errorf("git that cannot be asked is said as %q with %+v", git.Message, git.Facts)
	}
}

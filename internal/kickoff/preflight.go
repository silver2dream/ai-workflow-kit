package kickoff

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/agent"
	"github.com/silver2dream/ai-workflow-kit/internal/classifier"
	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/container"
	"github.com/silver2dream/ai-workflow-kit/internal/egress"
	"github.com/silver2dream/ai-workflow-kit/internal/healthcheck"
	"github.com/silver2dream/ai-workflow-kit/internal/layout"
	"github.com/silver2dream/ai-workflow-kit/internal/stopmark"
)

// PreflightChecker performs pre-flight checks before starting the workflow
type PreflightChecker struct {
	config     *Config
	configPath string
	lockFile   string
	// dir is the project's folder, where git and gh are asked; empty is the
	// folder awkit runs in.
	dir string
}

// CheckResult is what a check found: which check and which kind of finding,
// with its facts (healthcheck.Said, which the workbench says in its own
// words), whether it passed, and what the terminal prints of it.
type CheckResult struct {
	healthcheck.Said
	Passed  bool
	Message string
	Warning bool // true if this is a warning (passed but with concerns)
}

// NewPreflightChecker creates a new PreflightChecker
func NewPreflightChecker(configPath, lockFile string) *PreflightChecker {
	return &PreflightChecker{
		configPath: configPath,
		lockFile:   lockFile,
	}
}

// In has the checker ask git and gh about the project in dir, not about the
// folder awkit runs in: the workbench checks projects it was not started in.
// The configuration and lock paths it was given are used as they are.
func (p *PreflightChecker) In(dir string) *PreflightChecker {
	p.dir = dir
	return p
}

// command is a git or gh command run in the project's folder.
func (p *PreflightChecker) command(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	cmd.Dir = p.dir
	return cmd
}

// root is the project's folder, as a path.
func (p *PreflightChecker) root() string {
	if p.dir == "" {
		return "."
	}
	return p.dir
}

// preflightStep is one check of a run: what is checked, and whether the run
// stops when the check fails. What stops it is named in the error.
type preflightStep struct {
	name  string
	check func() CheckResult
	fatal bool
}

// steps lists the checks of a run in the order they are made. A check after
// one that stops the run is not made: without `gh` there is no asking it who
// is logged in.
func (p *PreflightChecker) steps() []preflightStep {
	return []preflightStep{
		{"gh CLI", p.CheckGhCLI, true},
		{"gh auth", p.CheckGhAuth, true},
		{"claude CLI", p.CheckClaudeCLI, true},
		// The implementer's backend: a warning here. `awkit doctor` calls it what
		// it is, a problem.
		{"implementer backend", p.CheckCodexCLI, false},
		// A repository with a remote: the workflow lives in GitHub issues and
		// pull requests, and a ticket's branch is pushed to origin.
		{"git remote", p.CheckGitRemote, true},
		{"git", p.CheckGitClean, true},
		// The marker of the last run: said, and cleared when the run starts.
		{"stop marker", p.CheckStopMarker, false},
		{"lock", p.CheckLockFile, true},
		{"config", p.CheckConfig, true},
		{"repo paths", p.CheckRepoPaths, true},
		// Every ticket is branched from the integration branch and its pull
		// request is opened against it.
		{"integration branch", p.CheckIntegrationBranch, true},
		{"GitHub repo", p.CheckGitHubRepo, false},
		// A read-only token passes `gh auth status` but 403s on every
		// state-changing call — create issue, approve/merge PR, move labels —
		// which silently spins the workflow loop for dozens of sessions.
		{"repo write access", p.CheckRepoWritePermission, true},
	}
}

// RunAll makes the checks of a run and returns what each one said. It stops
// at the first check that fails and stops the run, and says which.
func (p *PreflightChecker) RunAll() ([]CheckResult, error) {
	return runSteps(p.steps())
}

func runSteps(steps []preflightStep) ([]CheckResult, error) {
	var results []CheckResult
	for _, step := range steps {
		result := step.check()
		results = append(results, result)
		if step.fatal && !result.Passed {
			return results, fmt.Errorf("%s check failed: %s", step.name, result.Message)
		}
	}
	return results, nil
}

// CheckGhCLI checks if gh CLI is installed
func (p *PreflightChecker) CheckGhCLI() CheckResult {
	_, err := exec.LookPath("gh")
	if err != nil {
		return failed(GhMissing.With(NoFacts{}), "gh CLI not installed. Run: brew install gh (macOS) or see https://cli.github.com/")
	}
	return passed(GhInstalled.With(NoFacts{}), "gh CLI installed")
}

// CheckGhAuth checks if gh is authenticated
func (p *PreflightChecker) CheckGhAuth() CheckResult {
	cmd := p.command("gh", "auth", "status")
	if err := cmd.Run(); err != nil {
		return failed(GhSignedOut.With(NoFacts{}), "gh not authenticated. Run: gh auth login")
	}
	return passed(GhSignedIn.With(NoFacts{}), "gh authenticated")
}

// CheckClaudeCLI checks if claude CLI is installed
func (p *PreflightChecker) CheckClaudeCLI() CheckResult {
	_, err := exec.LookPath("claude")
	if err != nil {
		return failed(ClaudeMissing.With(NoFacts{}), "claude CLI not installed. Ensure Claude Code is installed and in PATH.")
	}
	return passed(ClaudeInstalled.With(NoFacts{}), "claude CLI installed")
}

// CheckCodexCLI checks if the CLI of the implementer's backend is installed
// (warning only). It reads the backend from the configuration
// (agents.implementer) and checks the corresponding binary.
func (p *PreflightChecker) CheckCodexCLI() CheckResult {
	// This check runs before the one of the configuration. A file that
	// cannot be read is reported there; here it only fails to name a backend,
	// and the default one is checked.
	backend := config.Default().Implementer().Backend
	if cfg := p.config; cfg != nil {
		backend = cfg.Implementer().Backend
	} else if cfg, err := config.LoadFile(p.configPath); err == nil {
		backend = cfg.Implementer().Backend
	}

	var binaryName string
	switch backend {
	case config.BackendClaudeCode:
		binaryName = "claude"
	case config.BackendAgy:
		binaryName = "agy"
	default:
		backend, binaryName = config.BackendCodex, "codex"
	}
	facts := ImplementerFacts{Backend: backend, Program: binaryName}

	_, err := exec.LookPath(binaryName)
	if err != nil {
		// Non-fatal for a run: awkit doctor calls it an error.
		return warned(ImplementerMissing.With(facts), fmt.Sprintf("%s not installed (the tickets cannot be written)", binaryName))
	}
	return passed(ImplementerInstalled.With(facts), fmt.Sprintf("%s installed", binaryName))
}

// CheckGitRemote checks that the project is a git repository with a remote
// named origin. Every ticket's branch is pushed there and its pull request is
// opened there.
func (p *PreflightChecker) CheckGitRemote() CheckResult {
	if err := p.command("git", "rev-parse", "--git-dir").Run(); err != nil {
		return failed(RemoteNotARepository.With(NoFacts{}), "this is not a git repository. Make it one (git init), commit, and add the GitHub repository as its remote: git remote add origin <url>")
	}
	out, err := p.command("git", "remote", "get-url", "origin").Output()
	url := strings.TrimSpace(string(out))
	if err != nil || url == "" {
		return failed(RemoteNoOrigin.With(NoFacts{}), "the repository has no remote named origin. Tickets are GitHub issues and a ticket's branch is pushed there: git remote add origin <url of the GitHub repository>")
	}
	return passed(RemoteOrigin.With(OriginFacts{URL: url}), "origin is "+url)
}

// CheckGitClean checks that the working tree has no changes, and names the
// paths that have.
func (p *PreflightChecker) CheckGitClean() CheckResult {
	cmd := p.command("git", "status", "--porcelain", "-z")
	output, err := cmd.Output()
	if err != nil {
		return failed(GitUnreadable.With(ErrorFacts{Error: gitError(err)}), fmt.Sprintf("Failed to check git status: %v", err))
	}
	if files := changedPaths(output); len(files) > 0 {
		return failed(GitChanges.With(ChangesFacts{Files: files}), "Working directory not clean. Please commit or stash changes.")
	}
	return passed(GitClean.With(NoFacts{}), "Working directory clean")
}

// gitError is what git said of an error: what it wrote to its error output,
// or the error itself.
func gitError(err error) string {
	if exit, ok := err.(*exec.ExitError); ok {
		if said := strings.TrimSpace(string(exit.Stderr)); said != "" {
			return said
		}
	}
	return err.Error()
}

// changedPaths are the paths of `git status --porcelain -z`: each entry is
// two letters of status, a space and the path; a rename or a copy is followed
// by the path it came from, which is not named.
func changedPaths(out []byte) []string {
	var paths []string
	entries := strings.Split(string(out), "\x00")
	for i := 0; i < len(entries); i++ {
		e := entries[i]
		if len(e) < 4 {
			continue
		}
		paths = append(paths, e[3:])
		if e[0] == 'R' || e[0] == 'C' {
			i++
		}
	}
	return paths
}

// CheckStopMarker says when the last run left its STOP marker behind. The
// marker ends the run that is going. It does not stand in the way of the next
// one: every run ends with it, a finished one too, and a run that refused to
// start over it had to be forced each time. The run clears it when it starts;
// the check changes nothing, so that a dry run leaves the project as it is.
func (p *PreflightChecker) CheckStopMarker() CheckResult {
	reason, present := stopmark.Read(p.root())
	switch {
	case !present:
		return passed(StopNone.With(NoFacts{}), "No stop marker")
	case reason == "":
		return warned(StopLeft.With(StopFacts{}), "a STOP marker is there; a run clears it when it starts")
	default:
		return warned(StopLeft.With(StopFacts{Reason: reason}), fmt.Sprintf("the last run stopped (%s); a run clears its STOP marker when it starts", reason))
	}
}

// CheckLockFile checks if another instance is running
func (p *PreflightChecker) CheckLockFile() CheckResult {
	lock := NewLockManager(p.lockFile)

	// Check if lock exists and is not stale
	if lock.IsStale() {
		return passed(LockStaleCleared.With(NoFacts{}), "Stale lock detected, will be cleaned up")
	}

	// Try to acquire (this will fail if another instance is running)
	if err := lock.Acquire(); err != nil {
		return failed(LockHeld.With(ErrorFacts{Error: err.Error()}), err.Error())
	}

	// Release immediately (actual acquisition happens in Run)
	lock.Release()

	return passed(LockFree.With(NoFacts{}), "No other instance running")
}

// CheckConfig validates the workflow configuration. A configuration that is
// valid and holds keys nothing reads passes, and the check says that there
// are such keys: whoever set one takes it to be in force.
func (p *PreflightChecker) CheckConfig() CheckResult {
	cfg, err := LoadConfig(p.configPath)
	if err != nil {
		return failed(ConfigUnreadable.With(ErrorFacts{Error: err.Error()}), err.Error())
	}

	// Validate required fields
	errors := cfg.Validate()
	if len(errors) > 0 {
		return failed(ConfigInvalid.With(ErrorFacts{Error: errors[0].Error()}), errors[0].Error())
	}

	// Store config for later use
	p.config = cfg

	facts := ConfigFacts{Project: cfg.Project.Name}
	message := fmt.Sprintf("Valid config for project: %s", cfg.Project.Name)
	if unread, err := config.UnreadKeys(p.configPath); err == nil && len(unread) > 0 {
		facts.Unread = len(unread)
		keys := "keys are"
		if len(unread) == 1 {
			keys = "key is"
		}
		message += fmt.Sprintf(" (%d %s read by nothing: awkit validate names them)", len(unread), keys)
	}
	if renamed, err := config.RenamedKeys(p.configPath); err == nil && len(renamed) > 0 {
		facts.Renamed = len(renamed)
		keys := "keys have"
		if len(renamed) == 1 {
			keys = "key has"
		}
		message += fmt.Sprintf(" (%d %s another name now: awkit upgrade moves them, awkit validate names them)", len(renamed), keys)
	}
	return passed(ConfigValid.With(facts), message)
}

// versionIn finds the version in what a tool says of itself: "2.1.332
// (Claude Code)", "go version go1.27.4 linux/amd64", "v22.23.5".
var versionIn = regexp.MustCompile(`\d+\.\d+(?:\.\d+)?`)

// agentImageDocker is the docker the agent image's check asks; a test gives
// its own.
var agentImageDocker container.Docker = container.CLI{}

// CheckAgentImage says where the project's agent image is (design.md §5.8):
// whether docker answers, and whether the image is built, with what its last
// build found in it. It starts no container: the workbench asks it every
// time. Where the agents run in containers (they do unless the
// configuration says isolation: host) no run starts without the image, and
// what is missing is an error that says how to get it and how to run
// without; with isolation: host it warns.
func (p *PreflightChecker) CheckAgentImage() CheckResult {
	root := layout.ProjectOf(p.configPath)
	cfg, err := config.Load(root)
	if err != nil {
		return warned(ImageConfigUnreadable.With(ErrorFacts{Error: err.Error()}), "the configuration cannot be read: "+err.Error())
	}
	// In containers no run starts without the image: what is missing is
	// an error.
	fail := warned
	if cfg.InContainers() {
		fail = func(s healthcheck.Said, message string) CheckResult {
			return failed(s, message+". Or, "+config.HostHint)
		}
	}
	plan, err := container.PlanOf(root, cfg)
	if err != nil {
		return fail(ImageUnplanned.With(ErrorFacts{Error: err.Error()}), "the image cannot be made: "+err.Error())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	s := container.StatusOf(ctx, agentImageDocker, root, plan)
	switch {
	case s.Docker != "":
		return fail(ImageNoDocker.With(ImageErrorFacts{Image: plan.Image, Error: s.Docker}), s.Docker+". Container mode, which runs the agents in "+plan.Image+", needs it")
	case !s.Built:
		return fail(ImageNotBuilt.With(ImageFacts{Image: plan.Image}), plan.Image+" is not built: awkit image build builds it")
	case s.Last == nil:
		return passed(ImageBuiltUntried.With(ImageFacts{Image: plan.Image}), plan.Image+" is built; awkit image build tries what it runs")
	}
	held := []string{}
	for _, tool := range []string{"claude", "codex", "go", "dotnet", "node", "python"} {
		if v := versionIn.FindString(s.Last.Versions[tool]); v != "" {
			held = append(held, tool+" "+v)
		}
	}
	slices.Sort(held)
	return passed(ImageBuilt.With(ImageBuiltFacts{Image: plan.Image, Tools: held}), plan.Image+" is built ("+strings.Join(held, ", ")+")")
}

// CheckContainerRuntime says whether the runc docker runs containers with is
// older than the releases that fixed the container escapes awkit knows of
// (design.md §5.8, 3.3e). It never keeps a run from starting: the list of
// escapes goes out of date, and says when it was last looked at. It says
// nothing where the agents do not run in containers, or docker does not
// answer (the agent image's check says that).
func (p *PreflightChecker) CheckContainerRuntime() CheckResult {
	cfg, err := config.Load(layout.ProjectOf(p.configPath))
	if err != nil || !cfg.InContainers() {
		return CheckResult{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	runtime, err := container.RuntimeOf(ctx, agentImageDocker)
	if err != nil {
		return CheckResult{}
	}
	engine := "Docker " + runtime.Engine
	facts := RuntimeFacts{Engine: runtime.Engine, Runc: runtime.Runc, Reviewed: container.EscapesReviewed, Escapes: []Escape{}}
	if runtime.Runc == "" {
		return warned(RuncUnsaid.With(facts), engine+" does not say which runc it runs containers with: whether it has the fixes of the known container escapes cannot be told")
	}
	behind, ok := container.EscapesBehind(runtime.Runc)
	if !ok {
		return warned(RuncUnreadable.With(facts), fmt.Sprintf("the version of runc (%q, %s) cannot be read: whether it has the fixes of the known container escapes cannot be told", runtime.Runc, engine))
	}
	if len(behind) == 0 {
		return passed(RuncFixed.With(facts), fmt.Sprintf("runc %s (%s) has the fixes of the container escapes awkit knows of (as of %s)", runtime.Runc, engine, container.EscapesReviewed))
	}
	var each []string
	for _, b := range behind {
		facts.Escapes = append(facts.Escapes, Escape{CVE: b.CVE, What: b.What, Needs: b.Needs})
		needs := "no release of its line has the fix"
		if b.Needs != "" {
			needs = "fixed in runc " + b.Needs
		}
		each = append(each, fmt.Sprintf("%s (%s; %s)", b.CVE, b.What, needs))
	}
	return warned(RuncBehind.With(facts), fmt.Sprintf("runc %s (%s) is older than the releases that fix %s. Update Docker (the list is as of %s)", runtime.Runc, engine, strings.Join(each, ", and "), container.EscapesReviewed))
}

// agentLogins is where the logins' check reads them; a test gives its own.
var agentLogins = func() *egress.HostLogins {
	return &egress.HostLogins{Presenter: &egress.CodexPresenter{Settings: agent.CodexLoginSettings}}
}

// CheckClassifier says what reads what the agents are given once the
// injection rules let it through (guardrails.injection; design.md §9.7), and
// whether it can be asked. It asks no model.
func (p *PreflightChecker) CheckClassifier() CheckResult {
	cfg, err := config.Load(layout.ProjectOf(p.configPath))
	if err != nil {
		return warned(ClassifierConfigUnreadable.With(ErrorFacts{Error: err.Error()}), "the configuration cannot be read: "+err.Error())
	}
	in := cfg.Guardrails.Injection
	blockAt := strconv.FormatFloat(in.BlockAt(), 'f', -1, 64)
	stops := fmt.Sprintf("a text it scores %s or more is stopped", blockAt)
	choices := slices.Clone(config.Classifiers)
	switch kind := in.Classifier; {
	case config.RemovedClassifiers[kind] != "":
		// One awkit took out: the project is told why, and what it has now.
		return failed(ClassifierRemoved.With(ClassifierChoiceFacts{Kind: kind, Why: config.RemovedClassifiers[kind], Choices: choices}),
			fmt.Sprintf("guardrails.injection.classifier is %s, which was taken out of awkit: %s. Set it to %s: a run does not start with it", kind, config.RemovedClassifiers[kind], strings.Join(config.Classifiers, " or ")))
	case !slices.Contains(config.Classifiers, kind):
		// A run does not start on a name that is none: it is not a judge's.
		return failed(ClassifierUnknown.With(ClassifierChoiceFacts{Kind: kind, Choices: choices}),
			fmt.Sprintf("guardrails.injection.classifier is %q, which is no classifier (%s): a run does not start with it", kind, strings.Join(config.Classifiers, ", ")))
	case kind == config.ClassifierOff:
		return warned(ClassifierOff.With(NoFacts{}), "off (guardrails.injection.classifier): what the agents read from other agents and from strangers is checked by the injection rules alone")
	}
	agents, err := agent.FromConfig(cfg)
	if err != nil {
		return warned(ClassifierAgentsUnreadable.With(ErrorFacts{Error: err.Error()}), "the agents' settings cannot be read: "+err.Error())
	}
	judge, err := classifier.JudgeProfile(cfg, agents.Implementer, agents.Reviewer)
	if err != nil {
		return warned(ClassifierJudgeUnreadable.With(ErrorFacts{Error: err.Error()}), err.Error())
	}
	on := judge.Backend
	if judge.Model != "" {
		on += " " + judge.Model
	}
	return passed(ClassifierJudge.With(JudgeFacts{Backend: judge.Backend, Model: judge.Model, BlockAt: blockAt}), fmt.Sprintf("a judge on %s, with no tools; %s", on, stops))
}

// CheckAgentLogins says which logins of this computer's agent CLIs the
// egress proxy would borrow for the backends the project uses (design.md
// §5.8): Claude Code always (the reviewer and the helpers), Codex when a
// role is given it. It reads them and renews none, and asks Codex to show
// none: it warns at most, and a run says what it could not borrow.
func (p *PreflightChecker) CheckAgentLogins() CheckResult {
	cfg, err := config.Load(layout.ProjectOf(p.configPath))
	if err != nil {
		return warned(LoginsConfigUnreadable.With(ErrorFacts{Error: err.Error()}), "the configuration cannot be read: "+err.Error())
	}
	used := map[string]bool{egress.BackendClaude: true}
	backends := []string{cfg.Implementer().Backend, cfg.Agents.Reviewer.Backend, cfg.Agents.Resolver.Backend}
	// The tester runs only where the project has tests written of a change.
	if cfg.Review.JiTTest.IsEnabled() {
		backends = append(backends, cfg.Agents.Tester.Backend)
	}
	for _, backend := range backends {
		if backend == egress.BackendCodex || backend == egress.BackendAgy {
			used[backend] = true
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var said, missing []string
	facts := LoginFacts{Logins: []Login{}}
	for _, s := range agentLogins().Status(ctx) {
		if !used[s.Backend] {
			continue
		}
		login := Login{Backend: s.Backend, Kind: s.Kind, Plan: s.Plan, From: s.From, Problem: s.Problem}
		who := "Claude Code"
		switch s.Backend {
		case egress.BackendCodex:
			who = "Codex"
		case egress.BackendAgy:
			who = "agy"
		}
		switch {
		case s.Kind == "":
			missing = append(missing, who+": "+s.Problem)
		case s.Kind == "google":
			// agy keeps its login where awkit does not read it: it shows
			// it when a container needs it, and is asked for none here.
			said = append(said, "agy with the Google login agy shows it")
		case s.Kind == egress.KindAPIKey:
			said = append(said, who+" with an API key ("+s.From+")")
		case s.Kind == "subscription" && s.Plan != "":
			said = append(said, who+" with your "+s.Plan+" subscription")
		case s.Kind == "subscription":
			said = append(said, who+" with your subscription")
		default:
			said = append(said, who+" with your ChatGPT login")
		}
		facts.Logins = append(facts.Logins, login)
	}
	if len(missing) > 0 {
		return warned(LoginsMissing.With(facts), strings.Join(missing, "; ")+". Container mode borrows the CLIs' logins of this computer for its agents")
	}
	return passed(LoginsBorrowed.With(facts), "container mode borrows "+strings.Join(said, " and "))
}

// baseDir returns the root of the project the configuration belongs to.
func (p *PreflightChecker) baseDir() string {
	d := layout.ProjectOf(p.configPath)
	if d == "." || d == "" {
		if p.dir != "" {
			return p.dir
		}
		d, _ = os.Getwd()
	}
	return d
}

// CheckRepoPaths validates that all configured repo paths exist on disk
func (p *PreflightChecker) CheckRepoPaths() CheckResult {
	if p.config == nil {
		return failed(RepoPathsUnchecked.With(NoFacts{}), "config not loaded (run CheckConfig first)")
	}

	errs := p.config.ValidatePaths(p.baseDir())
	if len(errs) > 0 {
		msgs := make([]string, len(errs))
		for i, e := range errs {
			msgs[i] = e.Error()
		}
		said := strings.Join(msgs, "; ")
		return failed(RepoPathsMissing.With(ErrorFacts{Error: said}), fmt.Sprintf("repo path errors: %s", said))
	}

	return passed(RepoPathsExist.With(NoFacts{}), "all repo paths exist")
}

// remoteHasBranch asks the origin of the repository in dir (empty: the folder
// awkit runs in) whether it has a branch. known is false when it could not be
// asked: no remote of that name, or no way to reach it.
var remoteHasBranch = func(dir, branch string) (found, known bool) {
	cmd := exec.Command("git", "ls-remote", "--exit-code", "--heads", "origin", "refs/heads/"+branch)
	cmd.Dir = dir
	err := cmd.Run()
	if err == nil {
		return true, true
	}
	// git ls-remote --exit-code ends with 2 when the remote answered and has
	// no such ref.
	if exit, ok := err.(*exec.ExitError); ok && exit.ExitCode() == 2 {
		return false, true
	}
	return false, false
}

// CheckIntegrationBranch checks that the branch pull requests go to is on the
// remote. A Worker's worktree is branched from it and the Worker's pull
// request is opened against it, so every ticket fails while it is not there.
func (p *PreflightChecker) CheckIntegrationBranch() CheckResult {
	if p.config == nil {
		return warned(BranchUnchecked.With(NoFacts{}), "config not loaded, skipping branch check")
	}

	branch := p.config.Git.IntegrationBranch
	if branch == "" {
		return warned(BranchUnset.With(NoFacts{}), "no integration branch configured")
	}
	facts := BranchFacts{Branch: branch}

	here := p.command("git", "rev-parse", "--verify", "--quiet", "refs/heads/"+branch).Run() == nil
	found, known := remoteHasBranch(p.dir, branch)
	switch {
	case found:
		return passed(BranchOnOrigin.With(facts), fmt.Sprintf("pull requests go to %q", branch))
	case known && here:
		return failed(BranchNotPushed.With(facts), fmt.Sprintf("branch %q is not on origin, and a ticket's pull request is opened against it. Push it: git push -u origin %s", branch, branch))
	case known:
		return failed(BranchMissing.With(facts), fmt.Sprintf("branch %q does not exist, and every ticket is branched from it. Create it (git branch %s <the branch to start from> && git push -u origin %s), or set git.integration_branch in %s to the branch pull requests go to",
			branch, branch, branch, layout.ConfigFile))
	case here:
		return warned(BranchUnaskedHere.With(facts), fmt.Sprintf("origin could not be asked for branch %q; it is here, and has to be on origin before a ticket is worked on", branch))
	default:
		return warned(BranchUnaskedMissing.With(facts), fmt.Sprintf("branch %q is not here, and origin could not be asked for it; it has to be on origin before a ticket is worked on", branch))
	}
}

// CheckGitHubRepo checks if a GitHub remote is accessible
func (p *PreflightChecker) CheckGitHubRepo() CheckResult {
	// Check if gh CLI is available (already verified earlier, but be safe)
	if _, err := exec.LookPath("gh"); err != nil {
		return warned(RepoNoGh.With(NoFacts{}), "gh CLI not available, skipping repo check")
	}

	cmd := p.command("gh", "repo", "view", "--json", "nameWithOwner", "-q", ".nameWithOwner")
	output, err := cmd.Output()
	if err != nil {
		return warned(RepoUnknown.With(NoFacts{}), "could not detect GitHub repo (offline or no remote configured)")
	}

	repoName := strings.TrimSpace(string(output))
	return passed(RepoFound.With(RepoFacts{Repo: repoName}), fmt.Sprintf("GitHub repo: %s", repoName))
}

// CheckRepoWritePermission verifies the authenticated gh identity can actually
// WRITE to the target repo. `gh auth status` only proves a token is logged in;
// the whole workflow (create issues, approve/merge PRs, move labels) needs write
// access, and a read-only token 403s on every one of those — passing preflight
// but then spinning the loop. This asks GitHub what the current identity can do
// and fails fast when it can't push.
func (p *PreflightChecker) CheckRepoWritePermission() CheckResult {
	if _, err := exec.LookPath("gh"); err != nil {
		return warned(WriteNoGh.With(NoFacts{}), "gh CLI not available, skipping")
	}

	// Resolve OWNER/REPO for the current directory.
	repoOut, err := p.command("gh", "repo", "view", "--json", "nameWithOwner", "-q", ".nameWithOwner").Output()
	repo := strings.TrimSpace(string(repoOut))
	if err != nil || repo == "" {
		return warned(WriteUnknownRepo.With(NoFacts{}), "could not detect repo (offline or no remote), skipping write-access check")
	}

	// Ask GitHub what the *current* identity may do on this repo.
	permOut, err := p.command("gh", "api", "repos/"+repo, "--jq", ".permissions.push").Output()
	if err != nil {
		return warned(WriteUnasked.With(RepoFacts{Repo: repo}), fmt.Sprintf("could not verify write access to %s (offline?), continuing", repo))
	}
	canPush := strings.TrimSpace(string(permOut)) == "true"

	// Best-effort: name the account so the fix is obvious; empty when gh
	// does not say.
	login := ""
	if out, uerr := p.command("gh", "api", "user", "--jq", ".login").Output(); uerr == nil {
		login = strings.TrimSpace(string(out))
	}

	return writePermissionResult(repo, canPush, login)
}

// writePermissionResult builds the CheckResult from resolved facts. Pure, so the
// pass/fail decision and the guidance message stay unit-testable. login is
// empty when gh did not say who it is logged in as.
func writePermissionResult(repo string, canPush bool, login string) CheckResult {
	facts := WriteFacts{Login: login, Repo: repo}
	who, collaborator := login, login
	if login == "" {
		who, collaborator = "the current gh account", "that account"
	}
	if canPush {
		return passed(WriteCan.With(facts), fmt.Sprintf("%s can write to %s", who, repo))
	}
	return failed(WriteReadOnly.With(facts), fmt.Sprintf(
		"%s has read-only access to %s. The workflow must create issues, approve/merge PRs and move labels — a read-only token passes auth but 403s on every state change and spins the loop. Fix: point GH_TOKEN at an account with write access (e.g. $env:GH_TOKEN = (gh auth token --user <writer>)), or add %s as a collaborator.",
		who, repo, collaborator))
}

// Config returns the loaded configuration
func (p *PreflightChecker) Config() *Config {
	return p.config
}

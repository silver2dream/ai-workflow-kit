package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	awkit "github.com/silver2dream/ai-workflow-kit"
	"github.com/silver2dream/ai-workflow-kit/internal/buildinfo"
	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/generate"
	"github.com/silver2dream/ai-workflow-kit/internal/install"
	"github.com/silver2dream/ai-workflow-kit/internal/layout"
	"github.com/silver2dream/ai-workflow-kit/internal/migrate"
	"github.com/silver2dream/ai-workflow-kit/internal/updatecheck"
	"github.com/silver2dream/ai-workflow-kit/internal/upgrade"
	"golang.org/x/term"
)

// ANSI color codes
var (
	colorReset  = "\033[0m"
	colorRed    = "\033[31m"
	colorGreen  = "\033[32m"
	colorYellow = "\033[33m"
	colorCyan   = "\033[36m"
	colorBold   = "\033[1m"
)

func init() {
	// Colours are for a person at a terminal: none on Windows, none when
	// NO_COLOR is set, and none when the output goes to a file or a pipe,
	// where the escape codes would be read as text.
	if runtime.GOOS == "windows" || os.Getenv("NO_COLOR") != "" || !term.IsTerminal(int(os.Stdout.Fd())) {
		colorReset = ""
		colorRed = ""
		colorGreen = ""
		colorYellow = ""
		colorCyan = ""
		colorBold = ""
	}
}

var presets = []PresetInfo{
	{Name: install.PresetGeneric, Description: "Any single repository; you set the build and test commands", Category: "single-repo"},
	{Name: install.PresetGodotGo, Description: "Go backend + Godot C# frontend, with a project skeleton (--scaffold)", Category: "monorepo"},
}

type PresetInfo struct {
	Name        string
	Description string
	Category    string // "single-repo" | "monorepo"
}

// noScaffoldForPreset reports that --scaffold was asked of a preset that has
// no project skeleton, and returns the exit code for a usage error.
func noScaffoldForPreset(preset string) int {
	errorf("The %s preset has no project skeleton, so --scaffold has nothing to write.\n", preset)
	fmt.Fprintf(os.Stderr, "Presets with a skeleton: %s\n", strings.Join(install.ScaffoldPresets(), ", "))
	return 2
}

// branchesFor names the branches a configuration written for the project in
// dir starts with. A configuration that is there and is being written over
// keeps its branches: they are the project's choice, not the preset's. A new
// one gets the branches found in the repository.
func branchesFor(dir string) install.Branches {
	if cfg, err := config.LoadFile(config.Path(dir)); err == nil && cfg.Git.IntegrationBranch != "" {
		return install.Branches{Integration: cfg.Git.IntegrationBranch, Release: cfg.Git.ReleaseBranch}
	}
	return install.DetectBranches(dir)
}

func availablePresetNames() string {
	names := make([]string, len(presets))
	for i, p := range presets {
		names[i] = p.Name
	}
	return strings.Join(names, ", ")
}

func main() {
	os.Exit(run())
}

func run() int {
	// Handle --version and -v at top level
	if len(os.Args) >= 2 {
		switch os.Args[1] {
		case "--version", "-v":
			fmt.Println(buildinfo.Version)
			return 0
		case "--help", "-h":
			usage()
			return 0
		}
	}

	if len(os.Args) < 2 {
		usage()
		return 2
	}

	switch os.Args[1] {
	case "version":
		fmt.Println(buildinfo.Version)
		warnUpdateAvailable()
		return 0
	case "check-update":
		return cmdCheckUpdate(os.Args[2:])
	case "init":
		return cmdInit(os.Args[2:])
	case "install":
		// Alias for init (backward compatibility)
		return cmdInit(os.Args[2:])
	case "uninstall":
		return cmdUninstall(os.Args[2:])
	case "upgrade":
		return cmdUpgrade(os.Args[2:])
	case "plan":
		return cmdPlan(os.Args[2:])
	case "gamedata":
		return cmdGamedata(os.Args[2:])
	case "ui":
		return cmdUI(os.Args[2:])
	case "detach":
		// How the workbench starts work that outlives it; not for a person.
		return cmdDetach(os.Args[2:])
	case "guard":
		// The hook that checks an agent's tool calls; not for a person.
		return cmdGuard(os.Args[2:])
	case "run", "kickoff":
		// kickoff is the former name of run.
		return cmdRun(os.Args[2:])
	case "validate":
		return cmdValidate(os.Args[2:])
	case "status":
		return cmdStatus(os.Args[2:])
	case "stop":
		return cmdStop(os.Args[2:])
	case "lane":
		return cmdLane(os.Args[2:])
	case "next":
		return cmdNext(os.Args[2:])
	case "check-result":
		return cmdCheckResult(os.Args[2:])
	case "dispatch-worker":
		return cmdDispatchWorker(os.Args[2:])
	case "run-issue":
		return cmdRunIssue(os.Args[2:])
	case "analyze-next":
		return cmdAnalyzeNext(os.Args[2:])
	case "reconcile":
		return cmdReconcile(os.Args[2:])
	case "stop-workflow":
		return cmdStopWorkflow(os.Args[2:])
	case "prepare-review":
		return cmdPrepareReview(os.Args[2:])
	case "submit-review":
		return cmdSubmitReview(os.Args[2:])
	case "create-task":
		return cmdCreateTask(os.Args[2:])
	case "jittest":
		return cmdJiTTest(os.Args[2:])
	case "doctor":
		return cmdDoctor(os.Args[2:])
	case "reset":
		return cmdReset(os.Args[2:])
	case "generate":
		return cmdGenerate(os.Args[2:])
	case "settings":
		return cmdSettings(os.Args[2:])
	case "list-presets":
		return cmdListPresets()
	case "completion":
		return cmdCompletion(os.Args[2:])
	case "hooks":
		return cmdHooks(os.Args[2:])
	case "events":
		return cmdEvents(os.Args[2:])
	case "feedback-stats":
		return cmdFeedbackStats(os.Args[2:])
	case "evaluate":
		return cmdEvaluate(os.Args[2:])
	case "lessons":
		return cmdLessons(os.Args[2:])
	case "image":
		return cmdImage(os.Args[2:])
	case "classifier":
		return cmdClassifier(os.Args[2:])
	case "moderation":
		return cmdModeration(os.Args[2:])
	case "verdicts":
		return cmdVerdicts(os.Args[2:])
	case "provider":
		return cmdProvider(os.Args[2:])
	case "login":
		return cmdLogin(os.Args[2:])
	case "context-snapshot":
		return cmdContextSnapshot(os.Args[2:])
	case "help":
		if len(os.Args) >= 3 {
			if os.Args[2] == "--all" || os.Args[2] == "-a" || os.Args[2] == "all" {
				usageAll()
				return 0
			}
			return cmdHelp(os.Args[2])
		}
		usage()
		return 0
	default:
		errorf("Unknown command: %s\n\n", os.Args[1])
		usage()
		return 2
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `awkit - AI Workflow Kit

A ticket is a GitHub issue. awkit hands each one to an implementer, has the pull
request reviewed, and merges what passes.

Usage:
  awkit <command> [options]

Set up:
  init         Set a project up for AWK (--preset godot-go for a Go backend
               and a Godot C# frontend)
  doctor       Check everything a run needs, and say how to fix what is missing
  generate     Write the guides and the CI workflows again from the configuration
  validate     Check the configuration, and name the keys in it nothing reads

Work:
  ui           Open the workbench: follow the work in a browser
  plan         Plan with the council: a brief becomes documents, decisions
               and a list of tickets for you to approve
  create-task  Add one ticket by hand
  run          Work through the open tickets (--issue N for one ticket only)
  status       Where the work is: the run, every ticket, what to do next
  stop         Ask the run that is going to stop

Look into what happened:
  events       What a run did, step by step
  lessons      What the reviews taught the implementer

Keep up:
  upgrade      Bring a project's kit files up to this version of awkit
  reset        Clear what earlier runs left behind
  uninstall    Take AWK out of a project

The first time:
  awkit init
  git add -A && git commit -m "[chore] set up awkit"
  awkit image build && awkit doctor
  awkit plan "a daily login reward that grows over seven days"
  awkit run

'awkit help <command>' says more about one command.
'awkit help --all' lists every command, the ones the workflow runs included.
`)
}

// usageAll lists every command there is: the ones a person runs, the ones
// the Principal and its agents run, and the ones about the CLI itself.
func usageAll() {
	fmt.Fprint(os.Stderr, `awkit - AI Workflow Kit: every command

Usage:
  awkit <command> [options]

Set up a project:
  init          Set a project up for AWK
  doctor        Check everything a run needs, and what earlier runs left behind
  upgrade       Bring a project's kit files up to this version of awkit
  uninstall     Take AWK out of a project
  generate      Write the guides and the CI workflows again from the configuration
  validate      Check the configuration, and name the keys in it nothing reads
  settings      Change the roster or the configuration through a pull request,
                as the workbench does
  list-presets  Show the presets init knows

Run the workflow:
  ui            Open the workbench in your browser: follow the work
                and see everything, without the terminal
  plan          Plan with the council: a brief becomes documents, decisions
                and a list of tickets for you to approve
  gamedata      Check the game data (Luban tables and text), and show it for
                review
  create-task   Add one ticket by hand
  run           Work through the open tickets (--issue N for one ticket only)
  status        Where the work is: the run, every ticket, what to do next
  stop          Ask the run that is going to stop
  lane          Tell the engine what to do with a ticket: approve, pause, order
  next          Suggest what to do next from local files only
  reset         Clear what earlier runs left behind
  image         The image the agents run in, in container mode: show, build
  classifier    What reads the text the agents are given, after the injection
                rules: show, try it on a text, measure it
  moderation    What reads the product's content a change adds, and what a run
                writes to GitHub: show, try it on a text
  login         Which logins of this computer's agent CLIs container mode borrows
  provider      The providers one-shot questions may go to: show, try one

Look into what happened:
  events          What a run did, step by step
  verdicts        What the guardrails found, of every run; let a piece through
  feedback-stats  How often reviews turned work back, and for what
  lessons         What the reviews taught the implementer (list/stats/add/distill/promote)
  evaluate        Run the evaluation gates (--offline, --strict)
  hooks           The commands the workflow runs at its lifecycle points

What the workflow itself runs (the Principal and its agents call these):
  analyze-next     Decide the next step of the loop
  dispatch-worker  Hand a ticket to a Worker and wait for it
  check-result     Read what a Worker left for a ticket
  run-issue        Be the Worker of one ticket
  prepare-review   Collect what a review needs
  submit-review    Hand in a review; merge when it passes
  jittest          Run the tests generated for a pull request
  stop-workflow    End the run with a reason and write its report
  reconcile        Put back what a failed step left out of place
  context-snapshot Print a summary of the run's state

The CLI itself:
  check-update  See whether a newer awkit is out
  completion    Print a shell completion script
  version       Show the version
  help          Show help ('awkit help <command>')
`)
}

// Helper functions for colored output
func success(format string, args ...interface{}) {
	fmt.Printf("%s✓%s %s", colorGreen, colorReset, fmt.Sprintf(format, args...))
}

func warn(format string, args ...interface{}) {
	fmt.Fprintf(os.Stderr, "%s⚠%s %s", colorYellow, colorReset, fmt.Sprintf(format, args...))
}

func errorf(format string, args ...interface{}) {
	fmt.Fprintf(os.Stderr, "%sError:%s %s", colorRed, colorReset, fmt.Sprintf(format, args...))
}

func info(format string, args ...interface{}) {
	fmt.Printf("%s", fmt.Sprintf(format, args...))
}

func bold(s string) string {
	return colorBold + s + colorReset
}

func cyan(s string) string {
	return colorCyan + s + colorReset
}

func green(s string) string {
	return colorGreen + s + colorReset
}

func yellow(s string) string {
	return colorYellow + s + colorReset
}

func cmdHelp(command string) int {
	switch command {
	case "init", "install":
		usageInit()
	case "upgrade":
		usageUpgrade()
	case "uninstall":
		usageUninstall()
	case "plan":
		usagePlan()
	case "run", "kickoff":
		usageRun()
	case "validate":
		usageValidate()
	case "status":
		usageStatus()
	case "stop":
		usageStop()
	case "lane":
		usageLane()
	case "next":
		usageNext()
	case "check-result":
		usageCheckResult()
	case "dispatch-worker":
		usageDispatchWorker()
	case "run-issue":
		usageRunIssue()
	case "analyze-next":
		usageAnalyzeNext()
	case "reconcile":
		usageReconcile()
	case "stop-workflow":
		usageStopWorkflow()
	case "prepare-review":
		usagePrepareReview()
	case "submit-review":
		usageSubmitReview()
	case "create-task":
		usageCreateTask()
	case "jittest":
		usageJiTTest()
	case "doctor":
		usageDoctor()
	case "reset":
		usageReset()
	case "evaluate":
		usageEvaluate()
	case "lessons":
		usageLessons()
	case "image":
		usageImage()
	case "classifier":
		usageClassifier()
	case "moderation":
		usageModeration()
	case "verdicts":
		usageVerdicts()
	case "provider":
		usageProvider()
	case "login":
		usageLogin()
	case "generate":
		usageGenerate()
	case "settings":
		usageSettings()
	case "list-presets":
		fmt.Println("Show available project presets with descriptions.")
		fmt.Println("\nUsage: awkit list-presets")
	case "check-update":
		usageCheckUpdate()
	case "completion":
		usageCompletion()
	case "hooks":
		usageHooks()
	case "events":
		usageEvents()
	case "feedback-stats":
		usageFeedbackStats()
	case "gamedata":
		usageGamedata()
	case "ui":
		usageUI()
	case "context-snapshot":
		usageContextSnapshot()
	case "version":
		fmt.Println("Show the awkit version.")
	default:
		errorf("Unknown command: %s\n", command)
		return 2
	}
	return 0
}

func usageInit() {
	fmt.Fprintf(os.Stderr, `Initialize AWK in a project

Usage:
  awkit init [project_path] [options]

Arguments:
  project_path    Path to the project (default: current directory)

At a terminal, init asks what the options below leave open: what the project
is built with, who writes the code, where pull requests go, and what is
already decided about how each part is built. The answers go into the
configuration and into the rules the project starts with (.claude/rules/),
which are the project's own from then on. An option answers its question;
--yes takes the default for every question that is left.

Options:
  --preset        What the project is built with (%s) [default: generic]
  --scaffold      Write the preset's project skeleton
  --implementer   Who writes the code: %s [default: codex, or claude-code
                  where only claude is installed]
  --contract      Where the contract between the repos is defined (for instance
                  backend/api/proto/); it is named in the rules
  --decided       <repo>=<what is decided about how it is built>, in your words;
                  it goes into that repo's rules as your decision. Once per repo
  --yes, -y       Ask nothing
  --force         Overwrite all existing kit files, the CI workflows the project took
                  over, and scaffold files if --scaffold
  --force-config  Overwrite only the configuration (apply preset to existing project)
  --dry-run       Show what would be done without making changes
  --no-generate   Skip the generated files (CLAUDE.md, AGENTS.md, CI workflows)
  --project-name  Override project name in config

Examples:
  awkit init
  awkit init --preset godot-go --scaffold
  awkit init --preset godot-go --decided backend="PostgreSQL, gRPC" --yes
  awkit init /path/to/project --force
  awkit init --preset godot-go --force-config  # Apply preset to existing project
  awkit init --dry-run

Run 'awkit list-presets' to see available presets.
`, availablePresetNames(), strings.Join(install.WorkerBackends, " or "))
}

func usageUpgrade() {
	fmt.Fprint(os.Stderr, `Upgrade AWK kit files in a project

This command updates the kit's rules, skills and agents while preserving
your configuration by default.

The CI workflows awkit generated follow the new kit. A workflow the project
wrote or took over is left alone, apart from an old ci.yml losing the
deprecated awk job; no workflow is added.

Usage:
  awkit upgrade [project_path] [options]

Arguments:
  project_path    Path to the project (default: current directory)

Options:
  --scaffold      Supplement scaffold files for a preset (requires --preset)
  --preset        Preset to use for scaffold (required with --scaffold)
  --force-config  Overwrite `+layout.ConfigFile+` using the preset (requires --preset)
  --force         Overwrite scaffold files (only affects scaffold, not kit files)
  --dry-run       Show what would be updated without making changes
  --no-generate   Skip running awkit generate after upgrade
  --no-commit     Skip auto-commit of upgrade changes

Examples:
  awkit upgrade
  awkit upgrade /path/to/project
  awkit upgrade --dry-run
  awkit upgrade --scaffold --preset godot-go
  awkit upgrade --scaffold --preset godot-go --force
  awkit upgrade --no-commit  # Manual commit control
`)
}

func usageUninstall() {
	fmt.Fprint(os.Stderr, `Remove AWK from a project

Usage:
  awkit uninstall [project_path] [options]

Arguments:
  project_path    Path to the project (default: current directory)

Options:
  --dry-run       Show what would be removed without making changes
  --keep-config   Keep `+layout.ConfigFile+` and `+layout.RosterFile+`

Removes what awkit installed: the kit's rules, skills and subagents under
.claude/, the subagents generated from the configuration, what runs left
behind (`+layout.StateDir+`/, .worktrees/), and the configuration and roster.
What else the project keeps under .claude/ stays, and so do CLAUDE.md and
AGENTS.md.

Examples:
  awkit uninstall
  awkit uninstall /path/to/project
  awkit uninstall --dry-run
`)
}

func usageCheckUpdate() {
	fmt.Fprint(os.Stderr, `Check for awkit CLI updates

Usage:
  awkit check-update [options]

Options:
  --repo      GitHub repo to check (owner/name)
  --quiet     Only print if update is available
  --json      Output as JSON
  --no-cache  Skip cache and fetch latest

Examples:
  awkit check-update
  awkit check-update --json
`)
}

func usageCompletion() {
	fmt.Fprint(os.Stderr, `Generate shell completion script

Usage:
  awkit completion <shell>

Supported shells:
  bash    Bash completion
  zsh     Zsh completion
  fish    Fish completion

Examples:
  # Bash
  awkit completion bash > /etc/bash_completion.d/awkit
  
  # Zsh
  awkit completion zsh > "${fpath[1]}/_awkit"
  
  # Fish
  awkit completion fish > ~/.config/fish/completions/awkit.fish
`)
}

func cmdInit(args []string) int {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.Usage = usageInit

	preset := fs.String("preset", "generic", "")
	scaffold := fs.Bool("scaffold", false, "")
	noGenerate := fs.Bool("no-generate", false, "")
	force := fs.Bool("force", false, "")
	forceConfig := fs.Bool("force-config", false, "")
	dryRun := fs.Bool("dry-run", false, "")
	projectName := fs.String("project-name", "", "")
	// Who writes the code. --worker is the name the option had while the
	// Worker wrote the tickets; it is still taken.
	worker := fs.String("implementer", "", "")
	workerBefore := fs.String("worker", "", "")
	contract := fs.String("contract", "", "")
	decided := decidedFlag{}
	fs.Var(decided, "decided", "")
	yes := fs.Bool("yes", false, "")
	yesShort := fs.Bool("y", false, "")
	showHelp := fs.Bool("help", false, "")
	showHelpShort := fs.Bool("h", false, "")

	// Reorder args to put flags before positional arguments
	// This is needed because flag.Parse stops at the first non-flag argument
	takesValue := map[string]bool{"preset": true, "project-name": true, "implementer": true, "worker": true, "contract": true, "decided": true}
	var flags []string
	var positional []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if strings.HasPrefix(arg, "-") {
			flags = append(flags, arg)
			// A flag that takes a value takes the next argument, unless the
			// value is written into the flag itself (--preset=godot-go).
			if i+1 < len(args) && !strings.Contains(arg, "=") && takesValue[strings.TrimLeft(arg, "-")] {
				i++
				flags = append(flags, args[i])
			}
		} else {
			positional = append(positional, arg)
		}
	}
	reorderedArgs := append(flags, positional...)

	if err := fs.Parse(reorderedArgs); err != nil {
		return 2
	}

	if *showHelp || *showHelpShort {
		usageInit()
		return 0
	}

	// Default to current directory if no path provided
	targetDir := "."
	if fs.NArg() >= 1 {
		targetDir = fs.Arg(0)
	}

	// Validate preset
	validPreset := false
	for _, p := range presets {
		if p.Name == *preset {
			validPreset = true
			break
		}
	}
	if !validPreset {
		errorf("Unknown preset %q\n", *preset)
		fmt.Fprintf(os.Stderr, "Available presets: %s\n", availablePresetNames())
		fmt.Fprintf(os.Stderr, "\nRun 'awkit list-presets' for details.\n")
		return 2
	}
	if *scaffold && !install.HasScaffold(*preset) {
		return noScaffoldForPreset(*preset)
	}
	if *worker == "" {
		*worker = *workerBefore
	}
	if *worker != "" && !slices.Contains(install.WorkerBackends, *worker) {
		errorf("Unknown implementer %q\n", *worker)
		fmt.Fprintf(os.Stderr, "The implementer is one of: %s\n", strings.Join(install.WorkerBackends, ", "))
		return 2
	}

	// Resolve target for display
	displayTarget := targetDir
	if targetDir == "." || targetDir == "./" {
		if cwd, err := os.Getwd(); err == nil {
			displayTarget = cwd
		}
	}

	// What the project is set up from: the flags, and what the repository and
	// this machine say where a flag says nothing.
	given := initGiven{Scaffold: *scaffold, Worker: *worker != "", Decided: map[string]bool{}}
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "preset":
			given.Preset = true
		case "contract":
			given.Contract = true
		}
	})
	for name := range decided {
		given.Decided[name] = true
	}
	given.OwnRules = install.HasOwnRules(targetDir)
	choices := initChoices{
		Preset:   *preset,
		Scaffold: *scaffold,
		Worker:   *worker,
		Branches: branchesFor(targetDir),
		Answers:  install.Answers{Contract: *contract, Decided: decided},
	}
	if choices.Worker == "" {
		choices.Worker = defaultWorker()
	}

	// A project an earlier awkit set up keeps its files elsewhere. Setting it
	// up again next to them would leave it with two of everything.
	if _, err := os.Stat(layout.In(targetDir, layout.OldConfigFile)); err == nil {
		errorf("%s was set up by an earlier awkit: its files are where that one kept them (%s)\n", displayTarget, layout.OldConfigFile)
		fmt.Fprintln(os.Stderr, "Run 'awkit upgrade' there to move them. It keeps the project's configuration, rules and skills.")
		return 1
	}

	// A person at the terminal is asked what the flags left open. There is
	// nothing to ask where the answers have nowhere to go: a project that
	// keeps the configuration it has gets no new rules either.
	_, configErr := os.Stat(config.Path(targetDir))
	writesConfig := configErr != nil || *force || *forceConfig
	if writesConfig && !*yes && !*yesShort && !*dryRun && initAtTerminal() {
		choices = askInit(initInput, os.Stdout, targetDir, displayTarget, choices, given)
	}
	if err := checkDecided(choices.Preset, choices.Answers.Decided); err != nil {
		errorf("%v\n", err)
		return 2
	}
	*preset, *scaffold = choices.Preset, choices.Scaffold

	if *dryRun {
		fmt.Println("")
		fmt.Printf("%s[DRY RUN]%s Would initialize AWK:\n", colorYellow, colorReset)
		fmt.Printf("  Target:  %s\n", cyan(displayTarget))
		fmt.Printf("  Preset:  %s\n", cyan(*preset))
		if *force {
			fmt.Printf("  Mode:    %s\n", cyan("force (overwrite all)"))
		} else if *forceConfig {
			fmt.Printf("  Mode:    %s\n", cyan("force-config (overwrite config only)"))
		}
		if *scaffold {
			fmt.Printf("  Scaffold: %s\n", cyan("yes"))
		}
		fmt.Println("")

		fmt.Println(bold("AWK Kit files:"))
		fmt.Println("  " + layout.ConfigFile)
		fmt.Println("  " + layout.RosterFile)
		fmt.Println("  " + layout.KitRulesDir + "/")
		for _, rule := range install.StarterRules(*preset) {
			fmt.Println("  " + layout.RulesDir + "/" + rule + ".md (a rule the project starts with; its own from then on)")
		}
		fmt.Println("  " + layout.SkillsDir + "/")
		fmt.Println("  " + layout.AgentsDir + "/")
		fmt.Println("  " + layout.StateDir + "/ (what a run leaves behind, gitignored)")
		fmt.Println("  .worktrees/ (gitignored)")
		fmt.Println("  .github/workflows/ (a CI workflow per repo that has build or test commands)")
		fmt.Println("  .gitignore (append AWK entries)")
		fmt.Println("  .gitattributes (if missing)")

		// Scaffold dry-run
		if *scaffold {
			resolvedProjectName := *projectName
			if resolvedProjectName == "" {
				resolvedProjectName = displayTarget
				if resolvedProjectName == "." || resolvedProjectName == "./" {
					if cwd, err := os.Getwd(); err == nil {
						resolvedProjectName = cwd
					}
				}
				resolvedProjectName = filepath.Base(resolvedProjectName)
			}

			scaffoldResult, _ := install.Scaffold(displayTarget, install.ScaffoldOptions{
				Preset:      *preset,
				TargetDir:   displayTarget,
				ProjectName: resolvedProjectName,
				Force:       *force,
				DryRun:      true,
			})

			fmt.Println("")
			fmt.Println(bold("Scaffold files:"))
			for _, f := range scaffoldResult.Created {
				fmt.Printf("  %s\n", f)
			}
			if len(scaffoldResult.Skipped) > 0 {
				fmt.Println("")
				fmt.Println(bold("Skipped (exists):"))
				for _, f := range scaffoldResult.Skipped {
					fmt.Printf("  %s\n", f)
				}
				fmt.Println("")
				warn("%d files would be skipped. Use --force to overwrite.\n", len(scaffoldResult.Skipped))
			}
		}

		fmt.Println("")
		success("Dry run complete. No changes made.\n")
		return 0
	}

	// A CI workflow for every repo that has commands to run. One the project
	// took over is left alone unless --force.
	ciPolicy := generate.CISync
	if *force {
		ciPolicy = generate.CIRewrite
	}
	result, err := install.Install(awkit.KitFS, targetDir, install.Options{
		Preset:      *preset,
		ProjectName: *projectName,
		Force:       *force,
		ForceConfig: *forceConfig,
		Branches:    choices.Branches,
		Worker:      choices.Worker,
		Answers:     choices.Answers,
		NoGenerate:  *noGenerate,
		CI:          ciPolicy,
		Scaffold:    *scaffold,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "")
		errorf("%v\n", err)
		fmt.Fprintln(os.Stderr, "")
		fmt.Fprintln(os.Stderr, "Troubleshooting:")
		fmt.Fprintln(os.Stderr, "  - Ensure the target directory exists")
		fmt.Fprintln(os.Stderr, "  - Use --force to overwrite existing files")
		fmt.Fprintln(os.Stderr, "  - Check write permissions")
		return 1
	}

	summary := collectInitSummary(targetDir, *preset, result)
	summary.PresetNamed = given.Preset
	printInitSummary(os.Stdout, summary)

	warnUpdateAvailable()
	return 0
}

func cmdUpgrade(args []string) int {
	fs := flag.NewFlagSet("upgrade", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.Usage = usageUpgrade

	scaffold := fs.Bool("scaffold", false, "")
	preset := fs.String("preset", "", "")
	forceConfig := fs.Bool("force-config", false, "")
	force := fs.Bool("force", false, "")
	dryRun := fs.Bool("dry-run", false, "")
	noGenerate := fs.Bool("no-generate", false, "")
	noCommit := fs.Bool("no-commit", false, "")
	skipMigrate := fs.Bool("skip-migrate", false, "")
	showHelp := fs.Bool("help", false, "")
	showHelpShort := fs.Bool("h", false, "")

	// Reorder args to put flags before positional arguments
	var flags []string
	var positional []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if strings.HasPrefix(arg, "-") {
			flags = append(flags, arg)
			// Check if this flag takes a value
			if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") && strings.Contains(arg, "=") == false {
				if arg == "--preset" {
					i++
					flags = append(flags, args[i])
				}
			}
		} else {
			positional = append(positional, arg)
		}
	}
	reorderedArgs := append(flags, positional...)

	if err := fs.Parse(reorderedArgs); err != nil {
		return 2
	}

	if *showHelp || *showHelpShort {
		usageUpgrade()
		return 0
	}

	// Validate: --scaffold requires --preset
	if *scaffold && *preset == "" {
		errorf("--preset required for upgrade --scaffold\n")
		fmt.Fprintln(os.Stderr, "")
		fmt.Fprintln(os.Stderr, "Usage: awkit upgrade --scaffold --preset <name>")
		fmt.Fprintln(os.Stderr, "")
		fmt.Fprintln(os.Stderr, "Run 'awkit list-presets' to see available presets.")
		return 2
	}

	// Validate: --force-config requires --preset
	if *forceConfig && *preset == "" {
		errorf("--preset required for upgrade --force-config\n")
		fmt.Fprintln(os.Stderr, "")
		fmt.Fprintln(os.Stderr, "Usage: awkit upgrade --force-config --preset <name>")
		fmt.Fprintln(os.Stderr, "")
		fmt.Fprintln(os.Stderr, "Run 'awkit list-presets' to see available presets.")
		return 2
	}

	// Validate preset if provided
	if *preset != "" {
		validPreset := false
		for _, p := range presets {
			if p.Name == *preset {
				validPreset = true
				break
			}
		}
		if !validPreset {
			errorf("Unknown preset %q\n", *preset)
			fmt.Fprintf(os.Stderr, "Available presets: %s\n", availablePresetNames())
			fmt.Fprintf(os.Stderr, "\nRun 'awkit list-presets' for details.\n")
			return 2
		}
		if *scaffold && !install.HasScaffold(*preset) {
			return noScaffoldForPreset(*preset)
		}
	}

	// Default to current directory
	targetDir := "."
	if fs.NArg() >= 1 {
		targetDir = fs.Arg(0)
	}

	// Resolve target for display
	displayTarget := targetDir
	if targetDir == "." || targetDir == "./" {
		if cwd, err := os.Getwd(); err == nil {
			displayTarget = cwd
		}
	}

	// Check if AWK is installed
	aiDir := targetDir + "/.ai"
	if _, err := os.Stat(aiDir); os.IsNotExist(err) {
		errorf("AWK is not installed in %s\n", displayTarget)
		fmt.Fprintln(os.Stderr, "Run 'awkit init' first to initialize AWK.")
		return 1
	}

	fmt.Println("")
	if *dryRun {
		fmt.Printf("%s[DRY RUN]%s Would upgrade AWK:\n", colorYellow, colorReset)
	} else {
		fmt.Println("Upgrading AWK...")
	}
	fmt.Printf("  Target: %s\n", cyan(displayTarget))
	if *scaffold {
		fmt.Printf("  Scaffold: %s (preset: %s)\n", cyan("yes"), cyan(*preset))
	}
	fmt.Println("")

	if *dryRun {
		if migrate.UsesOldLayout(targetDir) {
			steps, err := migrate.MoveLayout(targetDir, true)
			fmt.Println("Would move the project's files to where awkit keeps them now:")
			for _, step := range steps {
				fmt.Printf("  %s\n", step)
			}
			fmt.Println("")
			if err != nil {
				errorf("%v\n", err)
				return 1
			}
		}
		fmt.Println("Would update:")
		fmt.Println("  " + layout.KitRulesDir + "/")
		fmt.Println("  " + layout.SkillsDir + "/ (the kit's skills)")
		fmt.Println("  " + layout.AgentsDir + "/ (the kit's subagents)")
		fmt.Println("  .github/workflows/ (the workflows awkit generated; an old ci.yml loses the awk job)")
		fmt.Println("")
		if *forceConfig {
			fmt.Println("Would overwrite:")
			fmt.Printf("  "+layout.ConfigFile+" (preset: %s)\n", *preset)
		} else {
			fmt.Println("Would preserve:")
			fmt.Println("  " + layout.ConfigFile)
		}
		fmt.Println("  what else the project keeps under .claude/ (its own rules, skills, subagents, settings)")

		// Scaffold dry-run
		if *scaffold {
			projectName := filepath.Base(displayTarget)
			scaffoldResult, _ := install.Scaffold(displayTarget, install.ScaffoldOptions{
				Preset:      *preset,
				TargetDir:   displayTarget,
				ProjectName: projectName,
				Force:       *force,
				DryRun:      true,
			})

			fmt.Println("")
			fmt.Println(bold("Scaffold files:"))
			for _, f := range scaffoldResult.Created {
				fmt.Printf("  %s\n", f)
			}
			if len(scaffoldResult.Skipped) > 0 {
				fmt.Println("")
				fmt.Println(bold("Skipped (exists):"))
				for _, f := range scaffoldResult.Skipped {
					fmt.Printf("  %s\n", f)
				}
				fmt.Println("")
				warn("%d files would be skipped. Use --force to overwrite.\n", len(scaffoldResult.Skipped))
			}
		}

		// Check permissions (dry-run)
		permResult := upgrade.UpgradePermissions(targetDir, true)
		if !permResult.Skipped {
			fmt.Println("")
			fmt.Println(bold("Permissions:"))
			fmt.Printf("  %s\n", permResult.Message)
		}

		// Check agents (dry-run)
		agentsResult := upgrade.UpgradeAgents(targetDir, true)
		if !agentsResult.Skipped {
			fmt.Println("")
			fmt.Println(bold("Agents:"))
			fmt.Printf("  %s\n", agentsResult.Message)
		}

		// Check config migrations (dry-run)
		if !*skipMigrate && !*forceConfig {
			configPath := config.Path(targetDir)
			if _, err := os.Stat(configPath); err != nil {
				configPath = layout.In(targetDir, layout.OldConfigFile) // not moved yet: this is a dry run
			}
			if _, err := os.Stat(configPath); err == nil {
				migrations, _ := migrate.Run(configPath, true)
				if len(migrations) > 0 {
					fmt.Println("")
					fmt.Println(bold("Config migrations (would apply):"))
					for _, m := range migrations {
						fmt.Printf("  %s → %s: %s\n", m.FromVersion, m.ToVersion, m.Description)
					}
				}
			}
		}

		fmt.Println("")
		success("Dry run complete. No changes made.\n")
		return 0
	}

	// A project of an earlier awkit keeps its files elsewhere. They are moved
	// first, so that the kit is installed next to what is the project's own.
	if migrate.UsesOldLayout(targetDir) {
		install.CleanupDeprecatedFiles(targetDir)
		steps, moveErr := migrate.MoveLayout(targetDir, false)
		if len(steps) > 0 {
			fmt.Println(bold("Moved to where awkit keeps a project's files now:"))
			for _, step := range steps {
				fmt.Printf("  %s\n", step)
			}
			fmt.Println("")
		}
		if moveErr != nil {
			errorf("%v\n", moveErr)
			return 1
		}
	}

	// Upgrade: the kit's files are written over. The configuration is kept unless --force-config is given.
	result, err := install.Install(awkit.KitFS, targetDir, install.Options{
		Preset:      *preset,
		Force:       true, // Overwrite kit files
		ForceConfig: *forceConfig,
		SkipConfig:  !*forceConfig, // the configuration is kept by default
		Branches:    branchesFor(targetDir),
		NoGenerate:  *noGenerate,
		// The workflows awkit owns follow the new kit; none is added, and one
		// the project took over is left alone.
		CI: generate.CIRefresh,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "")
		errorf("%v\n", err)
		return 1
	}

	fmt.Println("")
	success("AWK upgraded successfully!\n")

	if result != nil && result.ConfigSkipped {
		fmt.Println("")
		info("  Config preserved: " + layout.ConfigFile + "\n")
	} else if *forceConfig {
		fmt.Println("")
		info("  Config overwritten: " + layout.ConfigFile + "\n")
	}

	if result != nil && result.GenerateError != nil {
		fmt.Println("")
		warn("CLAUDE.md, AGENTS.md and the CI workflows were not regenerated: %v\n", result.GenerateError)
		fmt.Println("  Fix " + layout.ConfigFile + ", then run awkit generate.")
	}
	if result != nil {
		for _, warning := range result.GenerateWarnings {
			warn("%s\n", warning)
		}
	}

	// Upgrade permissions in settings.local.json
	permResult := upgrade.UpgradePermissions(targetDir, *dryRun)
	if !permResult.Skipped {
		fmt.Println("")
		if permResult.Success {
			success("Permissions upgraded: %s\n", permResult.Message)
		} else {
			warn("Permissions upgrade: %s\n", permResult.Message)
		}
	}

	// Upgrade agents in .claude/agents/
	agentsResult := upgrade.UpgradeAgents(targetDir, *dryRun)
	if !agentsResult.Skipped {
		fmt.Println("")
		if agentsResult.Success {
			success("Agents installed: %s\n", agentsResult.Message)
		} else {
			warn("Agents install: %s\n", agentsResult.Message)
		}
	}

	// Run config migrations (unless --skip-migrate or --force-config)
	if !*skipMigrate && !*forceConfig {
		configPath := config.Path(targetDir)
		if _, err := os.Stat(configPath); err == nil {
			migrations, migrateErr := migrate.Run(configPath, *dryRun)
			if migrateErr != nil {
				fmt.Println("")
				warn("Config migration failed: %v\n", migrateErr)
			} else if len(migrations) > 0 {
				fmt.Println("")
				if *dryRun {
					fmt.Println(bold("Config migrations (would apply):"))
				} else {
					success("Config migrated:\n")
				}
				for _, m := range migrations {
					fmt.Printf("  %s → %s: %s\n", m.FromVersion, m.ToVersion, m.Description)
				}
			}
		}
	}

	// Handle scaffold for upgrade (BEFORE auto-commit so scaffold files are included)
	var extraCommitPaths []string
	if result != nil {
		extraCommitPaths = append(extraCommitPaths, projectWorkflowPaths(targetDir, result.CIWritten, result.CIRemoved)...)
	}
	if *scaffold {
		projectName := filepath.Base(displayTarget)
		scaffoldResult, scaffoldErr := install.Scaffold(displayTarget, install.ScaffoldOptions{
			Preset:      *preset,
			TargetDir:   displayTarget,
			ProjectName: projectName,
			Force:       *force,
			DryRun:      false,
		})

		if scaffoldResult != nil {
			if len(scaffoldResult.Created) > 0 {
				fmt.Println("")
				fmt.Println(bold("Scaffold files created:"))
				for _, f := range scaffoldResult.Created {
					fmt.Printf("  %s\n", f)
				}
				// Collect relative paths for auto-commit
				for _, f := range scaffoldResult.Created {
					if rel, err := filepath.Rel(displayTarget, f); err == nil {
						extraCommitPaths = append(extraCommitPaths, rel)
					}
				}
			}
			if len(scaffoldResult.Skipped) > 0 {
				fmt.Println("")
				warn("Scaffold files skipped (already exist):\n")
				for _, f := range scaffoldResult.Skipped {
					fmt.Printf("  %s\n", f)
				}
			}
			if len(scaffoldResult.Failed) > 0 {
				fmt.Println("")
				errorf("Scaffold files failed:\n")
				for i, f := range scaffoldResult.Failed {
					fmt.Printf("  %s: %v\n", f, scaffoldResult.Errors[i])
				}
			}
		}

		if scaffoldErr != nil {
			fmt.Println("")
			warn("Scaffold completed with errors: %v\n", scaffoldErr)
		}
	}

	// Auto-commit upgrade changes (unless --no-commit)
	if !*noCommit && !*dryRun {
		if err := autoCommitUpgrade(targetDir, extraCommitPaths); err != nil {
			fmt.Println("")
			warn("Failed to auto-commit changes: %v\n", err)
			fmt.Println("")
			fmt.Println("Please commit manually:")
			fmt.Printf("  %s\n", cyan("git add .ai/ .claude/ CLAUDE.md AGENTS.md .gitignore .gitattributes"))
			fmt.Printf("  %s\n", cyan(`git commit -m "[chore] upgrade awkit"`))
		} else {
			fmt.Println("")
			success("Changes committed automatically\n")
			fmt.Printf("  Commit message: %s\n", cyan("[chore] upgrade awkit"))
		}
	}

	fmt.Println("")
	fmt.Println(bold("Next steps:"))
	fmt.Printf("  %s\n", cyan("awkit run"))
	fmt.Println("")

	warnUpdateAvailable()
	return 0
}

// projectWorkflowPaths are the workflow files in the project's own
// .github/workflows, relative to the project. A submodule's workflow belongs
// to another repository and cannot go into the project's commit.
func projectWorkflowPaths(targetDir string, fileLists ...[]string) []string {
	// Both sides as full paths: the project may be named as ".", and the
	// files are reported by their full path.
	workflowDir := filepath.Join(targetDir, ".github", "workflows")
	if abs, err := filepath.Abs(workflowDir); err == nil {
		workflowDir = abs
	}
	var paths []string
	for _, files := range fileLists {
		for _, file := range files {
			if abs, err := filepath.Abs(file); err == nil {
				file = abs
			}
			if filepath.Dir(file) != workflowDir {
				continue
			}
			paths = append(paths, filepath.ToSlash(filepath.Join(".github", "workflows", filepath.Base(file))))
		}
	}
	return paths
}

// autoCommitUpgrade attempts to automatically commit upgrade changes.
// extraPaths are additional paths (e.g. scaffold files) to include in the commit.
func autoCommitUpgrade(targetDir string, extraPaths []string) error {
	// Check if git is available
	gitPath, err := exec.LookPath("git")
	if err != nil {
		return fmt.Errorf("git not found in PATH")
	}

	// Check if we're in a git repository
	checkCmd := exec.Command(gitPath, "rev-parse", "--git-dir")
	checkCmd.Dir = targetDir
	if err := checkCmd.Run(); err != nil {
		return fmt.Errorf("not a git repository")
	}

	// What an upgrade writes or moves, and any extra paths (scaffold files,
	// CI workflows). The ignore file is one of them: its awkit section follows
	// where a run's files are. So is the attributes file, which an install
	// writes where there is none.
	addArgs := []string{"add", ".ai/", ".claude/", "CLAUDE.md", "AGENTS.md", ".gitignore", ".gitattributes"}
	addArgs = append(addArgs, extraPaths...)
	addCmd := exec.Command(gitPath, addArgs...)
	addCmd.Dir = targetDir
	if err := addCmd.Run(); err != nil {
		return fmt.Errorf("git add failed: %w", err)
	}

	// Check if there are changes to commit
	statusCmd := exec.Command(gitPath, "diff", "--cached", "--quiet")
	statusCmd.Dir = targetDir
	if err := statusCmd.Run(); err == nil {
		// No changes to commit
		return nil
	}

	// Commit the changes
	commitCmd := exec.Command(gitPath, "commit", "-m", "[chore] upgrade awkit")
	commitCmd.Dir = targetDir
	if err := commitCmd.Run(); err != nil {
		return fmt.Errorf("git commit failed: %w", err)
	}

	return nil
}

func cmdUninstall(args []string) int {
	fs := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.Usage = usageUninstall

	dryRun := fs.Bool("dry-run", false, "")
	keepConfig := fs.Bool("keep-config", false, "")
	showHelp := fs.Bool("help", false, "")
	showHelpShort := fs.Bool("h", false, "")

	if err := fs.Parse(args); err != nil {
		return 2
	}

	if *showHelp || *showHelpShort {
		usageUninstall()
		return 0
	}

	// Default to current directory
	targetDir := "."
	if fs.NArg() >= 1 {
		targetDir = fs.Arg(0)
	}

	// Resolve path
	if targetDir == "." || targetDir == "./" {
		if cwd, err := os.Getwd(); err == nil {
			targetDir = cwd
		}
	}

	// Check if AWK is installed
	if _, err := os.Stat(targetDir + "/.ai"); os.IsNotExist(err) {
		errorf("AWK is not installed in %s\n", targetDir)
		return 1
	}
	// What an earlier awkit installed is elsewhere, mixed with copies this
	// command cannot tell from the project's own files.
	if migrate.UsesOldLayout(targetDir) {
		errorf("%s still keeps its files where an earlier awkit put them\n", targetDir)
		fmt.Fprintln(os.Stderr, "Run 'awkit upgrade' there first; 'awkit uninstall' then removes what awkit installed and nothing else.")
		return 1
	}

	fmt.Println("")
	if *dryRun {
		fmt.Printf("%s[DRY RUN]%s Would remove:\n", colorYellow, colorReset)
	} else {
		fmt.Println("Removing AWK...")
	}

	removed, err := install.Uninstall(awkit.KitFS, targetDir, *keepConfig, *dryRun)
	for _, location := range removed {
		fmt.Printf("  %s\n", location)
	}
	if *keepConfig {
		fmt.Printf("  %s (keeping %s and %s)\n", cyan("partial"), layout.ConfigFile, layout.RosterFile)
	}
	fmt.Println("")
	if err != nil {
		errorf("%v\n", err)
		return 1
	}

	if *dryRun {
		success("Dry run complete. No changes made.\n")
		return 0
	}

	success("AWK removed from %s\n", targetDir)
	fmt.Println("  Left in place: CLAUDE.md, AGENTS.md, what else the project keeps under .claude/, and awkit's section of .gitignore.")
	return 0
}

func cmdListPresets() int {
	fmt.Println("")
	fmt.Println(bold("Available presets:"))
	fmt.Println("")

	fmt.Println(bold("Single-Repo:"))
	for _, p := range presets {
		if p.Category == "single-repo" {
			fmt.Printf("  %-12s %s\n", p.Name, p.Description)
		}
	}
	fmt.Println("")

	fmt.Println(bold("Monorepo:"))
	for _, p := range presets {
		if p.Category == "monorepo" {
			fmt.Printf("  %-12s %s\n", p.Name, p.Description)
		}
	}
	fmt.Println("")
	fmt.Println("Usage: awkit init --preset <name> [--scaffold]")
	fmt.Println("")
	return 0
}

func cmdCompletion(args []string) int {
	if len(args) < 1 {
		usageCompletion()
		return 2
	}

	shell := args[0]
	switch shell {
	case "bash":
		fmt.Print(bashCompletion)
	case "zsh":
		fmt.Print(zshCompletion)
	case "fish":
		fmt.Print(fishCompletion)
	default:
		errorf("Unsupported shell: %s\n", shell)
		fmt.Fprintln(os.Stderr, "Supported: bash, zsh, fish")
		return 2
	}
	return 0
}

const bashCompletion = `# awkit bash completion
_awkit() {
    local cur prev opts
    COMPREPLY=()
    cur="${COMP_WORDS[COMP_CWORD]}"
    prev="${COMP_WORDS[COMP_CWORD-1]}"
    
    commands="init install upgrade uninstall ui plan gamedata run stop validate status next check-result dispatch-worker run-issue analyze-next reconcile stop-workflow prepare-review submit-review create-task jittest doctor reset generate list-presets hooks events feedback-stats evaluate lessons context-snapshot settings check-update completion version help"
    
    case "${prev}" in
        awkit)
            COMPREPLY=( $(compgen -W "${commands}" -- ${cur}) )
            return 0
            ;;
        init|install)
            local opts="--preset --scaffold --force --force-config --dry-run --no-generate --project-name --help"
            COMPREPLY=( $(compgen -W "${opts}" -- ${cur}) $(compgen -d -- ${cur}) )
            return 0
            ;;
        upgrade)
            local opts="--scaffold --preset --force-config --force --dry-run --no-generate --no-commit --help"
            COMPREPLY=( $(compgen -W "${opts}" -- ${cur}) $(compgen -d -- ${cur}) )
            return 0
            ;;
        plan)
            local opts="approve --ask --brief-file --resume --roster --help"
            COMPREPLY=( $(compgen -W "${opts}" -- ${cur}) $(compgen -f -- ${cur}) )
            return 0
            ;;
        run|kickoff)
            local opts="--issue --dry-run --background --help"
            COMPREPLY=( $(compgen -W "${opts}" -- ${cur}) )
            return 0
            ;;
        uninstall)
            local opts="--dry-run --keep-config --help"
            COMPREPLY=( $(compgen -W "${opts}" -- ${cur}) $(compgen -d -- ${cur}) )
            return 0
            ;;
        --preset)
            COMPREPLY=( $(compgen -W "generic godot-go" -- ${cur}) )
            return 0
            ;;
        completion)
            COMPREPLY=( $(compgen -W "bash zsh fish" -- ${cur}) )
            return 0
            ;;
        help)
            COMPREPLY=( $(compgen -W "${commands}" -- ${cur}) )
            return 0
            ;;
    esac
}
complete -F _awkit awkit
`

const zshCompletion = `#compdef awkit

_awkit() {
    local -a commands
    commands=(
        'init:Initialize AWK in a project'
        'install:Alias for init'
        'upgrade:Upgrade AWK kit files (preserves config by default)'
        'uninstall:Remove AWK from a project'
        'plan:Plan work with the council: documents, decisions and tickets to approve'
        'gamedata:Check the game data and show it for review'
        'ui:Open the workbench in your browser'
        'settings:Change the roster or the configuration through a pull request'
        'run:Start the workflow: work through the open tickets'
        'validate:Validate workflow configuration'
        'status:Show offline workflow status'
        'stop:Ask the run that is going to stop'
        'next:Show suggested next actions (offline)'
        'check-result:Check worker execution result for an issue'
        'dispatch-worker:Dispatch an issue to a worker'
        'run-issue:Run a worker for a single issue'
        'analyze-next:Analyze and determine next workflow action'
        'reconcile:Self-heal structural drift'
        'stop-workflow:Stop the workflow and generate a report'
        'prepare-review:Prepare PR review context'
        'submit-review:Submit PR review and handle result'
        'create-task:Create a ticket the workflow picks up'
        'jittest:Run JiT (Just-in-Time) tests for a PR'
        'doctor:Check project health and identify issues'
        'reset:Reset project state for fresh start'
        'generate:Generate helper docs and scaffolding'
        'list-presets:Show available presets'
        'hooks:Manage lifecycle hooks'
        'events:Query unified event stream'
        'feedback-stats:Show review feedback statistics'
        'evaluate:Run evaluation gates'
        'lessons:Manage the learning loop'
        'context-snapshot:Generate compact context snapshot'
        'check-update:Check for CLI updates'
        'completion:Generate shell completion'
        'version:Show version'
        'help:Show help'
    )

    local -a presets
    presets=(generic godot-go)

    _arguments -C \
        '1: :->command' \
        '*: :->args'

    case $state in
        command)
            _describe 'command' commands
            ;;
        args)
            case $words[2] in
                init|install)
                    _arguments \
                        '--preset[Project preset]:preset:(generic godot-go)' \
                        '--scaffold[Create project structure]' \
                        '--force[Overwrite all existing files]' \
                        '--force-config[Overwrite only the configuration]' \
                        '--dry-run[Show what would be done]' \
                        '--no-generate[Skip awkit generate]' \
                        '--project-name[Override project name]:name:' \
                        '*:directory:_files -/'
                    ;;
                upgrade)
                    _arguments \
                        '--scaffold[Supplement scaffold files]' \
                        '--preset[Preset for scaffold]:preset:(generic godot-go)' \
                        '--force-config[Overwrite only the configuration]' \
                        '--force[Overwrite scaffold files]' \
                        '--dry-run[Show what would be done]' \
                        '--no-generate[Skip awkit generate]' \
                        '--no-commit[Skip auto-commit]' \
                        '*:directory:_files -/'
                    ;;
                uninstall)
                    _arguments \
                        '--dry-run[Show what would be removed]' \
                        '--keep-config[Keep the configuration and the roster]' \
                        '*:directory:_files -/'
                    ;;
                completion)
                    _arguments '1:shell:(bash zsh fish)'
                    ;;
                help)
                    _describe 'command' commands
                    ;;
            esac
            ;;
    esac
}

_awkit "$@"
`

const fishCompletion = `# awkit fish completion
complete -c awkit -e

# Commands
complete -c awkit -n __fish_use_subcommand -a init -d 'Initialize AWK in a project'
complete -c awkit -n __fish_use_subcommand -a install -d 'Alias for init'
complete -c awkit -n __fish_use_subcommand -a upgrade -d 'Upgrade AWK kit files (preserves config by default)'
complete -c awkit -n __fish_use_subcommand -a uninstall -d 'Remove AWK from a project'
complete -c awkit -n __fish_use_subcommand -a plan -d 'Plan work with the council: documents, decisions and tickets to approve'
complete -c awkit -n __fish_use_subcommand -a gamedata -d 'Check the game data and show it for review'
complete -c awkit -n __fish_use_subcommand -a ui -d 'Open the workbench in your browser'
complete -c awkit -n __fish_use_subcommand -a settings -d 'Change the roster or the configuration through a pull request'
complete -c awkit -n __fish_use_subcommand -a run -d 'Start the workflow: work through the open tickets'
complete -c awkit -n __fish_use_subcommand -a validate -d 'Validate workflow configuration'
complete -c awkit -n __fish_use_subcommand -a status -d 'Show offline workflow status'
complete -c awkit -n __fish_use_subcommand -a stop -d 'Ask the run that is going to stop'
complete -c awkit -n __fish_use_subcommand -a next -d 'Show suggested next actions (offline)'
complete -c awkit -n __fish_use_subcommand -a check-result -d 'Check worker execution result for an issue'
complete -c awkit -n __fish_use_subcommand -a dispatch-worker -d 'Dispatch an issue to a worker'
complete -c awkit -n __fish_use_subcommand -a run-issue -d 'Run a worker for a single issue'
complete -c awkit -n __fish_use_subcommand -a analyze-next -d 'Analyze and determine next workflow action'
complete -c awkit -n __fish_use_subcommand -a reconcile -d 'Self-heal structural drift'
complete -c awkit -n __fish_use_subcommand -a stop-workflow -d 'Stop the workflow and generate a report'
complete -c awkit -n __fish_use_subcommand -a prepare-review -d 'Prepare PR review context'
complete -c awkit -n __fish_use_subcommand -a submit-review -d 'Submit PR review and handle result'
complete -c awkit -n __fish_use_subcommand -a create-task -d 'Create a ticket the workflow picks up'
complete -c awkit -n __fish_use_subcommand -a jittest -d 'Run JiT (Just-in-Time) tests for a PR'
complete -c awkit -n __fish_use_subcommand -a doctor -d 'Check project health and identify issues'
complete -c awkit -n __fish_use_subcommand -a reset -d 'Reset project state for fresh start'
complete -c awkit -n __fish_use_subcommand -a generate -d 'Generate helper docs and scaffolding'
complete -c awkit -n __fish_use_subcommand -a list-presets -d 'Show available presets'
complete -c awkit -n __fish_use_subcommand -a hooks -d 'Manage lifecycle hooks'
complete -c awkit -n __fish_use_subcommand -a events -d 'Query unified event stream'
complete -c awkit -n __fish_use_subcommand -a feedback-stats -d 'Show review feedback statistics'
complete -c awkit -n __fish_use_subcommand -a evaluate -d 'Run evaluation gates'
complete -c awkit -n __fish_use_subcommand -a lessons -d 'Manage the learning loop'
complete -c awkit -n __fish_use_subcommand -a context-snapshot -d 'Generate compact context snapshot'
complete -c awkit -n __fish_use_subcommand -a check-update -d 'Check for CLI updates'
complete -c awkit -n __fish_use_subcommand -a completion -d 'Generate shell completion'
complete -c awkit -n __fish_use_subcommand -a version -d 'Show version'
complete -c awkit -n __fish_use_subcommand -a help -d 'Show help'

# init/install options
complete -c awkit -n '__fish_seen_subcommand_from init install' -l preset -d 'Project preset' -xa 'generic godot-go'
complete -c awkit -n '__fish_seen_subcommand_from init install' -l scaffold -d 'Create project structure'
complete -c awkit -n '__fish_seen_subcommand_from init install' -l force -d 'Overwrite all existing files'
complete -c awkit -n '__fish_seen_subcommand_from init install' -l force-config -d 'Overwrite only the configuration'
complete -c awkit -n '__fish_seen_subcommand_from init install' -l dry-run -d 'Show what would be done'
complete -c awkit -n '__fish_seen_subcommand_from init install' -l no-generate -d 'Skip awkit generate'
complete -c awkit -n '__fish_seen_subcommand_from init install' -l project-name -d 'Override project name'

# upgrade options
complete -c awkit -n '__fish_seen_subcommand_from upgrade' -l scaffold -d 'Supplement scaffold files'
complete -c awkit -n '__fish_seen_subcommand_from upgrade' -l preset -d 'Preset for scaffold' -xa 'generic godot-go'
complete -c awkit -n '__fish_seen_subcommand_from upgrade' -l force-config -d 'Overwrite only the configuration'
complete -c awkit -n '__fish_seen_subcommand_from upgrade' -l force -d 'Overwrite scaffold files'
complete -c awkit -n '__fish_seen_subcommand_from upgrade' -l dry-run -d 'Show what would be done'
complete -c awkit -n '__fish_seen_subcommand_from upgrade' -l no-generate -d 'Skip awkit generate'
complete -c awkit -n '__fish_seen_subcommand_from upgrade' -l no-commit -d 'Skip auto-commit'

# uninstall options
complete -c awkit -n '__fish_seen_subcommand_from uninstall' -l dry-run -d 'Show what would be removed'
complete -c awkit -n '__fish_seen_subcommand_from uninstall' -l keep-config -d 'Keep the configuration and the roster'

# completion shells
complete -c awkit -n '__fish_seen_subcommand_from completion' -a 'bash zsh fish'
`

func cmdCheckUpdate(args []string) int {
	fs := flag.NewFlagSet("check-update", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.Usage = usageCheckUpdate

	repo := fs.String("repo", "", "")
	quiet := fs.Bool("quiet", false, "")
	jsonOut := fs.Bool("json", false, "")
	noCache := fs.Bool("no-cache", false, "")
	showHelp := fs.Bool("help", false, "")
	showHelpShort := fs.Bool("h", false, "")

	if err := fs.Parse(args); err != nil {
		return 2
	}

	if *showHelp || *showHelpShort {
		usageCheckUpdate()
		return 0
	}

	repoValue := resolveRepo(*repo)
	result := updatecheck.Check(buildinfo.Version, updatecheck.Options{
		Repo:     repoValue,
		NoCache:  *noCache,
		Timeout:  5 * time.Second,
		CacheTTL: 24 * time.Hour,
	})
	return renderUpdateResult(result, repoValue, *quiet, *jsonOut)
}

func renderUpdateResult(result updatecheck.Result, repo string, quiet bool, jsonOut bool) int {
	if jsonOut {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(result); err != nil {
			errorf("%v\n", err)
			return 1
		}
		if result.Error != "" {
			return 1
		}
		return 0
	}

	if result.Error != "" {
		if !quiet {
			warn("Update check skipped: %s\n", result.Error)
		}
		return 1
	}

	if result.CurrentUnknown {
		if !quiet {
			if result.Latest != "" {
				fmt.Printf("Current version unknown (%s). Latest: %s\n", result.Current, result.Latest)
			} else {
				fmt.Printf("Current version unknown (%s).\n", result.Current)
			}
		}
		return 0
	}

	if result.UpdateAvailable {
		fmt.Printf("%sUpdate available:%s %s -> %s\n", colorYellow, colorReset, result.Current, result.Latest)
		fmt.Println("Run:", updateCommand(repo))
		return 0
	}

	if !quiet {
		success("Up to date: %s\n", result.Current)
	}
	return 0
}

func warnUpdateAvailable() {
	if skipUpdateCheck() {
		return
	}
	repo := resolveRepo("")
	result := updatecheck.Check(buildinfo.Version, updatecheck.Options{
		Repo:     repo,
		Timeout:  3 * time.Second,
		CacheTTL: 24 * time.Hour,
	})
	if result.Error != "" || result.CurrentUnknown {
		return
	}
	if result.UpdateAvailable {
		fmt.Fprintln(os.Stderr, "")
		fmt.Fprintf(os.Stderr, "%s━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━%s\n", colorYellow, colorReset)
		fmt.Fprintf(os.Stderr, "%s  Update available: %s -> %s%s\n", colorYellow, result.Current, result.Latest, colorReset)
		fmt.Fprintf(os.Stderr, "%s━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━%s\n", colorYellow, colorReset)
		fmt.Fprintln(os.Stderr, "")
		fmt.Fprintln(os.Stderr, "  Run:", updateCommand(repo))
		fmt.Fprintln(os.Stderr, "")
		fmt.Fprintf(os.Stderr, "  Release notes: https://github.com/%s/releases/latest\n", repo)
		fmt.Fprintln(os.Stderr, "")
	}
}

func resolveRepo(flagRepo string) string {
	if flagRepo != "" {
		return flagRepo
	}
	if envRepo := strings.TrimSpace(os.Getenv("AWKIT_REPO")); envRepo != "" {
		return envRepo
	}
	return updatecheck.DefaultRepo
}

func skipUpdateCheck() bool {
	value := strings.TrimSpace(strings.ToLower(os.Getenv("AWKIT_SKIP_UPDATE_CHECK")))
	return value == "1" || value == "true" || value == "yes"
}

func updateCommand(repo string) string {
	repo = strings.TrimSpace(repo)
	if repo == "" {
		repo = updatecheck.DefaultRepo
	}
	if runtime.GOOS == "windows" {
		return fmt.Sprintf("irm https://github.com/%s/releases/latest/download/install.ps1 | iex", repo)
	}
	return fmt.Sprintf("curl -fsSL https://github.com/%s/releases/latest/download/install.sh | bash", repo)
}

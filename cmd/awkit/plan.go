package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/silver2dream/ai-workflow-kit/internal/analyzer"
	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/council"
	"github.com/silver2dream/ai-workflow-kit/internal/kickoff"
	"github.com/silver2dream/ai-workflow-kit/internal/layout"
	"github.com/silver2dream/ai-workflow-kit/internal/provider"
	"github.com/silver2dream/ai-workflow-kit/internal/rules"
	"github.com/silver2dream/ai-workflow-kit/internal/task"
)

func usagePlan() {
	fmt.Fprint(os.Stderr, `Plan work with the council: several roles argue a brief out

Usage:
  awkit plan "<what you want built>" [options]
  awkit plan --brief-file <path> [options]
  awkit plan --resume <plan>
  awkit plan say <plan> "<what you say>" [--to "<the question it answers>"]
  awkit plan pause <plan> [--now]
  awkit plan approve <plan> [--merge-docs] [--dry-run]

What a plan does:
  A moderator who takes no side sets the agenda: the topics the roles of
  `+layout.RosterFile+` take up one after another, and for each who speaks, in which
  order, and which documents it ends in. It is in docs/plans/<plan>/agenda.yaml.

  Each topic in turn: the role it is about proposes; the others speak after
  it, each shown what was said before; two roles that disagree argue it out;
  the moderator says where the topic stands; the deciding role rules; the
  owners write what was settled into their documents. The next topic starts
  from those documents.

  Then the planning role lays the plan out in milestones and tickets the
  first one; the table objects to the list once. The other milestones are
  planned when the first is reached.

  The documents are written by the project's rules (`+layout.RulesDir+`/): a role
  is given the rules that hold for the files it writes, what it wrote is read
  against them, and it puts right what was found, once. What still stands
  after that is in the minutes, and is told to you.

  What only you can answer, the council assumes, and says so: a plan never
  waits for a person. With --ask the questions of the agenda are put to you
  before the first topic, and the table argues from your answers.

  While it goes on, you can step in: awkit plan say (or the workbench) puts
  what you say to the meeting, and the next role to speak is told; it holds
  like the brief. When something was decided already, the deciding role
  first reads every decision of the plan again against what you said, and
  the owners read again in full every document that rests on what changed.
  The topics are not held again. What you say after the meeting is over is
  taken in when it goes on (--resume), and the work list is laid out again.

  awkit plan pause stops the meeting after the step it is at; with --now it
  stops at once, and the calls under way are dropped and asked again. --resume
  goes on from there, and nothing that was answered is asked for again.

  To change the agenda, stop the plan, edit agenda.yaml, and go on with
  --resume: the topics that were held stay as they were.

  A plan ends with a proposal: docs/plans/<plan>/tickets.yaml. Read it, change
  what you want changed, then create the issues:

    awkit plan approve <plan>

  Nothing is created on GitHub before that. The documents the council wrote
  are in your working tree only: the implementer, which starts from the integration
  branch, sees them once they are committed there. With --merge-docs the
  approval does that too: the issues are created without the task label, the
  documents go to the integration branch through a pull request that is
  merged once its checks pass, then the issues get the label and the working
  tree is brought up to the branch. The documents are all that is not
  committed under docs/ and where the roster keeps a document: the meetings
  share them. A project with CI for pull requests is merged only once its
  checks passed; one whose CI GitHub did not start is not merged. The
  workbench approves this way.

Options:
  --ask              Answer the questions of the agenda before the first topic (it waits for you)
  --review-agenda    Stop once the agenda is set, for you to look at and change it; --resume goes on
  --ask-in-workbench Put the questions of the agenda to you in the workbench: the meeting stops until they are answered
  --brief-file       Read the brief from a file
  --name             Name a new plan (lowercase letters, digits and -); by default the day and the brief name it
  --resume           Go on with a plan that stopped; its name is its folder in docs/plans/
  --roster           The roster to use (default: `+layout.RosterFile+`; with --resume, with
                     the roles the plan began with, kept in .ai/state/council/<plan>/roster.yaml)
  --state-root       Project root (default: git root)

Options of say:
  --to           The question it answers: one of the agenda, or what an assumption asked

Options of approve:
  --merge-docs   Merge the documents into the integration branch first, through a pull request; then label the tickets
  --dry-run      Say what would be created, and create nothing

Examples:
  awkit plan "A daily login reward: seven days, the reward grows, a missed day starts over"
  awkit plan --ask --brief-file notes/reward.md
  awkit plan say 20261114-a-daily-login-reward "A missed day does not start over; it pauses the streak"
  awkit plan --resume 20261114-a-daily-login-reward
  awkit plan approve 20261114-a-daily-login-reward
  awkit plan approve 20261114-a-daily-login-reward --merge-docs
`)
}

// planModel answers for the roles of a plan in a test; nil asks the
// providers the roster names.
var planModel council.Model

// providerReady says whether a provider can be asked at all
// (provider.Ready). Replaced in tests, which run where no CLI is.
var providerReady = provider.Ready

// councilModel is who answers at the table (design.md §5.5, 5.1;
// docs/developer/specs/council-role-providers): each provider a voice of the
// roster is on, the moderator's and each role's, made once and checked
// before the meeting asks anything, so that a role on one that cannot be
// asked does not stop the meeting halfway. A voice on a provider of the
// configuration that names no model asks on the provider's. A test's model
// is its own.
func councilModel(root string, roster *council.Roster) (council.Model, error) {
	if planModel != nil {
		return planModel, nil
	}
	names := roster.Providers()
	cfg := &config.Config{}
	if api := apiProvider(names); api != "" {
		loaded, err := analyzer.LoadConfig(config.Path(root))
		if err != nil {
			return nil, fmt.Errorf("provider %s: %s cannot be read: %w", api, layout.ConfigFile, err)
		}
		cfg = loaded
		// Each voice asks on its model, or its provider's: with neither, the
		// meeting would stop at its first question.
		if err := roster.CheckProvider(cfg.Providers); err != nil {
			return nil, err
		}
		roster.UseModels(cfg.Providers)
	}
	who := roster.Who()
	asking := council.Asking{Providers: map[string]provider.Provider{}}
	for _, name := range names {
		p, err := provider.Named(cfg, name)
		if err != nil {
			return nil, fmt.Errorf("provider: %w", err)
		}
		if err := providerReady(p); err != nil {
			return nil, fmt.Errorf("%s cannot be asked, for %s: %w", name, strings.Join(who[name], ", "), err)
		}
		asking.Providers[name] = p
	}
	return asking, nil
}

// apiProvider is the first of the names that is not an agent CLI's: a
// provider of the configuration; "" when there is none.
func apiProvider(names []string) string {
	for _, name := range names {
		if !config.OnCLI(name) {
			return name
		}
	}
	return ""
}

// whoAnswers says who answers for whom at the table, as a line: each
// provider and the voices on it.
func whoAnswers(roster *council.Roster) string {
	who := roster.Who()
	var parts []string
	for _, name := range roster.Providers() {
		parts = append(parts, name+": "+strings.Join(who[name], ", "))
	}
	return strings.Join(parts, "; ")
}

// planInput is where the answers to the council's questions are read from.
// Replaced in tests.
var planInput io.Reader = os.Stdin

// ownerAtTerminal puts the council's questions to the person at the terminal,
// one at a time. A line is an answer; an empty line leaves the question to
// the council. When the input ends, the questions that are left stay open.
func ownerAtTerminal(in io.Reader, out io.Writer) func(context.Context, []string) ([]string, error) {
	reader := bufio.NewReader(in)
	return func(ctx context.Context, questions []string) ([]string, error) {
		fmt.Fprintf(out, "\nThe council has %d question(s) only you can answer.\nAnswer in a line, or press Enter to let the council assume.\n", len(questions))
		answers := make([]string, len(questions))
		for i, question := range questions {
			fmt.Fprintf(out, "\n%d/%d  %s\n> ", i+1, len(questions), strings.Join(strings.Fields(question), " "))
			line, err := reader.ReadString('\n')
			answers[i] = strings.TrimSpace(line)
			if err != nil {
				break
			}
		}
		fmt.Fprintln(out)
		return answers, nil
	}
}

// planCreate makes the issue of one ticket. Replaced in tests.
var planCreate = func(ctx context.Context, stateRoot, title, bodyFile string) (int, error) {
	result, err := task.CreateTask(ctx, task.CreateTaskOptions{Title: title, BodyFile: bodyFile, StateRoot: stateRoot})
	if err != nil {
		return 0, err
	}
	return result.IssueNumber, nil
}

func cmdPlan(args []string) int {
	if len(args) > 0 {
		switch args[0] {
		case "approve":
			return cmdPlanApprove(args[1:])
		case "say":
			return cmdPlanSay(args[1:])
		case "pause":
			return cmdPlanPause(args[1:])
		}
	}

	fs := flag.NewFlagSet("plan", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.Usage = usagePlan
	briefFile := fs.String("brief-file", "", "")
	askOwner := fs.Bool("ask", false, "")
	reviewAgenda := fs.Bool("review-agenda", false, "")
	askInWorkbench := fs.Bool("ask-in-workbench", false, "")
	name := fs.String("name", "", "")
	resume := fs.String("resume", "", "")
	rosterFile := fs.String("roster", "", "")
	stateRoot := fs.String("state-root", "", "")
	showHelp := fs.Bool("help", false, "")
	showHelpShort := fs.Bool("h", false, "")
	// The brief may come before or after the options.
	flags, words := splitFlags(args, map[string]bool{"--brief-file": true, "--resume": true, "--roster": true, "--state-root": true, "--name": true,
		"-brief-file": true, "-resume": true, "-roster": true, "-state-root": true, "-name": true})
	if err := fs.Parse(flags); err != nil {
		return 2
	}
	if *showHelp || *showHelpShort {
		usagePlan()
		return 0
	}

	brief := strings.TrimSpace(strings.Join(words, " "))
	switch {
	case *resume != "" && (brief != "" || *briefFile != ""):
		errorf("--resume goes on with a plan that has its brief; give no other\n")
		return 2
	case *resume != "" && *name != "":
		errorf("--name names a new plan; --resume goes on with one that has its name\n")
		return 2
	case *askOwner && *askInWorkbench:
		errorf("the questions are asked here (--ask) or in the workbench (--ask-in-workbench), not both\n")
		return 2
	case brief != "" && *briefFile != "":
		errorf("give the brief as words or with --brief-file, not both\n")
		return 2
	case *briefFile != "":
		data, err := os.ReadFile(*briefFile)
		if err != nil {
			errorf("the brief cannot be read: %v\n", err)
			return 1
		}
		brief = strings.TrimSpace(string(data))
	}
	if brief == "" && *resume == "" {
		errorf("a plan needs a brief: say what you want built\n\n")
		usagePlan()
		return 2
	}

	root, code := planRoot(*stateRoot)
	if code != 0 {
		return code
	}
	repos, err := planRepos(root)
	if err != nil {
		errorf("%v\n", err)
		return 1
	}
	roster, rosterSource, err := planRoster(root, *rosterFile, *resume, repos)
	if err != nil {
		errorf("%v\n", err)
		return 1
	}
	projectRules, err := rules.LoadAll(root)
	if err != nil {
		errorf("the project's rules cannot be read (%s): %v\n", layout.RulesDir, err)
		return 1
	}
	for _, rule := range projectRules {
		if rule.Problem != "" && !council.OfTheKit(rule) {
			warn("%s: %s, so it holds for every file the council writes\n", rule.File, rule.Problem)
		}
	}

	// Who answers is known, and can be asked, before anything is said.
	model, err := councilModel(root, roster)
	if err != nil {
		errorf("%s: %v\n", layout.RosterFile, err)
		return 1
	}
	fmt.Println("")
	fmt.Printf("AWK Plan: %d roles at the table (%s decides, %s plans), at most %d model calls\n", len(roster.Roles),
		roster.Decider().ID, roster.Planner().ID, roster.Limits.Calls)
	fmt.Printf("Who answers: %s\n", whoAnswers(roster))
	fmt.Println("")
	var ask func(context.Context, []string) ([]string, error)
	if *askOwner {
		ask = ownerAtTerminal(planInput, os.Stdout)
	}
	// Going on with a meeting that waits for its owner to look at its agenda
	// is the owner's word that they have: the agenda is checked and let go.
	if *resume != "" {
		if live, err := council.ReadLive(root, *resume); err == nil && live.State == council.LiveAgenda {
			if err := council.ReleaseAgenda(root, *resume, roster); err != nil {
				errorf("%s/%s/%s: %v\n", council.PlansDir, *resume, council.AgendaFile, err)
				return 1
			}
		}
	}
	plan, err := council.Run(context.Background(), council.Options{
		Root: root, Brief: brief, Roster: roster, RosterSource: rosterSource, Model: model, Repos: repos, Rules: projectRules, ID: *resume, Ask: ask,
		Name: *name, ReviewAgenda: *reviewAgenda, AskInPage: *askInWorkbench,
		Progress: func(line string) { fmt.Println(line) },
	})
	fmt.Println("")
	var waiting *council.Waiting
	if errors.As(err, &waiting) {
		return waitsForOwner(root, plan, waiting)
	}
	if err != nil {
		errorf("%v\n", err)
		if plan != nil && plan.ID != "" {
			fmt.Fprintf(os.Stderr, "\nWhat was reached is in %s/minutes.md. Go on with:\n  awkit plan --resume %s\n", plan.Dir(), plan.ID)
		}
		return 1
	}

	success("Plan %s: %d topics, %d decisions, %d documents written, %d milestones, %d tickets proposed for the first (%d model calls)\n", plan.ID,
		len(plan.Topics), len(plan.Decisions), writtenDocuments(plan), len(plan.Milestones), len(plan.Tickets), plan.Calls)
	if len(plan.Words) > 0 {
		replaced, withdrawn := 0, 0
		for _, review := range plan.Revisions {
			for _, decision := range review.Decisions {
				if decision.Replaces != "" {
					replaced++
				}
			}
			withdrawn += len(review.Withdrawn)
		}
		fmt.Printf("You said %d thing(s) while it went on; reading the plan again against them replaced %d decision(s) and withdrew %d.\n",
			len(plan.Words), replaced, withdrawn)
	}
	fmt.Println("")
	fmt.Printf("  Agenda:     %s/%s\n", plan.Dir(), council.AgendaFile)
	fmt.Printf("  Minutes:    %s/minutes.md, and one file per topic in %s/topics/\n", plan.Dir(), plan.Dir())
	fmt.Printf("  Decisions:  %s\n", council.DecisionsPath)
	fmt.Printf("  Work list:  %s/%s\n", plan.Dir(), council.WorkListFile)
	for _, page := range plan.Reviews {
		fmt.Printf("  To review:  %s\n", page)
	}
	fmt.Println("")
	if len(plan.Milestones) > 0 {
		fmt.Println("Milestones (only the first is ticketed):")
		for _, milestone := range plan.Milestones {
			fmt.Printf("  %-4s %s\n", milestone.Key, oneLine(milestone.Title))
		}
		fmt.Println("")
	}
	for _, doc := range plan.Documents {
		// A document its owner could not write, not one a role had no right to.
		if owner := roster.Role(doc.Owner); doc.Refused != "" && owner != nil && owner.OwnsDocument(doc.Path) {
			warn("%s was not written: %s\n", doc.Path, doc.Refused)
		}
	}
	if open := plan.OpenFindings(); len(open) > 0 {
		warn("%d point(s) where a document is still at odds with a rule of the project (%s/minutes.md):\n", len(open), plan.Dir())
		for _, finding := range open {
			fmt.Printf("  %s against %s\n       %s\n", finding.Document, finding.Rule, oneLine(finding.Point))
		}
		fmt.Println("Put the document right, or the rule, before you approve the work list.")
		fmt.Println("")
	}
	if len(plan.DataOpen) > 0 {
		warn("%d point(s) the check of the game data still finds in what the plan wrote (%s/minutes.md):\n", len(plan.DataOpen), plan.Dir())
		for _, finding := range plan.DataOpen {
			fmt.Printf("  %s\n", finding)
		}
		fmt.Printf("Put the game data right before you approve the work list; %s checks it again.\n", cyan("awkit gamedata check"))
		fmt.Println("")
	}
	if len(plan.Assumptions) > 0 {
		fmt.Printf("The plan assumes %d thing(s) only you can answer (%s):\n", len(plan.Assumptions), council.DecisionsPath)
		for _, assumption := range plan.Assumptions {
			question, assumed := oneLine(assumption.Question), oneLine(assumption.Assumption)
			if question == "" {
				fmt.Printf("  %-4s %s\n", assumption.ID, assumed)
				continue
			}
			fmt.Printf("  %-4s %s\n       assumed: %s\n", assumption.ID, question, assumed)
		}
		if *askOwner {
			fmt.Println("Where one is wrong, correct the documents and the work list before you approve it.")
		} else {
			fmt.Printf("Where one is wrong, correct the documents and the work list before you approve it. With %s the council asks you first.\n", cyan("awkit plan --ask"))
		}
		fmt.Println("")
	}
	sourcesToLookAt(root, plan.ID)
	fmt.Println("Nothing is on GitHub yet. Read the work list, change what you want changed, then:")
	fmt.Printf("  %s\n", cyan("awkit plan approve "+plan.ID))
	fmt.Println("")
	fmt.Printf("The implementer reads the project from %s: commit and push the documents there before %s.\n", integrationBranch(root), cyan("awkit run"))
	return 0
}

// sourcesToLookAt says which decisions and tickets of a plan do not rest on
// what the owner said or on what was decided: the ones that name no source,
// name one that is not there, or are not carried by what they name
// (council.GroundingOf). It says nothing of a plan held before sources were
// asked for, and nothing when there is none to look at. It is said, and
// keeps nothing from going on.
func sourcesToLookAt(root, id string) {
	grounding, err := council.GroundingOf(root, id)
	if err != nil || grounding == nil {
		return
	}
	decisions, tickets := grounding.Marked()
	if len(decisions)+len(tickets) > 0 {
		warn("%d decision(s) and %d ticket(s) do not rest on what you said or on what was decided (%s/%s/minutes.md, \"Where it comes from\"):\n",
			len(decisions), len(tickets), council.PlansDir, id)
		for _, item := range append(decisions, tickets...) {
			fmt.Printf("  %-4s %s\n       %s\n", item.Item, oneLine(item.Title), item.Why())
		}
		fmt.Println("They may be what you want all the same: look at them before you approve the work list.")
	}
	if !grounding.Read {
		note := strings.TrimRight(grounding.Note, ".")
		if note == "" {
			note = "the reader was not asked"
		}
		warn("Whether the sources carry what rests on them was not read: %s. What is said above is only whether each source is there.\n", note)
	}
	// What the reader's word is not there for, though the reader read: said,
	// so that "nothing to look at" is not taken for "read and carried".
	long, changed := grounding.Unread(council.UnreadDocument), grounding.Unread(council.UnreadChanged)
	if len(long) > 0 {
		fmt.Printf("Not read: %s. A document they name was not shown to the reader: it is too long to show whole, or it was named after the reader read. Their sources are there; whether they carry them was not read.\n", strings.Join(long, ", "))
	}
	if len(changed) > 0 {
		fmt.Printf("Changed since the sources were read: %s. Whether their sources carry them as they are now was not read.\n", strings.Join(changed, ", "))
	}
	if len(decisions)+len(tickets)+len(long)+len(changed) > 0 || !grounding.Read {
		fmt.Println("")
	}
}

// writtenDocuments counts the documents the plan wrote: not the ones left as
// they were, and not the ones that were refused. A document two topics wrote
// is one document.
func writtenDocuments(plan *council.Plan) int {
	written := map[string]bool{}
	for _, doc := range plan.Documents {
		if doc.Refused == "" && !doc.Unchanged {
			written[doc.Path] = true
		}
	}
	return len(written)
}

func oneLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

func cmdPlanApprove(args []string) int {
	fs := flag.NewFlagSet("plan approve", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.Usage = usagePlan
	dryRun := fs.Bool("dry-run", false, "")
	mergeDocs := fs.Bool("merge-docs", false, "")
	rosterFile := fs.String("roster", "", "")
	stateRoot := fs.String("state-root", "", "")
	showHelp := fs.Bool("help", false, "")
	showHelpShort := fs.Bool("h", false, "")
	flags, words := splitFlags(args, map[string]bool{"--roster": true, "--state-root": true, "-roster": true, "-state-root": true})
	if err := fs.Parse(flags); err != nil {
		return 2
	}
	if *showHelp || *showHelpShort {
		usagePlan()
		return 0
	}
	if len(words) != 1 {
		errorf("name the plan to approve: its folder in %s/\n", council.PlansDir)
		// Say which ones there are, where the project can be found.
		project := *stateRoot
		if project == "" {
			project, _ = resolveGitRoot()
		}
		if open := council.Open(project); project != "" && len(open) > 0 {
			fmt.Fprintln(os.Stderr, "\nPlans with tickets that are not on GitHub yet:")
			for _, plan := range open {
				fmt.Fprintf(os.Stderr, "  %s\n", plan)
			}
		}
		return 2
	}
	id := words[0]

	root, code := planRoot(*stateRoot)
	if code != 0 {
		return code
	}
	repos, err := planRepos(root)
	if err != nil {
		errorf("%v\n", err)
		return 1
	}
	// The roster only says where the project's documents are, for the warning
	// below: an approval does not fail for want of one.
	var roster *council.Roster
	if *rosterFile != "" {
		if fileExists(*rosterFile) {
			roster, _ = council.LoadRoster(*rosterFile)
		}
	} else if fileExists(layout.Roster(root)) || fileExists(council.KeptRoster(root, id)) {
		roster, _, _ = council.PlanRoster(root, id)
	}

	// What does not rest on what the owner said is said once more, before
	// anything is created: an issue cannot be deleted.
	sourcesToLookAt(root, id)
	if *mergeDocs {
		return approveMergingDocs(context.Background(), root, id, repos, roster, *dryRun)
	}
	if !*dryRun {
		if dirty := uncommittedDocs(root, roster); dirty != "" {
			warn("The project's documents have changes that are not committed. The implementer reads the project from %s and will not see them:\n%s\n", integrationBranch(root), dirty)
		}
	}
	approval, err := council.Approve(context.Background(), council.ApproveOptions{
		Root: root, ID: id, Repos: repos, DryRun: *dryRun,
		Create: func(ctx context.Context, title, bodyFile string) (int, error) {
			return planCreate(ctx, root, title, bodyFile)
		},
		Progress: func(line string) { fmt.Println(line) },
	})
	if err != nil {
		errorf("%v\n", err)
		if approval != nil && len(approval.Created) > 0 {
			fmt.Fprintf(os.Stderr, "\n%d issue(s) were created before that and are on record in the work list. Run the command again to go on.\n", len(approval.Created))
		}
		return 1
	}
	fmt.Println("")
	if *dryRun {
		fmt.Printf("DRY_RUN: %d issue(s) would be created, %d exist already\n", len(approval.Created), len(approval.Existing))
		return 0
	}
	success("%d issue(s) created, %d existed already\n", len(approval.Created), len(approval.Existing))
	if len(approval.Created)+len(approval.Existing) > 0 {
		fmt.Println("")
		fmt.Printf("Start the work with %s\n", cyan("awkit run"))
	}
	return 0
}

// splitFlags tells the options of a command line from its other words, so
// that the words may come first. takesValue names the options that are
// followed by a value.
func splitFlags(args []string, takesValue map[string]bool) (flags, words []string) {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--":
			words = append(words, args[i+1:]...)
			return flags, words
		case strings.HasPrefix(arg, "-") && arg != "-":
			flags = append(flags, arg)
			if takesValue[arg] && i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
		default:
			words = append(words, arg)
		}
	}
	return flags, words
}

func planRoot(flagValue string) (string, int) {
	if flagValue != "" {
		return flagValue, 0
	}
	root, err := resolveGitRoot()
	if err != nil {
		errorf("failed to resolve git root: %v\n", err)
		return "", 1
	}
	return root, 0
}

// planRepos lists the repos a ticket can be for: the ones of the config, and
// the repository root.
func planRepos(root string) ([]council.Repo, error) { return council.ProjectRepos(root) }

func rosterPath(root, flagValue string) string {
	if flagValue != "" {
		return flagValue
	}
	return layout.Roster(root)
}

// configuredRepos lists the repos of the project's configuration, each with
// its directory: what the roster a project starts with is written for. The
// root of the repository, which a ticket can always be for, is among them
// only when the configuration names it.
func configuredRepos(root string) []council.Repo {
	cfg, err := analyzer.LoadConfig(config.Path(root))
	if err != nil {
		return nil
	}
	repos := make([]council.Repo, 0, len(cfg.Repos))
	for _, configured := range cfg.Repos {
		dir := configured.Path
		if configured.Type == "root" {
			dir = "./"
		}
		repos = append(repos, council.Repo{Name: configured.Name, Language: configured.Language, Path: dir})
	}
	return repos
}

// planRoster reads the roster a plan meets with, and the file to keep with
// it (none for a plan that keeps its roles already). Going on with a plan
// (resume) seats the roles it began with, with the rest of the project's
// roster (council.PlanRoster), unless a roster is named (flagValue); a new
// plan reads the project's. A project that has none gets the one that fits
// its repos, written to .ai/roster.yaml so that it can be changed: the
// engineering documents it names are kept with those repos.
func planRoster(root, flagValue, resume string, repos []council.Repo) (*council.Roster, []byte, error) {
	file := rosterPath(root, flagValue)
	if flagValue == "" && resume != "" && fileExists(council.KeptRoster(root, resume)) {
		roster, _, err := council.PlanRoster(root, resume)
		if err != nil {
			return nil, nil, err
		}
		info("Plan %s seats the %d roles it began with; who answers, the models and the limits are %s's.\n", resume, len(roster.Roles), layout.RosterFile)
		return roster, nil, nil
	}
	if _, err := os.Stat(file); os.IsNotExist(err) {
		if flagValue != "" {
			return nil, nil, fmt.Errorf("the roster %s does not exist", file)
		}
		preset := rosterPresetFor(repos)
		written, err := council.DefaultRoster(preset, configuredRepos(root))
		if err != nil {
			return nil, nil, err
		}
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			return nil, nil, err
		}
		if err := os.WriteFile(file, written, 0o644); err != nil {
			return nil, nil, err
		}
		info("This project had no roster: wrote %s (the %s one). Change it to fit the project; this plan uses it as it is.\n", council.RosterPath, preset)
	}
	source, err := os.ReadFile(file)
	if err != nil {
		return nil, nil, err
	}
	roster, err := council.LoadRoster(file)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", file, err)
	}
	return roster, source, nil
}

// rosterPresetFor picks the roster a project starts with from its repos.
func rosterPresetFor(repos []council.Repo) string { return council.PresetFor(repos) }

// integrationBranch names the branch pull requests go to, for a message.
func integrationBranch(root string) string {
	if cfg, err := kickoff.LoadConfig(config.Path(root)); err == nil && cfg.Git.IntegrationBranch != "" {
		return "the integration branch (" + cfg.Git.IntegrationBranch + ")"
	}
	return "the integration branch"
}

// uncommittedDocs lists what git says is not committed among the project's
// documents: under docs/, and the documents the roster names elsewhere. The
// roster may be nil.
func uncommittedDocs(root string, roster *council.Roster) string {
	args := []string{"-C", root, "status", "--porcelain", "--", "docs"}
	if roster != nil {
		for _, role := range roster.Roles {
			for _, doc := range role.Owns {
				if !strings.HasPrefix(doc, "docs/") {
					args = append(args, doc)
				}
			}
		}
	}
	out, err := exec.Command("git", args...).Output()
	if err != nil {
		return ""
	}
	// Nothing to report is one empty line, and comes back as nothing.
	lines := strings.Split(strings.TrimRight(string(out), "\n"), "\n")
	const show = 8
	if len(lines) > show {
		lines = append(lines[:show], fmt.Sprintf("  ... and %d more", len(lines)-show))
	}
	return strings.Join(lines, "\n")
}

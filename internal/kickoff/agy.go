package kickoff

import (
	"os/exec"
	"slices"
	"strings"

	"github.com/silver2dream/ai-workflow-kit/internal/agent"
	"github.com/silver2dream/ai-workflow-kit/internal/agycli"
	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/council"
	"github.com/silver2dream/ai-workflow-kit/internal/layout"
)

// What the agy check asks of this computer: variables for tests.
var (
	agyLookPath = exec.LookPath
	agyMissing  = agycli.Missing
)

// CheckAgyCLI says, where the project runs a role on agy (design.md §5.5,
// 5.2), whether agy is on this computer and takes what awkit gives it. Its
// login is not asked for, which would spend the account's quota: a run that
// is not signed in says so at once. A project that uses no agy has no such
// check (its Name is empty).
func (p *PreflightChecker) CheckAgyCLI() CheckResult {
	root := layout.ProjectOf(p.configPath)
	cfg, err := config.Load(root)
	if err != nil {
		// The configuration's own check says what is wrong with it.
		return CheckResult{}
	}
	users := agyUsers(cfg, root)
	if len(users) == 0 {
		return CheckResult{}
	}
	who := "used by " + usersWords(users)
	facts := AgyFacts{Users: users, Lacks: []string{}}
	if _, err := agyLookPath(agycli.Program); err != nil {
		return failed(AgyNotInstalled.With(facts), "agy is not on the PATH ("+who+"): install it (https://antigravity.google/download), and run agy once to sign in")
	}
	if missing := agyMissing(); len(missing) > 0 {
		facts.Lacks = missing
		return failed(AgyOutdated.With(facts), "this agy lacks "+strings.Join(missing, ", ")+", which awkit gives it ("+who+"): update it (agy update)")
	}
	return passed(AgyInstalled.With(facts), "agy installed ("+who+"); a run that is not signed in says so")
}

// The roles a check names as the users of a backend or a provider, by the
// codes the workbench knows them by.
const (
	UserImplementer = "implementer"
	UserReviewer    = "reviewer"
	UserResolver    = "resolver"
	UserTester      = "tester"
	UserJudge       = "judge"
	UserTriage      = "triage"
	UserInterpreter = "interpreter"
	UserDistiller   = "distiller"
	UserCouncil     = "council"
)

// usersWords are the users a check names, in the terminal's words: "the
// implementer, the council".
func usersWords(users []string) string {
	words := make([]string, len(users))
	for i, u := range users {
		words[i] = "the " + u
	}
	return strings.Join(words, ", ")
}

// agyUsers are the roles that run on agy: the engine's agents as the engine
// gives them their settings, the distiller, and the council.
func agyUsers(cfg *config.Config, root string) []string {
	var users []string
	if agents, err := agent.FromConfig(cfg); err == nil {
		for _, r := range []struct {
			name    string
			backend string
		}{
			{UserImplementer, agents.Implementer.Backend}, {UserReviewer, agents.Reviewer.Backend},
			{UserResolver, agents.Resolver.Backend}, {UserTester, agents.Tester.Backend}, {UserJudge, agents.Judge.Backend},
			{UserTriage, agents.Triage.Backend}, {UserInterpreter, agents.Interpreter.Backend},
		} {
			if r.backend == agent.Agy {
				users = append(users, r.name)
			}
		}
	}
	if cfg.Lessons.Distiller.Provider == config.AgyProvider {
		users = append(users, UserDistiller)
	}
	if slices.Contains(council.RosterProviders(root), config.AgyProvider) {
		users = append(users, UserCouncil)
	}
	return users
}

package kickoff

import (
	"os"
	"os/exec"
	"strings"

	"github.com/silver2dream/ai-workflow-kit/internal/agent"
	"github.com/silver2dream/ai-workflow-kit/internal/agycli"
	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/layout"
	"gopkg.in/yaml.v3"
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
	const name = "agy CLI"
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
	who := "used by " + strings.Join(users, ", ")
	if _, err := agyLookPath(agycli.Program); err != nil {
		return CheckResult{Name: name, Message: "agy is not on the PATH (" + who + "): install it (https://antigravity.google/download), and run agy once to sign in"}
	}
	if missing := agyMissing(); len(missing) > 0 {
		return CheckResult{Name: name, Message: "this agy lacks " + strings.Join(missing, ", ") + ", which awkit gives it (" + who + "): update it (agy update)"}
	}
	return CheckResult{Name: name, Passed: true, Message: "agy installed (" + who + "); a run that is not signed in says so"}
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
			{"the implementer", agents.Implementer.Backend}, {"the reviewer", agents.Reviewer.Backend},
			{"the resolver", agents.Resolver.Backend}, {"the tester", agents.Tester.Backend}, {"the judge", agents.Judge.Backend},
			{"the triage", agents.Triage.Backend}, {"the interpreter", agents.Interpreter.Backend},
		} {
			if r.backend == agent.Agy {
				users = append(users, r.name)
			}
		}
	}
	if cfg.Lessons.Distiller.Provider == config.AgyProvider {
		users = append(users, "the distiller")
	}
	if data, err := os.ReadFile(layout.Roster(root)); err == nil {
		var roster struct {
			Provider string `yaml:"provider"`
		}
		if yaml.Unmarshal(data, &roster) == nil && roster.Provider == config.AgyProvider {
			users = append(users, "the council")
		}
	}
	return users
}

package kickoff

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/layout"
	"github.com/silver2dream/ai-workflow-kit/internal/provider"
	"gopkg.in/yaml.v3"
)

// reachProvider asks a provider whether it answers with its key, asking no
// model. Replaced in tests.
var reachProvider = func(ctx context.Context, p provider.Provider) error {
	if o, ok := p.(*provider.OpenAI); ok {
		return o.Reach(ctx)
	}
	return nil
}

// CheckProviders says, of each provider of the configuration (design.md
// §5.5, 5.1), what uses it and whether it answers with its key, asking no
// model. One a role uses that does not answer is an error: that role's every
// question fails. One nothing uses is said, and warned of. A project with no
// providers has no such check (its Name is empty).
func (p *PreflightChecker) CheckProviders() CheckResult {
	const name = "Providers"
	cfg, err := config.Load(layout.ProjectOf(p.configPath))
	if err != nil {
		return CheckResult{Name: name, Passed: true, Warning: true, Message: "the configuration cannot be read: " + err.Error()}
	}
	if len(cfg.Providers) == 0 {
		return CheckResult{}
	}
	all, err := provider.FromConfig(cfg)
	if err != nil {
		return CheckResult{Name: name, Message: err.Error()}
	}
	users := providerUsers(cfg, layout.ProjectOf(p.configPath))
	names := make([]string, 0, len(all))
	for n := range all {
		names = append(names, n)
	}
	sort.Strings(names)
	var said []string
	failed, warned := false, false
	for _, n := range names {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		err := reachProvider(ctx, all[n])
		cancel()
		who := "nothing uses it"
		if len(users[n]) > 0 {
			who = "used by " + strings.Join(users[n], ", ")
		}
		switch {
		case err == nil:
			said = append(said, fmt.Sprintf("%s answers with %s (%s)", n, cfg.Providers[n].KeyEnv, who))
		case len(users[n]) > 0:
			failed = true
			said = append(said, fmt.Sprintf("%s: %v (%s, whose every question fails)", n, err, who))
		default:
			warned = true
			said = append(said, fmt.Sprintf("%s: %v (%s)", n, err, who))
		}
		if len(users[n]) == 0 && err == nil {
			warned = true
		}
	}
	return CheckResult{Name: name, Passed: !failed, Warning: !failed && warned, Message: strings.Join(said, "; ")}
}

// providerUsers are the roles that name each provider: the judge
// (agents.judge.backend), the triage (agents.triage.backend), the
// interpreter (agents.interpreter.backend), the distiller
// (lessons.distiller.provider) and the council (the roster's provider).
func providerUsers(cfg *config.Config, root string) map[string][]string {
	users := map[string][]string{}
	if b := cfg.Agents.Judge.Backend; cfg.IsProvider(b) {
		users[b] = append(users[b], "the judge")
	}
	if b := cfg.Agents.Triage.Backend; cfg.IsProvider(b) {
		users[b] = append(users[b], "the triage")
	}
	if b := cfg.Agents.Interpreter.Backend; cfg.IsProvider(b) {
		users[b] = append(users[b], "the interpreter")
	}
	if n := cfg.Lessons.Distiller.Provider; cfg.IsProvider(n) {
		users[n] = append(users[n], "the distiller")
	}
	if data, err := os.ReadFile(layout.Roster(root)); err == nil {
		var roster struct {
			Provider string `yaml:"provider"`
		}
		if yaml.Unmarshal(data, &roster) == nil && cfg.IsProvider(roster.Provider) {
			users[roster.Provider] = append(users[roster.Provider], "the council")
		}
	}
	return users
}

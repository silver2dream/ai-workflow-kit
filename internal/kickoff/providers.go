package kickoff

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/council"
	"github.com/silver2dream/ai-workflow-kit/internal/layout"
	"github.com/silver2dream/ai-workflow-kit/internal/provider"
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
	cfg, err := config.Load(layout.ProjectOf(p.configPath))
	if err != nil {
		return warned(ProvidersConfigUnreadable.With(ErrorFacts{Error: err.Error()}), "the configuration cannot be read: "+err.Error())
	}
	if len(cfg.Providers) == 0 {
		return CheckResult{}
	}
	all, err := provider.FromConfig(cfg)
	if err != nil {
		return failed(ProvidersInvalid.With(ErrorFacts{Error: err.Error()}), err.Error())
	}
	users := providerUsers(cfg, layout.ProjectOf(p.configPath))
	names := make([]string, 0, len(all))
	for n := range all {
		names = append(names, n)
	}
	sort.Strings(names)
	var said []string
	failing, unused := false, false
	facts := ProvidersFacts{Providers: []ProviderFacts{}}
	for _, n := range names {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		err := reachProvider(ctx, all[n])
		cancel()
		one := ProviderFacts{Name: n, KeyEnv: cfg.Providers[n].KeyEnv, Users: append([]string{}, users[n]...)}
		if err != nil {
			one.Error = err.Error()
		}
		facts.Providers = append(facts.Providers, one)
		who := "nothing uses it"
		if len(users[n]) > 0 {
			who = "used by " + usersWords(users[n])
		} else {
			unused = true
		}
		switch {
		case err == nil:
			said = append(said, fmt.Sprintf("%s answers with %s (%s)", n, cfg.Providers[n].KeyEnv, who))
		case len(users[n]) > 0:
			failing = true
			said = append(said, fmt.Sprintf("%s: %v (%s, whose every question fails)", n, err, who))
		default:
			said = append(said, fmt.Sprintf("%s: %v (%s)", n, err, who))
		}
	}
	message := strings.Join(said, "; ")
	switch {
	case failing:
		return failed(ProvidersFailing.With(facts), message)
	case unused:
		return warned(ProvidersUnused.With(facts), message)
	}
	return passed(ProvidersAnswer.With(facts), message)
}

// providerUsers are the roles that name each provider: the judge
// (agents.judge.backend), the triage (agents.triage.backend), the
// interpreter (agents.interpreter.backend), the distiller
// (lessons.distiller.provider) and the council (the roster's provider, and
// each role's).
func providerUsers(cfg *config.Config, root string) map[string][]string {
	users := map[string][]string{}
	if b := cfg.Agents.Judge.Backend; cfg.IsProvider(b) {
		users[b] = append(users[b], UserJudge)
	}
	if b := cfg.Agents.Triage.Backend; cfg.IsProvider(b) {
		users[b] = append(users[b], UserTriage)
	}
	if b := cfg.Agents.Interpreter.Backend; cfg.IsProvider(b) {
		users[b] = append(users[b], UserInterpreter)
	}
	if n := cfg.Lessons.Distiller.Provider; cfg.IsProvider(n) {
		users[n] = append(users[n], UserDistiller)
	}
	for _, n := range council.RosterProviders(root) {
		if cfg.IsProvider(n) {
			users[n] = append(users[n], UserCouncil)
		}
	}
	return users
}

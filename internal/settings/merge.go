package settings

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
)

// A change is made to the settings as the page showed them (was), and lands
// on the settings as the integration branch has them (theirs), which may
// have changed meanwhile: on GitHub, or here and pushed. What the person
// changed is taken from the change; everything else from the branch. So a
// change of the test command does not put back a merge strategy someone
// else changed.

// Conflict says the person and the integration branch both changed the same
// thing, differently: nothing is changed.
type Conflict struct {
	What string
}

func (c *Conflict) Error() string {
	return fmt.Sprintf("%s was changed on the integration branch too, since the page was opened: open the settings again and make the change to them as they are now", c.What)
}

func pick[T comparable](was, mine, theirs T) T {
	if mine != was {
		return mine
	}
	return theirs
}

func pickInt(was, mine, theirs *int) *int {
	value := func(n *int) int {
		if n == nil || *n <= 0 {
			return 0
		}
		return *n
	}
	if value(mine) != value(was) {
		return mine
	}
	return theirs
}

func pickFloat(was, mine, theirs *float64) *float64 {
	value := func(n *float64) float64 {
		if n == nil {
			return 0
		}
		return *n
	}
	if value(mine) != value(was) {
		return mine
	}
	return theirs
}

// pickRole takes each setting of an agent the person changed, and the
// others as the branch has them.
// pickLimits are the limits of the backends with what the person changed,
// backend by backend: a limit is a number, or none.
func pickLimits(was, mine, theirs map[string]int) map[string]int {
	limit := func(m map[string]int, backend string) *int {
		if n, ok := m[backend]; ok {
			return &n
		}
		return nil
	}
	backends := map[string]bool{}
	for _, m := range []map[string]int{was, mine, theirs} {
		for backend := range m {
			backends[backend] = true
		}
	}
	out := map[string]int{}
	for backend := range backends {
		w, m, t := limit(was, backend), limit(mine, backend), limit(theirs, backend)
		picked := t
		if (m == nil) != (w == nil) || (m != nil && *m != *w) {
			picked = m
		}
		if picked != nil {
			out[backend] = *picked
		}
	}
	return out
}

func pickRole(was, mine, theirs AgentRole) AgentRole {
	return AgentRole{
		Backend: pick(was.Backend, mine.Backend, theirs.Backend),
		Model:   pick(was.Model, mine.Model, theirs.Model),
		Effort:  pick(was.Effort, mine.Effort, theirs.Effort),
		Minutes: pickInt(was.Minutes, mine.Minutes, theirs.Minutes),
		USD:     pickFloat(was.USD, mine.USD, theirs.USD),
	}
}

// mergeRoster returns the roster on the branch with what the person changed.
// The roles are one thing: changed on both sides, differently, they are a
// conflict.
func mergeRoster(was, mine, theirs *Roster) (*Roster, error) {
	merged := *theirs
	merged.Language = pick(was.Language, mine.Language, theirs.Language)
	merged.Model = pick(was.Model, mine.Model, theirs.Model)
	merged.Provider = pick(was.Provider, mine.Provider, theirs.Provider)
	merged.Effort = pick(was.Effort, mine.Effort, theirs.Effort)
	merged.Limits = Limits{
		Topics:         pickInt(was.Limits.Topics, mine.Limits.Topics, theirs.Limits.Topics),
		Disputes:       pickInt(was.Limits.Disputes, mine.Limits.Disputes, theirs.Limits.Disputes),
		DisputeRounds:  pickInt(was.Limits.DisputeRounds, mine.Limits.DisputeRounds, theirs.Limits.DisputeRounds),
		Calls:          pickInt(was.Limits.Calls, mine.Limits.Calls, theirs.Limits.Calls),
		Parallel:       pickInt(was.Limits.Parallel, mine.Limits.Parallel, theirs.Limits.Parallel),
		TimeoutSeconds: pickInt(was.Limits.TimeoutSeconds, mine.Limits.TimeoutSeconds, theirs.Limits.TimeoutSeconds),
		WritingTimeoutSeconds: pickInt(was.Limits.WritingTimeoutSeconds, mine.Limits.WritingTimeoutSeconds,
			theirs.Limits.WritingTimeoutSeconds),
	}
	if !sameRoles(mine.Roles, was.Roles) {
		if !sameRoles(theirs.Roles, was.Roles) && !sameRoles(theirs.Roles, mine.Roles) {
			return nil, &Conflict{What: "the council's roles"}
		}
		merged.Roles = mine.Roles
	}
	return &merged, nil
}

// sameRoles compares roles as the file has them: what From says is how the
// page got there, and a stance by its text.
func sameRoles(a, b []Role) bool {
	norm := func(roles []Role) []Role {
		out := make([]Role, len(roles))
		for i, role := range roles {
			role.From = ""
			role.ID, role.Title, role.Model, role.Effort = strings.TrimSpace(role.ID), strings.TrimSpace(role.Title), strings.TrimSpace(role.Model), strings.TrimSpace(role.Effort)
			role.Provider = strings.TrimSpace(role.Provider)
			role.Stance = strings.TrimSpace(role.Stance)
			var owns []string
			for _, entry := range role.Owns {
				if entry = strings.TrimSpace(entry); entry != "" {
					owns = append(owns, entry)
				}
			}
			role.Owns = owns
			out[i] = role
		}
		return out
	}
	return reflect.DeepEqual(norm(a), norm(b))
}

// mergeConfig returns the part of the configuration on the branch with what
// the person changed. A repo the person changed that the branch no longer
// has is a conflict.
func mergeConfig(was, mine, theirs *Config) (*Config, error) {
	merged := *theirs
	merged.Name = pick(was.Name, mine.Name, theirs.Name)
	merged.Description = pick(was.Description, mine.Description, theirs.Description)
	merged.Agents = Agents{
		Implementer: pickRole(was.Agents.Implementer, mine.Agents.Implementer, theirs.Agents.Implementer),
		Reviewer:    pickRole(was.Agents.Reviewer, mine.Agents.Reviewer, theirs.Agents.Reviewer),
		Resolver:    pickRole(was.Agents.Resolver, mine.Agents.Resolver, theirs.Agents.Resolver),
		Tester:      pickRole(was.Agents.Tester, mine.Agents.Tester, theirs.Agents.Tester),
		Judge:       pickRole(was.Agents.Judge, mine.Agents.Judge, theirs.Agents.Judge),
		Triage:      pickRole(was.Agents.Triage, mine.Agents.Triage, theirs.Agents.Triage),
		Interpreter: pickRole(was.Agents.Interpreter, mine.Agents.Interpreter, theirs.Agents.Interpreter),
	}
	merged.Review = Review{
		ScoreThreshold: pickInt(was.Review.ScoreThreshold, mine.Review.ScoreThreshold, theirs.Review.ScoreThreshold),
		MergeStrategy:  pick(was.Review.MergeStrategy, mine.Review.MergeStrategy, theirs.Review.MergeStrategy),
		Written: WrittenTests{
			Enabled:       pick(was.Review.Written.Enabled, mine.Review.Written.Enabled, theirs.Review.Written.Enabled),
			MaxTests:      pickInt(was.Review.Written.MaxTests, mine.Review.Written.MaxTests, theirs.Review.Written.MaxTests),
			FailurePolicy: pick(was.Review.Written.FailurePolicy, mine.Review.Written.FailurePolicy, theirs.Review.Written.FailurePolicy),
			MaxRedo:       pickSet(was.Review.Written.MaxRedo, mine.Review.Written.MaxRedo, theirs.Review.Written.MaxRedo),
		},
	}
	merged.Retries = Retries{
		ReviewAttempts: pickInt(was.Retries.ReviewAttempts, mine.Retries.ReviewAttempts, theirs.Retries.ReviewAttempts),
		Worker:         pickRetries(was.Retries.Worker, mine.Retries.Worker, theirs.Retries.Worker),
	}
	merged.VerifyMinutes = pickInt(was.VerifyMinutes, mine.VerifyMinutes, theirs.VerifyMinutes)
	wb, mb, tb := was.Engine.Budget, mine.Engine.Budget, theirs.Engine.Budget
	wa, ma, ta := was.Engine.Anomalies, mine.Engine.Anomalies, theirs.Engine.Anomalies
	merged.Engine = Engine{
		MaxParallel:   pickInt(was.Engine.MaxParallel, mine.Engine.MaxParallel, theirs.Engine.MaxParallel),
		MaxPerBackend: pickLimits(was.Engine.MaxPerBackend, mine.Engine.MaxPerBackend, theirs.Engine.MaxPerBackend),
		Budget: Budget{
			LaneUSD:     pickFloat(wb.LaneUSD, mb.LaneUSD, tb.LaneUSD),
			LaneMinutes: pickFloat(wb.LaneMinutes, mb.LaneMinutes, tb.LaneMinutes),
			RunUSD:      pickFloat(wb.RunUSD, mb.RunUSD, tb.RunUSD),
			RunMinutes:  pickFloat(wb.RunMinutes, mb.RunMinutes, tb.RunMinutes),
		},
		Anomalies: Anomalies{
			Rounds:   pickSet(wa.Rounds, ma.Rounds, ta.Rounds),
			Spike:    pickSet(wa.Spike, ma.Spike, ta.Spike),
			Repeated: pickSet(wa.Repeated, ma.Repeated, ta.Repeated),
		},
		Triages: pickSet(was.Engine.Triages, mine.Engine.Triages, theirs.Engine.Triages),
	}
	merged.HighRisk = HighRisk{
		Paths:           pickList(was.HighRisk.Paths, mine.HighRisk.Paths, theirs.HighRisk.Paths),
		DeleteThreshold: pickInt(was.HighRisk.DeleteThreshold, mine.HighRisk.DeleteThreshold, theirs.HighRisk.DeleteThreshold),
	}
	// The providers are one setting: what the person left, where they
	// changed it.
	merged.Providers = theirs.Providers
	if !sameProviders(mine.Providers, was.Providers) {
		merged.Providers = mine.Providers
	}
	merged.Distiller = Distiller{
		Provider: pick(was.Distiller.Provider, mine.Distiller.Provider, theirs.Distiller.Provider),
		Model:    pick(was.Distiller.Model, mine.Distiller.Model, theirs.Distiller.Model),
	}
	wg, mg, tg := was.Guardrails, mine.Guardrails, theirs.Guardrails
	merged.Guardrails = Guardrails{
		Injection: Injection{
			Classifier: pick(wg.Injection.Classifier, mg.Injection.Classifier, tg.Injection.Classifier),
			Threshold:  pickSet(wg.Injection.Threshold, mg.Injection.Threshold, tg.Injection.Threshold),
		},
		Moderation: Moderation{
			Paths:  pickList(wg.Moderation.Paths, mg.Moderation.Paths, tg.Moderation.Paths),
			Action: pick(wg.Moderation.Action, mg.Moderation.Action, tg.Moderation.Action),
			Policy: pickPolicy(wg.Moderation.Policy, mg.Moderation.Policy, tg.Moderation.Policy),
		},
		PersonalData: PersonalData{Reader: pick(wg.PersonalData.Reader, mg.PersonalData.Reader, tg.PersonalData.Reader)},
		Egress: Egress{
			Sources:     pickList(wg.Egress.Sources, mg.Egress.Sources, tg.Egress.Sources),
			ModuleHosts: pickList(wg.Egress.ModuleHosts, mg.Egress.ModuleHosts, tg.Egress.ModuleHosts),
		},
	}

	byName := func(repos []RepoCommands, name string) *RepoCommands {
		for i := range repos {
			if repos[i].Name == name {
				return &repos[i]
			}
		}
		return nil
	}
	merged.Repos = make([]RepoCommands, len(theirs.Repos))
	copy(merged.Repos, theirs.Repos)
	for i := range merged.Repos {
		there := &merged.Repos[i]
		mineRepo, wasRepo := byName(mine.Repos, there.Name), byName(was.Repos, there.Name)
		if mineRepo == nil || wasRepo == nil {
			continue
		}
		there.Setup = pick(wasRepo.Setup, mineRepo.Setup, there.Setup)
		there.Build = pick(wasRepo.Build, mineRepo.Build, there.Build)
		there.Test = pick(wasRepo.Test, mineRepo.Test, there.Test)
	}
	for _, repo := range mine.Repos {
		if byName(theirs.Repos, repo.Name) != nil {
			continue
		}
		if wasRepo := byName(was.Repos, repo.Name); wasRepo == nil || *wasRepo != repo {
			return nil, &Conflict{What: fmt.Sprintf("the repo %q", repo.Name)}
		}
	}
	return &merged, nil
}

// pickList is a list as the person left it when they changed it, as the
// branch has it otherwise: the list is one setting, not its items.
func pickList(was, mine, theirs []string) []string {
	if !slices.Equal(linesOf(mine), linesOf(was)) {
		return mine
	}
	return theirs
}

// sameProviders says two lists of providers read the same: by name, with
// what each says, the spaces around them aside.
func sameProviders(a, b []ProviderSettings) bool {
	norm := func(list []ProviderSettings) map[string]ProviderSettings {
		out := map[string]ProviderSettings{}
		for _, p := range list {
			p.Name, p.API, p.BaseURL, p.KeyEnv, p.Model, p.From = strings.TrimSpace(p.Name), strings.TrimSpace(p.API), strings.TrimSpace(p.BaseURL), strings.TrimSpace(p.KeyEnv), strings.TrimSpace(p.Model), ""
			out[p.Name] = p
		}
		return out
	}
	return reflect.DeepEqual(norm(a), norm(b))
}

// pickPolicy is the moderation policy as the person left it when they
// changed it, as the branch has it otherwise: a policy that reads the same
// once trimmed is not changed.
func pickPolicy(was, mine, theirs string) string {
	if policyOf(mine) != policyOf(was) {
		return mine
	}
	return theirs
}

// pickSet is a number whose absence is its default and whose 0 is a choice
// of its own (an anomaly rule turned off), as the person set it when they
// changed it.
func pickSet[T comparable](was, mine, theirs *T) *T {
	same := func(a, b *T) bool {
		if a == nil || b == nil {
			return a == nil && b == nil
		}
		return *a == *b
	}
	if !same(mine, was) {
		return mine
	}
	return theirs
}

// pickRetries is pickInt for a count where 0 is a value: none.
func pickRetries(was, mine, theirs *int) *int {
	value := func(n *int) int {
		if n == nil {
			return -1
		}
		return *n
	}
	if value(mine) != value(was) {
		return mine
	}
	return theirs
}

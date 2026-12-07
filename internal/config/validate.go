package config

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/silver2dream/ai-workflow-kit/internal/claudecli"
	"github.com/silver2dream/ai-workflow-kit/internal/ticket"
)

// ValidationError says what is wrong with one field of the configuration.
type ValidationError struct {
	Field    string
	Message  string
	Expected string
}

func (e ValidationError) Error() string {
	if e.Expected != "" {
		return fmt.Sprintf("%s: %s (expected: %s)", e.Field, e.Message, e.Expected)
	}
	return fmt.Sprintf("%s: %s", e.Field, e.Message)
}

var agentName = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

// AgentModels are the models a custom agent may name.
var AgentModels = []string{"haiku", "sonnet", "opus"}

// AgentTriggers are the points of the workflow a custom agent may be tied to.
var AgentTriggers = []string{"review_pr", "check_result", "dispatch_worker"}

func sortedKeys(m map[string]int) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func oneOf(value string, known []string) bool {
	for _, candidate := range known {
		if value == candidate {
			return true
		}
	}
	return false
}

// Validate checks that the configuration says what a run needs: what the
// project is, where work goes, and repos and custom agents that are well
// formed. It returns every problem it finds, in the order of the file.
func (c *Config) Validate() []ValidationError {
	var errors []ValidationError
	missing := func(field string) {
		errors = append(errors, ValidationError{Field: field, Message: "required field is missing"})
	}

	if c.Project.Name == "" {
		missing("project.name")
	}
	switch c.Project.Type {
	case "monorepo", "single-repo":
	case "":
		errors = append(errors, ValidationError{Field: "project.type", Message: "required field is missing", Expected: "monorepo or single-repo"})
	default:
		errors = append(errors, ValidationError{Field: "project.type", Message: fmt.Sprintf("invalid value: %s", c.Project.Type), Expected: "monorepo or single-repo"})
	}
	if c.Git.IntegrationBranch == "" {
		missing("git.integration_branch")
	}

	// A label under another name: half of the workflow would look for the
	// new name and the other half write the old one, and every ticket would
	// be refused at dispatch. Said here, before a run starts.
	fixed := DefaultLabels()
	for _, label := range []struct{ key, name, fixed string }{
		{"task", c.GitHub.Labels.Task, fixed.Task},
		{"in_progress", c.GitHub.Labels.InProgress, fixed.InProgress},
		{"pr_ready", c.GitHub.Labels.PRReady, fixed.PRReady},
		{"worker_failed", c.GitHub.Labels.WorkerFailed, fixed.WorkerFailed},
		{"needs_human_review", c.GitHub.Labels.NeedsHumanReview, fixed.NeedsHumanReview},
		{"review_failed", c.GitHub.Labels.ReviewFailed, fixed.ReviewFailed},
		{"merge_conflict", c.GitHub.Labels.MergeConflict, fixed.MergeConflict},
		{"needs_rebase", c.GitHub.Labels.NeedsRebase, fixed.NeedsRebase},
		{"completed", c.GitHub.Labels.Completed, fixed.Completed},
	} {
		if label.name != "" && label.name != label.fixed {
			errors = append(errors, ValidationError{
				Field:    "github.labels." + label.key,
				Message:  fmt.Sprintf("the label cannot be renamed (%q): the workflow writes it under its own name. Remove the key", label.name),
				Expected: label.fixed,
			})
		}
	}

	builtin := map[string]bool{}
	for _, name := range c.Agents.Builtin {
		builtin[name] = true
	}
	seen := map[string]bool{}
	for i, agent := range c.Agents.Custom {
		field := func(name string) string { return fmt.Sprintf("agents.custom[%d].%s", i, name) }
		if agent.Name == "" {
			missing(field("name"))
		} else {
			if !agentName.MatchString(agent.Name) {
				errors = append(errors, ValidationError{Field: field("name"), Message: fmt.Sprintf("invalid name: %s", agent.Name),
					Expected: "lowercase letters, digits, hyphens (must start with letter)"})
			}
			if builtin[agent.Name] {
				errors = append(errors, ValidationError{Field: field("name"), Message: fmt.Sprintf("name '%s' collides with built-in agent", agent.Name)})
			}
			if seen[agent.Name] {
				errors = append(errors, ValidationError{Field: field("name"), Message: fmt.Sprintf("duplicate agent name: %s", agent.Name)})
			}
			seen[agent.Name] = true
		}
		if agent.Description == "" {
			missing(field("description"))
		}
		if agent.Model != "" && !oneOf(agent.Model, AgentModels) {
			errors = append(errors, ValidationError{Field: field("model"), Message: fmt.Sprintf("invalid model: %s", agent.Model), Expected: "haiku, sonnet, or opus"})
		}
		if agent.Trigger != "" && !oneOf(agent.Trigger, AgentTriggers) {
			errors = append(errors, ValidationError{Field: field("trigger"), Message: fmt.Sprintf("invalid trigger: %s", agent.Trigger),
				Expected: "review_pr, check_result, or dispatch_worker"})
		}
	}

	for i, repo := range c.Repos {
		if repo.Name == "" {
			missing(fmt.Sprintf("repos[%d].name", i))
		}
		if repo.Path == "" {
			missing(fmt.Sprintf("repos[%d].path", i))
		}
		if repo.Type != "" && !oneOf(repo.Type, []string{"root", "directory", "submodule"}) {
			errors = append(errors, ValidationError{Field: fmt.Sprintf("repos[%d].type", i), Message: fmt.Sprintf("invalid value: %s", repo.Type),
				Expected: "root, directory, or submodule"})
		}
	}
	// A backend the engine runs no agent on, or one that may run none: the
	// first would bound nothing, the second would never run its roles.
	for _, backend := range sortedKeys(c.Engine.MaxPerBackend) {
		field := "engine.max_per_backend." + backend
		if !oneOf(backend, AgentBackends) {
			errors = append(errors, ValidationError{Field: field, Message: fmt.Sprintf("unknown backend: %s", backend), Expected: strings.Join(AgentBackends, ", ")})
		} else if limit := c.Engine.MaxPerBackend[backend]; limit < 1 {
			errors = append(errors, ValidationError{Field: field, Message: fmt.Sprintf("invalid limit: %d: a backend that may run no step never runs its roles", limit), Expected: "1 or more"})
		}
	}
	// A budget below 0 is a slip of the pen, not "no bound" (that is 0).
	for _, b := range []struct {
		key   string
		value float64
	}{
		{"run_usd", c.Engine.Budget.RunUSD}, {"run_minutes", c.Engine.Budget.RunMinutes},
		{"lane_usd", c.Engine.Budget.LaneUSD}, {"lane_minutes", c.Engine.Budget.LaneMinutes},
	} {
		if b.value < 0 {
			errors = append(errors, ValidationError{Field: "engine.budget." + b.key, Message: fmt.Sprintf("invalid value: %v", b.value), Expected: "0 (no bound) or more"})
		}
	}
	// An anomaly rule below 0 is a slip of the pen, not "off" (that is 0).
	rounds, spike, repeated := c.Engine.Anomalies.Thresholds()
	for _, a := range []struct {
		key   string
		value float64
	}{{"rounds", float64(rounds)}, {"spike", spike}, {"repeated", float64(repeated)}} {
		if a.value < 0 {
			errors = append(errors, ValidationError{Field: "engine.anomalies." + a.key, Message: fmt.Sprintf("invalid value: %v", a.value), Expected: "0 (off) or more"})
		}
	}
	// A run that uses less than the usual is no spike: below 1 time, every
	// other run would pause its lane.
	if spike > 0 && spike < 1 {
		errors = append(errors, ValidationError{Field: "engine.anomalies.spike", Message: fmt.Sprintf("invalid value: %v", spike), Expected: "0 (off), or 1 or more"})
	}
	// The tests written of a change (review.jittest). A policy that is
	// neither would be taken for warn, unnoticed; and every time the tests
	// are sent back is one more run of the tester and of the reviewer. How
	// many test files are written has no limit here: tests are written to
	// test a change through, and the tester's time and the ticket's budget
	// are what bound them.
	written := c.Review.JiTTest
	if written.FailurePolicy != "" && !oneOf(written.FailurePolicy, FailurePolicies) {
		errors = append(errors, ValidationError{Field: "review.jittest.failure_policy", Message: fmt.Sprintf("invalid value: %s", written.FailurePolicy), Expected: "warn or block"})
	}
	if written.MaxRedo != nil && (*written.MaxRedo < 0 || *written.MaxRedo > MaxRedos) {
		errors = append(errors, ValidationError{Field: "review.jittest.max_redo", Message: fmt.Sprintf("invalid value: %d", *written.MaxRedo), Expected: fmt.Sprintf("0 (never sent back) to %d", MaxRedos)})
	}
	if !oneOf(c.Isolation, []string{"", IsolationContainer, IsolationHost}) {
		errors = append(errors, ValidationError{Field: "isolation", Message: fmt.Sprintf("invalid value: %s", c.Isolation), Expected: "container or host"})
	}
	// A high-risk path is a glob as a ticket's paths are: one written another
	// way would match nothing, and mark nothing high risk.
	for i, glob := range c.Guardrails.HighRisk.Paths {
		if err := ticket.CheckGlob(glob); err != nil {
			errors = append(errors, ValidationError{Field: fmt.Sprintf("guardrails.high_risk.paths[%d]", i), Message: err.Error(), Expected: "a path from the project's root, with *, ? and ** only"})
		}
	}
	// What the egress settings add is a host by its name: the proxy looks a
	// host up as it is written, so a URL or a pattern would match nothing.
	for key, hosts := range map[string][]string{"sources": c.Guardrails.Egress.Sources, "module_hosts": c.Guardrails.Egress.ModuleHosts} {
		for i, host := range hosts {
			if !IsHostName(host) {
				errors = append(errors, ValidationError{Field: fmt.Sprintf("guardrails.egress.%s[%d]", key, i), Message: fmt.Sprintf("not a host name: %q", host), Expected: "the name of a host, such as packages.example.com (no https://, no port, no path, no *)"})
			}
		}
	}
	// A classifier that is misspelt would be none at all, and a threshold of 0
	// would stop every text: both are said, not guessed at.
	injection := c.Guardrails.Injection
	if why, gone := RemovedClassifiers[injection.Classifier]; gone {
		errors = append(errors, ValidationError{Field: "guardrails.injection.classifier", Message: fmt.Sprintf("%s was taken out of awkit: %s", injection.Classifier, why), Expected: strings.Join(Classifiers, ", ")})
	} else if !oneOf(injection.Classifier, append([]string{""}, Classifiers...)) {
		errors = append(errors, ValidationError{Field: "guardrails.injection.classifier", Message: fmt.Sprintf("invalid value: %s", injection.Classifier), Expected: strings.Join(Classifiers, ", ")})
	}
	if t := injection.Threshold; t != nil && !(*t > 0 && *t <= 1) {
		errors = append(errors, ValidationError{Field: "guardrails.injection.threshold", Message: fmt.Sprintf("invalid value: %v", *t), Expected: "a score above 0 and at most 1 (0.8 when it is left out)"})
	}
	// A moderated path is a glob as a high-risk path is; an action that is
	// misspelt would be taken for the milder one, and a reader that is
	// misspelt for none.
	moderation := c.Guardrails.Moderation
	for i, glob := range moderation.Paths {
		if err := ticket.CheckGlob(glob); err != nil {
			errors = append(errors, ValidationError{Field: fmt.Sprintf("guardrails.moderation.paths[%d]", i), Message: err.Error(), Expected: "a path from the project's root, with *, ? and ** only"})
		}
	}
	if !oneOf(moderation.Action, append([]string{""}, ModerationActions...)) {
		errors = append(errors, ValidationError{Field: "guardrails.moderation.action", Message: fmt.Sprintf("invalid value: %s", moderation.Action), Expected: strings.Join(ModerationActions, " or ")})
	}
	if n := utf8.RuneCountInString(moderation.Policy); n > MaxModerationPolicy {
		errors = append(errors, ValidationError{Field: "guardrails.moderation.policy", Message: fmt.Sprintf("it is %d characters long", n), Expected: fmt.Sprintf("at most %d characters: it is given to the moderator with every text it reads", MaxModerationPolicy)})
	}
	if reader := c.Guardrails.PersonalData.Reader; !oneOf(reader, append([]string{""}, PersonalReaders...)) {
		errors = append(errors, ValidationError{Field: "guardrails.personal_data.reader", Message: fmt.Sprintf("invalid value: %s", reader), Expected: strings.Join(PersonalReaders, " or ")})
	}
	if !claudecli.ValidEffort(c.Worker.ClaudeCode.Effort) {
		errors = append(errors, ValidationError{Field: "worker.claude_code.effort", Message: fmt.Sprintf("invalid effort: %s", c.Worker.ClaudeCode.Effort),
			Expected: claudecli.EffortHint})
	}
	errors = append(errors, c.validateProviders()...)
	errors = append(errors, c.validateAgy()...)
	return errors
}

// validateAgy refuses a role with tools on agy where the agents run in
// containers: agy runs on this computer only, for now (design.md §5.5,
// "設計（5.2）": in containers it is task 5.2b). The roles with no tools run
// on this computer in either mode. The resolver follows the implementer's
// backend where it names none.
func (c *Config) validateAgy() []ValidationError {
	if !c.InContainers() {
		return nil
	}
	var errors []ValidationError
	for _, r := range []struct{ key, backend string }{
		{"agents.implementer.backend", c.ImplementerAsWritten().Backend},
		{"agents.reviewer.backend", c.Agents.Reviewer.Backend},
		{"agents.resolver.backend", c.Agents.Resolver.Backend},
		{"agents.tester.backend", c.Agents.Tester.Backend},
	} {
		if r.backend == BackendAgy {
			errors = append(errors, ValidationError{Field: r.key, Message: "agy runs on this computer only, for now: not in the agents' containers (isolation: container)",
				Expected: "isolation: host, or claude-code or codex for this role"})
		}
	}
	return errors
}

// ValidatePaths checks that the path of every repo exists under baseDir.
func (c *Config) ValidatePaths(baseDir string) []ValidationError {
	var errors []ValidationError
	for i, repo := range c.Repos {
		if _, err := os.Stat(filepath.Join(baseDir, repo.Path)); os.IsNotExist(err) {
			errors = append(errors, ValidationError{Field: fmt.Sprintf("repos[%d].path", i), Message: fmt.Sprintf("path does not exist: %s", repo.Path)})
		}
	}
	return errors
}

// providerName is a name a provider may have.
var providerName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

// ProviderNamed says whether a name is one a provider may have: none of the
// agent CLIs' names.
func ProviderNamed(name string) bool {
	return providerName.MatchString(name) && name != ClaudeProvider && !oneOf(name, AgentBackends)
}

// envName is the name of an environment variable.
var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

// validateProviders checks the providers, and the roles that name one
// (design.md §5.5, 5.1): a provider an address awkit could send a key to
// over plain HTTP, or that reads its key from nowhere, would fail the first
// question, or worse.
func (c *Config) validateProviders() []ValidationError {
	var errors []ValidationError
	names := make([]string, 0, len(c.Providers))
	for name := range c.Providers {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		p := c.Providers[name]
		at := "providers." + name
		switch {
		case !providerName.MatchString(name):
			errors = append(errors, ValidationError{Field: at, Message: fmt.Sprintf("not a provider's name: %q", name), Expected: "lowercase letters, digits and dashes, starting with a letter, at most 32"})
		case name == ClaudeProvider || oneOf(name, AgentBackends):
			errors = append(errors, ValidationError{Field: at, Message: fmt.Sprintf("%s is the name of an agent CLI", name), Expected: "a name of the project's own, such as openai"})
		}
		if !oneOf(p.API, ProviderAPIs) {
			errors = append(errors, ValidationError{Field: at + ".api", Message: fmt.Sprintf("invalid value: %q", p.API), Expected: strings.Join(ProviderAPIs, ", ")})
		}
		if problem := baseURLProblem(p.BaseURL); problem != "" {
			errors = append(errors, ValidationError{Field: at + ".base_url", Message: problem, Expected: "an https:// address, such as https://api.openai.com/v1 (http:// only on this computer: localhost, 127.0.0.1)"})
		}
		if !envName.MatchString(p.KeyEnv) {
			errors = append(errors, ValidationError{Field: at + ".key_env", Message: fmt.Sprintf("not the name of an environment variable: %q", p.KeyEnv), Expected: "the name of the environment variable that holds the key, such as OPENAI_API_KEY (the key itself is never written here)"})
		}
		if pr := p.USDPerMillion; pr != nil && (pr.Input < 0 || pr.Output < 0 || pr.Cached < 0) {
			errors = append(errors, ValidationError{Field: at + ".usd_per_million", Message: "a price below 0", Expected: "dollars a million tokens, 0 or more"})
		}
	}
	if b := c.Agents.Judge.Backend; b != "" && !oneOf(b, AgentBackends) && !c.IsProvider(b) {
		errors = append(errors, ValidationError{Field: "agents.judge.backend", Message: fmt.Sprintf("invalid value: %s", b), Expected: strings.Join(AgentBackends, ", ") + ", or the name of one of providers"})
	}
	if name := c.Lessons.Distiller.Provider; !OnCLI(name) && !c.IsProvider(name) {
		errors = append(errors, ValidationError{Field: "lessons.distiller.provider", Message: fmt.Sprintf("invalid value: %s", name), Expected: "claude (the Claude CLI), agy (the agy CLI), or the name of one of providers"})
	}
	// A role on a provider asks on its own model, or the provider's: with
	// neither, its first question would fail.
	for _, use := range []struct{ field, provider, model string }{
		{"agents.judge.model", c.Agents.Judge.Backend, c.Agents.Judge.Model},
		{"lessons.distiller.model", c.Lessons.Distiller.Provider, c.Lessons.Distiller.Model},
	} {
		if c.IsProvider(use.provider) && strings.TrimSpace(use.model) == "" && strings.TrimSpace(c.Providers[use.provider].Model) == "" {
			errors = append(errors, ValidationError{Field: use.field, Message: fmt.Sprintf("no model: the provider %s names none either", use.provider), Expected: fmt.Sprintf("a model of %s here, or providers.%s.model", use.provider, use.provider)})
		}
	}
	return errors
}

// baseURLProblem says what keeps an address from being a provider's: one a
// key is sent to in the clear is one on this computer alone.
func baseURLProblem(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return "no address"
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return fmt.Sprintf("not an address: %q", raw)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Sprintf("an address with a user, a query or a fragment: %q", raw)
	}
	switch u.Scheme {
	case "https":
		return ""
	case "http":
		switch strings.ToLower(u.Hostname()) {
		case "localhost", "127.0.0.1", "::1":
			return ""
		}
		return fmt.Sprintf("%s is sent the key in the clear: only an address on this computer may be http://", raw)
	}
	return fmt.Sprintf("not an http(s) address: %q", raw)
}

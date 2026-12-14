package settings

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/silver2dream/ai-workflow-kit/internal/agent"
	"github.com/silver2dream/ai-workflow-kit/internal/agycli"
	"github.com/silver2dream/ai-workflow-kit/internal/claudecli"
	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/layout"
	"github.com/silver2dream/ai-workflow-kit/internal/migrate"
	"gopkg.in/yaml.v3"
)

// Config is the part of a project's configuration a person changes in the
// workbench: what the project is called, how each repo is built and tested,
// who writes the code, and how the work is reviewed. The repos and branches
// are shown and not changed: a repo that moved or a branch that is not on
// GitHub stops every run, and is changed in the file, where it is checked.
type Config struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	// Integration and Release are the branches; shown, not changed.
	Integration string         `json:"integration_branch"`
	Release     string         `json:"release_branch"`
	Repos       []RepoCommands `json:"repos"`
	// Agents are the engine's reviewer and resolver.
	Agents  Agents  `json:"agents"`
	Review  Review  `json:"review"`
	Retries Retries `json:"retries"`
	// VerifyMinutes bounds one build, test or setup command; nil for the
	// default.
	VerifyMinutes *int `json:"verify_minutes"`
	// Engine is how much the engine does at once.
	Engine Engine `json:"engine"`
	// HighRisk is what the project adds to the built-in rules of a change
	// that waits for its owner's approval.
	HighRisk HighRisk `json:"high_risk"`
	// Guardrails are the rest of the guardrails a person sets (design.md
	// §9.8, "設計（4.5）").
	Guardrails Guardrails `json:"guardrails"`
	// Providers are the APIs of other vendors (providers), by their names
	// in order (design.md §5.5, 5.1).
	Providers []ProviderSettings `json:"providers"`
	// Distiller is who distills the lessons (lessons.distiller).
	Distiller Distiller `json:"distiller"`
}

// ProviderSettings is a provider as the page edits it. Its key is not
// here: KeyEnv names the environment variable that holds it.
type ProviderSettings struct {
	Name    string `json:"name"`
	API     string `json:"api"`
	BaseURL string `json:"base_url"`
	KeyEnv  string `json:"key_env"`
	Model   string `json:"model"`
	// InputUSD, OutputUSD and CachedUSD are dollars a million tokens; nil
	// is not known.
	InputUSD  *float64 `json:"input_usd"`
	OutputUSD *float64 `json:"output_usd"`
	CachedUSD *float64 `json:"cached_usd"`
	// From is the name the file has for it, for one whose name was changed:
	// it keeps its place and its comments.
	From string `json:"from,omitempty"`
}

// Distiller is lessons.distiller's provider and model: "" is the Claude CLI,
// and its default model.
type Distiller struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
}

// Guardrails are what judges what an agent is to read
// (guardrails.injection), the product's content (guardrails.moderation),
// who reads what a run writes to GitHub for personal data
// (guardrails.personal_data), and what a container may reach besides the
// built-in hosts (guardrails.egress). "" and nil are the defaults.
type Guardrails struct {
	Injection    Injection    `json:"injection"`
	Moderation   Moderation   `json:"moderation"`
	PersonalData PersonalData `json:"personal_data"`
	Egress       Egress       `json:"egress"`
}

// Injection is the second layer of injection detection: the classifier,
// and the score a text is stopped at.
type Injection struct {
	Classifier string   `json:"classifier"`
	Threshold  *float64 `json:"threshold"`
}

// Moderation is what of the product's content is read, what becomes of a
// change the moderator points at, and the owner's own word on what the
// product may say. No paths is no moderation.
type Moderation struct {
	Paths  []string `json:"paths"`
	Action string   `json:"action"`
	Policy string   `json:"policy"`
}

// PersonalData is who reads what a run writes to GitHub for the personal
// data no rule can tell.
type PersonalData struct {
	Reader string `json:"reader"`
}

// Egress is the package sources of the project's own and the hosts Go
// modules may come from, by host name.
type Egress struct {
	Sources     []string `json:"sources"`
	ModuleHosts []string `json:"module_hosts"`
}

// HighRisk is what the project adds to the high-risk rules
// (guardrails.high_risk): the paths a change to which waits for its owner,
// and how many deleted files do; nil for the default. It adds to the
// built-in rules, and cannot take one away.
type HighRisk struct {
	Paths           []string `json:"paths"`
	DeleteThreshold *int     `json:"delete_threshold"`
}

// Engine is how much the engine does at once (engine.max_parallel,
// engine.max_per_backend): nil is the default, one step at a time, and a
// backend the map leaves out has no limit of its own. And what its agents
// may spend, and the rules that pause a lane whose work looks wrong.
type Engine struct {
	MaxParallel   *int           `json:"max_parallel"`
	MaxPerBackend map[string]int `json:"max_per_backend"`
	Budget        Budget         `json:"budget"`
	Anomalies     Anomalies      `json:"anomalies"`
	// Triages is how often one ticket's steps' errors are triaged
	// (engine.triage.max): nil is the default, and 0 asks no model.
	Triages *int `json:"triages"`
}

// Budget is what a lane's ticket and a run may spend (engine.budget), in
// dollars of the costs reported and in minutes: nil is no bound, as 0 is.
type Budget struct {
	LaneUSD     *float64 `json:"lane_usd"`
	LaneMinutes *float64 `json:"lane_minutes"`
	RunUSD      *float64 `json:"run_usd"`
	RunMinutes  *float64 `json:"run_minutes"`
}

// Anomalies are the thresholds of the anomaly rules (engine.anomalies): nil
// is the default, and 0 turns a rule off.
type Anomalies struct {
	Rounds   *int     `json:"rounds"`
	Spike    *float64 `json:"spike"`
	Repeated *int     `json:"repeated"`
}

// RepoCommands are the commands that build and test a repo. The repo is
// named by Name; Path and Language are shown, not changed.
type RepoCommands struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	Language string `json:"language"`
	Setup    string `json:"setup"`
	Build    string `json:"build"`
	Test     string `json:"test"`
}

// Agents are the settings of the agents that write a ticket, review its
// pull request, resolve its conflict and write tests of its change
// (agents.implementer, agents.reviewer, agents.resolver, agents.tester):
// what is left empty keeps the role's default, and the reviewer's and the
// resolver's defaults follow the implementer.
//
// The implementer's are read from the keys they had before too
// (config.Config.ImplementerAsWritten), and written under agents.implementer
// alone: saving moves them.
type Agents struct {
	Implementer AgentRole `json:"implementer"`
	Reviewer    AgentRole `json:"reviewer"`
	Resolver    AgentRole `json:"resolver"`
	Tester      AgentRole `json:"tester"`
	// Judge is agents.judge: the small model that reads a text with no
	// tools, on a CLI or a provider.
	Judge AgentRole `json:"judge"`
	// Triage is agents.triage: the agent with no tools that says what
	// becomes of a ticket whose step ended with an error, on a CLI or a
	// provider.
	Triage AgentRole `json:"triage"`
	// Interpreter is agents.interpreter: the agent with no tools that turns
	// a person's plain words into a draft of commands, on a CLI or a
	// provider.
	Interpreter AgentRole `json:"interpreter"`
}

// AgentRole is one of them: the backend, its model and effort, and how long
// and how much one run may take; nil for the default.
type AgentRole struct {
	Backend string   `json:"backend"`
	Model   string   `json:"model"`
	Effort  string   `json:"effort"`
	Minutes *int     `json:"minutes"`
	USD     *float64 `json:"usd"`
}

// Review is how a pull request is reviewed and merged.
type Review struct {
	// ScoreThreshold is the score out of 10 a review has to give; nil for
	// the default.
	ScoreThreshold *int   `json:"score_threshold"`
	MergeStrategy  string `json:"merge_strategy"`
	// Written are the tests another agent writes of a change before its
	// review (review.jittest).
	Written WrittenTests `json:"jittest"`
}

// WrittenTests are the tests another agent, the tester, writes of a change
// before its review: whether they are written, how many files at most, what
// one that failed does, and how often the reviewer may send them back to
// the tester. nil and "" are the defaults: no number of files is no limit;
// 0 redos is none.
type WrittenTests struct {
	Enabled       bool   `json:"enabled"`
	MaxTests      *int   `json:"max_tests"`
	FailurePolicy string `json:"failure_policy"`
	MaxRedo       *int   `json:"max_redo"`
}

// Retries are how often work is tried again; nil for the default.
type Retries struct {
	// ReviewAttempts is how often a pull request may be sent back before
	// its ticket waits for a person.
	ReviewAttempts *int `json:"review_attempts"`
	// Worker is how often a Worker tries again after it failed, 0 for not
	// at all.
	Worker *int `json:"worker"`
}

// ConfigDefaults are what a configuration that leaves a value out gets, and
// the values a choice may take.
type ConfigDefaults struct {
	Backend        string `json:"backend"`
	Model          string `json:"model"`
	ScoreThreshold int    `json:"score_threshold"`
	MergeStrategy  string `json:"merge_strategy"`
	ReviewAttempts int    `json:"review_attempts"`
	WorkerRetries  int    `json:"worker_retries"`
	VerifyMinutes  int    `json:"verify_minutes"`
	MaxParallel    int    `json:"max_parallel"`
	// DeleteThreshold is how many deleted files make a change high risk.
	DeleteThreshold int `json:"delete_threshold"`
	// Anomalies are the anomaly rules' thresholds when the file sets none.
	Anomalies AnomalyDefaults `json:"anomalies"`
	// Triages is how often a ticket's errors are triaged when the file does
	// not say; MaxTriages, the most it may say.
	Triages    int      `json:"triages"`
	MaxTriages int      `json:"max_triages"`
	Backends   []string `json:"backends"`
	Strategies []string `json:"strategies"`
	Efforts    []string `json:"efforts"`
	// Agents are what the reviewer's and the resolver's settings may be;
	// their defaults follow the Worker, and the page works them out by the
	// rules of agent.Defaults.
	Agents AgentLimits `json:"agents"`
	// Written are the defaults and the limits of the tests written of a
	// change.
	Written WrittenDefaults `json:"jittest"`
	// Guardrails are the guardrails' defaults and the values a choice may
	// take.
	Guardrails GuardrailDefaults `json:"guardrails"`
	// Providers are what a provider may be: the APIs awkit speaks, the
	// names a provider may not have, and the Claude CLI's name.
	Providers ProviderDefaults `json:"providers"`
	// DistillerModel is the distiller's model where the file names none.
	DistillerModel string `json:"distiller_model"`
}

// ProviderDefaults are what a provider may be: Claude, Agy and Codex are the
// names of the agent CLIs of this computer a provider may also be.
type ProviderDefaults struct {
	APIs     []string `json:"apis"`
	Reserved []string `json:"reserved"`
	Claude   string   `json:"claude"`
	Agy      string   `json:"agy"`
	Codex    string   `json:"codex"`
}

// GuardrailDefaults are what the guardrails get when the file sets none, and
// the values each choice may take.
type GuardrailDefaults struct {
	Classifier  string   `json:"classifier"`
	Classifiers []string `json:"classifiers"`
	// Removed are the classifiers awkit took out, with why: a file that
	// names one is shown it, and told.
	Removed   map[string]string `json:"removed"`
	Threshold float64           `json:"threshold"`
	Action    string            `json:"action"`
	Actions   []string          `json:"actions"`
	// MaxPolicy is how long the moderation policy may be, in characters.
	MaxPolicy int      `json:"max_policy"`
	Reader    string   `json:"reader"`
	Readers   []string `json:"readers"`
}

// WrittenDefaults are what the tests written of a change get when the file
// sets none, the most redos it may set, and the policies there are. The
// number of test files has no default and no limit: none set is none.
type WrittenDefaults struct {
	FailurePolicy string   `json:"failure_policy"`
	MaxRedo       int      `json:"max_redo"`
	MaxRedoLimit  int      `json:"max_redo_limit"`
	Policies      []string `json:"policies"`
}

// AnomalyDefaults are the anomaly rules' thresholds when the file sets none.
type AnomalyDefaults struct {
	Rounds   int     `json:"rounds"`
	Spike    float64 `json:"spike"`
	Repeated int     `json:"repeated"`
}

// AgentLimits are what the settings of the engine's agents may be.
type AgentLimits struct {
	// Minutes is how long one run takes by default, and MaxMinutes how long
	// it may be set to take, by role.
	Minutes    map[string]int `json:"minutes"`
	MaxMinutes map[string]int `json:"max_minutes"`
	// CodexEfforts are the efforts codex takes (Efforts are Claude Code's),
	// AgyEfforts agy's.
	CodexEfforts []string `json:"codex_efforts"`
	AgyEfforts   []string `json:"agy_efforts"`
}

// DefaultsOfConfig returns what a configuration that leaves a value out gets.
func DefaultsOfConfig() ConfigDefaults {
	defaults := config.Default()
	return ConfigDefaults{
		Backend:         defaults.Worker.Backend,
		Model:           defaults.Worker.ClaudeCode.Model,
		ScoreThreshold:  defaults.Review.ScoreThreshold,
		MergeStrategy:   defaults.Review.MergeStrategy,
		ReviewAttempts:  defaults.Escalation.MaxReviewAttempts,
		WorkerRetries:   defaults.Escalation.RetryCount,
		VerifyMinutes:   defaults.Timeouts.VerifyMinutes,
		MaxParallel:     defaults.Engine.MaxParallel,
		DeleteThreshold: defaults.Guardrails.HighRisk.DeleteThreshold,
		Anomalies:       AnomalyDefaults{Rounds: config.DefaultRounds, Spike: config.DefaultSpike, Repeated: config.DefaultRepeated},
		Triages:         config.DefaultTriages,
		MaxTriages:      config.MaxTriages,
		Backends:        []string{"codex", "claude-code", "agy"},
		Strategies:      []string{"squash", "merge", "rebase"},
		Efforts:         claudecli.Efforts,
		Agents:          agentLimits(defaults),
		Written: WrittenDefaults{
			FailurePolicy: defaults.Review.JiTTest.FailurePolicy, MaxRedo: defaults.Review.JiTTest.Redos(),
			MaxRedoLimit: config.MaxRedos, Policies: config.FailurePolicies,
		},
		Providers: ProviderDefaults{APIs: config.ProviderAPIs, Reserved: append([]string{config.ClaudeProvider}, config.AgentBackends...),
			Claude: config.ClaudeProvider, Agy: config.AgyProvider, Codex: config.CodexProvider},
		DistillerModel: defaults.Lessons.Distiller.Model,
		Guardrails: GuardrailDefaults{
			Classifier: defaults.Guardrails.Injection.Classifier, Classifiers: config.Classifiers, Removed: config.RemovedClassifiers,
			Threshold: defaults.Guardrails.Injection.BlockAt(),
			Action:    config.ModerationFlag, Actions: config.ModerationActions, MaxPolicy: config.MaxModerationPolicy,
			Reader: config.DefaultPersonalReader, Readers: config.PersonalReaders,
		},
	}
}

func agentLimits(defaults *config.Config) AgentLimits {
	limits := AgentLimits{Minutes: map[string]int{}, MaxMinutes: map[string]int{}, CodexEfforts: agent.CodexEfforts(), AgyEfforts: append([]string{}, agycli.Efforts...)}
	implementer := agent.ImplementerOf(defaults)
	for _, role := range []agent.Role{agent.Implementer, agent.Reviewer, agent.Resolver, agent.Tester, agent.Judge, agent.Triage, agent.Interpreter} {
		limits.Minutes[string(role)] = agent.Defaults(role, implementer).Minutes
		limits.MaxMinutes[string(role)] = agent.MaxMinutes(role)
	}
	return limits
}

// ReadConfig reads the part of a configuration file the workbench shows, as
// the file has it: a value it leaves out is empty, or nil.
func ReadConfig(data []byte) (*Config, error) {
	var file config.Config
	if err := yaml.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("%s cannot be read: %w", layout.ConfigFile, err)
	}
	positive := func(n int) *int {
		if n <= 0 {
			return nil
		}
		return &n
	}
	release := file.Git.ReleaseBranch
	if release == "" {
		release = config.Default().Git.ReleaseBranch
	}
	cfg := &Config{
		Name: file.Project.Name, Description: file.Project.Description,
		Integration: file.Git.IntegrationBranch, Release: release,
		Repos:     []RepoCommands{},
		Agents:    Agents{Implementer: roleOf(file.ImplementerAsWritten()), Reviewer: roleOf(file.Agents.Reviewer), Resolver: roleOf(file.Agents.Resolver), Tester: roleOf(file.Agents.Tester), Judge: roleOf(file.Agents.Judge), Triage: roleOf(file.Agents.Triage), Interpreter: roleOf(file.Agents.Interpreter)},
		Providers: providersOf(file.Providers),
		Distiller: Distiller{Provider: file.Lessons.Distiller.Provider, Model: file.Lessons.Distiller.Model},
		Review: Review{ScoreThreshold: positive(file.Review.ScoreThreshold), MergeStrategy: file.Review.MergeStrategy, Written: WrittenTests{
			Enabled: file.Review.JiTTest.IsEnabled(), MaxTests: positive(file.Review.JiTTest.MaxTests),
			FailurePolicy: file.Review.JiTTest.FailurePolicy, MaxRedo: copyOf(file.Review.JiTTest.MaxRedo),
		}},
		Retries:       Retries{ReviewAttempts: positive(file.Escalation.MaxReviewAttempts)},
		VerifyMinutes: positive(file.Timeouts.VerifyMinutes),
		Engine:        Engine{MaxParallel: positive(file.Engine.MaxParallel), MaxPerBackend: map[string]int{}},
		HighRisk:      HighRisk{Paths: append([]string{}, file.Guardrails.HighRisk.Paths...), DeleteThreshold: positive(file.Guardrails.HighRisk.DeleteThreshold)},
		Guardrails: Guardrails{
			Injection: Injection{Classifier: file.Guardrails.Injection.Classifier, Threshold: copyOf(file.Guardrails.Injection.Threshold)},
			Moderation: Moderation{
				Paths: append([]string{}, file.Guardrails.Moderation.Paths...), Action: file.Guardrails.Moderation.Action, Policy: file.Guardrails.Moderation.Policy,
			},
			PersonalData: PersonalData{Reader: file.Guardrails.PersonalData.Reader},
			Egress:       Egress{Sources: append([]string{}, file.Guardrails.Egress.Sources...), ModuleHosts: append([]string{}, file.Guardrails.Egress.ModuleHosts...)},
		},
	}
	for backend, limit := range file.Engine.MaxPerBackend {
		cfg.Engine.MaxPerBackend[backend] = limit
	}
	// 0 is no bound, as nothing is.
	bound := func(n float64) *float64 {
		if n == 0 {
			return nil
		}
		return &n
	}
	b := file.Engine.Budget
	cfg.Engine.Budget = Budget{LaneUSD: bound(b.LaneUSD), LaneMinutes: bound(b.LaneMinutes), RunUSD: bound(b.RunUSD), RunMinutes: bound(b.RunMinutes)}
	// 0 turns an anomaly rule off: it is not its default.
	a := file.Engine.Anomalies
	cfg.Engine.Anomalies = Anomalies{Rounds: copyOf(a.Rounds), Spike: copyOf(a.Spike), Repeated: copyOf(a.Repeated)}
	// 0 asks no triage: it is not the default either.
	cfg.Engine.Triages = copyOf(file.Engine.Triage.Max)
	// Zero retries are written -1: a file that leaves the key out reads 0.
	switch retries := file.Escalation.RetryCount; {
	case retries < 0:
		none := 0
		cfg.Retries.Worker = &none
	case retries > 0:
		cfg.Retries.Worker = &retries
	}
	for _, repo := range file.Repos {
		cfg.Repos = append(cfg.Repos, RepoCommands{
			Name: repo.Name, Path: repo.Path, Language: repo.Language,
			Setup: repo.Verify.Setup, Build: repo.Verify.Build, Test: repo.Verify.Test,
		})
	}
	return cfg, nil
}

// providersOf are the providers of a file, by their names in order.
func providersOf(all map[string]config.Provider) []ProviderSettings {
	out := []ProviderSettings{}
	for name, p := range all {
		s := ProviderSettings{Name: name, API: p.API, BaseURL: p.BaseURL, KeyEnv: p.KeyEnv, Model: p.Model}
		if pr := p.USDPerMillion; pr != nil {
			in, outp, cached := pr.Input, pr.Output, pr.Cached
			s.InputUSD, s.OutputUSD = &in, &outp
			if cached != 0 {
				s.CachedUSD = &cached
			}
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// copyOf is a value of its own, or nil.
func copyOf[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

// roleOf is an agent's settings as the file has them: a number it leaves
// out, or gives as zero, is the default.
func roleOf(r config.AgentRole) AgentRole {
	role := AgentRole{Backend: r.Backend, Model: r.Model, Effort: r.Effort}
	if r.Minutes != 0 {
		minutes := r.Minutes
		role.Minutes = &minutes
	}
	if r.USD != 0 {
		usd := r.USD
		role.USD = &usd
	}
	return role
}

// CheckConfig says what keeps a run from using a configuration file, nil
// when nothing does: what the configuration checks of itself, and the
// settings of the engine's agents, which the engine refuses to start with.
func CheckConfig(data []byte) error {
	cfg, err := config.Parse(layout.ConfigFile, data)
	if err != nil {
		return err
	}
	if problems := cfg.Validate(); len(problems) > 0 {
		lines := make([]string, len(problems))
		for i, problem := range problems {
			lines[i] = problem.Error()
		}
		return fmt.Errorf("%s is not valid: %s", layout.ConfigFile, strings.Join(lines, "; "))
	}
	if _, err := agent.FromConfig(cfg); err != nil {
		return fmt.Errorf("%s is not valid: %w", layout.ConfigFile, err)
	}
	return nil
}

// The sections of a configuration, in the order a new project's has them: a
// section that is added goes where this order puts it.
var configKeys = []string{"version", "project", "repos", "git", "github", "rules", "agents", "worker", "engine", "guardrails", "review", "escalation", "timeouts", "feedback", "hooks", "lessons", "providers"}

// ApplyConfig writes the part of a configuration the workbench changes over
// what the file holds, and returns the file as it then is: every other key,
// and the comments, stay as they are. It fails, writing nothing, when a run
// could not use the file, or when a repo it names is not in it.
func ApplyConfig(data []byte, cfg Config) ([]byte, error) {
	doc, err := parse(data)
	if err != nil {
		return nil, fmt.Errorf("%s cannot be read: %w", layout.ConfigFile, err)
	}
	top := document(doc)
	if top.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%s is not a mapping of keys", layout.ConfigFile)
	}
	// The implementer's settings are written under agents.implementer. A
	// file that has them under the keys of before has them moved first, as
	// `awkit upgrade` moves them: with their comments, to where they were.
	// The page read them from there, so what it writes says all they said.
	migrate.MoveImplementer(top)
	had := keysOf(top)

	name := strings.TrimSpace(cfg.Name)
	if name == "" {
		return nil, errors.New("the project needs a name")
	}
	section(top, "project", func(project *yaml.Node) {
		setString(project, "name", name)
		setOptional(project, "description", strings.TrimSpace(cfg.Description))
	})

	repos := get(top, "repos")
	for _, commands := range cfg.Repos {
		var item *yaml.Node
		if repos != nil && repos.Kind == yaml.SequenceNode {
			for _, candidate := range repos.Content {
				if text(candidate, "name") == commands.Name {
					item = candidate
					break
				}
			}
		}
		if item == nil {
			return nil, fmt.Errorf("the repo %q is not in %s: repos are added and removed in the file", commands.Name, layout.ConfigFile)
		}
		section(item, "verify", func(verify *yaml.Node) {
			hadVerify := keysOf(verify)
			setString(verify, "setup", strings.TrimSpace(commands.Setup))
			setString(verify, "build", strings.TrimSpace(commands.Build))
			setString(verify, "test", strings.TrimSpace(commands.Test))
			arrange(verify, []string{"setup", "build", "test"}, hadVerify)
		})
	}

	section(top, "agents", func(agents *yaml.Node) {
		hadRoles := keysOf(agents)
		for _, r := range []struct {
			key  string
			role AgentRole
		}{{"implementer", cfg.Agents.Implementer}, {"reviewer", cfg.Agents.Reviewer}, {"resolver", cfg.Agents.Resolver}, {"tester", cfg.Agents.Tester}, {"judge", cfg.Agents.Judge}, {"triage", cfg.Agents.Triage}, {"interpreter", cfg.Agents.Interpreter}} {
			section(agents, r.key, func(role *yaml.Node) {
				had := keysOf(role)
				setOptional(role, "backend", strings.TrimSpace(r.role.Backend))
				setOptional(role, "model", strings.TrimSpace(r.role.Model))
				setOptional(role, "effort", strings.TrimSpace(r.role.Effort))
				// Zero is the default; what is past a role's limit is
				// written, and the check below refuses it.
				minutes := r.role.Minutes
				if minutes != nil && *minutes == 0 {
					minutes = nil
				}
				setOptionalInt(role, "minutes", minutes)
				usd := r.role.USD
				if usd != nil && *usd == 0 {
					usd = nil
				}
				setOptionalFloat(role, "usd", usd)
				arrange(role, []string{"backend", "model", "effort", "minutes", "usd"}, had)
			})
		}
		arrange(agents, []string{"implementer", "reviewer", "resolver", "tester", "judge", "triage", "interpreter"}, hadRoles)
	})
	section(top, "review", func(review *yaml.Node) {
		setOptionalInt(review, "score_threshold", positiveOrNil(cfg.Review.ScoreThreshold))
		setOptional(review, "merge_strategy", strings.TrimSpace(cfg.Review.MergeStrategy))
		// The tests another agent writes of a change. Off is the key left
		// out, and a number left empty is its default: both are taken out.
		// 0 redos is none, and is written. What is past a limit is written
		// too, and the check below refuses it.
		section(review, "jittest", func(tests *yaml.Node) {
			had := keysOf(tests)
			w := cfg.Review.Written
			setFlag(tests, "enabled", w.Enabled)
			setOptionalInt(tests, "max_tests", positiveOrNil(w.MaxTests))
			setOptional(tests, "failure_policy", strings.TrimSpace(w.FailurePolicy))
			setOptionalInt(tests, "max_redo", w.MaxRedo)
			arrange(tests, []string{"enabled", "max_tests", "failure_policy", "max_redo"}, had)
		})
	})
	section(top, "escalation", func(escalation *yaml.Node) {
		setOptionalInt(escalation, "max_review_attempts", positiveOrNil(cfg.Retries.ReviewAttempts))
		retries := cfg.Retries.Worker
		if retries != nil && *retries <= 0 {
			// None is -1: 0 would read as the default.
			none := -1
			retries = &none
		}
		setOptionalInt(escalation, "retry_count", retries)
	})
	section(top, "timeouts", func(timeouts *yaml.Node) {
		setOptionalInt(timeouts, "verify_minutes", positiveOrNil(cfg.VerifyMinutes))
	})
	section(top, "engine", func(engine *yaml.Node) {
		had := keysOf(engine)
		setOptionalInt(engine, "max_parallel", positiveOrNil(cfg.Engine.MaxParallel))
		// The page sets the backends it knows; one it does not is left as
		// the file has it, and the check below says what is wrong with it.
		section(engine, "max_per_backend", func(limits *yaml.Node) {
			had := keysOf(limits)
			for _, backend := range config.AgentBackends {
				var limit *int
				if n, ok := cfg.Engine.MaxPerBackend[backend]; ok {
					limit = &n
				}
				setOptionalInt(limits, backend, limit)
			}
			arrange(limits, config.AgentBackends, had)
		})
		// A bound of 0 is none, and is taken out; one below 0 is written,
		// and the check below refuses it.
		section(engine, "budget", func(budget *yaml.Node) {
			had := keysOf(budget)
			b := cfg.Engine.Budget
			for _, bound := range []struct {
				key   string
				value *float64
			}{{"lane_usd", b.LaneUSD}, {"lane_minutes", b.LaneMinutes}, {"run_usd", b.RunUSD}, {"run_minutes", b.RunMinutes}} {
				value := bound.value
				if value != nil && *value == 0 {
					value = nil
				}
				setOptionalFloat(budget, bound.key, value)
			}
			arrange(budget, []string{"lane_usd", "lane_minutes", "run_usd", "run_minutes"}, had)
		})
		// An anomaly rule left empty is its default, and taken out; 0 is
		// written, as it turns the rule off.
		section(engine, "anomalies", func(anomalies *yaml.Node) {
			had := keysOf(anomalies)
			a := cfg.Engine.Anomalies
			setOptionalInt(anomalies, "rounds", a.Rounds)
			setOptionalFloat(anomalies, "spike", a.Spike)
			setOptionalInt(anomalies, "repeated", a.Repeated)
			arrange(anomalies, []string{"rounds", "spike", "repeated"}, had)
		})
		// How often a ticket's errors are triaged: empty is the default, and
		// taken out; 0 is written, as it asks no model.
		section(engine, "triage", func(triage *yaml.Node) {
			had := keysOf(triage)
			setOptionalInt(triage, "max", cfg.Engine.Triages)
			arrange(triage, []string{"max"}, had)
		})
		arrange(engine, []string{"max_parallel", "max_per_backend", "budget", "anomalies", "triage"}, had)
	})
	// What else the guardrails have stays as the file has it. A path that is
	// no glob, a host that is no host name, a classifier, an action or a
	// reader there is none of, a threshold out of its range, a policy too
	// long: each is written as it was given, and refused by the check below,
	// which names its key.
	section(top, "guardrails", func(guardrails *yaml.Node) {
		hadGuardrails := keysOf(guardrails)
		g := cfg.Guardrails
		section(guardrails, "high_risk", func(highRisk *yaml.Node) {
			had := keysOf(highRisk)
			setList(highRisk, "paths", linesOf(cfg.HighRisk.Paths))
			setOptionalInt(highRisk, "delete_threshold", positiveOrNil(cfg.HighRisk.DeleteThreshold))
			arrange(highRisk, []string{"paths", "delete_threshold"}, had)
		})
		section(guardrails, "egress", func(egress *yaml.Node) {
			had := keysOf(egress)
			setList(egress, "sources", linesOf(g.Egress.Sources))
			setList(egress, "module_hosts", linesOf(g.Egress.ModuleHosts))
			arrange(egress, []string{"sources", "module_hosts"}, had)
		})
		section(guardrails, "injection", func(injection *yaml.Node) {
			had := keysOf(injection)
			setWord(injection, "classifier", strings.TrimSpace(g.Injection.Classifier))
			setOptionalFloat(injection, "threshold", g.Injection.Threshold)
			arrange(injection, []string{"classifier", "threshold"}, had)
		})
		section(guardrails, "moderation", func(moderation *yaml.Node) {
			had := keysOf(moderation)
			setList(moderation, "paths", linesOf(g.Moderation.Paths))
			setOptional(moderation, "action", strings.TrimSpace(g.Moderation.Action))
			// The policy is a text of several lines, written as a block. One
			// that reads the same once trimmed is left as the file writes it.
			policy := policyOf(g.Moderation.Policy)
			switch old := get(moderation, "policy"); {
			case policy == "":
				remove(moderation, "policy")
			case old == nil || old.Kind != yaml.ScalarNode || policyOf(old.Value) != policy:
				setText(moderation, "policy", policy)
			}
			arrange(moderation, []string{"paths", "action", "policy"}, had)
		})
		section(guardrails, "personal_data", func(personal *yaml.Node) {
			setWord(personal, "reader", strings.TrimSpace(g.PersonalData.Reader))
		})
		arrange(guardrails, []string{"high_risk", "egress", "injection", "moderation", "personal_data"}, hadGuardrails)
	})
	if err := applyProviders(top, cfg.Providers); err != nil {
		return nil, err
	}
	// The distiller's provider and model; what else lessons has stays.
	section(top, "lessons", func(lessons *yaml.Node) {
		section(lessons, "distiller", func(distiller *yaml.Node) {
			had := keysOf(distiller)
			setOptional(distiller, "model", strings.TrimSpace(cfg.Distiller.Model))
			setWord(distiller, "provider", strings.TrimSpace(cfg.Distiller.Provider))
			arrange(distiller, []string{"model", "timeout_seconds", "provider"}, had)
		})
	})
	arrange(top, configKeys, had)

	out, err := encode(doc, data, topLevelKey)
	if err != nil {
		return nil, err
	}
	if err := CheckConfig(out); err != nil {
		return nil, err
	}
	return out, nil
}

// applyProviders writes the providers over the file's: one the page left
// out is taken out; one whose name was changed keeps its place and its
// comments; what else one has stays. Two of one name are refused, as is a
// name that is none: the check that follows refuses a provider a run
// could not ask.
func applyProviders(top *yaml.Node, providers []ProviderSettings) error {
	seen := map[string]bool{}
	for _, p := range providers {
		name := strings.TrimSpace(p.Name)
		if name == "" {
			return errors.New("a provider needs a name")
		}
		if seen[name] {
			return fmt.Errorf("two providers are named %s", name)
		}
		seen[name] = true
	}
	section(top, "providers", func(all *yaml.Node) {
		kept := map[string]bool{}
		for _, p := range providers {
			name := strings.TrimSpace(p.Name)
			if from := strings.TrimSpace(p.From); from != "" && from != name && get(all, from) != nil && get(all, name) == nil {
				rename(all, from, name)
			}
			kept[name] = true
			section(all, name, func(node *yaml.Node) {
				had := keysOf(node)
				setOptional(node, "api", strings.TrimSpace(p.API))
				setOptional(node, "base_url", strings.TrimSpace(p.BaseURL))
				setOptional(node, "key_env", strings.TrimSpace(p.KeyEnv))
				setOptional(node, "model", strings.TrimSpace(p.Model))
				section(node, "usd_per_million", func(prices *yaml.Node) {
					hadPrices := keysOf(prices)
					setOptionalFloat(prices, "input", p.InputUSD)
					setOptionalFloat(prices, "output", p.OutputUSD)
					setOptionalFloat(prices, "cached", p.CachedUSD)
					arrange(prices, []string{"input", "output", "cached"}, hadPrices)
				})
				arrange(node, []string{"api", "base_url", "key_env", "model", "usd_per_million"}, had)
			})
		}
		for _, name := range keysInOrder(all) {
			if !kept[name] {
				remove(all, name)
			}
		}
	})
	return nil
}

// linesOf is a list of paths or hosts, a line each on the page, as it is
// written: each trimmed, the empty ones and the second of the same left out.
func linesOf(lines []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, p := range lines {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	return out
}

// policyOf is the moderation policy as it is written: its lines end in LF,
// and it is trimmed.
func policyOf(text string) string {
	return strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
}

// section edits the mapping under a key: one that was not there is added
// only when something is written to it, and one that ends up empty is taken
// out.
func section(mapping *yaml.Node, key string, edit func(*yaml.Node)) {
	node := child(mapping, key)
	edit(node)
	if len(node.Content) == 0 {
		remove(mapping, key)
	}
}

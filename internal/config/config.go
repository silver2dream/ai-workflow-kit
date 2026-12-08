// Package config reads a project's configuration file: one file, one reader,
// one set of defaults.
//
// Every part of AWK that needs the configuration gets it from here. A value
// the file leaves out has the same default whoever asks, and a file that
// cannot be read is the same error for every command.
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"

	"github.com/silver2dream/ai-workflow-kit/internal/layout"
	"github.com/silver2dream/ai-workflow-kit/internal/ticket"
)

// File is where a project keeps its configuration, relative to its root.
const File = layout.ConfigFile

// Path returns the configuration file of the project at root.
func Path(root string) string { return layout.Config(root) }

// Config is the configuration of a project. It has a field for every key
// that is read, and for no other: UnreadKeys names what a file holds beyond
// them.
type Config struct {
	Version    string     `yaml:"version"`
	Project    Project    `yaml:"project"`
	Repos      []Repo     `yaml:"repos"`
	Git        Git        `yaml:"git"`
	GitHub     GitHub     `yaml:"github"`
	Rules      Rules      `yaml:"rules"`
	Agents     Agents     `yaml:"agents"`
	Review     Review     `yaml:"review"`
	Escalation Escalation `yaml:"escalation"`
	Timeouts   Timeouts   `yaml:"timeouts"`
	Feedback   Feedback   `yaml:"feedback"`
	Hooks      Hooks      `yaml:"hooks"`
	Worker     Worker     `yaml:"worker"`
	Lessons    Lessons    `yaml:"lessons"`
	// Providers are the APIs of other vendors a project asks one-shot
	// questions of, by names of its own (design.md §5.5, 5.1).
	Providers  map[string]Provider `yaml:"providers"`
	Engine     Engine              `yaml:"engine"`
	Guardrails Guardrails          `yaml:"guardrails"`
	// Isolation is where the agents run (design.md §5.8): "container", each
	// dispatch in a container of its own whose network reaches nothing but
	// the egress proxy, or "host", on this computer. A file that says
	// nothing has them run in containers (3.3e): on this computer they run
	// only where the file says so.
	Isolation string `yaml:"isolation"`
}

// The isolations.
const (
	IsolationContainer = "container"
	IsolationHost      = "host"
)

// InContainers reports whether the agents run in containers: they do,
// unless the configuration says isolation: host.
func (c *Config) InContainers() bool { return c.Isolation != IsolationHost }

// HostReminder is said at every start of a run whose agents run on this
// computer: what the project chose, and what it gave up.
const HostReminder = "isolation is host: the agents run on this computer, where they reach your files and your network. Without `isolation: host` in .ai/config.yaml they run in containers"

// HostHint says how a project has its agents run on this computer, for the
// messages of a container mode that cannot start.
const HostHint = "to run the agents on this computer instead, with no isolation of its files and network, set `isolation: host` in .ai/config.yaml"

// Guardrails are what the project adds to the guardrails (design.md §9).
type Guardrails struct {
	HighRisk     HighRisk     `yaml:"high_risk"`
	Egress       Egress       `yaml:"egress"`
	Injection    Injection    `yaml:"injection"`
	Moderation   Moderation   `yaml:"moderation"`
	PersonalData PersonalData `yaml:"personal_data"`
}

// Moderation has a reader read the words a change adds to the product's
// content, for what the product may not say (design.md §9.4).
type Moderation struct {
	// Paths are globs, from the project's root: the files whose words the
	// product's customers read. None is no moderation.
	Paths []string `yaml:"paths"`
	// Action is what becomes of a change the moderator pointed at: one of
	// ModerationActions; flag when unset.
	Action string `yaml:"action"`
	// Policy is the owner's own word on what the product may and may not
	// say: it comes before the built-in list.
	Policy string `yaml:"policy"`
}

// The actions of guardrails.moderation.action: what the moderator points at
// is noted and the change goes on, or the change, once its review approved
// it, waits for its owner before it is merged.
const (
	ModerationFlag  = "flag"
	ModerationBlock = "block"
)

// ModerationActions are the actions a project may name.
var ModerationActions = []string{ModerationFlag, ModerationBlock}

// MaxModerationPolicy is how long a project's policy may be, in characters:
// it is given to the moderator with every text it reads.
const MaxModerationPolicy = 4000

// On says the project has its product's content moderated: it names where
// the content is.
func (m Moderation) On() bool {
	for _, p := range m.Paths {
		if strings.TrimSpace(p) != "" {
			return true
		}
	}
	return false
}

// Holds says a change the moderator pointed at waits for its owner.
func (m Moderation) Holds() bool { return m.Action == ModerationBlock }

// PersonalData sets who reads what a run of the engine writes to GitHub for
// the personal data no rule can tell: names, addresses, numbers written
// loosely (design.md §9.4). What is plainly an email address or a phone
// number is masked by rules whatever this says.
type PersonalData struct {
	// Reader is one of PersonalReaders; DefaultPersonalReader when unset.
	Reader string `yaml:"reader"`
}

// The readers of guardrails.personal_data.reader: a small model asked
// through the agent runtime, or none, which leaves the rules alone.
const (
	PersonalReaderJudge = "judge"
	PersonalReaderOff   = "off"
)

// PersonalReaders are the readers a project may name.
var PersonalReaders = []string{PersonalReaderJudge, PersonalReaderOff}

// DefaultPersonalReader is the reader of a project that names none: the
// judge, by the measure set before it was taken (design.md §9.4, "實作
// （4.4）"): at most one ordinary text in twenty changed, and four names in
// five masked.
const DefaultPersonalReader = PersonalReaderJudge

// Injection sets the second layer of injection detection (design.md §9.7):
// what judges a text an agent or a stranger wrote, once the rules of the
// first layer let it through, and at what score the text is stopped.
type Injection struct {
	// Classifier is one of Classifiers; judge when unset.
	Classifier string `yaml:"classifier"`
	// Threshold is the score, above 0 and at most 1, a text is stopped at;
	// one at half of it is noted and let through. 0.8 when unset.
	Threshold *float64 `yaml:"threshold"`
}

// The classifiers of guardrails.injection.classifier: a small model asked
// through the agent runtime, or none, which leaves the rules alone.
const (
	ClassifierJudge = "judge"
	ClassifierOff   = "off"
)

// Classifiers are the classifiers a project may name.
var Classifiers = []string{ClassifierJudge, ClassifierOff}

// RemovedClassifiers are classifiers awkit had and took out, with why: a
// project that still names one is told so (design.md §9.7).
var RemovedClassifiers = map[string]string{
	"qwen3guard-0.6b":    "it was measured, and stopped none of awkit's attempts at its threshold",
	"prompt-guard-2-86m": "it was measured, and stopped 3% of awkit's attempts and none of InjecAgent's",
}

// DefaultInjectionThreshold is the score a text is stopped at where the
// project names none.
const DefaultInjectionThreshold = 0.8

// BlockAt is the score a text is stopped at.
func (i Injection) BlockAt() float64 {
	if i.Threshold == nil {
		return DefaultInjectionThreshold
	}
	return *i.Threshold
}

// Egress adds to what a container of the project may reach through the
// egress proxy (design.md §5.8); it cannot take a built-in rule away.
type Egress struct {
	// Sources are package sources of the project's own (a private
	// registry), by host name: the implementer's and the verify container's
	// may read them, with no login.
	Sources []string `yaml:"sources"`
	// ModuleHosts are hosts Go modules may come from, besides the usual
	// ones and the ones the project's go.sum already names.
	ModuleHosts []string `yaml:"module_hosts"`
}

var hostName = regexp.MustCompile(`^(?i)[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)

// IsHostName says whether s is the name of a host as the egress settings
// take one: no scheme, no port, no path, no wildcard.
func IsHostName(s string) bool { return len(s) <= 253 && hostName.MatchString(s) }

// HighRisk adds to the built-in rules of a change that waits for its
// owner's approval before it is merged (design.md §10); it cannot take one
// away.
type HighRisk struct {
	// Paths are globs, from the project's root: a change to a file they
	// match is high risk.
	Paths []string `yaml:"paths"`
	// DeleteThreshold is how many deleted files make a change high risk;
	// 20 when unset.
	DeleteThreshold int `yaml:"delete_threshold"`
}

// Engine is how awkit's engine runs the work (design.md §5.3).
type Engine struct {
	// MaxParallel is how many steps run at once: Workers that write, the
	// review, the resolution. 1 (the default) is one lane at a time.
	MaxParallel int `yaml:"max_parallel"`
	// MaxPerBackend bounds the steps one agent backend runs at once, by its
	// name (AgentBackends). A backend it does not name is bounded by
	// MaxParallel alone.
	MaxPerBackend map[string]int `yaml:"max_per_backend"`
	// Budget bounds what a lane, and a run, may spend (design.md §5.10).
	Budget Budget `yaml:"budget"`
	// Anomalies are the rules that pause a lane for a person when its work
	// looks wrong (design.md §9.6).
	Anomalies Anomalies `yaml:"anomalies"`
	// Triage bounds the triage of a step's error (design.md §11, 5.3).
	Triage Triage `yaml:"triage"`
}

// Triage is how the engine has a step's error triaged: an error the step
// has no move for is put to an agent with no tools (agents.triage), which
// chooses what becomes of that one lane.
type Triage struct {
	// Max is how often one lane's errors may be triaged. Left out, it is
	// DefaultTriages; 0 asks no model: a lane whose step ends with such an
	// error waits for a person.
	Max *int `yaml:"max"`
}

const (
	// DefaultTriages is how often a lane's errors are triaged where the
	// file does not say.
	DefaultTriages = 3
	// MaxTriages is the most a file may set: each triage that has a step
	// done again is one more run of that step's agent.
	MaxTriages = 10
)

// Limit is how often one lane's errors may be triaged.
func (t Triage) Limit() int {
	if t.Max == nil {
		return DefaultTriages
	}
	return *t.Max
}

// Anomalies are the engine's anomaly rules: a lane that meets one is paused
// for a person. A rule the file leaves out is its default; 0 turns it off.
type Anomalies struct {
	// Rounds is how often a lane may be sent back to its Worker: the
	// review asked for changes, the checks failed.
	Rounds *int `yaml:"rounds"`
	// Spike is how many times what the runs of an agent usually use one run
	// of it may use.
	Spike *float64 `yaml:"spike"`
	// Repeated is in how many of a lane's steps one guard rule may stop or
	// flag what its agents do.
	Repeated *int `yaml:"repeated"`
}

// The anomaly rules' defaults.
const (
	DefaultRounds   = 3
	DefaultSpike    = 3.0
	DefaultRepeated = 3
)

// Thresholds are the rules' thresholds: the defaults for those not set.
func (a Anomalies) Thresholds() (rounds int, spike float64, repeated int) {
	rounds, spike, repeated = DefaultRounds, DefaultSpike, DefaultRepeated
	if a.Rounds != nil {
		rounds = *a.Rounds
	}
	if a.Spike != nil {
		spike = *a.Spike
	}
	if a.Repeated != nil {
		repeated = *a.Repeated
	}
	return rounds, spike, repeated
}

// Budget is what a lane (all of its ticket's dispatches) and a run may
// spend: in dollars, of what the backends report (Codex reports none), and
// in minutes the agents ran, which every backend has. 0 is no bound.
type Budget struct {
	RunUSD      float64 `yaml:"run_usd" json:"run_usd"`
	RunMinutes  float64 `yaml:"run_minutes" json:"run_minutes"`
	LaneUSD     float64 `yaml:"lane_usd" json:"lane_usd"`
	LaneMinutes float64 `yaml:"lane_minutes" json:"lane_minutes"`
}

// AgentBackends are the backends an agent runs on: the coding agent CLIs
// awkit drives. agy is Google Antigravity's (design.md §5.5, 5.2).
var AgentBackends = []string{"claude-code", "codex", "agy"}

// Project says what the project is.
type Project struct {
	Name string `yaml:"name"`
	// Description is for whoever reads the file. Nothing else reads it.
	Description string `yaml:"description"`
	// Type is monorepo or single-repo.
	Type string `yaml:"type"`
}

// Repo is a part of the project a ticket can be for.
type Repo struct {
	Name string `yaml:"name"`
	Path string `yaml:"path"`
	// Type is root, directory or submodule.
	Type     string `yaml:"type"`
	Language string `yaml:"language"`
	// PackageManager picks the command that installs a Node repo's
	// dependencies when verify.setup names none: npm, yarn or pnpm.
	PackageManager string `yaml:"package_manager"`
	Verify         Verify `yaml:"verify"`
}

// Verify holds the commands that set up, build and test a repo.
type Verify struct {
	Setup string `yaml:"setup"`
	Build string `yaml:"build"`
	Test  string `yaml:"test"`
}

// Git names the branches work goes to.
type Git struct {
	IntegrationBranch string `yaml:"integration_branch"`
	ReleaseBranch     string `yaml:"release_branch"`
}

// CommitFormat is the format of a commit message and of a pull request's
// title. It is not a setting: the Worker's runner writes its commits this way
// whatever a file says, so the rule agents are given says the same.
const CommitFormat = "[type] subject"

// GitHub holds what AWK needs to know about the project on GitHub.
type GitHub struct {
	// Repo is owner/name. Empty means the repo gh resolves by itself.
	Repo   string `yaml:"repo"`
	Labels Labels `yaml:"labels"`
}

// Labels are the names of the labels the workflow puts on issues and pull
// requests.
//
// The names are fixed for now, and Validate refuses a file that changes one:
// the analyzer and `awkit status` read them from here, while dispatch, the
// result check and the review write the default names.
type Labels struct {
	Task             string `yaml:"task"`
	InProgress       string `yaml:"in_progress"`
	PRReady          string `yaml:"pr_ready"`
	WorkerFailed     string `yaml:"worker_failed"`
	NeedsHumanReview string `yaml:"needs_human_review"`
	ReviewFailed     string `yaml:"review_failed"`
	MergeConflict    string `yaml:"merge_conflict"`
	NeedsRebase      string `yaml:"needs_rebase"`
	Completed        string `yaml:"completed"`

	// ReviewFail is the name review_failed had in version 1.0 of the file.
	// It is read into ReviewFailed and then cleared.
	ReviewFail string `yaml:"review_fail,omitempty"`
}

// DefaultLabels returns the label names used when the file names none.
func DefaultLabels() Labels {
	return Labels{
		Task:             "ai-task",
		InProgress:       "in-progress",
		PRReady:          "pr-ready",
		WorkerFailed:     "worker-failed",
		NeedsHumanReview: "needs-human-review",
		ReviewFailed:     "review-failed",
		MergeConflict:    "merge-conflict",
		NeedsRebase:      "needs-rebase",
		Completed:        "completed",
	}
}

// Rules names the rule files agents are told to read.
type Rules struct {
	Kit    []string `yaml:"kit"`
	Custom []string `yaml:"custom"`
}

// Agents names the subagents of the project.
type Agents struct {
	Builtin []string      `yaml:"builtin"`
	Custom  []CustomAgent `yaml:"custom"`
	// Implementer, Reviewer and Resolver are the settings of the agents
	// that write a ticket, review its pull request and resolve its conflict
	// (internal/agent): what is left empty keeps the role's default. The
	// engine refuses settings that go past what the role may do.
	//
	// Implementer is read through Config.Implementer, which takes what the
	// file leaves out from the keys it had before (worker.backend and the
	// others RenamedKeys names).
	Implementer AgentRole `yaml:"implementer"`
	Reviewer    AgentRole `yaml:"reviewer"`
	Resolver    AgentRole `yaml:"resolver"`
	// Tester is the agent that writes tests of a pull request's change for
	// the review, when review.jittest turns them on (design.md §5.8, 3.3f).
	Tester AgentRole `yaml:"tester"`
	// Judge is the small model that reads a text with no tools: the
	// classifier of the guardrails and the readers of a run's output
	// (design.md §9.7, §9.4). Its backend may be a provider of Providers
	// (design.md §5.5, 5.1); none is the reviewer's backend.
	Judge AgentRole `yaml:"judge"`
	// Triage is the agent asked what becomes of a lane whose step ended
	// with an error the engine has no move for (design.md §11, 5.3). It has
	// no tools; its backend may be a provider of Providers, and none is the
	// reviewer's backend, as the judge's.
	Triage AgentRole `yaml:"triage"`
	// Interpreter is the agent that turns a person's plain words, typed in
	// the workbench, into a draft of commands for them to confirm (design.md
	// §11, 5.4). It has no tools; its backend is set as the judge's.
	Interpreter AgentRole `yaml:"interpreter"`
}

// Provider is the API of another vendor, which a role with no tools may be
// asked through. Its key is not here: KeyEnv names the environment variable
// that holds it.
type Provider struct {
	// API is the API it speaks: one of ProviderAPIs.
	API     string `yaml:"api"`
	BaseURL string `yaml:"base_url"`
	KeyEnv  string `yaml:"key_env"`
	// Model is the model of a role that names none.
	Model string `yaml:"model"`
	// USDPerMillion, when set, is what it charges: a question's cost is
	// then known, and counted against the budgets.
	USDPerMillion *ProviderPrices `yaml:"usd_per_million"`
}

// ProviderPrices are dollars a million tokens; a cached input of 0 is the
// input's price.
type ProviderPrices struct {
	Input  float64 `yaml:"input"`
	Output float64 `yaml:"output"`
	Cached float64 `yaml:"cached"`
}

// The APIs a provider may speak: Chat Completions, which OpenAI and many
// others speak.
const ProviderOpenAI = "openai"

// ProviderAPIs are the APIs a provider may speak.
var ProviderAPIs = []string{ProviderOpenAI}

// ClaudeProvider is the name of the Claude CLI as a provider: what a role
// that names none is asked through.
const ClaudeProvider = "claude"

// AgyProvider is the name of the agy CLI as a provider (design.md §5.5,
// 5.2): asked on this computer's login, like the Claude CLI.
const AgyProvider = "agy"

// OnCLI says whether a provider a role names is an agent CLI of this
// computer rather than one of providers: none (the Claude CLI), claude, or
// agy.
func OnCLI(provider string) bool {
	return provider == "" || provider == ClaudeProvider || provider == AgyProvider
}

// AgyWithTools says whether a role with tools runs on agy: the implementer
// as the file names it, the reviewer, the resolver or the tester (a resolver
// that names no backend follows the implementer's). The agents' image then
// holds agy (design.md §5.5, 5.2b).
func (c *Config) AgyWithTools() bool {
	for _, backend := range []string{
		c.ImplementerAsWritten().Backend, c.Agents.Reviewer.Backend, c.Agents.Resolver.Backend, c.Agents.Tester.Backend,
	} {
		if backend == BackendAgy {
			return true
		}
	}
	return false
}

// IsProvider says whether a role's backend names a provider of the
// configuration.
func (c *Config) IsProvider(name string) bool {
	_, ok := c.Providers[name]
	return ok && name != ""
}

// The backends an agent runs on, as the configuration names them.
const (
	BackendCodex      = "codex"
	BackendClaudeCode = "claude-code"
	BackendAgy        = "agy"
)

// Implementer is the settings of the agent that writes the tickets, as the
// file gives them: agents.implementer, and for each setting it leaves out,
// the key that held it before. The backend was worker.backend; the model and
// the effort were worker.claude_code's, which are Claude Code's own names
// and so are taken only when Claude Code writes; the minutes were
// timeouts.codex_minutes. With neither, Codex writes for 30 minutes, and
// Claude Code is sonnet.
func (c *Config) Implementer() AgentRole {
	r := c.ImplementerAsWritten()
	if r.Backend == "" {
		r.Backend = BackendCodex
	}
	if r.Backend == BackendClaudeCode && r.Model == "" {
		r.Model = "sonnet"
	}
	if r.Minutes == 0 {
		r.Minutes = 30
	}
	return r
}

// ImplementerAsWritten is the implementer's settings before their defaults:
// agents.implementer, each setting it leaves out taken from the key that
// held it before. Of a file read without its defaults (as the settings page
// reads it), what the file says nowhere is empty.
func (c *Config) ImplementerAsWritten() AgentRole {
	r := c.Agents.Implementer
	if r.Backend == "" {
		r.Backend = c.Worker.Backend
	}
	if r.Backend == BackendClaudeCode {
		if r.Model == "" {
			r.Model = c.Worker.ClaudeCode.Model
		}
		if r.Effort == "" {
			r.Effort = c.Worker.ClaudeCode.Effort
		}
	}
	if r.Minutes == 0 && c.Timeouts.CodexMinutes > 0 {
		r.Minutes = c.Timeouts.CodexMinutes
	}
	return r
}

// AgentRole is the settings of one of the engine's agents.
type AgentRole struct {
	// Backend is claude-code, codex or agy (and, for a role with no tools,
	// the name of one of providers).
	Backend string `yaml:"backend"`
	// Model and Effort are the backend's own names.
	Model  string `yaml:"model"`
	Effort string `yaml:"effort"`
	// Minutes is how long one run may take; USD how much it may spend.
	Minutes int     `yaml:"minutes"`
	USD     float64 `yaml:"usd"`
}

// CustomAgent is a subagent the project defines itself.
type CustomAgent struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
	Tools       string `yaml:"tools"`
	Model       string `yaml:"model"`
	Trigger     string `yaml:"trigger"`
	Condition   string `yaml:"condition"`
}

// Review configures the automated review of a pull request.
type Review struct {
	ScoreThreshold     int                 `yaml:"score_threshold"`
	MergeStrategy      string              `yaml:"merge_strategy"`
	MultiModel         bool                `yaml:"multi_model"`
	SecondaryReviewers []SecondaryReviewer `yaml:"secondary_reviewers"`
	JiTTest            JiTTest             `yaml:"jittest"`
	// SeverityConsistency gates the check that a verdict and the severity
	// of its findings agree: a score below the threshold lists at least one
	// Critical or Important finding, and a passing score carries no Critical
	// one. nil means on.
	SeverityConsistency *bool `yaml:"severity_consistency"`
	// HumanFeedback makes a maintainer's review of a pull request outrank
	// the automated verdict: the pull request is not merged over open
	// feedback, the Worker is sent back with it, and it is recorded as human
	// evidence for the learning loop. Merging never waits for a review;
	// feedback written after the merge is picked up before the next dispatch
	// and distilled into lessons. nil means on.
	HumanFeedback *bool `yaml:"human_feedback"`
}

// SeverityCheckEnabled reports whether the severity check is on (default).
func (c *Review) SeverityCheckEnabled() bool {
	return c.SeverityConsistency == nil || *c.SeverityConsistency
}

// HumanFeedbackEnabled reports whether a maintainer's review feedback is read
// and acted on (default).
func (c *Review) HumanFeedbackEnabled() bool {
	return c.HumanFeedback == nil || *c.HumanFeedback
}

// MergeStrategies are the ways a pull request can be merged.
var MergeStrategies = []string{"squash", "merge", "rebase"}

// Strategy returns the way pull requests are merged: the configured one when
// it is one of MergeStrategies, squash otherwise.
func (c *Review) Strategy() string {
	for _, known := range MergeStrategies {
		if c.MergeStrategy == known {
			return known
		}
	}
	return "squash"
}

// SecondaryReviewer is a further reviewer asked when review.multi_model is on.
type SecondaryReviewer struct {
	Backend   string `yaml:"backend"`
	Model     string `yaml:"model"`
	FocusArea string `yaml:"focus_area"`
}

// JiTTest configures the tests that are generated from a pull request's diff
// at review time, run once and thrown away.
type JiTTest struct {
	Enabled *bool `yaml:"enabled"`
	// MaxTests is the most test files the tester may write of one change;
	// 0, and no value, is no limit: it writes what the change needs, and its
	// time, its spend and the ticket's budget bound it.
	MaxTests       int    `yaml:"max_tests"`
	TimeoutSeconds int    `yaml:"timeout_seconds"`
	FailurePolicy  string `yaml:"failure_policy"`
	Model          string `yaml:"model"`
	// MaxRedo is how often, for one version of a pull request, the reviewer
	// may send the written tests back to the tester; nil is once.
	MaxRedo *int `yaml:"max_redo"`
}

// MaxRedos is the most a project may let the reviewer send one version's
// written tests back to the tester: each time is one more run of the tester
// and of the reviewer.
const MaxRedos = 5

// FailurePolicies are what a written test that failed does: warn leaves it
// to the reviewer, block sends the change back to the implementer.
var FailurePolicies = []string{"warn", "block"}

// Redos is how often the reviewer may send one version's written tests back
// to the tester: once unless the file says, and never below zero.
func (c *JiTTest) Redos() int {
	if c.MaxRedo == nil {
		return 1
	}
	return max(*c.MaxRedo, 0)
}

// IsEnabled reports whether JiT tests are on. They are off by default.
func (c *JiTTest) IsEnabled() bool {
	return c.Enabled != nil && *c.Enabled
}

// Escalation bounds how often the workflow tries again before it asks for a
// person.
type Escalation struct {
	MaxReviewAttempts int `yaml:"max_review_attempts"`
	RetryCount        int `yaml:"retry_count"`
	RetryDelaySeconds int `yaml:"retry_delay_seconds"`
}

// Timeouts bound the external commands the Worker runs.
type Timeouts struct {
	GitSeconds   int `yaml:"git_seconds"`
	GHSeconds    int `yaml:"gh_seconds"`
	CodexMinutes int `yaml:"codex_minutes"`
	// VerifyMinutes bounds one build, test or setup command of a repo: each
	// of the ones the Worker's runner makes before a change is handed in, and
	// the tests the review runs again. They used to have the time of a git
	// command, and a suite that takes more than two minutes failed every time.
	VerifyMinutes    int `yaml:"verify_minutes"`
	GHRetryCount     int `yaml:"gh_retry_count"`
	GHRetryBaseDelay int `yaml:"gh_retry_base_delay"`
}

// Feedback configures what a Worker is told about earlier reviews.
type Feedback struct {
	Enabled *bool `yaml:"enabled"`
}

// IsEnabled reports whether a Worker's prompt carries the kinds of finding
// reviews turn changes back for most often (default). The record of what
// reviews found is kept either way.
func (c *Feedback) IsEnabled() bool {
	return c.Enabled == nil || *c.Enabled
}

// Hook is one command run at a point of the workflow.
type Hook struct {
	Command string `yaml:"command"`
	// Timeout is a duration such as "30s". Empty means none.
	Timeout string `yaml:"timeout"`
	// OnFailure is warn (default), abort or ignore.
	OnFailure string            `yaml:"on_failure"`
	Env       map[string]string `yaml:"env"`
}

// Hooks holds the commands run at each point of the workflow.
type Hooks struct {
	PreDispatch  []Hook `yaml:"pre_dispatch"`
	PostDispatch []Hook `yaml:"post_dispatch"`
	PreReview    []Hook `yaml:"pre_review"`
	PostReview   []Hook `yaml:"post_review"`
	OnMerge      []Hook `yaml:"on_merge"`
	OnFailure    []Hook `yaml:"on_failure"`
}

// GetHooks returns the hooks of an event, by its name in the file.
func (c *Hooks) GetHooks(event string) []Hook {
	switch event {
	case "pre_dispatch":
		return c.PreDispatch
	case "post_dispatch":
		return c.PostDispatch
	case "pre_review":
		return c.PreReview
	case "post_review":
		return c.PostReview
	case "on_merge":
		return c.OnMerge
	case "on_failure":
		return c.OnFailure
	default:
		return nil
	}
}

// Worker configures the agent that writes the code.
type Worker struct {
	// Backend is codex (default) or claude-code.
	Backend    string     `yaml:"backend"`
	Codex      Codex      `yaml:"codex"`
	ClaudeCode ClaudeCode `yaml:"claude_code"`
	// KnowledgeGraph controls whether a ticket's slice of
	// .understand-anything/knowledge-graph.json goes into the Worker's
	// prompt: auto (default, when the file is there) or off.
	KnowledgeGraph string `yaml:"knowledge_graph"`
}

// Codex holds the settings of the codex backend.
type Codex struct {
	FullAuto *bool `yaml:"full_auto"`
}

// IsFullAuto reports whether codex runs in full-auto mode (default).
func (c *Codex) IsFullAuto() bool {
	return c.FullAuto == nil || *c.FullAuto
}

// ClaudeCode holds the settings of the claude-code backend.
type ClaudeCode struct {
	Model string `yaml:"model"`
	// Effort is how hard the Worker thinks: one of the levels the claude CLI
	// takes, or empty for its own default.
	Effort                     string `yaml:"effort"`
	MaxTurns                   int    `yaml:"max_turns"`
	DangerouslySkipPermissions bool   `yaml:"dangerously_skip_permissions"`
}

// Lessons configures the learning loop: record, distill, inject, verify.
type Lessons struct {
	Enabled        *bool            `yaml:"enabled"`
	MaxActive      int              `yaml:"max_active"`
	InjectTopK     int              `yaml:"inject_top_k"`
	InjectMaxChars int              `yaml:"inject_max_chars"`
	Distiller      LessonsDistiller `yaml:"distiller"`
}

// IsEnabled reports whether the learning loop is on (default).
func (c *Lessons) IsEnabled() bool {
	return c.Enabled == nil || *c.Enabled
}

// LessonsDistiller configures the model that turns reviews into lessons. It
// is asked through the Claude CLI, or a provider of Providers.
type LessonsDistiller struct {
	Model          string `yaml:"model"`
	TimeoutSeconds int    `yaml:"timeout_seconds"`
	// Provider names a provider of Providers; "" is the Claude CLI.
	Provider string `yaml:"provider"`
}

// warnReviewFail says once per process that the file uses the old name of a
// label. A command reads the configuration several times.
var warnReviewFail sync.Once

// LoadFile reads the configuration at path and fills in what the file leaves
// out.
//
// A file that cannot be read gives the error of the read as it is, so that
// os.IsNotExist tells a project without a configuration from one whose
// configuration is broken. A file that is not valid YAML, or holds a value of
// the wrong kind, is an error whoever asks: a configuration that is half read
// is not used. And a project whose configuration is still where an earlier
// awkit kept it gets an *OldLayoutError, which is not "no configuration": a
// command that goes on without one must not go on here.
func LoadFile(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			if old := oldLayout(path); old != nil {
				return nil, old
			}
		}
		return nil, err
	}
	return Parse(filepath.ToSlash(path), data)
}

// Parse reads a configuration from what its file holds, as LoadFile does;
// file names it in an error.
func Parse(file string, data []byte) (*Config, error) {
	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, &ParseError{File: file, Err: err}
	}
	if cfg.GitHub.Labels.ReviewFailed == "" && cfg.GitHub.Labels.ReviewFail != "" {
		cfg.GitHub.Labels.ReviewFailed = cfg.GitHub.Labels.ReviewFail
		warnReviewFail.Do(func() {
			fmt.Fprintln(os.Stderr, "warning: config uses deprecated 'review_fail' label key; run 'awkit upgrade' to migrate")
		})
	}
	cfg.GitHub.Labels.ReviewFail = ""
	cfg.applyDefaults()
	return &cfg, nil
}

// Load reads the configuration of the project at root.
func Load(root string) (*Config, error) {
	return LoadFile(Path(root))
}

// OldLayoutError says that a project still keeps its files where an earlier
// awkit put them. Nothing is read from there: `awkit upgrade` moves them.
type OldLayoutError struct {
	// Root is the project, Found its configuration at the earlier place.
	Root, Found string
}

func (e *OldLayoutError) Error() string {
	return fmt.Sprintf("this project keeps its files where an earlier awkit put them (%s); run `awkit upgrade` to move them (the configuration goes to %s)",
		layout.OldConfigFile, layout.ConfigFile)
}

// oldLayout looks, for a configuration that is not at path, whether the
// project has one at the earlier place. A path that is not where a project
// keeps its configuration was named by itself, and has no earlier place.
func oldLayout(path string) *OldLayoutError {
	root := layout.ProjectOf(path)
	if filepath.Clean(path) != filepath.Clean(layout.Config(root)) {
		return nil
	}
	found := layout.In(root, layout.OldConfigFile)
	if _, err := os.Stat(found); err != nil {
		return nil
	}
	return &OldLayoutError{Root: root, Found: found}
}

// ParseError says that the configuration was read and is not valid.
type ParseError struct {
	File string
	Err  error
}

func (e *ParseError) Error() string {
	return fmt.Sprintf("%s is not valid: %s", e.File, strings.TrimPrefix(e.Err.Error(), "yaml: "))
}

func (e *ParseError) Unwrap() error { return e.Err }

// Default returns the configuration of a file that says nothing: every
// default, no repo. It is what a command that goes on without a readable
// configuration works with.
func Default() *Config {
	var cfg Config
	cfg.applyDefaults()
	return &cfg
}

// applyDefaults fills in what the file left out. This is the one place a
// default is decided.
func (c *Config) applyDefaults() {
	labels, defaults := &c.GitHub.Labels, DefaultLabels()
	for _, label := range []struct {
		value    *string
		fallback string
	}{
		{&labels.Task, defaults.Task}, {&labels.InProgress, defaults.InProgress}, {&labels.PRReady, defaults.PRReady},
		{&labels.WorkerFailed, defaults.WorkerFailed}, {&labels.NeedsHumanReview, defaults.NeedsHumanReview},
		{&labels.ReviewFailed, defaults.ReviewFailed}, {&labels.MergeConflict, defaults.MergeConflict},
		{&labels.NeedsRebase, defaults.NeedsRebase}, {&labels.Completed, defaults.Completed},
	} {
		if *label.value == "" {
			*label.value = label.fallback
		}
	}

	if c.Git.ReleaseBranch == "" {
		c.Git.ReleaseBranch = "main"
	}
	if len(c.Rules.Kit) == 0 {
		c.Rules.Kit = []string{"git-workflow"}
	}
	if len(c.Agents.Builtin) == 0 {
		c.Agents.Builtin = []string{"pr-reviewer", "conflict-resolver"}
	}

	positive(&c.Review.ScoreThreshold, 7)
	if c.Review.MergeStrategy == "" {
		c.Review.MergeStrategy = "squash"
	}
	// No number of test files is no limit; one below 0 makes no sense, and
	// is none either.
	c.Review.JiTTest.MaxTests = max(c.Review.JiTTest.MaxTests, 0)
	positive(&c.Review.JiTTest.TimeoutSeconds, 120)
	if c.Review.JiTTest.FailurePolicy == "" {
		c.Review.JiTTest.FailurePolicy = "warn"
	}
	if c.Review.JiTTest.Model == "" {
		c.Review.JiTTest.Model = "sonnet"
	}

	positive(&c.Escalation.MaxReviewAttempts, 3)
	// Zero retries cannot be asked for: a file that leaves the key out reads
	// as zero. A negative number asks for none.
	switch {
	case c.Escalation.RetryCount == 0:
		c.Escalation.RetryCount = 2
	case c.Escalation.RetryCount < 0:
		c.Escalation.RetryCount = 0
	}
	positive(&c.Escalation.RetryDelaySeconds, 5)

	positive(&c.Timeouts.GitSeconds, 120)
	positive(&c.Timeouts.GHSeconds, 60)
	positive(&c.Timeouts.CodexMinutes, 30)
	positive(&c.Timeouts.VerifyMinutes, 10)
	positive(&c.Timeouts.GHRetryCount, 3)
	positive(&c.Timeouts.GHRetryBaseDelay, 2)

	if c.Worker.Backend == "" {
		c.Worker.Backend = "codex"
	}
	positive(&c.Engine.MaxParallel, 1)
	positive(&c.Guardrails.HighRisk.DeleteThreshold, 20)
	if c.Guardrails.Injection.Classifier == "" {
		c.Guardrails.Injection.Classifier = ClassifierJudge
	}
	if c.Guardrails.Moderation.Action == "" {
		c.Guardrails.Moderation.Action = ModerationFlag
	}
	if c.Guardrails.PersonalData.Reader == "" {
		c.Guardrails.PersonalData.Reader = DefaultPersonalReader
	}
	if c.Worker.ClaudeCode.Model == "" {
		c.Worker.ClaudeCode.Model = "sonnet"
	}
	positive(&c.Worker.ClaudeCode.MaxTurns, 50)

	positive(&c.Lessons.MaxActive, 30)
	positive(&c.Lessons.InjectTopK, 3)
	positive(&c.Lessons.InjectMaxChars, 800)
	// sonnet is the Claude CLI's model: a distiller on a provider that names
	// none asks on that provider's own (providers.<name>.model).
	if c.Lessons.Distiller.Model == "" && (c.Lessons.Distiller.Provider == "" || c.Lessons.Distiller.Provider == ClaudeProvider) {
		c.Lessons.Distiller.Model = "sonnet"
	}
	positive(&c.Lessons.Distiller.TimeoutSeconds, 60)
}

// positive sets a number that is zero or less to its default.
func positive(value *int, fallback int) {
	if *value <= 0 {
		*value = fallback
	}
}

// BaseBranch returns the branch pull requests go to. A file that names none
// fails validation; a Worker that runs all the same works on develop.
func (c *Config) BaseBranch() string {
	if c.Git.IntegrationBranch == "" {
		return "develop"
	}
	return c.Git.IntegrationBranch
}

// FindRepo returns the repo a ticket names, or nil. The case of the name does
// not matter: a ticket's repo is written by a person, or by a model.
func (c *Config) FindRepo(name string) *Repo {
	for i := range c.Repos {
		if strings.EqualFold(c.Repos[i].Name, name) {
			return &c.Repos[i]
		}
	}
	return nil
}

// TicketRepos lists the repos a ticket can be for: the root of the
// repository, always, and the repos of the file. A name the file writes
// twice, in whatever case, is one repo.
func (c *Config) TicketRepos() []string {
	names := []string{ticket.RootRepo}
	for _, repo := range c.Repos {
		if repo.Name != "" && !containsFold(names, repo.Name) {
			names = append(names, repo.Name)
		}
	}
	return names
}

// TicketRepoDir returns the folder of the repo a ticket names, the way the
// file writes it: "" for the root of the repository, which needs no entry.
func (c *Config) TicketRepoDir(name string) string {
	if repo := c.FindRepo(name); repo != nil {
		return repo.Path
	}
	return ""
}

// HasTicketRepo reports whether a ticket can be for the named repo, whatever
// the case of the name.
func (c *Config) HasTicketRepo(name string) bool {
	return containsFold(c.TicketRepos(), name)
}

func containsFold(names []string, name string) bool {
	for _, known := range names {
		if strings.EqualFold(known, name) {
			return true
		}
	}
	return false
}

// GetVerifyCommands returns the build and test commands of the repo a ticket
// names.
func (c *Config) GetVerifyCommands(repoName string) []string {
	repo := c.FindRepo(repoName)
	if repo == nil {
		return nil
	}
	var commands []string
	if repo.Verify.Build != "" {
		commands = append(commands, repo.Verify.Build)
	}
	if repo.Verify.Test != "" {
		commands = append(commands, repo.Verify.Test)
	}
	return commands
}

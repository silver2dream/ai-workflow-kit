package kickoff

import "github.com/silver2dream/ai-workflow-kit/internal/healthcheck"

// What each check of a run can find, and the facts it is said with
// (docs/developer/specs/setup-checks). The terminal prints a check's English
// message; the workbench says the finding in its own words.

// The checks.
var (
	checkGh          = healthcheck.Check{ID: "gh-cli", Name: "gh CLI"}
	checkGhAuth      = healthcheck.Check{ID: "gh-auth", Name: "gh Auth"}
	checkClaude      = healthcheck.Check{ID: "claude-cli", Name: "claude CLI"}
	checkImplementer = healthcheck.Check{ID: "implementer-cli", Name: "Implementer CLI"}
	checkRemote      = healthcheck.Check{ID: "git-remote", Name: "Git Remote"}
	checkGit         = healthcheck.Check{ID: "git-status", Name: "Git Status"}
	checkStop        = healthcheck.Check{ID: "stop-marker", Name: "Stop Marker"}
	checkLock        = healthcheck.Check{ID: "lock", Name: "Lock File"}
	checkConfig      = healthcheck.Check{ID: "config", Name: "Config"}
	checkImage       = healthcheck.Check{ID: "agent-image", Name: "Agent image"}
	checkRuntime     = healthcheck.Check{ID: "container-runtime", Name: "Container runtime"}
	checkClassifier  = healthcheck.Check{ID: "classifier", Name: "Injection classifier"}
	checkLogins      = healthcheck.Check{ID: "agent-logins", Name: "Agent logins"}
	checkRepoPaths   = healthcheck.Check{ID: "repo-paths", Name: "Repo Paths"}
	checkBranch      = healthcheck.Check{ID: "integration-branch", Name: "Integration Branch"}
	checkRepo        = healthcheck.Check{ID: "github-repo", Name: "GitHub Repo"}
	checkWrite       = healthcheck.Check{ID: "write-access", Name: "Repo Write Access"}
	checkProviders   = healthcheck.Check{ID: "providers", Name: "Providers"}
	checkAgy         = healthcheck.Check{ID: "agy-cli", Name: "agy CLI"}
)

// NoFacts are the facts of a finding said with none.
type NoFacts = healthcheck.None

// ErrorFacts are what a tool, or the configuration, said was wrong: its own
// words, which a page shows as they are.
type ErrorFacts struct {
	Error string `json:"error"`
}

// ImplementerFacts name the implementer's backend and the program it runs.
type ImplementerFacts struct {
	Backend string `json:"backend"`
	Program string `json:"program"`
}

// ConfigFacts are of a configuration that is valid: the project it names,
// and how many of its keys nothing reads, and how many have another name now.
type ConfigFacts struct {
	Project string `json:"project"`
	Unread  int    `json:"unread"`
	Renamed int    `json:"renamed"`
}

// ImageFacts name the agent image.
type ImageFacts struct {
	Image string `json:"image"`
}

// ImageErrorFacts are of an image that cannot be had: which, and what was
// said of it.
type ImageErrorFacts struct {
	Image string `json:"image"`
	Error string `json:"error"`
}

// ImageBuiltFacts are of a built image: which, and the tools its last build
// found in it, each with its version ("claude 2.1.332").
type ImageBuiltFacts struct {
	Image string   `json:"image"`
	Tools []string `json:"tools"`
}

// RuntimeFacts are of what runs the containers: the Docker engine, the runc
// it runs them with (empty when it does not say), when the list of escapes
// was last looked at, and the escapes this runc is older than the fix of.
type RuntimeFacts struct {
	Engine   string   `json:"engine"`
	Runc     string   `json:"runc"`
	Reviewed string   `json:"reviewed"`
	Escapes  []Escape `json:"escapes"`
}

// Escape is a known container escape: its CVE, what it is, and the release
// of runc that fixes it (empty: no release of its line does).
type Escape struct {
	CVE   string `json:"cve"`
	What  string `json:"what"`
	Needs string `json:"needs"`
}

// LoginFacts are the logins of this computer's agent CLIs a run would
// borrow, one for each backend the project uses.
type LoginFacts struct {
	Logins []Login `json:"logins"`
}

// Login is a backend's login: its kind (subscription, api-key, chatgpt,
// google; empty when there is none to borrow), the subscription's plan, where
// an API key is read from, and why there is none.
type Login struct {
	Backend string `json:"backend"`
	Kind    string `json:"kind"`
	Plan    string `json:"plan"`
	From    string `json:"from"`
	Problem string `json:"problem"`
}

// ClassifierChoiceFacts are of a classifier the configuration names that is
// none: the name, why it was taken out of awkit (empty when it never was one),
// and the ones there are.
type ClassifierChoiceFacts struct {
	Kind    string   `json:"kind"`
	Why     string   `json:"why"`
	Choices []string `json:"choices"`
}

// JudgeFacts are of the judge that reads for injections: its backend, its
// model (empty: the backend's own), and the score from which a text is
// stopped.
type JudgeFacts struct {
	Backend string `json:"backend"`
	Model   string `json:"model"`
	BlockAt string `json:"block_at"`
}

// ProvidersFacts are the providers of the configuration, by name.
type ProvidersFacts struct {
	Providers []ProviderFacts `json:"providers"`
}

// ProviderFacts are of a provider: its name, the variable its key is read
// from, the roles that use it, and what it answered when it was asked (empty
// when it answered).
type ProviderFacts struct {
	Name   string   `json:"name"`
	KeyEnv string   `json:"key_env"`
	Users  []string `json:"users"`
	Error  string   `json:"error"`
}

// AgyFacts are of agy: the roles that run on it, and what this agy lacks of
// what awkit gives it.
type AgyFacts struct {
	Users []string `json:"users"`
	Lacks []string `json:"lacks"`
}

// OriginFacts name the remote's URL.
type OriginFacts struct {
	URL string `json:"url"`
}

// BranchFacts name the integration branch.
type BranchFacts struct {
	Branch string `json:"branch"`
}

// RepoFacts name the GitHub repository, as OWNER/NAME or NAME.
type RepoFacts struct {
	Repo string `json:"repo"`
}

// WriteFacts are of the right to write to the repository: the account gh is
// logged in as (empty when it could not be asked), and the repository.
type WriteFacts struct {
	Login string `json:"login"`
	Repo  string `json:"repo"`
}

// ChangesFacts are the paths of the working tree that have changes.
type ChangesFacts struct {
	Files []string `json:"files"`
}

// StopFacts are why the last run stopped (empty when its marker does not
// say).
type StopFacts struct {
	Reason string `json:"reason"`
}

// What the checks find.
var (
	GhMissing   = healthcheck.Find[NoFacts](checkGh, "missing")
	GhInstalled = healthcheck.Find[NoFacts](checkGh, "installed")

	GhSignedOut = healthcheck.Find[NoFacts](checkGhAuth, "signed-out")
	GhSignedIn  = healthcheck.Find[NoFacts](checkGhAuth, "signed-in")

	ClaudeMissing   = healthcheck.Find[NoFacts](checkClaude, "missing")
	ClaudeInstalled = healthcheck.Find[NoFacts](checkClaude, "installed")

	ImplementerMissing   = healthcheck.Find[ImplementerFacts](checkImplementer, "missing")
	ImplementerInstalled = healthcheck.Find[ImplementerFacts](checkImplementer, "installed")

	RemoteNotARepository = healthcheck.Find[NoFacts](checkRemote, "not-a-repository")
	RemoteNoOrigin       = healthcheck.Find[NoFacts](checkRemote, "no-origin")
	RemoteOrigin         = healthcheck.Find[OriginFacts](checkRemote, "origin")

	GitUnreadable = healthcheck.Find[ErrorFacts](checkGit, "unreadable")
	GitChanges    = healthcheck.Find[ChangesFacts](checkGit, "changes")
	GitClean      = healthcheck.Find[NoFacts](checkGit, "clean")

	StopNone = healthcheck.Find[NoFacts](checkStop, "none")
	StopLeft = healthcheck.Find[StopFacts](checkStop, "left")

	LockFree         = healthcheck.Find[NoFacts](checkLock, "free")
	LockStaleCleared = healthcheck.Find[NoFacts](checkLock, "stale-cleared")
	LockHeld         = healthcheck.Find[ErrorFacts](checkLock, "held")

	ConfigUnreadable = healthcheck.Find[ErrorFacts](checkConfig, "unreadable")
	ConfigInvalid    = healthcheck.Find[ErrorFacts](checkConfig, "invalid")
	ConfigValid      = healthcheck.Find[ConfigFacts](checkConfig, "valid")

	ImageConfigUnreadable = healthcheck.Find[ErrorFacts](checkImage, "config-unreadable")
	ImageUnplanned        = healthcheck.Find[ErrorFacts](checkImage, "unplanned")
	ImageNoDocker         = healthcheck.Find[ImageErrorFacts](checkImage, "no-docker")
	ImageNotBuilt         = healthcheck.Find[ImageFacts](checkImage, "not-built")
	ImageBuiltUntried     = healthcheck.Find[ImageFacts](checkImage, "built-untried")
	ImageBuilt            = healthcheck.Find[ImageBuiltFacts](checkImage, "built")

	RuncUnsaid     = healthcheck.Find[RuntimeFacts](checkRuntime, "runc-unsaid")
	RuncUnreadable = healthcheck.Find[RuntimeFacts](checkRuntime, "runc-unreadable")
	RuncFixed      = healthcheck.Find[RuntimeFacts](checkRuntime, "runc-fixed")
	RuncBehind     = healthcheck.Find[RuntimeFacts](checkRuntime, "runc-behind")

	LoginsConfigUnreadable = healthcheck.Find[ErrorFacts](checkLogins, "config-unreadable")
	LoginsMissing          = healthcheck.Find[LoginFacts](checkLogins, "missing")
	LoginsBorrowed         = healthcheck.Find[LoginFacts](checkLogins, "borrowed")

	ClassifierConfigUnreadable = healthcheck.Find[ErrorFacts](checkClassifier, "config-unreadable")
	ClassifierRemoved          = healthcheck.Find[ClassifierChoiceFacts](checkClassifier, "removed")
	ClassifierUnknown          = healthcheck.Find[ClassifierChoiceFacts](checkClassifier, "unknown")
	ClassifierOff              = healthcheck.Find[NoFacts](checkClassifier, "off")
	ClassifierAgentsUnreadable = healthcheck.Find[ErrorFacts](checkClassifier, "agents-unreadable")
	ClassifierJudgeUnreadable  = healthcheck.Find[ErrorFacts](checkClassifier, "judge-unreadable")
	ClassifierJudge            = healthcheck.Find[JudgeFacts](checkClassifier, "judge")

	RepoPathsUnchecked = healthcheck.Find[NoFacts](checkRepoPaths, "unchecked")
	RepoPathsMissing   = healthcheck.Find[ErrorFacts](checkRepoPaths, "missing")
	RepoPathsExist     = healthcheck.Find[NoFacts](checkRepoPaths, "exist")

	BranchUnchecked      = healthcheck.Find[NoFacts](checkBranch, "unchecked")
	BranchUnset          = healthcheck.Find[NoFacts](checkBranch, "unset")
	BranchOnOrigin       = healthcheck.Find[BranchFacts](checkBranch, "on-origin")
	BranchNotPushed      = healthcheck.Find[BranchFacts](checkBranch, "not-pushed")
	BranchMissing        = healthcheck.Find[BranchFacts](checkBranch, "missing")
	BranchUnaskedHere    = healthcheck.Find[BranchFacts](checkBranch, "unasked-here")
	BranchUnaskedMissing = healthcheck.Find[BranchFacts](checkBranch, "unasked-missing")

	RepoNoGh    = healthcheck.Find[NoFacts](checkRepo, "no-gh")
	RepoUnknown = healthcheck.Find[NoFacts](checkRepo, "unknown")
	RepoFound   = healthcheck.Find[RepoFacts](checkRepo, "repo")

	WriteNoGh        = healthcheck.Find[NoFacts](checkWrite, "no-gh")
	WriteUnknownRepo = healthcheck.Find[NoFacts](checkWrite, "unknown-repo")
	WriteUnasked     = healthcheck.Find[RepoFacts](checkWrite, "unasked")
	WriteCan         = healthcheck.Find[WriteFacts](checkWrite, "can-write")
	WriteReadOnly    = healthcheck.Find[WriteFacts](checkWrite, "read-only")

	ProvidersConfigUnreadable = healthcheck.Find[ErrorFacts](checkProviders, "config-unreadable")
	ProvidersInvalid          = healthcheck.Find[ErrorFacts](checkProviders, "invalid")
	ProvidersAnswer           = healthcheck.Find[ProvidersFacts](checkProviders, "answer")
	ProvidersUnused           = healthcheck.Find[ProvidersFacts](checkProviders, "unused")
	ProvidersFailing          = healthcheck.Find[ProvidersFacts](checkProviders, "failing")

	AgyNotInstalled = healthcheck.Find[AgyFacts](checkAgy, "missing")
	AgyOutdated     = healthcheck.Find[AgyFacts](checkAgy, "outdated")
	AgyInstalled    = healthcheck.Find[AgyFacts](checkAgy, "installed")
)

// passed is a check that passed with what it found.
func passed(s healthcheck.Said, message string) CheckResult {
	return CheckResult{Said: s, Passed: true, Message: message}
}

// warned is a check that passed, with something to say of what it found.
func warned(s healthcheck.Said, message string) CheckResult {
	return CheckResult{Said: s, Passed: true, Warning: true, Message: message}
}

// failed is a check that did not pass.
func failed(s healthcheck.Said, message string) CheckResult {
	return CheckResult{Said: s, Message: message}
}

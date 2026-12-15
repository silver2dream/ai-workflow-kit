package doctor

import (
	"github.com/silver2dream/ai-workflow-kit/internal/healthcheck"
	"github.com/silver2dream/ai-workflow-kit/internal/kickoff"
)

// What the checks of what earlier runs left behind can find, and the facts
// each is said with (docs/developer/specs/setup-checks). The checks of what a
// run needs are kickoff's.

// The checks.
var (
	checkLayout        = healthcheck.Check{ID: "layout", Name: "Layout"}
	checkLoopCount     = healthcheck.Check{ID: "loop-count", Name: "Loop Count"}
	checkAttempts      = healthcheck.Check{ID: "attempts", Name: "Attempt Tracking"}
	checkLock          = healthcheck.Check{ID: "lock", Name: "Lock File"}
	checkDeprecated    = healthcheck.Check{ID: "deprecated-file", Name: "Deprecated File"}
	checkTempTickets   = healthcheck.Check{ID: "temp-tickets", Name: "Temp Tickets"}
	checkSessionFiles  = healthcheck.Check{ID: "session-files", Name: "Session Files"}
	checkOrphans       = healthcheck.Check{ID: "orphan-tmp", Name: "Orphan .tmp Files"}
	checkJiTTest       = healthcheck.Check{ID: "jittest-calibration", Name: "JiTTest Calibration"}
	checkConfigVersion = healthcheck.Check{ID: "config-version", Name: "Config Version"}
)

// CountFacts are how many of a thing there are.
type CountFacts struct {
	Count int `json:"count"`
}

// AttemptFacts are of a ticket's attempts: the file they are counted in, and
// how many.
type AttemptFacts struct {
	File  string `json:"file"`
	Count int    `json:"count"`
}

// AgeFacts are how many minutes old a thing is.
type AgeFacts struct {
	Minutes int `json:"minutes"`
}

// LabelFacts are of the open issues with a label: how many, and their
// numbers (the first ten).
type LabelFacts struct {
	Count  int   `json:"count"`
	Issues []int `json:"issues"`
}

// FileFacts name a file, from the project's folder.
type FileFacts struct {
	File string `json:"file"`
}

// VersionFacts are of the configuration's version, and the latest.
type VersionFacts struct {
	Version string `json:"version"`
	Latest  string `json:"latest"`
}

// JiTTestFacts are of the tests written of a change: the share of their
// failures that were false, in percent, and how many runs that is of.
type JiTTestFacts struct {
	Rate string `json:"rate"`
	Runs int    `json:"runs"`
}

// What the checks find.
var (
	LayoutOld = healthcheck.Find[kickoff.NoFacts](checkLayout, "old")

	LoopCountLeft = healthcheck.Find[CountFacts](checkLoopCount, "left")

	AttemptsLeft = healthcheck.Find[AttemptFacts](checkAttempts, "left")

	LockNone    = healthcheck.Find[kickoff.NoFacts](checkLock, "none")
	LockStale   = healthcheck.Find[AgeFacts](checkLock, "stale")
	LockPresent = healthcheck.Find[kickoff.NoFacts](checkLock, "present")

	DeprecatedLeft = healthcheck.Find[FileFacts](checkDeprecated, "left")

	TempTicketsMany = healthcheck.Find[CountFacts](checkTempTickets, "many")

	SessionFilesMany = healthcheck.Find[CountFacts](checkSessionFiles, "many")

	OrphansLeft = healthcheck.Find[CountFacts](checkOrphans, "left")

	JiTTestSuggestBlock = healthcheck.Find[JiTTestFacts](checkJiTTest, "suggest-block")

	ConfigVersionOld = healthcheck.Find[VersionFacts](checkConfigVersion, "old")
)

// The labels of issues the doctor counts, each a check of its own: what it
// is called, and whether awkit reset moves it back.
var labelChecks = []struct {
	label       string
	kind        healthcheck.Kind[LabelFacts]
	canReset    bool
	humanAction string
}{
	{"needs-human-review", labelKind("needs-human-review", "Issues requiring human intervention"), false, "manually review and close/merge"},
	{"review-failed", labelKind("review-failed", "Issues with failed review"), true, ""},
	{"worker-failed", labelKind("worker-failed", "Issues with failed worker"), false, "investigate and retry or close"},
	{"in-progress", labelKind("in-progress", "Issues currently in progress"), false, "wait for completion or manually reset"},
}

// labelKind is the finding of open issues with a label: the check is
// label-<label>.
func labelKind(label, desc string) healthcheck.Kind[LabelFacts] {
	return healthcheck.Find[LabelFacts](healthcheck.Check{ID: "label-" + label, Name: "GitHub: " + desc}, "open")
}

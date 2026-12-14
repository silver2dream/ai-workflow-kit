//go:build !windows && !linux && !darwin

package kickoff

import "time"

// processStarted is not known on this system: ProcessRunningSince reports
// whether the id runs.
func processStarted(int) (time.Time, bool) { return time.Time{}, false }

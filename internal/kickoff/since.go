package kickoff

import "time"

// startSlack is how far a process's start, as the system says it, may be
// after the moment it was known to run: what the system and the record say of
// a time are rounded each their own way.
const startSlack = 2 * time.Second

// ProcessRunningSince reports whether the process pid runs and has run since
// the moment given: it is the same process that was known to run then, not
// another that was given its id after it ended. A system reuses the ids of
// processes that ended; a record of a process (a meeting's, a call's) that
// asks only whether its id runs takes a new process for the one that ended.
// With no moment given, or where the system does not say when a process
// started, it reports whether the id runs.
func ProcessRunningSince(pid int, since time.Time) bool {
	if pid <= 0 || !processAlive(pid) {
		return false
	}
	if since.IsZero() {
		return true
	}
	started, known := processStarted(pid)
	if !known {
		return true
	}
	return !started.After(since.Add(startSlack))
}

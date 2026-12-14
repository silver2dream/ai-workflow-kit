//go:build darwin

package kickoff

import (
	"time"

	"golang.org/x/sys/unix"
)

// processStarted is when the process pid started, as macOS says
// (sysctl kern.proc.pid); false when it cannot be asked.
func processStarted(pid int) (time.Time, bool) {
	info, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || info == nil {
		return time.Time{}, false
	}
	start := info.Proc.P_starttime
	if start.Sec == 0 && start.Usec == 0 {
		return time.Time{}, false
	}
	return time.Unix(int64(start.Sec), int64(start.Usec)*1000), true
}

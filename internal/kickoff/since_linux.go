//go:build linux

package kickoff

import (
	"bytes"
	"os"
	"strconv"
	"strings"
	"time"
)

// userHZ is the unit /proc gives a process's start in: clock ticks of 1/100
// of a second (USER_HZ, fixed at 100 in the kernel's interface to programs on
// the architectures Linux runs on; sysconf(_SC_CLK_TCK) says the same).
const userHZ = 100

// processStarted is when the process pid started: the ticks after boot
// /proc/<pid>/stat says (its 22nd field), from the boot time /proc/stat says.
// False when either cannot be read.
func processStarted(pid int) (time.Time, bool) {
	stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return time.Time{}, false
	}
	// The command's name, in parentheses, may hold spaces: the fields
	// are counted after its closing one, which is field 2.
	end := bytes.LastIndexByte(stat, ')')
	if end < 0 {
		return time.Time{}, false
	}
	fields := strings.Fields(string(stat[end+1:]))
	// Field 3 is the first after the name: field 22 is the 20th of these.
	if len(fields) < 20 {
		return time.Time{}, false
	}
	ticks, err := strconv.ParseInt(fields[19], 10, 64)
	if err != nil {
		return time.Time{}, false
	}
	boot, ok := bootTime()
	if !ok {
		return time.Time{}, false
	}
	return boot.Add(time.Duration(ticks) * time.Second / userHZ), true
}

// bootTime is when the system booted, as /proc/stat says (btime).
func bootTime() (time.Time, bool) {
	data, err := os.ReadFile("/proc/stat")
	if err != nil {
		return time.Time{}, false
	}
	for _, line := range strings.Split(string(data), "\n") {
		if rest, ok := strings.CutPrefix(line, "btime "); ok {
			seconds, err := strconv.ParseInt(strings.TrimSpace(rest), 10, 64)
			if err != nil {
				return time.Time{}, false
			}
			return time.Unix(seconds, 0), true
		}
	}
	return time.Time{}, false
}

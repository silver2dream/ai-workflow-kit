package kickoff

import (
	"os"
	"os/exec"
	"runtime"
	"testing"
	"time"
)

// A process runs since a moment when it started by then: this one, since now;
// not since a day ago, before it started, which is what a record of a process
// that ended reads when its id is given to a new one.
func TestProcessRunningSince(t *testing.T) {
	self := os.Getpid()
	if !ProcessRunningSince(self, time.Now()) {
		t.Error("this process does not run since now")
	}
	if !ProcessRunningSince(self, time.Time{}) {
		t.Error("with no moment, a process that runs runs")
	}
	if _, known := processStarted(self); known == (runtime.GOOS != "windows" && runtime.GOOS != "linux" && runtime.GOOS != "darwin") {
		t.Errorf("when this process started is known on %s: %v", runtime.GOOS, known)
	}
	if _, known := processStarted(self); known && ProcessRunningSince(self, time.Now().Add(-24*time.Hour)) {
		t.Error("this process is taken for one that ran a day ago")
	}
	if ProcessRunningSince(0, time.Now()) || ProcessRunningSince(-1, time.Time{}) {
		t.Error("no process")
	}

	// A process that ended: its id runs no more.
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	if ProcessRunningSince(cmd.Process.Pid, time.Now()) {
		t.Error("a process that ended runs")
	}
	// One that started a moment ago runs since now, and not since before
	// it started.
	child := exec.Command(os.Args[0], "-test.run=^TestHelperSleep$")
	child.Env = append(os.Environ(), "AWKIT_KICKOFF_SLEEP=1")
	before := time.Now().Add(-10 * time.Second)
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = child.Process.Kill(); _, _ = child.Process.Wait() }()
	time.Sleep(200 * time.Millisecond)
	if !ProcessRunningSince(child.Process.Pid, time.Now()) {
		t.Error("a process that runs does not run since now")
	}
	if _, known := processStarted(child.Process.Pid); known && ProcessRunningSince(child.Process.Pid, before) {
		t.Error("a process that started a moment ago runs since ten seconds before")
	}
}

// TestHelperSleep is the process TestProcessRunningSince starts: it waits.
func TestHelperSleep(t *testing.T) {
	if os.Getenv("AWKIT_KICKOFF_SLEEP") != "1" {
		t.Skip("a helper process")
	}
	time.Sleep(30 * time.Second)
}

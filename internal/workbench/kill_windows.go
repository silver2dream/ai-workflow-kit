//go:build windows

package workbench

import (
	"fmt"
	"os/exec"
	"slices"
	"strconv"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/silver2dream/ai-workflow-kit/internal/kickoff"
)

// killTree ends a process and every process it started: a run, and the
// agents and commands it runs; a build of the agent image, and the docker it
// runs. taskkill does what Windows has for it. It fails the whole when one of
// the tree ended by itself while it went (the build's docker, done at that
// moment): what counts is that none of the tree runs once it is done.
func killTree(pid int) error {
	tree := processTree(pid)
	cmd := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(pid))
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow, HideWindow: true}
	// What taskkill says is in the console's code page, not UTF-8: the
	// processes that still run say what went wrong.
	if _, err := cmd.CombinedOutput(); err != nil {
		return treeEnded(tree, fmt.Errorf("taskkill: %w", err), kickoff.ProcessAlive)
	}
	return nil
}

// processTree is a process and every process under it, by the ids of their
// parents, as taskkill /T finds them.
func processTree(root int) []int {
	tree := []int{root}
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return tree
	}
	defer windows.CloseHandle(snapshot)
	children := map[int][]int{}
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	for err := windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		children[int(entry.ParentProcessID)] = append(children[int(entry.ParentProcessID)], int(entry.ProcessID))
	}
	for i := 0; i < len(tree); i++ {
		for _, child := range children[tree[i]] {
			if !slices.Contains(tree, child) {
				tree = append(tree, child)
			}
		}
	}
	return tree
}

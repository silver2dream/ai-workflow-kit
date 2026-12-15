package workbench

import (
	"fmt"
	"strconv"
	"strings"
)

// treeEnded says whether ending a process tree did what it was for: none of
// the tree runs any more. The tool that ended it may fail the whole when one
// of the tree ended by itself while it went through them (taskkill /T does,
// with exit status 255): its error counts only while a process of the tree
// still runs, and then names those that do.
func treeEnded(tree []int, err error, alive func(pid int) bool) error {
	if err == nil {
		return nil
	}
	var still []string
	for _, pid := range tree {
		if alive(pid) {
			still = append(still, strconv.Itoa(pid))
		}
	}
	if len(still) == 0 {
		return nil
	}
	return fmt.Errorf("%v; still running: %s", err, strings.Join(still, ", "))
}

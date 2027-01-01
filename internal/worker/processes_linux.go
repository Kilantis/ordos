package worker

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
)

// descendants walks the current process tree below root. Reparented
// processes are no longer part of that tree.
func descendants(root int) map[int]bool {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	children := map[int][]int{}
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		stat, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "stat"))
		if err != nil {
			continue
		}
		// The name, in parentheses, can contain spaces. The state and the
		// parent follow it.
		fields := bytes.Fields(stat[bytes.LastIndexByte(stat, ')')+1:])
		if len(fields) < 2 {
			continue
		}
		if parent, err := strconv.Atoi(string(fields[1])); err == nil {
			children[parent] = append(children[parent], pid)
		}
	}
	found := map[int]bool{}
	for pending := children[root]; len(pending) > 0; pending = pending[1:] {
		if !found[pending[0]] {
			found[pending[0]] = true
			pending = append(pending, children[pending[0]]...)
		}
	}
	return found
}

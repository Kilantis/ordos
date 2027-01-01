//go:build !linux

package worker

// descendants finds nothing where /proc does not exist. Jobs run on Linux.
func descendants(int) map[int]bool { return nil }

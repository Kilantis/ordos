//go:build !linux

package worker

import "os"

// defaultPipeBytes bounds the final drain on systems where we do not query pipe
// capacity. The 64 KiB fallback is an estimate, not a measured platform limit.
// A bounded drain prevents descendants that keep writing after a command exits
// from holding up completion. An underestimate can lose buffered command output;
// an overestimate can include additional output from those descendants.
const defaultPipeBytes = 64 << 10

// pipeCapacity returns the fallback drain limit on non-Linux systems.
func pipeCapacity(*os.File) (int, error) {
	return defaultPipeBytes, nil
}

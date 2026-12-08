// Package memoryguard provides a best-effort cgroup memory watchdog for job
// containers. It does not replace the kernel's memory limit.
package memoryguard

import (
	"fmt"
	"os"
)

// Mode is opt-in and comes from the resolved job environment, not agent text.
func Mode(environment []string) (string, error) {
	mode := "off"
	for _, entry := range environment {
		if entry == "ORDOS_MEMORY_GUARD" {
			if value, ok := os.LookupEnv(entry); ok {
				mode = value
			}
		}
	}
	switch mode {
	case "off", "observe", "enforce":
		return mode, nil
	default:
		return "", fmt.Errorf("ORDOS_MEMORY_GUARD must be off, observe or enforce")
	}
}

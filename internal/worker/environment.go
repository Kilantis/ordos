package worker

import (
	"os"
	"slices"

	"code.kilantis.com/ordos/internal/execution/protocol"
)

// Start from an explicit list, never the worker's complete environment.
func commandEnvironment(defined []string) []string {
	names := []string{
		"PATH", "HOME", "USER", "LOGNAME", "TMPDIR", "LANG", "LC_ALL", "LC_CTYPE", "TZ", "TERM",
		"ORDOS_SERVER", "ORDOS_EXECUTION", "ORDOS_TOKEN", "ORDOS_REFRESH_TOKEN",
		"ORDOS_CA_FILE", "ORDOS_CA_PEM", "ORDOS_INSECURE",
	}
	names = append(names, protocol.JobVariables...)
	names = append(names, defined...)
	slices.Sort(names)
	var env []string
	for _, name := range slices.Compact(names) {
		if value, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+value)
		}
	}
	return env
}

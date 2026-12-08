package runner

import (
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"time"

	"code.kilantis.com/ordos/internal/runner/internal/docker"
	"code.kilantis.com/ordos/internal/runner/internal/kubernetes"
)

// Open constructs the configured driver without contacting the runtime.
// CheckHealth reports availability separately, allowing the server to start
// while its runtime is unavailable.
//
// project must be a stable, nonempty deployment identifier. Drivers label and
// filter containers with it, so changing it across restarts prevents recovery
// of the previous containers. Configuration loading validates its full syntax;
// this boundary checks only that it is present.
//
// cleanupTimeout bounds cleanup calls. The caller separately
// enforces job creation, startup, and execution deadlines.
func Open(implementation string, section []byte, project string, cleanupTimeout time.Duration, log *slog.Logger) (Runner, error) {
	open, ok := drivers[implementation]
	if !ok {
		// Use the configuration field's vocabulary in the error.
		return nil, fmt.Errorf("driver must be one of %s, got %s",
			strings.Join(Drivers(), ", "), implementation)
	}
	if err := checkProject(project); err != nil {
		return nil, err
	}
	if err := checkCleanupTimeout(cleanupTimeout); err != nil {
		return nil, err
	}
	return open(section, project, cleanupTimeout, log)
}

// ConfigureCleanupTimeout changes the budget for subsequent cleanup operations.
// Operations already in progress keep the timeout they captured when called.
func ConfigureCleanupTimeout(runtime Runner, timeout time.Duration) error {
	if err := checkCleanupTimeout(timeout); err != nil {
		return err
	}
	if configurable, ok := runtime.(interface{ SetCleanupTimeout(time.Duration) }); ok {
		configurable.SetCleanupTimeout(timeout)
	}
	return nil
}

// checkProject prevents unrelated deployments from sharing an empty ownership
// label. Configuration loading checks the identifier's syntax.
func checkProject(project string) error {
	if project == "" {
		return fmt.Errorf("field project-id: must not be empty")
	}
	return nil
}

func checkCleanupTimeout(timeout time.Duration) error {
	if timeout < minCleanupTimeout {
		return fmt.Errorf("field cleanupTimeout: must be at least %s, got %s",
			minCleanupTimeout, timeout)
	}
	return nil
}

// minCleanupTimeout is the minimum cleanup budget. The 30-second policy
// accommodates the usual Kubernetes termination grace period, but does not
// guarantee that cleanup completes within it. Operators may increase the budget.
const minCleanupTimeout = 30 * time.Second

// Drivers returns supported configuration names in sorted order. Configuration
// validation uses this registry rather than maintaining a separate driver list.
func Drivers() []string {
	return slices.Sorted(maps.Keys(drivers))
}

// drivers adapts constructors to Runner while avoiding typed nil interfaces on
// construction errors.
var drivers = map[string]func([]byte, string, time.Duration, *slog.Logger) (Runner, error){
	"docker": func(section []byte, project string, cleanupTimeout time.Duration, log *slog.Logger) (Runner, error) {
		driver, err := docker.New(section, project, cleanupTimeout, log)
		if err != nil {
			return nil, err
		}
		return driver, nil
	},
	"kubernetes": func(section []byte, project string, cleanupTimeout time.Duration, log *slog.Logger) (Runner, error) {
		driver, err := kubernetes.New(section, project, cleanupTimeout, log)
		if err != nil {
			return nil, err
		}
		return driver, nil
	},
}

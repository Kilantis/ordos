package runner

import (
	"fmt"
	"log/slog"
	"time"

	"code.kilantis.com/ordos/internal/runner/internal/kubernetes"
)

// Open constructs the runner from the driver.kubernetes configuration section,
// without contacting the cluster. CheckHealth reports availability separately,
// allowing the server to start while its cluster is unavailable.
//
// project must be a stable, nonempty deployment identifier. Pods are labeled and
// filtered with it, so changing it across restarts prevents recovery of the
// previous pods. Configuration loading validates its full syntax; this boundary
// checks only that it is present.
//
// cleanupTimeout bounds cleanup calls. The caller separately
// enforces job creation, startup, and execution deadlines.
func Open(section []byte, project string, cleanupTimeout time.Duration, log *slog.Logger) (Runner, error) {
	if err := checkProject(project); err != nil {
		return nil, err
	}
	if err := checkCleanupTimeout(cleanupTimeout); err != nil {
		return nil, err
	}
	cluster, err := kubernetes.New(section, project, cleanupTimeout, log)
	if err != nil {
		// Return a nil interface, not one holding a nil *kubernetes.Cluster.
		return nil, err
	}
	return cluster, nil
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

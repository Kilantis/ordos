package api

import (
	"errors"
	"fmt"
	"path"
	"strings"
)

// workerRoutes is the only path prefix that accepts job tokens. Routing and
// authorization share this constant so that moving the routes also moves
// their authorization boundary.
const workerRoutes = "/api/v1/jobRuns"

var errOutsideWorkerRoutes = errors.New("job tokens are restricted to worker routes")

// checkWorkerPath rejects paths outside workerRoutes before token claims are checked.
// In particular, job tokens cannot create runs through POST /api/v1/runs.
//
// Pass the decoded r.URL.Path, not RawPath or EscapedPath. Cleaning resolves
// traversal such as /api/v1/jobRuns/../runs before checking the prefix, but does
// not decode escapes: an undecoded %2e%2e would be treated as a literal segment.
func checkWorkerPath(requestPath string) error {
	cleanPath := path.Clean(requestPath)
	if cleanPath == workerRoutes || strings.HasPrefix(cleanPath, workerRoutes+"/") {
		return nil
	}
	return fmt.Errorf("path %q is outside %s: %w", cutForMessage(requestPath), workerRoutes, errOutsideWorkerRoutes)
}

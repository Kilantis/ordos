package api

import (
	"errors"
	"testing"
)

func TestWorkerPath_AcceptsWorkerRoutes(t *testing.T) {
	// Literal paths verify the API contract independently of workerRoutes.
	for _, path := range []string{
		"/api/v1/jobRuns",
		"/api/v1/jobRuns/e-8f3a91/records",
		"/api/v1/jobRuns/e-8f3a91/output/action",
		"/api/v1/jobRuns/e-8f3a91/artifacts",
		"/api/v1/jobRuns/e-8f3a91/manifest",
	} {
		if err := checkWorkerPath(path); err != nil {
			t.Errorf("checkWorkerPath(%q): %v", path, err)
		}
	}
}

func TestWorkerPath_RejectsOperatorRoutes(t *testing.T) {
	// Path confinement applies regardless of token validity or claims.
	for _, path := range []string{
		"/api/v1/runs",
		"/api/v1/runs/r-114",
		"/api/v1/workflows",
		"/api/v1/project:standby",
		"/api/v1/health",
		"/api/v1/hooks",
		"/hooks/whatever-a-hook-declares",
		"/",
		"",
	} {
		err := checkWorkerPath(path)
		if !errors.Is(err, errOutsideWorkerRoutes) {
			t.Errorf("checkWorkerPath(%q) = %v, want errOutsideWorkerRoutes", path, err)
		}
	}
}

func TestWorkerPath_RejectsTraversal(t *testing.T) {
	// A prefix check without cleaning would accept these paths.
	for _, path := range []string{
		"/api/v1/jobRuns/../runs",
		"/api/v1/jobRuns/e-1/../../project:standby",
		"/api/v1/jobRuns/./../../workflows",
	} {
		if !errors.Is(checkWorkerPath(path), errOutsideWorkerRoutes) {
			t.Errorf("checkWorkerPath(%q) accepted traversal outside worker routes", path)
		}
	}
}

func TestWorkerPath_RequiresCompletePrefixSegment(t *testing.T) {
	// Similar names, including the unsupported singular route, are outside jobs.
	for _, path := range []string{"/api/v1/job-run", "/api/v1/job-run/e-1/records", "/api/v1/jobRuns-extra", "/api/v1/jobRuns2"} {
		if !errors.Is(checkWorkerPath(path), errOutsideWorkerRoutes) {
			t.Errorf("checkWorkerPath(%q) accepted a path outside %s", path, workerRoutes)
		}
	}
}

func TestWorkerPath_RequiresDecodedPath(t *testing.T) {
	// Callers must pass r.URL.Path: path cleaning does not decode %2e%2e.
	const raw = "/api/v1/jobRuns/%2e%2e/runs"
	if err := checkWorkerPath(raw); err != nil {
		t.Fatalf("checkWorkerPath(%q) decoded the escaped path: %v", raw, err)
	}
	if !errors.Is(checkWorkerPath("/api/v1/jobRuns/../runs"), errOutsideWorkerRoutes) {
		t.Fatal("decoded traversal path accepted")
	}
}

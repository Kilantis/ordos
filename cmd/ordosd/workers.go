package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"

	"code.kilantis.com/ordos/internal/api"
)

// workers serves the binaries containers download before starting a job.
// Binaries are loaded once at server startup and shared across requests. This
// avoids reading a separate copy for every container starting concurrently.
type workers struct {
	binaries map[string][]byte
	// names is sorted so unsupported-architecture errors are deterministic.
	names []string
}

// digests lets the launcher authenticate downloads when wget cannot use a custom CA.
func (w *workers) digests() map[string]string {
	digests := make(map[string]string, len(w.binaries))
	for arch, binary := range w.binaries {
		digests[arch] = fmt.Sprintf("%x", sha256.Sum256(binary))
	}
	return digests
}

// ReadWorker returns the binary for arch, or a refusal listing available
// architectures. The returned bytes are shared and must not be modified.
func (w *workers) ReadWorker(_ context.Context, arch string) ([]byte, error) {
	binary, ok := w.binaries[arch]
	if !ok {
		message := fmt.Sprintf("unsupported worker architecture %s; available: %s", quote(arch), availableArchitectures(w.names))
		return nil, api.Refuse(api.InvalidArgument, message,
			api.WithFieldViolations(api.FieldViolation{Field: "arch", Description: message}))
	}
	return binary, nil
}

// availableArchitectures describes an empty list explicitly in diagnostics.
func availableArchitectures(names []string) string {
	if len(names) == 0 {
		return "none (no worker binaries loaded)"
	}
	return strings.Join(names, ", ")
}

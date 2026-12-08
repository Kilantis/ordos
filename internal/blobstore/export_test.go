package blobstore

// Backend exposes the actual backend interface to external contract tests.
// An alias avoids a copied interface drifting from production; the export
// exists only in test builds.
type Backend = store

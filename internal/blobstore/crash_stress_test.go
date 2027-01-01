//go:build integration && stress

package blobstore_test

import "testing"

// Sample interrupted writes without adding timing hooks to production storage.
// Published bytes must be discoverable; an interrupted write may leave a stale key.
func TestDurability_InterruptedWriteLeavesNoUnlistedData(t *testing.T) {
	testCrashDelays(t, "write", verifySurvivingObjectIsListed)
}

// Interrupted deletion may leave a stale listing, but surviving data must remain
// indexed because hashed filenames cannot reconstruct their original keys.
func TestDurability_InterruptedDeleteLeavesNoUnlistedData(t *testing.T) {
	testCrashDelays(t, "delete", verifySurvivingObjectIsListed)
}

func TestDurability_InterruptedReplacementPreservesWholeObject(t *testing.T) {
	testCrashDelays(t, "replace", verifyReplacement)
}

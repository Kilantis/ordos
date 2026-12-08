package main

import "testing"

func TestMergeAssets_ContentAndMode(t *testing.T) {
	base := map[string]assetState{"build.sh": {ETag: "original", Mode: 0o644}}
	theirs := map[string]assetState{"build.sh": {ETag: "original", Mode: 0o755}}
	takes, conflicts := mergeAssets(base, base, theirs)
	if len(conflicts) != 0 || len(takes) != 1 || takes[0].Mode != 0o644 || takes[0].Expect != "original" {
		t.Fatalf("mode update: takes=%+v conflicts=%+v", takes, conflicts)
	}
	mine := map[string]assetState{"build.sh": {ETag: "edited", Mode: 0o644}}
	takes, conflicts = mergeAssets(base, mine, theirs)
	if len(takes) != 0 || len(conflicts) != 1 || conflicts[0].Mine != mine["build.sh"] || conflicts[0].Theirs != theirs["build.sh"] {
		t.Fatalf("conflicting file changes: takes=%+v conflicts=%+v", takes, conflicts)
	}
}

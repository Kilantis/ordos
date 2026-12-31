//go:build !squo

package db_test

import (
	"context"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/db"
)

// A build without the squo build tag refuses a squo database before touching
// its directory or bucket.
func TestOpen_SquoNeedsTheBuildTag(t *testing.T) {
	_, err := db.Open(context.Background(), db.Settings{Path: "ordos-db", Squo: &db.Bucket{Prefix: "database"}})
	if err == nil || !strings.Contains(err.Error(), "build tag squo") {
		t.Fatalf("Open = %v, want a refusal naming the build tag", err)
	}
}

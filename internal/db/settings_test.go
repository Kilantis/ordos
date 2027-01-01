package db_test

import (
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/db"
	_ "code.kilantis.com/ordos/internal/db/driver"
)

// Reject empty paths and bare :memory: before opening connections. The latter
// would give every reader a separate database without the writer's tables.
func TestSettings_InvalidPath(t *testing.T) {
	for _, tc := range []struct {
		what     string
		settings db.Settings
		mentions string
	}{
		{what: "empty path", settings: db.Settings{}, mentions: "field path"},
		{what: "private memory database", settings: db.Settings{Path: ":memory:"}, mentions: "separate database per connection"},
	} {
		t.Run(tc.what, func(t *testing.T) {
			database, err := db.Open(t.Context(), tc.settings)

			if err == nil {
				t.Fatalf("Open accepted %s; cleanup error: %v", tc.what, database.Close())
			}
			if !strings.Contains(err.Error(), "field path") {
				t.Errorf("Open error for %s = %v, want field path included", tc.what, err)
			}
			if !strings.Contains(err.Error(), tc.mentions) {
				t.Errorf("Open error for %s = %v, want substring %s", tc.what, err, tc.mentions)
			}
		})
	}
}

func TestOpen_EngineMissingFromTheBuild(t *testing.T) {
	database, err := db.Open(t.Context(), db.Settings{Engine: "unlinked-test-driver", Path: "unused.db"})
	if err == nil {
		t.Fatalf("Open accepted an engine this build does not include; cleanup error: %v", database.Close())
	}
	if !strings.Contains(err.Error(), "does not include the database engine unlinked-test-driver") {
		t.Fatalf("Open error = %v", err)
	}
}

func TestEngineOptionsCannotOverridePoolSettings(t *testing.T) {
	for _, name := range []string{"_pragma", "_query_only", "_fk", "_sync", "mode", "nolock"} {
		_, err := db.Open(t.Context(), db.Settings{Engine: "sqlite", Path: "unused.db", Options: map[string]string{name: "hidden"}})
		if err == nil || !strings.Contains(err.Error(), "reserved") || strings.Contains(err.Error(), "hidden") {
			t.Fatalf("option %s: %v", name, err)
		}
	}
}

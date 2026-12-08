package db_test

import (
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/db"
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

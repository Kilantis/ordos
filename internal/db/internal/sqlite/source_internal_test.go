package sqlite

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// Paths must remain literal filenames rather than injecting URI settings that
// could change the target file or disable durability.
func TestDataSource_LiteralPath(t *testing.T) {
	for _, tc := range []struct {
		what string
		path string
		want string
	}{
		{
			what: "relative path",
			path: "ordos.db",
			want: "file:ordos.db?mode=rw",
		},
		{
			what: "absolute path",
			path: "/var/lib/ordos/ordos.db",
			want: "file:///var/lib/ordos/ordos.db?mode=rw",
		},
		{
			what: "leading double slash",
			path: "//volume/ordos.db",
			want: "file:////volume/ordos.db?mode=rw",
		},
		{
			what: "query delimiter",
			path: "ordos.db?_pragma=synchronous(OFF)",
			want: "file:ordos.db%3F_pragma=synchronous(OFF)?mode=rw",
		},
		{
			what: "fragment delimiter",
			path: "ordos#1.db",
			want: "file:ordos%231.db?mode=rw",
		},
		{
			what: "escape character",
			path: "ordos%2Fdb",
			want: "file:ordos%252Fdb?mode=rw",
		},
	} {
		t.Run(tc.what, func(t *testing.T) {
			if got := dataSource(tc.path, "mode=rw"); got != tc.want {
				t.Errorf("dataSource(%q) = %q, want %q", tc.path, got, tc.want)
			}
		})
	}
}

// Check explicit settings as well as live PRAGMAs: synchronous=FULL is currently
// a driver default, so readback alone would miss an omitted setting. Transaction
// lock mode has no PRAGMA to read back. Neither should depend on driver defaults.
func TestDataSource_ExplicitWriterSettings(t *testing.T) {
	settings := writerSettings(5 * time.Second)

	for _, tc := range []struct {
		what    string
		setting string
	}{
		{what: "durable commits", setting: "_pragma=synchronous(FULL)"},
		{what: "immediate write lock", setting: "_txlock=immediate"},
	} {
		if !slices.Contains(settings, tc.setting) {
			t.Errorf("writer settings %v omit %s (%s)", settings, tc.setting, tc.what)
		}
	}
}

// Readers must not repeat writer initialization, including journal-mode changes
// that can require a file lock during connection setup.
func TestDataSource_ReaderSettings(t *testing.T) {
	settings := readerSettings(5 * time.Second)

	for _, pragma := range []string{"synchronous", "journal_mode", "foreign_keys"} {
		for _, setting := range settings {
			if strings.Contains(setting, pragma) {
				t.Errorf("reader settings contain writer initialization %s", setting)
			}
		}
	}
}

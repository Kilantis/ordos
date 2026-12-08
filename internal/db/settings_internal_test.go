package db

import (
	"strings"
	"testing"
	"time"
)

// Missing settings use defaults; invalid values identify the field to correct.
func TestSettings_DefaultsAndValidation(t *testing.T) {
	for _, tc := range []struct {
		what     string
		settings Settings
		cores    int
		readers  int
		wait     time.Duration
		mentions string
	}{
		{
			what:     "defaults",
			settings: Settings{Path: "ordos.db"},
			cores:    8,
			readers:  8,
			wait:     5 * time.Second,
		},
		{
			what:     "single-core defaults",
			settings: Settings{Path: "ordos.db"},
			cores:    1,
			readers:  2,
			wait:     5 * time.Second,
		},
		{
			what:     "explicit limits",
			settings: Settings{Path: "ordos.db", Readers: 3, Wait: "1m30s"},
			cores:    8,
			readers:  3,
			wait:     90 * time.Second,
		},
		{
			what:     "zero timeout",
			settings: Settings{Path: "ordos.db", Wait: "0s"},
			cores:    8,
			readers:  8,
			wait:     0,
		},
		{
			what:     "one reader",
			settings: Settings{Path: "ordos.db", Readers: 1},
			cores:    8,
			readers:  1,
			wait:     5 * time.Second,
		},
		{
			what:     "negative reader limit",
			settings: Settings{Path: "ordos.db", Readers: -1},
			mentions: "field readers",
		},
		{
			what:     "invalid duration",
			settings: Settings{Path: "ordos.db", Wait: "for a while"},
			mentions: "field wait",
		},
		{
			what:     "negative timeout",
			settings: Settings{Path: "ordos.db", Wait: "-1s"},
			mentions: "field wait",
		},
		{
			// A submillisecond duration would truncate to no wait.
			what:     "submillisecond timeout",
			settings: Settings{Path: "ordos.db", Wait: "500us"},
			mentions: "field wait",
		},
		{
			// Overflow also parses as zero, unexpectedly disabling the wait.
			what:     "timeout overflow",
			settings: Settings{Path: "ordos.db", Wait: "720h"},
			mentions: "field wait",
		},
		{
			what:     "maximum timeout",
			settings: Settings{Path: "ordos.db", Wait: "596h31m23.647s"},
			cores:    8,
			readers:  8,
			wait:     longestSQLiteWait,
		},
	} {
		t.Run(tc.what, func(t *testing.T) {
			readers, wait, err := tc.settings.poolSettings(tc.cores)

			if tc.mentions != "" {
				if err == nil {
					t.Fatalf("%s: poolSettings returned %d readers and timeout %s, want validation error", tc.what, readers, wait)
				}
				if !strings.Contains(err.Error(), tc.mentions) {
					t.Errorf("%s: error = %v, want substring %s", tc.what, err, tc.mentions)
				}
				return
			}
			if err != nil {
				t.Fatalf("poolSettings: %v, want %d readers and lock timeout %s", err, tc.readers, tc.wait)
			}
			if readers != tc.readers {
				t.Errorf("reader connection limit = %d, want %d", readers, tc.readers)
			}
			if wait != tc.wait {
				t.Errorf("lock timeout = %s, want %s", wait, tc.wait)
			}
		})
	}
}

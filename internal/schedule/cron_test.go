package schedule

import (
	"testing"
	"time"
)

func TestParseFollowsParisClock(t *testing.T) {
	location, err := LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	schedule, err := Parse("30 2 * * *", location)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		after time.Time
		want  time.Time
	}{
		{"skips missing hour", time.Date(2026, 3, 29, 0, 0, 0, 0, time.UTC), time.Date(2026, 3, 30, 0, 30, 0, 0, time.UTC)},
		{"first of repeated hour", time.Date(2026, 10, 25, 0, 0, 0, 0, time.UTC), time.Date(2026, 10, 25, 0, 30, 0, 0, time.UTC)},
		{"second of repeated hour", time.Date(2026, 10, 25, 0, 30, 0, 0, time.UTC), time.Date(2026, 10, 25, 1, 30, 0, 0, time.UTC)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := schedule.Next(tc.after); !got.Equal(tc.want) {
				t.Fatalf("next occurrence after %s = %s, want %s", tc.after, got, tc.want)
			}
		})
	}
}

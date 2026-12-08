package contract_test

import (
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/runner/internal/contract"
)

// Both runtimes use whole seconds. A shared conversion gives subsecond values
// at least one second of graceful termination instead of immediate killing.
func TestGraceSeconds_WholeSecondsWithMinimum(t *testing.T) {
	cases := []struct {
		name  string
		grace time.Duration
		want  int64
	}{
		{name: "zero uses minimum", grace: 0, want: 1},
		{name: "millisecond uses minimum", grace: time.Millisecond, want: 1},
		{name: "999 milliseconds uses minimum", grace: 999 * time.Millisecond, want: 1},
		{name: "one second", grace: time.Second, want: 1},
		// Above the minimum, fractional seconds are truncated.
		{name: "fractional second truncated", grace: 1500 * time.Millisecond, want: 1},
		{name: "fraction below thirty seconds truncated", grace: 29999 * time.Millisecond, want: 29},
		{name: "whole duration preserved", grace: 30 * time.Second, want: 30},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := contract.GraceSeconds(c.grace); got != c.want {
				t.Errorf("GraceSeconds(%s) = %d, want %d", c.grace, got, c.want)
			}
		})
	}
}

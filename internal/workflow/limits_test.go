package workflow_test

import (
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/workflow"
)

func TestLimits_JobTimeout(t *testing.T) {
	// Explicit timeouts and defaults are capped by the project maximum.
	minutes := func(n int) workflow.Duration { return workflow.Duration(time.Duration(n) * time.Minute) }
	for _, tc := range []struct {
		name    string
		timeout workflow.Duration
		limits  workflow.Limits
		want    time.Duration
	}{
		{"explicit timeout", minutes(30), workflow.Limits{MaxJobDuration: minutes(60)}, 30 * time.Minute},
		{"project default", 0, workflow.Limits{Job: minutes(20), MaxJobDuration: minutes(60)}, 20 * time.Minute},
		{"ceiling fallback", 0, workflow.Limits{MaxJobDuration: minutes(60)}, time.Hour},
		{"explicit timeout capped", minutes(90), workflow.Limits{MaxJobDuration: minutes(60)}, time.Hour},
		{"default capped", 0, workflow.Limits{Job: minutes(90), MaxJobDuration: minutes(60)}, time.Hour},
		{"unbounded", 0, workflow.Limits{}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.limits.JobTimeout(tc.timeout); got != tc.want {
				t.Errorf("timeout = %s, want %s", got, tc.want)
			}
		})
	}
}

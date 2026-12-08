package runner_test

import (
	"testing"

	"code.kilantis.com/ordos/internal/runner"
)

func TestFailure_String(t *testing.T) {
	cases := []struct {
		name    string
		failure runner.Failure
		want    string
	}{
		{name: "creation", failure: runner.CreateError, want: "create error"},
		{name: "startup", failure: runner.StartError, want: "start error"},
		{name: "watch", failure: runner.RunError, want: "run error"},
		{name: "unknown classification", failure: runner.Failure(0), want: "create error"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.failure.String(); got != c.want {
				t.Errorf("Failure(%d).String() = %q, want %q", int(c.failure), got, c.want)
			}
		})
	}
}

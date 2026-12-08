package main

import (
	"errors"
	"strings"
	"testing"
)

func TestStopFailures_ReportsRunsAndCauses(t *testing.T) {
	if got := stopFailures(nil, nil); got != nil {
		t.Errorf("stopFailures without failed stops = %v, want nil", got)
	}
	err := stopFailures(
		[]string{"a-run", "another-run"},
		[]error{errors.New("container not found"), errors.New("runtime unavailable")})
	if err == nil {
		t.Fatal("want an error identifying failed stops")
	}
	for _, want := range []string{"a-run", "another-run", "runtime unavailable"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error is missing %q: %v", want, err)
		}
	}
}

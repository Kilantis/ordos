package main

import "testing"

func TestRun_InvalidArguments(t *testing.T) {
	for _, args := range [][]string{
		{"serve"},
		{"lint", "/tmp"},
		{"serve", "/tmp", "--now"},
		{"/tmp", "check"},
	} {
		switch err := run(args); {
		case err == nil:
			t.Errorf("want the usage for %q, got nothing", args)
		case err.Error() != usage:
			t.Errorf("want the usage for %q, got %q", args, err)
		}
	}
}

package main

import (
	"flag"
	"io"
	"testing"
)

func TestReadFlags_EndMarkerAndLiteralFlagValues(t *testing.T) {
	for _, test := range []struct {
		name             string
		args             []string
		positional, body string
		verbose          bool
	}{
		{"leading marker", []string{"--", "--body"}, "--body", "", false},
		{"marker as value", []string{"--body", "--", "file"}, "file", "--", false},
		{"flag name as value", []string{"--body", "--id", "--", "-file"}, "-file", "--id", false},
		{"boolean before marker", []string{"--verbose", "--", "-file"}, "-file", "", true},
		{"inline marker value", []string{"--body=--", "--", "-file"}, "-file", "--", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			set := flag.NewFlagSet("test", flag.ContinueOnError)
			body := set.String("body", "", "")
			id := set.String("id", "", "")
			verbose := set.Bool("verbose", false, "")
			positional, err := readFlags(set, test.args)
			if err != nil {
				t.Fatal(err)
			}
			if positional != test.positional || *body != test.body || *id != "" || *verbose != test.verbose {
				t.Fatalf("positional=%q body=%q id=%q verbose=%t", positional, *body, *id, *verbose)
			}
		})
	}
	set := flag.NewFlagSet("test", flag.ContinueOnError)
	set.SetOutput(io.Discard)
	id := set.String("id", "", "")
	if _, err := readFlags(set, []string{"file", "--", "--id", "another"}); err == nil || *id != "" {
		t.Fatalf("extra literal arguments: err=%v id=%q", err, *id)
	}
}

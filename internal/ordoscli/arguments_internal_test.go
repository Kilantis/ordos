package ordoscli

import (
	"flag"
	"reflect"
	"testing"
)

func TestParser_EndOfFlagsPreservesLiteralArguments(t *testing.T) {
	for _, test := range []struct {
		name             string
		args, positional []string
		body             string
		verbose          bool
	}{
		{"leading marker", []string{"--", "--body"}, []string{"--body"}, "", false},
		{"marker after positional", []string{"file", "--", "--body", "text"}, []string{"file", "--body", "text"}, "", false},
		{"marker as value", []string{"--body", "--", "file"}, []string{"file"}, "--", false},
		{"flag name as value", []string{"--body", "--id", "--", "-file"}, []string{"-file"}, "--id", false},
		{"boolean before marker", []string{"--verbose", "--", "-file"}, []string{"-file"}, "", true},
		{"inline marker value", []string{"--body=--", "--", "-file"}, []string{"-file"}, "--", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := &parser{flags: flag.NewFlagSet("test", flag.ContinueOnError), args: test.args}
			body := p.flags.String("body", "", "")
			id := p.flags.String("id", "", "")
			verbose := p.flags.Bool("verbose", false, "")
			positional, err := p.read(len(test.positional))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(positional, test.positional) || *body != test.body || *id != "" || *verbose != test.verbose {
				t.Fatalf("positional=%v body=%q id=%q verbose=%t", positional, *body, *id, *verbose)
			}
		})
	}
}

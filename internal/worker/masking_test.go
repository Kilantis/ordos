package worker

import (
	"strings"
	"testing"
)

// theServiceKey includes indentation and standalone braces to test line masking.
const theServiceKey = "{\n  \"type\": \"service_account\",\n  \"key\": \"k\"\n}"

// theKubeconfig includes ordinary text that can overlap another secret's prefix.
const theKubeconfig = "clusters:\n- cluster:\n    server: https://k8s\n  name: prod"

// Exercise whitespace changes and overlapping values without redacting empty
// values or standalone structural punctuation.
func TestMask_Replace(t *testing.T) {
	cases := []struct {
		name  string
		given []string
		text  string
		want  string
	}{
		{
			name: "no secrets",
			text: "the key is s3cret",
			want: "the key is s3cret",
		},
		{
			name:  "single match",
			given: []string{"s3cret"},
			text:  "the key is s3cret",
			want:  "the key is redacted",
		},
		{
			name:  "repeated match",
			given: []string{"s3cret"},
			text:  "s3cret and s3cret",
			want:  "redacted and redacted",
		},
		{
			name:  "match inside surrounding text",
			given: []string{"s3cret"},
			text:  "Bearer:s3cret=",
			want:  "Bearer:redacted=",
		},
		{
			name:  "duplicate secrets",
			given: []string{"s3cret", "s3cret"},
			text:  "the key is s3cret",
			want:  "the key is redacted",
		},
		{
			name:  "longer secret contains shorter secret",
			given: []string{"s3", "s3cret"},
			text:  "s3cret",
			want:  "redacted",
		},
		{
			name:  "unchanged multiline secret",
			given: []string{theServiceKey},
			text:  "the key is " + theServiceKey + " there",
			want:  "the key is redacted there",
		},
		{
			name:  "multiline secret with different line breaks",
			given: []string{theServiceKey},
			text:  "{\n\"type\":\n\"service_account\",\n\"key\":\n\"k\"\n}",
			want:  "redacted",
		},
		{
			name:  "multiline secret with different indentation",
			given: []string{theServiceKey},
			text:  "{\n\t\t\"type\": \"service_account\",\n\t\t\"key\": \"k\"\n}",
			want:  "redacted",
		},
		{
			name:  "individual secret line",
			given: []string{theServiceKey},
			text:  "  \"key\": \"k\"",
			want:  "  redacted",
		},
		{
			name:  "structural braces remain visible",
			given: []string{theServiceKey},
			text:  "if [ -d out ]; then { echo built; }; fi",
			want:  "if [ -d out ]; then { echo built; }; fi",
		},
		{
			// The longer source pattern matches less text because whitespace
			// has variable width. Sorting alternatives by length is insufficient.
			name:  "longest match differs from longest source pattern",
			given: []string{"a" + strings.Repeat(" ", 20) + "b", "a b c"},
			text:  "a b c",
			want:  "redacted",
		},
		{
			name:  "overlapping secrets",
			given: []string{"deploy   key", "key AKIAI44QH8DHBEXAMPLE"},
			text:  "deploy   key AKIAI44QH8DHBEXAMPLE",
			want:  "redacted",
		},
		{
			name:  "overlap with reversed pattern order",
			given: []string{"key AKIAI44QH8DHBEXAMPLE", "the deploy   key"},
			text:  "the deploy   key AKIAI44QH8DHBEXAMPLE",
			want:  "redacted",
		},
		{
			name:  "secret overlaps another secret line",
			given: []string{theKubeconfig, "prod-AKIAI44QH8DHBEXAMPLE"},
			text:  "name: prod-AKIAI44QH8DHBEXAMPLE",
			want:  "redacted",
		},
		{
			name:  "overlap with surrounding text",
			given: []string{"deploy   key", "key AKIAI44QH8DHBEXAMPLE"},
			text:  "wrote deploy   key AKIAI44QH8DHBEXAMPLE to disk",
			want:  "wrote redacted to disk",
		},
		{
			name:  "literal regexp metacharacter",
			given: []string{"s3.cret"},
			text:  "s3xcret and s3.cret",
			want:  "s3xcret and redacted",
		},
		{
			name:  "empty secret",
			given: []string{""},
			text:  "the key is s3cret",
			want:  "the key is s3cret",
		},
		{
			name:  "whitespace-only secret",
			given: []string{"  \n\t"},
			text:  "the key is s3cret",
			want:  "the key is s3cret",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := newMask(c.given).replace(c.text); got != c.want {
				t.Errorf("newMask(%q).replace(%q) = %q, want %q", c.given, c.text, got, c.want)
			}
		})
	}
}

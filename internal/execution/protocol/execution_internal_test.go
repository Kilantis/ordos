package protocol

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestTruncateDiagnostic_SizeLimit(t *testing.T) {
	whole := strings.Repeat("x", MaxLineBytes)
	cases := []struct {
		name       string
		text       string
		unchanged  bool
		wantSuffix string
	}{
		{name: "exact size limit", text: whole, unchanged: true},
		{name: "one byte above limit", text: whole + "x", wantSuffix: "truncated (1 B)"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := TruncateDiagnostic(c.text)

			if c.unchanged {
				if got != c.text {
					t.Errorf("text changed at size limit: got %d bytes ending %q", len(got), got[max(0, len(got)-40):])
				}
				return
			}
			if len(got) > MaxLineBytes {
				t.Errorf("truncated text has %d bytes, maximum %d", len(got), MaxLineBytes)
			}
			if !strings.HasSuffix(got, c.wantSuffix) {
				t.Errorf("text ends with %q, want suffix %q", got[max(0, len(got)-40):], c.wantSuffix)
			}
		})
	}
}

// Incoming headers enforce the same size limit as worker-generated headers.
func TestBatchCheck_CommandSizeLimit(t *testing.T) {
	cases := []struct {
		name      string
		textBytes int
		want      string
	}{
		{name: "command header at limit", textBytes: MaxBatchBytes},
		{name: "command header above limit", textBytes: MaxBatchBytes + 1, want: "field commands: total size exceeds"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			batch := Batch{Attempt: 1, Number: 1, Records: []Record{
				{Type: JobRecord, Attempt: 1, Commands: []string{strings.Repeat("z", c.textBytes)}}}}

			err := batch.Check(1)

			if c.want == "" {
				if err != nil {
					t.Errorf("Check rejected a valid command header: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("Check accepted an oversized command header")
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("Check error %q does not contain %q", err, c.want)
			}
		})
	}
}

// JSON replaces invalid bytes with Unicode replacement characters. Apply the
// byte limit to the text the server decodes, including a cut inside a rune.
func TestTruncateDiagnostic_JSONRoundTripStaysWithinRecordLimit(t *testing.T) {
	for name, text := range map[string]string{
		"unicode at cut":        "x" + strings.Repeat("界", MaxLineBytes),
		"invalid byte at limit": strings.Repeat("a", MaxLineBytes-1) + "\xff",
		"invalid output":        strings.Repeat("\xff", MaxLineBytes),
	} {
		t.Run(name, func(t *testing.T) {
			bounded := TruncateDiagnostic(text)
			if !utf8.ValidString(bounded) {
				t.Error("diagnostic contains invalid UTF-8")
			}
			encoded, err := json.Marshal(Record{Type: OutputRecord, Stream: Out, Text: bounded})
			if err != nil {
				t.Fatal(err)
			}
			var record Record
			if err := json.Unmarshal(encoded, &record); err != nil {
				t.Fatal(err)
			}
			if err := (Batch{Attempt: 1, Number: 2, Records: []Record{record}}).CheckJob(1, 1); err != nil {
				t.Fatalf("server rejects diagnostic after JSON transport: %v", err)
			}
		})
	}
}

func TestPromptTokensRequireACP(t *testing.T) {
	for _, input := range []string{PromptOnStdin, PromptInEnv, PromptOverACP} {
		err := CheckPrompts([]Prompt{{Body: "do work", Input: input, Tokens: true}}, []string{"agent"})
		if (err == nil) != (input == PromptOverACP) {
			t.Errorf("tokens with %s: %v", input, err)
		}
	}
}

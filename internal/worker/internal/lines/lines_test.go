package lines_test

import (
	"slices"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/worker/internal/lines"
)

// split collects lines from a sequence of writes, optionally flushing the tail.
func split(maxBytes int, writes []string, flush bool) []string {
	var output []string
	splitter := lines.Splitter{MaxBytes: maxBytes, Line: func(text []byte, start, end int) { text = text[start:end]; output = append(output, string(text)) }}
	for _, write := range writes {
		splitter.Append([]byte(write))
	}
	if flush {
		splitter.Flush()
	}
	return output
}

func TestSplitter_CompleteLines(t *testing.T) {
	cases := []struct {
		name   string
		writes []string
		want   []string
	}{
		{name: "empty input"},
		{name: "one line", writes: []string{"one\n"}, want: []string{"one"}},
		{name: "two lines in one write", writes: []string{"one\ntwo\n"}, want: []string{"one", "two"}},
		{name: "one line across three writes", writes: []string{"on", "e", "\n"}, want: []string{"one"}},
		{name: "newline in next write", writes: []string{"one", "\ntwo\n"}, want: []string{"one", "two"}},
		{name: "empty line", writes: []string{"\n"}, want: []string{""}},
		{name: "unterminated final line", writes: []string{"one\ntwo"}, want: []string{"one"}},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := split(8, c.writes, false); !slices.Equal(got, c.want) {
				t.Errorf("split(%q) = %q, want %q", c.writes, got, c.want)
			}
		})
	}
}

// Exact-limit lines must not introduce an empty line when the newline arrives.
func TestSplitter_LineSizeLimit(t *testing.T) {
	cases := []struct {
		name   string
		writes []string
		flush  bool
		want   []string
	}{
		{
			name:   "one byte below limit",
			writes: []string{strings.Repeat("x", 7) + "\n"},
			want:   []string{strings.Repeat("x", 7)},
		},
		{
			name:   "exactly at limit",
			writes: []string{strings.Repeat("x", 8) + "\n"},
			want:   []string{strings.Repeat("x", 8)},
		},
		{
			name:   "one byte above limit",
			writes: []string{strings.Repeat("x", 9) + "\n"},
			want:   []string{strings.Repeat("x", 8), "x"},
		},
		{
			name:   "exact limit with delayed newline",
			writes: []string{strings.Repeat("x", 8), "\n"},
			want:   []string{strings.Repeat("x", 8)},
		},
		{
			name:   "above limit with delayed newline",
			writes: []string{strings.Repeat("x", 9), "\n"},
			want:   []string{strings.Repeat("x", 8), "x"},
		},
		{
			name:   "long unterminated line",
			writes: []string{strings.Repeat("x", 20)},
			want:   []string{strings.Repeat("x", 8), strings.Repeat("x", 8)},
		},
		{
			name:   "flush long unterminated line",
			writes: []string{strings.Repeat("x", 20)},
			flush:  true,
			want:   []string{strings.Repeat("x", 8), strings.Repeat("x", 8), "xxxx"},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := split(8, c.writes, c.flush); !slices.Equal(got, c.want) {
				t.Errorf("split(%q, flush=%t) = %q, want %q", c.writes, c.flush, got, c.want)
			}
		})
	}
}

func TestSplitter_FlushUnterminatedLine(t *testing.T) {
	cases := []struct {
		name   string
		writes []string
		want   []string
	}{
		{name: "newline-terminated output", writes: []string{"one\n"}, want: []string{"one"}},
		{name: "unterminated final line", writes: []string{"one\ntwo"}, want: []string{"one", "two"}},
		{name: "empty input"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := split(8, c.writes, true); !slices.Equal(got, c.want) {
				t.Errorf("split(%q, flush=true) = %q, want %q", c.writes, got, c.want)
			}
		})
	}
}

func TestSplitterPreservesUTF8AcrossWrites(t *testing.T) {
	for _, writes := range [][]string{{"abc界def\n"}, {"abc\xe7", "\x95", "\x8cdef"}} {
		got := split(4, writes, true)
		if !slices.Equal(got, []string{"abc", "界d", "ef"}) {
			t.Errorf("chunks = %q", got)
		}
	}
}

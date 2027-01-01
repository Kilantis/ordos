// Package lines splits command output into bounded records.
package lines

import (
	"bytes"
	"unicode/utf8"
)

// Splitter belongs to one output stream. Line receives the record at
// window[start:end] with up to ContextBytes of the same line on either side
// for masking. The window is valid only during the callback.
type Splitter struct {
	MaxBytes     int
	ContextBytes int
	Line         func(window []byte, start, end int)

	rest  []byte
	start int
}

func (c *Splitter) Append(p []byte) {
	c.rest = append(c.rest, p...)
	c.emit(false)
}

func (c *Splitter) Flush() {
	c.emit(true)
	c.rest = nil
	c.start = 0
}

func (c *Splitter) emit(final bool) {
	for c.start < len(c.rest) {
		pending := c.rest[c.start:]
		n := min(len(pending), c.MaxBytes+c.ContextBytes+1)
		newline := bytes.IndexByte(pending[:n], '\n')
		if newline >= 0 {
			n = newline
		} else if !final && n <= c.MaxBytes+c.ContextBytes {
			return
		}
		if n <= c.MaxBytes {
			c.Line(c.rest[:c.start+n], c.start, c.start+n)
			c.rest = pending[min(n+1, len(pending)):]
			c.start = 0
			continue
		}
		// A rune may straddle both the record limit and two writes.
		end := c.MaxBytes
		for end > 0 && c.MaxBytes-end < utf8.UTFMax && !utf8.RuneStart(pending[end]) {
			end--
		}
		if end == 0 || c.MaxBytes-end == utf8.UTFMax {
			end = c.MaxBytes
		}
		c.Line(c.rest[:c.start+min(n, end+c.ContextBytes)], c.start, c.start+end)
		c.start += end
		discard := max(c.start-c.ContextBytes, 0)
		c.rest = c.rest[discard:]
		c.start -= discard
	}
}

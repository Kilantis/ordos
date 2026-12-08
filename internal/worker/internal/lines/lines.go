// Package lines splits command output into bounded lines. Splitting long lines
// prevents output without newlines from accumulating in memory indefinitely.
package lines

import "bytes"

// Splitter buffers incomplete lines. It is not safe for concurrent use; each
// output stream needs its own instance to avoid combining stdout and stderr.
type Splitter struct {
	// MaxBytes must be positive. Longer lines are split; a line exactly this
	// long stays whole and does not produce an extra empty line.
	MaxBytes int
	// Line receives each line without its newline. The slice is only valid
	// during the callback; callers that retain it must copy it.
	Line func([]byte)

	// rest holds the incomplete final line.
	rest []byte
}

// Append buffers output and emits complete lines in order.
func (c *Splitter) Append(p []byte) {
	c.rest = append(c.rest, p...)
	for {
		newline := bytes.IndexByte(c.rest, '\n')
		switch {
		// Check the newline first to avoid an extra empty line at the limit.
		case newline >= 0 && newline <= c.MaxBytes:
			c.Line(c.rest[:newline])
			c.rest = c.rest[newline+1:]
		case len(c.rest) > c.MaxBytes:
			c.Line(c.rest[:c.MaxBytes])
			c.rest = c.rest[c.MaxBytes:]
		default:
			return
		}
	}
}

// Flush emits any unterminated final line and clears the buffer. It emits
// nothing if the output ended with a newline or was empty.
func (c *Splitter) Flush() {
	if len(c.rest) == 0 {
		return
	}
	c.Line(c.rest)
	c.rest = nil
}

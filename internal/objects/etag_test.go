package objects_test

import (
	"bytes"
	"errors"
	"io"
	"testing"
	"testing/iotest"

	"code.kilantis.com/ordos/internal/objects"
)

func TestContentETagRejectsInterruptedInput(t *testing.T) {
	for _, size := range []int{5, objects.ChunkThreshold, objects.ChunkThreshold + 1} {
		body := io.MultiReader(bytes.NewReader(bytes.Repeat([]byte("x"), size)), iotest.ErrReader(io.ErrUnexpectedEOF))
		if _, err := objects.ContentETag(body); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("%d bytes: got %v, want unexpected EOF", size, err)
		}
	}
}

// Return the failure with the last bytes, then EOF. ReadFull can otherwise
// discard this failure when those bytes fill its buffer.
type finalErrorReader struct{ *bytes.Reader }

func (r finalErrorReader) Read(buffer []byte) (int, error) {
	n, err := r.Reader.Read(buffer)
	if n > 0 && r.Len() == 0 {
		return n, io.ErrUnexpectedEOF
	}
	return n, err
}

func TestContentETagRejectsErrorWithFullBuffer(t *testing.T) {
	body := finalErrorReader{bytes.NewReader(make([]byte, objects.ChunkThreshold))}
	if _, err := objects.ContentETag(body); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("got %v, want unexpected EOF", err)
	}
}

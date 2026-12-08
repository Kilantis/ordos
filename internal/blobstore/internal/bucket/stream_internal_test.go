package bucket

import (
	"errors"
	"io"
	"testing"
)

// Reader errors remain failures even when the accompanying bytes fill a part.
func TestReadStreamPart_PreservesErrorAfterFinalBytes(t *testing.T) {
	buffer := make([]byte, 4)
	n, err := readStreamPart(t.Context(), failedPart{}, buffer)
	if n != 4 || string(buffer) != "part" || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("read = %d bytes %q, error %v; want part and UnexpectedEOF", n, buffer, err)
	}
}

type failedPart struct{}

func (failedPart) Read(buffer []byte) (int, error) {
	return copy(buffer, "part"), io.ErrUnexpectedEOF
}

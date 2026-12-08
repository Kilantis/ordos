//go:build integration && linux

package worker

import (
	"bytes"
	"path/filepath"
	"syscall"
	"testing"

	"code.kilantis.com/ordos/internal/execution/protocol"
)

// resizedPipeBytes exceeds the initial pipe size to exercise capacity requery.
// This integration test requires the kernel to permit a 1 MiB pipe.
const resizedPipeBytes = 1 << 20

// Draining with only the original capacity would discard buffered command output.
func TestDrainBuffered_ResizedPipe(t *testing.T) {
	recorder := newRecorder(t.Context(), job{Job: protocol.Job{Attempt: 1}}, &batchCountingHost{})
	var output bytes.Buffer
	pipe, err := openCommandFIFO(filepath.Join(t.TempDir(), "out"), recorder.streamFor(&output, 0, protocol.Out))
	if err != nil {
		t.Fatalf("opening command output pipe: %v", err)
	}
	t.Cleanup(func() { pipe.from.Close() })
	// Model the command resizing its inherited write descriptor.
	resizePipe(t, pipe)
	// Buffer more than the initial capacity before closing the sole writer.
	content := bytes.Repeat([]byte("x"), resizedPipeBytes-1)
	if _, err := pipe.file.Write(content); err != nil {
		t.Fatalf("buffering %d bytes in resized pipe: %v", len(content), err)
	}
	pipe.file.Close()

	writerOpen := pipe.drainBuffered()

	if output.Len() != len(content) {
		t.Errorf("drained %d bytes from resized pipe, want %d",
			output.Len(), len(content))
	}
	if writerOpen {
		t.Error("draining resized pipe reported an open writer after the sole writer closed")
	}
}

// resizePipe increases capacity through the command's write descriptor.
func resizePipe(t *testing.T, pipe *commandPipe) {
	t.Helper()
	conn, err := pipe.file.SyscallConn()
	if err != nil {
		t.Fatalf("accessing pipe descriptor for resize: %v", err)
	}
	var errno syscall.Errno
	if err := conn.Control(func(fd uintptr) {
		_, _, errno = syscall.Syscall(syscall.SYS_FCNTL, fd, syscall.F_SETPIPE_SZ, resizedPipeBytes)
	}); err != nil {
		t.Fatalf("controlling pipe descriptor for resize: %v", err)
	}
	if errno != 0 {
		t.Fatalf("resizing pipe to %d bytes: %v", resizedPipeBytes, errno)
	}
}

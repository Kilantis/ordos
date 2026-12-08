package main

import (
	"errors"
	"io"
	"net"
	"testing"
	"testing/synctest"
	"time"
)

func TestWriteTimeout_StalledPeerAndProgress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client, server := net.Pipe()
		defer client.Close()
		defer server.Close()
		connection := &writeTimeoutConn{Conn: client, timeout: time.Second}
		for range 3 {
			done := make(chan error, 1)
			go func() { _, err := io.CopyN(io.Discard, server, 1); done <- err }()
			if _, err := connection.Write([]byte("x")); err != nil {
				t.Fatal(err)
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			time.Sleep(800 * time.Millisecond)
		}
		// The transfer exceeded its inactivity limit while making progress.
		// Once the peer stops reading, the blocked write must fail.
		started := time.Now()
		_, err := connection.Write([]byte("blocked"))
		var timeout net.Error
		if !errors.As(err, &timeout) || !timeout.Timeout() {
			t.Fatalf("stalled write: %v", err)
		}
		if elapsed := time.Since(started); elapsed != time.Second {
			t.Fatalf("stalled write returned after %s", elapsed)
		}
	})
}

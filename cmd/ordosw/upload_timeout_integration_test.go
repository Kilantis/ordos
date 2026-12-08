//go:build integration

package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestHost_UploadStallClosesStreamingProducer(t *testing.T) {
	received := make(chan struct{})
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, request *http.Request) {
		if _, err := io.CopyN(io.Discard, request.Body, 1); err == nil {
			close(received)
		}
		<-release
	}))
	defer server.Close()
	defer close(release)
	host, hostErr := newHost(environment{server: server.URL, token: "token", execution: "one"})
	if hostErr != nil {
		t.Fatal(hostErr)
	}
	transport := host.client.Transport.(*http.Transport)
	defer transport.CloseIdleConnections()
	dial := transport.DialContext
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		connection, err := dial(ctx, network, address)
		if err != nil {
			return nil, err
		}
		bounded, ok := connection.(*writeTimeoutConn)
		if !ok {
			connection.Close()
			return nil, errors.New("worker connection has no write deadline")
		}
		bounded.timeout = 250 * time.Millisecond
		return bounded, nil
	}
	input, output := io.Pipe()
	defer input.Close()
	produced := make(chan error, 1)
	go func() {
		_, err := io.CopyN(output, zeroUploadReader{}, 64<<20)
		output.CloseWithError(err)
		produced <- err
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	client, _, _ := resourceAddress(host, "output", "object")
	err := host.finish(client.request(ctx, http.MethodPut, "/content", nil, input, -1, "", true))
	var timeout net.Error
	if !errors.As(err, &timeout) || !timeout.Timeout() || ctx.Err() != nil {
		t.Fatalf("upload stall: %v (context %v)", err, ctx.Err())
	}
	select {
	case <-received:
	default:
		t.Fatal("test did not reach upload body")
	}
	select {
	case err := <-produced:
		if err == nil {
			t.Fatal("stalled peer accepted complete upload")
		}
	case <-ctx.Done():
		t.Fatal("producer stayed blocked after upload failed")
	}
}

type zeroUploadReader struct{}

func (zeroUploadReader) Read(buffer []byte) (int, error) { clear(buffer); return len(buffer), nil }

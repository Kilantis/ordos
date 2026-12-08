//go:build integration

package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/settings"
	"code.kilantis.com/ordos/internal/tlscerts"
)

func TestListenAll_BindFailureClosesEarlierListeners(t *testing.T) {
	// Binding the same fixed port twice fails after the first bind succeeds.
	reservation, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := reservation.Addr().String()
	reservation.Close()
	if _, err := listenAll([]string{address, address}); err == nil {
		t.Fatal("duplicate bind succeeded")
	}
	reopened, err := net.Listen("tcp", address)
	if err != nil {
		t.Fatalf("first listener was not released: %v", err)
	}
	reopened.Close()
}

func TestServeListeners(t *testing.T) {
	for _, https := range []bool{false, true} {
		name := "http"
		if https {
			name = "https"
		}
		t.Run(name, func(t *testing.T) {
			listeners, err := listenAll([]string{"127.0.0.1:0", "127.0.0.1:0"})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				for _, listener := range listeners {
					listener.Close()
				}
			})
			server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.WriteString(w, "ok")
			})}
			transport := &http.Transport{}
			t.Cleanup(transport.CloseIdleConnections)
			if https {
				materials, err := tlscerts.Load(settings.TLS{Enabled: true}, t.TempDir(), []string{"127.0.0.1"})
				if err != nil {
					t.Fatal(err)
				}
				server.TLSConfig = materials.Config
				roots := x509.NewCertPool()
				if !roots.AppendCertsFromPEM(materials.CA) {
					t.Fatal("invalid CA")
				}
				transport.TLSClientConfig = &tls.Config{RootCAs: roots}
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- serveListeners(ctx, server, listeners) }()
			t.Cleanup(func() { server.Close() })
			client := &http.Client{Transport: transport, Timeout: 5 * time.Second}
			for _, listener := range listeners {
				response, err := client.Get(name + "://" + listener.Addr().String())
				if err != nil {
					t.Fatal(err)
				}
				body, err := io.ReadAll(response.Body)
				response.Body.Close()
				if err != nil || response.StatusCode != http.StatusOK || string(body) != "ok" {
					t.Fatalf("response: %d %q, %v", response.StatusCode, body, err)
				}
			}
			cancel()
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("listeners did not stop")
			}
			for _, listener := range listeners {
				conn, err := net.DialTimeout("tcp", listener.Addr().String(), time.Second)
				if err == nil {
					conn.Close()
					t.Fatalf("listener %s still accepts connections", listener.Addr())
				}
			}
		})
	}
}

func TestServeListeners_FailureStopsOtherListeners(t *testing.T) {
	listeners, err := listenAll([]string{"127.0.0.1:0", "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.NotFoundHandler()}
	t.Cleanup(func() {
		server.Close()
		for _, listener := range listeners {
			listener.Close()
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- serveListeners(ctx, server, listeners) }()
	// A closed listener must also stop sockets whose Serve call has not started.
	listeners[0].Close()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("listener failure was not reported")
		}
	case <-ctx.Done():
		t.Fatal("server did not stop after listener failure")
	}
	conn, err := net.DialTimeout("tcp", listeners[1].Addr().String(), time.Second)
	if err == nil {
		conn.Close()
		t.Fatal("second listener still accepts connections")
	}
}

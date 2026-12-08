package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
)

// Bind every address before serving, so a bind failure cannot leave a
// partially reachable server running.
func listenAll(addresses []string) ([]net.Listener, error) {
	if len(addresses) == 0 {
		return nil, errors.New("listen: at least one address is required")
	}
	var listeners []net.Listener
	for _, address := range addresses {
		listener, err := net.Listen("tcp", address)
		if err != nil {
			for _, opened := range listeners {
				opened.Close()
			}
			return nil, fmt.Errorf("listen on %s: %w", address, err)
		}
		listeners = append(listeners, listener)
	}
	return listeners, nil
}

// One HTTP server owns all listeners and shuts down their connections together.
func serveListeners(ctx context.Context, server *http.Server, listeners []net.Listener) error {
	defer func() {
		// Also close listeners whose Serve call has not started at shutdown.
		for _, listener := range listeners {
			listener.Close()
		}
	}()
	stopped := make(chan error, len(listeners))
	useTLS := server.TLSConfig != nil
	for _, listener := range listeners {
		go func() {
			var err error
			if useTLS {
				err = server.ServeTLS(listener, "", "")
			} else {
				err = server.Serve(listener)
			}
			if errors.Is(err, http.ErrServerClosed) {
				err = nil
			}
			stopped <- err
		}()
	}
	var result error
	remaining := len(listeners)
	select {
	case result = <-stopped:
		remaining--
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), stoppingWait)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		result = errors.Join(result, fmt.Errorf("HTTP shutdown: %w", err), server.Close())
	}
	for range remaining {
		result = errors.Join(result, <-stopped)
	}
	return result
}

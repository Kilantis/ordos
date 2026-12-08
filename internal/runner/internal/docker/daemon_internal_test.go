package docker

import (
	"errors"
	"fmt"
	"testing"

	cerrdefs "github.com/containerd/errdefs"
)

// Bare paths use Unix sockets; explicit URL schemes are preserved.
func TestDaemonURL_Schemes(t *testing.T) {
	for _, c := range []struct {
		socket string
		want   string
	}{
		{socket: "/var/run/docker.sock", want: "unix:///var/run/docker.sock"},
		{socket: "unix:///var/run/docker.sock", want: "unix:///var/run/docker.sock"},
		{socket: "tcp://192.168.1.4:2375", want: "tcp://192.168.1.4:2375"},
		{socket: "npipe:////./pipe/docker_engine", want: "npipe:////./pipe/docker_engine"},
		{socket: "", want: "unix://"},
	} {
		if got := daemonURL(c.socket); got != c.want {
			t.Errorf("daemonURL(%q) = %q, want %q", c.socket, got, c.want)
		}
	}
}

func TestDial_DefaultSocket(t *testing.T) {
	_, s, err := dial(nil)

	if err != nil {
		t.Fatalf("construct default daemon client: %v", err)
	}
	if s.Socket != defaultSocket {
		t.Errorf("default socket = %s, want %s", s.Socket, defaultSocket)
	}
}

// Cleanup treats not-found and conflict errors as already removed/removing.
func TestIsGone_ErrorClassification(t *testing.T) {
	for _, c := range []struct {
		name string
		err  error
		want bool
	}{
		{name: "not found", err: cerrdefs.ErrNotFound, want: true},
		{name: "removal conflict", err: cerrdefs.ErrConflict, want: true},
		{
			name: "wrapped not found",
			err:  fmt.Errorf("stopping container: %w", cerrdefs.ErrNotFound),
			want: true,
		},
		{name: "communication failure", err: errors.New("dialing daemon: connection refused")},
		{name: "nil", err: nil},
	} {
		if got := isGone(c.err); got != c.want {
			t.Errorf("isGone(%s) = %v, want %v", c.name, got, c.want)
		}
	}
}

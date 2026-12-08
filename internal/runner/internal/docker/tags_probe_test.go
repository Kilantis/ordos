//go:build integration && ordosprobe

package docker

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"code.kilantis.com/ordos/internal/runner/internal/contract"
)

func TestProbeRunnerTagsShareReplacedFiles(t *testing.T) {
	if socket := probeSocket(); strings.Contains(socket, "://") && !strings.HasPrefix(socket, "unix://") {
		t.Skip("bind mount probe requires a local Docker daemon")
	}
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "state"), []byte("initial"), 0600); err != nil {
		t.Fatal(err)
	}
	p := newProbe(t)
	p.tags = map[string]tagSettings{
		"writer": {Mounts: []mountSettings{{Source: directory, Target: "/auth"}}},
		"reader": {Mounts: []mountSettings{{Source: directory, Target: "/auth", ReadOnly: true}}},
	}
	ctx, cancel := context.WithTimeout(t.Context(), probeWait)
	defer cancel()
	start := func(name, tag, command string) contract.Handle {
		t.Helper()
		var tags []string
		if tag != "" {
			tags = []string{tag}
		}
		handle, err := p.Start(ctx, contract.Job{ExecutionID: name, Image: probeImage, RunnerTags: tags, Entrypoint: []string{"/bin/sh", "-c", command}})
		if err != nil {
			t.Fatal(err)
		}
		return handle
	}
	reader := start("reader", "reader", `until test "$(cat /auth/state)" = refreshed; do sleep 0.1; done; ! touch /auth/forbidden`)
	writer := start("writer", "writer", `printf refreshed > /auth/new; mv /auth/new /auth/state`)
	for _, handle := range []contract.Handle{writer, reader, start("untagged", "", `test ! -e /auth/state`)} {
		code, err := p.Watch(ctx, handle)
		if err != nil || code != 0 {
			t.Fatalf("Watch: exit=%d err=%v", code, err)
		}
	}
	value, err := os.ReadFile(filepath.Join(directory, "state"))
	if err != nil || string(value) != "refreshed" {
		t.Fatalf("host state=%q err=%v", value, err)
	}
}

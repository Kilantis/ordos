//go:build integration && ordosprobe

package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/execution/protocol"
	"code.kilantis.com/ordos/internal/settings"
	"code.kilantis.com/ordos/internal/tlscerts"
)

// Requires local Docker on Linux: host networking reaches the test HTTPS server.
func TestEntrypoint_BusyBoxHTTPS(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses Docker host networking on Linux")
	}
	dir := t.TempDir()
	binary := filepath.Join(dir, "ordosw")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", binary, "../ordosw")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build worker: %v\n%s", err, output)
	}
	data, err := os.ReadFile(binary)
	if err != nil {
		t.Fatal(err)
	}
	digest := (&workers{binaries: map[string][]byte{runtime.GOARCH: data}}).digests()[runtime.GOARCH]
	tls, err := tlscerts.Load(settings.TLS{Enabled: true}, dir, []string{"127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := tlscerts.Load(settings.TLS{Enabled: true}, filepath.Join(dir, "other"), []string{"127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	var contacted, completed atomic.Bool
	web := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/v1/workers/") {
			http.ServeFile(w, r, binary)
			return
		}
		if r.Header.Get("Authorization") != "Bearer probe-token" {
			http.Error(w, "missing token", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/v1/jobRuns/probe/manifest":
			contacted.Store(true)
			json.NewEncoder(w).Encode(protocol.Job{Name: "probe", Attempt: 1, Started: time.Now(), MaxRetryDelay: time.Second, Environment: []string{"DECLARED"}, Commands: []string{
				`set -e; test -n "$ORDOS_CA_FILE"; test -s "$ORDOS_CA_FILE"; test "${IMAGE_SECRET-unset}" = unset; test "$DECLARED" = kept; export JOB_MARKER=kept`,
				`test "$JOB_MARKER" = kept && ordosw output action done && echo busybox-worker-ok`,
			}})
		case "/api/v1/jobRuns/probe/outcome":
			var outcome protocol.Outcome
			if err := json.NewDecoder(r.Body).Decode(&outcome); err != nil {
				t.Error(err)
			}
			completed.Store(outcome.Status != nil && *outcome.Status == 0 && outcome.Failed == "")
			w.WriteHeader(http.StatusNoContent)
		default:
			io.Copy(io.Discard, r.Body)
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	web.TLS = tls.Config
	web.StartTLS()
	defer web.Close()
	for _, tc := range []struct {
		name, ca      string
		trusted       bool
		user, workdir string
		writeFailure  bool
	}{
		{name: "trusted CA", ca: string(tls.CA), trusted: true},
		{name: "wrong CA", ca: string(other.CA)},
		// BusyBox's working directory, /, belongs to root: a non-root job
		// declares a writable workdir, which also becomes its HOME.
		{name: "non-root", ca: string(tls.CA), trusted: true, user: "65534:65534", workdir: "/tmp"},
		{name: "unwritable working directory", ca: string(tls.CA), user: "65534:65534", writeFailure: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			contacted.Store(false)
			completed.Store(false)
			name := "ordos-https-probe-" + strconv.FormatInt(time.Now().UnixNano(), 36)
			// Keep cleanup independent of the test command's timeout.
			t.Cleanup(func() {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				exec.CommandContext(ctx, "docker", "rm", "-f", name).Run()
			})
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			command := entrypoint(false, true)
			args := []string{"run", "--rm", "--name", name, "--network", "host", "-e", "ORDOS_WORKER_SHA256_" + strings.ToUpper(runtime.GOARCH) + "=" + digest,
				"-e", "ORDOS_SERVER=" + web.URL, "-e", "ORDOS_EXECUTION=probe", "-e", "ORDOS_TOKEN=probe-token", "-e", "ORDOS_CA_PEM=" + tc.ca, "-e", "DECLARED=kept", "-e", "IMAGE_SECRET=must-not-leak"}
			if tc.user != "" {
				args = append(args, "--user", tc.user)
			}
			if tc.workdir != "" {
				args = append(args, "-e", "ORDOS_WORKDIR="+tc.workdir)
			}
			args = append(args, "busybox:latest", "timeout", "8")
			args = append(args, command...)
			output, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput()
			if tc.writeFailure {
				if err == nil || contacted.Load() || !strings.Contains(string(output), "is not writable by user") {
					t.Fatalf("unwritable working directory: %v\n%s", err, output)
				}
				return
			}
			if !strings.Contains(string(output), "warning:") || !strings.Contains(string(output), "checking the worker digest") {
				t.Fatalf("missing BusyBox warning: %v\n%s", err, output)
			}
			if tc.trusted {
				if err != nil || !contacted.Load() || !completed.Load() || !strings.Contains(string(output), "busybox-worker-ok") {
					t.Fatalf("worker did not complete over HTTPS: %v\n%s", err, output)
				}
			} else if err == nil || contacted.Load() || !strings.Contains(string(output), "certificate signed by unknown authority") {
				t.Fatalf("worker did not reject the wrong CA: %v\n%s", err, output)
			}
		})
	}
}

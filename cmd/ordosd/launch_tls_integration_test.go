//go:build integration

package main

import (
	"code.kilantis.com/ordos/internal/settings"
	"code.kilantis.com/ordos/internal/tlscerts"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestEntrypoint_VerifiedDownload(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("container entrypoint requires a POSIX shell")
	}
	for _, tc := range []struct {
		name, tool, caPath string
		fails              bool
	}{
		{"curl", "curl", "", false},
		{"wget", "wget", "", false},
		{"wget verification failure", "wget", "", true},
		{"curl custom path", "curl", "custom CA/root.pem", false},
		{"wget custom path", "wget", "custom CA/root.pem", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for _, name := range []string{"uname", "dirname", "mkdir", "chmod", "grep"} {
				path, err := exec.LookPath(name)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(path, filepath.Join(dir, name)); err != nil {
					t.Fatal(err)
				}
			}
			// Isolate PATH so the script can only select this downloader.
			downloader := `#!/bin/sh
if [ "$1" = --help ]; then echo --ca-certificate; exit 0; fi
verified=
while [ "$#" -gt 0 ]; do
 case "$1" in
  --cacert) shift; [ "$1" = "$ORDOS_CA_FILE" ] && verified=yes ;;
  --ca-certificate=*) [ "$1" = "--ca-certificate=$ORDOS_CA_FILE" ] && verified=yes ;;
  -o|-O) shift; output="$1" ;;
  -k|--no-check-certificate) exit 99 ;;
 esac
 shift
done
[ "$verified" = yes ] || exit 98
[ "$DOWNLOAD_FAIL" != yes ] || exit 23
printf '#!/bin/sh\n[ -n "$ORDOS_CA_FILE" ] && [ -s "$ORDOS_CA_FILE" ] || exit 97\necho worker-started\n' > "$output"
`
			if err := os.WriteFile(filepath.Join(dir, tc.tool), []byte(downloader), 0700); err != nil {
				t.Fatal(err)
			}
			// Shell metacharacters must remain data, including literal substitutions.
			ca := "-----BEGIN CERTIFICATE-----\n$(touch injected); `$HOME` %s\n-----END CERTIFICATE-----\n"
			command := entrypoint(false, true)
			cmd := exec.CommandContext(t.Context(), command[0], command[1:]...)
			// HOME is the working directory, where the worker and CA go.
			cmd.Dir = dir
			fail := "no"
			if tc.fails {
				fail = "yes"
			}
			cmd.Env = []string{"PATH=" + dir, "ORDOS_SERVER=https://ordos.example", "ORDOS_CA_PEM=" + ca, "DOWNLOAD_FAIL=" + fail}
			caPath := filepath.Join(dir, ".ordos", "ca.pem")
			if tc.caPath != "" {
				caPath = filepath.Join(dir, tc.caPath)
				cmd.Env = append(cmd.Env, "ORDOS_CA_FILE="+caPath)
			}
			output, err := cmd.CombinedOutput()
			written, readErr := os.ReadFile(caPath)
			if readErr != nil || string(written) != ca {
				t.Fatalf("CA bytes changed: %q, %v", written, readErr)
			}
			if tc.fails {
				var failed *exec.ExitError
				if !errors.As(err, &failed) || failed.ExitCode() != 23 || strings.Contains(string(output), "worker-started") {
					t.Fatalf("failed verification ran the worker: %s, %v", output, err)
				}
			} else if err != nil || !strings.Contains(string(output), "worker-started") {
				t.Fatalf("verified download failed: %s, %v", output, err)
			}
		})
	}
}

func TestEntrypoint_HTTPSDownload(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires a POSIX shell")
	}
	materials, err := tlscerts.Load(settings.TLS{Enabled: true}, t.TempDir(), []string{"127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := tlscerts.Load(settings.TLS{Enabled: true}, t.TempDir(), []string{"127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("#!/bin/sh\necho worker-started\n"))
	}))
	server.TLS = materials.Config
	server.StartTLS()
	defer server.Close()
	for _, tool := range []string{"curl", "wget"} {
		t.Run(tool, func(t *testing.T) {
			downloader, err := exec.LookPath(tool)
			if err != nil {
				t.Skipf("%s is not installed", tool)
			}
			if tool == "wget" {
				help, _ := exec.Command(downloader, "--help").CombinedOutput()
				if !strings.Contains(string(help), "--ca-certificate") {
					t.Skip("wget has no custom CA support")
				}
			}
			for _, good := range []bool{true, false} {
				dir := t.TempDir()
				for _, name := range []string{"uname", "dirname", "mkdir", "chmod", "grep", tool} {
					path, err := exec.LookPath(name)
					if err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(path, filepath.Join(dir, name)); err != nil {
						t.Fatal(err)
					}
				}
				ca := materials.CA
				if !good {
					ca = other.CA
				}
				command := entrypoint(false, true)
				cmd := exec.CommandContext(t.Context(), command[0], command[1:]...)
				cmd.Dir = dir
				cmd.Env = []string{"PATH=" + dir, "ORDOS_SERVER=" + server.URL, "ORDOS_CA_PEM=" + string(ca)}
				output, err := cmd.CombinedOutput()
				if good && (err != nil || !strings.Contains(string(output), "worker-started")) {
					t.Fatalf("valid CA: %v\n%s", err, output)
				}
				if !good && (err == nil || strings.Contains(string(output), "worker-started")) {
					t.Fatalf("wrong CA ran worker: %v\n%s", err, output)
				}
			}
		})
	}
}

func TestEntrypoint_CannotWriteCA(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires a POSIX shell")
	}
	dir := t.TempDir()
	// A directory at the file path makes the write fail even as root.
	if err := os.MkdirAll(filepath.Join(dir, ".ordos", "ca.pem"), 0700); err != nil {
		t.Fatal(err)
	}
	command := entrypoint(false, true)
	cmd := exec.CommandContext(t.Context(), command[0], command[1:]...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "ORDOS_CA_PEM=public CA")
	output, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(output), "cannot write CA file") {
		t.Fatalf("CA write failure: %v\n%s", err, output)
	}
	if _, err := os.Stat(filepath.Join(dir, ".bin", "ordosw")); !os.IsNotExist(err) {
		t.Fatal("worker download started after CA write failure")
	}
}

// HOME is the working directory: the declared workdir, or else the directory
// the image starts in. A missing or unwritable one fails the job before the
// download.
func TestEntrypoint_WorkingDirectoryIsHome(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires a POSIX shell")
	}
	locked := t.TempDir()
	if err := os.Chmod(locked, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0700) })
	command := entrypoint(false, true)
	run := func(start, workdir string) (string, error) {
		cmd := exec.CommandContext(t.Context(), command[0], command[1:]...)
		cmd.Dir = start
		cmd.Env = append(os.Environ(), "HOME="+t.TempDir(), "ORDOS_CA_PEM=public CA", "ORDOS_SERVER=http://127.0.0.1:1")
		if workdir != "" {
			cmd.Env = append(cmd.Env, "ORDOS_WORKDIR="+workdir)
		}
		output, err := cmd.CombinedOutput()
		return string(output), err
	}
	// The download fails without a server; the CA file shows where HOME went.
	caIn := func(dir string) string {
		written, _ := os.ReadFile(filepath.Join(dir, ".ordos", "ca.pem"))
		return string(written)
	}

	declared, start := t.TempDir(), t.TempDir()
	if output, _ := run(start, declared); caIn(declared) != "public CA" || caIn(start) != "" {
		t.Errorf("declared workdir: want the CA under %s only\n%s", declared, output)
	}
	image := t.TempDir()
	if output, _ := run(image, ""); caIn(image) != "public CA" {
		t.Errorf("image working directory: want the CA under %s\n%s", image, output)
	}
	if output, err := run(start, filepath.Join(declared, "missing")); err == nil || !strings.Contains(output, "does not exist in the image") {
		t.Errorf("missing workdir: %v\n%s", err, output)
	}
	if os.Geteuid() != 0 {
		for _, tc := range []struct{ start, workdir string }{{start, locked}, {locked, ""}} {
			if output, err := run(tc.start, tc.workdir); err == nil || !strings.Contains(output, "is not writable by user") {
				t.Errorf("unwritable working directory %+v: %v\n%s", tc, err, output)
			}
		}
	}
}

func TestEntrypoint_RejectsUnverifiedWorker(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"mkdir", "chmod", "dirname", "grep", "uname", "sha256sum"} {
		path, err := exec.LookPath(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(path, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	const downloader = `#!/bin/sh
if [ "$1" = --help ]; then exit 0; fi
while [ "$1" != -O ]; do shift; done
printf '#!/bin/sh\necho worker-started\n' > "$2"
`
	if err := os.WriteFile(filepath.Join(dir, "wget"), []byte(downloader), 0700); err != nil {
		t.Fatal(err)
	}
	command := entrypoint(false, true)
	if runtime.GOOS == "windows" {
		t.Skip("requires a POSIX shell")
	}
	digest := (&workers{binaries: map[string][]byte{"test": []byte("#!/bin/sh\necho worker-started\n")}}).digests()["test"]
	for _, expected := range []string{"", strings.Repeat("0", 64), digest} {
		cmd := exec.CommandContext(t.Context(), command[0], command[1:]...)
		cmd.Dir = dir
		cmd.Env = []string{"PATH=" + dir, "ORDOS_SERVER=https://ordos.example", "ORDOS_CA_PEM=test", "ORDOS_WORKER_SHA256_AMD64=" + expected, "ORDOS_WORKER_SHA256_ARM64=" + expected}
		output, err := cmd.CombinedOutput()
		started := strings.Contains(string(output), "worker-started")
		if expected == digest {
			if err != nil || !started {
				t.Fatalf("valid download: %v %s", err, output)
			}
		} else if err == nil || started || !strings.Contains(string(output), "digest mismatch") {
			t.Fatalf("unverified download: %v %s", err, output)
		}
	}
}

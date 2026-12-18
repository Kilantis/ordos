// Package memorysuite plays the factory's memory.sh against a project memory
// store: the scenarios of one job and its neighbors, and agents that read,
// merge and write the same memories at once.
//
// The same scenarios run against the fake ordosw of tests/factory and against
// the real server in cmd/ordosd, so the fake cannot drift from the server's
// revision rules unnoticed.
package memorysuite

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// Memory is a project memory as ordos holds it.
type Memory struct {
	Content  string
	Revision int64
	Deleted  bool
}

// Project is one project memory store that jobs share.
type Project interface {
	// Job returns the environment of a new job on these memories: ordosw on
	// PATH and what it needs to reach ordos.
	Job(t *testing.T) []string
	// Unreachable returns ENV changed so that ordos cannot be reached.
	Unreachable(env []string) []string
	// Stored returns the memory KEY as ordos holds it.
	Stored(t *testing.T, key string) (Memory, bool)
	// Requests counts the memory requests that reached ordos, and among them
	// those that change a memory.
	Requests() (all, mutations int)
}

// Open returns a new, empty project memory store for one test.
type Open func(t *testing.T) Project

// scriptTimeout bounds one memory.sh invocation, so a defect cannot hang the
// test.
const scriptTimeout = time.Minute

// script is the factory's memory.sh.
var script = func() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "..", "..", "..", "examples", "factory", "definitions", "assets", "scripts", "memory.sh")
}()

// job is one factory job: its own record of the revisions it has read, on a
// project memory store that other jobs may change.
type job struct {
	t       *testing.T
	project Project
	env     []string
	work    string
	down    bool
}

func newJob(t *testing.T, project Project) *job {
	t.Helper()
	if _, err := exec.LookPath("jq"); err != nil {
		t.Fatal("memory.sh needs jq on PATH")
	}
	work := t.TempDir()
	env := append(project.Job(t),
		"MEMORY_SEEN_DIR="+filepath.Join(work, "seen"),
		"TMPDIR="+t.TempDir(),
	)
	return &job{t: t, project: project, env: env, work: work}
}

// otherJob is another job on the same project memories, with its own record
// of revisions.
func (j *job) otherJob() *job { return newJob(j.t, j.project) }

type result struct {
	code           int
	stdout, stderr string
}

// exec runs memory.sh with ARGS. It may be called from any goroutine.
func (j *job) exec(args ...string) (result, error) {
	ctx, cancel := context.WithTimeout(context.Background(), scriptTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", append([]string{script}, args...)...)
	cmd.Env = j.env
	if j.down {
		cmd.Env = j.project.Unreachable(slices.Clone(j.env))
	}
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	r := result{stdout: stdout.String(), stderr: stderr.String()}
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		return r, ctx.Err()
	case errors.As(err, &exit):
		r.code = exit.ExitCode()
	case err != nil:
		return r, err
	}
	return r, nil
}

// run executes memory.sh with ARGS and returns its status and output.
func (j *job) run(args ...string) result {
	j.t.Helper()
	r, err := j.exec(args...)
	if err != nil {
		j.t.Fatalf("memory.sh %q: %v\nstderr: %s", args, err, r.stderr)
	}
	return r
}

// file writes CONTENT to a file of the job and returns its path.
func (j *job) file(content string) string {
	j.t.Helper()
	path, err := writeFile(j.work, content)
	if err != nil {
		j.t.Fatal(err)
	}
	return path
}

// writeFile writes CONTENT to a new file in DIR and returns its path. It may
// be called from any goroutine.
func writeFile(dir, content string) (string, error) {
	f, err := os.CreateTemp(dir, "note-*.md")
	if err != nil {
		return "", err
	}
	_, err = f.WriteString(content)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return f.Name(), err
}

// write runs memory.sh write KEY with CONTENT.
func (j *job) write(key, content string) result {
	j.t.Helper()
	return j.run("write", key, "Title of "+key, j.file(content))
}

func (j *job) stored(key string) (Memory, bool) { return j.project.Stored(j.t, key) }

func (j *job) mutations() int {
	_, n := j.project.Requests()
	return n
}

func expect(t *testing.T, r result, code int, stderr string) {
	t.Helper()
	if r.code != code {
		t.Fatalf("exit status %d, want %d\nstdout: %s\nstderr: %s", r.code, code, r.stdout, r.stderr)
	}
	if !strings.Contains(r.stderr, stderr) {
		t.Fatalf("stderr %q does not contain %q", r.stderr, stderr)
	}
}

func expectContent(t *testing.T, j *job, key, content string) {
	t.Helper()
	m, ok := j.stored(key)
	if !ok || m.Deleted || m.Content != content {
		t.Fatalf("memory %s = %+v (exists %v), want content %q", key, m, ok, content)
	}
}

func expectDeleted(t *testing.T, j *job, key string) {
	t.Helper()
	if m, ok := j.stored(key); !ok || !m.Deleted {
		t.Fatalf("memory %s = %+v (exists %v), want deleted", key, m, ok)
	}
}

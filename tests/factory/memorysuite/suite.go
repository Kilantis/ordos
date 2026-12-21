// Package memorysuite plays the factory's memory.sh against a project memory
// store: the scenarios of one job and its neighbors, and agents that read,
// merge and write the same memories at once.
//
// The same scenarios run against the fake ordosw of tests/factory and against
// the real server in cmd/ordosd, so the fake cannot drift from the server's
// revision rules unnoticed. The scenarios of element notes shared by several
// jobs run on stores that implement ElementProject.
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

// Memory is a memory as ordos holds it.
type Memory struct {
	Content  string
	Revision int64
	Deleted  bool
}

// Project is one project memory store that jobs share.
type Project interface {
	// Job returns the environment of a new job on these memories, on an
	// element of its own: ordosw on PATH and what it needs to reach ordos.
	Job(t *testing.T) []string
	// Unreachable returns ENV changed so that ordos cannot be reached.
	Unreachable(env []string) []string
	// Stored returns the project memory KEY as ordos holds it.
	Stored(t *testing.T, key string) (Memory, bool)
	// Requests counts the memory requests that reached ordos, and among them
	// those that change a memory.
	Requests() (all, mutations int)
}

// ElementProject is a Project whose jobs may run on a chosen element, as the
// jobs of one intent and its dream do, and read and write its element notes.
type ElementProject interface {
	Project
	// JobOn returns the environment of a new job on ELEMENT, such as
	// "intent/rooms-12".
	JobOn(t *testing.T, element string) []string
	// StoredOn returns the element memory KEY of ELEMENT as ordos holds it.
	StoredOn(t *testing.T, element, key string) (Memory, bool)
}

// BatchProject is an ElementProject whose jobs may also read the notes of
// every element of a type, as the batch dream reads the notes of every intent.
type BatchProject interface {
	ElementProject
	// JobReading returns the environment of a new job on ELEMENT that reads
	// the memories of every element of ELEMENT_TYPE.
	JobReading(t *testing.T, element, elementType string) []string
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
// memory store that other jobs may change. Its helpers address the notes of
// one scope: project notes, or the element notes of the element it runs on.
type job struct {
	t       *testing.T
	project Project
	env     []string
	work    string
	down    bool
	scope   string // project or element
	element string // the element chosen for the job; empty when Job placed it
}

// newJob is a job on an element of its own, addressing project notes.
func newJob(t *testing.T, project Project) *job {
	t.Helper()
	return startJob(t, project, project.Job(t), "project", "")
}

// jobOn is a job on ELEMENT addressing the notes of SCOPE. It skips the test
// when PROJECT cannot place jobs on an element.
func jobOn(t *testing.T, project Project, element, scope string) *job {
	t.Helper()
	p, ok := project.(ElementProject)
	if !ok {
		t.Skip("this memory store cannot place jobs on a chosen element")
	}
	return startJob(t, project, p.JobOn(t, element), scope, element)
}

// batchJob is a job on ELEMENT reading the notes of every element of
// ELEMENT_TYPE. It skips the test when PROJECT cannot grant that.
func batchJob(t *testing.T, project Project, element, elementType string) *job {
	t.Helper()
	p, ok := project.(BatchProject)
	if !ok {
		t.Skip("this memory store cannot grant reading every element of a type")
	}
	return startJob(t, project, p.JobReading(t, element, elementType), "element", element)
}

func startJob(t *testing.T, project Project, env []string, scope, element string) *job {
	t.Helper()
	if _, err := exec.LookPath("jq"); err != nil {
		t.Fatal("memory.sh needs jq on PATH")
	}
	work := t.TempDir()
	env = append(env,
		"MEMORY_SEEN_DIR="+filepath.Join(work, "seen"),
		"TMPDIR="+t.TempDir(),
	)
	return &job{t: t, project: project, env: env, work: work, scope: scope, element: element}
}

// otherJob is another job on the same memories, with its own record of
// revisions: on the same element when the job's element was chosen.
func (j *job) otherJob() *job {
	if j.element != "" {
		return jobOn(j.t, j.project, j.element, j.scope)
	}
	return newJob(j.t, j.project)
}

// in is the same job addressing the notes of SCOPE, with the same record of
// revisions.
func (j *job) in(scope string) *job {
	c := *j
	c.scope = scope
	return &c
}

// name is how the job names the note KEY on memory.sh's command line: a bare
// key for an element note, project/KEY for a project note.
func (j *job) name(key string) string {
	if j.scope == "project" {
		return "project/" + key
	}
	return key
}

// label is how memory.sh reports the note KEY: SCOPE/KEY.
func (j *job) label(key string) string { return j.scope + "/" + key }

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

// write runs memory.sh write KEY with CONTENT, with --project for a project
// note.
func (j *job) write(key, content string) result {
	j.t.Helper()
	if j.scope == "project" {
		return j.run("write", "--project", key, "Title of "+key, j.file(content))
	}
	return j.run("write", key, "Title of "+key, j.file(content))
}

// stored returns the note KEY of the job's scope as ordos holds it.
func (j *job) stored(key string) (Memory, bool) {
	if j.scope == "project" {
		return j.project.Stored(j.t, key)
	}
	return j.project.(ElementProject).StoredOn(j.t, j.element, key)
}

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

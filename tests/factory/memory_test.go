//go:build integration

// Package factory tests the shell scripts of the factory example in
// examples/factory.
package factory_test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// memoryScript is the factory's memory.sh, relative to this package.
var memoryScript = filepath.Join("..", "..", "examples", "factory", "definitions", "assets", "scripts", "memory.sh")

// The test binary is also the fake ordosw: memory.sh finds it on PATH through
// a symlink named ordosw.
func TestMain(m *testing.M) {
	if filepath.Base(os.Args[0]) == "ordosw" {
		os.Exit(fakeOrdosw(os.Args[1:]))
	}
	os.Exit(m.Run())
}

// storedMemory is one project memory of the fake ordosw.
type storedMemory struct {
	ID       string `json:"id"`
	Revision int    `json:"revision"`
	Title    string `json:"title"`
	Content  string `json:"content"`
	Deleted  bool   `json:"deleted"`
}

func (m storedMemory) etag() string { return fmt.Sprintf(`"%s:%d"`, m.ID, m.Revision) }

// fakeOrdosw answers the memory commands memory.sh uses, with the server's
// revision rules and ordosw's error format. FAKE_ORDOSW_STORE holds one JSON
// file per key; FAKE_ORDOSW_DOWN makes every call fail as when ordos cannot be
// reached. Each call is appended to FAKE_ORDOSW_STORE/calls.log.
func fakeOrdosw(args []string) int {
	store := os.Getenv("FAKE_ORDOSW_STORE")
	logCall(store, args)
	if os.Getenv("FAKE_ORDOSW_DOWN") != "" {
		fmt.Fprintln(os.Stderr, "memory: calling project API: dial tcp: connection refused")
		return 1
	}
	if len(args) < 2 || args[0] != "memory" {
		fmt.Fprintf(os.Stderr, "fake ordosw: unsupported call %q\n", args)
		return 2
	}
	verb, flags := args[1], parseFlags(args[2:])
	if flags["scope"] != "project" {
		fmt.Fprintln(os.Stderr, "fake ordosw: --scope project expected")
		return 2
	}
	key := flags["key"]
	memory, exists := loadMemory(store, key)
	refuse := func(status int, code, message string) int {
		fmt.Fprintf(os.Stderr, "memory: project HTTP %d %s: %s: permanent rejection\n", status, code, message)
		return 1
	}
	switch verb {
	case "list":
		items := []map[string]string{}
		for _, name := range memoryKeys(store) {
			if m, _ := loadMemory(store, name); !m.Deleted {
				items = append(items, map[string]string{"key": name, "title": m.Title})
			}
		}
		return printJSON(map[string]any{"items": items})
	case "get":
		// Deleted memories are not readable by jobs.
		if !exists || memory.Deleted {
			if _, ok := flags["ignore-missing"]; ok {
				fmt.Fprintf(os.Stderr, "memory: project/%s: memory not found, skipped\n", key)
				return 0
			}
			return refuse(404, "MEMORY_NOT_FOUND", "memory not found")
		}
		return printJSON(map[string]any{
			"key": key, "title": memory.Title, "etag": memory.etag(),
			"content": map[string]string{"content": memory.Content},
		})
	case "put":
		data, err := os.ReadFile(flags["file"])
		if err != nil {
			fmt.Fprintln(os.Stderr, "memory:", err)
			return 1
		}
		_, create := flags["create"]
		switch {
		case !exists && !create:
			return refuse(404, "NOT_FOUND", "memory not found")
		case !exists:
			memory = storedMemory{ID: "mem-" + key, Revision: 1}
		case create || flags["etag"] == "":
			return refuse(428, "PRECONDITION_REQUIRED", "If-Match is required")
		case flags["etag"] != memory.etag():
			return refuse(412, "REVISION_CONFLICT", "the memory revision has changed")
		default:
			memory.Revision++
		}
		memory.Title, memory.Content, memory.Deleted = flags["title"], string(data), false
		saveMemory(store, key, memory)
		return printJSON(map[string]any{"key": key, "revision": memory.Revision, "etag": memory.etag()})
	case "delete":
		switch {
		case !exists:
			return refuse(404, "MEMORY_NOT_FOUND", "memory not found")
		case flags["etag"] != memory.etag():
			return refuse(412, "REVISION_CONFLICT", "the memory revision has changed")
		}
		memory.Revision++
		memory.Deleted = true
		saveMemory(store, key, memory)
		return printJSON(map[string]any{"key": key, "revision": memory.Revision, "etag": memory.etag()})
	}
	fmt.Fprintf(os.Stderr, "fake ordosw: unsupported verb %q\n", verb)
	return 2
}

// parseFlags reads --name value pairs; the boolean flags have no value.
func parseFlags(args []string) map[string]string {
	flags := map[string]string{}
	for i := 0; i < len(args); i++ {
		name := strings.TrimPrefix(args[i], "--")
		if name == "create" || name == "ignore-missing" || i+1 == len(args) {
			flags[name] = ""
			continue
		}
		flags[name] = args[i+1]
		i++
	}
	return flags
}

func logCall(store string, args []string) {
	f, err := os.OpenFile(filepath.Join(store, "calls.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintln(f, strings.Join(args, " "))
}

func memoryKeys(store string) []string {
	matches, _ := filepath.Glob(filepath.Join(store, "*.json"))
	keys := make([]string, 0, len(matches))
	for _, match := range matches {
		keys = append(keys, strings.TrimSuffix(filepath.Base(match), ".json"))
	}
	slices.Sort(keys)
	return keys
}

func loadMemory(store, key string) (storedMemory, bool) {
	var m storedMemory
	data, err := os.ReadFile(filepath.Join(store, key+".json"))
	if err != nil {
		return m, false
	}
	if err := json.Unmarshal(data, &m); err != nil {
		panic(err)
	}
	return m, true
}

func saveMemory(store, key string, m storedMemory) {
	data, err := json.Marshal(m)
	if err != nil {
		panic(err)
	}
	if err := os.WriteFile(filepath.Join(store, key+".json"), data, 0o600); err != nil {
		panic(err)
	}
}

func printJSON(value any) int {
	if err := json.NewEncoder(os.Stdout).Encode(value); err != nil {
		return 1
	}
	return 0
}

// job is one factory job: its own record of the revisions it has read, and a
// project memory store that other jobs may change.
type job struct {
	t     *testing.T
	env   []string
	store string
	work  string
	down  bool
}

func newJob(t *testing.T) *job {
	t.Helper()
	return newJobOn(t, t.TempDir())
}

// newJobOn starts a job on the project memories held in STORE.
func newJobOn(t *testing.T, store string) *job {
	t.Helper()
	if _, err := exec.LookPath("jq"); err != nil {
		t.Fatal("memory.sh needs jq on PATH")
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin, work := t.TempDir(), t.TempDir()
	if err := os.Symlink(executable, filepath.Join(bin, "ordosw")); err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(),
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"FAKE_ORDOSW_STORE="+store,
		"MEMORY_SEEN_DIR="+filepath.Join(work, "seen"),
		"TMPDIR="+t.TempDir(),
	)
	return &job{t: t, env: env, store: store, work: work}
}

// otherJob is another job on the same project memories, with its own record
// of revisions.
func (j *job) otherJob() *job { return newJobOn(j.t, j.store) }

type result struct {
	code           int
	stdout, stderr string
}

// run executes memory.sh with ARGS and returns its status and output.
func (j *job) run(args ...string) result {
	j.t.Helper()
	cmd := exec.Command("sh", append([]string{memoryScript}, args...)...)
	cmd.Env = j.env
	if j.down {
		cmd.Env = append(slices.Clone(cmd.Env), "FAKE_ORDOSW_DOWN=1")
	}
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	code := 0
	if exit, ok := err.(*exec.ExitError); ok {
		code = exit.ExitCode()
	} else if err != nil {
		j.t.Fatal(err)
	}
	return result{code: code, stdout: stdout.String(), stderr: stderr.String()}
}

// file writes CONTENT to a file of the job and returns its path.
func (j *job) file(content string) string {
	j.t.Helper()
	f, err := os.CreateTemp(j.work, "note-*.md")
	if err != nil {
		j.t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(content); err != nil {
		j.t.Fatal(err)
	}
	return f.Name()
}

// write runs memory.sh write KEY with CONTENT.
func (j *job) write(key, content string) result {
	j.t.Helper()
	return j.run("write", key, "Title of "+key, j.file(content))
}

func (j *job) stored(key string) (storedMemory, bool) { return loadMemory(j.store, key) }

func (j *job) calls() []string {
	data, _ := os.ReadFile(filepath.Join(j.store, "calls.log"))
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

func (j *job) mutations() int {
	n := 0
	for _, call := range j.calls() {
		if strings.HasPrefix(call, "memory put ") || strings.HasPrefix(call, "memory delete ") {
			n++
		}
	}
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

func TestMemoryWriteNewKeyWithoutRead(t *testing.T) {
	t.Parallel()
	j := newJob(t)
	expect(t, j.write("pitfalls", "first"), 0, "")
	expectContent(t, j, "pitfalls", "first")
	// The job remembers the revision it created and can replace it.
	expect(t, j.write("pitfalls", "second"), 0, "")
	expectContent(t, j, "pitfalls", "second")
}

func TestMemoryWriteRefusesExistingKeyNeverRead(t *testing.T) {
	t.Parallel()
	j := newJob(t)
	expect(t, j.otherJob().write("pitfalls", "theirs"), 0, "")

	r := j.write("pitfalls", "mine")
	expect(t, r, 3, "memory pitfalls already exists: run 'memory.sh read pitfalls'")
	expectContent(t, j, "pitfalls", "theirs")
	if n := j.mutations(); n != 1 {
		t.Fatalf("%d mutations, want only the other job's", n)
	}
}

func TestMemoryReadThenWriteReplaces(t *testing.T) {
	t.Parallel()
	j := newJob(t)
	expect(t, j.otherJob().write("pitfalls", "theirs"), 0, "")

	r := j.run("read", "pitfalls")
	expect(t, r, 0, "")
	if r.stdout != "theirs\n" {
		t.Fatalf("read printed %q", r.stdout)
	}
	expect(t, j.write("pitfalls", "theirs and mine"), 0, "")
	expectContent(t, j, "pitfalls", "theirs and mine")
}

func TestMemoryWriteRefusesChangeSinceRead(t *testing.T) {
	t.Parallel()
	j := newJob(t)
	other := j.otherJob()
	expect(t, other.write("pitfalls", "v1"), 0, "")
	expect(t, j.run("read", "pitfalls"), 0, "")
	expect(t, other.write("pitfalls", "v2 by the other job"), 0, "")

	r := j.write("pitfalls", "v1 and mine")
	expect(t, r, 3, "memory pitfalls changed since you read it")
	if !strings.Contains(r.stderr, "REVISION_CONFLICT") {
		t.Fatalf("stderr does not show ordos' refusal: %q", r.stderr)
	}
	expectContent(t, j, "pitfalls", "v2 by the other job")

	// Reading again gives the job the current revision.
	expect(t, j.run("read", "pitfalls"), 0, "")
	expect(t, j.write("pitfalls", "v2 and mine"), 0, "")
	expectContent(t, j, "pitfalls", "v2 and mine")
}

func TestMemoryWriteRefusesKeyCreatedSinceRead(t *testing.T) {
	t.Parallel()
	j := newJob(t)
	r := j.run("read", "pitfalls")
	expect(t, r, 0, "")
	if r.stdout != "" {
		t.Fatalf("read of an absent memory printed %q", r.stdout)
	}
	expect(t, j.otherJob().write("pitfalls", "theirs"), 0, "")

	expect(t, j.write("pitfalls", "mine"), 3, "memory pitfalls was created since you read it")
	expectContent(t, j, "pitfalls", "theirs")
}

func TestMemoryWriteRefusesDeletedKey(t *testing.T) {
	t.Parallel()
	j := newJob(t)
	other := j.otherJob()
	expect(t, other.write("pitfalls", "old"), 0, "")
	expect(t, other.run("forget", "pitfalls"), 0, "")

	expect(t, j.write("pitfalls", "new"), 3, "memory pitfalls was deleted earlier and cannot be recreated under this key")
	if m, _ := j.stored("pitfalls"); !m.Deleted {
		t.Fatalf("deleted memory was recreated: %+v", m)
	}
}

func TestMemoryForget(t *testing.T) {
	t.Parallel()
	j := newJob(t)
	expect(t, j.otherJob().write("pitfalls", "theirs"), 0, "")

	expect(t, j.run("forget", "pitfalls"), 3, "read memory pitfalls before forgetting it")
	expectContent(t, j, "pitfalls", "theirs")

	expect(t, j.run("read", "pitfalls"), 0, "")
	r := j.run("forget", "pitfalls")
	expect(t, r, 0, "")
	if r.stdout != "memory pitfalls forgotten\n" {
		t.Fatalf("forget printed %q", r.stdout)
	}
	if m, _ := j.stored("pitfalls"); !m.Deleted {
		t.Fatalf("memory not deleted: %+v", m)
	}
}

func TestMemoryForgetAbsentKey(t *testing.T) {
	t.Parallel()
	j := newJob(t)
	expect(t, j.run("read", "pitfalls"), 0, "")
	r := j.run("forget", "pitfalls")
	expect(t, r, 0, "")
	if r.stdout != "memory pitfalls does not exist\n" || j.mutations() != 0 {
		t.Fatalf("forget printed %q after %d mutations", r.stdout, j.mutations())
	}
}

func TestMemoryForgetRefusesChangeSinceRead(t *testing.T) {
	t.Parallel()
	j := newJob(t)
	other := j.otherJob()
	expect(t, other.write("pitfalls", "v1"), 0, "")
	expect(t, j.run("read", "pitfalls"), 0, "")
	expect(t, other.write("pitfalls", "v2"), 0, "")

	expect(t, j.run("forget", "pitfalls"), 3, "memory pitfalls changed since you read it")
	expectContent(t, j, "pitfalls", "v2")
}

func TestMemoryDumpRemembersRevisions(t *testing.T) {
	t.Parallel()
	j := newJob(t)
	other := j.otherJob()
	expect(t, other.write("pitfalls", "careful"), 0, "")
	expect(t, other.write("proofs", "screenshots"), 0, "")

	dir := filepath.Join(j.work, "dump")
	expect(t, j.run("dump", dir), 0, "")
	data, err := os.ReadFile(filepath.Join(dir, "pitfalls.md"))
	if err != nil || string(data) != "# Title of pitfalls\n\ncareful\n" {
		t.Fatalf("pitfalls.md = %q, %v", data, err)
	}
	// Dumped memories may be rewritten and forgotten without another read.
	expect(t, j.write("pitfalls", "more careful"), 0, "")
	expectContent(t, j, "pitfalls", "more careful")
	expect(t, j.run("forget", "proofs"), 0, "")
}

func TestMemoryList(t *testing.T) {
	t.Parallel()
	j := newJob(t)
	expect(t, j.write("pitfalls", "careful"), 0, "")
	expect(t, j.write("proofs", "screenshots"), 0, "")
	r := j.run("list")
	expect(t, r, 0, "")
	if r.stdout != "pitfalls: Title of pitfalls\nproofs: Title of proofs\n" {
		t.Fatalf("list printed %q", r.stdout)
	}
}

// When ordos cannot be reached, every command fails instead of looking like
// an empty memory.
func TestMemoryReportsUnreachableOrdos(t *testing.T) {
	t.Parallel()
	j := newJob(t)
	expect(t, j.write("pitfalls", "careful"), 0, "")
	j.down = true
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"list"}, "memory.sh: cannot list the memories"},
		{[]string{"read", "pitfalls"}, "memory.sh: cannot read memory pitfalls"},
		{[]string{"dump", filepath.Join(j.work, "dump")}, "memory.sh: cannot list the memories"},
		{[]string{"write", "notes", "Notes", j.file("x")}, "memory.sh: cannot read memory notes"},
	} {
		r := j.run(c.args...)
		expect(t, r, 1, c.want)
		if !strings.Contains(r.stderr, "connection refused") {
			t.Fatalf("%v hides ordos' error: %q", c.args, r.stderr)
		}
		if r.stdout != "" {
			t.Fatalf("%v printed %q", c.args, r.stdout)
		}
	}
}

// A refusal other than a revision conflict is a failure, not a refusal to merge.
func TestMemoryReportsOtherWriteFailures(t *testing.T) {
	t.Parallel()
	j := newJob(t)
	expect(t, j.run("read", "pitfalls"), 0, "")
	j.down = true
	expect(t, j.write("pitfalls", "careful"), 1, "memory.sh: cannot change memory pitfalls")
	if _, ok := j.stored("pitfalls"); ok {
		t.Fatal("memory written while ordos was unreachable")
	}
}

func TestMemoryRejectsInvalidArguments(t *testing.T) {
	t.Parallel()
	j := newJob(t)
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"read", "Pitfalls"}, "invalid key 'Pitfalls'"},
		{[]string{"read", "../escape"}, "invalid key '../escape'"},
		{[]string{"read", "--key"}, "invalid key '--key'"},
		{[]string{"read"}, "usage: memory.sh read KEY"},
		{[]string{"write", "pitfalls", "Title"}, "usage: memory.sh write KEY TITLE FILE"},
		{[]string{"write", "pitfalls", "Title", filepath.Join(j.work, "missing.md")}, "no such file"},
		{[]string{"forget", "a/b"}, "invalid key 'a/b'"},
		{[]string{"dump"}, "usage: memory.sh dump DIR"},
	} {
		expect(t, j.run(c.args...), 1, c.want)
	}
	if calls := j.calls(); len(calls) != 1 || calls[0] != "" {
		t.Fatalf("invalid arguments reached ordos: %q", calls)
	}
}

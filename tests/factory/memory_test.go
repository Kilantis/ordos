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
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"code.kilantis.com/ordos/tests/factory/memorysuite"
)

// The test binary is also the fake ordosw: memory.sh finds it on PATH through
// a symlink named ordosw.
func TestMain(m *testing.M) {
	if filepath.Base(os.Args[0]) == "ordosw" {
		os.Exit(fakeOrdosw(os.Args[1:]))
	}
	os.Exit(m.Run())
}

// listPage is how many memories a page of the fake ordosw's list holds, as
// the server's default.
const listPage = 50

// storedMemory is one memory of the fake ordosw.
type storedMemory struct {
	ID       string `json:"id"`
	Revision int    `json:"revision"`
	Title    string `json:"title"`
	Content  string `json:"content"`
	Deleted  bool   `json:"deleted"`
	// UpdatedAt is the RFC3339 time of the latest change, as the server reports it.
	UpdatedAt string `json:"updatedAt"`
}

func (m storedMemory) etag() string { return fmt.Sprintf(`"%s:%d"`, m.ID, m.Revision) }

// fakeOrdosw answers the memory commands memory.sh uses, with the server's
// revision rules and ordosw's error format. FAKE_ORDOSW_STORE holds one JSON
// file per key: project memories in project/, element memories in
// element/TYPE/ID/ for the job's element FAKE_ORDOSW_ELEMENT, as the server
// binds the element scope to the job's run element. A job reads the memories
// of another element named with --element-type and --element-id, and lists
// the elements of a type, when FAKE_ORDOSW_MEMORY_ELEMENTS names that type, as
// access.read.memoryElements does. FAKE_ORDOSW_DOWN makes
// every call fail as when ordos cannot be reached; FAKE_ORDOSW_TORN_READS=N
// refuses the first N reads as when the memory is replaced while it is read.
// Each call is appended to FAKE_ORDOSW_STORE/calls.log.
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
	refuse := func(status int, code, message string) int {
		fmt.Fprintf(os.Stderr, "memory: project HTTP %d %s: %s: request permanently rejected\n", status, code, message)
		return 1
	}
	granted := slices.Contains(strings.Split(os.Getenv("FAKE_ORDOSW_MEMORY_ELEMENTS"), ","), flags["type"])
	if verb == "elements" {
		if !granted {
			return refuse(403, "FORBIDDEN", "access denied")
		}
		return printJSON(map[string]any{"items": elementActivity(store, flags["type"], flags["updated-after"]), "next": ""})
	}
	scope := flags["scope"]
	if scope != "project" && scope != "element" {
		fmt.Fprintln(os.Stderr, "fake ordosw: --scope project or --scope element expected")
		return 2
	}
	element := os.Getenv("FAKE_ORDOSW_ELEMENT")
	if other, id := flags["element-type"], flags["element-id"]; other != "" {
		if scope != "element" || id == "" {
			fmt.Fprintln(os.Stderr, "fake ordosw: --element-type and --element-id go together, with --scope element")
			return 2
		}
		// The grant reads another element's memories and writes none.
		granted = slices.Contains(strings.Split(os.Getenv("FAKE_ORDOSW_MEMORY_ELEMENTS"), ","), other)
		if !granted || verb == "put" || verb == "delete" {
			return refuse(403, "FORBIDDEN", "access denied")
		}
		element = other + "/" + id
	}
	dir := scopeDir(store, scope, element)
	key := flags["key"]
	memory, exists := loadMemory(dir, key)
	now := time.Now().UTC().Format(time.RFC3339Nano)
	switch verb {
	case "list":
		// Like the server, a list returns pages of 50 memories and the
		// cursor of the next page, here the position of its first memory.
		items := []map[string]string{}
		for _, name := range memoryKeys(dir) {
			if m, _ := loadMemory(dir, name); !m.Deleted {
				items = append(items, map[string]string{"key": name, "title": m.Title, "updatedAt": m.UpdatedAt})
			}
		}
		start, _ := strconv.Atoi(flags["cursor"])
		end, next := min(start+listPage, len(items)), ""
		if end < len(items) {
			next = strconv.Itoa(end)
		}
		return printJSON(map[string]any{"items": items[start:end], "next": next})
	case "get":
		if tornRead(store) {
			return refuse(409, "REVISION_CONFLICT", "the memory revision has changed")
		}
		// Deleted memories are not readable by jobs.
		if !exists || memory.Deleted {
			if _, ok := flags["ignore-missing"]; ok {
				fmt.Fprintf(os.Stderr, "memory: %s/%s: memory not found, skipped\n", scope, key)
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
		memory.Title, memory.Content, memory.Deleted, memory.UpdatedAt = flags["title"], string(data), false, now
		saveMemory(dir, key, memory)
		return printJSON(map[string]any{"key": key, "revision": memory.Revision, "etag": memory.etag()})
	case "delete":
		switch {
		case !exists:
			return refuse(404, "MEMORY_NOT_FOUND", "memory not found")
		case flags["etag"] != memory.etag():
			return refuse(412, "REVISION_CONFLICT", "the memory revision has changed")
		}
		memory.Revision++
		memory.Deleted, memory.UpdatedAt = true, now
		saveMemory(dir, key, memory)
		return printJSON(map[string]any{"key": key, "revision": memory.Revision, "etag": memory.etag()})
	}
	fmt.Fprintf(os.Stderr, "fake ordosw: unsupported verb %q\n", verb)
	return 2
}

// elementActivity lists the elements of TYPE holding active memories, as the
// server's memories:elements route does: the least recently changed first,
// changed after AFTER when it is set.
func elementActivity(store, elementType, after string) []map[string]any {
	var since time.Time
	if after != "" {
		var err error
		if since, err = time.Parse(time.RFC3339Nano, after); err != nil {
			panic(err)
		}
	}
	type activity struct {
		id      string
		latest  time.Time
		updated string
		count   int
	}
	var found []activity
	ids, _ := filepath.Glob(filepath.Join(store, "element", elementType, "*"))
	for _, path := range ids {
		a := activity{id: filepath.Base(path)}
		for _, key := range memoryKeys(path) {
			m, _ := loadMemory(path, key)
			if m.Deleted {
				continue
			}
			a.count++
			if at, err := time.Parse(time.RFC3339Nano, m.UpdatedAt); err == nil && at.After(a.latest) {
				a.latest, a.updated = at, m.UpdatedAt
			}
		}
		if a.count > 0 && a.latest.After(since) {
			found = append(found, a)
		}
	}
	slices.SortFunc(found, func(a, b activity) int {
		if c := a.latest.Compare(b.latest); c != 0 {
			return c
		}
		return strings.Compare(a.id, b.id)
	})
	items := []map[string]any{}
	for _, a := range found {
		items = append(items, map[string]any{
			"scope":    map[string]string{"kind": "element", "type": elementType, "id": a.id},
			"memories": a.count, "updatedAt": a.updated,
		})
	}
	return items
}

// tornRead reports whether this read is one of the first
// FAKE_ORDOSW_TORN_READS, counted in FAKE_ORDOSW_STORE/torn-reads.
func tornRead(store string) bool {
	limit, _ := strconv.Atoi(os.Getenv("FAKE_ORDOSW_TORN_READS"))
	counter := filepath.Join(store, "torn-reads")
	data, _ := os.ReadFile(counter)
	count, _ := strconv.Atoi(string(data))
	if count >= limit {
		return false
	}
	if err := os.WriteFile(counter, []byte(strconv.Itoa(count+1)), 0o600); err != nil {
		panic(err)
	}
	return true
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

// scopeDir is the directory of the memories of SCOPE: project/, or the
// directory of ELEMENT under element/.
func scopeDir(store, scope, element string) string {
	if scope == "project" {
		return filepath.Join(store, "project")
	}
	if element == "" {
		panic("fake ordosw: element scope without FAKE_ORDOSW_ELEMENT")
	}
	return filepath.Join(store, "element", filepath.FromSlash(element))
}

func memoryKeys(dir string) []string {
	matches, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	keys := make([]string, 0, len(matches))
	for _, match := range matches {
		keys = append(keys, strings.TrimSuffix(filepath.Base(match), ".json"))
	}
	slices.Sort(keys)
	return keys
}

func loadMemory(dir, key string) (storedMemory, bool) {
	var m storedMemory
	data, err := os.ReadFile(filepath.Join(dir, key+".json"))
	if err != nil {
		return m, false
	}
	if err := json.Unmarshal(data, &m); err != nil {
		panic(err)
	}
	return m, true
}

func saveMemory(dir, key string, m storedMemory) {
	data, err := json.Marshal(m)
	if err != nil {
		panic(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		panic(err)
	}
	if err := os.WriteFile(filepath.Join(dir, key+".json"), data, 0o600); err != nil {
		panic(err)
	}
}

func printJSON(value any) int {
	if err := json.NewEncoder(os.Stdout).Encode(value); err != nil {
		return 1
	}
	return 0
}

// TestMemoryScript plays memory.sh's scenarios against the fake ordosw. The
// same scenarios run against the server in cmd/ordosd.
func TestMemoryScript(t *testing.T) {
	memorysuite.Scenarios(t, openFake)
}

// A read refused because the memory was replaced meanwhile is read again, a
// bounded number of times.
func TestMemoryReadAgainAfterTornRead(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		torn, code, gets int
		stdout, stderr   string
	}{
		{torn: 2, code: 0, gets: 3, stdout: "careful\n"},
		{torn: 5, code: 1, gets: 5, stderr: "REVISION_CONFLICT: the memory revision has changed"},
	} {
		p := openFake(t).(*fakeProject)
		saveMemory(scopeDir(p.store, "project", ""), "pitfalls", storedMemory{ID: "mem-pitfalls", Revision: 1, Title: "Pitfalls", Content: "careful"})
		cmd := exec.Command("sh", filepath.Join("..", "..", "examples", "factory", "definitions", "assets", "scripts", "memory.sh"), "read", "--project", "pitfalls")
		cmd.Env = append(p.Job(t), "MEMORY_SEEN_DIR="+t.TempDir(), "TMPDIR="+t.TempDir(), "FAKE_ORDOSW_TORN_READS="+strconv.Itoa(c.torn))
		var stdout, stderr strings.Builder
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		code := 0
		if exit, ok := err.(*exec.ExitError); ok {
			code = exit.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		gets := strings.Count(readCalls(p.store), "memory get ")
		if code != c.code || gets != c.gets || stdout.String() != c.stdout || !strings.Contains(stderr.String(), c.stderr) {
			t.Fatalf("%d torn reads: status %d after %d reads, stdout %q, stderr %q; want status %d after %d reads, stdout %q, stderr with %q",
				c.torn, code, gets, stdout.String(), stderr.String(), c.code, c.gets, c.stdout, c.stderr)
		}
	}
}

// A creation refused because another job created the key meanwhile says so,
// even when the note is replaced while memory.sh looks at it.
func TestMemoryCreatedSinceReadDuringTornRead(t *testing.T) {
	t.Parallel()
	p := openFake(t).(*fakeProject)
	script := filepath.Join("..", "..", "examples", "factory", "definitions", "assets", "scripts", "memory.sh")
	seen := t.TempDir()
	run := func(env []string, args ...string) (int, string) {
		cmd := exec.Command("sh", append([]string{script}, args...)...)
		cmd.Env = append(append(p.Job(t), "MEMORY_SEEN_DIR="+seen, "TMPDIR="+t.TempDir()), env...)
		var stderr strings.Builder
		cmd.Stderr = &stderr
		err := cmd.Run()
		if exit, ok := err.(*exec.ExitError); ok {
			return exit.ExitCode(), stderr.String()
		} else if err != nil {
			t.Fatal(err)
		}
		return 0, stderr.String()
	}
	if code, stderr := run(nil, "read", "--project", "pitfalls"); code != 0 {
		t.Fatalf("read: status %d, %s", code, stderr)
	}
	saveMemory(scopeDir(p.store, "project", ""), "pitfalls", storedMemory{ID: "mem-pitfalls", Revision: 1, Title: "Pitfalls", Content: "careful"})
	file := filepath.Join(t.TempDir(), "note.md")
	if err := os.WriteFile(file, []byte("mine\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, stderr := run([]string{"FAKE_ORDOSW_TORN_READS=2"}, "write", "--project", "pitfalls", "Pitfalls", file)
	if want := "memory project/pitfalls was created since you read it"; code != 3 || !strings.Contains(stderr, want) {
		t.Fatalf("write: status %d, stderr %q; want status 3 and %q", code, stderr, want)
	}
}

func readCalls(store string) string {
	data, _ := os.ReadFile(filepath.Join(store, "calls.log"))
	return string(data)
}

// fakeProject is the memory store of the fake ordosw: one directory that
// every job of the project shares.
type fakeProject struct {
	store string
	jobs  atomic.Int64
}

func openFake(t *testing.T) memorysuite.Project { return &fakeProject{store: t.TempDir()} }

// Job places each job on an element of its own, as each job of the server's
// suite is the attempt of its own run.
func (p *fakeProject) Job(t *testing.T) []string {
	t.Helper()
	return p.JobOn(t, fmt.Sprintf("intent/job-%d", p.jobs.Add(1)))
}

func (p *fakeProject) JobOn(t *testing.T, element string) []string {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if err := os.Symlink(executable, filepath.Join(bin, "ordosw")); err != nil {
		t.Fatal(err)
	}
	return append(os.Environ(),
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"FAKE_ORDOSW_STORE="+p.store,
		"FAKE_ORDOSW_ELEMENT="+element,
	)
}

// JobReading places a job on ELEMENT that reads the memories of every element
// of ELEMENT_TYPE.
func (p *fakeProject) JobReading(t *testing.T, element, elementType string) []string {
	t.Helper()
	return append(p.JobOn(t, element), "FAKE_ORDOSW_MEMORY_ELEMENTS="+elementType)
}

func (p *fakeProject) Unreachable(env []string) []string { return append(env, "FAKE_ORDOSW_DOWN=1") }

func (p *fakeProject) Stored(_ *testing.T, key string) (memorysuite.Memory, bool) {
	return stored(scopeDir(p.store, "project", ""), key)
}

func (p *fakeProject) StoredOn(_ *testing.T, element, key string) (memorysuite.Memory, bool) {
	return stored(scopeDir(p.store, "element", element), key)
}

func stored(dir, key string) (memorysuite.Memory, bool) {
	m, ok := loadMemory(dir, key)
	return memorysuite.Memory{Content: m.Content, Revision: int64(m.Revision), Deleted: m.Deleted}, ok
}

func (p *fakeProject) Requests() (all, mutations int) {
	for call := range strings.Lines(readCalls(p.store)) {
		all++
		if strings.HasPrefix(call, "memory put ") || strings.HasPrefix(call, "memory delete ") {
			mutations++
		}
	}
	return all, mutations
}

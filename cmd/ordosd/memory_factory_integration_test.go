//go:build integration

package main

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/memories"
	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/settings"
	"code.kilantis.com/ordos/internal/workflow"
	"code.kilantis.com/ordos/tests/factory/memorysuite"
)

// The factory's memory.sh, with the real ordosw, against the server: the
// scenarios the fake ordosw of tests/factory plays, then agents writing the
// same memory at once.
func TestFactoryMemoryScript(t *testing.T) {
	memorysuite.Scenarios(t, memoryProjects(t))
}

func TestFactoryMemoryAgents(t *testing.T) {
	memorysuite.Agents(t, memoryProjects(t))
}

// memoryProjects builds ordosw once and opens a new server for each project.
func memoryProjects(t *testing.T) memorysuite.Open {
	t.Helper()
	bin := t.TempDir()
	build := exec.Command("go", "build", "-o", filepath.Join(bin, "ordosw"), "code.kilantis.com/ordos/cmd/ordosw")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build ordosw: %v\n%s", err, output)
	}
	return func(t *testing.T) memorysuite.Project { return openMemoryProject(t, bin) }
}

// memoryProject is a server whose jobs may read and write the project
// memories and those of their element. Each job is the running attempt of its own run.
type memoryProject struct {
	s         *server
	job       definitions.Job
	bin, url  string
	jobs      atomic.Int64
	requests  atomic.Int64
	mutations atomic.Int64
}

// openingServers serializes open: building the API registers its schemas in
// shared state that concurrent builds race on.
var openingServers sync.Mutex

func openMemoryProject(t *testing.T, bin string) *memoryProject {
	t.Helper()
	dir := t.TempDir()
	config := fmt.Sprintf(`listen: 127.0.0.1:0
api-url: http://127.0.0.1:8080
https: false
project-id: ordos
database:
  sqlite:
    path: %[1]s/data/ordos.db
store:
  disk:
    path: %[1]s/data/store
driver:
  docker:
data-directory: %[1]s/data
secrets-file: %[1]s/secrets.yaml
`, dir)
	for name, content := range map[string]string{"config.yaml": config, "secrets.yaml": validSecrets} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	read, err := settings.ReadFile(filepath.Join(dir, "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := prepareFiles(read); err != nil {
		t.Fatal(err)
	}
	openingServers.Lock()
	s, err := open(t.Context(), dir, read, slog.New(slog.DiscardHandler))
	openingServers.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.close)
	scopes := []objects.Scope{objects.Project, objects.Element}
	grants := objects.Access{Read: objects.ReadAccess{Memory: scopes}, Write: objects.WriteAccess{Memory: scopes}}
	job := definitions.Job{Image: "alpine", Commands: []definitions.Command{{Run: new("true")}}, Access: grants}
	spec := workflow.Spec[definitions.Job]{Steps: []workflow.Step[definitions.Job]{{Name: "work", Jobs: []workflow.Job[definitions.Job]{{Name: "code", Spec: job}}}}}
	if err := s.engine.AddWorkflow(t.Context(), "factory", spec); err != nil {
		t.Fatal(err)
	}
	p := &memoryProject{s: s, job: job, bin: bin}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/memories") {
			p.requests.Add(1)
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				p.mutations.Add(1)
			}
		}
		s.api.ServeHTTP(w, r)
	}))
	t.Cleanup(api.Close)
	p.url = api.URL
	return p
}

func (p *memoryProject) Job(t *testing.T) []string {
	t.Helper()
	return p.jobOn(t, workflow.Element{Type: "intent", ID: fmt.Sprintf("own-%d", p.jobs.Add(1))}, p.job)
}

// JobOn starts a job on ELEMENT, such as "intent/rooms-12".
func (p *memoryProject) JobOn(t *testing.T, element string) []string {
	t.Helper()
	kind, id, ok := strings.Cut(element, "/")
	if !ok {
		t.Fatalf("element %q is not TYPE/ID", element)
	}
	return p.jobOn(t, workflow.Element{Type: kind, ID: id}, p.job)
}

// JobReading starts a job on ELEMENT that also reads the memories of every
// element of ELEMENT_TYPE.
func (p *memoryProject) JobReading(t *testing.T, element, elementType string) []string {
	t.Helper()
	kind, id, ok := strings.Cut(element, "/")
	if !ok {
		t.Fatalf("element %q is not TYPE/ID", element)
	}
	job := p.job
	job.Access.Read.Memory = []objects.Scope{objects.Project}
	job.Access.Write.Memory = []objects.Scope{objects.Project}
	job.Access.Read.MemoryElements = []string{elementType}
	return p.jobOn(t, workflow.Element{Type: kind, ID: id}, job)
}

func (p *memoryProject) jobOn(t *testing.T, element workflow.Element, job definitions.Job) []string {
	t.Helper()
	name := fmt.Sprintf("agent-%d", p.jobs.Add(1))
	run, err := p.s.engine.CreateRun(t.Context(), workflow.RunRequest{WorkflowID: "factory", Element: element})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	attempt := workflow.JobRun[definitions.Job]{ID: "attempt-" + name, Spec: workflow.JobRunSpec[definitions.Job]{RunID: run.ID, WorkflowID: "factory", StepName: "work", StepEntry: 1, JobName: "code", Attempt: 1, Element: run.Spec.Element, Job: job}, Status: workflow.JobRunStatus{State: workflow.JobRunRunning, StateSince: now, StartedAt: now}}
	if err := p.s.workflows.CreateJobRuns(t.Context(), []workflow.JobRun[definitions.Job]{attempt}); err != nil {
		t.Fatal(err)
	}
	token, err := p.s.launcher.signer.Issue(access.Job{Execution: attempt.ID, Run: run.ID, Element: run.Spec.Element.String(), Step: "work", Name: "code"}, now)
	if err != nil {
		t.Fatal(err)
	}
	return append(os.Environ(),
		"PATH="+p.bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"ORDOS_SERVER="+p.url,
		"ORDOS_TOKEN="+token,
		"ORDOS_EXECUTION="+attempt.ID,
	)
}

// Unreachable points the job at a port where nothing listens.
func (p *memoryProject) Unreachable(env []string) []string {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	closed := "http://" + listener.Addr().String()
	listener.Close()
	return append(env, "ORDOS_SERVER="+closed)
}

func (p *memoryProject) Stored(t *testing.T, key string) (memorysuite.Memory, bool) {
	t.Helper()
	return p.stored(t, corpus.Scope{Kind: corpus.ProjectScope}, key)
}

// StoredOn returns the element memory KEY of ELEMENT, such as "intent/rooms-12".
func (p *memoryProject) StoredOn(t *testing.T, element, key string) (memorysuite.Memory, bool) {
	t.Helper()
	kind, id, ok := strings.Cut(element, "/")
	if !ok {
		t.Fatalf("element %q is not TYPE/ID", element)
	}
	return p.stored(t, corpus.Scope{Kind: corpus.ElementScope, Type: kind, ID: id}, key)
}

func (p *memoryProject) stored(t *testing.T, scope corpus.Scope, key string) (memorysuite.Memory, bool) {
	t.Helper()
	m, err := p.s.memories.Lookup(t.Context(), memories.Identity{Scope: scope, Key: key})
	if errors.Is(err, corpus.ErrNotFound) {
		return memorysuite.Memory{}, false
	}
	if err != nil {
		t.Fatal(err)
	}
	stored := memorysuite.Memory{Revision: m.Revision, Deleted: m.State == corpus.Deleted}
	if !stored.Deleted {
		content, err := p.s.memories.Content(t.Context(), m.ID)
		if err != nil {
			t.Fatal(err)
		}
		stored.Content = content.Text
	}
	return stored, true
}

func (p *memoryProject) Requests() (all, mutations int) {
	return int(p.requests.Load()), int(p.mutations.Load())
}

//go:build integration

package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/blobstore"
	conversationstore "code.kilantis.com/ordos/internal/conversations/store"
	corpusstore "code.kilantis.com/ordos/internal/corpus/store"
	"code.kilantis.com/ordos/internal/db"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/hooks"
	"code.kilantis.com/ordos/internal/objects"
	objectstore "code.kilantis.com/ordos/internal/objects/store"
	"code.kilantis.com/ordos/internal/outputs"
	"code.kilantis.com/ordos/internal/workflow"
)

// migrateContext creates the tables required by openContext.
func migrateContext(t *testing.T, database *db.Database) {
	t.Helper()
	for _, schema := range []schema{activity.Schema, corpusstore.Schema, objectsSchema, outputs.Schema, conversationstore.Schema} {
		name, files, err := schema()
		if err == nil {
			err = database.Migrate(t.Context(), name, files)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

// openConversations opens the conversations of a launcher built without a
// server.
func openConversations(t *testing.T, database *db.Database, files *blobstore.Files) *conversationstore.Store {
	t.Helper()
	migrateContext(t, database)
	return conversationstore.New(database, objectstore.New(database, files, activity.New(database)))
}

// key64 encodes an object key for an API path.
func key64(key string) string { return base64.RawURLEncoding.EncodeToString([]byte(key)) }

// contextJob is a running job that calls its context API.
type contextJob struct {
	*testing.T
	server  *server
	attempt workflow.JobRun[definitions.Job]
	token   string
}

// startAttempt records a running job of a run, without a container.
func startAttempt(t *testing.T, s *server, run workflow.Run, step string, entry int, name string, granted objects.Access) contextJob {
	t.Helper()
	return startJob(t, s, run, step, entry, name, definitions.Job{Image: "alpine", Commands: []definitions.Command{{Run: new("true")}}, Access: granted})
}

func startJob(t *testing.T, s *server, run workflow.Run, step string, entry int, name string, job definitions.Job) contextJob {
	t.Helper()
	attempt := workflow.JobRun[definitions.Job]{ID: fmt.Sprintf("%s-%s-%d", run.ID, name, entry), Spec: workflow.JobRunSpec[definitions.Job]{
		RunID: run.ID, WorkflowID: run.Spec.WorkflowID, StepName: step, StepEntry: entry, JobName: name, Attempt: 1, Element: run.Spec.Element, Events: run.Spec.Events,
		Job: job,
	}, Status: workflow.JobRunStatus{State: workflow.JobRunRunning, StateSince: time.Now().UTC()}}
	if err := s.workflows.CreateJobRuns(t.Context(), []workflow.JobRun[definitions.Job]{attempt}); err != nil {
		t.Fatal(err)
	}
	signer, err := access.NewSigner(access.HS256, []byte("test-signing-key"))
	if err != nil {
		t.Fatal(err)
	}
	// Only the execution is authority: a token's other claims are hints.
	token, err := signer.Issue(access.Job{Execution: attempt.ID, Run: "another-run", Element: "ticket/another", Step: step, Name: name}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	return contextJob{T: t, server: s, attempt: attempt, token: token}
}

func (j contextJob) want(status int, method, path, body string, headers ...string) []byte {
	j.Helper()
	request := httptest.NewRequest(method, "/api/v1/jobRuns/"+j.attempt.ID+path, strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+j.token)
	if method == http.MethodPut {
		request.Header.Set("Content-Type", "application/octet-stream")
	} else if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	for _, header := range headers {
		name, value, _ := strings.Cut(header, ": ")
		request.Header.Set(name, value)
	}
	response := httptest.NewRecorder()
	j.server.api.ServeHTTP(response, request)
	if response.Code != status {
		j.Fatalf("%s %s = %d, want %d: %s", method, path, response.Code, status, response.Body)
	}
	return response.Body.Bytes()
}

func (j contextJob) end(state workflow.JobRunState) {
	j.Helper()
	now := time.Now().UTC()
	if err := j.server.workflows.UpdateJobRun(j.Context(), j.attempt.ID, workflow.JobRunRunning, workflow.JobRunUpdate{State: &state, StateSince: &now, EndedAt: &now}); err != nil {
		j.Fatal(err)
	}
}

const anyVersion = "If-Match: *"
const newFile = "If-None-Match: *"

func addSteps(t *testing.T, s *server, id string, steps ...workflow.Step[definitions.Job]) {
	t.Helper()
	if err := s.engine.AddWorkflow(t.Context(), id, workflow.Spec[definitions.Job]{Steps: steps}); err != nil {
		t.Fatal(err)
	}
}

func declared(name string, setsAction bool) workflow.Job[definitions.Job] {
	return workflow.Job[definitions.Job]{Name: name, SetsOutput: setsAction, Spec: definitions.Job{Image: "alpine", Commands: []definitions.Command{{Run: new("true")}}}}
}

func startRun(t *testing.T, s *server, workflowID, element string, events ...workflow.Event) workflow.Run {
	t.Helper()
	run, err := s.engine.CreateRun(t.Context(), workflow.RunRequest{WorkflowID: workflowID, Element: workflow.Element{Type: "ticket", ID: element}, Events: events})
	if err != nil {
		t.Fatal(err)
	}
	return run
}

// runningJob starts a job of its own workflow and returns its identity.
func runningJob(t *testing.T, s *server, name string, granted objects.Access) access.Job {
	t.Helper()
	addSteps(t, s, name, workflow.Step[definitions.Job]{Name: "work", Jobs: []workflow.Job[definitions.Job]{declared("code", true)}})
	run := startRun(t, s, name, name)
	job := startAttempt(t, s, run, "work", 1, "code", granted)
	return access.Job{Execution: job.attempt.ID, Run: run.ID, Element: run.Spec.Element.String(), Step: "work", Name: "code"}
}

func TestJobFilesBelongToTheirElement(t *testing.T) {
	s := definitionServer(t)
	addSteps(t, s, "build", workflow.Step[definitions.Job]{Name: "work", Jobs: []workflow.Job[definitions.Job]{declared("code", true)}})
	writes := objects.Access{Write: objects.WriteAccess{Files: true, Scratch: true}}
	run := startRun(t, s, "build", "one")
	first := startAttempt(t, s, run, "work", 1, "code", writes)
	sibling := startAttempt(t, s, run, "work", 1, "tests", objects.Access{Read: objects.ReadAccess{Files: new(false)}})
	neighbor := startAttempt(t, s, startRun(t, s, "build", "two"), "work", 1, "code", objects.Access{})
	path := "/files/" + key64("notes/design.md")
	global := "/api/v1" + path
	rawRequest(t, s, http.MethodPut, global, "application/octet-stream", []byte("global"), http.StatusCreated, newFile)

	if got := first.want(http.StatusOK, "GET", path, ""); string(got) != "global" {
		t.Fatalf("the job reads %q", got)
	}
	first.want(http.StatusOK, "PUT", path, "adapted", anyVersion)
	if got := neighbor.want(http.StatusOK, "GET", path, ""); string(got) != "global" {
		t.Errorf("another element reads %q", got)
	}
	if got := rawRequest(t, s, http.MethodGet, "/api/v1/contexts/ticket/one"+path, "", nil, http.StatusOK); string(got) != "adapted" {
		t.Errorf("people read %q in the element's context", got)
	}
	if got := rawRequest(t, s, http.MethodGet, global, "", nil, http.StatusOK); string(got) != "global" {
		t.Errorf("the global file holds %q", got)
	}
	// A write the access does not grant is only recorded.
	if got := sibling.want(http.StatusOK, "PUT", "/scratch/"+key64("state"), "x", newFile); !bytes.Contains(got, []byte(`"unretained"`)) {
		t.Errorf("a write without the grant: %s", got)
	}
	first.want(http.StatusCreated, "PUT", "/scratch/"+key64("state"), "shared", newFile)
	if got := sibling.want(http.StatusOK, "GET", "/scratch/"+key64("state"), ""); string(got) != "shared" {
		t.Errorf("another job of the run reads %q in the scratch space", got)
	}
	neighbor.want(http.StatusNotFound, "GET", "/scratch/"+key64("state"), "")
	sibling.want(http.StatusForbidden, "GET", path, "")

	port := &filesPort{server: s}
	admitted, err := port.OpenForJob(t.Context(), access.Job{Execution: first.attempt.ID}, api.FileSet{Kind: api.SharedFiles}, nil)
	if err != nil {
		t.Fatal(err)
	}
	first.end(workflow.JobRunSucceeded)
	var refusal *api.Failure
	_, err = admitted.Files.Put(t.Context(), objects.Address{Namespace: admitted.Namespace, Key: "late"}, objects.Object{Kind: objects.File}, strings.NewReader("late"), 4, objectstore.PutOptions{})
	if !errors.As(err, &refusal) || refusal.ErrorCode != api.Forbidden {
		t.Errorf("a write admitted before the job ended, sent after: %v", err)
	}
	first.want(http.StatusForbidden, "GET", path, "")
}

func TestJobSeesGlobalFilesAsTheyAre(t *testing.T) {
	s := definitionServer(t)
	addSteps(t, s, "build", workflow.Step[definitions.Job]{Name: "work", Jobs: []workflow.Job[definitions.Job]{declared("code", true)}})
	job := startAttempt(t, s, startRun(t, s, "build", "one"), "work", 1, "code", objects.Access{})
	compile, cc := "/files/"+key64("tools/bin/compile"), "/files/"+key64("tools/bin/cc")
	reads := func(path, want string) {
		t.Helper()
		if got := job.want(http.StatusOK, "GET", path, ""); string(got) != want {
			t.Errorf("read %q, want %q", got, want)
		}
	}
	rawRequest(t, s, http.MethodPut, "/api/v1"+compile, "application/octet-stream", []byte("original"), http.StatusCreated, newFile)
	reads(compile, "original")
	saved := decode[objects.Object](t, rawRequest(t, s, http.MethodPut, "/api/v1"+compile, "application/octet-stream", []byte("replacement"), http.StatusOK, anyVersion))
	reads(compile, "replacement")
	rawRequest(t, s, http.MethodPost, "/api/v1"+compile+":rename", "application/json", []byte(`{"key":"tools/bin/cc"}`), http.StatusOK, `If-Match: "`+saved.ETag+`"`)
	job.want(http.StatusNotFound, "GET", compile, "")
	reads(cc, "replacement")
	rawRequest(t, s, http.MethodDelete, "/api/v1"+cc, "", nil, http.StatusNoContent, anyVersion)
	job.want(http.StatusNotFound, "GET", cc, "")
}

func TestJobReachesTheFilesOfGrantedKnowledge(t *testing.T) {
	s := definitionServer(t)
	addSteps(t, s, "build", workflow.Step[definitions.Job]{Name: "work", Jobs: []workflow.Job[definitions.Job]{declared("code", true)}})
	run := startRun(t, s, "build", "one")
	job := startAttempt(t, s, run, "work", 1, "code", objects.Access{
		Read: objects.ReadAccess{Knowledge: []string{"guides/"}}, Write: objects.WriteAccess{Knowledge: []string{"guides/deploy", "write-only/"}}})
	for _, entry := range []string{"guides/deploy", "guides/build", "private/plan"} {
		rawRequest(t, s, http.MethodPut, "/api/v1/knowledge/"+key64(entry), "application/json", []byte(`{"summary":"A guide","source":{"name":"docs","id":"`+entry+`"},"content":"Text"}`), http.StatusCreated, newFile)
		rawRequest(t, s, http.MethodPut, "/api/v1/knowledge/"+key64(entry)+"/files/"+key64("diagram.svg"), "application/octet-stream", []byte(entry), http.StatusCreated, newFile)
	}
	at := func(entry, key string) string { return "/knowledge/" + key64(entry) + "/files/" + key64(key) }
	if got := job.want(http.StatusOK, "GET", at("guides/build", "diagram.svg"), ""); string(got) != "guides/build" {
		t.Errorf("read %q", got)
	}
	if got := job.want(http.StatusOK, "PUT", at("guides/build", "diagram.svg"), "x", anyVersion); !bytes.Contains(got, []byte(`"unretained"`)) {
		t.Errorf("a write without the grant: %s", got)
	}
	job.want(http.StatusOK, "GET", at("guides/build", "diagram.svg"), "")
	job.want(http.StatusForbidden, "GET", at("private/plan", "diagram.svg"), "")
	// A job that may not read an entry does not learn whether it exists.
	job.want(http.StatusForbidden, "GET", at("private/absent", "diagram.svg"), "")
	job.want(http.StatusForbidden, "GET", at("write-only/absent", "diagram.svg"), "")
	job.want(http.StatusNotFound, "GET", at("guides/absent", "diagram.svg"), "")
	job.want(http.StatusOK, "PUT", at("guides/absent", "diagram.svg"), "ignored", anyVersion)
	job.want(http.StatusNotFound, "PUT", at("write-only/absent", "diagram.svg"), "ignored", anyVersion)
	job.want(http.StatusOK, "PUT", at("guides/deploy", "diagram.svg"), "redrawn", anyVersion)
	file := "/api/v1" + at("guides/deploy", "diagram.svg")
	if got := rawRequest(t, s, http.MethodGet, file, "", nil, http.StatusOK); string(got) != "redrawn" {
		t.Errorf("the entry's file holds %q", got)
	}
	rawRequest(t, s, http.MethodDelete, "/api/v1/knowledge/"+key64("guides/deploy"), "", nil, http.StatusOK, anyVersion)
	rawRequest(t, s, http.MethodGet, file, "", nil, http.StatusNotFound)
	if files, err := s.listFiles(t.Context(), objects.Attachments("guides/deploy"), ""); err != nil || len(files) != 0 {
		t.Errorf("a deleted entry keeps %+v, %v", files, err)
	}
}

// described sums up inputs or outputs, one line each.
func described(t *testing.T, data []byte) (lines []string) {
	t.Helper()
	var list struct{ Items []api.Output }
	if err := json.Unmarshal(data, &list); err != nil {
		t.Fatal(err)
	}
	for _, item := range list.Items {
		line := []string{item.Name, item.Origin.Kind}
		if item.Origin.Job != "" {
			line = append(line, item.Origin.Job)
		}
		if item.Data != nil {
			line = append(line, string(item.Data))
		}
		for _, file := range item.Files {
			line = append(line, file.Key)
		}
		if item.State != "" {
			line = append(line, item.State)
		}
		lines = append(lines, strings.Join(line, " "))
	}
	return lines
}

func expectLines(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s:\n%s\nwant:\n%s", what, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func outputID(n int) string { return fmt.Sprintf("%032x", n) }

func (j contextJob) output(id int, name, data string, files ...string) {
	j.Helper()
	for _, key := range files {
		j.want(http.StatusCreated, "PUT", "/outputs/"+outputID(id)+"/files/"+key64(key), name+" "+key, newFile)
	}
	if data != "" {
		data = `,"data":` + data
	}
	j.want(http.StatusOK, "POST", "/outputs", `{"id":"`+outputID(id)+`","name":"`+name+`"`+data+`}`)
}

func TestLaterStepsReadWhatEarlierOnesProduced(t *testing.T) {
	s := definitionServer(t)
	prepare, decide := declared("setup", false), declared("decide", true)
	addSteps(t, s, "build",
		workflow.Step[definitions.Job]{Name: "analyze", Prepare: &prepare, Jobs: []workflow.Job[definitions.Job]{declared("one", false), declared("two", false)}, WrapUpJob: &decide},
		workflow.Step[definitions.Job]{Name: "write", Jobs: []workflow.Job[definitions.Job]{declared("author", true)}})
	produces := objects.Access{Write: objects.WriteAccess{Output: true}}
	body := `{"title":"A ticket"}`
	payload := payloadNamespace([]byte(body))
	if _, err := s.objects.Put(t.Context(), objects.Address{Namespace: payload, Key: payloadKey}, objects.Object{}, strings.NewReader(body), int64(len(body)), objectstore.PutOptions{}); err != nil {
		t.Fatal(err)
	}
	run := startRun(t, s, "build", "one", workflow.Event{Name: "created", Content: "a comment"}, workflow.Event{Name: "updated", Content: `{"state":"open"}`, Key: payload})
	received := []string{`created external "a comment"`, `updated external {"state":"open"} payload`}

	setup := startAttempt(t, s, run, "analyze", 1, "setup", produces)
	setup.output(1, "plan", `["a","b"]`)
	setup.want(http.StatusBadRequest, "PUT", "/outputs/short/files/"+key64("a"), "x", newFile)
	setup.want(http.StatusConflict, "POST", "/outputs", `{"id":"`+outputID(1)+`","name":"other"}`)
	expectLines(t, "the first job's inputs", described(t, setup.want(http.StatusOK, "GET", "/input", "")), received)
	setup.end(workflow.JobRunSucceeded)

	// The jobs of one phase run together: neither reads the other's outputs.
	two := startAttempt(t, s, run, "analyze", 1, "two", produces)
	two.output(3, "risks", "", "risks/list.md", "summary.md")
	two.end(workflow.JobRunSucceeded)
	one := startAttempt(t, s, run, "analyze", 1, "one", objects.Access{})
	expectLines(t, "a parallel job's inputs", described(t, one.want(http.StatusOK, "GET", "/input", "")), append(slices.Clone(received), `plan output setup ["a","b"]`))
	one.output(2, "guess", "1", "attempt.txt")
	one.end(workflow.JobRunSucceeded)

	failed := startAttempt(t, s, run, "analyze", 1, "broken", produces)
	failed.output(5, "half", "42", "partial.txt")
	failed.end(workflow.JobRunFailed)
	last := startAttempt(t, s, run, "analyze", 1, "decide", produces)
	last.output(4, "decision", `true`)
	expectLines(t, "outputs while the step runs", described(t, definitionRequest(t, s, http.MethodGet, "/api/v1/runs/"+run.ID+"/outputs", nil, http.StatusOK)), []string{
		`plan output setup ["a","b"] available`, `risks output two risks/list.md summary.md available`, `guess output one unretained`,
		`half output broken discarded`, `decision output decide true pending`})
	for _, id := range []int{2, 5} {
		rawRequest(t, s, "GET", "/api/v1/runs/"+run.ID+"/outputs/"+outputID(id)+"/files/"+key64(map[int]string{2: "attempt.txt", 5: "partial.txt"}[id]), "", nil, 404)
	}
	calls, err := s.activity.List(t.Context(), activity.Filter{RunID: run.ID, Resource: activity.Output, Key: "guess", Limit: 1})
	if err != nil || len(calls.Calls) != 1 || calls.Calls[0].Submitted != "1" {
		t.Fatalf("unretained data: %+v, %v", calls, err)
	}
	action, content := "ship", `{"to":"production"}`
	now, succeeded := time.Now().UTC(), workflow.JobRunSucceeded
	if err := s.workflows.UpdateJobRun(t.Context(), last.attempt.ID, workflow.JobRunRunning, workflow.JobRunUpdate{State: &succeeded, StateSince: &now, EndedAt: &now,
		Result: &workflow.Result{Action: action, OutputContent: content}}); err != nil {
		t.Fatal(err)
	}

	author := startAttempt(t, s, run, "write", 2, "author", objects.Access{})
	expectLines(t, "the next step's inputs", described(t, author.want(http.StatusOK, "GET", "/input", "")), append(slices.Clone(received),
		`plan output setup ["a","b"]`, `risks output two risks/list.md summary.md`, `decision output decide true`, `ship action decide {"to":"production"}`))
	for path, want := range map[string]string{
		"/input/" + outputID(3) + "/files/" + key64("risks/list.md"): "risks risks/list.md",
		"/input/2/files/" + key64(payloadKey):                        `{"title":"A ticket"}`,
	} {
		if got := author.want(http.StatusOK, "GET", path, ""); string(got) != want {
			t.Errorf("GET %s = %q, want %q", path, got, want)
		}
	}
	for _, item := range []string{"0", "1", "01", "3", outputID(2), outputID(5), last.attempt.ID} {
		author.want(http.StatusNotFound, "GET", "/input/"+item+"/files/"+key64(payloadKey), "")
	}
	blind := startAttempt(t, s, run, "write", 2, "blind", objects.Access{Read: objects.ReadAccess{Input: new(false)}})
	blind.want(http.StatusForbidden, "GET", "/input", "")
	blind.want(http.StatusForbidden, "GET", "/input/2/files/"+key64(payloadKey), "")

	// A downstream run receives the outputs of the step that started it.
	addSteps(t, s, "deploy", workflow.Step[definitions.Job]{Name: "work", Jobs: []workflow.Job[definitions.Job]{declared("code", true)}})
	next := startRun(t, s, "deploy", "one", workflow.Event{Name: "ready", Content: content, Source: workflow.EventSource{Kind: "transition", WorkflowID: "build", RunID: run.ID, Step: "analyze", StepEntry: 1}})
	handedOver := []string{`ready transition {"to":"production"}`, `plan output setup ["a","b"]`, `risks output two risks/list.md summary.md`, `decision output decide true`}
	deployer := startAttempt(t, s, next, "work", 1, "code", objects.Access{})
	expectLines(t, "the inputs of a run the step started", described(t, deployer.want(http.StatusOK, "GET", "/input", "")), handedOver)
	expectLines(t, "run inputs on the standard API", described(t, definitionRequest(t, s, http.MethodGet, "/api/v1/runs/"+next.ID+"/input", nil, http.StatusOK)), handedOver)
	definitionRequest(t, s, http.MethodGet, "/api/v1/runs/absent/input", nil, http.StatusNotFound)
	definitionRequest(t, s, http.MethodGet, "/api/v1/runs/absent/outputs", nil, http.StatusNotFound)
}

func TestReceivedBodyBecomesAnInputFile(t *testing.T) {
	s := definitionServer(t)
	addSteps(t, s, "build", workflow.Step[definitions.Job]{Name: "work", Jobs: []workflow.Job[definitions.Job]{declared("code", true)}})
	id, err := (&runsPort{engine: s.engine, server: s}).CreateRun(t.Context(), hooks.RunRequest{Workflow: "build", Event: "push", Element: hooks.Element{Type: "ticket", ID: "one"}}, hooks.Delivery{Key: "delivery", Path: "/api/v1/hooks/source", Body: []byte("body")})
	if err != nil {
		t.Fatal(err)
	}
	expectLines(t, "inputs", described(t, definitionRequest(t, s, http.MethodGet, "/api/v1/runs/"+id+"/input", nil, http.StatusOK)), []string{`push hook "body" payload`})
}

func TestOnlyTheStepsResultSetsItsAction(t *testing.T) {
	s := definitionServer(t)
	addSteps(t, s, "build", workflow.Step[definitions.Job]{Name: "work", Jobs: []workflow.Job[definitions.Job]{declared("one", false), declared("two", false)}})
	job := startAttempt(t, s, startRun(t, s, "build", "one"), "work", 1, "one", objects.Access{Write: objects.WriteAccess{Output: true}})
	job.output(1, "notes", "")
	job.want(http.StatusForbidden, "POST", "/output/action", `{"action":"done"}`)
	page, err := s.activity.List(t.Context(), activity.Filter{RunID: job.attempt.Spec.RunID, Resource: activity.Output, Outcome: activity.Refused, Limit: 1})
	if err != nil || len(page.Calls) != 1 || page.Calls[0].Key != "done" {
		t.Fatalf("refused action: %+v, %v", page, err)
	}
}

func TestAttemptEndReleasesIncompleteOutputs(t *testing.T) {
	s := definitionServer(t)
	addSteps(t, s, "build", workflow.Step[definitions.Job]{Name: "work", Jobs: []workflow.Job[definitions.Job]{declared("code", true)}})
	job := startAttempt(t, s, startRun(t, s, "build", "one"), "work", 1, "code", objects.Access{Write: objects.WriteAccess{Output: true}})
	job.want(http.StatusCreated, "PUT", "/outputs/"+outputID(1)+"/files/"+key64("a"), "never added", newFile)
	held := func() int {
		files, err := s.listFiles(t.Context(), outputs.Namespace(job.attempt.ID, outputID(1)), "")
		if err != nil {
			t.Fatal(err)
		}
		return len(files)
	}
	s.objectCleanupOnce(t.Context())
	if held() != 1 {
		t.Fatal("the files of a running job were collected")
	}
	job.end(workflow.JobRunFailed)
	if held() != 0 {
		t.Error("the files of an output that was never added remain")
	}
}

func TestRunActivityShowsPastFileContent(t *testing.T) {
	s := definitionServer(t)
	addSteps(t, s, "build", workflow.Step[definitions.Job]{Name: "work", Jobs: []workflow.Job[definitions.Job]{declared("code", true)}})
	run, other := startRun(t, s, "build", "one"), startRun(t, s, "build", "two")
	job := startAttempt(t, s, run, "work", 1, "code", objects.Access{Write: objects.WriteAccess{Files: true}})
	path := "/files/" + key64("design.md")
	job.want(http.StatusCreated, "PUT", path, "first draft", newFile)
	job.want(http.StatusOK, "PATCH", path+"/labels", `{"labels":{"stage":"draft"}}`)
	job.want(http.StatusOK, "PUT", path, "second draft", anyVersion)
	job.want(http.StatusOK, "DELETE", path, "", anyVersion)

	var page struct{ Items []activity.Call }
	if err := json.Unmarshal(definitionRequest(t, s, http.MethodGet, "/api/v1/runs/"+run.ID+"/activity?resource=files", nil, http.StatusOK), &page); err != nil {
		t.Fatal(err)
	}
	var calls []string
	for _, call := range page.Items {
		calls = append(calls, call.Operation)
	}
	expectLines(t, "calls", calls, []string{"delete", "write", "label", "write"})
	recorded := func(run workflow.Run, version *activity.Version, status int) string {
		return string(definitionRequest(t, s, http.MethodGet, fmt.Sprintf("/api/v1/runs/%s/activity/files/%s/revisions/%d", run.ID, version.Item, version.Revision), nil, status))
	}
	written := page.Items[3].Version
	if got := recorded(run, written, http.StatusOK); got != "first draft" {
		t.Errorf("the first version holds %q", got)
	}
	if got := recorded(run, page.Items[0].Before, http.StatusOK); got != "second draft" {
		t.Errorf("the deleted version holds %q", got)
	}
	recorded(other, written, http.StatusNotFound)
	labels := definitionRequest(t, s, http.MethodGet, fmt.Sprintf("/api/v1/runs/%s/activity/files/%s/revisions/%d/labels", run.ID, page.Items[2].Version.Item, page.Items[2].Version.Revision), nil, http.StatusOK)
	if !bytes.Contains(labels, []byte(`"stage":"draft"`)) {
		t.Errorf("recorded labels: %s", labels)
	}
}

func TestScratchEndsWithRun(t *testing.T) {
	s := definitionServer(t)
	addSteps(t, s, "scratch", workflow.Step[definitions.Job]{Name: "work", Jobs: []workflow.Job[definitions.Job]{declared("code", true)}})
	run := startRun(t, s, "scratch", "one")
	job := startAttempt(t, s, run, "work", 1, "code", objects.Access{Write: objects.WriteAccess{Scratch: true}})
	session, err := (&filesPort{server: s}).OpenForJob(t.Context(), access.Job{Execution: job.attempt.ID}, api.FileSet{Kind: api.ScratchFiles}, nil)
	if err != nil {
		t.Fatal(err)
	}
	address := objects.Address{Namespace: session.Namespace, Key: "state"}
	file, err := session.Files.Put(t.Context(), address, objects.Object{}, strings.NewReader("temp"), 4, objectstore.PutOptions{})
	if err != nil {
		t.Fatal(err)
	}
	job.end(workflow.JobRunSucceeded)
	if err := s.workflows.EndRun(t.Context(), run.ID, workflow.RunSucceeded, workflow.Result{}, time.Now()); err != nil {
		t.Fatal(err)
	}
	s.objectCleanupOnce(t.Context())
	if _, err := s.objects.Head(t.Context(), address); !errors.Is(err, objects.ErrNotFound) {
		t.Errorf("scratch after run: %v", err)
	}
	if _, err := s.objects.Recorded(t.Context(), run.ID, activity.Version{Item: file.ID, Revision: file.Revision}); err != nil {
		t.Fatal(err)
	}
}

func TestWriteOnlyJobCannotReadThroughLabels(t *testing.T) {
	s := definitionServer(t)
	addSteps(t, s, "build", workflow.Step[definitions.Job]{Name: "work", Jobs: []workflow.Job[definitions.Job]{declared("code", true)}})
	job := startAttempt(t, s, startRun(t, s, "build", "one"), "work", 1, "code", objects.Access{Read: objects.ReadAccess{Files: new(false)}, Write: objects.WriteAccess{Files: true}})
	path := "/files/" + key64("plan")
	rawRequest(t, s, "PUT", "/api/v1"+path+"?kind=symlink", "application/octet-stream", []byte("private-target"), 201, newFile)
	rawRequest(t, s, "PATCH", "/api/v1"+path+"/labels", "application/json", []byte(`{"labels":{"source":"private-label"}}`), 200, anyVersion)
	job.want(403, "GET", path+"/labels", "")
	for _, result := range [][]byte{job.want(200, "PATCH", path+"/labels", `{"labels":{"stage":"draft"}}`), job.want(200, "PUT", path, "new", anyVersion)} {
		if bytes.Contains(result, []byte("private-")) {
			t.Errorf("write disclosed existing file: %s", result)
		}
	}
}

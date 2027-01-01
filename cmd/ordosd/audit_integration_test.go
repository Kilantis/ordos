//go:build integration

package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/audit"
	"code.kilantis.com/ordos/internal/configuration"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/execution/protocol"
	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/workflow"
)

type auditPage struct {
	Items         []audit.Record `json:"items"`
	NextPageToken string         `json:"nextPageToken"`
}

func setSettings(s *server, change func(*configuration.Settings)) {
	settings := s.operational()
	change(&settings)
	s.runtimeSettings.current.Store(&settings)
}

func logBatchJSON(t *testing.T, number int, records ...protocol.Record) string {
	t.Helper()
	encoded, err := json.Marshal(protocol.Batch{Attempt: 1, Number: number, Records: records})
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func TestAudit_JobsInTheirContext(t *testing.T) {
	s := definitionServer(t)
	addSteps(t, s, "nightly", workflow.Step[definitions.Job]{Name: "work", Jobs: []workflow.Job[definitions.Job]{declared("import", true), declared("review", false)}})
	run := startRun(t, s, "nightly", "a-1")
	attachExecutions(t, s, run.ID)
	setSettings(s, func(settings *configuration.Settings) { settings.Audit.Classes = audit.Classes() })
	job := startAttempt(t, s, run, "work", 1, "import", objects.Access{Write: objects.WriteAccess{Memory: true}})

	reader := startAttempt(t, s, run, "work", 1, "review", objects.Access{Read: objects.ReadAccess{Memory: new(false)}})
	write := func(from contextJob, status int) {
		from.want(status, "PUT", "/memory/"+key64("notes/setup"), `{"content":"note","summary":"A note"}`, "Content-Type: application/json", "If-None-Match: *")
	}
	write(job, http.StatusCreated)
	// Without the grant, the write is accepted and not retained.
	write(reader, http.StatusOK)
	reader.want(http.StatusForbidden, "GET", "/memory", "")
	job.want(http.StatusOK, "GET", "/memory", "")
	// The worker's own requests are not part of the audit.
	job.want(http.StatusOK, "POST", "/records", logBatchJSON(t, 1, protocol.Record{Type: protocol.JobRecord, Attempt: 1, Commands: []string{"true"}}))

	page := decode[auditPage](t, definitionRequest(t, s, "GET", "/api/v1/audit?pageSize=10", nil, http.StatusOK))
	var got [][3]string
	for _, record := range page.Items {
		if record.Proof != "job-token" {
			continue
		}
		got = append(got, [3]string{string(record.Class), record.Operation, record.JobRunID})
	}
	want := [][3]string{
		{"reads", "job-list-memory", job.attempt.ID},
		{"refusals", "job-list-memory", reader.attempt.ID},
		{"refusals", "job-write-memory", reader.attempt.ID},
		{"writes", "job-write-memory", job.attempt.ID},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("audit = %q, want %q", got, want)
	}
	if first := page.Items[len(page.Items)-1]; first.Path != "/jobRuns/"+job.attempt.ID+"/memory/notes/setup" {
		t.Errorf("path = %s", first.Path)
	}
}

func TestLogs_WrittenToTheStandardOutput(t *testing.T) {
	s := definitionServer(t)
	var output bytes.Buffer
	s.stdout = &output
	addSteps(t, s, "nightly", workflow.Step[definitions.Job]{Name: "work", Jobs: []workflow.Job[definitions.Job]{declared("import", true), declared("review", false)}})
	run := startRun(t, s, "nightly", "a-1")
	attachExecutions(t, s, run.ID)
	job := startAttempt(t, s, run, "work", 1, "import", objects.Access{})
	header := protocol.Record{Type: protocol.JobRecord, Attempt: 1, Commands: []string{"true"}}
	job.want(http.StatusOK, "POST", "/records", logBatchJSON(t, 1, header))
	if output.Len() != 0 {
		t.Fatalf("output without the setting: %s", &output)
	}
	setSettings(s, func(settings *configuration.Settings) { settings.Logs.Stdout = true })
	records := []protocol.Record{{Type: protocol.OutputRecord, Stream: protocol.Out, Text: "one \"two\""}, {Type: protocol.OutputRecord, Stream: protocol.Err, Text: "three"}}
	for range 2 {
		// A worker retries the batch if it misses the response.
		job.want(http.StatusOK, "POST", "/records", logBatchJSON(t, 2, records...))
	}
	lines := strings.Split(strings.TrimSuffix(output.String(), "\n"), "\n")
	if len(lines) != len(records) {
		t.Fatalf("output = %q", lines)
	}
	for at, line := range lines {
		text, found := strings.CutPrefix(line, logLinePrefix)
		var read logLine
		if err := json.Unmarshal([]byte(text), &read); !found || err != nil {
			t.Fatalf("line %q: %v", line, err)
		}
		if read.ReceivedAt.IsZero() || read.RunID != run.ID || read.Job != "import" || read.Step != "work" || read.JobRunID != job.attempt.ID || read.Element != run.Spec.Element.String() || !reflect.DeepEqual(read.Record, records[at]) {
			t.Errorf("line = %+v, want %+v", read, records[at])
		}
	}
}

func TestAudit_TrialContextUsesTemporaryPrincipal(t *testing.T) {
	s, _ := trialServer(t)
	draft := editTrialDraft(t, s, func(d *api.Definitions) {
		spec := d.Workflows["team/build"]
		spec.Roles = viewers
		d.Workflows["team/build"] = spec
	})
	trial := try(t, s, draft, nil)
	attachExecutions(t, s, trial.ID)
	job := trialJob(t, s, trial, "plan", 1, "setup")
	setSettings(s, func(settings *configuration.Settings) { settings.Audit.Classes = audit.Classes() })
	signer, err := access.NewSigner(access.HS256, []byte("test-signing-key"))
	if err != nil {
		t.Fatal(err)
	}
	s.launcher.signer, s.launcher.engine = signer, s.engine
	launch, token, err := s.launcher.compose(t.Context(), job.attempt.ID, job.attempt.Spec)
	if err != nil {
		t.Fatal(err)
	}
	if launch.Environment[protocol.ElementTypeVariable] != "ticket" || launch.Environment[protocol.ElementIDVariable] != "one" {
		t.Fatal("the worker did not receive the trial's subject")
	}
	job.token = token
	job.want(http.StatusOK, "GET", "/memory", "")
	refresh, err := s.executions.IssueRefresh(t.Context(), job.attempt.ID, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	renewed, err := (&jobsPort{server: s}).RenewToken(t.Context(), job.attempt.ID, refresh)
	if err != nil {
		t.Fatal(err)
	}
	job.token = renewed.Token
	job.want(http.StatusOK, "GET", "/memory", "")
	page := decode[auditPage](t, call(t, s, "operator", "GET", "/api/v1/audit?run="+trial.ID, nil, http.StatusOK))
	if len(page.Items) != 2 {
		t.Fatalf("trial context audit: %+v", page.Items)
	}
	for _, record := range page.Items {
		if record.Principal != access.TrialPrincipal(trial.ID, "setup") || record.JobRunID != job.attempt.ID {
			t.Errorf("trial context audit: %+v", record)
		}
	}
}

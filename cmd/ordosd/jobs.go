package main

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/brief"
	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/execution"
	"code.kilantis.com/ordos/internal/execution/protocol"
	executionstore "code.kilantis.com/ordos/internal/execution/store"
	logfiles "code.kilantis.com/ordos/internal/repository/logs"
	"code.kilantis.com/ordos/internal/workflow"
)

// jobsPort implements the worker API. Authorization has already checked that
// each execution ID matches the attempt identified by the worker's token.
type jobsPort struct{ server *server }

// Manifest returns job instructions and records the first worker contact.
// Repeated requests must not restart a terminal attempt.
func (p *jobsPort) Manifest(ctx context.Context, executionID string) (protocol.Job, error) {
	attempt, err := p.server.engine.GetJobRun(ctx, executionID)
	if err != nil {
		return protocol.Job{}, err
	}
	// The manifest includes secrets. Stop serving it at the same boundary
	// as token renewal, even while the last access token is still valid.
	closed, err := p.server.executions.Log(executionID).IsClosed(ctx)
	if err != nil {
		return protocol.Job{}, err
	}
	if closed {
		return protocol.Job{}, api.Refuse(api.Forbidden, "the attempt log is closed")
	}
	settings, err := p.server.launcher.workerSettings(ctx, executionID)
	if err != nil {
		return protocol.Job{}, err
	}
	values, err := p.server.launcher.attemptValues(executionID, attempt.Spec.Job)
	if err != nil {
		return protocol.Job{}, err
	}
	// Only secrets are masked: a job may print parameters and variables.
	maskValues := p.server.launcher.maskValues(executionID, values.Secrets)
	secretFiles := make([]protocol.SecretFileValue, 0, len(attempt.Spec.Job.SecretFiles))
	for _, file := range attempt.Spec.Job.SecretFiles {
		value, exists := values.Secrets[file.Secret]
		if !exists {
			return protocol.Job{}, fmt.Errorf("secret %s is unavailable", file.Secret)
		}
		secretFiles = append(secretFiles, protocol.SecretFileValue{Path: file.Path, Value: value})
	}
	files, err := configurationFiles(attempt.Spec.Job, values)
	if err != nil {
		return protocol.Job{}, err
	}
	captured, err := p.jobContext(ctx, attempt)
	if err != nil {
		return protocol.Job{}, err
	}
	if err := p.noteWorkerContact(ctx, attempt); err != nil {
		return protocol.Job{}, err
	}
	commands, prompts, err := attempt.Spec.Job.ExecutionCommands()
	if err != nil {
		return protocol.Job{}, err
	}
	var agentBrief string
	if len(prompts) > 0 {
		described, err := p.brief(ctx, attempt, captured)
		if err != nil {
			return protocol.Job{}, err
		}
		agentBrief = described.Text() + "\n# Your instructions\n\n"
	}
	return protocol.Job{
		Context:          captured,
		Name:             attempt.Spec.JobName,
		Environment:      jobEnvironmentNames(attempt.Spec.Job),
		Prompts:          prompts,
		Brief:            agentBrief,
		Attempt:          attempt.Spec.Attempt,
		Started:          attemptStartedAt(attempt),
		Commands:         commands,
		MaxRetryDelay:    settings.MaxRetryDelay,
		LogFlushInterval: settings.LogFlushInterval,
		MaskValues:       maskValues,
		SecretFiles:      secretFiles,
		Files:            files,
		ResourceFiles:    attempt.Spec.Job.ResourceFiles,
	}, nil
}

// jobEnvironmentNames lists every environment entry the worker copies from the
// container, whatever source declared it.
func jobEnvironmentNames(job definitions.Job) []string {
	names := slices.Sorted(maps.Keys(job.Env))
	for _, references := range []map[string]string{job.Secrets, job.Variables, job.Parameters} {
		names = append(names, slices.Sorted(maps.Keys(references))...)
	}
	return names
}

// configurationFiles returns the files written as they are: those with literal
// content, and those holding a variable or a parameter.
func configurationFiles(job definitions.Job, values attemptValues) (map[string]string, error) {
	files := make(map[string]string, len(job.Files)+len(job.VariableFiles)+len(job.ParameterFiles))
	maps.Copy(files, job.Files)
	for _, file := range job.VariableFiles {
		value, exists := values.Variables[file.Variable]
		if !exists {
			return nil, fmt.Errorf("variable %s is unavailable", file.Variable)
		}
		files[file.Path] = value
	}
	for _, file := range job.ParameterFiles {
		value, exists := values.Parameters[file.Parameter]
		if !exists {
			return nil, fmt.Errorf("parameter %s is unavailable", file.Parameter)
		}
		files[file.Path] = value
	}
	return files, nil
}

// attemptStartedAt returns the recorded job start, falling back to the latest state change
// before a start time is available.
func attemptStartedAt(attempt workflow.JobRun[definitions.Job]) time.Time {
	if !attempt.Status.StartedAt.IsZero() {
		return attempt.Status.StartedAt
	}
	return attempt.Status.StateSince
}

// AcceptRecords uses persisted instructions without constructing a manifest or
// resolving masking secrets. Late batches remain valid until confirmed container exit closes the log.
func (p *jobsPort) AcceptRecords(ctx context.Context, executionID string, batch protocol.Batch) error {
	attempt, err := p.server.engine.GetJobRun(ctx, executionID)
	if err != nil {
		return err
	}
	if err := batch.CheckJob(attempt.Spec.Attempt, attempt.Spec.Job.CommandCount()); err != nil {
		return api.Refuse(api.InvalidArgument, err.Error())
	}
	if err := p.noteWorkerContact(ctx, attempt); err != nil {
		return err
	}
	if err := p.server.executions.BindRun(ctx, executionID, attempt.Spec.RunID, p.server.logLimit()); err != nil {
		return err
	}
	added, err := p.server.executions.Log(executionID).Add(ctx, batch)
	if added && p.server.operational().Logs.Stdout {
		// The records are stored; a worker must not send them again.
		if err := p.server.printRecords(attempt, batch.Records); err != nil {
			p.server.log.Error("writing log records to the standard output failed", "attempt", executionID, "reason", err)
		}
	}
	if errors.Is(err, executionstore.ErrBatchOrder) {
		return api.Refuse(api.InvalidArgument, "log batches must arrive in sequence; retry the missing batch first")
	}
	if errors.Is(err, execution.ErrLogClosed) {
		return api.Refuse(api.Conflict, "the attempt log is closed")
	}
	return err
}

func (p *jobsPort) noteWorkerContact(ctx context.Context, attempt workflow.JobRun[definitions.Job]) error {
	if err := p.server.executions.Log(attempt.ID).RecordContact(ctx, time.Now().UTC()); err != nil {
		return fmt.Errorf("recording worker startup: %w", err)
	}
	if !attempt.Status.State.IsTerminal() && attempt.Status.State != workflow.JobRunRunning {
		if err := p.server.engine.SetJobRunState(ctx, attempt.ID, workflow.JobRunRunning); err != nil {
			p.server.log.Info("could not mark attempt running", "attempt", attempt.ID, "reason", err)
		}
	}
	return nil
}

// SetAction persists the output job's latest action before acknowledging it.
func (p *jobsPort) SetAction(ctx context.Context, executionID string, action api.Action) error {
	attempt, err := p.server.engine.GetJobRun(ctx, executionID)
	if err != nil {
		return err
	}
	if attempt.Status.State != workflow.JobRunRunning && attempt.Status.State != workflow.JobRunInterrupting {
		return api.Refuse(api.Conflict, "actions require a running job")
	}
	definition, err := p.server.engine.GetRunWorkflow(ctx, attempt.Spec.RunID)
	if err != nil {
		return err
	}
	s := p.server
	call := activity.Call{Resource: activity.Output, Operation: activity.Write, Key: action.Name}
	if _, setsAction := placeOf(definition.Spec, attempt); !setsAction || !attempt.Spec.Job.Access.Write.Output {
		call.Outcome = activity.Refused
		if err := s.database.Write(ctx, func(tx *sql.Tx) error {
			if err := s.jobLifetimeGuard(executionID)(ctx, tx); err != nil {
				return err
			}
			return s.activity.Record(ctx, tx, s.contextCaller(attempt), call)
		}); err != nil {
			return err
		}
		return api.Refuse(api.Forbidden, "only the job that produces the step's result sets its action, with the grant to write outputs")
	}
	// An action naming an element part selects a new identity for the successor
	// run. Without one, the successor keeps the run's stored element unchecked.
	if action.ElementType != "" || action.ElementID != "" {
		subject, err := subjectOf(ctx, s.engine, attempt.Spec)
		if err != nil {
			return err
		}
		if err := actionElement(subject, action).Check(); err != nil {
			return api.Refuse(api.InvalidArgument, err.Error())
		}
	}
	submitted, err := json.Marshal(action)
	if err != nil {
		return err
	}
	call.Submitted = string(submitted)
	err = s.database.Write(ctx, func(tx *sql.Tx) error {
		if err := s.jobLifetimeGuard(executionID)(ctx, tx); err != nil {
			return err
		}
		if err := s.executions.Log(executionID).RecordActionTx(ctx, tx, action); err != nil {
			return err
		}
		return s.activity.Record(ctx, tx, s.contextCaller(attempt), call)
	})
	if errors.Is(err, execution.ErrActionsClosed) {
		return api.Refuse(api.Conflict, "actions are closed for this job")
	}
	return err
}

// RecordOutcome records the worker's outcome, accepting only the first report.
// It does not end the attempt: the worker may still send logs, and releasing
// capacity before its container stops would allow overlapping jobs.
func (p *jobsPort) RecordOutcome(ctx context.Context, executionID string, outcome protocol.Outcome) error {
	// The database write arbitrates concurrent reports. A separate precheck
	// would allow both callers to observe an attempt without an outcome.
	err := p.server.executions.Log(executionID).RecordOutcome(ctx, outcome)
	if errors.Is(err, execution.ErrOutcomeRecorded) {
		return &workflow.Refusal{Faults: []workflow.Fault{{
			Field: "outcome",
			Want:  "an attempt without a recorded outcome",
			Got:   "outcome already recorded",
		}}}
	}
	return err
}

// records reads a page of the attempt log and reports whether it is archived.
// Select the source by archival status, not job completion: failed archival
// leaves database rows available and no object to read.
func (s *server) records(ctx context.Context, attempt workflow.JobRun[definitions.Job], q api.LogQuery) (api.LogPage, error) {
	log := s.executions.Log(attempt.ID)
	page, err := log.ReadPage(ctx, q.After, q.Limit)
	if err != nil {
		return api.LogPage{}, err
	}
	result := api.LogPage{Records: page.Records, First: page.First, Next: page.Next, Closed: page.Closed, Archived: page.LogArchived, Removed: page.LogRemoved}
	if !page.LogArchived || page.LogRemoved {
		return result, nil
	}
	store := logfiles.NewStore(s.launcher.files, attempt.ID)
	archive, err := store.ReadArchive(ctx)
	if err != nil {
		// The lifecycle can commit between reading progress and opening the archive.
		current, readErr := log.ReadPage(ctx, q.After, q.Limit)
		if readErr != nil {
			return api.LogPage{}, errors.Join(err, readErr)
		}
		if current.LogRemoved {
			result.Removed = true
			return result, nil
		}
		if !current.LogArchived {
			return api.LogPage{}, workflow.ErrNoJobRun
		}
		return api.LogPage{}, err
	}
	defer archive.Close()
	position := max(q.After, page.First)
	result.Records, err = decodeLogPage(archive, position-page.First, q.Limit)
	result.Next = position + len(result.Records)
	return result, err
}

// decodeLogPage skips earlier records and decodes only the requested page.
// Archives are sequential streams, so reaching an offset still reads its prefix.
func decodeLogPage(source io.Reader, after, limit int) ([]protocol.Record, error) {
	var records []protocol.Record
	lines := bufio.NewScanner(source)
	lines.Buffer(nil, maxLogLineBytes)
	for skipped := 0; skipped < after && lines.Scan(); skipped++ {
	}
	for len(records) < limit && lines.Scan() {
		var record protocol.Record
		if err := json.Unmarshal(lines.Bytes(), &record); err != nil {
			return nil, fmt.Errorf("decoding archived log record: %w", err)
		}
		records = append(records, record)
	}
	if err := lines.Err(); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("reading archived log: %w", err)
	}
	return records, nil
}

// maxLogLineBytes limits the scanner's buffer for an archived JSON record.
// This is an application limit; records include metadata as well as output.
const maxLogLineBytes = 1 << 20

// jobContext is what the job's run captured for it.
func (p *jobsPort) jobContext(ctx context.Context, attempt workflow.JobRun[definitions.Job]) (corpus.JobContext, error) {
	languages, err := p.server.executions.RunLanguages(ctx, attempt.Spec.RunID)
	if err != nil {
		return corpus.JobContext{}, err
	}
	subject, err := subjectOf(ctx, p.server.engine, attempt.Spec)
	if err != nil {
		return corpus.JobContext{}, err
	}
	return corpus.JobContext{RunID: attempt.Spec.RunID, Element: subject.String(), Workflow: attempt.Spec.WorkflowID,
		Languages: languages, Access: attempt.Spec.Job.ContextAccess()}, nil
}

func (p *jobsPort) Context(ctx context.Context, id string) (corpus.JobContext, error) {
	attempt, err := p.server.engine.GetJobRun(ctx, id)
	if err != nil {
		return corpus.JobContext{}, err
	}
	if attempt.Status.State.IsTerminal() {
		return corpus.JobContext{}, errJobEnded
	}
	return p.jobContext(ctx, attempt)
}

// Brief answers as Context does: only while the job runs.
func (p *jobsPort) Brief(ctx context.Context, id string, whole bool) (string, error) {
	attempt, err := p.server.runningJob(ctx, access.Job{Execution: id})
	if err != nil {
		return "", err
	}
	if whole {
		description, err := p.describeWorkflow(ctx, attempt)
		if err != nil {
			return "", err
		}
		return description.WorkflowText(), nil
	}
	captured, err := p.jobContext(ctx, attempt)
	if err != nil {
		return "", err
	}
	described, err := p.brief(ctx, attempt, captured)
	if err != nil {
		return "", err
	}
	return described.Text(), nil
}

func (p *jobsPort) describeWorkflow(ctx context.Context, attempt workflow.JobRun[definitions.Job]) (brief.Job, error) {
	definition, err := p.server.engine.GetRunWorkflow(ctx, attempt.Spec.RunID)
	if err != nil {
		return brief.Job{}, err
	}
	return brief.Job{WorkflowID: attempt.Spec.WorkflowID, Workflow: definition.Spec,
		Step: attempt.Spec.StepName, Name: attempt.Spec.JobName}, nil
}

func (p *jobsPort) brief(ctx context.Context, attempt workflow.JobRun[definitions.Job], captured corpus.JobContext) (brief.Job, error) {
	described, err := p.describeWorkflow(ctx, attempt)
	if err != nil {
		return brief.Job{}, err
	}
	caller, err := p.IdentifyJob(ctx, jobIdentity(attempt))
	if err != nil {
		return brief.Job{}, err
	}
	described.Project = p.server.settings.ProjectID
	described.Element, described.Languages = captured.Element, captured.Languages
	described.Spec, described.Grants = attempt.Spec.Job, caller.Grants
	if !captured.Access.ReadsInput() {
		return described, nil
	}
	items, err := p.server.inputsForJob(ctx, attempt, described.Workflow)
	if err != nil {
		return brief.Job{}, err
	}
	for _, item := range items {
		described.Inputs = append(described.Inputs, brief.Input{Name: item.Name, From: inputOriginText(item.Origin)})
	}
	return described, nil
}

func inputOriginText(from api.Origin) string {
	switch {
	case from.Kind == api.FromAction:
		return "the action of step " + from.Step
	case from.Kind == api.FromOutput:
		return fmt.Sprintf("an output of job %s in step %s", from.Job, from.Step)
	case from.Workflow != "":
		return "an event from workflow " + from.Workflow
	}
	return "an event"
}

func actionElement(current workflow.Element, action protocol.Action) workflow.Element {
	if action.ElementType != "" {
		current.Type = action.ElementType
	}
	if action.ElementID != "" {
		current.ID = action.ElementID
	}
	return current
}

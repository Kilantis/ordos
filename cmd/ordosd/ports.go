package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/definitions"
	"code.kilantis.com/ordos/internal/hooks"
	"code.kilantis.com/ordos/internal/objects"
	"code.kilantis.com/ordos/internal/selftest"
	selfteststore "code.kilantis.com/ordos/internal/selftest/store"
	"code.kilantis.com/ordos/internal/settings"
	"code.kilantis.com/ordos/internal/workflow"
	workflowstore "code.kilantis.com/ordos/internal/workflow/store"
)

// enginePort adapts workflow operations to the user API and requests scheduling
// after changes that can make work runnable.
type enginePort struct{ server *server }

func (p *enginePort) CreateRun(ctx context.Context, request workflow.RunRequest) (workflow.Run, error) {
	run, err := p.server.engine.CreateRun(ctx, request)
	if err != nil {
		return workflow.Run{}, err
	}
	p.server.wake()
	return run, nil
}

func (p *enginePort) GetRun(ctx context.Context, id string) (workflow.Run, error) {
	return p.server.engine.GetRun(ctx, id)
}

func (p *enginePort) ListRuns(ctx context.Context, q workflow.RunQuery) (workflow.Page[workflow.Run], error) {
	return p.server.engine.ListRuns(ctx, q)
}

func (p *enginePort) CancelRun(ctx context.Context, id string) error {
	if err := p.server.engine.CancelRun(ctx, id); err != nil {
		return err
	}
	p.server.wake()
	return nil
}

func (p *enginePort) ResumeRun(ctx context.Context, id string) error {
	if err := p.server.engine.ResumeRun(ctx, id); err != nil {
		return err
	}
	p.server.wake()
	return nil
}

func (p *enginePort) PauseRun(ctx context.Context, id string) error {
	return p.server.engine.PauseRun(ctx, id)
}

// ListAttempts omits internal job declarations from the API representation.
func (p *enginePort) ListAttempts(ctx context.Context, q workflow.JobRunQuery) (workflow.Page[api.JobRun], error) {
	page, err := p.server.engine.ListJobRuns(ctx, q)
	if err != nil {
		return workflow.Page[api.JobRun]{}, err
	}
	result := workflow.Page[api.JobRun]{Items: make([]api.JobRun, 0, len(page.Items)), Next: page.Next}
	for _, attempt := range page.Items {
		result.Items = append(result.Items, shownAttempt(attempt))
	}
	return result, nil
}

func shownAttempt(attempt workflow.JobRun[definitions.Job]) api.JobRun {
	return api.JobRun{
		ID:        attempt.ID,
		RunID:     attempt.Spec.RunID,
		StepName:  attempt.Spec.StepName,
		JobName:   attempt.Spec.JobName,
		StepEntry: attempt.Spec.StepEntry,
		Number:    attempt.Spec.Attempt,
		Status:    attempt.Status,
	}
}

func (p *enginePort) ListRunHistory(ctx context.Context, runID string, q workflow.HistoryQuery) (workflow.Page[workflow.HistoryEntry], error) {
	return p.server.engine.ListRunHistory(ctx, runID, q)
}

func (p *enginePort) StopStep(ctx context.Context, runID, step string, grace *time.Duration) error {
	if err := p.server.engine.StopStep(ctx, runID, step, grace); err != nil {
		return err
	}
	p.server.wake()
	return nil
}

func (p *enginePort) PauseWorkflow(ctx context.Context, id string) error {
	return p.server.engine.PauseWorkflow(ctx, id)
}

func (p *enginePort) ResumeWorkflow(ctx context.Context, id string) error {
	if err := p.server.engine.ResumeWorkflow(ctx, id); err != nil {
		return err
	}
	p.server.wake()
	return nil
}

func (p *enginePort) CancelWorkflowRuns(ctx context.Context, workflowID string) error {
	if err := p.server.engine.CancelWorkflowRuns(ctx, workflowID); err != nil {
		return err
	}
	p.server.wake()
	return nil
}

func (p *enginePort) GetStatus(ctx context.Context) (workflow.EngineStatus, error) {
	return p.server.engine.GetStatus(ctx)
}

// projectPort exposes admission controls.
type projectPort struct{ server *server }

// Standby closes admission before stopping active jobs when forced. Runs remain
// so interrupted jobs can restart after resume. Stop failures are collected so one
// failure does not prevent attempts to stop the remaining runs.
func (p *projectPort) Standby(ctx context.Context, force bool) error {
	if err := p.server.engine.Pause(ctx); err != nil {
		return err
	}
	if !force {
		return nil
	}
	q := workflow.RunQuery{Kind: workflow.AllRuns, States: []workflow.RunState{workflow.RunRunning, workflow.RunPaused}, Limit: maxPage}
	var failedRuns []string
	var faults []error
	for {
		page, err := p.server.engine.ListRuns(ctx, q)
		if err != nil {
			return fmt.Errorf("listing active runs: %w", err)
		}
		for _, run := range page.Items {
			// Paused runs can still have jobs to stop with the configured grace.
			if err := p.server.engine.InterruptRun(ctx, run.ID); err != nil {
				failedRuns = append(failedRuns, run.ID)
				faults = append(faults, err)
			}
		}
		if page.Next == "" {
			return stopFailures(failedRuns, faults)
		}
		// Stopped jobs do not immediately end paused runs, so restarting this
		// query without its cursor would keep returning the same page.
		q.Cursor = page.Next
	}
}

// stopFailures identifies incomplete stops without implying that admission
// remained open. ordos pause has already succeeded.
func stopFailures(failedRuns []string, faults []error) error {
	if len(failedRuns) == 0 {
		return nil
	}
	return fmt.Errorf("admission paused; failed to stop runs %s: %w",
		strings.Join(failedRuns, ", "), errors.Join(faults...))
}

// Resume reopens admission with the remaining execution budgets.
func (p *projectPort) Resume(ctx context.Context) error {
	if err := p.server.engine.Resume(ctx); err != nil {
		return err
	}
	p.server.wake()
	return nil
}

// logsPort reads a page from one execution's live or archived log.
type logsPort struct{ server *server }

func (p *logsPort) ReadLog(ctx context.Context, executionID string, q api.LogQuery) (api.LogPage, error) {
	if q.After < 0 || q.Limit < 1 || q.Limit > maxPage {
		return api.LogPage{}, api.Refuse(api.InvalidArgument, "log offset must be nonnegative and limit between 1 and 200")
	}
	attempt, err := p.server.engine.GetJobRun(ctx, executionID)
	if err != nil {
		return api.LogPage{}, err
	}
	return p.server.records(ctx, attempt, q)
}

type triggerCallsPort struct{ receiver *hooks.Receiver }

func (p *triggerCallsPort) ListTriggerCalls(ctx context.Context, q api.TriggerCallQuery) (api.TriggerCallPage, error) {
	page, err := p.receiver.ListReceived(ctx, hooks.ReceivedQuery{Limit: q.Limit, Cursor: q.Cursor, Result: q.Result, Search: q.Search})
	if err != nil {
		return api.TriggerCallPage{}, err
	}
	result := api.TriggerCallPage{Items: make([]api.TriggerCall, 0, len(page.Items)), Next: page.Next}
	for _, received := range page.Items {
		result.Items = append(result.Items, showTriggerCall(received))
	}
	return result, nil
}

func (p *triggerCallsPort) GetTriggerCall(ctx context.Context, id string) (api.TriggerCall, error) {
	received, err := p.receiver.GetReceived(ctx, id)
	if errors.Is(err, hooks.ErrNotFound) {
		return api.TriggerCall{}, api.Refuse(api.NotFound, "trigger call not found")
	}
	if err != nil {
		return api.TriggerCall{}, err
	}
	return showTriggerCall(received), nil
}

// asHeaders adapts retained single header values to the API's list-valued shape.
func asHeaders(headers map[string]string) map[string][]string {
	if len(headers) == 0 {
		return nil
	}
	result := make(map[string][]string, len(headers))
	for name, value := range headers {
		result[name] = []string{value}
	}
	return result
}

func showTriggerCall(received hooks.Received) api.TriggerCall {
	shown := api.TriggerCall{
		ID:        received.ID,
		At:        received.At,
		Endpoint:  received.Endpoint,
		Path:      received.Path,
		Headers:   asHeaders(received.Headers),
		Body:      received.Body,
		Fault:     received.Fault,
		Triggered: make([]api.TriggerOutcome, 0, len(received.Triggered)),
	}
	for _, result := range received.Triggered {
		trigger := api.TriggerOutcome{
			Trigger:  result.Trigger,
			Workflow: result.Workflow,
			Matched:  result.Matched,
			Step:     result.Step,
			Event:    result.Event,
			Run:      result.Run,
			Fault:    result.Fault,
		}
		if result.Element.Type != "" && result.Element.ID != "" {
			trigger.Element = &api.Element{Type: result.Element.Type, ID: result.Element.ID}
		}
		shown.Triggered = append(shown.Triggered, trigger)
	}
	return shown
}

// caPort serves the generated root certificate loaded at startup.
type caPort struct{ server *server }

func (p *caPort) Read(context.Context) ([]byte, bool) {
	ca := p.server.tls.CA
	return ca, len(ca) > 0
}

type healthPort struct{ server *server }

// Components reports availability without exposing component locations or error
// details on the public health route. Probe failures are logged privately.
func (p *healthPort) Components(ctx context.Context) []api.Component {
	components := []api.Component{
		{Name: "db", Up: p.up(ctx, "db", p.server.database.CheckHealth)},
		{Name: "storage", Up: p.up(ctx, "storage", p.server.store.CheckHealth)},
		{Name: settings.Kubernetes, Up: p.up(ctx, settings.Kubernetes, p.server.runner.CheckHealth)},
	}
	if p.server.searchEngine != nil {
		components = append(components, api.Component{Name: "search", Up: p.server.searchEngine.Status().Ready})
	}
	return components
}

func (p *healthPort) up(ctx context.Context, name string, probe func(context.Context) error) bool {
	if err := probe(ctx); err != nil {
		p.server.log.Warn("component health check failed", "component", name, "reason", err)
		return false
	}
	return true
}

// runsPort maps hook requests to runs. It uploads the selected event body as input;
// small bodies are also copied into event content, while large ones retain only
// the artifact key to stay within the engine's event-content limit.
type runsPort struct {
	engine *workflow.Engine[definitions.Job]
	server *server
}

func (p *runsPort) CreateRun(ctx context.Context, request hooks.RunRequest, delivery hooks.Delivery) (string, error) {
	key := payloadNamespace(delivery.Body)
	publish, release, err := p.server.objects.StageFile(ctx, objects.Address{Namespace: key, Key: payloadKey}, bytes.NewReader(delivery.Body), int64(len(delivery.Body)))
	if err != nil {
		return "", fmt.Errorf("storing the trigger's payload: %w", err)
	}
	defer release()
	ctx = workflowstore.WithAdmissionInput(ctx, publish)
	// The hooks package identifies deliveries by key. A retry can carry
	// different bytes, but the first admitted input stays intact.
	spec := workflow.RunRequest{
		WorkflowID: request.Workflow,
		StartStep:  request.Step,
		Element:    workflow.Element{Type: request.Element.Type, ID: request.Element.ID},
		Admission:  &workflow.Admission{Key: delivery.Key, Fingerprint: delivery.Key},
	}
	source := workflow.EventSource{Kind: "hook", ID: delivery.CallID, Path: delivery.Path, Endpoint: request.Endpoint, Trigger: request.Trigger}
	if request.Entries {
		source.Kind = "entries"
	}
	event := workflow.Event{Name: request.Event, Key: key, At: delivery.At, Source: source}
	if len(delivery.Body) <= maxEventContent {
		event.Content = string(delivery.Body)
	}
	spec.Events = []workflow.Event{event}
	run, err := p.engine.CreateRun(ctx, spec)
	if err != nil {
		return "", err
	}
	p.server.wake()
	return run.ID, nil
}

// maxEventContent matches the engine's per-event inline-content limit.
const maxEventContent = 64 << 10

// selftestPort adapts the checker to the API, translating its store's
// conditions into the errors the routes recognize.
type selftestPort struct{ server *server }

func (p *selftestPort) Start(ctx context.Context) (selftest.Report, error) {
	report, err := p.server.checker.Start(ctx)
	if errors.Is(err, selfteststore.ErrCheckRunning) {
		return selftest.Report{}, api.ErrCheckRunning
	}
	return report, err
}

func (p *selftestPort) Latest(ctx context.Context) (selftest.Report, error) {
	report, err := p.server.checker.Latest(ctx)
	if errors.Is(err, selfteststore.ErrNoReport) {
		return selftest.Report{}, api.ErrNoReport
	}
	return report, err
}

package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"time"

	"code.kilantis.com/ordos/internal/api"
	"code.kilantis.com/ordos/internal/definitions"
	definitionsstore "code.kilantis.com/ordos/internal/definitions/store"
	"code.kilantis.com/ordos/internal/elements"
	elementstore "code.kilantis.com/ordos/internal/elements/store"
	"code.kilantis.com/ordos/internal/hooks"
	"code.kilantis.com/ordos/internal/reporting"
	"code.kilantis.com/ordos/internal/workflow"
)

// Element records share the workflow store's prefix: their first migration
// reads its runs.
func elementsSchema() (string, fs.FS, error) { return elementstore.Schema(workflowTablePrefix) }

// openElementTx creates or reopens the record of a new run's element, in the
// run's admission transaction. Runs of the server's own reserved workflows
// have no element record.
func (s *server) openElementTx(ctx context.Context, tx *sql.Tx, runID string) error {
	var start elementstore.RunStart
	var created string
	var reopens, reserved bool
	err := tx.QueryRowContext(ctx, "SELECT r.element_type, r.element_id, r.workflow, r.created_at, coalesce(json_extract(r.workflow_spec, '$.Reopens'), 1), coalesce(w.reserved, 0) FROM "+
		workflowTablePrefix+"workflow_runs r LEFT JOIN "+workflowTablePrefix+"workflows w ON w.id = r.workflow WHERE r.id = ?", runID).
		Scan(&start.Type, &start.ID, &start.Workflow, &created, &reopens, &reserved)
	if err != nil {
		return fmt.Errorf("reading the element of run %s: %w", runID, err)
	}
	if reserved {
		return nil
	}
	if start.At, err = time.Parse(storedTimeLayout, created); err != nil {
		return err
	}
	start.Run, start.Reopens = runID, reopens
	launch, onTrial := ctx.Value(trialLaunchKey{}).(trialLaunch)
	if onTrial != (start.Type == workflow.TrialElementType) {
		return errors.New("trial launch and run element disagree")
	}
	start.Declared = launch.entries
	if err := s.elementRecords.OpenForRunTx(ctx, tx, start); err != nil || !onTrial {
		return err
	}
	return s.prepareTrialTx(ctx, tx, runID, launch)
}

// storedTimeLayout is the layout of times in the workflow store.
const storedTimeLayout = "2006-01-02T15:04:05.000000000Z07:00"

// elementsPort serves the element routes from the element records, the
// reporting read model and the published declarations.
type elementsPort struct {
	server  *server
	reports *reporting.Store
}

func (p *elementsPort) records() *elementstore.Store { return p.server.elementRecords }

func (p *elementsPort) Detail(ctx context.Context, typ, id string) (api.ElementDetail, error) {
	record, err := p.records().Get(ctx, typ, id)
	if err != nil {
		return api.ElementDetail{}, err
	}
	summary, found, err := p.reports.Element(ctx, typ, id)
	if err != nil {
		return api.ElementDetail{}, err
	}
	if !found {
		return api.ElementDetail{}, elements.ErrNotFound
	}
	figures, err := p.reports.ElementFigures(ctx, typ, id)
	if err != nil {
		return api.ElementDetail{}, err
	}
	if summary.FirstRunAt.IsZero() {
		summary.FirstRunAt = record.CreatedAt
	}
	for i := range summary.Active {
		p.server.nameHookOrigin(ctx, summary.Active[i].ID, summary.Active[i].Origin)
	}
	detail := api.ElementDetail{ElementSummary: summary, StatusChangedAt: record.StatusChangedAt, StatusNote: record.StatusNote, Arms: record.Arms,
		Tokens: figures.Tokens, ComputeSeconds: figures.ComputeSeconds, Counters: []api.Counter{}}
	by := record.StatusBy
	detail.StatusBy = &by
	if record.Status == elements.Closed {
		detail.ClosedAt = record.StatusChangedAt
	}
	declaration, err := p.server.elementDeclaration(ctx, typ, id)
	if err != nil {
		return api.ElementDetail{}, err
	}
	for _, counter := range declaration.Counters {
		shown := api.Counter{Key: counter.Key, Title: counter.Title, Mode: counter.Mode, Unit: counter.Unit}
		values := figures.Counts
		if counter.Mode == "last" {
			values = figures.Values
		}
		shown.Value = values[counter.Key]
		detail.Counters = append(detail.Counters, shown)
	}
	return detail, nil
}

// A trial keeps its draft's sections and counters across publications.
func (s *server) elementDeclaration(ctx context.Context, typ, id string) (definitions.ElementDeclaration, error) {
	if typ != workflow.TrialElementType {
		declared, err := s.elementDeclarations(ctx)
		return declared[typ], err
	}
	var declaration definitions.ElementDeclaration
	run, err := s.engine.GetRun(ctx, id)
	if err != nil {
		return declaration, err
	}
	if run.Spec.Trial == nil {
		return declaration, elements.ErrNotFound
	}
	if data := run.Spec.Trial.Declaration; len(data) > 0 {
		err = json.Unmarshal(data, &declaration)
	}
	return declaration, err
}

func (p *elementsPort) Describe(ctx context.Context, typ, id string, title, link *string) (api.ElementDetail, error) {
	if _, err := p.records().Describe(ctx, typ, id, title, link); err != nil {
		return api.ElementDetail{}, err
	}
	return p.Detail(ctx, typ, id)
}

func (p *elementsPort) SetStatus(ctx context.Context, typ, id string, status elements.Status, author elements.Author, note string) (api.ElementDetail, error) {
	if _, err := p.records().SetStatus(ctx, typ, id, status, author, note, time.Now()); err != nil {
		return api.ElementDetail{}, err
	}
	return p.Detail(ctx, typ, id)
}

func (p *elementsPort) Statuses(ctx context.Context, typ, id string) ([]elements.StatusChange, error) {
	return p.records().Statuses(ctx, typ, id)
}

func (p *elementsPort) Entries(ctx context.Context, typ, id string) (api.EntryList, error) {
	entries, err := p.records().Entries(ctx, typ, id)
	if err != nil {
		return api.EntryList{}, err
	}
	declaration, err := p.server.elementDeclaration(ctx, typ, id)
	if err != nil {
		return api.EntryList{}, err
	}
	triggers, err := p.server.entriesTriggers(ctx, typ)
	if err != nil {
		return api.EntryList{}, err
	}
	list := api.EntryList{Sections: []api.EntrySection{}, Entries: make([]api.EntryView, 0, len(entries))}
	for _, section := range declaration.Sections {
		list.Sections = append(list.Sections, api.EntrySection{Key: section.Key, Title: section.Title, Watchers: watchers(triggers, func(t elements.Trigger) bool { return t.Section == section.Key })})
	}
	for _, entry := range entries {
		list.Entries = append(list.Entries, entryView(entry, triggers))
	}
	return list, nil
}

func entryView(entry elements.Entry, triggers []elements.Trigger) api.EntryView {
	view := api.EntryView{Entry: entry, Version: entry.Version(), Watchers: watchers(triggers, func(t elements.Trigger) bool { return t.Entry != "" && t.Entry == entry.Key })}
	if len(view.Watchers) == 0 {
		view.Watchers = nil
	}
	return view
}

// watchers describes the triggers selected chooses.
func watchers(triggers []elements.Trigger, selected func(elements.Trigger) bool) []api.Watcher {
	result := []api.Watcher{}
	for _, trigger := range triggers {
		if !selected(trigger) {
			continue
		}
		watcher := api.Watcher{Trigger: trigger.Name, On: string(trigger.On), Workflows: []string{}}
		for _, subscriber := range trigger.Subscribers {
			watcher.Workflows = append(watcher.Workflows, subscriber.Workflow)
		}
		result = append(result, watcher)
	}
	return result
}

func (p *elementsPort) PutEntry(ctx context.Context, typ, id, key string, write elements.EntryWrite, author elements.Author) (api.EntryView, error) {
	entry, err := p.records().PutEntry(ctx, typ, id, key, write, author, time.Now())
	if err != nil {
		return api.EntryView{}, err
	}
	p.server.deliverElementEvents(ctx)
	triggers, err := p.server.entriesTriggers(ctx, typ)
	if err != nil {
		return api.EntryView{}, err
	}
	view := entryView(entry, triggers)
	declaration, err := p.server.elementDeclaration(ctx, typ, id)
	if err != nil {
		return api.EntryView{}, err
	}
	if entry.Section != "" && !declaration.DeclaresSection(entry.Section) {
		view.Warnings = append(view.Warnings, fmt.Sprintf("element type %s declares no section %s; the entry appears under Other", typ, entry.Section))
	}
	return view, nil
}

func (p *elementsPort) DeleteEntry(ctx context.Context, typ, id, key string, author elements.Author) error {
	if err := p.records().DeleteEntry(ctx, typ, id, key, author, time.Now()); err != nil {
		return err
	}
	p.server.deliverElementEvents(ctx)
	return nil
}

func (p *elementsPort) DecideEntry(ctx context.Context, typ, id, key string, approve bool, comment, expectedVersion string, author elements.Author) (api.EntryView, error) {
	entry, err := p.records().DecideEntry(ctx, typ, id, key, approve, comment, expectedVersion, author, time.Now())
	if err != nil {
		return api.EntryView{}, err
	}
	p.server.deliverElementEvents(ctx)
	triggers, err := p.server.entriesTriggers(ctx, typ)
	if err != nil {
		return api.EntryView{}, err
	}
	return entryView(entry, triggers), nil
}

func (p *elementsPort) EntryHistory(ctx context.Context, typ, id, key string) ([]elements.EntryChange, error) {
	return p.records().EntryHistory(ctx, typ, id, key)
}

func (p *elementsPort) Runs(ctx context.Context, typ, id, after string, limit int) (reporting.ElementRunPage, error) {
	if _, err := p.records().Get(ctx, typ, id); err != nil {
		return reporting.ElementRunPage{}, err
	}
	page, err := p.reports.ElementRuns(ctx, typ, id, after, limit)
	if err != nil {
		return page, err
	}
	for i := range page.Runs {
		p.server.nameHookOrigin(ctx, page.Runs[i].ID, page.Runs[i].Origin)
	}
	return page, nil
}

func (p *elementsPort) Statistics(ctx context.Context, typ, id string) (reporting.ElementStatistics, error) {
	if _, err := p.records().Get(ctx, typ, id); err != nil {
		return reporting.ElementStatistics{}, err
	}
	return p.reports.ElementStatistics(ctx, typ, id)
}

func (p *elementsPort) JobElement(ctx context.Context, executionID string) (api.JobElement, error) {
	attempt, err := p.server.workflows.GetJobRun(ctx, executionID)
	if err != nil {
		return api.JobElement{}, err
	}
	if attempt.Status.State.IsTerminal() {
		return api.JobElement{}, api.Refuse(api.Forbidden, "the job has ended")
	}
	grants := attempt.Spec.Job.Access
	return api.JobElement{
		Type: attempt.Spec.Element.Type, ID: attempt.Spec.Element.ID,
		Author:       elements.RunAuthor(attempt.Spec.RunID, attempt.Spec.WorkflowID, attempt.Spec.JobName),
		ReadEntries:  grants.ReadsEntries(),
		WriteEntries: grants.Write.Entries,
		WriteElement: grants.Write.Element,
	}, nil
}

// nameHookOrigin names the endpoint and trigger of a hook origin recorded
// before run inputs named them, from the webhook call that admitted the run.
func (s *server) nameHookOrigin(ctx context.Context, runID string, origin *reporting.RunOrigin) {
	if origin == nil || origin.Kind != "hook" || origin.Call == "" || s.receiver == nil {
		return
	}
	call, err := s.receiver.GetReceived(ctx, origin.Call)
	if err != nil {
		origin.Endpoint = origin.Path
		return
	}
	origin.Endpoint = call.Endpoint
	for _, triggered := range call.Triggered {
		if triggered.Run == runID {
			origin.Trigger = triggered.Trigger
			break
		}
	}
	snapshot, err := s.definitionsStore.SnapshotForHookPath(ctx, call.Endpoint)
	if err == nil {
		for _, endpoint := range snapshot.Endpoints {
			if endpoint.Definition.Path == call.Endpoint {
				origin.Endpoint = endpoint.ID
			}
		}
	}
}

// deliverElementEvents delivers the entry changes their trigger definitions
// must receive, as webhook calls: each call is recorded with the result of
// each trigger. A call is attempted again only after a transient failure, at
// growing intervals, until maxCallAge after the change.
func (s *server) deliverElementEvents(ctx context.Context) {
	if s.elementRecords == nil || s.receiver == nil {
		return
	}
	s.entriesDue.Store(true)
	for s.entriesDue.Load() && s.entriesDelivery.TryLock() {
		s.entriesDue.Store(false)
		s.deliverEntryCalls(ctx)
		s.entriesDelivery.Unlock()
	}
}

// maxCallAge bounds the retries of an entry change's delivery.
const maxCallAge = 24 * time.Hour

func (s *server) deliverEntryCalls(ctx context.Context) {
	calls, err := s.elementRecords.DueCalls(ctx, time.Now(), 100)
	if err != nil {
		s.log.Error("reading entry changes to deliver failed", "reason", err)
		return
	}
	if len(calls) == 0 {
		return
	}
	endpoints, err := s.entriesEndpoints(ctx)
	if err != nil {
		s.log.Error("reading entries trigger definitions failed", "reason", err)
		return
	}
	for _, call := range calls {
		retry, err := s.deliverEntryCall(ctx, endpoints, call)
		if err != nil {
			s.log.Error("delivering an entry change failed", "call", call.ID, "endpoint", call.Endpoint,
				"element", call.ElementType+"/"+call.ElementID, "attempt", call.Attempts+1, "retry", retry, "reason", err)
		}
		if retry && time.Since(call.At) < maxCallAge {
			err = s.elementRecords.RetryCall(ctx, call.ID, time.Now().Add(retryDelay(call.Attempts)))
		} else {
			err = s.elementRecords.CallReceived(ctx, call.ID)
		}
		if err != nil {
			s.log.Error("recording an entry change delivery failed", "call", call.ID, "reason", err)
		}
	}
}

// retryDelay doubles from one minute up to one hour.
func retryDelay(attempts int) time.Duration {
	return min(time.Minute<<min(attempts, 6), time.Hour)
}

// entriesEndpoints compiles the published entries trigger definitions, by
// ID, or keeps the refusal of one that does not compile.
func (s *server) entriesEndpoints(ctx context.Context) (map[string]compiledEntries, error) {
	var definitions []definitions.HookEndpoint
	var subscriptions []definitionsstore.EntriesSubscription
	err := s.database.Read(ctx, func(tx *sql.Tx) (err error) {
		definitions, subscriptions, err = s.definitionsStore.EntriesTriggersTx(ctx, tx)
		return err
	})
	if err != nil {
		return nil, err
	}
	subscribers := func(endpoint, trigger string) []hooks.Subscription {
		var found []hooks.Subscription
		for _, subscription := range subscriptions {
			if subscription.Endpoint == endpoint && subscription.Trigger == trigger {
				found = append(found, hooks.Subscription{Workflow: subscription.Workflow, Step: subscription.Step})
			}
		}
		return found
	}
	compiled := make(map[string]compiledEntries, len(definitions))
	for _, definition := range definitions {
		endpoint, err := hooks.CompileEntries(definition.ID, definition.Definition.Triggers, subscribers)
		compiled[definition.ID] = compiledEntries{endpoint: endpoint, err: err}
	}
	return compiled, nil
}

type compiledEntries struct {
	endpoint *hooks.EntriesEndpoint
	err      error
}

// deliverEntryCall delivers one call. A definition removed or failing to
// compile since the change records the call with that fault.
func (s *server) deliverEntryCall(ctx context.Context, endpoints map[string]compiledEntries, call elementstore.TriggerCall) (retry bool, err error) {
	received := hooks.EntriesCall{
		ID: call.ID, Endpoint: call.Endpoint, Element: hooks.Element{Type: call.ElementType, ID: call.ElementID},
		Body: call.Body, Fired: call.Fired, At: call.At,
	}
	compiled, found := endpoints[call.Endpoint]
	if !found || compiled.err != nil {
		fault := "the trigger definition no longer exists"
		if found {
			fault = "the trigger definition does not compile: " + compiled.err.Error()
		}
		if err := s.receiver.RefuseEntries(ctx, received, fault); err != nil {
			return true, err
		}
		return false, errors.New(fault)
	}
	_, retry, err = s.receiver.ReceiveEntries(ctx, compiled.endpoint, received, transientRunFailure)
	return retry, err
}

// transientRunFailure reports whether another attempt may admit a run that
// failed: a refusal, such as a workflow no longer published, stays refused.
func transientRunFailure(err error) bool {
	var refusal *workflow.Refusal
	return !errors.As(err, &refusal) && !errors.Is(err, workflow.ErrAdmissionConflict)
}

package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/elements"
	"code.kilantis.com/ordos/internal/reporting"
	"github.com/danielgtaylor/huma/v2"
)

// Elements reads and changes element records and their entries.
type Elements interface {
	Detail(ctx context.Context, typ, id string) (ElementDetail, error)
	// Describe sets the title, the link or both; nil leaves a field as it is
	// and empty clears it.
	Describe(ctx context.Context, typ, id string, title, link *string) (ElementDetail, error)
	SetStatus(ctx context.Context, typ, id string, status elements.Status, author elements.Author, note string) (ElementDetail, error)
	Statuses(ctx context.Context, typ, id string) ([]elements.StatusChange, error)
	Entries(ctx context.Context, typ, id string) (EntryList, error)
	PutEntry(ctx context.Context, typ, id, key string, write elements.EntryWrite, author elements.Author) (EntryView, error)
	DeleteEntry(ctx context.Context, typ, id, key string, author elements.Author) error
	DecideEntry(ctx context.Context, typ, id, key string, approve bool, comment, expectedVersion string, author elements.Author) (EntryView, error)
	EntryHistory(ctx context.Context, typ, id, key string) ([]elements.EntryChange, error)
	Runs(ctx context.Context, typ, id, after string, limit int) (reporting.ElementRunPage, error)
	Statistics(ctx context.Context, typ, id string) (reporting.ElementStatistics, error)
	// JobElement returns the element of a job's run, the job as an author,
	// and the element grants it declares. A job that has ended is refused.
	JobElement(ctx context.Context, executionID string) (JobElement, error)
}

// JobElement is what a job may do on its run's element.
type JobElement struct {
	Type, ID                                string
	Author                                  elements.Author
	ReadEntries, WriteEntries, WriteElement bool
}

// ElementDetail is an element's summary with its status, figures and
// declared counters.
type ElementDetail struct {
	reporting.ElementSummary
	StatusChangedAt time.Time         `json:"statusChangedAt"`
	StatusBy        *elements.Author  `json:"statusBy,omitempty"`
	StatusNote      string            `json:"statusNote,omitempty"`
	Arms            map[string]string `json:"arms,omitempty" doc:"Arm its runs take in each experiment they entered, by experiment."`
	ClosedAt        time.Time         `json:"closedAt,omitzero" doc:"For a closed element: when it closed."`
	Tokens          string            `json:"tokens" doc:"Total of non-overlapping token quantities, as an exact decimal integer."`
	ComputeSeconds  int64             `json:"computeSeconds" doc:"Sum of the durations of its completed job attempts."`
	Counters        []Counter         `json:"counters" doc:"Counters its type declares, in declaration order."`
}

// Counter is a counter an element type declares, with the element's value.
type Counter struct {
	Key   string `json:"key"`
	Title string `json:"title"`
	Mode  string `json:"mode" enum:"sum,last"`
	Unit  string `json:"unit,omitempty"`
	Value string `json:"value,omitempty" doc:"The sum of its count reports, or its latest value report; absent before any report."`
}

// Watcher is an entries trigger watching a section or an entry.
type Watcher struct {
	Trigger   string   `json:"trigger"`
	On        string   `json:"on" enum:"all-done,any-failed,changed"`
	Workflows []string `json:"workflows" doc:"Workflows the trigger starts."`
}

// EntryView is an entry with the entries triggers watching it by key.
type EntryView struct {
	elements.Entry
	Version  string    `json:"version"`
	Watchers []Watcher `json:"watchers,omitempty"`
	// Warnings name what the write's element type does not declare.
	Warnings []string `json:"warnings,omitempty" doc:"Accepted names the element type does not declare, such as a section."`
}

// EntrySection is a section an element type declares.
type EntrySection struct {
	Key      string    `json:"key"`
	Title    string    `json:"title"`
	Watchers []Watcher `json:"watchers"`
}

// EntryList is an element's tracking.
type EntryList struct {
	Sections []EntrySection `json:"sections" doc:"Sections the element type declares, in declaration order; entries outside them appear under Other."`
	Entries  []EntryView    `json:"entries"`
}

// Clearable is a field of a partial update: absent leaves it as it is, null
// or empty text clears it.
type Clearable struct {
	Set   bool
	Value string
}

func (c Clearable) IsZero() bool { return !c.Set }

func (c *Clearable) UnmarshalJSON(data []byte) error {
	c.Set, c.Value = true, ""
	if string(data) == "null" {
		return nil
	}
	return json.Unmarshal(data, &c.Value)
}

func (c Clearable) MarshalJSON() ([]byte, error) {
	if c.Value == "" {
		return []byte("null"), nil
	}
	return json.Marshal(c.Value)
}

func (Clearable) Schema(huma.Registry) *huma.Schema {
	return &huma.Schema{Type: huma.TypeString, Nullable: true}
}

func (c Clearable) pointer() *string {
	if !c.Set {
		return nil
	}
	return &c.Value
}

// EntryPut is the body of an entry put. A new entry requires a title.
type EntryPut struct {
	Title   Clearable `json:"title,omitzero" doc:"Required to create the entry; an entry keeps a title."`
	Section Clearable `json:"section,omitzero" doc:"Section key: lowercase letters, digits and single hyphens."`
	State   Clearable `json:"state,omitzero" doc:"open, done, failed or cancelled; null for plain information."`
	Who     Clearable `json:"who,omitzero" doc:"person or ordos: who must act on an open entry."`
	Link    Clearable `json:"link,omitzero" doc:"http or https address."`
	Detail  Clearable `json:"detail,omitzero" doc:"Short text shown beside the title."`
}

func (p EntryPut) write() elements.EntryWrite {
	return elements.EntryWrite{Title: p.Title.pointer(), Section: p.Section.pointer(), State: p.State.pointer(), Who: p.Who.pointer(), Link: p.Link.pointer(), Detail: p.Detail.pointer()}
}

// ElementPatch sets an element's title or link; an omitted field is left
// as it is and empty text clears it.
type ElementPatch struct {
	Title *string `json:"title,omitempty" maxLength:"300"`
	Link  *string `json:"link,omitempty" maxLength:"2048" doc:"http or https address."`
}

// StatusNote explains a status change.
type StatusNote struct {
	Note string `json:"note,omitempty" maxLength:"500"`
}

// Decision explains an approval or refusal. The comment replaces the
// entry's detail, which is cleared without one.
type Decision struct {
	ExpectedVersion string `json:"expectedVersion,omitempty" minLength:"1" doc:"version of the entry the person read; the decision is refused if the entry changed since."`
	Comment         string `json:"comment,omitempty" maxLength:"500"`
}

type elementOutput struct{ Body ElementDetail }
type elementPatchInput struct {
	ElementPathInput
	Body ElementPatch
}
type elementStatusInput struct {
	ElementPathInput
	Body *StatusNote
}
type statusChangesOutput struct {
	Body struct {
		Items []elements.StatusChange `json:"items" doc:"Newest first."`
	}
}
type entryListOutput struct{ Body EntryList }
type entryKeyInput struct {
	ElementPathInput
	Key string `path:"key"`
}
type entryPutInput struct {
	ElementPathInput
	Key  string `path:"key"`
	Body EntryPut
}
type entryDecisionInput struct {
	ElementPathInput
	Key  string `path:"key"`
	Body *Decision
}
type entryOutput struct{ Body EntryView }
type entryHistoryOutput struct {
	Body struct {
		Items []elements.EntryChange `json:"items" doc:"Newest first, including the deletion."`
	}
}
type elementRunsInput struct {
	ElementPathInput
	Limit  int    `query:"limit" default:"100" minimum:"1" maximum:"200"`
	Cursor string `query:"cursor"`
}
type elementRunsOutput struct{ Body reporting.ElementRunPage }
type elementStatisticsOutput struct{ Body reporting.ElementStatistics }

func (s *Server) mountElements(group huma.API) {
	if s.opts.Elements == nil {
		return
	}
	path := "/elements/{type}/{id}"
	mount(group, access.ElementsGet, huma.Operation{OperationID: "read-element", Summary: "Read an element",
		Description: "Its record, figures, active runs and declared counters. The memory and files its runs changed are under /contexts/{type}/{id}.",
		Method:      http.MethodGet, Path: path, Errors: refusals}, s.readElement)
	mount(group, access.ElementsUpdate, huma.Operation{OperationID: "update-element", Summary: "Set an element's title or link",
		Description: "An omitted field is left as it is; empty text clears it. Links accept http and https addresses only.",
		Method:      http.MethodPatch, Path: path, Errors: refusals}, s.updateElement)
	mount(group, access.ElementsClose, huma.Operation{OperationID: "close-element", Summary: "Close an element",
		Description: "Records the author, time and optional note. Closing stops no run and changes no entry; closing a closed element changes nothing.",
		Method:      http.MethodPost, Path: path + ":close", Errors: refusals}, s.closeElement)
	mount(group, access.ElementsOpen, huma.Operation{OperationID: "open-element", Summary: "Reopen an element",
		Description: "Records the author, time and optional note; reopening an open element changes nothing.",
		Method:      http.MethodPost, Path: path + ":open", Errors: refusals}, s.openElement)
	mount(group, access.ElementsGet, huma.Operation{OperationID: "list-element-statuses", Summary: "Read an element's status history",
		Method: http.MethodGet, Path: path + "/statuses", Errors: refusals}, s.listElementStatuses)
	mount(group, access.ElementsEntriesList, huma.Operation{OperationID: "list-element-entries", Summary: "Read an element's tracking",
		Description: "The sections its type declares, with the entries triggers watching each, and its entries in creation order.",
		Method:      http.MethodGet, Path: path + "/entries", Errors: refusals}, s.listElementEntries)
	mount(group, access.ElementsEntriesUpdate, huma.Operation{OperationID: "put-element-entry", Summary: "Create or change an entry",
		Description: "Creating an entry requires a title. On an existing entry, only the fields present change; null clears one. A write naming a section the element type does not declare succeeds with a warning.",
		Method:      http.MethodPut, Path: path + "/entries/{key}", Errors: refusals}, s.putElementEntry)
	mount(group, access.ElementsEntriesDelete, huma.Operation{OperationID: "delete-element-entry", Summary: "Delete an entry",
		Description: "Its history keeps the deletion.", Method: http.MethodDelete, Path: path + "/entries/{key}", DefaultStatus: http.StatusNoContent, Errors: refusals}, s.deleteElementEntry)
	mount(group, access.ElementsEntriesApprove, huma.Operation{OperationID: "approve-element-entry", Summary: "Approve an entry awaiting a person",
		Description: "Only an open entry awaiting a person; it becomes done. The comment replaces its detail, which is cleared without one.",
		Method:      http.MethodPost, Path: path + "/entries/{key}:approve", Errors: refusals}, s.approveElementEntry)
	mount(group, access.ElementsEntriesApprove, huma.Operation{OperationID: "refuse-element-entry", Summary: "Refuse an entry awaiting a person",
		Description: "Only an open entry awaiting a person; it becomes failed. The comment replaces its detail, which is cleared without one.",
		Method:      http.MethodPost, Path: path + "/entries/{key}:refuse", Errors: refusals}, s.refuseElementEntry)
	mount(group, access.ElementsEntriesList, huma.Operation{OperationID: "list-element-entry-history", Summary: "Read an entry's history",
		Method: http.MethodGet, Path: path + "/entries/{key}/history", Errors: refusals}, s.listEntryHistory)
	mount(group, access.RunsList, huma.Operation{OperationID: "list-element-runs", Summary: "List an element's runs",
		Description: "Newest first, each with its concurrency group, costs and origin.",
		Method:      http.MethodGet, Path: path + "/runs", Errors: refusals}, s.listElementRuns)
	mount(group, access.StatisticsUsageGet, huma.Operation{OperationID: "read-element-statistics", Summary: "Read an element's statistics",
		Description: "Costs and tokens by workflow and by model, compute time by workflow, step durations, every counter in both modes, and runs by state.",
		Method:      http.MethodGet, Path: path + "/statistics", Errors: refusals}, s.readElementStatistics)
}

func elementAuthor(ctx context.Context) elements.Author {
	caller, _ := CallerOf(ctx)
	if caller.Proof == access.ByJobToken {
		return elements.RunAuthor(caller.Job.Run, caller.Job.Workflow, caller.Job.Name)
	}
	return elements.PersonAuthor(caller.ID)
}

func (s *Server) elementsError(ctx context.Context, operation string, err error) error {
	var invalid *elements.InvalidError
	switch {
	case errors.As(err, &invalid):
		return Refuse(InvalidArgument, invalid.Error(), WithFieldViolations(FieldViolation{Field: invalid.Field, Description: invalid.Problem}))
	case errors.Is(err, elements.ErrNotFound):
		return Refuse(NotFound, "element not found")
	case errors.Is(err, elements.ErrEntryNotFound):
		return Refuse(NotFound, "entry not found")
	case errors.Is(err, elements.ErrEntryChanged), errors.Is(err, elements.ErrNotAwaitingPerson), errors.Is(err, elements.ErrTooManyEntries):
		return Refuse(Conflict, err.Error())
	}
	return translateError(ctx, s.opts.Log, operation, err)
}

func (s *Server) readElement(ctx context.Context, in *ElementPathInput) (*elementOutput, error) {
	detail, err := s.opts.Elements.Detail(ctx, in.Type, in.ID)
	if err != nil {
		return nil, s.elementsError(ctx, "read element", err)
	}
	return &elementOutput{Body: detail}, nil
}

func (s *Server) updateElement(ctx context.Context, in *elementPatchInput) (*elementOutput, error) {
	detail, err := s.opts.Elements.Describe(ctx, in.Type, in.ID, in.Body.Title, in.Body.Link)
	if err != nil {
		return nil, s.elementsError(ctx, "update element", err)
	}
	return &elementOutput{Body: detail}, nil
}

func (s *Server) closeElement(ctx context.Context, in *elementStatusInput) (*elementOutput, error) {
	return s.setElementStatus(ctx, in, elements.Closed)
}

func (s *Server) openElement(ctx context.Context, in *elementStatusInput) (*elementOutput, error) {
	return s.setElementStatus(ctx, in, elements.Open)
}

func (s *Server) setElementStatus(ctx context.Context, in *elementStatusInput, status elements.Status) (*elementOutput, error) {
	var note string
	if in.Body != nil {
		note = in.Body.Note
	}
	detail, err := s.opts.Elements.SetStatus(ctx, in.Type, in.ID, status, elementAuthor(ctx), note)
	if err != nil {
		return nil, s.elementsError(ctx, "change element status", err)
	}
	return &elementOutput{Body: detail}, nil
}

func (s *Server) listElementStatuses(ctx context.Context, in *ElementPathInput) (*statusChangesOutput, error) {
	items, err := s.opts.Elements.Statuses(ctx, in.Type, in.ID)
	if err != nil {
		return nil, s.elementsError(ctx, "read element statuses", err)
	}
	out := &statusChangesOutput{}
	out.Body.Items = items
	return out, nil
}

func (s *Server) listElementEntries(ctx context.Context, in *ElementPathInput) (*entryListOutput, error) {
	list, err := s.opts.Elements.Entries(ctx, in.Type, in.ID)
	if err != nil {
		return nil, s.elementsError(ctx, "read element entries", err)
	}
	return &entryListOutput{Body: list}, nil
}

func (s *Server) putElementEntry(ctx context.Context, in *entryPutInput) (*entryOutput, error) {
	entry, err := s.opts.Elements.PutEntry(ctx, in.Type, in.ID, in.Key, in.Body.write(), elementAuthor(ctx))
	if err != nil {
		return nil, s.elementsError(ctx, "write entry", err)
	}
	return &entryOutput{Body: entry}, nil
}

func (s *Server) deleteElementEntry(ctx context.Context, in *entryKeyInput) (*emptyResponse, error) {
	if err := s.opts.Elements.DeleteEntry(ctx, in.Type, in.ID, in.Key, elementAuthor(ctx)); err != nil {
		return nil, s.elementsError(ctx, "delete entry", err)
	}
	return &emptyResponse{}, nil
}

func (s *Server) approveElementEntry(ctx context.Context, in *entryDecisionInput) (*entryOutput, error) {
	return s.decideElementEntry(ctx, in, true)
}

func (s *Server) refuseElementEntry(ctx context.Context, in *entryDecisionInput) (*entryOutput, error) {
	return s.decideElementEntry(ctx, in, false)
}

func (s *Server) decideElementEntry(ctx context.Context, in *entryDecisionInput, approve bool) (*entryOutput, error) {
	var comment, expectedVersion string
	if in.Body != nil {
		comment, expectedVersion = in.Body.Comment, in.Body.ExpectedVersion
	}
	entry, err := s.opts.Elements.DecideEntry(ctx, in.Type, in.ID, in.Key, approve, comment, expectedVersion, elementAuthor(ctx))
	if err != nil {
		return nil, s.elementsError(ctx, "decide entry", err)
	}
	return &entryOutput{Body: entry}, nil
}

func (s *Server) listEntryHistory(ctx context.Context, in *entryKeyInput) (*entryHistoryOutput, error) {
	items, err := s.opts.Elements.EntryHistory(ctx, in.Type, in.ID, in.Key)
	if err != nil {
		return nil, s.elementsError(ctx, "read entry history", err)
	}
	out := &entryHistoryOutput{}
	out.Body.Items = items
	return out, nil
}

func (s *Server) listElementRuns(ctx context.Context, in *elementRunsInput) (*elementRunsOutput, error) {
	key := "element-runs:" + string(mustMarshal([]string{in.Type, in.ID}))
	after, err := decodeCursor(in.Cursor, key)
	if err != nil {
		return nil, err
	}
	page, err := s.opts.Elements.Runs(ctx, in.Type, in.ID, after, in.Limit)
	if err != nil {
		return nil, s.elementsError(ctx, "list element runs", err)
	}
	page.Next = encodeCursor(key, page.Next)
	return &elementRunsOutput{Body: page}, nil
}

func (s *Server) readElementStatistics(ctx context.Context, in *ElementPathInput) (*elementStatisticsOutput, error) {
	stats, err := s.opts.Elements.Statistics(ctx, in.Type, in.ID)
	if err != nil {
		return nil, s.elementsError(ctx, "read element statistics", err)
	}
	return &elementStatisticsOutput{Body: stats}, nil
}

func mustMarshal(value any) []byte {
	data, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return data
}

// Job routes act on the element of the job's run only.

type jobEntryKeyInput struct {
	JobRunID string `path:"jobRun"`
	Key      string `path:"key"`
}
type jobEntryPutInput struct {
	JobRunID string `path:"jobRun"`
	Key      string `path:"key"`
	Body     EntryPut
}
type jobElementPatchInput struct {
	JobRunID string `path:"jobRun"`
	Body     ElementPatch
}
type jobElementStatusInput struct {
	JobRunID string `path:"jobRun"`
	Body     *StatusNote
}

func (s *Server) mountWorkerElements(group huma.API) {
	if s.opts.Elements == nil {
		return
	}
	huma.Register(group, huma.Operation{OperationID: "job-update-element", Summary: "Set the run's element title or link",
		Description: "Requires access.write.element. An omitted field is left as it is; empty text clears it.",
		Method:      http.MethodPatch, Path: "/{jobRun}/element", Errors: refusals}, s.updateJobElement)
	huma.Register(group, huma.Operation{OperationID: "job-close-element", Summary: "Close the run's element",
		Description: "Requires access.write.element.", Method: http.MethodPost, Path: "/{jobRun}/element:close", Errors: refusals}, s.closeJobElement)
	huma.Register(group, huma.Operation{OperationID: "job-open-element", Summary: "Reopen the run's element",
		Description: "Requires access.write.element.", Method: http.MethodPost, Path: "/{jobRun}/element:open", Errors: refusals}, s.openJobElement)
	huma.Register(group, huma.Operation{OperationID: "job-list-entries", Summary: "Read the run's element entries",
		Description: "Requires access.read.entries.", Method: http.MethodGet, Path: "/{jobRun}/entries", Errors: refusals}, s.listJobEntries)
	huma.Register(group, huma.Operation{OperationID: "job-put-entry", Summary: "Create or change an entry of the run's element",
		Description: "Requires access.write.entries. Creating an entry requires a title; on an existing entry, only the fields present change and null clears one.",
		Method:      http.MethodPut, Path: "/{jobRun}/entries/{key}", Errors: refusals}, s.putJobEntry)
	huma.Register(group, huma.Operation{OperationID: "job-delete-entry", Summary: "Delete an entry of the run's element",
		Description: "Requires access.write.entries.", Method: http.MethodDelete, Path: "/{jobRun}/entries/{key}", DefaultStatus: http.StatusNoContent, Errors: refusals}, s.deleteJobEntry)
}

// jobElement authorizes the calling job for the grant allowed selects.
func (s *Server) jobElement(ctx context.Context, grant string, allowed func(JobElement) bool) (JobElement, error) {
	job, ok := JobOf(ctx)
	if !ok {
		return JobElement{}, Refuse(Forbidden, "a job is required")
	}
	element, err := s.opts.Elements.JobElement(ctx, job.Execution)
	if err != nil {
		return JobElement{}, s.elementsError(ctx, "authorize the job", err)
	}
	if !allowed(element) {
		return JobElement{}, Refuse(Forbidden, "this job does not declare "+grant)
	}
	return element, nil
}

func writesElement(j JobElement) bool { return j.WriteElement }
func readsEntries(j JobElement) bool  { return j.ReadEntries }
func writesEntries(j JobElement) bool { return j.WriteEntries }

func (s *Server) updateJobElement(ctx context.Context, in *jobElementPatchInput) (*emptyResponse, error) {
	element, err := s.jobElement(ctx, "access.write.element", writesElement)
	if err != nil {
		return nil, err
	}
	if _, err := s.opts.Elements.Describe(ctx, element.Type, element.ID, in.Body.Title, in.Body.Link); err != nil {
		return nil, s.elementsError(ctx, "update element", err)
	}
	return &emptyResponse{}, nil
}

func (s *Server) closeJobElement(ctx context.Context, in *jobElementStatusInput) (*emptyResponse, error) {
	return s.setJobElementStatus(ctx, in, elements.Closed)
}

func (s *Server) openJobElement(ctx context.Context, in *jobElementStatusInput) (*emptyResponse, error) {
	return s.setJobElementStatus(ctx, in, elements.Open)
}

func (s *Server) setJobElementStatus(ctx context.Context, in *jobElementStatusInput, status elements.Status) (*emptyResponse, error) {
	element, err := s.jobElement(ctx, "access.write.element", writesElement)
	if err != nil {
		return nil, err
	}
	var note string
	if in.Body != nil {
		note = in.Body.Note
	}
	if _, err := s.opts.Elements.SetStatus(ctx, element.Type, element.ID, status, element.Author, note); err != nil {
		return nil, s.elementsError(ctx, "change element status", err)
	}
	return &emptyResponse{}, nil
}

func (s *Server) listJobEntries(ctx context.Context, _ *JobRunInput) (*entryListOutput, error) {
	element, err := s.jobElement(ctx, "access.read.entries", readsEntries)
	if err != nil {
		return nil, err
	}
	list, err := s.opts.Elements.Entries(ctx, element.Type, element.ID)
	if err != nil {
		return nil, s.elementsError(ctx, "read element entries", err)
	}
	return &entryListOutput{Body: list}, nil
}

func (s *Server) putJobEntry(ctx context.Context, in *jobEntryPutInput) (*entryOutput, error) {
	element, err := s.jobElement(ctx, "access.write.entries", writesEntries)
	if err != nil {
		return nil, err
	}
	entry, err := s.opts.Elements.PutEntry(ctx, element.Type, element.ID, in.Key, in.Body.write(), element.Author)
	if err != nil {
		return nil, s.elementsError(ctx, "write entry", err)
	}
	return &entryOutput{Body: entry}, nil
}

func (s *Server) deleteJobEntry(ctx context.Context, in *jobEntryKeyInput) (*emptyResponse, error) {
	element, err := s.jobElement(ctx, "access.write.entries", writesEntries)
	if err != nil {
		return nil, err
	}
	if err := s.opts.Elements.DeleteEntry(ctx, element.Type, element.ID, in.Key, element.Author); err != nil {
		return nil, s.elementsError(ctx, "delete entry", err)
	}
	return &emptyResponse{}, nil
}

func (s *Server) mountJobElements(group huma.API) {
	huma.Register(group, huma.Operation{
		OperationID: "job-list-elements", Summary: "List elements",
		Method: http.MethodGet, Path: "/{jobRun}/elements", Errors: refusals,
	}, func(ctx context.Context, in *elementsQuery) (*elementsOutput, error) {
		job, ok := JobOf(ctx)
		if !ok {
			return nil, Refuse(Forbidden, "a job is required")
		}
		if _, err := s.opts.Jobs.Context(ctx, job.Execution); err != nil {
			return nil, translateError(ctx, s.opts.Log, "list elements", err)
		}
		return s.queryElements(ctx, in)
	})
}

package api

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/knowledge"
	"code.kilantis.com/ordos/internal/memories"
	"code.kilantis.com/ordos/internal/objects"
	"github.com/danielgtaylor/huma/v2"
)

// ObjectActivity reads recorded object operations and their retained contents.
type ObjectActivity interface {
	ObjectActivity(context.Context, objects.ActivityFilter) (objects.ActivityPage, error)
	ActivityVersion(context.Context, string, string, int64) (objects.Object, error)
	OpenActivityVersion(context.Context, string, string, int64, string, objects.Range) (io.ReadCloser, objects.Object, error)
}

// runActivityStores defines the order in which resource histories are paged.
var runActivityStores = []string{"objects", "knowledge", "memories"}

type runActivityListInput struct {
	Run       string `path:"run"`
	Resource  string `query:"resource" enum:"objects,knowledge,memories" doc:"Omission pages through objects, knowledge entries, then memories."`
	JobRunID  string `query:"jobRunId"`
	StepEntry int    `query:"stepEntry" minimum:"1"`
	jobIDs    []string
	Key       string `query:"key"`
	EntryID   string `query:"entryId"`
	ObjectID  string `query:"objectId" doc:"Select object operations only."`
	GroupID   string `query:"groupId"`
	Grouped   bool   `query:"grouped" doc:"Group recursive object transfers before pagination."`
	Direction string `query:"direction" enum:"read,write"`
	Operation string `query:"operation" enum:"read,head,list,write,delete,rename,metadata" doc:"Select object operations only."`
	Scope     string `query:"scope" enum:"project,element,run,workflow,input,output,assets"`
	Namespace string `query:"namespace" doc:"Exact object namespace."`
	Prefix    string `query:"prefix" doc:"Literal object key prefix."`
	Q         string `query:"q" maxLength:"512"`
	Cursor    string `query:"cursor"`
	Limit     int    `query:"limit" default:"50" minimum:"1" maximum:"200"`
}

// runActivityObject contains fields specific to object operations.
type runActivityObject struct {
	ID             string `json:"id"`
	Revision       int64  `json:"revision"`
	BeforeRevision int64  `json:"beforeRevision,omitempty"`
	Namespace      string `json:"namespace"`
	// BeforeKey records the original key of a rename.
	BeforeKey  string `json:"beforeKey,omitempty" doc:"Present on a rename: the key the object moved from."`
	ETag       string `json:"etag,omitempty"`
	BeforeETag string `json:"beforeETag,omitempty"`
}

// runActivityEntry identifies a knowledge entry or memory revision.
type runActivityEntry struct {
	Entry          string       `json:"entry"`
	Scope          corpus.Scope `json:"scope"`
	Revision       int64        `json:"revision"`
	BeforeRevision int64        `json:"beforeRevision,omitempty"`
}

// runActivityItem records one operation. Resource selects Objects or Entry.
type runActivityItem struct {
	Resource       string             `json:"resource" enum:"objects,knowledge,memories" doc:"The store this operation belongs to. id is unique only within it."`
	ID             int64              `json:"id"`
	JobRunID       string             `json:"jobRunId"`
	Operation      string             `json:"operation"`
	Key            string             `json:"key"`
	At             time.Time          `json:"at"`
	GroupID        string             `json:"groupId,omitempty"`
	GroupOperation string             `json:"groupOperation,omitempty"`
	GroupRoot      string             `json:"groupRoot,omitempty"`
	GroupCount     int                `json:"groupCount,omitempty"`
	Objects        *runActivityObject `json:"objects,omitempty" doc:"Present when resource is objects."`
	Entry          *runActivityEntry  `json:"entry,omitempty" doc:"Present when resource is knowledge or memories."`
}

type runActivityPage struct {
	Items []runActivityItem `json:"items"`
	Next  string            `json:"next,omitempty"`
}

type runActivityListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         runActivityPage
}

// mountRunsActivity exposes recorded operations and retained object contents.
func (s *Server) mountRunsActivity(group huma.API) {
	var activity ObjectActivity = s.opts.Objects

	mount(group, access.RunsActivityList, huma.Operation{
		OperationID: "list-run-activity",
		Method:      http.MethodGet,
		Path:        "/runs/{run}/activity",
		Summary:     "Recorded object, knowledge entry and memory operations for this run",
		Description: "Operations are paged by resource (objects, knowledge, memories), newest first within each. jobRunId and stepEntry select one job or step passage. Cursors are bound to the run and filters; object and entry IDs with revisions retrieve the recorded content through the corresponding resource route.",
		Errors:      refusals,
	}, s.listRunActivity(activity))

	s.mountActivityEntries(group)
	if s.opts.Objects == nil {
		return
	}
	mount(group, access.RunsActivityDelete, huma.Operation{
		OperationID:   "delete-run-activity",
		Summary:       "Forget a run's object, knowledge entry and memory attribution",
		Description:   "Delete the run's object, knowledge entry and memory activity and retained read references. Current resources and the run remain intact. Versions no longer referenced become eligible for cleanup.",
		Method:        http.MethodDelete,
		Path:          "/runs/{run}/activity",
		DefaultStatus: http.StatusNoContent,
		Errors:        refusals,
	}, s.forgetRunHistory)

	if activity != nil {
		s.mountActivityObjects(group, activity)
	}
}

// listRunActivity pages one resource at a time.
func (s *Server) listRunActivity(activity ObjectActivity) func(context.Context, *runActivityListInput) (*runActivityListOutput, error) {
	return func(ctx context.Context, in *runActivityListInput) (*runActivityListOutput, error) {
		if _, err := s.opts.Engine.GetRun(ctx, in.Run); err != nil {
			return nil, translateError(ctx, s.opts.Log, "read run", err)
		}
		resource, err := runActivityResource(in)
		if err != nil {
			return nil, err
		}
		// The binding deliberately omits the page size: a caller may change
		// it between pages, but not the filters the cursor was produced under.
		binding := corpusCursor(struct {
			Route, Run, Resource, JobRunID, Direction, Operation, Namespace, Prefix, Scope, Text string
			StepEntry                                                                            int
			Key, EntryID, ObjectID, GroupID                                                      string
			Grouped                                                                              bool
		}{"run-activity", in.Run, in.Resource, in.JobRunID, in.Direction, in.Operation, in.Namespace, in.Prefix, in.Scope, in.Q, in.StepEntry, in.Key, in.EntryID, in.ObjectID, in.GroupID, in.Grouped})
		cursor, err := decodeCursor(in.Cursor, binding)
		if err != nil {
			return nil, err
		}
		store, position := resource, ""
		if store == "" {
			store = runActivityStores[0]
		}
		if cursor != "" {
			store, position, _ = strings.Cut(cursor, ":")
			if !slices.Contains(runActivityStores, store) || resource != "" && store != resource {
				return nil, Refuse(InvalidArgument, "invalid activity cursor")
			}
		}
		jobs, err := s.activityJobs(ctx, in.Run, in.JobRunID, in.StepEntry)
		if err != nil {
			return nil, err
		}
		in.jobIDs = jobs
		// A selected step passage that matches no job execution filters
		// everything out; see activityJobs on the nil/empty distinction.
		if jobs != nil && len(jobs) == 0 {
			return &runActivityListOutput{CacheControl: "no-store", Body: runActivityPage{Items: []runActivityItem{}}}, nil
		}
		// Without an object read model there is nothing to report for that
		// store; move straight on rather than spend a page saying so.
		if store == "objects" && activity == nil && resource == "" {
			store = "knowledge"
		}
		items, next, err := s.runActivityStorePage(ctx, activity, store, in, position)
		if err != nil {
			return nil, err
		}
		page := runActivityPage{Items: items}
		switch {
		case next != "":
			page.Next = encodeCursor(binding, store+":"+next)
		case resource == "":
			if index := slices.Index(runActivityStores, store); index+1 < len(runActivityStores) {
				page.Next = encodeCursor(binding, runActivityStores[index+1]+":")
			}
		}
		return &runActivityListOutput{CacheControl: "no-store", Body: page}, nil
	}
}

// Object-specific filters exclude knowledge entry and memory operations.
func runActivityResource(in *runActivityListInput) (string, error) {
	objectsOnly := in.ObjectID != "" || in.Grouped || in.GroupID != "" || in.Operation != "" || in.Namespace != "" || in.Prefix != "" ||
		in.Scope == "input" || in.Scope == "output" || in.Scope == "assets"
	if in.EntryID != "" && (in.Resource == "objects" || objectsOnly) {
		return "", Refuse(InvalidArgument, "entryId cannot be combined with object filters")
	}
	if !objectsOnly {
		return in.Resource, nil
	}
	if in.Resource != "" && in.Resource != "objects" {
		return "", Refuse(InvalidArgument, "object filters require resource=objects")
	}
	return "objects", nil
}

// runActivityStorePage reads one page from one store and returns that store's own
// continuation position, empty when the store is exhausted.
func (s *Server) runActivityStorePage(ctx context.Context, activity ObjectActivity, store string, in *runActivityListInput, position string) ([]runActivityItem, string, error) {
	items := []runActivityItem{}
	switch store {
	case "objects":
		if activity == nil || in.EntryID != "" {
			return items, "", nil
		}
		filter := objects.ActivityFilter{
			RunID: in.Run, ObjectID: in.ObjectID, Key: in.Key, GroupID: in.GroupID, Grouped: in.Grouped, JobRunID: in.JobRunID, JobRunIDs: in.jobIDs, Operation: in.Operation, Direction: in.Direction,
			Namespace: in.Namespace, Scope: objects.Scope(in.Scope), Prefix: in.Prefix, Text: in.Q, Limit: in.Limit,
		}
		if position != "" {
			before, err := strconv.ParseInt(position, 10, 64)
			if err != nil || before <= 0 {
				return nil, "", Refuse(InvalidArgument, "invalid activity cursor")
			}
			filter.Before = before
		}
		found, err := activity.ObjectActivity(ctx, filter)
		if err != nil {
			return nil, "", s.objectError(ctx, err)
		}
		for _, item := range found.Items {
			items = append(items, runActivityItem{
				Resource: "objects", ID: item.ID, JobRunID: item.JobRunID, Operation: item.Operation,
				Key: item.Key, At: item.At,
				Objects: &runActivityObject{ID: item.ObjectID, Revision: item.Revision, BeforeRevision: item.BeforeRevision, Namespace: item.Namespace, BeforeKey: item.BeforeKey, ETag: item.ETag, BeforeETag: item.BeforeETag},
				GroupID: item.GroupID, GroupOperation: item.GroupOperation, GroupRoot: item.GroupRoot, GroupCount: item.GroupCount,
			})
		}
		next := ""
		if found.Next > 0 {
			next = strconv.FormatInt(found.Next, 10)
		}
		return items, next, nil
	case "knowledge":
		session, err := s.openKnowledgeForActivity(ctx)
		if err != nil {
			return nil, "", err
		}
		found, err := session.Service.Activity(ctx, knowledge.ActivityQuery{
			RunID: in.Run, Key: in.Key, EntryID: in.EntryID, JobID: in.JobRunID, JobIDs: in.jobIDs, Direction: in.Direction, Scope: corpus.ScopeKind(in.Scope), Text: in.Q, Limit: min(in.Limit, session.Limits.ListItems), Cursor: position,
		})
		if err != nil {
			return nil, "", s.knowledgeError(ctx, err, false)
		}
		for _, item := range found.Items {
			items = append(items, runActivityItem{
				Resource: "knowledge", ID: item.ID, JobRunID: item.JobID, Operation: item.Operation,
				Key: item.Key, At: item.At,
				Entry: &runActivityEntry{Entry: item.Entry, Scope: item.Scope, Revision: item.Revision, BeforeRevision: item.BeforeRevision},
			})
		}
		return items, found.Next, nil
	default:
		session, err := s.openMemoriesForActivity(ctx)
		if err != nil {
			return nil, "", err
		}
		found, err := session.Service.Activity(ctx, memories.ActivityQuery{
			RunID: in.Run, Key: in.Key, EntryID: in.EntryID, JobID: in.JobRunID, JobIDs: in.jobIDs, Direction: in.Direction, Scope: corpus.ScopeKind(in.Scope), Text: in.Q, Limit: min(in.Limit, session.Limits.ListItems), Cursor: position,
		})
		if err != nil {
			return nil, "", s.memoryError(ctx, err, false)
		}
		for _, item := range found.Items {
			items = append(items, runActivityItem{
				Resource: "memories", ID: item.ID, JobRunID: item.JobID, Operation: item.Operation,
				Key: item.Key, At: item.At,
				Entry: &runActivityEntry{Entry: item.Memory, Scope: item.Scope, Revision: item.Revision, BeforeRevision: item.BeforeRevision},
			})
		}
		return items, found.Next, nil
	}
}

// Open text stores only when the selected activity resource needs them.
func (s *Server) openKnowledgeForActivity(ctx context.Context) (KnowledgeSession, error) {
	caller, operator := CallerOf(ctx)
	if !operator {
		return KnowledgeSession{}, Refuse(Forbidden, "authentication required")
	}
	session, err := s.opts.Corpus.OpenKnowledge(ctx, caller, nil)
	if err != nil {
		return KnowledgeSession{}, s.knowledgeError(ctx, err, false)
	}
	return session, nil
}

func (s *Server) openMemoriesForActivity(ctx context.Context) (MemorySession, error) {
	caller, operator := CallerOf(ctx)
	if !operator {
		return MemorySession{}, Refuse(Forbidden, "authentication required")
	}
	session, err := s.opts.Corpus.OpenMemories(ctx, caller, nil)
	if err != nil {
		return MemorySession{}, s.memoryError(ctx, err, false)
	}
	return session, nil
}

type runActivityObjectContentInput struct {
	Run      string `path:"run"`
	ID       string `path:"id"`
	Revision int64  `path:"revision" minimum:"1"`
	IfMatch  string `header:"If-Match"`
	Offset   int64  `query:"offset" minimum:"0"`
	Length   int64  `query:"length" default:"-1" minimum:"-1"`
}

func (s *Server) mountActivityObjects(group huma.API, activity ObjectActivity) {
	mount(group, access.RunsActivityObjectsMetadataGet, huma.Operation{
		OperationID: "read-run-activity-metadata", Method: http.MethodGet, Path: "/runs/{run}/activity/objects/{id}/revisions/{revision}/metadata", Summary: "Read an object revision recorded by a run", Errors: objectOpErrors(),
	}, func(ctx context.Context, in *runActivityRevisionInput) (*objectOutput, error) {
		if _, err := s.opts.Engine.GetRun(ctx, in.Run); err != nil {
			return nil, translateError(ctx, s.opts.Log, "read run", err)
		}
		obj, err := activity.ActivityVersion(ctx, in.Run, in.ID, in.Revision)
		if err != nil {
			return nil, s.objectError(ctx, err)
		}
		return objectResponse(obj), nil
	})
	mount(group, access.RunsActivityObjectsGet, huma.Operation{
		OperationID: "read-run-activity-content", Method: http.MethodGet, Path: "/runs/{run}/activity/objects/{id}/revisions/{revision}", Summary: "Read content of an object revision recorded by a run", Errors: objectOpErrors(), Responses: binaryContentResponses(),
	}, func(ctx context.Context, in *runActivityObjectContentInput) (*huma.StreamResponse, error) {
		if _, err := s.opts.Engine.GetRun(ctx, in.Run); err != nil {
			return nil, translateError(ctx, s.opts.Log, "read run", err)
		}
		match, err := objectMatch(in.IfMatch)
		if err != nil {
			return nil, err
		}
		body, obj, err := activity.OpenActivityVersion(ctx, in.Run, in.ID, in.Revision, match, objects.Range{Offset: in.Offset, Length: in.Length})
		if err != nil {
			return nil, s.objectError(ctx, err)
		}
		return s.streamObject(body, obj, in.Offset, in.Length), nil
	})
}

type runActivityRevisionInput struct {
	Run      string `path:"run"`
	ID       string `path:"id"`
	Revision int64  `path:"revision" minimum:"1"`
}

type activityKnowledgeOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Entry   knowledge.Entry `json:"entry"`
		Content string          `json:"content"`
	}
}
type activityMemoryOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Memory  memories.Memory `json:"memory"`
		Content string          `json:"content"`
	}
}

func (s *Server) mountActivityEntries(group huma.API) {
	mount(group, access.RunsActivityKnowledgeGet, huma.Operation{OperationID: "read-run-activity-knowledge", Method: http.MethodGet, Path: "/runs/{run}/activity/knowledge/{id}/revisions/{revision}", Summary: "Read a knowledge entry version observed by the run", Errors: refusals}, func(ctx context.Context, in *runActivityRevisionInput) (*activityKnowledgeOutput, error) {
		if _, err := s.opts.Engine.GetRun(ctx, in.Run); err != nil {
			return nil, translateError(ctx, s.opts.Log, "read run", err)
		}
		session, err := s.openKnowledgeForActivity(ctx)
		if err != nil {
			return nil, err
		}
		content, err := session.Service.ActivityVersion(ctx, in.Run, in.ID, in.Revision)
		if err != nil {
			return nil, s.knowledgeError(ctx, err, false)
		}
		out := &activityKnowledgeOutput{CacheControl: "no-store"}
		out.Body.Entry = content.Entry
		out.Body.Content = content.Text
		return out, nil
	})
	mount(group, access.RunsActivityMemoriesGet, huma.Operation{OperationID: "read-run-activity-memory", Method: http.MethodGet, Path: "/runs/{run}/activity/memories/{id}/revisions/{revision}", Summary: "Read a memory version observed by the run", Errors: refusals}, func(ctx context.Context, in *runActivityRevisionInput) (*activityMemoryOutput, error) {
		if _, err := s.opts.Engine.GetRun(ctx, in.Run); err != nil {
			return nil, translateError(ctx, s.opts.Log, "read run", err)
		}
		session, err := s.openMemoriesForActivity(ctx)
		if err != nil {
			return nil, err
		}
		content, err := session.Service.ActivityVersion(ctx, in.Run, in.ID, in.Revision)
		if err != nil {
			return nil, s.memoryError(ctx, err, false)
		}
		out := &activityMemoryOutput{CacheControl: "no-store"}
		out.Body.Memory = content.Memory
		out.Body.Content = content.Text
		return out, nil
	})
}

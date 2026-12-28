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
	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/objects"
	"github.com/danielgtaylor/huma/v2"
)

// ObjectActivity reads recorded object operations and their retained contents.
type ObjectActivity interface {
	ObjectActivity(context.Context, objects.ActivityFilter) (objects.ActivityPage, error)
	ActivityVersion(context.Context, string, string, int64) (objects.Object, error)
	OpenActivityVersion(context.Context, string, string, int64, string, objects.Range) (io.ReadCloser, objects.Object, error)
}

// runActivityStores defines the order in which the two histories are paged:
// objects, then the entries of memory and knowledge.
var runActivityStores = []string{"objects", "entries"}

type runActivityListInput struct {
	Run       string `path:"run"`
	Resource  string `query:"resource" enum:"objects,memory,knowledge" doc:"Omission pages through objects, then memory and knowledge."`
	JobRunID  string `query:"jobRunId"`
	StepEntry int    `query:"stepEntry" minimum:"1"`
	jobIDs    []string
	Key       string `query:"key"`
	EntryID   string `query:"entryId"`
	ObjectID  string `query:"objectId" doc:"Select object operations only."`
	GroupID   string `query:"groupId"`
	Grouped   bool   `query:"grouped" doc:"Group recursive object transfers before pagination."`
	Direction string `query:"direction" enum:"read,write"`
	Operation string `query:"operation" enum:"read,head,list,search,write,delete,exclude,include,rename,metadata"`
	Outcome   string `query:"outcome" enum:"retained,unretained,refused" doc:"unretained is a write the job's access did not grant, refused a read."`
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

// runActivityEntry describes a call to memory or knowledge.
type runActivityEntry struct {
	Element string            `json:"element,omitempty" doc:"The element whose layer the call addressed, as type/id."`
	Query   string            `json:"query,omitempty" doc:"The words of a search."`
	Version *activity.Version `json:"version,omitempty" doc:"The revision the call read, found or wrote."`
	Before  *activity.Version `json:"before,omitempty" doc:"The revision a change replaced."`
}

// runActivityItem records one operation. Resource selects Objects or Entry.
type runActivityItem struct {
	Resource       string             `json:"resource" enum:"objects,memory,knowledge" doc:"The resource this operation addressed. Object IDs and entry IDs are numbered apart."`
	ID             int64              `json:"id"`
	JobRunID       string             `json:"jobRunId"`
	Operation      string             `json:"operation"`
	Outcome        activity.Outcome   `json:"outcome" enum:"retained,unretained,refused"`
	Key            string             `json:"key"`
	At             time.Time          `json:"at"`
	GroupID        string             `json:"groupId,omitempty"`
	GroupOperation string             `json:"groupOperation,omitempty"`
	GroupRoot      string             `json:"groupRoot,omitempty"`
	GroupCount     int                `json:"groupCount,omitempty"`
	Objects        *runActivityObject `json:"objects,omitempty" doc:"Present when resource is objects."`
	Entry          *runActivityEntry  `json:"entry,omitempty" doc:"Present when resource is memory or knowledge."`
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
	var recorded ObjectActivity = s.opts.Objects

	mount(group, access.RunsActivityGet, huma.Operation{
		OperationID: "list-run-activity",
		Method:      http.MethodGet,
		Path:        "/runs/{run}/activity",
		Summary:     "List the calls this run's jobs made to objects, memory and knowledge",
		Description: "Objects come first, then memory and knowledge, newest first within each. jobRunId and stepEntry select one job or step passage. Cursors are bound to the run and filters. A version retrieves the recorded content through the run's revision routes.",
		Errors:      refusals,
	}, s.listRunActivity(recorded))

	s.mountActivityEntries(group)
	if s.opts.Objects == nil {
		return
	}
	mount(group, access.RunsActivityDelete, huma.Operation{
		OperationID:   "delete-run-activity",
		Summary:       "Forget a run's activity",
		Description:   "Current objects and entries and the run remain intact. Revisions no other run cites become eligible for cleanup.",
		Method:        http.MethodDelete,
		Path:          "/runs/{run}/activity",
		DefaultStatus: http.StatusNoContent,
		Errors:        refusals,
	}, s.forgetRunHistory)

	if recorded != nil {
		s.mountActivityObjects(group, recorded)
	}
}

// listRunActivity pages one resource at a time.
func (s *Server) listRunActivity(recorded ObjectActivity) func(context.Context, *runActivityListInput) (*runActivityListOutput, error) {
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
		query := *in
		query.Cursor, query.Limit = "", 0
		binding := queryDigest(query)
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
		if store == "objects" && recorded == nil && resource == "" {
			store = "entries"
		}
		items, next, err := s.runActivityStorePage(ctx, recorded, store, in, position)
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

// runActivityResource names the only store the filters can match, or none when
// both can.
func runActivityResource(in *runActivityListInput) (string, error) {
	objectsOnly := in.ObjectID != "" || in.Grouped || in.GroupID != "" || in.Namespace != "" || in.Prefix != "" || in.Scope != "" ||
		slices.Contains([]string{"head", "rename", "metadata"}, in.Operation)
	entriesOnly := in.EntryID != "" || in.Outcome != "" && in.Outcome != string(activity.Retained) || slices.Contains([]string{"search", "exclude", "include"}, in.Operation) ||
		in.Resource != "" && in.Resource != "objects"
	switch {
	case objectsOnly && entriesOnly:
		return "", Refuse(InvalidArgument, "these filters select objects on one side, and memory or knowledge on the other")
	case objectsOnly || in.Resource == "objects":
		if entriesOnly {
			return "", Refuse(InvalidArgument, "these filters do not select objects")
		}
		return "objects", nil
	case entriesOnly:
		return "entries", nil
	}
	return "", nil
}

// runActivityStorePage reads one page from one store and returns that store's own
// continuation position, empty when the store is exhausted.
func (s *Server) runActivityStorePage(ctx context.Context, recorded ObjectActivity, store string, in *runActivityListInput, position string) ([]runActivityItem, string, error) {
	items := []runActivityItem{}
	var before int64
	if position != "" {
		var err error
		if before, err = strconv.ParseInt(position, 10, 64); err != nil || before <= 0 {
			return nil, "", Refuse(InvalidArgument, "invalid activity cursor")
		}
	}
	var next int64
	if store == "objects" {
		if recorded == nil {
			return items, "", nil
		}
		filter := objects.ActivityFilter{
			RunID: in.Run, ObjectID: in.ObjectID, Key: in.Key, GroupID: in.GroupID, Grouped: in.Grouped, JobRunID: in.JobRunID, JobRunIDs: in.jobIDs, Operation: in.Operation, Direction: in.Direction,
			Namespace: in.Namespace, Scope: objects.Scope(in.Scope), Prefix: in.Prefix, Text: in.Q, Limit: in.Limit,
		}
		filter.Before = before
		found, err := recorded.ObjectActivity(ctx, filter)
		if err != nil {
			return nil, "", s.objectError(ctx, err)
		}
		for _, item := range found.Items {
			items = append(items, runActivityItem{
				Resource: "objects", ID: item.ID, JobRunID: item.JobRunID, Operation: item.Operation, Outcome: activity.Retained,
				Key: item.Key, At: item.At,
				Objects: &runActivityObject{ID: item.ObjectID, Revision: item.Revision, BeforeRevision: item.BeforeRevision, Namespace: item.Namespace, BeforeKey: item.BeforeKey, ETag: item.ETag, BeforeETag: item.BeforeETag},
				GroupID: item.GroupID, GroupOperation: item.GroupOperation, GroupRoot: item.GroupRoot, GroupCount: item.GroupCount,
			})
		}
		next = found.Next
	} else {
		filter := activity.Filter{
			RunID: in.Run, JobRunIDs: in.jobIDs, Resource: activity.Resource(in.Resource), Outcome: activity.Outcome(in.Outcome), Operation: in.Operation,
			Item: in.EntryID, Key: in.Key, Text: in.Q, Before: before, Limit: in.Limit,
		}
		if in.JobRunID != "" && filter.JobRunIDs == nil {
			filter.JobRunIDs = []string{in.JobRunID}
		}
		if in.Direction != "" {
			filter.Changes = new(in.Direction == "write")
		}
		found, err := s.opts.Corpus.Activity(ctx, filter)
		if err != nil {
			return nil, "", translateError(ctx, s.opts.Log, "list run activity", err)
		}
		for _, call := range found.Calls {
			items = append(items, runActivityItem{
				Resource: string(call.Resource), ID: call.ID, JobRunID: call.JobRunID, Operation: call.Operation, Outcome: call.Outcome, Key: call.Key, At: call.At,
				Entry: &runActivityEntry{Element: call.Element, Query: call.Query, Version: call.Version, Before: call.Before},
			})
		}
		next = found.Next
	}
	if next == 0 {
		return items, "", nil
	}
	return items, strconv.FormatInt(next, 10), nil
}

type runActivityObjectContentInput struct {
	Run      string `path:"run"`
	ID       string `path:"id"`
	Revision int64  `path:"revision" minimum:"1"`
	IfMatch  string `header:"If-Match"`
	Offset   int64  `query:"offset" minimum:"0"`
	Length   int64  `query:"length" default:"-1" minimum:"-1"`
}

func (s *Server) mountActivityObjects(group huma.API, recorded ObjectActivity) {
	mount(group, access.RunsActivityGet, huma.Operation{
		OperationID: "read-run-activity-metadata", Method: http.MethodGet, Path: "/runs/{run}/activity/objects/{id}/revisions/{revision}/metadata", Summary: "Read an object revision recorded by a run", Errors: objectOpErrors(),
	}, func(ctx context.Context, in *runActivityRevisionInput) (*objectOutput, error) {
		if _, err := s.opts.Engine.GetRun(ctx, in.Run); err != nil {
			return nil, translateError(ctx, s.opts.Log, "read run", err)
		}
		obj, err := recorded.ActivityVersion(ctx, in.Run, in.ID, in.Revision)
		if err != nil {
			return nil, s.objectError(ctx, err)
		}
		return objectResponse(obj), nil
	})
	mount(group, access.RunsActivityGet, huma.Operation{
		OperationID: "read-run-activity-content", Method: http.MethodGet, Path: "/runs/{run}/activity/objects/{id}/revisions/{revision}", Summary: "Read content of an object revision recorded by a run", Errors: objectOpErrors(), Responses: binaryContentResponses(),
	}, func(ctx context.Context, in *runActivityObjectContentInput) (*huma.StreamResponse, error) {
		if _, err := s.opts.Engine.GetRun(ctx, in.Run); err != nil {
			return nil, translateError(ctx, s.opts.Log, "read run", err)
		}
		match, err := objectMatch(in.IfMatch)
		if err != nil {
			return nil, err
		}
		body, obj, err := recorded.OpenActivityVersion(ctx, in.Run, in.ID, in.Revision, match, objects.Range{Offset: in.Offset, Length: in.Length})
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

func (s *Server) mountActivityEntries(group huma.API) {
	mount(group, access.RunsActivityGet, huma.Operation{
		OperationID: "read-run-activity-entry", Method: http.MethodGet, Path: "/runs/{run}/activity/entries/{id}/revisions/{revision}", Errors: refusals,
		Summary: "Read a memory or a knowledge entry at a revision the run recorded",
	}, func(ctx context.Context, in *runActivityRevisionInput) (*bodyOutput[corpus.Content], error) {
		if _, err := s.opts.Engine.GetRun(ctx, in.Run); err != nil {
			return nil, translateError(ctx, s.opts.Log, "read run", err)
		}
		content, err := s.entries(ctx).Recorded(ctx, in.Run, activity.Version{Item: in.ID, Revision: in.Revision})
		if err != nil {
			return nil, s.corpusError(ctx, err)
		}
		return body(content), nil
	})
}

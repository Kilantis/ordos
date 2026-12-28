package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/objects"
	"github.com/danielgtaylor/huma/v2"
)

type runActivityInput struct {
	Run       string            `path:"run"`
	API       activity.API      `query:"api" enum:"context,standard"`
	Resource  activity.Resource `query:"resource" enum:"memory,knowledge,files,scratch,attachments,input,output,resources"`
	JobRunID  string            `query:"jobRunId"`
	StepEntry int               `query:"stepEntry" minimum:"1" doc:"Select one visit to a step."`
	Item      string            `query:"item" doc:"Select the calls that read or wrote this item, by ID."`
	Key       string            `query:"key"`
	Prefix    string            `query:"prefix" doc:"Beginning of the keys to select."`
	Text      string            `query:"q" maxLength:"512" doc:"Text the key or the words of a search contain."`
	Direction string            `query:"direction" enum:"read,write"`
	Operation string            `query:"operation" enum:"read,list,search,write,delete,label"`
	Outcome   activity.Outcome  `query:"outcome" enum:"retained,unretained,refused"`
	GroupID   string            `query:"groupId" doc:"Select the calls of one command."`
	Grouped   bool              `query:"grouped" doc:"Show each command that made several calls once, as its latest call."`
	PageSize  int               `query:"pageSize" default:"50" minimum:"1" maximum:"200"`
	PageToken string            `query:"pageToken" doc:"The nextPageToken of the previous page of the same list."`
}

// mountRunsActivity declares the journal of the calls a run's jobs made, and
// the versions it cites.
func (s *Server) mountRunsActivity(group huma.API) {
	mount(group, access.RunsActivityGet, huma.Operation{
		OperationID: "list-run-activity", Method: http.MethodGet, Path: "/runs/{run}/activity", Errors: refusals,
		Summary:     "List the calls a run's jobs made to memory, knowledge and files",
		Description: "Latest first. A call is recorded with its outcome: refused when the job's access does not grant a read, unretained when it does not grant a write.",
	}, s.listRunActivity)
	mount(group, access.RunsActivityDelete, huma.Operation{
		OperationID: "delete-run-activity", Method: http.MethodDelete, Path: "/runs/{run}/activity", DefaultStatus: http.StatusNoContent, Errors: refusals,
		Summary: "Forget a run's activity", Description: "The run, the entries and the files stay. Versions no other run cites become eligible for cleanup.",
	}, s.forgetRunHistory)
	mount(group, access.RunsActivityGet, huma.Operation{
		OperationID: "read-run-activity-entry", Method: http.MethodGet, Path: "/runs/{run}/activity/entries/{id}/revisions/{revision}", Errors: refusals,
		Summary: "Read a memory or a knowledge entry at a revision the run recorded",
	}, func(ctx context.Context, in *RecordedInput) (*bodyOutput[corpus.Content], error) {
		if err := s.checkRun(ctx, in.Run); err != nil {
			return nil, err
		}
		content, err := s.entries(ctx).Recorded(ctx, in.Run, in.version())
		if err != nil {
			return nil, s.corpusError(ctx, err)
		}
		return body(content), nil
	})
	if s.opts.Files == nil {
		return
	}
	mount(group, access.RunsActivityGet, huma.Operation{
		OperationID: "read-run-activity-file-labels", Method: http.MethodGet, Path: "/runs/{run}/activity/files/{id}/revisions/{revision}/labels", Errors: refusals,
		Summary: "Read a file's description and labels at a revision the run recorded",
	}, func(ctx context.Context, in *RecordedInput) (*fileOutput[objects.Object], error) {
		if err := s.checkRun(ctx, in.Run); err != nil {
			return nil, err
		}
		file, err := s.opts.Files.Recorded(ctx, in.Run, in.version())
		if err != nil {
			return nil, s.fileError(ctx, err)
		}
		return fileBody(file), nil
	})
	mount(group, access.RunsActivityGet, huma.Operation{
		OperationID: "read-run-activity-file", Method: http.MethodGet, Path: "/runs/{run}/activity/files/{id}/revisions/{revision}", Errors: corpusErrors, Responses: binaryContentResponses(),
		Summary: "Read a file at a revision the run recorded",
	}, func(ctx context.Context, in *recordedContentInput) (*huma.StreamResponse, error) {
		if err := s.checkRun(ctx, in.Run); err != nil {
			return nil, err
		}
		etag, err := strongETag(in.IfMatch)
		if err != nil {
			return nil, err
		}
		content, file, err := s.opts.Files.OpenRecorded(ctx, in.Run, in.version(), etag, objects.Range{Offset: in.Offset, Length: in.Length})
		if err != nil {
			return nil, s.fileError(ctx, err)
		}
		return s.streamFile(content, file, in.Offset, in.Length), nil
	})
}

// RecordedInput names a version a run recorded.
type RecordedInput struct {
	Run      string `path:"run"`
	ID       string `path:"id" doc:"The item of a call's version."`
	Revision int64  `path:"revision" minimum:"1"`
}

func (in RecordedInput) version() activity.Version {
	return activity.Version{Item: in.ID, Revision: in.Revision}
}

type recordedContentInput struct {
	RecordedInput
	IfMatch string `header:"If-Match"`
	Offset  int64  `query:"offset" minimum:"0"`
	Length  int64  `query:"length" default:"-1" minimum:"-1" doc:"-1 reads to the end."`
}

func (s *Server) checkRun(ctx context.Context, run string) error {
	if _, err := s.opts.Engine.GetRun(ctx, run); err != nil {
		return translateError(ctx, s.opts.Log, "read run", err)
	}
	return nil
}

func (s *Server) listRunActivity(ctx context.Context, in *runActivityInput) (*bodyOutput[pageOf[activity.Call]], error) {
	if err := s.checkRun(ctx, in.Run); err != nil {
		return nil, err
	}
	// The page size may change between pages.
	query := *in
	query.PageToken, query.PageSize = "", 0
	binding := queryDigest(query)
	position, err := decodeCursor(in.PageToken, binding)
	if err != nil {
		return nil, err
	}
	filter := activity.Filter{
		RunID: in.Run, API: in.API, Resource: in.Resource, Outcome: in.Outcome, Operation: in.Operation, Item: in.Item, Key: in.Key,
		Prefix: in.Prefix, Text: in.Text, GroupID: in.GroupID, Grouped: in.Grouped, Limit: in.PageSize,
	}
	if position != "" {
		if filter.Before, err = strconv.ParseInt(position, 10, 64); err != nil || filter.Before < 1 {
			return nil, Refuse(InvalidArgument, "pageToken is not a page of this list")
		}
	}
	if in.Direction != "" {
		filter.Changes = new(in.Direction == "write")
	}
	// A step's visit that ran no job selects nothing.
	if filter.JobRunIDs, err = s.activityJobs(ctx, in.Run, in.JobRunID, in.StepEntry); err != nil {
		return nil, err
	}
	if in.JobRunID != "" && filter.JobRunIDs == nil {
		filter.JobRunIDs = []string{in.JobRunID}
	}
	page, err := s.opts.Activity.List(ctx, filter)
	if errors.Is(err, activity.ErrInvalid) {
		return nil, Refuse(InvalidArgument, err.Error())
	}
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "list run activity", err)
	}
	result := pageOf[activity.Call]{Items: page.Calls}
	if page.Next > 0 {
		result.NextPageToken = encodeCursor(binding, strconv.FormatInt(page.Next, 10))
	}
	return body(result), nil
}

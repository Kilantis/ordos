package api

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/execution/protocol"
	"github.com/danielgtaylor/huma/v2"
)

// maxActionBytes bounds inline step results. Larger results use artifacts.
// The explicit route limit replaces the framework's default body limit.
const maxActionBytes = protocol.MaxActionBytes

// Worker guards match the path's JobRun ID to the token before these handlers run.
// Request bodies reuse execution's shared wire types to prevent format drift.

// JobRunInput is the path of every route a job calls. Its name is exported
// because parameters of unexported embedded structs are not bound.
type JobRunInput struct {
	JobRunID string `path:"jobRun" doc:"Job run ID matching the job token."`
}

type manifestOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         protocol.Job
}

type recordsInput struct {
	JobRunID string `path:"jobRun" doc:"Job run ID matching the job token."`
	Body     protocol.Batch
}

type actionInput struct {
	JobRunID string `path:"jobRun" doc:"Job run ID matching the job token."`
	Body     Action
}

// uploadBody remembers the limit violation even if storage sanitizes read errors.
type uploadBody struct {
	io.ReadCloser
	tooLarge bool
}

func (body *uploadBody) Read(p []byte) (int, error) {
	n, err := body.ReadCloser.Read(p)
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		body.tooLarge = true
	}
	return n, err
}

type outcomeInput struct {
	JobRunID string `path:"jobRun" doc:"Job run ID matching the job token."`
	Body     protocol.Outcome
}

// readManifest returns the worker's job instructions.
func (s *Server) readManifest(ctx context.Context, in *JobRunInput) (*manifestOutput, error) {
	manifest, err := s.opts.Jobs.Manifest(ctx, in.JobRunID)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "read job manifest", err)
	}
	return &manifestOutput{CacheControl: "no-store", Body: manifest}, nil
}

// readResources streams the archive of the job's resources.
func (s *Server) readResources(ctx context.Context, in *JobRunInput) (*huma.StreamResponse, error) {
	write, err := s.opts.Jobs.Resources(ctx, in.JobRunID)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "read job resources", err)
	}
	return &huma.StreamResponse{Body: func(out huma.Context) {
		out.SetHeader("Content-Type", "application/gzip")
		out.SetHeader("Cache-Control", "no-store")
		out.SetStatus(http.StatusOK)
		if err := write(out.BodyWriter()); err != nil {
			s.opts.Log.Warn("job resources interrupted", "error", err)
			panic(http.ErrAbortHandler)
		}
	}}, nil
}

// receiveRecords submits a batch for validation against the stored attempt.
func (s *Server) receiveRecords(ctx context.Context, in *recordsInput) (*emptyResponse, error) {
	if err := s.opts.Jobs.AcceptRecords(ctx, in.JobRunID, in.Body); err != nil {
		return nil, translateError(ctx, s.opts.Log, "store job records", err)
	}
	return &emptyResponse{}, nil
}

// receiveAction accepts the job's step output.
func (s *Server) receiveAction(ctx context.Context, in *actionInput) (*emptyResponse, error) {
	if err := s.opts.Jobs.SetAction(ctx, in.JobRunID, in.Body); err != nil {
		return nil, translateError(ctx, s.opts.Log, "record job action", err)
	}
	return &emptyResponse{}, nil
}

// receiveOutcome validates the worker's outcome before Jobs records it.
// Jobs preserves the first outcome and rejects later submissions.
func (s *Server) receiveOutcome(ctx context.Context, in *outcomeInput) (*emptyResponse, error) {
	if err := in.Body.Check(); err != nil {
		return nil, Refuse(InvalidArgument, err.Error())
	}
	if err := s.opts.Jobs.RecordOutcome(ctx, in.JobRunID, in.Body); err != nil {
		return nil, translateError(ctx, s.opts.Log, "record job outcome", err)
	}
	return &emptyResponse{}, nil
}

// jobClaims retrieves authenticated claims. Missing claims indicate an incorrectly
// mounted handler, so log the configuration error and return an internal failure.
func (s *Server) jobClaims(ctx context.Context, executionID string) (access.Job, error) {
	job, found := JobOf(ctx)
	if !found {
		s.opts.Log.LogAttrs(ctx, slog.LevelError, "worker route has no authenticated claims",
			slog.String("execution", cutForMessage(executionID)))
		return access.Job{}, Refuse(Internal, "request authorization failed; see server logs")
	}
	return job, nil
}

type jobBriefInput struct {
	JobRunInput
	Workflow bool `query:"workflow" doc:"Return the steps and jobs of the workflow instead."`
}

type jobBrief struct {
	Text string `json:"text" doc:"Markdown."`
}

func (s *Server) readJobBrief(ctx context.Context, in *jobBriefInput) (*bodyOutput[jobBrief], error) {
	text, err := s.opts.Jobs.Brief(ctx, in.JobRunID, in.Workflow)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "read job brief", err)
	}
	return body(jobBrief{Text: text}), nil
}

type jobContextOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         corpus.JobContext
}

func (s *Server) readJobContext(ctx context.Context, in *JobRunInput) (*jobContextOutput, error) {
	captured, err := s.opts.Jobs.Context(ctx, in.JobRunID)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "read job context", err)
	}
	return &jobContextOutput{CacheControl: "no-store", Body: captured}, nil
}

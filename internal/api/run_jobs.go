package api

import (
	"context"

	"code.kilantis.com/ordos/internal/workflow"
)

// jobPage bounds one engine query for a run's job executions. It matches the
// engine's own maximum page size, which rejects larger requests.
const jobPage = 200

// JobList pages job executions chronologically, including repeated step entries.
type JobList struct {
	Jobs []Attempt `json:"jobs" doc:"Job executions in true execution order, each with its unique execution ID, step, step entry and attempt number."`
	Next string    `json:"next,omitempty" doc:"Continuation cursor, bound to this run and omitted on the final page."`
}

type runJobsInput struct {
	Run    string `path:"run" doc:"Run ID."`
	Limit  int    `query:"limit" minimum:"1" maximum:"200" default:"50" doc:"Maximum job executions per page."`
	Cursor string `query:"cursor" doc:"Continuation cursor from the previous page."`
}

type runJobsOutput struct{ Body JobList }

// RunJobInput addresses one job execution through the run that produced it. It
// is exported so huma's reflection binds its path parameters when another input
// embeds it (see RunPathInput in objects.go).
type RunJobInput struct {
	Run string `path:"run" doc:"Run ID."`
	Job string `path:"job" doc:"Unique job execution ID, identifying one attempt across all step visits."`
}

// requireRunJob refuses a job execution that belongs to another run. Addressing
// one run's job through another run is a mismatch, not a permitted cross-run
// read, so it answers 404 rather than silently serving the job.
func (s *Server) requireRunJob(ctx context.Context, runID, jobID string) error {
	page, err := s.opts.Engine.ListAttempts(ctx, workflow.JobRunQuery{RunID: runID, IDs: []string{jobID}, Limit: 1})
	if err != nil {
		return translateError(ctx, s.opts.Log, "read the run's job execution", err)
	}
	if len(page.Items) == 0 {
		return Refusef(NotFound, "job execution %s not found in run %s", cutForMessage(jobID), cutForMessage(runID))
	}
	return nil
}

// runJobRuns reads every job execution of a run, paging through the engine's
// bounded pages. The run's own step entries bound the result.
func (s *Server) runJobRuns(ctx context.Context, runID string) ([]JobRun, error) {
	var all []JobRun
	cursor := ""
	for {
		page, err := s.opts.Engine.ListAttempts(ctx, workflow.JobRunQuery{RunID: runID, Limit: jobPage, Cursor: cursor})
		if err != nil {
			return nil, err
		}
		all = append(all, page.Items...)
		if page.Next == "" {
			return all, nil
		}
		cursor = page.Next
	}
}

func (s *Server) listRunJobs(ctx context.Context, in *runJobsInput) (*runJobsOutput, error) {
	if _, err := s.opts.Engine.GetRun(ctx, in.Run); err != nil {
		return nil, translateError(ctx, s.opts.Log, "list the run's job executions", err)
	}
	// The resource kind distinguishes this cursor from run-event cursors.
	key := "run-jobs:" + in.Run
	position, err := decodeCursor(in.Cursor, key)
	if err != nil {
		return nil, err
	}
	page, err := s.opts.Engine.ListAttempts(ctx, workflow.JobRunQuery{RunID: in.Run, Limit: in.Limit, Cursor: position})
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "list the run's job executions", err)
	}
	shown := JobList{Jobs: make([]Attempt, 0, len(page.Items)), Next: encodeCursor(key, page.Next)}
	for _, attempt := range page.Items {
		shown.Jobs = append(shown.Jobs, showAttempt(attempt))
	}
	if s.opts.Reporting != nil {
		ids := make([]string, 0, len(shown.Jobs))
		for _, job := range shown.Jobs {
			ids = append(ids, job.ID)
		}
		summaries, err := s.opts.Reporting.ExecutionSummaries(ctx, ids)
		if err != nil {
			return nil, translateError(ctx, s.opts.Log, "summarize the run's job executions", err)
		}
		for i := range shown.Jobs {
			summary := summaries[shown.Jobs[i].ID]
			shown.Jobs[i].Usage = &summary
		}
	}
	return &runJobsOutput{Body: shown}, nil
}

package api

import (
	"context"

	"code.kilantis.com/ordos/internal/workflow"
)

// activityJobs resolves an exact step passage without copying execution state
// into the journal. A nil answer means no passage was selected; an empty,
// non-nil one means the passage exists but matches no job execution, which the
// caller reports as an empty page rather than an unfiltered one.
func (s *Server) activityJobs(ctx context.Context, run, job string, stepEntry int) ([]string, error) {
	if stepEntry == 0 {
		return nil, nil
	}
	query := workflow.JobRunQuery{RunID: run, StepEntry: stepEntry, Limit: jobPage}
	if job != "" {
		query.IDs = []string{job}
	}
	ids := []string{}
	for {
		page, err := s.opts.Engine.ListAttempts(ctx, query)
		if err != nil {
			return nil, translateError(ctx, s.opts.Log, "list step jobs", err)
		}
		for _, item := range page.Items {
			ids = append(ids, item.ID)
		}
		if page.Next == "" {
			return ids, nil
		}
		query.Cursor = page.Next
	}
}

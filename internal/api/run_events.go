package api

import (
	"context"
	"strconv"

	"code.kilantis.com/ordos/internal/workflow"
)

// RunEvents pages engine events separately from current run state. Loops,
// attempts and stops can grow the event log indefinitely; embedding it in Run
// would reload it all on every status request.
type RunEvents struct {
	Entries []EventEntry `json:"entries" doc:"Engine events oldest-first in append order."`
	Next    string       `json:"next,omitempty" doc:"Continuation cursor, omitted on the final page. Reuse on another run is rejected."`
}

type eventsInput struct {
	ProblemsOnly bool   `query:"problemsOnly" doc:"Include only interruptions, retries and unsuccessful completions, before pagination."`
	Run          string `path:"run" doc:"Run ID."`
	Limit        int    `query:"limit" minimum:"1" maximum:"200" default:"50" doc:"Maximum events per page."`
	Cursor       string `query:"cursor" doc:"Continuation cursor from the previous page."`
}

type eventsOutput struct {
	Body RunEvents
}

// readEvents checks run existence before querying events. Without that check,
// an absent run and a new run with no events would both return an empty page
// instead of distinguishing the absent run with 404.
func (s *Server) readEvents(ctx context.Context, in *eventsInput) (*eventsOutput, error) {
	if _, err := s.opts.Engine.GetRun(ctx, in.Run); err != nil {
		return nil, translateError(ctx, s.opts.Log, "read run events", err)
	}
	q := workflow.HistoryQuery{Limit: in.Limit, ProblemsOnly: in.ProblemsOnly}
	queryKey := "run-events:" + in.Run + ":" + strconv.FormatBool(in.ProblemsOnly)
	position, err := decodeCursor(in.Cursor, queryKey)
	if err != nil {
		return nil, err
	}
	q.Cursor = position
	page, err := s.opts.Engine.ListRunHistory(ctx, in.Run, q)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "read run events", err)
	}
	shown := RunEvents{Entries: make([]EventEntry, 0, len(page.Items)), Next: encodeCursor(queryKey, page.Next)}
	for _, entry := range page.Items {
		shown.Entries = append(shown.Entries, showEventEntry(entry))
	}
	return &eventsOutput{Body: shown}, nil
}

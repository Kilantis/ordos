package api

import (
	"context"

	"code.kilantis.com/ordos/internal/execution/protocol"
)

// Log is a page of job output using execution's shared record type, avoiding
// duplicated schemas that could drift from the records produced by workers.
type Log struct {
	Records  []protocol.Record `json:"records" doc:"Retained records in append order. Retention may remove the opening job record and earlier command records."`
	First    int               `json:"first" doc:"Absolute offset of the first retained record. Earlier records were removed by the run log limit; a request before this offset starts here."`
	Closed   bool              `json:"closed" doc:"No new log batches are accepted. Read remaining pages, then stop following even if archival is pending."`
	Next     int               `json:"next" doc:"Absolute record offset to use as after for the next page; offsets do not restart after retention removes records."`
	Archived bool              `json:"archived" doc:"Whether archival is complete and no more records will arrive. Job completion alone does not set this; failed archiving leaves database records readable."`
	Removed  bool              `json:"removed" doc:"Whether the project's lifecycle deleted the archived log. No record remains."`
}

type logInput struct {
	RunJobInput
	After int `query:"after" minimum:"0" doc:"Absolute offset returned as next by the previous page. Omit to start at the first retained record."`
	Limit int `query:"limit" minimum:"1" maximum:"200" default:"50" doc:"Maximum number of records in the page."`
}

type logOutput struct {
	Body Log
}

// readLog returns retained records, absolute cursors and their delivery state.
func (s *Server) readLog(ctx context.Context, in *logInput) (*logOutput, error) {
	if err := s.requireRunJob(ctx, in.Run, in.Job); err != nil {
		return nil, err
	}
	q := LogQuery{After: in.After, Limit: in.Limit}
	page, err := s.opts.Logs.ReadLog(ctx, in.Job, q)
	if err != nil {
		return nil, translateError(ctx, s.opts.Log, "read the job's log", err)
	}
	shown := Log{Records: page.Records, First: page.First, Next: page.Next, Closed: page.Closed, Archived: page.Archived, Removed: page.Removed}
	if shown.Records == nil {
		shown.Records = []protocol.Record{}
	}
	return &logOutput{Body: shown}, nil
}

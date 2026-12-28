package workflow

import (
	"fmt"
	"time"
)

// maxPage is the application limit for one result page.
const maxPage = 200

// Page contains list results and a cursor for the next page.
type Page[T any] struct {
	Items []T
	// Next is empty when no further match exists at read time. Pass it unchanged.
	Next string
}

// WorkflowQuery filters and paginates published workflow definitions.
type WorkflowQuery struct {
	IDs    []string
	Limit  int
	Cursor string
}

// RunQuery filters and paginates runs. Empty filter fields impose no restriction.
type RunQuery struct {
	Kind RunKind
	// Draft selects the trials of a draft.
	Draft            string
	Text             string // Literal case-insensitive substring across run/workflow IDs and element type/ID.
	Sort             string // Empty keeps insertion order; created, workflow, element or state selects a column.
	Order            string // asc or desc; empty defaults to newest created, otherwise ascending.
	NewestFirst      bool   // Reverse insertion order for operator lists; scheduling keeps the default order.
	WorkflowID       string
	WorkflowRevision int64 // Zero includes every revision.
	Element          *Element
	States           []RunState
	IDs              []string
	// EndedFrom and EndedTo select runs that ended in [EndedFrom, EndedTo);
	// a zero bound leaves that side open.
	EndedFrom time.Time
	EndedTo   time.Time
	Limit     int
	Cursor    string
}

// JobRunQuery filters and paginates job attempts.
type JobRunQuery struct {
	RunID      string
	WorkflowID string
	StepName   string
	StepEntry  int // Zero includes all visits.
	States     []JobRunState
	IDs        []string
	Limit      int
	Cursor     string
}

// HistoryQuery filters and paginates a run's history.
type HistoryQuery struct {
	ProblemsOnly bool // Interruptions, retries and unsuccessful completions.
	Kinds        []HistoryKind
	Limit        int
	Cursor       string
}

// checkLimit requires an explicit, bounded page size. Zero is invalid rather
// than interpreted as an unlimited query.
func checkLimit(limit int) error {
	if limit < 1 || limit > maxPage {
		return &Refusal{Faults: []Fault{{
			Field: "limit",
			Want:  fmt.Sprintf("a page size between 1 and %d", maxPage),
			Got:   fmt.Sprint(limit),
		}}}
	}
	return nil
}

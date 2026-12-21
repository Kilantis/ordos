// Package memories stores agent-authored working text without an external source
// identity. Agents and operators edit memories through the same revision checks.
// Knowledge and memories share the indexing machinery in internal/corpus.
package memories

import (
	"time"

	"code.kilantis.com/ordos/internal/corpus"
)

// Identity is a memory's address: one key within one scope.
type Identity struct {
	Scope corpus.Scope `json:"scope"`
	Key   string       `json:"key"`
}

type Metadata struct {
	Title     string             `json:"title,omitempty"`
	MediaType string             `json:"mediaType"`
	Language  string             `json:"language,omitempty"`
	Refs      []corpus.Reference `json:"refs,omitempty"`
}

type Publication struct {
	Metadata
	Text string `json:"content"`
}

type Memory struct {
	ID string `json:"id"`
	Identity
	Revision int64        `json:"revision"`
	State    corpus.State `json:"state"`
	Metadata
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	UpdatedBy string    `json:"updatedBy"`
}

type Content struct {
	Memory
	Text string `json:"content"`
}

type Result struct {
	Memory  Memory `json:"memory"`
	Changed bool   `json:"changed"`
}

type Action string

const (
	Create  Action = "create"
	Replace Action = "replace"
	Exclude Action = "exclude"
	Include Action = "include"
	Delete  Action = "delete"
)

type Mutation struct {
	Memory string `json:"memory"`
	Identity
	Revision int64     `json:"revision"`
	Action   Action    `json:"action"`
	Actor    string    `json:"actor"`
	At       time.Time `json:"at"`
}

type ListItem struct {
	Memory
	Index corpus.IndexStatus `json:"index"`
}

type ListQuery struct {
	Sort       string
	Order      string
	IndexState string
	Languages  []string
	Filter     corpus.Filter
	States     []corpus.State // Empty selects active memories.
	Limit      int
	Cursor     string
}

// ElementsQuery selects the elements of one type holding active memories,
// changed after UpdatedAfter when it is set.
type ElementsQuery struct {
	Type         string
	UpdatedAfter time.Time
	Limit        int
	Cursor       string
}

// ElementActivity summarizes the active memories of one element: how many it
// holds and when the latest of them changed.
type ElementActivity struct {
	Scope     corpus.Scope `json:"scope"`
	Memories  int          `json:"memories"`
	UpdatedAt time.Time    `json:"updatedAt"`
}

type SearchQuery struct {
	Candidates int // Internal ranking bound; zero uses Limit.
	Languages  []string
	Filter     corpus.Filter
	Text       string
	Limit      int
}

type Match struct {
	ID       string `json:"id"`
	Revision int64  `json:"revision"`
	Identity
	Title    string           `json:"title"`
	Score    float64          `json:"score"`
	Excerpts []corpus.Excerpt `json:"excerpts"`
}

type JournalQuery struct {
	Memory string // Empty selects the project's whole journal.
	Limit  int
	Cursor string
}

type Activity struct {
	ID             int64  `json:"id"`
	JobID          string `json:"jobId"`
	Memory         string `json:"memory"`
	Revision       int64  `json:"revision"`
	BeforeRevision int64  `json:"beforeRevision,omitempty"`
	Identity
	Operation string    `json:"operation"`
	At        time.Time `json:"at"`
}

type ActivityQuery struct {
	Key, EntryID    string
	JobIDs          []string
	RunID, JobID    string
	Direction, Text string
	Scope           corpus.ScopeKind
	Limit           int
	Cursor          string
}

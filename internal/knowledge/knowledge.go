// Package knowledge stores copies of external material. A knowledge entry is
// identified by the source it was copied from, which it keeps for its whole
// life; agent-authored text without a source is a memory instead (see
// internal/memories). Both are built on internal/corpus.
package knowledge

import (
	"time"

	"code.kilantis.com/ordos/internal/corpus"
)

// Identity is a knowledge entry's address: one key within one scope.
type Identity struct {
	Scope corpus.Scope `json:"scope"`
	Key   string       `json:"key"`
}

// Source is the external material a knowledge entry copies. Name and ID are its
// identity: they are required, unique within a scope, and immutable.
type Source struct {
	Name    string `json:"name"`
	ID      string `json:"id"`
	URL     string `json:"url,omitempty"`
	Version string `json:"version,omitempty"`
}

type Metadata struct {
	Title     string             `json:"title,omitempty"`
	MediaType string             `json:"mediaType"`
	Language  string             `json:"language,omitempty"`
	Source    Source             `json:"source"`
	Refs      []corpus.Reference `json:"refs,omitempty"`
}

type Publication struct {
	Metadata
	Text string `json:"content"`
}

type Entry struct {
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
	Entry
	Text string `json:"content"`
}

type Result struct {
	Entry   Entry `json:"entry"`
	Changed bool  `json:"changed"`
}

type Action string

const (
	Create  Action = "create"
	Replace Action = "replace"
	Exclude Action = "exclude"
	Include Action = "include"
	Delete  Action = "delete"
	// Withdraw removes a source copy without banning its next publication.
	Withdraw Action = "withdraw"
)

type Mutation struct {
	Entry string `json:"entry"`
	Identity
	Revision int64     `json:"revision"`
	Action   Action    `json:"action"`
	Actor    string    `json:"actor"`
	At       time.Time `json:"at"`
}

type ListItem struct {
	Entry
	Index corpus.IndexStatus `json:"index"`
}

type ListQuery struct {
	Sort       string
	Order      string
	IndexState string
	Sources    []string
	Languages  []string
	Filter     corpus.Filter
	States     []corpus.State // Empty selects active knowledge entries.
	Limit      int
	Cursor     string
}

type SearchQuery struct {
	Candidates int // Internal ranking bound; zero uses Limit.
	Sources    []string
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
	Source   Source           `json:"source"`
	Excerpts []corpus.Excerpt `json:"excerpts"`
}

type JournalQuery struct {
	Entry  string // Empty selects the project's whole journal.
	Limit  int
	Cursor string
}

type Activity struct {
	ID             int64  `json:"id"`
	JobID          string `json:"jobId"`
	Entry          string `json:"entry"`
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

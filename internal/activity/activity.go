// Package activity records the calls the jobs of a run make, through the
// context and through the standard API, with an outcome for each. A recorded
// revision stays readable as long as the record exists.
package activity

import "time"

// API is the interface a call went through.
type API string

const (
	Context  API = "context"
	Standard API = "standard"
)

// Resource is the kind of thing a call addressed.
type Resource string

const (
	Memory    Resource = "memory"
	Knowledge Resource = "knowledge"
)

// Operation names what a call did. Every other operation changes something.
const (
	List   = "list"
	Read   = "read"
	Search = "search"
	Write  = "write"
	Delete = "delete"
)

type Outcome string

const (
	// Retained means the call took effect.
	Retained Outcome = "retained"
	// Unretained is a context write without the grant: it is kept as a record
	// and never readable as content.
	Unretained Outcome = "unretained"
	// Refused is a call without the permission or the grant.
	Refused Outcome = "refused"
)

// Version names one revision of one stored item.
type Version struct {
	Item     string `json:"item"`
	Revision int64  `json:"revision"`
}

// Call is one recorded call. A search is recorded once per item it found, and
// once without an item for each resource where it found none.
type Call struct {
	ID        int64    `json:"id"`
	JobRunID  string   `json:"jobRunId"`
	API       API      `json:"api"`
	Resource  Resource `json:"resource"`
	Operation string   `json:"operation"`
	Outcome   Outcome  `json:"outcome"`
	// Element names the element layer the call addressed, as type/id.
	Element string `json:"element,omitempty"`
	// Key is the item's key, or the prefix of a listing.
	Key   string `json:"key,omitempty"`
	Query string `json:"query,omitempty" doc:"The words of a search."`
	// Version is what the call read or wrote, Before what a change replaced.
	Version *Version  `json:"version,omitempty"`
	Before  *Version  `json:"before,omitempty"`
	At      time.Time `json:"at"`
}

// Caller is the job a call is recorded for. The zero Caller is a person, whose
// calls no run records.
type Caller struct {
	RunID    string
	JobRunID string
	API      API
}

func (c Caller) IsJob() bool { return c.JobRunID != "" }

// Filter selects a run's calls, newest first.
type Filter struct {
	RunID     string
	JobRunIDs []string // Nil selects every job.
	API       API
	Resource  Resource
	Outcome   Outcome
	Operation string
	// Changes selects reads when false, changes when true.
	Changes *bool
	Item    string
	Key     string
	// Text matches part of a key or of a search.
	Text   string
	Before int64
	Limit  int
}

type Page struct {
	Calls []Call
	// Next continues the page as Before, or is zero on the last page.
	Next int64
}

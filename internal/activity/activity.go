// Package activity records the calls the jobs of a run make, through the
// context and through the standard API, with an outcome for each. A recorded
// revision stays readable as long as the record exists.
package activity

import (
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

var ErrInvalid = errors.New("invalid activity request")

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
	// Files are global files, with an element's changes.
	Files   Resource = "files"
	Scratch Resource = "scratch"
	// Attachments are the files of a knowledge entry.
	Attachments Resource = "attachments"
	Input       Resource = "input"
	Output      Resource = "output"
	// Definitions are the files published with the workflows.
	Definitions Resource = "resources"
	// StandardAPI is any other request to the standard API, keyed by its method
	// and path.
	StandardAPI Resource = "api"
)

// Operation names what a call did. Every other operation changes something.
const (
	List   = "list"
	Read   = "read"
	Search = "search"
	Write  = "write"
	Delete = "delete"
	Label  = "label"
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
	API       API      `json:"api" enum:"context,standard"`
	Resource  Resource `json:"resource" enum:"memory,knowledge,files,scratch,attachments,input,output,resources,api"`
	Operation string   `json:"operation" enum:"read,list,search,write,delete,label"`
	Outcome   Outcome  `json:"outcome" enum:"retained,unretained,refused" doc:"unretained is a context write the job's access does not grant, kept in this record only. refused is any other call its access or its roles do not grant."`
	// Element names the element layer the call addressed, as type/id.
	Element string `json:"element,omitempty"`
	// Key is the item's key, or the prefix of a listing.
	Key       string `json:"key,omitempty"`
	Query     string `json:"query,omitempty" doc:"The words of a search."`
	Submitted string `json:"submitted,omitempty" doc:"Inline JSON sent with an output, an action or an unretained label change."`
	// Version is what the call read or wrote, Before what a change replaced:
	// revisions of an entry or of a file, by the resource.
	Version *Version `json:"version,omitempty"`
	Before  *Version `json:"before,omitempty"`
	// ContentRemoved says that the lifecycle dropped what an unretained write
	// sent.
	ContentRemoved bool      `json:"contentRemoved,omitempty" doc:"The lifecycle deleted what this unretained write sent."`
	At             time.Time `json:"at"`
	// Group is the command the call belongs to, when it makes several.
	Group *Group `json:"group,omitempty"`
}

// Group is one command that transfers several files.
type Group struct {
	ID        string `json:"id"`
	Operation string `json:"operation" enum:"get,put,sync"`
	// Root is the address the command names.
	Root string `json:"root"`
	// Count is the number of calls a grouped list stands for.
	Count int `json:"count,omitempty"`
}

// Check validates a group a client names.
func (g Group) Check() error {
	if raw, err := hex.DecodeString(g.ID); err != nil || len(raw) != 16 || len(g.Root) > 2048 || !utf8.ValidString(g.Root) || strings.ContainsRune(g.Root, 0) ||
		!slices.Contains([]string{"get", "put", "sync"}, g.Operation) {
		return fmt.Errorf("invalid transfer group: %w", ErrInvalid)
	}
	return nil
}

// Caller is the job a call is recorded for. The zero Caller is a person, whose
// calls no run records.
type Caller struct {
	RunID    string
	JobRunID string
	API      API
	// Group is set when the request belongs to a longer command.
	Group *Group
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
	Text string
	// Prefix is the beginning of a key.
	Prefix string
	// GroupID selects the calls of one command. Grouped shows each command
	// once, as its latest call.
	GroupID string
	Grouped bool
	Before  int64
	Limit   int
}

type Page struct {
	Calls []Call
	// Next continues the page as Before, or is zero on the last page.
	Next int64
}

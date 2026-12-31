package definitions

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"code.kilantis.com/ordos/internal/workflow"
)

// Definitions groups the declarations published together. Drafts may be incomplete.
type Definitions struct {
	Workflows map[string]workflow.Spec[Job]
	Endpoints map[string]EndpointDeclaration
	// Variables are text values by name, common to every workflow of the
	// definitions.
	Variables map[string]Variable `json:",omitempty"`
	// Experiments split elements between arms, which give some variables
	// different values.
	Experiments map[string]Experiment `json:",omitempty"`
	// Prompts are the prompts of the project, by name, which every
	// workflow reads unless it declares its own of the same name.
	Prompts map[string]string `json:",omitempty"`
	// Context is the prompt of the project that every agent command
	// receives before its own, unless a layer declares inheritContext false.
	Context Prompt `json:",omitempty"`
	// Elements declares, by element type, the counters and sections of the
	// element page.
	Elements map[string]ElementDeclaration `json:",omitempty"`
}

// Draft contains working definitions. Several drafts can exist; each save
// replaces a draft's contents and records a new revision.
type Draft struct {
	// AssetsETag identifies the asset snapshot returned on creation and detailed reads.
	AssetsETag string
	ID         string
	Revision   int64
	// Name is the optional name given at creation.
	Name string
	// BaseVersion is the published version the draft started from, or last
	// updated from; zero when no version existed.
	BaseVersion int64
	// CreatedBy is the author of the draft's first revision, when recorded.
	CreatedBy string
	// Author and SavedAt identify who wrote this revision and when, when
	// recorded.
	Author      string
	SavedAt     time.Time
	Definitions Definitions
}

// DraftEdit identifies the caller writing a draft revision and the time of the write.
type DraftEdit struct {
	Author string
	At     time.Time
	Allow  AllowPaths
}

// AllowPaths decides, in the transaction that makes a change, whether its author
// may affect these paths of the definitions. Nil allows every path.
type AllowPaths func(paths []string) error

// DraftStart describes a new draft: its optional name and the version it
// copies, zero for the current version.
type DraftStart struct {
	Name string
	From int64
	// Empty starts from no definitions and no assets, without a version.
	Empty bool
}

// MaxDraftNameChars bounds a draft name.
const MaxDraftNameChars = 100

// CheckDraftName refuses a draft name longer than MaxDraftNameChars, with
// surrounding spaces, or with characters other than printable UTF-8 text.
func CheckDraftName(name string) error {
	switch {
	case !utf8.ValidString(name) || strings.ContainsFunc(name, unicode.IsControl):
		return &Refusal{Faults: []Fault{{Field: "name", Want: "printable UTF-8 text", Got: fmt.Sprintf("%d bytes", len(name))}}}
	case utf8.RuneCountInString(name) > MaxDraftNameChars:
		return &Refusal{Faults: []Fault{{Field: "name", Want: fmt.Sprintf("at most %d characters", MaxDraftNameChars), Got: fmt.Sprintf("%d characters", utf8.RuneCountInString(name))}}}
	case strings.TrimSpace(name) != name:
		return &Refusal{Faults: []Fault{{Field: "name", Want: "no space at the start or the end", Got: fmt.Sprintf("%q", name)}}}
	}
	return nil
}

var (
	ErrDraftChanged = errors.New("draft changed; reload it before saving or publishing")
	ErrNoDraft      = errors.New("definitions draft does not exist")
	ErrDraftBehind  = errors.New("draft started from an earlier version")
)

// DraftBehindError refuses to publish a draft that started from a version
// other than the current one, unless the publication takes it as it is. It
// matches ErrDraftBehind.
type DraftBehindError struct {
	Base, Current int64
}

func (e *DraftBehindError) Error() string {
	return fmt.Sprintf("draft started from version %d and the current version is %d: rebase it on version %d or publish it as it is", e.Base, e.Current, e.Current)
}

func (e *DraftBehindError) Unwrap() error { return ErrDraftBehind }

// DraftChangedError refuses a save or publication based on a revision the
// draft no longer has. It describes the current revision and matches
// ErrDraftChanged.
type DraftChangedError struct {
	Revision int64
	// Author and SavedAt are empty when the current revision has none.
	Author  string
	SavedAt time.Time
}

func (e *DraftChangedError) Error() string {
	current := fmt.Sprintf("revision %d", e.Revision)
	if e.Author != "" {
		current += " saved by " + e.Author
	}
	if !e.SavedAt.IsZero() {
		current += " at " + e.SavedAt.UTC().Format(time.RFC3339)
	}
	return "draft changed to " + current + "; reload it before saving or publishing"
}

func (e *DraftChangedError) Unwrap() error { return ErrDraftChanged }

// Changed returns the error refusing an edit based on another revision of d.
func (d Draft) Changed() *DraftChangedError {
	return &DraftChangedError{Revision: d.Revision, Author: d.Author, SavedAt: d.SavedAt}
}

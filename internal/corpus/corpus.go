// Package corpus is the text a project keeps: memories, which agents write for
// later agents, and knowledge, copies of external material. An entry is global,
// or belongs to one element's layer on top of global memory.
package corpus

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// Collection separates the kinds of text. Keys are unique within one.
type Collection string

const (
	Memory    Collection = "memory"
	Knowledge Collection = "knowledge"
)

type State string

const (
	Active State = "active"
	// Excluded keeps an entry out of every search and every job's reach until
	// a person includes it again. Rewriting it does not include it.
	Excluded State = "excluded"
	// Hidden is a layer's deletion of a global entry: the element no longer
	// sees it.
	Hidden  State = "hidden"
	Deleted State = "deleted"
)

// Source is the external material a knowledge entry copies. Two entries never
// copy the same source.
type Source struct {
	Name    string `json:"name"`
	ID      string `json:"id"`
	URL     string `json:"url,omitempty"`
	Version string `json:"version,omitempty"`
}

// Reference points at material outside the stored text.
type Reference struct {
	Type string `json:"type,omitempty"`
	ID   string `json:"id,omitempty"`
	URL  string `json:"url,omitempty"`
}

type Metadata struct {
	Summary   string      `json:"summary"`
	MediaType string      `json:"mediaType,omitempty" enum:"text/markdown,text/plain" doc:"Omission selects text/markdown."`
	Language  string      `json:"language,omitempty" doc:"Omission selects the project's documentation language."`
	Source    *Source     `json:"source,omitempty" doc:"The external material a knowledge entry copies. Required for knowledge, refused for memory."`
	Refs      []Reference `json:"refs,omitempty"`
}

// Document is what a writer provides.
type Document struct {
	Metadata
	Text string `json:"content"`
}

type Entry struct {
	ID         string     `json:"id"`
	Collection Collection `json:"collection"`
	// Element names the layer that holds the entry, as type/id. It is empty
	// for a global entry.
	Element  string `json:"element,omitempty"`
	Key      string `json:"key"`
	Revision int64  `json:"revision"`
	// ETag names the entry as its latest change left it, for If-Match.
	ETag  string `json:"etag"`
	State State  `json:"state"`
	// Base is the global revision a layer's entry started from, zero when no
	// global entry existed. Stale reports that the global entry has changed
	// since.
	Base  int64 `json:"base,omitempty"`
	Stale bool  `json:"stale,omitempty"`
	Metadata
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	UpdatedBy string    `json:"updatedBy"`
}

// ForJob returns the entry as a job sees it: its view has one version of each
// key, and does not tell which layer holds it.
func (e Entry) ForJob() Entry {
	e.Element, e.Base, e.Stale = "", 0, false
	return e
}

// SplitElement returns the type and the ID of an element named type/id.
func SplitElement(element string) (kind, id string) {
	kind, id, _ = strings.Cut(element, "/")
	return kind, id
}

// Content is an entry with its text.
type Content struct {
	Entry
	Text string `json:"content"`
}

// Match is one search result.
type Match struct {
	Entry
	Score    float64   `json:"score"`
	Excerpts []Excerpt `json:"excerpts"`
}

// Action names what made a revision.
type Action string

const (
	Write   Action = "write"
	Delete  Action = "delete"
	Hide    Action = "hide"
	Exclude Action = "exclude"
	Include Action = "include"
)

// Revision is one change of an entry. Available reports that its text can
// still be read.
type Revision struct {
	Revision  int64     `json:"revision"`
	Action    Action    `json:"action"`
	Actor     string    `json:"actor"`
	At        time.Time `json:"at"`
	Available bool      `json:"available"`
}

type Page[T any] struct {
	Items []T    `json:"items"`
	Next  string `json:"next,omitempty"`
}

var (
	ErrInvalid  = errors.New("invalid request")
	ErrNotFound = errors.New("not found")
	ErrExists   = errors.New("already exists")
	// ErrSourceTaken reports a source another entry already copies.
	ErrSourceTaken = fmt.Errorf("another entry copies this source: %w", ErrExists)
	ErrConflict    = errors.New("revision conflict")
	ErrForbidden   = errors.New("access denied")
	// ErrIndexUnavailable reports that the embedding index cannot answer now.
	ErrIndexUnavailable = errors.New("index unavailable")
)

// ValidationError identifies an invalid field without retaining its submitted value.
type ValidationError struct {
	Field   string
	Problem string
}

func (e *ValidationError) Error() string { return e.Field + ": " + e.Problem }
func (e *ValidationError) Unwrap() error { return ErrInvalid }

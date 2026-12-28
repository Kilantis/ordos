// Package objects is the model of the files an ordos project holds: an Address
// pairs a namespace with a key, an Object describes the bytes at that address,
// and Access declares what a job may read and write. Storing and serving the
// bytes belongs to the store and cache subpackages; keeping them belongs to
// blobstore.
package objects

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var (
	ErrNotFound = errors.New("resource not found")
	// ErrConflict means the address does not hold the version the caller read.
	ErrConflict = errors.New("resource version conflict")
	ErrReadOnly = errors.New("resource collection is read-only")
	ErrInvalid  = errors.New("invalid resource request")
	// ErrTooLarge means the request was well formed and refused for its size
	// alone, which the API answers with 413 rather than 400.
	ErrTooLarge = errors.New("resource exceeds a configured limit")
)

// Files is the namespace of the global files.
const Files = "files"

// Layer is the namespace of the files an element, named type/id, changed.
func Layer(element string) string { return layerPrefix + element }

const layerPrefix = "element/"

// Scratch is the namespace of the files the jobs of a run share.
func Scratch(runID string) string { return "run/" + runID + "/scratch" }

// Attachments is the namespace of the files of a knowledge entry.
func Attachments(key string) string { return "knowledge/" + key }

// LayerElement returns the element whose layer a namespace holds, or nothing.
func LayerElement(namespace string) string {
	if element, ok := strings.CutPrefix(namespace, layerPrefix); ok {
		return element
	}
	return ""
}

type Address struct {
	Namespace string
	Key       string
}

// FileState identifies the content and permissions of a file across copies.
type FileState struct {
	Kind string
	Mode uint32
	ETag string
}

// Object describes stored bytes.
type Object struct {
	ID        string `json:"id"`
	Revision  int64  `json:"revision"`
	Namespace string `json:"-"`
	Key       string `json:"key"`
	// Element names the element that changed the file, as type/id, empty for
	// every other file.
	Element   string            `json:"element,omitempty"`
	ETag      string            `json:"etag"`
	Kind      string            `json:"kind" enum:"file,symlink,chunked,hidden" doc:"chunked is a large file. hidden marks a global file the element deleted for itself."`
	Size      int64             `json:"size"`
	Mode      uint32            `json:"mode"`
	Target    string            `json:"target,omitempty"`
	UpdatedAt time.Time         `json:"updatedAt"`
	Labels    map[string]string `json:"labels,omitempty"`
	// Base is the ETag of the global file an element's version accounts for,
	// empty when there was none.
	Base string `json:"base,omitempty"`
	// Stale means the global file has changed since.
	Stale bool `json:"stale,omitempty"`
	// Created means the change that returned the file replaced nothing.
	Created bool `json:"-"`
}

// ForJob returns the file as a job sees it: its view has one version of each
// key, and does not tell which layer holds it.
func (o Object) ForJob() Object {
	o.Element, o.Base, o.Stale = "", "", false
	return o
}

const (
	File    = "file"
	Symlink = "symlink"

	// Chunked is a file stored as an ordered sequence of content-addressed
	// chunks. The store alone decides it from the content it is given.
	Chunked = "chunked"
	// Hidden marks, in an element's layer, a global file the element does not
	// see.
	Hidden = "hidden"
)

// Condition is what must hold for a change to apply. The zero Condition
// accepts any state.
type Condition struct {
	// Create requires a free key.
	Create bool
	// ETag requires the object at the key to still have it.
	ETag string
}

// Check compares the condition with the object at the key, if any. A key that
// only hides a global file is free.
func (c Condition) Check(current *Object) error {
	if c.Create && current != nil && current.Kind != Hidden || c.ETag != "" && (current == nil || current.ETag != c.ETag) {
		return ErrConflict
	}
	return nil
}

type ListOptions struct {
	Prefix    string
	Delimiter string
	Cursor    string
	Limit     int
	// Sort names the column a page is ordered by and Order the direction. The
	// default is by key, ascending. The key breaks the ties of the others.
	Sort  string
	Order string
	// Labels keeps the objects carrying each named label with exactly that
	// value; LabelPrefixes, those whose named label starts with the text. An
	// empty value in Labels matches a label set to the empty string.
	Labels        map[string]string
	LabelPrefixes map[string]string
	// Text keeps the objects whose key or a label's value contains it.
	Text          string
	UpdatedAfter  time.Time
	UpdatedBefore time.Time
}

const (
	ByKey      = "key"
	BySize     = "size"
	ByUpdated  = "updated"
	Ascending  = "asc"
	Descending = "desc"
)

type Page struct {
	Items    []Object
	Prefixes []string
	Next     string
}

type Range struct {
	Offset int64
	Length int64
}

func (r Range) Validate() error {
	if r.Offset < 0 || r.Length < -1 {
		return fmt.Errorf("offset must be nonnegative and length at least -1: %w", ErrInvalid)
	}
	return nil
}

// Key validates an object name without interpreting it as a filesystem path.
func Key(key string) (string, error) {
	if key == "" || len(key) > 1024 || !utf8.ValidString(key) || strings.ContainsFunc(key, unicode.IsControl) {
		return "", fmt.Errorf("key must contain 1–1024 UTF-8 bytes without control characters: %w", ErrInvalid)
	}
	return key, nil
}

// Package objects is the model of the addressable objects an ordos project holds: an
// Address pairs a namespace with a key, an Object carries the metadata of the
// bytes at that address, and Access declares which scopes a job may read and
// write. Storing and serving the bytes belongs to the store and cache
// subpackages; keeping them belongs to blobstore.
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
	ErrConflict = errors.New("resource version conflict")
	ErrReadOnly = errors.New("resource collection is read-only")
	ErrInvalid  = errors.New("invalid resource request")
	// ErrTooLarge means the request was well formed and refused for its size
	// alone, which the API answers with 413 rather than 400.
	ErrTooLarge = errors.New("resource exceeds a configured limit")
)

type Address struct {
	Namespace string
	Key       string
}

// Object describes stored bytes. Metadata contains labels when requested or captured.
type Object struct {
	ID        string            `json:"id"`
	Revision  int64             `json:"revision"`
	Namespace string            `json:"namespace"`
	Key       string            `json:"key"`
	ETag      string            `json:"etag"`
	Kind      string            `json:"kind"`
	Size      int64             `json:"size"`
	Mode      uint32            `json:"mode"`
	Target    string            `json:"target,omitempty"`
	UpdatedAt time.Time         `json:"updatedAt"`
	Metadata  map[string]string `json:"metadata,omitempty"`
}

const (
	File    = "file"
	Symlink = "symlink"

	// Chunked names an object stored as an ordered sequence of
	// content-addressed chunks rather than one whole-object blob (see
	// objects/store's putContent). It is never a valid input Kind for Put:
	// the store alone decides File vs Chunked from the content it is given.
	Chunked = "chunked"
)

// An empty condition creates only. Force bypasses version checks, not access checks.
type Condition struct {
	ETag            string
	Force           bool
	RequireExisting bool
}

func (c Condition) Validate() error {
	if c.Force && c.ETag != "" {
		return fmt.Errorf("force and ETag cannot be combined: %w", ErrInvalid)
	}
	return nil
}

type ListOptions struct {
	Prefix    string
	Delimiter string
	Cursor    string
	Limit     int
	// Sort names the column a page is ordered by, ByKey or BySize, and Order
	// the direction, Ascending or Descending. Empty selects the defaults,
	// ByKey and Ascending. Size is not unique, so a page ordered by it is
	// ordered by (size, key) and its cursor carries both.
	Sort  string
	Order string
	// Metadata keeps only the objects carrying each named label with exactly
	// that value; MetaPrefixes, only those whose named label starts with the
	// given text. Both are index ranges over (namespace, name, value). An
	// empty value in Metadata matches the label set to the empty string, which
	// is a label the object carries; it does not mean "any value".
	Metadata     map[string]string
	MetaPrefixes map[string]string
	// IncludeMetadata fills each returned object's Metadata. Without it the field
	// is absent, which says the listing did not report labels, not that the
	// objects have none.
	IncludeMetadata bool
}

const (
	ByKey      = "key"
	BySize     = "size"
	Ascending  = "asc"
	Descending = "desc"
)

type Page struct {
	Items    []Object `json:"items"`
	Prefixes []string `json:"prefixes"`
	Next     string   `json:"next,omitempty"`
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

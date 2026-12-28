package corpus

import (
	"context"
	"time"
)

// IndexFormatVersion changes whenever stored passages or embeddings must be
// computed again with an unchanged model.
const IndexFormatVersion = "passages-1"

type Tokens struct {
	Count   int
	Offsets [][2]int
}

type Embedder interface {
	Tokenize(context.Context, string) (Tokens, error)
	Embed(context.Context, string, bool) ([]float32, error)
	Close() error
}

type ModelLimits struct {
	Tokens, InputBytes, Overlap int
	PassagePrefix               string
}

type Span struct {
	Start int64 `json:"start"`
	End   int64 `json:"end"`
}

type Chunk struct {
	Span
	Section string `json:"section"`
}

type Excerpt struct {
	Chunk
	Passage string `json:"passage"`
	Text    string `json:"text"`
}

// QueryVector is an embedded search query, comparable only with embeddings
// computed under the same fingerprint.
type QueryVector struct {
	Values      []float32
	Fingerprint string
}

// IndexWork is one entry to embed. AttemptID identifies the queued
// attempt across replacements, retries and rebuilds.
type IndexWork struct {
	Entry     string
	Title     string
	MediaType string
	Language  string
	Text      string
	AttemptID []byte
}

// EmbeddedPassage is a part of an entry's text with its embedding.
type EmbeddedPassage struct {
	Chunk
	Vector []float32
}

// IndexResult holds an entry's passages, or why they could not be computed. A
// permanent failure is not retried.
type IndexResult struct {
	Work      IndexWork
	Passages  []EmbeddedPassage
	Failure   string
	Permanent bool
}

// IndexStore keeps the queue and the embeddings the engine computes.
type IndexStore interface {
	IndexReady(ctx context.Context, fingerprint string) (bool, error)
	IndexWork(ctx context.Context, fingerprint string, limit int) ([]IndexWork, error)
	SaveIndex(context.Context, IndexResult) error
}

type IndexStatus struct {
	State       string     `json:"state"`
	Error       string     `json:"error,omitempty"`
	Attempts    int        `json:"attempts,omitempty"`
	NextAttempt *time.Time `json:"nextAttempt,omitempty"`
}

type IndexCount struct {
	State    string `json:"state"`
	Entries  int64  `json:"entries"`
	Passages int64  `json:"passages"`
}

type IndexRequest struct {
	ID    string `json:"id"`
	Entry string `json:"entry,omitempty"`
	State string `json:"state"`
}

type IndexOverview struct {
	Disk       DiskUsage     `json:"disk"`
	Engine     EngineStatus  `json:"engine"`
	Counts     []IndexCount  `json:"counts"`
	Rebuilding bool          `json:"rebuilding"`
	Request    *IndexRequest `json:"request,omitempty"`
}

// DiskUsage is what search adds to the entries themselves: their embeddings,
// in the database, and the embedding model's files.
type DiskUsage struct {
	IndexBytes int64 `json:"indexBytes"`
	ModelBytes int64 `json:"modelBytes"`
}

package corpus

import (
	"context"
	"time"
)

type IndexSnapshot struct {
	Epoch, Fingerprint, LastBatch, PendingBatch string
	Checkpoint                                  int64
	Rebuilding                                  bool
	ResetRequested                              bool
	Request                                     string
}

type IndexStatus struct {
	State           string     `json:"state"`
	IndexedRevision int64      `json:"indexedRevision"`
	Error           string     `json:"error,omitempty"`
	Attempts        int        `json:"attempts,omitempty"`
	NextAttempt     *time.Time `json:"nextAttempt,omitempty"`
}

// IndexWork is one entry the indexer has to embed: its identity, the text to
// embed, and what the index already holds for it.
type IndexWork struct {
	ID                string
	Scope             Scope
	Key               string
	SourceName        string
	Title             string
	MediaType         string
	Text              string
	Language          string
	State             State
	Revision          int64
	Hash, IndexedHash string
	Request           string
	IndexedRevision   int64
	Force             bool
}

// Payload is what the vector index stores beside a point, for filtering.
func (w IndexWork) Payload() Payload {
	return Payload{Scope: w.Scope.String(), Key: w.Key, SourceName: w.SourceName, Language: w.Language}
}

type IndexPlan struct {
	Work      IndexWork
	Chunks    []Chunk
	Reuse     bool
	Failure   string
	Permanent bool
}

type StoredPoint struct {
	ID uint64
	Chunk
}

type IndexEntry struct {
	IndexPlan
	Points []StoredPoint
	OldIDs []uint64
}

type IndexBatch struct {
	Snapshot IndexSnapshot
	ID       string
	Entries  []IndexEntry
}

type IndexFailure struct {
	Entry     string
	Reason    string
	Permanent bool
}

// IndexStore registers exact point IDs before native writes and acknowledges
// only flushed batches. These operations belong to the single background indexer.
type IndexStore interface {
	IndexSnapshot(context.Context) (IndexSnapshot, error)
	ResetIndex(context.Context, string, string) (IndexSnapshot, error)
	IndexWork(context.Context, int) ([]IndexWork, error)
	PrepareIndex(context.Context, []IndexPlan) (IndexBatch, error)
	CompleteIndex(context.Context, IndexBatch, []IndexFailure) error
	PendingPoints(context.Context, string) ([]uint64, error)
	RecoverIndex(context.Context, string) error
	FinishRebuild(context.Context) (bool, error)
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
	Disk       *DiskUsage    `json:"disk,omitempty"`
	Engine     EngineStatus  `json:"engine"`
	Counts     []IndexCount  `json:"counts"`
	Rebuilding bool          `json:"rebuilding"`
	Request    *IndexRequest `json:"request,omitempty"`
}

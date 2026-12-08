package objects

import "time"

// ActivityFilter selects successful worker object operations, newest first.
type ActivityFilter struct {
	ObjectID  string
	JobRunIDs []string
	RunID     string
	JobRunID  string
	Grouped   bool
	GroupID   string
	Operation string
	Direction string
	Text      string
	Namespace string
	Scope     Scope
	Key       string
	Prefix    string
	Before    int64
	Limit     int
}

type Operation struct {
	ObjectID       string `json:"objectId,omitempty"`
	Revision       int64  `json:"revision,omitempty"`
	BeforeRevision int64  `json:"beforeRevision,omitempty"`
	ID             int64  `json:"id"`
	RunID          string `json:"runId"`
	JobRunID       string `json:"jobRunId"`
	Operation      string `json:"operation"`
	GroupCount     int    `json:"groupCount,omitempty"`
	GroupID        string `json:"groupId,omitempty"`
	GroupOperation string `json:"groupOperation,omitempty"`
	GroupRoot      string `json:"groupRoot,omitempty"`
	Namespace      string `json:"namespace"`
	Key            string `json:"key"`
	// BeforeKey is the key a rename moved the object away from. Every other
	// operation leaves it empty: they address one key and do not move it.
	BeforeKey  string    `json:"beforeKey,omitempty"`
	ETag       string    `json:"etag,omitempty"`
	BeforeETag string    `json:"beforeETag,omitempty"`
	At         time.Time `json:"at"`
}

type ActivityPage struct {
	Items []Operation `json:"items"`
	Next  int64       `json:"next,omitempty"`
}

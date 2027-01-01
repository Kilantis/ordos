package access

import (
	"errors"
	"time"
)

var (
	ErrNoParameter      = errors.New("parameter not found")
	ErrInvalidParameter = errors.New("invalid parameter")
	ErrParameterInUse   = errors.New("parameter is referenced by a definition or an active run")
)

// ParameterMetadata includes a bounded preview for collection views.
type ParameterMetadata struct {
	Preview   string    `json:"preview"`
	Name      string    `json:"name"`
	UpdatedAt time.Time `json:"updatedAt"`
	ETag      string    `json:"etag"`
}

// Parameter carries the stored value. Parameters hold configuration rather than
// credentials: readers see the value, and runtime output is not masked for it.
type Parameter struct {
	Name      string    `json:"name"`
	Value     string    `json:"value"`
	UpdatedAt time.Time `json:"updatedAt"`
	ETag      string    `json:"etag"`
}

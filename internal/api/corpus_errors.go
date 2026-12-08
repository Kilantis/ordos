package api

import (
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"code.kilantis.com/ordos/internal/corpus"
)

// corpusETag identifies one revision of one stored entry, for knowledge entries and
// memories alike: both are addressed by an opaque ID plus a revision number.
func corpusETag(id string, revision int64) string {
	return `"` + base64.RawURLEncoding.EncodeToString([]byte(id+":"+strconv.FormatInt(revision, 10))) + `"`
}

func corpusPrecondition(id, etag string) (int64, error) {
	if etag == "" {
		return 0, Refuse(PreconditionRequired, "If-Match is required")
	}
	if len(etag) > 256 || len(etag) < 3 || etag[0] != '"' || etag[len(etag)-1] != '"' {
		return 0, Refuse(InvalidArgument, "If-Match must contain one strong ETag")
	}
	data, err := base64.RawURLEncoding.DecodeString(etag[1 : len(etag)-1])
	if err != nil {
		return 0, Refuse(InvalidArgument, "If-Match must contain one strong ETag")
	}
	owner, value, ok := strings.Cut(string(data), ":")
	revision, err := strconv.ParseInt(value, 10, 64)
	if !ok || err != nil || revision < 1 || corpusETag(owner, revision) != etag {
		return 0, Refuse(InvalidArgument, "invalid ETag")
	}
	if owner != id {
		return 0, &Failure{status: http.StatusPreconditionFailed, ErrorCode: RevisionConflict, Message: "the ETag belongs to another entry"}
	}
	return revision, nil
}

func validationFailure(err error) *Failure {
	var invalid *corpus.ValidationError
	if errors.As(err, &invalid) {
		return Refuse(InvalidArgument, invalid.Error(), WithFieldViolations(FieldViolation{
			Field: invalid.Field, Code: InvalidArgument, Description: invalid.Problem,
		}))
	}
	return nil
}

func knowledgeFailure(err error, mutation bool) *Failure {
	if failure := validationFailure(err); failure != nil {
		return failure
	}
	switch {
	case errors.Is(err, corpus.ErrConflict):
		failure := Refuse(RevisionConflict, "the knowledge entry revision has changed")
		if mutation {
			failure.status = http.StatusPreconditionFailed
		}
		return failure
	case errors.Is(err, corpus.ErrNotFound):
		return Refuse(KnowledgeEntryNotFound, "knowledge entry not found")
	case errors.Is(err, corpus.ErrExists):
		return Refuse(KnowledgeEntryExists, "knowledge entry identity or source already exists")
	case errors.Is(err, corpus.ErrDeleted):
		return Refuse(KnowledgeEntryDeleted, "knowledge entry is deleted")
	case errors.Is(err, corpus.ErrForbidden):
		return Refuse(Forbidden, "knowledge entry access denied")
	case errors.Is(err, corpus.ErrIndexUnavailable):
		return Refuse(IndexUnavailable, "knowledge entry index unavailable")
	case errors.Is(err, corpus.ErrInvalid):
		return Refuse(InvalidArgument, err.Error())
	}
	return nil
}

func memoryFailure(err error, mutation bool) *Failure {
	if failure := validationFailure(err); failure != nil {
		return failure
	}
	switch {
	case errors.Is(err, corpus.ErrConflict):
		failure := Refuse(RevisionConflict, "the memory revision has changed")
		if mutation {
			failure.status = http.StatusPreconditionFailed
		}
		return failure
	case errors.Is(err, corpus.ErrNotFound):
		return Refuse(MemoryNotFound, "memory not found")
	case errors.Is(err, corpus.ErrExists):
		return Refuse(MemoryExists, "memory identity already exists")
	case errors.Is(err, corpus.ErrDeleted):
		return Refuse(MemoryDeleted, "memory is deleted")
	case errors.Is(err, corpus.ErrForbidden):
		return Refuse(Forbidden, "memory access denied")
	case errors.Is(err, corpus.ErrIndexUnavailable):
		return Refuse(IndexUnavailable, "memory index unavailable")
	case errors.Is(err, corpus.ErrInvalid):
		return Refuse(InvalidArgument, err.Error())
	}
	return nil
}

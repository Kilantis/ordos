package api

import (
	"code.kilantis.com/ordos/internal/corpus"
	"errors"
	"testing"
)

func TestKnowledgeETagPreconditions(t *testing.T) {
	etag := corpusETag("doc", 3)
	if revision, err := corpusPrecondition("doc", etag); err != nil || revision != 3 {
		t.Fatalf("valid ETag: %d %v", revision, err)
	}
	for _, value := range []string{"*", "W/" + etag, etag + "," + etag, `"bad"`, corpusETag("doc", 0)} {
		_, err := corpusPrecondition("doc", value)
		var failure *Failure
		if !errors.As(err, &failure) || failure.GetStatus() != 400 {
			t.Fatalf("ETag %q: %v", value, err)
		}
	}
	_, err := corpusPrecondition("other", etag)
	var failure *Failure
	if !errors.As(err, &failure) || failure.GetStatus() != 412 {
		t.Fatalf("cross-entry ETag: %v", err)
	}
}

func TestMemoryFailureCodes(t *testing.T) {
	for _, tc := range []struct {
		err    error
		code   Code
		status int
	}{
		{corpus.ErrNotFound, MemoryNotFound, 404},
		{corpus.ErrExists, MemoryExists, 409},
		{corpus.ErrDeleted, MemoryDeleted, 409},
	} {
		failure := memoryFailure(tc.err, false)
		if failure == nil || failure.ErrorCode != tc.code || failure.GetStatus() != tc.status {
			t.Fatalf("%v: %+v", tc.err, failure)
		}
	}
}

package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"time"
	"unicode/utf8"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/configuration"
	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/knowledge"
	"code.kilantis.com/ordos/internal/memories"
	"github.com/danielgtaylor/huma/v2"
)

// Corpus opens knowledge entry and memory sessions and manages run attribution.
type Corpus interface {
	OpenKnowledge(context.Context, access.Caller, *access.Job) (KnowledgeSession, error)
	OpenMemories(context.Context, access.Caller, *access.Job) (MemorySession, error)
	CheckKnowledgeRun(context.Context, string) error

	// ForgetRunActivity deletes a run's knowledge entry and memory read references and activity.
	ForgetRunActivity(context.Context, string) error
}

type KnowledgeSession struct {
	Service *knowledge.Service
	Limits  configuration.TextLimits
}

type MemorySession struct {
	Service *memories.Service
	Limits  configuration.TextLimits
}

type knowledgeSessionKey struct{}
type memorySessionKey struct{}

func knowledgeSession(ctx context.Context) KnowledgeSession {
	return ctx.Value(knowledgeSessionKey{}).(KnowledgeSession)
}

func memorySession(ctx context.Context) MemorySession {
	return ctx.Value(memorySessionKey{}).(MemorySession)
}

// corpusHTTPContext renames huma.Context so corpusBodyContext can embed it:
// embedding huma.Context directly would give the field the same name as the
// interface's own Context method, which Go rejects.
type corpusHTTPContext interface{ huma.Context }

type corpusBodyContext struct {
	corpusHTTPContext
	body io.Reader
}

func (c corpusBodyContext) BodyReader() io.Reader { return c.body }

// corpusBody buffers a request body under the configured size limit, so a
// handler never reads an unbounded stream from a client.
func (s *Server) corpusBody(ctx huma.Context, limits configuration.TextLimits) (huma.Context, error) {
	if body := ctx.BodyReader(); body != nil && ctx.Method() != http.MethodGet && ctx.Method() != http.MethodHead && ctx.Method() != http.MethodDelete {
		if timeout := ctx.Operation().BodyReadTimeout; timeout > 0 {
			_ = ctx.SetReadDeadline(time.Now().Add(timeout))
			defer ctx.SetReadDeadline(time.Time{})
		}
		limit := int64(limits.RequestKiB) * 1024
		data, err := io.ReadAll(io.LimitReader(body, limit+1))
		if err != nil {
			return ctx, Refuse(InvalidArgument, "could not read request body")
		}
		if int64(len(data)) > limit {
			return ctx, failureOf(http.StatusRequestEntityTooLarge, "request exceeds the configured size limit")
		}
		return corpusBodyContext{corpusHTTPContext: ctx, body: bytes.NewReader(data)}, nil
	}
	return ctx, nil
}

// corpusOpErrors adds revision, size and precondition failures.
func corpusOpErrors() []int {
	return append([]int{http.StatusPreconditionFailed, http.StatusRequestEntityTooLarge, http.StatusPreconditionRequired}, refusals...)
}

// corpusCursor binds a pagination cursor to the query that produced it.
func corpusCursor(query any) string {
	data, _ := json.Marshal(query)
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func retainedContentPage(text string, offset int64, limit int) (string, *int64, error) {
	if offset < 0 || offset > int64(len(text)) || limit < 4 || offset < int64(len(text)) && !utf8.RuneStart(text[offset]) {
		return "", nil, &corpus.ValidationError{Field: "page", Problem: "requires a UTF-8 boundary and at least 4 bytes"}
	}
	end := min(int64(len(text)), offset+int64(limit))
	for end < int64(len(text)) && !utf8.RuneStart(text[end]) {
		end--
	}
	var next *int64
	if end < int64(len(text)) {
		next = &end
	}
	return text[offset:end], next, nil
}

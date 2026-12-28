package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strconv"
	"time"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/activity"
	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/corpus/store"
	"code.kilantis.com/ordos/internal/layers"
	"code.kilantis.com/ordos/internal/objects"
	"github.com/danielgtaylor/huma/v2"
)

// Corpus gives access to the entries of memory and knowledge.
type Corpus interface {
	// Entries binds the store to a person's or a service account's request.
	Entries(access.Caller) *store.Store
	// JobEntries binds the store to a job's request and returns what the job
	// may use. It refuses a job that has ended.
	JobEntries(context.Context, access.Job) (*store.Store, corpus.JobContext, error)
	// MaxEntryBytes bounds the content of the collection's entries.
	MaxEntryBytes(corpus.Collection) int
}

// entrySchemaNames keeps the types of memory and knowledge apart from the
// entries of elements and other types of the same name.
var entrySchemaNames = map[reflect.Type]string{
	reflect.TypeFor[corpus.Entry]():            "TextEntry",
	reflect.TypeFor[corpus.Document]():         "TextEntryDocument",
	reflect.TypeFor[corpus.Content]():          "TextEntryContent",
	reflect.TypeFor[entryDetail]():             "TextEntryDetail",
	reflect.TypeFor[entryContent]():            "ContextEntryContent",
	reflect.TypeFor[objects.Object]():          "File",
	reflect.TypeFor[filePage]():                "FilePage",
	reflect.TypeFor[fileChange]():              "ContextFileChange",
	reflect.TypeFor[corpus.Source]():           "TextEntrySource",
	reflect.TypeFor[corpus.Reference]():        "TextEntryReference",
	reflect.TypeFor[corpus.Revision]():         "TextEntryRevision",
	reflect.TypeFor[pageOf[corpus.Revision]](): "TextEntryRevisionPage",
	reflect.TypeFor[store.Item]():              "TextEntryItem",
	reflect.TypeFor[pageOf[store.Item]]():      "TextEntryPage",
	reflect.TypeFor[pageOf[corpus.Entry]]():    "ContextEntryPage",
	reflect.TypeFor[contextChange]():           "ContextEntryChange",
	reflect.TypeFor[EntrySearch]():             "TextSearch",
	reflect.TypeFor[corpus.Match]():            "TextSearchMatch",
	reflect.TypeFor[store.SearchResult]():      "TextSearchResult",
	reflect.TypeFor[contextLayer]():            "Context",
	reflect.TypeFor[pageOf[contextLayer]]():    "ContextPage",
	reflect.TypeFor[activity.Version]():        "ActivityVersion",
}

// Family is one set of entries: a collection's global entries, or the layers
// of the elements.
type entryFamily struct {
	collection corpus.Collection
	layers     bool
	// path is the family's collection route, name its operation ID suffix and
	// noun how the documentation calls one entry.
	path, name, noun          string
	list, get, update, delete access.Permission
}

var entryFamilies = []entryFamily{
	{collection: corpus.Memory, path: "/memories", name: "memories", noun: "global memory",
		list: access.MemoriesList, get: access.MemoriesGet, update: access.MemoriesUpdate, delete: access.MemoriesDelete},
	{collection: corpus.Knowledge, path: "/knowledge", name: "knowledge", noun: "knowledge entry",
		list: access.KnowledgeList, get: access.KnowledgeGet, update: access.KnowledgeUpdate, delete: access.KnowledgeDelete},
	{collection: corpus.Memory, layers: true, path: "/contexts/{type}/{id}/memories", name: "context-memories", noun: "memory an element changed",
		list: access.ContextsList, get: access.ContextsGet, update: access.ContextsUpdate, delete: access.ContextsDelete},
}

func (f entryFamily) view(owner entryOwner) store.View {
	return store.View{Collection: f.collection, Element: owner.element}
}

// operation declares a route of the family.
func (f entryFamily) operation(op huma.Operation) huma.Operation {
	if op.Errors == nil {
		op.Errors = corpusErrors
	}
	op.OperationID += "-" + f.name
	op.Path = f.path + op.Path
	if f.layers {
		for name, doc := range map[string]string{"type": "The element's type.", "id": "The element's identifier."} {
			op.Parameters = append(op.Parameters, &huma.Param{Name: name, In: "path", Required: true, Description: doc, Schema: &huma.Schema{Type: huma.TypeString}})
		}
	}
	return op
}

var corpusErrors = append([]int{http.StatusPreconditionFailed, http.StatusRequestEntityTooLarge, http.StatusPreconditionRequired}, refusals...)

// entryOwner is the element whose layer a route addresses, empty on the routes
// of global entries.
type entryOwner struct{ element string }

func (o *entryOwner) Resolve(ctx huma.Context) []error {
	if kind := ctx.Param("type"); kind != "" {
		o.element = kind + "/" + ctx.Param("id")
	}
	return nil
}

// EntryKeyInput carries an entry's key as one path segment.
type EntryKeyInput struct {
	Key string `path:"key" doc:"The entry's key, base64url-encoded (RFC 4648 §5, unpadded)."`
}

func (in EntryKeyInput) decode() (string, error) { return decodeKey(in.Key) }

// EntryFilter narrows a list or a search.
type EntryFilter struct {
	Prefix        string    `query:"prefix" json:"prefix,omitempty" doc:"Beginning of the keys to select."`
	UpdatedAfter  time.Time `query:"updatedAfter" json:"updatedAfter,omitzero" doc:"Select entries changed after this time."`
	UpdatedBefore time.Time `query:"updatedBefore" json:"updatedBefore,omitzero" doc:"Select entries changed before this time."`
	Languages     []string  `query:"language,explode" json:"languages,omitempty"`
	Sources       []string  `query:"source,explode" json:"sources,omitempty" doc:"Names of the sources knowledge entries copy."`
}

func (f EntryFilter) store() store.Filter {
	return store.Filter{Prefix: f.Prefix, UpdatedAfter: f.UpdatedAfter, UpdatedBefore: f.UpdatedBefore, Languages: f.Languages, Sources: f.Sources}
}

// PageInput selects one page of a list.
type PageInput struct {
	OrderBy   string `query:"orderBy" enum:"key,updated" default:"key" doc:"updated lists the latest change first."`
	PageSize  int    `query:"pageSize" default:"50" minimum:"1" maximum:"200"`
	PageToken string `query:"pageToken" doc:"The nextPageToken of the previous page of the same list."`
}

type pageOf[T any] struct {
	Items         []T    `json:"items"`
	NextPageToken string `json:"nextPageToken,omitempty"`
}

// queryDigest binds a page token to the query that produced it.
func queryDigest(query any) string {
	data, _ := json.Marshal(query)
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

type corpusOutput[T any] struct {
	ETag         string `header:"ETag"`
	CacheControl string `header:"Cache-Control"`
	Status       int
	Body         T
}

type bodyOutput[T any] struct {
	CacheControl string `header:"Cache-Control"`
	Body         T
}

func body[T any](value T) *bodyOutput[T] {
	return &bodyOutput[T]{CacheControl: "no-store", Body: value}
}

func corpusBody[T any](entry corpus.Entry, status int, value T) *corpusOutput[T] {
	return &corpusOutput[T]{ETag: strconv.Quote(entry.ETag), CacheControl: "no-store", Status: status, Body: value}
}

func entryPrecondition(ifMatch, ifNoneMatch string) (store.Condition, error) {
	create, etag, err := precondition(ifMatch, ifNoneMatch, "entry")
	return store.Condition{Create: create, ETag: etag}, err
}

func (s *Server) corpusError(ctx context.Context, err error) error {
	var invalid *corpus.ValidationError
	switch {
	case errors.As(err, &invalid):
		return Refuse(InvalidArgument, invalid.Error(), WithFieldViolations(FieldViolation{Field: invalid.Field, Code: InvalidArgument, Description: invalid.Problem}))
	case errors.Is(err, corpus.ErrConflict):
		failure := Refuse(RevisionConflict, "the entry has changed since it was read")
		failure.status = http.StatusPreconditionFailed
		return failure
	case errors.Is(err, corpus.ErrNotFound):
		return Refuse(NotFound, "no such entry")
	case errors.Is(err, corpus.ErrSourceTaken):
		return Refuse(AlreadyExists, "another knowledge entry copies this source")
	case errors.Is(err, corpus.ErrExists):
		return Refuse(AlreadyExists, "the key already has an entry")
	case errors.Is(err, corpus.ErrForbidden):
		return Refuse(Forbidden, "access denied")
	case errors.Is(err, corpus.ErrIndexUnavailable):
		return Refuse(IndexUnavailable, "searching by meaning is unavailable while the index is rebuilt, and in a server without an embedding model; use the text mode")
	}
	return translateError(ctx, s.opts.Log, "access the entries", err)
}

// entryBodyLimit reads a request body up to what its largest entry can take:
// JSON can write one byte of text as six.
func (s *Server) entryBodyLimit(collections ...corpus.Collection) func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		limit := int64(2 << 20)
		for _, collection := range collections {
			limit = max(limit, 2<<20+6*int64(s.opts.Corpus.MaxEntryBytes(collection)))
		}
		data, err := io.ReadAll(io.LimitReader(ctx.BodyReader(), limit+1))
		if err != nil {
			deny(ctx, s.opts.Log, Refuse(InvalidArgument, "could not read the request body"))
			return
		}
		if int64(len(data)) > limit {
			deny(ctx, s.opts.Log, failureOf(http.StatusRequestEntityTooLarge, "the request exceeds the size limit of the entries"))
			return
		}
		next(bufferedContext{ctx, bytes.NewReader(data)})
	}
}

// humaContext renames the interface so bufferedContext can embed it: a field
// named Context would hide its method of that name.
type humaContext interface{ huma.Context }

type bufferedContext struct {
	humaContext
	body io.Reader
}

func (c bufferedContext) BodyReader() io.Reader { return c.body }

// entries binds the store to the request's person or service account.
func (s *Server) entries(ctx context.Context) *store.Store {
	caller, _ := CallerOf(ctx)
	return s.opts.Corpus.Entries(caller)
}

func (s *Server) listEntries(ctx context.Context, entries *store.Store, view store.View, filter store.Filter, in PageInput) (corpus.Page[store.Item], error) {
	query := store.ListQuery{View: view, Filter: filter, Order: store.Order(in.OrderBy), Limit: in.PageSize}
	// The page size may change between pages.
	unsized := query
	unsized.Limit = 0
	binding := queryDigest(unsized)
	var err error
	if query.Cursor, err = decodeCursor(in.PageToken, binding); err != nil {
		return corpus.Page[store.Item]{}, err
	}
	page, err := entries.List(ctx, query)
	if err != nil {
		return page, s.corpusError(ctx, err)
	}
	page.Next = encodeCursor(binding, page.Next)
	return page, nil
}

type corpusListInput struct {
	entryOwner
	EntryFilter
	PageInput
	States     []corpus.State `query:"state,explode" enum:"active,excluded,hidden,deleted" doc:"Omission selects every state but deleted."`
	IndexState string         `query:"indexState" enum:"pending,ready,failed"`
}

// within describes the keys under a prefix, in the element's layer if there is
// one.
func (o entryOwner) within(prefix string) access.Condition {
	kind, _ := corpus.SplitElement(o.element)
	return access.Condition{Prefix: prefix, ElementType: kind}
}

func (in *corpusListInput) reach() (access.Condition, error) { return in.within(in.Prefix), nil }

// EntryInput addresses one entry.
type EntryInput struct {
	entryOwner
	EntryKeyInput
}

func (in *EntryInput) reach() (access.Condition, error) {
	key, err := in.decode()
	return in.within(key), err
}

type corpusPutInput struct {
	EntryInput
	IfMatch     string `header:"If-Match"`
	IfNoneMatch string `header:"If-None-Match"`
	Base        int64  `query:"base" default:"-1" minimum:"-1" doc:"For an element's entry, the revision of the global entry it now accounts for. Omission keeps the one it started from."`
	Body        corpus.Document
}

type corpusChangeInput struct {
	EntryInput
	IfMatch string `header:"If-Match"`
}

// condition is If-Match alone: only a write can create an entry.
func (in corpusChangeInput) condition() (store.Condition, error) {
	return entryPrecondition(in.IfMatch, "")
}

type corpusRevisionsInput struct {
	EntryInput
	PageSize  int    `query:"pageSize" default:"50" minimum:"1" maximum:"200"`
	PageToken string `query:"pageToken" pattern:"^[0-9]*$"`
}

type corpusRevisionInput struct {
	EntryInput
	Revision int64 `path:"revision" minimum:"1"`
}

// mountEntries declares the standard API of memories, knowledge and contexts.
func (s *Server) mountEntries(group huma.API) {
	for _, family := range entryFamilies {
		s.mountEntryFamily(group, family)
	}
	s.mountContexts(group)
	s.mountSearchIndex(group)
}

func (s *Server) mountEntryFamily(group huma.API, family entryFamily) {
	mountReaching(group, family.list, (*corpusListInput).reach, family.operation(huma.Operation{
		OperationID: "list", Method: http.MethodGet, Errors: refusals, Summary: "List entries: " + family.noun,
	}), func(ctx context.Context, in *corpusListInput) (*bodyOutput[pageOf[store.Item]], error) {
		filter := in.EntryFilter.store()
		filter.States, filter.IndexState = in.States, in.IndexState
		page, err := s.listEntries(ctx, s.entries(ctx), family.view(in.entryOwner), filter, in.PageInput)
		if err != nil {
			return nil, err
		}
		return body(pageOf[store.Item]{Items: page.Items, NextPageToken: page.Next}), nil
	})
	mountReaching(group, family.get, (*EntryInput).reach, family.operation(huma.Operation{
		OperationID: "read", Method: http.MethodGet, Path: "/{key}", Summary: "Read an entry: " + family.noun,
	}), func(ctx context.Context, in *EntryInput) (*corpusOutput[entryDetail], error) {
		key, err := in.decode()
		if err != nil {
			return nil, err
		}
		entries := s.entries(ctx)
		content, err := entries.Read(ctx, family.view(in.entryOwner), key)
		if err != nil {
			return nil, s.corpusError(ctx, err)
		}
		files, err := s.filesOf(ctx, content.Entry)
		if err != nil {
			return nil, err
		}
		return corpusBody(content.Entry, http.StatusOK, entryDetail{content, files}), nil
	})
	mountReaching(group, family.update, (*corpusPutInput).reach, family.operation(huma.Operation{
		OperationID: "write", Method: http.MethodPut, Path: "/{key}", Summary: "Create or replace an entry: " + family.noun,
		Description: "If-None-Match: * creates the entry, If-Match with its ETag replaces it, and If-Match: * replaces whatever is there. Rewriting an excluded entry does not include it.",
		Middlewares: huma.Middlewares{s.entryBodyLimit(family.collection)}, MaxBodyBytes: -1,
	}), func(ctx context.Context, in *corpusPutInput) (*corpusOutput[corpus.Entry], error) {
		key, err := in.decode()
		if err != nil {
			return nil, err
		}
		condition, err := entryPrecondition(in.IfMatch, in.IfNoneMatch)
		if err != nil {
			return nil, err
		}
		options := store.PutOptions{Condition: condition}
		if in.Base >= 0 {
			options.Base = &in.Base
		}
		result, err := s.entries(ctx).Put(ctx, family.view(in.entryOwner), key, in.Body, options)
		if err != nil {
			return nil, s.corpusError(ctx, err)
		}
		return corpusBody(result.Entry, putStatus(result), result.Entry), nil
	})
	deletion := "The entry's revisions stay readable while a run's activity cites them."
	if family.layers {
		deletion = "The element sees the global entry again, if there is one. " + deletion
	}
	mountReaching(group, family.delete, (*corpusChangeInput).reach, family.operation(huma.Operation{
		OperationID: "delete", Method: http.MethodDelete, Path: "/{key}", Summary: "Delete an entry: " + family.noun, Description: deletion,
	}), func(ctx context.Context, in *corpusChangeInput) (*corpusOutput[corpus.Entry], error) {
		return s.changeEntry(ctx, *in, func(ctx context.Context, key string, condition store.Condition) (corpus.Entry, error) {
			return s.entries(ctx).Delete(ctx, family.view(in.entryOwner), key, condition)
		})
	})
	for _, action := range []struct {
		name, summary string
		excluded      bool
	}{
		{"exclude", "Take an entry out of searches and job contexts: ", true},
		{"include", "Put an excluded entry back: ", false},
	} {
		mountReaching(group, family.update, (*corpusChangeInput).reach, family.operation(huma.Operation{
			OperationID: action.name, Method: http.MethodPost, Path: "/{key}:" + action.name, Summary: action.summary + family.noun,
		}), func(ctx context.Context, in *corpusChangeInput) (*corpusOutput[corpus.Entry], error) {
			return s.changeEntry(ctx, *in, func(ctx context.Context, key string, condition store.Condition) (corpus.Entry, error) {
				return s.entries(ctx).SetExcluded(ctx, family.view(in.entryOwner), key, condition, action.excluded)
			})
		})
	}
	mountReaching(group, family.get, (*corpusRevisionsInput).reach, family.operation(huma.Operation{
		OperationID: "list-revisions", Method: http.MethodGet, Path: "/{key}/revisions", Summary: "List an entry's changes, latest first: " + family.noun,
	}), func(ctx context.Context, in *corpusRevisionsInput) (*bodyOutput[pageOf[corpus.Revision]], error) {
		key, err := in.decode()
		if err != nil {
			return nil, err
		}
		var before int64
		if in.PageToken != "" {
			if before, err = strconv.ParseInt(in.PageToken, 10, 64); err != nil {
				return nil, Refuse(InvalidArgument, "pageToken is not a page of this list")
			}
		}
		page, err := s.entries(ctx).Revisions(ctx, family.view(in.entryOwner), key, before, in.PageSize)
		if err != nil {
			return nil, s.corpusError(ctx, err)
		}
		return body(pageOf[corpus.Revision]{Items: page.Items, NextPageToken: page.Next}), nil
	})
	mountReaching(group, family.get, (*corpusRevisionInput).reach, family.operation(huma.Operation{
		OperationID: "read-revision", Method: http.MethodGet, Path: "/{key}/revisions/{revision}", Summary: "Read an entry as one change left it: " + family.noun,
		Description: "A replaced text stays readable while a run's activity cites it.",
	}), func(ctx context.Context, in *corpusRevisionInput) (*bodyOutput[corpus.Content], error) {
		key, err := in.decode()
		if err != nil {
			return nil, err
		}
		content, err := s.entries(ctx).Revision(ctx, family.view(in.entryOwner), key, in.Revision)
		if err != nil {
			return nil, s.corpusError(ctx, err)
		}
		return body(content), nil
	})
	mount(group, access.IndexRebuild, family.operation(huma.Operation{
		OperationID: "reindex", Method: http.MethodPost, Path: "/{key}:reindex", Summary: "Compute an entry's embeddings again: " + family.noun, DefaultStatus: http.StatusAccepted,
	}), func(ctx context.Context, in *EntryInput) (*bodyOutput[reindexResponse], error) {
		key, err := in.decode()
		if err != nil {
			return nil, err
		}
		request, err := s.entries(ctx).Reindex(ctx, family.view(in.entryOwner), key)
		if err != nil {
			return nil, s.corpusError(ctx, err)
		}
		return body(reindexResponse{Request: request}), nil
	})
	if family.layers {
		return
	}
	mountReaching(group, family.get, func(in *struct{ Body EntrySearch }) (access.Condition, error) {
		return access.Condition{Prefix: in.Body.Prefix}, nil
	}, huma.Operation{
		OperationID: "search-" + family.name, Method: http.MethodPost, Path: family.path + ":search", Errors: refusals,
		Summary: "Search entries: " + family.noun, Description: searchDescription,
	}, func(ctx context.Context, in *struct{ Body EntrySearch }) (*bodyOutput[store.SearchResult], error) {
		return s.searchEntries(ctx, s.entries(ctx), in.Body, store.View{Collection: family.collection})
	})
}

const searchDescription = "hybrid merges a ranking by meaning with a ranking by words; vector and text use one of them. A text search needs every word to match. Results are ordered best first, and scores compare only within one search."

// EntrySearch is a search request.
type EntrySearch struct {
	Query string     `json:"query" minLength:"1" maxLength:"1024"`
	Mode  store.Mode `json:"mode,omitempty" enum:"text,vector,hybrid" doc:"Omission uses hybrid, or text while the index has no embeddings."`
	Limit int        `json:"limit,omitempty" minimum:"1" maximum:"50" default:"10"`
	EntryFilter
}

func (s *Server) searchEntries(ctx context.Context, entries *store.Store, in EntrySearch, views ...store.View) (*bodyOutput[store.SearchResult], error) {
	result, err := entries.Search(ctx, store.SearchQuery{Views: views, Filter: in.EntryFilter.store(), Text: in.Query, Mode: in.Mode, Limit: in.Limit})
	if err != nil {
		return nil, s.corpusError(ctx, err)
	}
	return body(result), nil
}

// entryDetail and entryContent add a knowledge entry's files.
type entryDetail struct {
	store.Detail
	Files []objects.Object `json:"files,omitempty" doc:"The files of a knowledge entry."`
}

type entryContent struct {
	corpus.Content
	Files []objects.Object `json:"files,omitempty" doc:"The files of a knowledge entry."`
}

func (s *Server) filesOf(ctx context.Context, entry corpus.Entry) ([]objects.Object, error) {
	if entry.Collection != corpus.Knowledge || s.opts.Files == nil {
		return nil, nil
	}
	files, err := s.opts.Files.OfKnowledge(ctx, entry.Key)
	return files, s.fileError(ctx, err)
}

func putStatus(result store.Result) int {
	if result.Created {
		return http.StatusCreated
	}
	return http.StatusOK
}

func (s *Server) changeEntry(ctx context.Context, in corpusChangeInput, change func(context.Context, string, store.Condition) (corpus.Entry, error)) (*corpusOutput[corpus.Entry], error) {
	key, err := in.decode()
	if err != nil {
		return nil, err
	}
	condition, err := in.condition()
	if err != nil {
		return nil, err
	}
	entry, err := change(ctx, key, condition)
	if err != nil {
		return nil, s.corpusError(ctx, err)
	}
	return corpusBody(entry, http.StatusOK, entry), nil
}

// contextLayer is one element's layer.
type contextLayer struct {
	ElementType string    `json:"elementType"`
	ElementID   string    `json:"elementId"`
	Memories    int64     `json:"memories" doc:"Memories the element created or changed."`
	Files       int64     `json:"files" doc:"Files the element created or changed."`
	Hidden      int64     `json:"hidden" doc:"Global memories and files the element deleted for itself."`
	Stale       int64     `json:"stale" doc:"Memories and files whose global version has changed since the element's."`
	UpdatedAt   time.Time `json:"updatedAt"`
}

type layerListInput struct {
	Prefix        string    `query:"prefix" doc:"Beginning of the keys to count."`
	ElementType   string    `query:"elementType"`
	ElementState  string    `query:"elementState" enum:"open,closed"`
	UpdatedAfter  time.Time `query:"updatedAfter"`
	UpdatedBefore time.Time `query:"updatedBefore"`
	PageInput
}

type contextSearch struct {
	EntrySearch
	ElementType  string `json:"elementType,omitempty"`
	ElementState string `json:"elementState,omitempty" enum:"open,closed"`
}

func (s *Server) mountContexts(group huma.API) {
	mountReaching(group, access.ContextsList, func(in *layerListInput) (access.Condition, error) {
		return access.Condition{Prefix: in.Prefix, ElementType: in.ElementType}, nil
	}, huma.Operation{
		OperationID: "list-contexts", Method: http.MethodGet, Path: "/contexts", Errors: refusals,
		Summary: "List the elements that changed memory or files for themselves",
	}, func(ctx context.Context, in *layerListInput) (*bodyOutput[pageOf[contextLayer]], error) {
		query := layers.Query{Prefix: in.Prefix, ElementType: in.ElementType, ElementState: in.ElementState, UpdatedAfter: in.UpdatedAfter, UpdatedBefore: in.UpdatedBefore, Order: store.Order(in.OrderBy)}
		binding := queryDigest(query)
		var err error
		if query.Cursor, err = decodeCursor(in.PageToken, binding); err != nil {
			return nil, err
		}
		query.Limit = in.PageSize
		page, err := s.opts.Layers.List(ctx, query)
		if err != nil {
			return nil, s.corpusError(ctx, err)
		}
		result := pageOf[contextLayer]{Items: []contextLayer{}, NextPageToken: encodeCursor(binding, page.Next)}
		for _, layer := range page.Items {
			kind, id := corpus.SplitElement(layer.Element)
			result.Items = append(result.Items, contextLayer{ElementType: kind, ElementID: id, Memories: layer.Memories, Files: layer.Files, Hidden: layer.Hidden, Stale: layer.Stale, UpdatedAt: layer.UpdatedAt})
		}
		return body(result), nil
	})
	mountReaching(group, access.ContextsGet, func(in *struct{ Body contextSearch }) (access.Condition, error) {
		return access.Condition{Prefix: in.Body.Prefix, ElementType: in.Body.ElementType}, nil
	}, huma.Operation{
		OperationID: "search-contexts", Method: http.MethodPost, Path: "/contexts:search", Errors: refusals,
		Summary: "Search what the elements changed in memory", Description: searchDescription,
	}, func(ctx context.Context, in *struct{ Body contextSearch }) (*bodyOutput[store.SearchResult], error) {
		return s.searchEntries(ctx, s.entries(ctx), in.Body.EntrySearch,
			store.View{Collection: corpus.Memory, Layers: true, ElementType: in.Body.ElementType, ElementState: in.Body.ElementState})
	})
}

type reindexResponse struct {
	Request string `json:"request" doc:"Read the index with this request to follow it."`
}

func (s *Server) mountSearchIndex(group huma.API) {
	mount(group, access.IndexGet, huma.Operation{
		OperationID: "read-search-index", Method: http.MethodGet, Path: "/searchIndex", Errors: refusals,
		Summary: "Read the state of the search index",
	}, func(ctx context.Context, in *struct {
		Request string `query:"request" maxLength:"64" doc:"Report on this reindex request. Omission reports on the latest one for every entry."`
	}) (*bodyOutput[corpus.IndexOverview], error) {
		overview, err := s.entries(ctx).IndexOverview(ctx, in.Request)
		if err != nil {
			return nil, s.corpusError(ctx, err)
		}
		return body(overview), nil
	})
	mount(group, access.IndexRebuild, huma.Operation{
		OperationID: "rebuild-search-index", Method: http.MethodPost, Path: "/searchIndex:rebuild", Errors: refusals, DefaultStatus: http.StatusAccepted,
		Summary: "Compute every entry's embeddings again", Description: "Vector and hybrid searches are unavailable until the rebuild ends.",
	}, func(ctx context.Context, _ *struct{}) (*bodyOutput[reindexResponse], error) {
		request, err := s.entries(ctx).ReindexAll(ctx)
		if err != nil {
			return nil, s.corpusError(ctx, err)
		}
		return body(reindexResponse{Request: request}), nil
	})
}

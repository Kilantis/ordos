package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/memories"
	"github.com/danielgtaylor/huma/v2"
)

// memoryRequest opens the authenticated memory session.
func (s *Server) memoryRequest() func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		caller, operator := CallerOf(ctx.Context())
		var job *access.Job
		if claims, ok := JobOf(ctx.Context()); ok {
			job = &claims
		} else if !operator {
			deny(ctx, s.opts.Log, Refuse(Forbidden, "authentication required"))
			return
		}
		session, err := s.opts.Corpus.OpenMemories(ctx.Context(), caller, job)
		if err != nil {
			deny(ctx, s.opts.Log, s.memoryError(ctx.Context(), err, false))
			return
		}
		ctx = huma.WithValue(ctx, memorySessionKey{}, session)
		if withBody, err := s.corpusBody(ctx, session.Limits); err != nil {
			deny(ctx, s.opts.Log, err)
			return
		} else {
			ctx = withBody
		}
		next(ctx)
	}
}

// memoryOperatorRequest opens a memory session for the operator-only
// run-history and maintenance routes that read the memory store directly.
func (s *Server) memoryOperatorRequest(ctx huma.Context, next func(huma.Context)) {
	caller, operator := CallerOf(ctx.Context())
	if !operator {
		deny(ctx, s.opts.Log, Refuse(Forbidden, "authentication required"))
		return
	}
	session, err := s.opts.Corpus.OpenMemories(ctx.Context(), caller, nil)
	if err != nil {
		deny(ctx, s.opts.Log, s.memoryError(ctx.Context(), err, false))
		return
	}
	ctx = huma.WithValue(ctx, memorySessionKey{}, session)
	next(ctx)
}

func (s *Server) memoryError(ctx context.Context, err error, mutation bool) error {
	if err == nil {
		return nil
	}
	if failure := memoryFailure(err, mutation); failure != nil {
		return failure
	}
	return translateError(ctx, s.opts.Log, "access memories", err)
}

// memoryEnvelope contains metadata and one content page from the same revision.
type memoryEnvelope struct {
	memories.Memory
	Content memories.ContentPage `json:"content"`
}

type memoryGetOutput struct {
	ETag         string `header:"ETag"`
	CacheControl string `header:"Cache-Control"`
	Body         memoryEnvelope
}

// memoryMetaOutput supplies metadata headers for HEAD.
type memoryMetaOutput struct {
	ETag         string `header:"ETag"`
	Revision     string `header:"X-Memory-Revision"`
	State        string `header:"X-Memory-State"`
	CacheControl string `header:"Cache-Control"`
}

type memoryListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         corpus.Page[memories.ListItem]
}

type memoryWriteOutput struct {
	ETag         string `header:"ETag"`
	CacheControl string `header:"Cache-Control"`
	Body         memories.WriteResponse
}

type memoryIndexOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         corpus.IndexStatus
}

type memoryContentOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         memories.ContentPage
}

type memoryRevisionOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         memories.Revision
}

type memoryStatOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         memories.StatResponse
}

type memorySearchOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         memories.SearchResponse
}

// --- shared by every scope of the memory family ---

type MemoryListQuery struct {
	Sort       string         `query:"sort" enum:"updated,title"`
	Order      string         `query:"order" enum:"asc,desc"`
	IndexState string         `query:"indexState" enum:"pending,ready,failed,excluded,deleted"`
	Keys       []string       `query:"key"`
	Languages  []string       `query:"language"`
	States     []corpus.State `query:"state"`
	Limit      int            `query:"limit" minimum:"1"`
	Cursor     string         `query:"cursor"`
}

func (s *Server) memoryList(ctx context.Context, scope corpus.Scope, in MemoryListQuery) (*memoryListOutput, error) {
	session := memorySession(ctx)
	filter, err := session.Service.Select([]corpus.Scope{scope}, in.Keys, true)
	if err != nil {
		return nil, s.memoryError(ctx, err, false)
	}
	limit := in.Limit
	if limit == 0 {
		limit = min(50, session.Limits.ListItems)
	}
	query := memories.ListQuery{Sort: in.Sort, Order: in.Order, IndexState: in.IndexState, Filter: filter, States: in.States, Languages: in.Languages, Limit: limit}
	binding := corpusCursor(query)
	query.Cursor, err = decodeCursor(in.Cursor, binding)
	if err != nil {
		return nil, err
	}
	page, err := session.Service.List(ctx, query)
	if err != nil {
		return nil, s.memoryError(ctx, err, false)
	}
	if page.Items == nil {
		page.Items = []memories.ListItem{}
	}
	page.Next = encodeCursor(binding, page.Next)
	return &memoryListOutput{CacheControl: "no-store", Body: page}, nil
}

// memoryGet pins the content page to the metadata revision.
func (s *Server) memoryGet(ctx context.Context, identity memories.Identity, revision, offset int64, limit int) (*memoryGetOutput, error) {
	session := memorySession(ctx)
	memory, err := session.Service.GetByIdentity(ctx, identity)
	if err != nil {
		return nil, s.memoryError(ctx, err, false)
	}
	return s.memoryRead(ctx, memory, revision, offset, limit)
}

func (s *Server) memoryRead(ctx context.Context, memory memories.Memory, revision, offset int64, limit int) (*memoryGetOutput, error) {
	session := memorySession(ctx)
	if err := session.Service.RecordAccess(ctx, "metadata", []memories.Memory{memory}); err != nil {
		return nil, s.memoryError(ctx, err, false)
	}
	pageBytes := session.Limits.ContentPageKiB * 1024
	if limit == 0 || limit > pageBytes {
		limit = pageBytes
	}
	if revision == 0 && offset == 0 {
		revision = memory.Revision
	}
	content, err := session.Service.ReadContent(ctx, memory.ID, revision, offset, limit)
	if err != nil {
		if !errors.Is(err, corpus.ErrNotFound) || memory.State != corpus.Deleted {
			return nil, s.memoryError(ctx, err, false)
		}
		// Operators can inspect metadata for entries whose content is unavailable.
		content = memories.ContentPage{ID: memory.ID, Revision: memory.Revision}
	}
	if content.Revision != memory.Revision {
		return nil, s.memoryError(ctx, corpus.ErrConflict, false)
	}
	return &memoryGetOutput{ETag: corpusETag(memory.ID, memory.Revision), CacheControl: "no-store", Body: memoryEnvelope{Memory: memory, Content: content}}, nil
}

func (s *Server) memoryHead(ctx context.Context, identity memories.Identity) (*memoryMetaOutput, error) {
	session := memorySession(ctx)
	memory, err := session.Service.GetByIdentity(ctx, identity)
	if err != nil {
		return nil, s.memoryError(ctx, err, false)
	}
	if err := session.Service.RecordAccess(ctx, "metadata", []memories.Memory{memory}); err != nil {
		return nil, s.memoryError(ctx, err, false)
	}
	return &memoryMetaOutput{ETag: corpusETag(memory.ID, memory.Revision), Revision: strconv.FormatInt(memory.Revision, 10), State: string(memory.State), CacheControl: "no-store"}, nil
}

func (s *Server) memoryWritten(ctx context.Context, result memories.WriteResult, err error, mutation bool) (*memoryWriteOutput, error) {
	if err != nil {
		return nil, s.memoryError(ctx, err, mutation)
	}
	var index *corpus.IndexStatus
	status, statusErr := memorySession(ctx).Service.IndexStatus(ctx, result.ID)
	if statusErr == nil {
		index = &status
	} else {
		s.opts.Log.Error("read memory index status after publication", "memory", result.ID, "reason", statusErr)
	}
	etag := corpusETag(result.ID, result.Revision)
	return &memoryWriteOutput{ETag: etag, CacheControl: "no-store", Body: memories.WriteResponse{WriteResult: result, ETag: etag, Index: index}}, nil
}

// memoryPut creates with allowMissing or replaces with If-Match, including after deletion.
func (s *Server) memoryPut(ctx context.Context, identity memories.Identity, ifMatch string, allowMissing bool, p memories.Publication) (*memoryWriteOutput, error) {
	service := memorySession(ctx).Service
	existing, err := service.ResolveIdentity(ctx, identity)
	switch {
	case err == nil:
		revision, perr := corpusPrecondition(existing.ID, ifMatch)
		if perr != nil {
			return nil, perr
		}
		result, err := service.Replace(ctx, existing.ID, revision, p)
		return s.memoryWritten(ctx, result, err, true)
	case errors.Is(err, corpus.ErrNotFound):
		if !allowMissing {
			return nil, Refuse(NotFound, "memory not found")
		}
		if ifMatch != "" {
			return nil, Refuse(InvalidArgument, "If-Match cannot be used when creating")
		}
		result, err := service.Create(ctx, identity, p)
		return s.memoryWritten(ctx, result, err, false)
	default:
		return nil, s.memoryError(ctx, err, false)
	}
}

func (s *Server) memoryPatchMetadata(ctx context.Context, identity memories.Identity, ifMatch string, m memories.Metadata) (*memoryWriteOutput, error) {
	service := memorySession(ctx).Service
	existing, err := service.ResolveIdentity(ctx, identity)
	if err != nil {
		return nil, s.memoryError(ctx, err, false)
	}
	revision, err := corpusPrecondition(existing.ID, ifMatch)
	if err != nil {
		return nil, err
	}
	result, err := service.ReplaceMetadata(ctx, existing.ID, revision, m)
	return s.memoryWritten(ctx, result, err, true)
}

func (s *Server) memoryDelete(ctx context.Context, identity memories.Identity, ifMatch string) (*memoryWriteOutput, error) {
	service := memorySession(ctx).Service
	existing, err := service.ResolveIdentity(ctx, identity)
	if err != nil {
		return nil, s.memoryError(ctx, err, false)
	}
	revision, err := corpusPrecondition(existing.ID, ifMatch)
	if err != nil {
		return nil, err
	}
	result, err := service.Apply(ctx, existing.ID, revision, memories.Delete)
	return s.memoryWritten(ctx, result, err, true)
}

// memoryState applies an authorized exclude or include action.
func (s *Server) memoryState(ctx context.Context, identity memories.Identity, ifMatch string, action memories.Action) (*memoryWriteOutput, error) {
	service := memorySession(ctx).Service
	existing, err := service.ResolveIdentity(ctx, identity)
	if err != nil {
		return nil, s.memoryError(ctx, err, false)
	}
	revision, err := corpusPrecondition(existing.ID, ifMatch)
	if err != nil {
		return nil, err
	}
	result, err := service.Apply(ctx, existing.ID, revision, action)
	return s.memoryWritten(ctx, result, err, true)
}

func (s *Server) memoryIndexGet(ctx context.Context, identity memories.Identity) (*memoryIndexOutput, error) {
	service := memorySession(ctx).Service
	existing, err := service.ResolveIdentity(ctx, identity)
	if err != nil {
		return nil, s.memoryError(ctx, err, false)
	}
	status, err := service.IndexStatus(ctx, existing.ID)
	if err != nil {
		return nil, s.memoryError(ctx, err, false)
	}
	return &memoryIndexOutput{CacheControl: "no-store", Body: status}, nil
}

func (s *Server) memoryPassageGet(ctx context.Context, identity memories.Identity, passage string, revision int64) (*memoryContentOutput, error) {
	session := memorySession(ctx)
	existing, err := session.Service.ResolveIdentity(ctx, identity)
	if err != nil {
		return nil, s.memoryError(ctx, err, false)
	}
	page, err := session.Service.ReadPassage(ctx, existing.ID, passage, revision, session.Limits.ContentPageKiB*1024)
	if err != nil {
		return nil, s.memoryError(ctx, err, false)
	}
	return &memoryContentOutput{CacheControl: "no-store", Body: page}, nil
}

func (s *Server) memoryRevisionGet(ctx context.Context, identity memories.Identity, revision int64) (*memoryRevisionOutput, error) {
	session := memorySession(ctx)
	existing, err := session.Service.ResolveIdentity(ctx, identity)
	if err != nil {
		return nil, s.memoryError(ctx, err, false)
	}
	r, err := session.Service.Revision(ctx, existing.ID, revision)
	if err != nil {
		return nil, s.memoryError(ctx, err, false)
	}
	return &memoryRevisionOutput{CacheControl: "no-store", Body: r}, nil
}

// --- bare, cross-scope routes: /api/v1/memories:* ---

func (s *Server) memoryLookup(ctx context.Context, id string) (*memoryStatOutput, error) {
	service := memorySession(ctx).Service
	stat, err := service.Stat(ctx, id)
	if err != nil {
		return nil, s.memoryError(ctx, err, false)
	}
	return &memoryStatOutput{CacheControl: "no-store", Body: memories.StatResponse{Stat: stat, ETag: corpusETag(stat.ID, stat.Revision)}}, nil
}

func (s *Server) memorySearch(ctx context.Context, in memories.SearchRequest) (*memorySearchOutput, error) {
	session := memorySession(ctx)
	filter, err := session.Service.Select(in.Scopes, in.Keys, false)
	if err != nil {
		return nil, s.memoryError(ctx, err, false)
	}
	limit := in.Limit
	if limit == 0 {
		limit = session.Limits.SearchResults
	}
	results, err := session.Service.Search(ctx, memories.SearchQuery{
		Filter: filter, Text: in.Query, Mode: in.Mode, Limit: limit,
		Languages: in.Languages,
	})
	if err != nil {
		return nil, s.memoryError(ctx, err, false)
	}
	body := results
	body.Results = []memories.Match{}
	header, _ := json.Marshal(body)
	size := len(header) + 1 // JSON encoder newline.
	// Account for actual JSON escaping, including large titles.
	for _, result := range results.Results {
		encoded, err := json.Marshal(result)
		if err != nil {
			return nil, s.memoryError(ctx, err, false)
		}
		if len(body.Results) > 0 {
			size++
		}
		if size+len(encoded) > session.Limits.SearchResponseKiB*1024 {
			if len(body.Results) == 0 {
				return nil, s.memoryError(ctx, &corpus.ValidationError{Field: "memoryLimits.searchResponseKiB", Problem: "too small for the first result; increase the search response limit"}, false)
			}
			body.Partial = true
			break
		}
		size += len(encoded)
		body.Results = append(body.Results, result)
	}
	return &memorySearchOutput{CacheControl: "no-store", Body: body}, nil
}

type memoryReindexInput struct {
	IfMatch string `header:"If-Match"`
	Body    memories.ReindexRequest
}
type memoryReindexOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         memories.ReindexResponse
}

// memoryReindex rebuilds memory embeddings.
func (s *Server) memoryReindex(ctx context.Context, in *memoryReindexInput) (*memoryReindexOutput, error) {
	var revision int64
	var err error
	if in.Body.ID != "" {
		revision, err = corpusPrecondition(in.Body.ID, in.IfMatch)
		if err != nil {
			return nil, err
		}
	} else if in.IfMatch != "" {
		return nil, Refuse(InvalidArgument, "If-Match requires a memory ID")
	}
	request, err := memorySession(ctx).Service.Reindex(ctx, in.Body.ID, revision)
	if err != nil {
		return nil, s.memoryError(ctx, err, true)
	}
	return &memoryReindexOutput{CacheControl: "no-store", Body: memories.ReindexResponse{Request: request}}, nil
}

// --- mounting ---

// memoryFamilyPermissions gates the scope-nested routes of one resource
// family at one scope. One permission per action on the resource, never
// shared between actions: Get answers HEAD and GET, and Update answers PUT
// and PATCH, both of which write the same resource URI.
type memoryFamilyPermissions struct {
	List, Get, Update, Delete, Exclude, Include, IndexGet, PassagesGet, RevisionsGet access.Permission
}

// memoryBarePermissions grants access by ID and operations across scopes.
type memoryBarePermissions struct {
	Get, RevisionsGet, Lookup, Search, Reindex access.Permission
}

func (s *Server) mountMemories(group huma.API, worker bool) {
	memoryPermissions := struct {
		Project, Elements, Runs, Workflows memoryFamilyPermissions
		Bare                               memoryBarePermissions
	}{
		Project: memoryFamilyPermissions{
			List: access.ProjectMemoriesList, Get: access.ProjectMemoriesGet, Update: access.ProjectMemoriesUpdate,
			Delete: access.ProjectMemoriesDelete, Exclude: access.ProjectMemoriesExclude,
			Include: access.ProjectMemoriesInclude, IndexGet: access.ProjectMemoriesIndexGet,
			PassagesGet: access.ProjectMemoriesPassagesGet, RevisionsGet: access.ProjectMemoriesRevisionsGet,
		},
		Elements: memoryFamilyPermissions{
			List: access.ElementsMemoriesList, Get: access.ElementsMemoriesGet, Update: access.ElementsMemoriesUpdate,
			Delete: access.ElementsMemoriesDelete, Exclude: access.ElementsMemoriesExclude,
			Include: access.ElementsMemoriesInclude, IndexGet: access.ElementsMemoriesIndexGet,
			PassagesGet: access.ElementsMemoriesPassagesGet, RevisionsGet: access.ElementsMemoriesRevisionsGet,
		},
		Runs: memoryFamilyPermissions{
			List: access.RunsMemoriesList, Get: access.RunsMemoriesGet, Update: access.RunsMemoriesUpdate,
			Delete: access.RunsMemoriesDelete, Exclude: access.RunsMemoriesExclude,
			Include: access.RunsMemoriesInclude, IndexGet: access.RunsMemoriesIndexGet,
			PassagesGet: access.RunsMemoriesPassagesGet, RevisionsGet: access.RunsMemoriesRevisionsGet,
		},
		Workflows: memoryFamilyPermissions{
			List: access.WorkflowsMemoriesList, Get: access.WorkflowsMemoriesGet, Update: access.WorkflowsMemoriesUpdate,
			Delete: access.WorkflowsMemoriesDelete, Exclude: access.WorkflowsMemoriesExclude,
			Include: access.WorkflowsMemoriesInclude, IndexGet: access.WorkflowsMemoriesIndexGet,
			PassagesGet: access.WorkflowsMemoriesPassagesGet, RevisionsGet: access.WorkflowsMemoriesRevisionsGet,
		},
		Bare: memoryBarePermissions{Get: access.MemoriesGet, RevisionsGet: access.MemoriesRevisionsGet, Lookup: access.MemoriesLookup, Search: access.MemoriesSearch, Reindex: access.MemoriesReindex},
	}
	if worker {
		s.mountJobMemoryFamily(group)
		return
	}

	s.mountProjectMemoryFamily(group, memoryPermissions.Project)
	s.mountElementsMemoryFamily(group, memoryPermissions.Elements)
	s.mountRunsMemoryFamily(group, memoryPermissions.Runs)
	s.mountWorkflowsMemoryFamily(group, memoryPermissions.Workflows)
	s.mountBareMemoryFamily(group, memoryPermissions.Bare)
	s.mountMemoryMaintenance(group)
}

// --- project scope: /api/v1/project/memories/... ---

type memoryPutInput struct {
	ObjectKeyInput
	IfMatch      string `header:"If-Match"`
	AllowMissing bool   `query:"allowMissing"`
	Body         memories.Publication
}
type memoryMetadataInput struct {
	ObjectKeyInput
	IfMatch string `header:"If-Match"`
	Body    memories.Metadata
}
type memoryMutationInput struct {
	ObjectKeyInput
	IfMatch string `header:"If-Match"`
}
type memoryGetInput struct {
	ObjectKeyInput
	Revision int64 `query:"revision" minimum:"0"`
	Offset   int64 `query:"offset" minimum:"0"`
	Limit    int   `query:"limit" minimum:"4"`
}
type memoryPassageInput struct {
	ObjectKeyInput
	Passage  string `path:"passage" maxLength:"27"`
	Revision int64  `query:"revision" required:"true" minimum:"1"`
}
type memoryRevisionKeyInput struct {
	ObjectKeyInput
	Revision int64 `path:"revision" minimum:"1"`
}

func (s *Server) mountProjectMemoryFamily(group huma.API, p memoryFamilyPermissions) {
	prefix := "/project/memories"
	mw := huma.Middlewares{s.memoryRequest()}
	scope := corpus.Scope{Kind: corpus.ProjectScope}

	mount(group, p.List, huma.Operation{
		OperationID: "list-project-memories", Summary: "List project-scope memories",
		Method: http.MethodGet, Path: prefix, Errors: refusals, Middlewares: mw,
	}, func(ctx context.Context, in *MemoryListQuery) (*memoryListOutput, error) {
		return s.memoryList(ctx, scope, *in)
	})
	mount(group, p.Get, huma.Operation{
		OperationID: "head-project-memories", Summary: "Read a project-scope memory's metadata",
		Method: http.MethodHead, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *ObjectKeyInput) (*memoryMetaOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.memoryHead(ctx, memories.Identity{Scope: scope, Key: key})
	})
	mount(group, p.Get, huma.Operation{
		OperationID: "read-project-memories", Summary: "Read a project-scope memory",
		Description: "Metadata plus a page of content in one response.",
		Method:      http.MethodGet, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *memoryGetInput) (*memoryGetOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.memoryGet(ctx, memories.Identity{Scope: scope, Key: key}, in.Revision, in.Offset, in.Limit)
	})
	mount(group, p.Update, huma.Operation{
		OperationID: "update-project-memories", Summary: "Update a project-scope memory's metadata",
		Description: "The body carries metadata only; content is replaced through PUT.",
		Method:      http.MethodPatch, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *memoryMetadataInput) (*memoryWriteOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.memoryPatchMetadata(ctx, memories.Identity{Scope: scope, Key: key}, in.IfMatch, in.Body)
	})
	mount(group, p.Update, huma.Operation{
		OperationID: "write-project-memories", Summary: "Create or replace a project-scope memory",
		Description: "Fails with 404 unless it already exists, or allowMissing=true is given to create it.",
		Method:      http.MethodPut, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *memoryPutInput) (*memoryWriteOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.memoryPut(ctx, memories.Identity{Scope: scope, Key: key}, in.IfMatch, in.AllowMissing, in.Body)
	})
	mount(group, p.Delete, huma.Operation{
		OperationID: "delete-project-memories", Summary: "Delete a project-scope memory",
		Method: http.MethodDelete, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *memoryMutationInput) (*memoryWriteOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.memoryDelete(ctx, memories.Identity{Scope: scope, Key: key}, in.IfMatch)
	})
	mount(group, p.Exclude, huma.Operation{
		OperationID: "exclude-project-memories", Summary: "Hide a project-scope memory from search, keep it stored",
		Method: http.MethodPost, Path: prefix + "/{key}:exclude", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *memoryMutationInput) (*memoryWriteOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.memoryState(ctx, memories.Identity{Scope: scope, Key: key}, in.IfMatch, memories.Exclude)
	})
	mount(group, p.Include, huma.Operation{
		OperationID: "include-project-memories", Summary: "Reverse excluding a project-scope memory",
		Method: http.MethodPost, Path: prefix + "/{key}:include", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *memoryMutationInput) (*memoryWriteOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.memoryState(ctx, memories.Identity{Scope: scope, Key: key}, in.IfMatch, memories.Include)
	})
	mount(group, p.IndexGet, huma.Operation{
		OperationID: "read-project-memories-index", Summary: "Read a project-scope memory's indexing state",
		Method: http.MethodGet, Path: prefix + "/{key}/index", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *ObjectKeyInput) (*memoryIndexOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.memoryIndexGet(ctx, memories.Identity{Scope: scope, Key: key})
	})
	mount(group, p.PassagesGet, huma.Operation{
		OperationID: "read-project-memories-passage", Summary: "Read an exact passage of a project-scope memory",
		Method: http.MethodGet, Path: prefix + "/{key}/passages/{passage}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *memoryPassageInput) (*memoryContentOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.memoryPassageGet(ctx, memories.Identity{Scope: scope, Key: key}, in.Passage, in.Revision)
	})
	mount(group, p.RevisionsGet, huma.Operation{
		OperationID: "read-project-memories-revision", Summary: "Read a retained revision of a project-scope memory",
		Method: http.MethodGet, Path: prefix + "/{key}/revisions/{revision}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *memoryRevisionKeyInput) (*memoryRevisionOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.memoryRevisionGet(ctx, memories.Identity{Scope: scope, Key: key}, in.Revision)
	})
}

// --- element scope: /api/v1/elements/{type}/{id}/memories/... ---

type elementsMemoryListInput struct {
	ElementPathInput
	MemoryListQuery
}
type elementsMemoryKeyInput struct {
	ElementPathInput
	ObjectKeyInput
}
type elementsMemoryGetInput struct {
	ElementPathInput
	ObjectKeyInput
	Revision int64 `query:"revision" minimum:"0"`
	Offset   int64 `query:"offset" minimum:"0"`
	Limit    int   `query:"limit" minimum:"4"`
}
type elementsMemoryMetadataInput struct {
	ElementPathInput
	ObjectKeyInput
	IfMatch string `header:"If-Match"`
	Body    memories.Metadata
}
type elementsMemoryPutInput struct {
	ElementPathInput
	ObjectKeyInput
	IfMatch      string `header:"If-Match"`
	AllowMissing bool   `query:"allowMissing"`
	Body         memories.Publication
}
type elementsMemoryMutationInput struct {
	ElementPathInput
	ObjectKeyInput
	IfMatch string `header:"If-Match"`
}
type elementsMemoryPassageInput struct {
	ElementPathInput
	ObjectKeyInput
	Passage  string `path:"passage" maxLength:"27"`
	Revision int64  `query:"revision" required:"true" minimum:"1"`
}
type elementsMemoryRevisionInput struct {
	ElementPathInput
	ObjectKeyInput
	Revision int64 `path:"revision" minimum:"1"`
}

func (s *Server) mountElementsMemoryFamily(group huma.API, p memoryFamilyPermissions) {
	prefix := "/elements/{type}/{id}/memories"
	mw := huma.Middlewares{s.memoryRequest()}
	elementScope := func(in ElementPathInput) corpus.Scope {
		return corpus.Scope{Kind: corpus.ElementScope, Type: in.Type, ID: in.ID}
	}

	mount(group, p.List, huma.Operation{
		OperationID: "list-elements-memories", Summary: "List an element's memories",
		Method: http.MethodGet, Path: prefix, Errors: refusals, Middlewares: mw,
	}, func(ctx context.Context, in *elementsMemoryListInput) (*memoryListOutput, error) {
		return s.memoryList(ctx, elementScope(in.ElementPathInput), in.MemoryListQuery)
	})
	mount(group, p.Get, huma.Operation{
		OperationID: "head-elements-memories", Summary: "Read an element-scope memory's metadata",
		Method: http.MethodHead, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *elementsMemoryKeyInput) (*memoryMetaOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.memoryHead(ctx, memories.Identity{Scope: elementScope(in.ElementPathInput), Key: key})
	})
	mount(group, p.Get, huma.Operation{
		OperationID: "read-elements-memories", Summary: "Read an element-scope memory",
		Description: "Metadata plus a page of content in one response.",
		Method:      http.MethodGet, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *elementsMemoryGetInput) (*memoryGetOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.memoryGet(ctx, memories.Identity{Scope: elementScope(in.ElementPathInput), Key: key}, in.Revision, in.Offset, in.Limit)
	})
	mount(group, p.Update, huma.Operation{
		OperationID: "update-elements-memories", Summary: "Update an element-scope memory's metadata",
		Description: "The body carries metadata only; content is replaced through PUT.",
		Method:      http.MethodPatch, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *elementsMemoryMetadataInput) (*memoryWriteOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.memoryPatchMetadata(ctx, memories.Identity{Scope: elementScope(in.ElementPathInput), Key: key}, in.IfMatch, in.Body)
	})
	mount(group, p.Update, huma.Operation{
		OperationID: "write-elements-memories", Summary: "Create or replace an element-scope memory",
		Description: "Fails with 404 unless it already exists, or allowMissing=true is given to create it.",
		Method:      http.MethodPut, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *elementsMemoryPutInput) (*memoryWriteOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.memoryPut(ctx, memories.Identity{Scope: elementScope(in.ElementPathInput), Key: key}, in.IfMatch, in.AllowMissing, in.Body)
	})
	mount(group, p.Delete, huma.Operation{
		OperationID: "delete-elements-memories", Summary: "Delete an element-scope memory",
		Method: http.MethodDelete, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *elementsMemoryMutationInput) (*memoryWriteOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.memoryDelete(ctx, memories.Identity{Scope: elementScope(in.ElementPathInput), Key: key}, in.IfMatch)
	})
	mount(group, p.Exclude, huma.Operation{
		OperationID: "exclude-elements-memories", Summary: "Hide an element-scope memory from search, keep it stored",
		Method: http.MethodPost, Path: prefix + "/{key}:exclude", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *elementsMemoryMutationInput) (*memoryWriteOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.memoryState(ctx, memories.Identity{Scope: elementScope(in.ElementPathInput), Key: key}, in.IfMatch, memories.Exclude)
	})
	mount(group, p.Include, huma.Operation{
		OperationID: "include-elements-memories", Summary: "Reverse excluding an element-scope memory",
		Method: http.MethodPost, Path: prefix + "/{key}:include", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *elementsMemoryMutationInput) (*memoryWriteOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.memoryState(ctx, memories.Identity{Scope: elementScope(in.ElementPathInput), Key: key}, in.IfMatch, memories.Include)
	})
	mount(group, p.IndexGet, huma.Operation{
		OperationID: "read-elements-memories-index", Summary: "Read an element-scope memory's indexing state",
		Method: http.MethodGet, Path: prefix + "/{key}/index", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *elementsMemoryKeyInput) (*memoryIndexOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.memoryIndexGet(ctx, memories.Identity{Scope: elementScope(in.ElementPathInput), Key: key})
	})
	mount(group, p.PassagesGet, huma.Operation{
		OperationID: "read-elements-memories-passage", Summary: "Read an exact passage of an element-scope memory",
		Method: http.MethodGet, Path: prefix + "/{key}/passages/{passage}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *elementsMemoryPassageInput) (*memoryContentOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.memoryPassageGet(ctx, memories.Identity{Scope: elementScope(in.ElementPathInput), Key: key}, in.Passage, in.Revision)
	})
	mount(group, p.RevisionsGet, huma.Operation{
		OperationID: "read-elements-memories-revision", Summary: "Read a retained revision of an element-scope memory",
		Method: http.MethodGet, Path: prefix + "/{key}/revisions/{revision}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *elementsMemoryRevisionInput) (*memoryRevisionOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.memoryRevisionGet(ctx, memories.Identity{Scope: elementScope(in.ElementPathInput), Key: key}, in.Revision)
	})
}

// --- run scope: /api/v1/runs/{run}/memories/... ---

type runsMemoryListInput struct {
	RunPathInput
	MemoryListQuery
}
type runsMemoryKeyInput struct {
	RunPathInput
	ObjectKeyInput
}
type runsMemoryGetInput struct {
	RunPathInput
	ObjectKeyInput
	Revision int64 `query:"revision" minimum:"0"`
	Offset   int64 `query:"offset" minimum:"0"`
	Limit    int   `query:"limit" minimum:"4"`
}
type runsMemoryMetadataInput struct {
	RunPathInput
	ObjectKeyInput
	IfMatch string `header:"If-Match"`
	Body    memories.Metadata
}
type runsMemoryPutInput struct {
	RunPathInput
	ObjectKeyInput
	IfMatch      string `header:"If-Match"`
	AllowMissing bool   `query:"allowMissing"`
	Body         memories.Publication
}
type runsMemoryMutationInput struct {
	RunPathInput
	ObjectKeyInput
	IfMatch string `header:"If-Match"`
}
type runsMemoryPassageInput struct {
	RunPathInput
	ObjectKeyInput
	Passage  string `path:"passage" maxLength:"27"`
	Revision int64  `query:"revision" required:"true" minimum:"1"`
}
type runsMemoryRevisionInput struct {
	RunPathInput
	ObjectKeyInput
	Revision int64 `path:"revision" minimum:"1"`
}

func (s *Server) mountRunsMemoryFamily(group huma.API, p memoryFamilyPermissions) {
	prefix := "/runs/{run}/memories"
	mw := huma.Middlewares{s.memoryRequest()}
	runScope := func(in RunPathInput) corpus.Scope { return corpus.Scope{Kind: corpus.RunScope, ID: in.Run} }

	mount(group, p.List, huma.Operation{
		OperationID: "list-runs-memories", Summary: "List a run's memories",
		Method: http.MethodGet, Path: prefix, Errors: refusals, Middlewares: mw,
	}, func(ctx context.Context, in *runsMemoryListInput) (*memoryListOutput, error) {
		return s.memoryList(ctx, runScope(in.RunPathInput), in.MemoryListQuery)
	})
	mount(group, p.Get, huma.Operation{
		OperationID: "head-runs-memories", Summary: "Read a run-scope memory's metadata",
		Method: http.MethodHead, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *runsMemoryKeyInput) (*memoryMetaOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.memoryHead(ctx, memories.Identity{Scope: runScope(in.RunPathInput), Key: key})
	})
	mount(group, p.Get, huma.Operation{
		OperationID: "read-runs-memories", Summary: "Read a run-scope memory",
		Description: "Metadata plus a page of content in one response.",
		Method:      http.MethodGet, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *runsMemoryGetInput) (*memoryGetOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.memoryGet(ctx, memories.Identity{Scope: runScope(in.RunPathInput), Key: key}, in.Revision, in.Offset, in.Limit)
	})
	mount(group, p.Update, huma.Operation{
		OperationID: "update-runs-memories", Summary: "Update a run-scope memory's metadata",
		Description: "The body carries metadata only; content is replaced through PUT.",
		Method:      http.MethodPatch, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *runsMemoryMetadataInput) (*memoryWriteOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.memoryPatchMetadata(ctx, memories.Identity{Scope: runScope(in.RunPathInput), Key: key}, in.IfMatch, in.Body)
	})
	mount(group, p.Update, huma.Operation{
		OperationID: "write-runs-memories", Summary: "Create or replace a run-scope memory",
		Description: "Fails with 404 unless it already exists, or allowMissing=true is given to create it.",
		Method:      http.MethodPut, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *runsMemoryPutInput) (*memoryWriteOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.memoryPut(ctx, memories.Identity{Scope: runScope(in.RunPathInput), Key: key}, in.IfMatch, in.AllowMissing, in.Body)
	})
	mount(group, p.Delete, huma.Operation{
		OperationID: "delete-runs-memories", Summary: "Delete a run-scope memory",
		Method: http.MethodDelete, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *runsMemoryMutationInput) (*memoryWriteOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.memoryDelete(ctx, memories.Identity{Scope: runScope(in.RunPathInput), Key: key}, in.IfMatch)
	})
	mount(group, p.Exclude, huma.Operation{
		OperationID: "exclude-runs-memories", Summary: "Hide a run-scope memory from search, keep it stored",
		Method: http.MethodPost, Path: prefix + "/{key}:exclude", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *runsMemoryMutationInput) (*memoryWriteOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.memoryState(ctx, memories.Identity{Scope: runScope(in.RunPathInput), Key: key}, in.IfMatch, memories.Exclude)
	})
	mount(group, p.Include, huma.Operation{
		OperationID: "include-runs-memories", Summary: "Reverse excluding a run-scope memory",
		Method: http.MethodPost, Path: prefix + "/{key}:include", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *runsMemoryMutationInput) (*memoryWriteOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.memoryState(ctx, memories.Identity{Scope: runScope(in.RunPathInput), Key: key}, in.IfMatch, memories.Include)
	})
	mount(group, p.IndexGet, huma.Operation{
		OperationID: "read-runs-memories-index", Summary: "Read a run-scope memory's indexing state",
		Method: http.MethodGet, Path: prefix + "/{key}/index", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *runsMemoryKeyInput) (*memoryIndexOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.memoryIndexGet(ctx, memories.Identity{Scope: runScope(in.RunPathInput), Key: key})
	})
	mount(group, p.PassagesGet, huma.Operation{
		OperationID: "read-runs-memories-passage", Summary: "Read an exact passage of a run-scope memory",
		Method: http.MethodGet, Path: prefix + "/{key}/passages/{passage}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *runsMemoryPassageInput) (*memoryContentOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.memoryPassageGet(ctx, memories.Identity{Scope: runScope(in.RunPathInput), Key: key}, in.Passage, in.Revision)
	})
	mount(group, p.RevisionsGet, huma.Operation{
		OperationID: "read-runs-memories-revision", Summary: "Read a retained revision of a run-scope memory",
		Method: http.MethodGet, Path: prefix + "/{key}/revisions/{revision}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *runsMemoryRevisionInput) (*memoryRevisionOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.memoryRevisionGet(ctx, memories.Identity{Scope: runScope(in.RunPathInput), Key: key}, in.Revision)
	})
}

// --- workflow scope: /api/v1/workflows/{workflow}/memories/... ---

type workflowsMemoryListInput struct {
	WorkflowPathInput
	MemoryListQuery
}
type workflowsMemoryKeyInput struct {
	WorkflowPathInput
	ObjectKeyInput
}
type workflowsMemoryGetInput struct {
	WorkflowPathInput
	ObjectKeyInput
	Revision int64 `query:"revision" minimum:"0"`
	Offset   int64 `query:"offset" minimum:"0"`
	Limit    int   `query:"limit" minimum:"4"`
}
type workflowsMemoryMetadataInput struct {
	WorkflowPathInput
	ObjectKeyInput
	IfMatch string `header:"If-Match"`
	Body    memories.Metadata
}
type workflowsMemoryPutInput struct {
	WorkflowPathInput
	ObjectKeyInput
	IfMatch      string `header:"If-Match"`
	AllowMissing bool   `query:"allowMissing"`
	Body         memories.Publication
}
type workflowsMemoryMutationInput struct {
	WorkflowPathInput
	ObjectKeyInput
	IfMatch string `header:"If-Match"`
}
type workflowsMemoryPassageInput struct {
	WorkflowPathInput
	ObjectKeyInput
	Passage  string `path:"passage" maxLength:"27"`
	Revision int64  `query:"revision" required:"true" minimum:"1"`
}
type workflowsMemoryRevisionInput struct {
	WorkflowPathInput
	ObjectKeyInput
	Revision int64 `path:"revision" minimum:"1"`
}

func (s *Server) mountWorkflowsMemoryFamily(group huma.API, p memoryFamilyPermissions) {
	prefix := "/workflows/{workflow}/memories"
	mw := huma.Middlewares{s.memoryRequest()}
	workflowScope := func(in WorkflowPathInput) corpus.Scope {
		return corpus.Scope{Kind: corpus.WorkflowScope, ID: in.Workflow}
	}

	mount(group, p.List, huma.Operation{
		OperationID: "list-workflows-memories", Summary: "List a workflow's memories",
		Method: http.MethodGet, Path: prefix, Errors: refusals, Middlewares: mw,
	}, func(ctx context.Context, in *workflowsMemoryListInput) (*memoryListOutput, error) {
		return s.memoryList(ctx, workflowScope(in.WorkflowPathInput), in.MemoryListQuery)
	})
	mount(group, p.Get, huma.Operation{
		OperationID: "head-workflows-memories", Summary: "Read a workflow-scope memory's metadata",
		Method: http.MethodHead, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *workflowsMemoryKeyInput) (*memoryMetaOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.memoryHead(ctx, memories.Identity{Scope: workflowScope(in.WorkflowPathInput), Key: key})
	})
	mount(group, p.Get, huma.Operation{
		OperationID: "read-workflows-memories", Summary: "Read a workflow-scope memory",
		Description: "Metadata plus a page of content in one response.",
		Method:      http.MethodGet, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *workflowsMemoryGetInput) (*memoryGetOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.memoryGet(ctx, memories.Identity{Scope: workflowScope(in.WorkflowPathInput), Key: key}, in.Revision, in.Offset, in.Limit)
	})
	mount(group, p.Update, huma.Operation{
		OperationID: "update-workflows-memories", Summary: "Update a workflow-scope memory's metadata",
		Description: "The body carries metadata only; content is replaced through PUT.",
		Method:      http.MethodPatch, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *workflowsMemoryMetadataInput) (*memoryWriteOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.memoryPatchMetadata(ctx, memories.Identity{Scope: workflowScope(in.WorkflowPathInput), Key: key}, in.IfMatch, in.Body)
	})
	mount(group, p.Update, huma.Operation{
		OperationID: "write-workflows-memories", Summary: "Create or replace a workflow-scope memory",
		Description: "Fails with 404 unless it already exists, or allowMissing=true is given to create it.",
		Method:      http.MethodPut, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *workflowsMemoryPutInput) (*memoryWriteOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.memoryPut(ctx, memories.Identity{Scope: workflowScope(in.WorkflowPathInput), Key: key}, in.IfMatch, in.AllowMissing, in.Body)
	})
	mount(group, p.Delete, huma.Operation{
		OperationID: "delete-workflows-memories", Summary: "Delete a workflow-scope memory",
		Method: http.MethodDelete, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *workflowsMemoryMutationInput) (*memoryWriteOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.memoryDelete(ctx, memories.Identity{Scope: workflowScope(in.WorkflowPathInput), Key: key}, in.IfMatch)
	})
	mount(group, p.Exclude, huma.Operation{
		OperationID: "exclude-workflows-memories", Summary: "Hide a workflow-scope memory from search, keep it stored",
		Method: http.MethodPost, Path: prefix + "/{key}:exclude", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *workflowsMemoryMutationInput) (*memoryWriteOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.memoryState(ctx, memories.Identity{Scope: workflowScope(in.WorkflowPathInput), Key: key}, in.IfMatch, memories.Exclude)
	})
	mount(group, p.Include, huma.Operation{
		OperationID: "include-workflows-memories", Summary: "Reverse excluding a workflow-scope memory",
		Method: http.MethodPost, Path: prefix + "/{key}:include", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *workflowsMemoryMutationInput) (*memoryWriteOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.memoryState(ctx, memories.Identity{Scope: workflowScope(in.WorkflowPathInput), Key: key}, in.IfMatch, memories.Include)
	})
	mount(group, p.IndexGet, huma.Operation{
		OperationID: "read-workflows-memories-index", Summary: "Read a workflow-scope memory's indexing state",
		Method: http.MethodGet, Path: prefix + "/{key}/index", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *workflowsMemoryKeyInput) (*memoryIndexOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.memoryIndexGet(ctx, memories.Identity{Scope: workflowScope(in.WorkflowPathInput), Key: key})
	})
	mount(group, p.PassagesGet, huma.Operation{
		OperationID: "read-workflows-memories-passage", Summary: "Read an exact passage of a workflow-scope memory",
		Method: http.MethodGet, Path: prefix + "/{key}/passages/{passage}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *workflowsMemoryPassageInput) (*memoryContentOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.memoryPassageGet(ctx, memories.Identity{Scope: workflowScope(in.WorkflowPathInput), Key: key}, in.Passage, in.Revision)
	})
	mount(group, p.RevisionsGet, huma.Operation{
		OperationID: "read-workflows-memories-revision", Summary: "Read a retained revision of a workflow-scope memory",
		Method: http.MethodGet, Path: prefix + "/{key}/revisions/{revision}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *workflowsMemoryRevisionInput) (*memoryRevisionOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.memoryRevisionGet(ctx, memories.Identity{Scope: workflowScope(in.WorkflowPathInput), Key: key}, in.Revision)
	})
}

// --- bare, cross-scope: /api/v1/memories:* ---

type memoryLookupInput struct {
	Body memories.LookupRequest
}
type memorySearchInput struct {
	Body memories.SearchRequest
}

type memoryIDInput struct {
	ID       string `path:"id" maxLength:"64"`
	Revision int64  `query:"revision" minimum:"0"`
	Offset   int64  `query:"offset" minimum:"0"`
	Limit    int    `query:"limit" minimum:"4"`
}
type memoryIDRevisionInput struct {
	ID       string `path:"id" maxLength:"64"`
	Revision int64  `path:"revision" minimum:"1"`
	Offset   int64  `query:"offset" minimum:"0"`
	Limit    int    `query:"limit" minimum:"4"`
}

func (s *Server) mountBareMemoryFamily(group huma.API, p memoryBarePermissions) {
	mw := huma.Middlewares{s.memoryRequest()}
	mount(group, p.Get, huma.Operation{
		OperationID: "memories-get", Summary: "Read a memory by ID",
		Method: http.MethodGet, Path: "/memories/{id}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *memoryIDInput) (*memoryGetOutput, error) {
		value, err := memorySession(ctx).Service.Get(ctx, in.ID)
		if err != nil {
			return nil, s.memoryError(ctx, err, false)
		}
		return s.memoryRead(ctx, value, in.Revision, in.Offset, in.Limit)
	})
	mount(group, p.RevisionsGet, huma.Operation{
		OperationID: "memories-revisions-get", Summary: "Read a retained memory revision by ID",
		Method: http.MethodGet, Path: "/memories/{id}/revisions/{revision}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *memoryIDRevisionInput) (*memoryGetOutput, error) {
		value, err := memorySession(ctx).Service.Version(ctx, in.ID, in.Revision)
		if err != nil {
			return nil, s.memoryError(ctx, err, false)
		}
		limit := memorySession(ctx).Limits.ContentPageKiB * 1024
		if in.Limit > 0 {
			limit = min(limit, in.Limit)
		}
		text, next, err := retainedContentPage(value.Text, in.Offset, limit)
		if err != nil {
			return nil, s.memoryError(ctx, err, false)
		}
		page := memories.ContentPage{ID: value.ID, Revision: value.Revision, Offset: in.Offset, Content: text, TotalBytes: int64(len(value.Text)), NextOffset: next}
		return &memoryGetOutput{ETag: corpusETag(value.ID, value.Revision), CacheControl: "no-store", Body: memoryEnvelope{Memory: value.Memory, Content: page}}, nil
	})

	mount(group, p.Lookup, huma.Operation{
		OperationID: "memories-lookup", Summary: "Resolve an opaque memory reference",
		Description: "Resolve an opaque memory ID found in another record (a run activity record, a read reference, the audit journal) back to a fetchable scope/key address.",
		Method:      http.MethodPost, Path: "/memories:lookup", Errors: refusals, Middlewares: mw,
	}, func(ctx context.Context, in *memoryLookupInput) (*memoryStatOutput, error) {
		return s.memoryLookup(ctx, in.Body.ID)
	})
	mount(group, p.Search, huma.Operation{
		OperationID: "memories-search", Summary: "Search memories across scopes",
		Method: http.MethodPost, Path: "/memories:search", Errors: refusals, Middlewares: mw,
	}, func(ctx context.Context, in *memorySearchInput) (*memorySearchOutput, error) {
		return s.memorySearch(ctx, in.Body)
	})
	mount(group, p.Reindex, huma.Operation{
		OperationID: "memories-reindex", Summary: "Request memories reindexing", DefaultStatus: 202,
		Method: http.MethodPost, Path: "/memories:reindex", Errors: refusals, Middlewares: mw,
	}, s.memoryReindex)
}

// --- job-scoped: /api/v1/jobRuns/{jobRun}/memories/... ---

// JobMemoryScopeInput selects a scope; run and element IDs come from the job token.
type JobMemoryScopeInput struct {
	Scope corpus.ScopeKind `query:"scope" enum:"project,element,run,workflow" required:"true"`
}

func (in JobMemoryScopeInput) resolve(service *memories.Service) (corpus.Scope, error) {
	return service.ResolveScope(corpus.Scope{Kind: in.Scope})
}

type jobMemoryListInput struct {
	JobMemoryScopeInput
	MemoryListQuery
}
type jobMemoryKeyInput struct {
	JobMemoryScopeInput
	ObjectKeyInput
}
type jobMemoryGetInput struct {
	JobMemoryScopeInput
	ObjectKeyInput
	Revision int64 `query:"revision" minimum:"0"`
	Offset   int64 `query:"offset" minimum:"0"`
	Limit    int   `query:"limit" minimum:"4"`
}
type jobMemoryMetadataInput struct {
	JobMemoryScopeInput
	ObjectKeyInput
	IfMatch string `header:"If-Match"`
	Body    memories.Metadata
}
type jobMemoryPutInput struct {
	JobMemoryScopeInput
	ObjectKeyInput
	IfMatch      string `header:"If-Match"`
	AllowMissing bool   `query:"allowMissing"`
	Body         memories.Publication
}
type jobMemoryMutationInput struct {
	JobMemoryScopeInput
	ObjectKeyInput
	IfMatch string `header:"If-Match"`
}
type jobMemoryPassageInput struct {
	JobMemoryScopeInput
	ObjectKeyInput
	Passage  string `path:"passage" maxLength:"27"`
	Revision int64  `query:"revision" required:"true" minimum:"1"`
}

func (s *Server) mountJobMemoryFamily(group huma.API) {
	prefix := "/{jobRun}/memories"
	mw := huma.Middlewares{s.memoryRequest()}

	huma.Register(group, huma.Operation{
		OperationID: "job-list-memories", Summary: "List memories metadata",
		Method: http.MethodGet, Path: prefix, Errors: refusals, Middlewares: mw,
	}, func(ctx context.Context, in *jobMemoryListInput) (*memoryListOutput, error) {
		// memoryList resolves the scope itself, through Select's own
		// ResolveScope call; resolving it again here first would hand Select an
		// already-resolved scope carrying a run/element ID, which a job may not
		// supply directly (see Service.ResolveScope).
		return s.memoryList(ctx, corpus.Scope{Kind: in.Scope}, in.MemoryListQuery)
	})
	huma.Register(group, huma.Operation{
		OperationID: "job-head-memories", Summary: "Read a memory's metadata",
		Method: http.MethodHead, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *jobMemoryKeyInput) (*memoryMetaOutput, error) {
		service := memorySession(ctx).Service
		scope, err := in.resolve(service)
		if err != nil {
			return nil, s.memoryError(ctx, err, false)
		}
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.memoryHead(ctx, memories.Identity{Scope: scope, Key: key})
	})
	huma.Register(group, huma.Operation{
		OperationID: "job-read-memories", Summary: "Read a memory",
		Description: "Metadata plus a page of content in one response.",
		Method:      http.MethodGet, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *jobMemoryGetInput) (*memoryGetOutput, error) {
		service := memorySession(ctx).Service
		scope, err := in.resolve(service)
		if err != nil {
			return nil, s.memoryError(ctx, err, false)
		}
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.memoryGet(ctx, memories.Identity{Scope: scope, Key: key}, in.Revision, in.Offset, in.Limit)
	})
	huma.Register(group, huma.Operation{
		OperationID: "job-update-memories", Summary: "Update a memory's metadata",
		Description: "The body carries metadata only; content is replaced through PUT.",
		Method:      http.MethodPatch, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *jobMemoryMetadataInput) (*memoryWriteOutput, error) {
		service := memorySession(ctx).Service
		scope, err := in.resolve(service)
		if err != nil {
			return nil, s.memoryError(ctx, err, false)
		}
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.memoryPatchMetadata(ctx, memories.Identity{Scope: scope, Key: key}, in.IfMatch, in.Body)
	})
	huma.Register(group, huma.Operation{
		OperationID: "job-write-memories", Summary: "Create or replace a memory",
		Description: "Fails with 404 unless it already exists, or allowMissing=true is given to create it.",
		Method:      http.MethodPut, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *jobMemoryPutInput) (*memoryWriteOutput, error) {
		service := memorySession(ctx).Service
		scope, err := in.resolve(service)
		if err != nil {
			return nil, s.memoryError(ctx, err, false)
		}
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.memoryPut(ctx, memories.Identity{Scope: scope, Key: key}, in.IfMatch, in.AllowMissing, in.Body)
	})
	huma.Register(group, huma.Operation{
		OperationID: "job-delete-memories", Summary: "Delete a memory",
		Method: http.MethodDelete, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *jobMemoryMutationInput) (*memoryWriteOutput, error) {
		service := memorySession(ctx).Service
		scope, err := in.resolve(service)
		if err != nil {
			return nil, s.memoryError(ctx, err, false)
		}
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.memoryDelete(ctx, memories.Identity{Scope: scope, Key: key}, in.IfMatch)
	})
	huma.Register(group, huma.Operation{
		OperationID: "job-read-memories-index", Summary: "Read a memory's indexing state",
		Method: http.MethodGet, Path: prefix + "/{key}/index", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *jobMemoryKeyInput) (*memoryIndexOutput, error) {
		service := memorySession(ctx).Service
		scope, err := in.resolve(service)
		if err != nil {
			return nil, s.memoryError(ctx, err, false)
		}
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.memoryIndexGet(ctx, memories.Identity{Scope: scope, Key: key})
	})
	huma.Register(group, huma.Operation{
		OperationID: "job-read-memories-passage", Summary: "Read an exact passage of a memory",
		Method: http.MethodGet, Path: prefix + "/{key}/passages/{passage}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *jobMemoryPassageInput) (*memoryContentOutput, error) {
		service := memorySession(ctx).Service
		scope, err := in.resolve(service)
		if err != nil {
			return nil, s.memoryError(ctx, err, false)
		}
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.memoryPassageGet(ctx, memories.Identity{Scope: scope, Key: key}, in.Passage, in.Revision)
	})

	huma.Register(group, huma.Operation{
		OperationID: "job-memories-lookup", Summary: "Resolve an opaque memory reference",
		Method: http.MethodPost, Path: "/{jobRun}/memories:lookup", Errors: refusals, Middlewares: mw,
	}, func(ctx context.Context, in *struct {
		JobRun string `path:"jobRun"`
		Body   memories.LookupRequest
	}) (*memoryStatOutput, error) {
		return s.memoryLookup(ctx, in.Body.ID)
	})
	huma.Register(group, huma.Operation{
		OperationID: "job-memories-search", Summary: "Search memories",
		Method: http.MethodPost, Path: "/{jobRun}/memories:search", Errors: refusals, Middlewares: mw,
	}, func(ctx context.Context, in *struct {
		JobRun string `path:"jobRun"`
		Body   memories.SearchRequest
	}) (*memorySearchOutput, error) {
		return s.memorySearch(ctx, in.Body)
	})
}

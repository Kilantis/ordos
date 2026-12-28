package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/corpus"
	"code.kilantis.com/ordos/internal/knowledge"
	"github.com/danielgtaylor/huma/v2"
)

// knowledgeRequest opens the authenticated knowledge entry session.
func (s *Server) knowledgeRequest() func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		caller, operator := CallerOf(ctx.Context())
		var job *access.Job
		if claims, ok := JobOf(ctx.Context()); ok {
			job = &claims
		} else if !operator {
			deny(ctx, s.opts.Log, Refuse(Forbidden, "authentication required"))
			return
		}
		session, err := s.opts.Corpus.OpenKnowledge(ctx.Context(), caller, job)
		if err != nil {
			deny(ctx, s.opts.Log, s.knowledgeError(ctx.Context(), err, false))
			return
		}
		ctx = huma.WithValue(ctx, knowledgeSessionKey{}, session)
		if withBody, err := s.corpusBody(ctx, session.Limits); err != nil {
			deny(ctx, s.opts.Log, err)
			return
		} else {
			ctx = withBody
		}
		next(ctx)
	}
}

// knowledgeOperatorRequest opens a knowledge entry session for the operator-only
// run-history and maintenance routes that read the knowledge store directly.
func (s *Server) knowledgeOperatorRequest(ctx huma.Context, next func(huma.Context)) {
	caller, operator := CallerOf(ctx.Context())
	if !operator {
		deny(ctx, s.opts.Log, Refuse(Forbidden, "authentication required"))
		return
	}
	session, err := s.opts.Corpus.OpenKnowledge(ctx.Context(), caller, nil)
	if err != nil {
		deny(ctx, s.opts.Log, s.knowledgeError(ctx.Context(), err, false))
		return
	}
	ctx = huma.WithValue(ctx, knowledgeSessionKey{}, session)
	next(ctx)
}

func (s *Server) knowledgeError(ctx context.Context, err error, mutation bool) error {
	if err == nil {
		return nil
	}
	if failure := knowledgeFailure(err, mutation); failure != nil {
		return failure
	}
	return translateError(ctx, s.opts.Log, "access knowledge entries", err)
}

// knowledgeEnvelope contains metadata and one content page from the same revision.
type knowledgeEnvelope struct {
	knowledge.Entry
	Content knowledge.ContentPage `json:"content"`
}

type knowledgeGetOutput struct {
	ETag         string `header:"ETag"`
	CacheControl string `header:"Cache-Control"`
	Body         knowledgeEnvelope
}

// knowledgeMetaOutput supplies metadata headers for HEAD.
type knowledgeMetaOutput struct {
	ETag         string `header:"ETag"`
	Revision     string `header:"X-Knowledge-Revision"`
	State        string `header:"X-Knowledge-State"`
	CacheControl string `header:"Cache-Control"`
}

type knowledgeListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         corpus.Page[knowledge.ListItem]
}

type knowledgeWriteOutput struct {
	ETag         string `header:"ETag"`
	CacheControl string `header:"Cache-Control"`
	Body         knowledge.WriteResponse
}

type knowledgeIndexOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         corpus.IndexStatus
}

type knowledgeContentOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         knowledge.ContentPage
}

type knowledgeRevisionOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         knowledge.Revision
}

type knowledgeStatOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         knowledge.StatResponse
}

type knowledgeSearchOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         knowledge.SearchResponse
}

// --- shared by every scope of the knowledge family ---

type KnowledgeListQuery struct {
	Sort       string         `query:"sort" enum:"updated,title"`
	Order      string         `query:"order" enum:"asc,desc"`
	IndexState string         `query:"indexState" enum:"pending,ready,failed,excluded,deleted"`
	Keys       []string       `query:"key"`
	Sources    []string       `query:"source"`
	Languages  []string       `query:"language"`
	States     []corpus.State `query:"state"`
	Limit      int            `query:"limit" minimum:"1"`
	Cursor     string         `query:"cursor"`
}

func (s *Server) knowledgeList(ctx context.Context, scope corpus.Scope, in KnowledgeListQuery) (*knowledgeListOutput, error) {
	session := knowledgeSession(ctx)
	filter, err := session.Service.Select([]corpus.Scope{scope}, in.Keys, true)
	if err != nil {
		return nil, s.knowledgeError(ctx, err, false)
	}
	limit := in.Limit
	if limit == 0 {
		limit = min(50, session.Limits.ListItems)
	}
	query := knowledge.ListQuery{Sort: in.Sort, Order: in.Order, IndexState: in.IndexState, Filter: filter, States: in.States, Sources: in.Sources, Languages: in.Languages, Limit: limit}
	binding := corpusCursor(query)
	query.Cursor, err = decodeCursor(in.Cursor, binding)
	if err != nil {
		return nil, err
	}
	page, err := session.Service.List(ctx, query)
	if err != nil {
		return nil, s.knowledgeError(ctx, err, false)
	}
	if page.Items == nil {
		page.Items = []knowledge.ListItem{}
	}
	page.Next = encodeCursor(binding, page.Next)
	return &knowledgeListOutput{CacheControl: "no-store", Body: page}, nil
}

// knowledgeGet pins the content page to the metadata revision.
func (s *Server) knowledgeGet(ctx context.Context, identity knowledge.Identity, revision, offset int64, limit int) (*knowledgeGetOutput, error) {
	session := knowledgeSession(ctx)
	entry, err := session.Service.GetByIdentity(ctx, identity)
	if err != nil {
		return nil, s.knowledgeError(ctx, err, false)
	}
	return s.knowledgeRead(ctx, entry, revision, offset, limit)
}

func (s *Server) knowledgeRead(ctx context.Context, entry knowledge.Entry, revision, offset int64, limit int) (*knowledgeGetOutput, error) {
	session := knowledgeSession(ctx)
	if err := session.Service.RecordAccess(ctx, "metadata", []knowledge.Entry{entry}); err != nil {
		return nil, s.knowledgeError(ctx, err, false)
	}
	pageBytes := session.Limits.ContentPageKiB * 1024
	if limit == 0 || limit > pageBytes {
		limit = pageBytes
	}
	if revision == 0 && offset == 0 {
		revision = entry.Revision
	}
	content, err := session.Service.ReadContent(ctx, entry.ID, revision, offset, limit)
	if err != nil {
		if !errors.Is(err, corpus.ErrNotFound) || entry.State != corpus.Deleted {
			return nil, s.knowledgeError(ctx, err, false)
		}
		// Operators can inspect metadata for entries whose content is unavailable.
		content = knowledge.ContentPage{ID: entry.ID, Revision: entry.Revision}
	}
	if content.Revision != entry.Revision {
		return nil, s.knowledgeError(ctx, corpus.ErrConflict, false)
	}
	return &knowledgeGetOutput{ETag: corpusETag(entry.ID, entry.Revision), CacheControl: "no-store", Body: knowledgeEnvelope{Entry: entry, Content: content}}, nil
}

func (s *Server) knowledgeHead(ctx context.Context, identity knowledge.Identity) (*knowledgeMetaOutput, error) {
	session := knowledgeSession(ctx)
	entry, err := session.Service.GetByIdentity(ctx, identity)
	if err != nil {
		return nil, s.knowledgeError(ctx, err, false)
	}
	if err := session.Service.RecordAccess(ctx, "metadata", []knowledge.Entry{entry}); err != nil {
		return nil, s.knowledgeError(ctx, err, false)
	}
	return &knowledgeMetaOutput{ETag: corpusETag(entry.ID, entry.Revision), Revision: strconv.FormatInt(entry.Revision, 10), State: string(entry.State), CacheControl: "no-store"}, nil
}

func (s *Server) knowledgeWritten(ctx context.Context, result knowledge.WriteResult, err error, mutation bool) (*knowledgeWriteOutput, error) {
	if err != nil {
		return nil, s.knowledgeError(ctx, err, mutation)
	}
	var index *corpus.IndexStatus
	status, statusErr := knowledgeSession(ctx).Service.IndexStatus(ctx, result.ID)
	if statusErr == nil {
		index = &status
	} else {
		s.opts.Log.Error("read knowledge entry index status after publication", "entry", result.ID, "reason", statusErr)
	}
	etag := corpusETag(result.ID, result.Revision)
	return &knowledgeWriteOutput{ETag: etag, CacheControl: "no-store", Body: knowledge.WriteResponse{WriteResult: result, ETag: etag, Index: index}}, nil
}

// knowledgePut creates with allowMissing or replaces with If-Match, including after deletion.
func (s *Server) knowledgePut(ctx context.Context, identity knowledge.Identity, ifMatch string, allowMissing bool, p knowledge.Publication) (*knowledgeWriteOutput, error) {
	service := knowledgeSession(ctx).Service
	existing, err := service.ResolveIdentity(ctx, identity)
	switch {
	case err == nil:
		revision, perr := corpusPrecondition(existing.ID, ifMatch)
		if perr != nil {
			return nil, perr
		}
		result, err := service.Replace(ctx, existing.ID, revision, p)
		return s.knowledgeWritten(ctx, result, err, true)
	case errors.Is(err, corpus.ErrNotFound):
		if !allowMissing {
			return nil, Refuse(NotFound, "knowledge entry not found")
		}
		if ifMatch != "" {
			return nil, Refuse(InvalidArgument, "If-Match cannot be used when creating")
		}
		result, err := service.Create(ctx, identity, p)
		return s.knowledgeWritten(ctx, result, err, false)
	default:
		return nil, s.knowledgeError(ctx, err, false)
	}
}

func (s *Server) knowledgePatchMetadata(ctx context.Context, identity knowledge.Identity, ifMatch string, m knowledge.Metadata) (*knowledgeWriteOutput, error) {
	service := knowledgeSession(ctx).Service
	existing, err := service.ResolveIdentity(ctx, identity)
	if err != nil {
		return nil, s.knowledgeError(ctx, err, false)
	}
	revision, err := corpusPrecondition(existing.ID, ifMatch)
	if err != nil {
		return nil, err
	}
	result, err := service.ReplaceMetadata(ctx, existing.ID, revision, m)
	return s.knowledgeWritten(ctx, result, err, true)
}

func (s *Server) knowledgeDelete(ctx context.Context, identity knowledge.Identity, ifMatch string) (*knowledgeWriteOutput, error) {
	service := knowledgeSession(ctx).Service
	existing, err := service.ResolveIdentity(ctx, identity)
	if err != nil {
		return nil, s.knowledgeError(ctx, err, false)
	}
	revision, err := corpusPrecondition(existing.ID, ifMatch)
	if err != nil {
		return nil, err
	}
	result, err := service.Apply(ctx, existing.ID, revision, knowledge.Delete)
	return s.knowledgeWritten(ctx, result, err, true)
}

// knowledgeState applies an authorized exclude or include action.
func (s *Server) knowledgeState(ctx context.Context, identity knowledge.Identity, ifMatch string, action knowledge.Action) (*knowledgeWriteOutput, error) {
	service := knowledgeSession(ctx).Service
	existing, err := service.ResolveIdentity(ctx, identity)
	if err != nil {
		return nil, s.knowledgeError(ctx, err, false)
	}
	revision, err := corpusPrecondition(existing.ID, ifMatch)
	if err != nil {
		return nil, err
	}
	result, err := service.Apply(ctx, existing.ID, revision, action)
	return s.knowledgeWritten(ctx, result, err, true)
}

func (s *Server) knowledgeIndexGet(ctx context.Context, identity knowledge.Identity) (*knowledgeIndexOutput, error) {
	service := knowledgeSession(ctx).Service
	existing, err := service.ResolveIdentity(ctx, identity)
	if err != nil {
		return nil, s.knowledgeError(ctx, err, false)
	}
	status, err := service.IndexStatus(ctx, existing.ID)
	if err != nil {
		return nil, s.knowledgeError(ctx, err, false)
	}
	return &knowledgeIndexOutput{CacheControl: "no-store", Body: status}, nil
}

func (s *Server) knowledgePassageGet(ctx context.Context, identity knowledge.Identity, passage string, revision int64) (*knowledgeContentOutput, error) {
	session := knowledgeSession(ctx)
	existing, err := session.Service.ResolveIdentity(ctx, identity)
	if err != nil {
		return nil, s.knowledgeError(ctx, err, false)
	}
	page, err := session.Service.ReadPassage(ctx, existing.ID, passage, revision, session.Limits.ContentPageKiB*1024)
	if err != nil {
		return nil, s.knowledgeError(ctx, err, false)
	}
	return &knowledgeContentOutput{CacheControl: "no-store", Body: page}, nil
}

func (s *Server) knowledgeRevisionGet(ctx context.Context, identity knowledge.Identity, revision int64) (*knowledgeRevisionOutput, error) {
	session := knowledgeSession(ctx)
	existing, err := session.Service.ResolveIdentity(ctx, identity)
	if err != nil {
		return nil, s.knowledgeError(ctx, err, false)
	}
	r, err := session.Service.Revision(ctx, existing.ID, revision)
	if err != nil {
		return nil, s.knowledgeError(ctx, err, false)
	}
	return &knowledgeRevisionOutput{CacheControl: "no-store", Body: r}, nil
}

// --- bare, cross-scope routes: /api/v1/knowledge:* ---

func (s *Server) knowledgeLookup(ctx context.Context, id string) (*knowledgeStatOutput, error) {
	service := knowledgeSession(ctx).Service
	stat, err := service.Stat(ctx, id)
	if err != nil {
		return nil, s.knowledgeError(ctx, err, false)
	}
	return &knowledgeStatOutput{CacheControl: "no-store", Body: knowledge.StatResponse{Stat: stat, ETag: corpusETag(stat.ID, stat.Revision)}}, nil
}

func (s *Server) knowledgeSearch(ctx context.Context, in knowledge.SearchRequest) (*knowledgeSearchOutput, error) {
	session := knowledgeSession(ctx)
	filter, err := session.Service.Select(in.Scopes, in.Keys, false)
	if err != nil {
		return nil, s.knowledgeError(ctx, err, false)
	}
	limit := in.Limit
	if limit == 0 {
		limit = session.Limits.SearchResults
	}
	results, err := session.Service.Search(ctx, knowledge.SearchQuery{
		Filter: filter, Text: in.Query, Mode: in.Mode, Limit: limit,
		Sources: in.Sources, Languages: in.Languages,
	})
	if err != nil {
		return nil, s.knowledgeError(ctx, err, false)
	}
	body := results
	body.Results = []knowledge.Match{}
	header, _ := json.Marshal(body)
	size := len(header) + 1 // JSON encoder newline.
	// Account for actual JSON escaping, including large titles and source fields.
	for _, result := range results.Results {
		encoded, err := json.Marshal(result)
		if err != nil {
			return nil, s.knowledgeError(ctx, err, false)
		}
		if len(body.Results) > 0 {
			size++
		}
		if size+len(encoded) > session.Limits.SearchResponseKiB*1024 {
			if len(body.Results) == 0 {
				return nil, s.knowledgeError(ctx, &corpus.ValidationError{Field: "knowledgeLimits.searchResponseKiB", Problem: "too small for the first result; increase the search response limit"}, false)
			}
			body.Partial = true
			break
		}
		size += len(encoded)
		body.Results = append(body.Results, result)
	}
	return &knowledgeSearchOutput{CacheControl: "no-store", Body: body}, nil
}

type knowledgeReindexInput struct {
	IfMatch string `header:"If-Match"`
	Body    knowledge.ReindexRequest
}
type knowledgeReindexOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         knowledge.ReindexResponse
}

// knowledgeReindex rebuilds knowledge entry embeddings.
func (s *Server) knowledgeReindex(ctx context.Context, in *knowledgeReindexInput) (*knowledgeReindexOutput, error) {
	var revision int64
	var err error
	if in.Body.ID != "" {
		revision, err = corpusPrecondition(in.Body.ID, in.IfMatch)
		if err != nil {
			return nil, err
		}
	} else if in.IfMatch != "" {
		return nil, Refuse(InvalidArgument, "If-Match requires a knowledge entry ID")
	}
	request, err := knowledgeSession(ctx).Service.Reindex(ctx, in.Body.ID, revision)
	if err != nil {
		return nil, s.knowledgeError(ctx, err, true)
	}
	return &knowledgeReindexOutput{CacheControl: "no-store", Body: knowledge.ReindexResponse{Request: request}}, nil
}

// --- mounting ---

// knowledgeFamilyPermissions defines permissions for one scope's routes.
// Get covers HEAD and GET; Update covers PUT and PATCH.
type knowledgeFamilyPermissions struct {
	List, Get, Update, Delete, Exclude, Include, IndexGet, PassagesGet, RevisionsGet access.Permission
}

// knowledgeBarePermissions grants access by ID and operations across scopes.
type knowledgeBarePermissions struct {
	Get, RevisionsGet, Lookup, Search, Reindex access.Permission
}

func (s *Server) mountKnowledge(group huma.API, worker bool) {
	knowledgePermissions := struct {
		Project, Elements, Runs, Workflows knowledgeFamilyPermissions
		Bare                               knowledgeBarePermissions
	}{
		Project: knowledgeFamilyPermissions{
			List: access.ProjectKnowledgeList, Get: access.ProjectKnowledgeGet, Update: access.ProjectKnowledgeUpdate,
			Delete: access.ProjectKnowledgeDelete, Exclude: access.ProjectKnowledgeExclude,
			Include: access.ProjectKnowledgeInclude, IndexGet: access.ProjectKnowledgeIndexGet,
			PassagesGet: access.ProjectKnowledgePassagesGet, RevisionsGet: access.ProjectKnowledgeRevisionsGet,
		},
		Elements: knowledgeFamilyPermissions{
			List: access.ElementsKnowledgeList, Get: access.ElementsKnowledgeGet, Update: access.ElementsKnowledgeUpdate,
			Delete: access.ElementsKnowledgeDelete, Exclude: access.ElementsKnowledgeExclude,
			Include: access.ElementsKnowledgeInclude, IndexGet: access.ElementsKnowledgeIndexGet,
			PassagesGet: access.ElementsKnowledgePassagesGet, RevisionsGet: access.ElementsKnowledgeRevisionsGet,
		},
		Runs: knowledgeFamilyPermissions{
			List: access.RunsKnowledgeList, Get: access.RunsKnowledgeGet, Update: access.RunsKnowledgeUpdate,
			Delete: access.RunsKnowledgeDelete, Exclude: access.RunsKnowledgeExclude,
			Include: access.RunsKnowledgeInclude, IndexGet: access.RunsKnowledgeIndexGet,
			PassagesGet: access.RunsKnowledgePassagesGet, RevisionsGet: access.RunsKnowledgeRevisionsGet,
		},
		Workflows: knowledgeFamilyPermissions{
			List: access.WorkflowsKnowledgeList, Get: access.WorkflowsKnowledgeGet, Update: access.WorkflowsKnowledgeUpdate,
			Delete: access.WorkflowsKnowledgeDelete, Exclude: access.WorkflowsKnowledgeExclude,
			Include: access.WorkflowsKnowledgeInclude, IndexGet: access.WorkflowsKnowledgeIndexGet,
			PassagesGet: access.WorkflowsKnowledgePassagesGet, RevisionsGet: access.WorkflowsKnowledgeRevisionsGet,
		},
		Bare: knowledgeBarePermissions{Get: access.KnowledgeGet, RevisionsGet: access.KnowledgeRevisionsGet, Lookup: access.KnowledgeLookup, Search: access.KnowledgeSearch, Reindex: access.KnowledgeReindex},
	}
	if worker {
		s.mountJobKnowledgeFamily(group)
		return
	}

	s.mountProjectKnowledgeFamily(group, knowledgePermissions.Project)
	s.mountElementsKnowledgeFamily(group, knowledgePermissions.Elements)
	s.mountRunsKnowledgeFamily(group, knowledgePermissions.Runs)
	s.mountWorkflowsKnowledgeFamily(group, knowledgePermissions.Workflows)
	s.mountBareKnowledgeFamily(group, knowledgePermissions.Bare)
	s.mountKnowledgeMaintenance(group)
}

// --- project scope: /api/v1/project/knowledge/... ---

type knowledgePutInput struct {
	ObjectKeyInput
	IfMatch      string `header:"If-Match"`
	AllowMissing bool   `query:"allowMissing"`
	Body         knowledge.Publication
}
type knowledgeMetadataInput struct {
	ObjectKeyInput
	IfMatch string `header:"If-Match"`
	Body    knowledge.Metadata
}
type knowledgeMutationInput struct {
	ObjectKeyInput
	IfMatch string `header:"If-Match"`
}
type knowledgeGetInput struct {
	ObjectKeyInput
	Revision int64 `query:"revision" minimum:"0"`
	Offset   int64 `query:"offset" minimum:"0"`
	Limit    int   `query:"limit" minimum:"4"`
}
type knowledgePassageInput struct {
	ObjectKeyInput
	Passage  string `path:"passage" maxLength:"27"`
	Revision int64  `query:"revision" required:"true" minimum:"1"`
}
type knowledgeRevisionKeyInput struct {
	ObjectKeyInput
	Revision int64 `path:"revision" minimum:"1"`
}

func (s *Server) mountProjectKnowledgeFamily(group huma.API, p knowledgeFamilyPermissions) {
	prefix := "/project/knowledge"
	mw := huma.Middlewares{s.knowledgeRequest()}
	scope := corpus.Scope{Kind: corpus.ProjectScope}

	mount(group, p.List, huma.Operation{
		OperationID: "list-project-knowledge", Summary: "List project-scope knowledge entries",
		Method: http.MethodGet, Path: prefix, Errors: refusals, Middlewares: mw,
	}, func(ctx context.Context, in *KnowledgeListQuery) (*knowledgeListOutput, error) {
		return s.knowledgeList(ctx, scope, *in)
	})
	mount(group, p.Get, huma.Operation{
		OperationID: "head-project-knowledge", Summary: "Read a project-scope knowledge entry's metadata",
		Method: http.MethodHead, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *ObjectKeyInput) (*knowledgeMetaOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.knowledgeHead(ctx, knowledge.Identity{Scope: scope, Key: key})
	})
	mount(group, p.Get, huma.Operation{
		OperationID: "read-project-knowledge", Summary: "Read a project-scope knowledge entry",
		Description: "Metadata plus a page of content in one response.",
		Method:      http.MethodGet, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *knowledgeGetInput) (*knowledgeGetOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.knowledgeGet(ctx, knowledge.Identity{Scope: scope, Key: key}, in.Revision, in.Offset, in.Limit)
	})
	mount(group, p.Update, huma.Operation{
		OperationID: "update-project-knowledge", Summary: "Update a project-scope knowledge entry's metadata",
		Description: "The body carries metadata only; content is replaced through PUT.",
		Method:      http.MethodPatch, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *knowledgeMetadataInput) (*knowledgeWriteOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.knowledgePatchMetadata(ctx, knowledge.Identity{Scope: scope, Key: key}, in.IfMatch, in.Body)
	})
	mount(group, p.Update, huma.Operation{
		OperationID: "write-project-knowledge", Summary: "Create or replace a project-scope knowledge entry",
		Description: "Fails with 404 unless it already exists, or allowMissing=true is given to create it.",
		Method:      http.MethodPut, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *knowledgePutInput) (*knowledgeWriteOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.knowledgePut(ctx, knowledge.Identity{Scope: scope, Key: key}, in.IfMatch, in.AllowMissing, in.Body)
	})
	mount(group, p.Delete, huma.Operation{
		OperationID: "delete-project-knowledge", Summary: "Delete a project-scope knowledge entry",
		Method: http.MethodDelete, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *knowledgeMutationInput) (*knowledgeWriteOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.knowledgeDelete(ctx, knowledge.Identity{Scope: scope, Key: key}, in.IfMatch)
	})
	mount(group, p.Exclude, huma.Operation{
		OperationID: "exclude-project-knowledge", Summary: "Hide a project-scope knowledge entry from search, keep it stored",
		Method: http.MethodPost, Path: prefix + "/{key}:exclude", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *knowledgeMutationInput) (*knowledgeWriteOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.knowledgeState(ctx, knowledge.Identity{Scope: scope, Key: key}, in.IfMatch, knowledge.Exclude)
	})
	mount(group, p.Include, huma.Operation{
		OperationID: "include-project-knowledge", Summary: "Reverse excluding a project-scope knowledge entry",
		Method: http.MethodPost, Path: prefix + "/{key}:include", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *knowledgeMutationInput) (*knowledgeWriteOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.knowledgeState(ctx, knowledge.Identity{Scope: scope, Key: key}, in.IfMatch, knowledge.Include)
	})
	mount(group, p.IndexGet, huma.Operation{
		OperationID: "read-project-knowledge-index", Summary: "Read a project-scope knowledge entry's indexing state",
		Method: http.MethodGet, Path: prefix + "/{key}/index", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *ObjectKeyInput) (*knowledgeIndexOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.knowledgeIndexGet(ctx, knowledge.Identity{Scope: scope, Key: key})
	})
	mount(group, p.PassagesGet, huma.Operation{
		OperationID: "read-project-knowledge-passage", Summary: "Read an exact passage of a project-scope knowledge entry",
		Method: http.MethodGet, Path: prefix + "/{key}/passages/{passage}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *knowledgePassageInput) (*knowledgeContentOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.knowledgePassageGet(ctx, knowledge.Identity{Scope: scope, Key: key}, in.Passage, in.Revision)
	})
	mount(group, p.RevisionsGet, huma.Operation{
		OperationID: "read-project-knowledge-revision", Summary: "Read a retained revision of a project-scope knowledge entry",
		Method: http.MethodGet, Path: prefix + "/{key}/revisions/{revision}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *knowledgeRevisionKeyInput) (*knowledgeRevisionOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.knowledgeRevisionGet(ctx, knowledge.Identity{Scope: scope, Key: key}, in.Revision)
	})
}

// --- element scope: /api/v1/elements/{type}/{id}/knowledge/... ---

type elementsKnowledgeListInput struct {
	ElementPathInput
	KnowledgeListQuery
}
type elementsKnowledgeKeyInput struct {
	ElementPathInput
	ObjectKeyInput
}
type elementsKnowledgeGetInput struct {
	ElementPathInput
	ObjectKeyInput
	Revision int64 `query:"revision" minimum:"0"`
	Offset   int64 `query:"offset" minimum:"0"`
	Limit    int   `query:"limit" minimum:"4"`
}
type elementsKnowledgeMetadataInput struct {
	ElementPathInput
	ObjectKeyInput
	IfMatch string `header:"If-Match"`
	Body    knowledge.Metadata
}
type elementsKnowledgePutInput struct {
	ElementPathInput
	ObjectKeyInput
	IfMatch      string `header:"If-Match"`
	AllowMissing bool   `query:"allowMissing"`
	Body         knowledge.Publication
}
type elementsKnowledgeMutationInput struct {
	ElementPathInput
	ObjectKeyInput
	IfMatch string `header:"If-Match"`
}
type elementsKnowledgePassageInput struct {
	ElementPathInput
	ObjectKeyInput
	Passage  string `path:"passage" maxLength:"27"`
	Revision int64  `query:"revision" required:"true" minimum:"1"`
}
type elementsKnowledgeRevisionInput struct {
	ElementPathInput
	ObjectKeyInput
	Revision int64 `path:"revision" minimum:"1"`
}

func (s *Server) mountElementsKnowledgeFamily(group huma.API, p knowledgeFamilyPermissions) {
	prefix := "/elements/{type}/{id}/knowledge"
	mw := huma.Middlewares{s.knowledgeRequest()}
	elementScope := func(in ElementPathInput) corpus.Scope {
		return corpus.Scope{Kind: corpus.ElementScope, Type: in.Type, ID: in.ID}
	}

	mount(group, p.List, huma.Operation{
		OperationID: "list-elements-knowledge", Summary: "List an element's knowledge entries",
		Method: http.MethodGet, Path: prefix, Errors: refusals, Middlewares: mw,
	}, func(ctx context.Context, in *elementsKnowledgeListInput) (*knowledgeListOutput, error) {
		return s.knowledgeList(ctx, elementScope(in.ElementPathInput), in.KnowledgeListQuery)
	})
	mount(group, p.Get, huma.Operation{
		OperationID: "head-elements-knowledge", Summary: "Read an element-scope knowledge entry's metadata",
		Method: http.MethodHead, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *elementsKnowledgeKeyInput) (*knowledgeMetaOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.knowledgeHead(ctx, knowledge.Identity{Scope: elementScope(in.ElementPathInput), Key: key})
	})
	mount(group, p.Get, huma.Operation{
		OperationID: "read-elements-knowledge", Summary: "Read an element-scope knowledge entry",
		Description: "Metadata plus a page of content in one response.",
		Method:      http.MethodGet, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *elementsKnowledgeGetInput) (*knowledgeGetOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.knowledgeGet(ctx, knowledge.Identity{Scope: elementScope(in.ElementPathInput), Key: key}, in.Revision, in.Offset, in.Limit)
	})
	mount(group, p.Update, huma.Operation{
		OperationID: "update-elements-knowledge", Summary: "Update an element-scope knowledge entry's metadata",
		Description: "The body carries metadata only; content is replaced through PUT.",
		Method:      http.MethodPatch, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *elementsKnowledgeMetadataInput) (*knowledgeWriteOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.knowledgePatchMetadata(ctx, knowledge.Identity{Scope: elementScope(in.ElementPathInput), Key: key}, in.IfMatch, in.Body)
	})
	mount(group, p.Update, huma.Operation{
		OperationID: "write-elements-knowledge", Summary: "Create or replace an element-scope knowledge entry",
		Description: "Fails with 404 unless it already exists, or allowMissing=true is given to create it.",
		Method:      http.MethodPut, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *elementsKnowledgePutInput) (*knowledgeWriteOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.knowledgePut(ctx, knowledge.Identity{Scope: elementScope(in.ElementPathInput), Key: key}, in.IfMatch, in.AllowMissing, in.Body)
	})
	mount(group, p.Delete, huma.Operation{
		OperationID: "delete-elements-knowledge", Summary: "Delete an element-scope knowledge entry",
		Method: http.MethodDelete, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *elementsKnowledgeMutationInput) (*knowledgeWriteOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.knowledgeDelete(ctx, knowledge.Identity{Scope: elementScope(in.ElementPathInput), Key: key}, in.IfMatch)
	})
	mount(group, p.Exclude, huma.Operation{
		OperationID: "exclude-elements-knowledge", Summary: "Hide an element-scope knowledge entry from search, keep it stored",
		Method: http.MethodPost, Path: prefix + "/{key}:exclude", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *elementsKnowledgeMutationInput) (*knowledgeWriteOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.knowledgeState(ctx, knowledge.Identity{Scope: elementScope(in.ElementPathInput), Key: key}, in.IfMatch, knowledge.Exclude)
	})
	mount(group, p.Include, huma.Operation{
		OperationID: "include-elements-knowledge", Summary: "Reverse excluding an element-scope knowledge entry",
		Method: http.MethodPost, Path: prefix + "/{key}:include", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *elementsKnowledgeMutationInput) (*knowledgeWriteOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.knowledgeState(ctx, knowledge.Identity{Scope: elementScope(in.ElementPathInput), Key: key}, in.IfMatch, knowledge.Include)
	})
	mount(group, p.IndexGet, huma.Operation{
		OperationID: "read-elements-knowledge-index", Summary: "Read an element-scope knowledge entry's indexing state",
		Method: http.MethodGet, Path: prefix + "/{key}/index", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *elementsKnowledgeKeyInput) (*knowledgeIndexOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.knowledgeIndexGet(ctx, knowledge.Identity{Scope: elementScope(in.ElementPathInput), Key: key})
	})
	mount(group, p.PassagesGet, huma.Operation{
		OperationID: "read-elements-knowledge-passage", Summary: "Read an exact passage of an element-scope knowledge entry",
		Method: http.MethodGet, Path: prefix + "/{key}/passages/{passage}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *elementsKnowledgePassageInput) (*knowledgeContentOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.knowledgePassageGet(ctx, knowledge.Identity{Scope: elementScope(in.ElementPathInput), Key: key}, in.Passage, in.Revision)
	})
	mount(group, p.RevisionsGet, huma.Operation{
		OperationID: "read-elements-knowledge-revision", Summary: "Read a retained revision of an element-scope knowledge entry",
		Method: http.MethodGet, Path: prefix + "/{key}/revisions/{revision}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *elementsKnowledgeRevisionInput) (*knowledgeRevisionOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.knowledgeRevisionGet(ctx, knowledge.Identity{Scope: elementScope(in.ElementPathInput), Key: key}, in.Revision)
	})
}

// --- run scope: /api/v1/runs/{run}/knowledge/... ---

type runsKnowledgeListInput struct {
	RunPathInput
	KnowledgeListQuery
}
type runsKnowledgeKeyInput struct {
	RunPathInput
	ObjectKeyInput
}
type runsKnowledgeGetInput struct {
	RunPathInput
	ObjectKeyInput
	Revision int64 `query:"revision" minimum:"0"`
	Offset   int64 `query:"offset" minimum:"0"`
	Limit    int   `query:"limit" minimum:"4"`
}
type runsKnowledgeMetadataInput struct {
	RunPathInput
	ObjectKeyInput
	IfMatch string `header:"If-Match"`
	Body    knowledge.Metadata
}
type runsKnowledgePutInput struct {
	RunPathInput
	ObjectKeyInput
	IfMatch      string `header:"If-Match"`
	AllowMissing bool   `query:"allowMissing"`
	Body         knowledge.Publication
}
type runsKnowledgeMutationInput struct {
	RunPathInput
	ObjectKeyInput
	IfMatch string `header:"If-Match"`
}
type runsKnowledgePassageInput struct {
	RunPathInput
	ObjectKeyInput
	Passage  string `path:"passage" maxLength:"27"`
	Revision int64  `query:"revision" required:"true" minimum:"1"`
}
type runsKnowledgeRevisionInput struct {
	RunPathInput
	ObjectKeyInput
	Revision int64 `path:"revision" minimum:"1"`
}

func (s *Server) mountRunsKnowledgeFamily(group huma.API, p knowledgeFamilyPermissions) {
	prefix := "/runs/{run}/knowledge"
	mw := huma.Middlewares{s.knowledgeRequest()}
	runScope := func(in RunPathInput) corpus.Scope { return corpus.Scope{Kind: corpus.RunScope, ID: in.Run} }

	mount(group, p.List, huma.Operation{
		OperationID: "list-runs-knowledge", Summary: "List a run's knowledge entries",
		Method: http.MethodGet, Path: prefix, Errors: refusals, Middlewares: mw,
	}, func(ctx context.Context, in *runsKnowledgeListInput) (*knowledgeListOutput, error) {
		return s.knowledgeList(ctx, runScope(in.RunPathInput), in.KnowledgeListQuery)
	})
	mount(group, p.Get, huma.Operation{
		OperationID: "head-runs-knowledge", Summary: "Read a run-scope knowledge entry's metadata",
		Method: http.MethodHead, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *runsKnowledgeKeyInput) (*knowledgeMetaOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.knowledgeHead(ctx, knowledge.Identity{Scope: runScope(in.RunPathInput), Key: key})
	})
	mount(group, p.Get, huma.Operation{
		OperationID: "read-runs-knowledge", Summary: "Read a run-scope knowledge entry",
		Description: "Metadata plus a page of content in one response.",
		Method:      http.MethodGet, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *runsKnowledgeGetInput) (*knowledgeGetOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.knowledgeGet(ctx, knowledge.Identity{Scope: runScope(in.RunPathInput), Key: key}, in.Revision, in.Offset, in.Limit)
	})
	mount(group, p.Update, huma.Operation{
		OperationID: "update-runs-knowledge", Summary: "Update a run-scope knowledge entry's metadata",
		Description: "The body carries metadata only; content is replaced through PUT.",
		Method:      http.MethodPatch, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *runsKnowledgeMetadataInput) (*knowledgeWriteOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.knowledgePatchMetadata(ctx, knowledge.Identity{Scope: runScope(in.RunPathInput), Key: key}, in.IfMatch, in.Body)
	})
	mount(group, p.Update, huma.Operation{
		OperationID: "write-runs-knowledge", Summary: "Create or replace a run-scope knowledge entry",
		Description: "Fails with 404 unless it already exists, or allowMissing=true is given to create it.",
		Method:      http.MethodPut, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *runsKnowledgePutInput) (*knowledgeWriteOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.knowledgePut(ctx, knowledge.Identity{Scope: runScope(in.RunPathInput), Key: key}, in.IfMatch, in.AllowMissing, in.Body)
	})
	mount(group, p.Delete, huma.Operation{
		OperationID: "delete-runs-knowledge", Summary: "Delete a run-scope knowledge entry",
		Method: http.MethodDelete, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *runsKnowledgeMutationInput) (*knowledgeWriteOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.knowledgeDelete(ctx, knowledge.Identity{Scope: runScope(in.RunPathInput), Key: key}, in.IfMatch)
	})
	mount(group, p.Exclude, huma.Operation{
		OperationID: "exclude-runs-knowledge", Summary: "Hide a run-scope knowledge entry from search, keep it stored",
		Method: http.MethodPost, Path: prefix + "/{key}:exclude", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *runsKnowledgeMutationInput) (*knowledgeWriteOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.knowledgeState(ctx, knowledge.Identity{Scope: runScope(in.RunPathInput), Key: key}, in.IfMatch, knowledge.Exclude)
	})
	mount(group, p.Include, huma.Operation{
		OperationID: "include-runs-knowledge", Summary: "Reverse excluding a run-scope knowledge entry",
		Method: http.MethodPost, Path: prefix + "/{key}:include", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *runsKnowledgeMutationInput) (*knowledgeWriteOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.knowledgeState(ctx, knowledge.Identity{Scope: runScope(in.RunPathInput), Key: key}, in.IfMatch, knowledge.Include)
	})
	mount(group, p.IndexGet, huma.Operation{
		OperationID: "read-runs-knowledge-index", Summary: "Read a run-scope knowledge entry's indexing state",
		Method: http.MethodGet, Path: prefix + "/{key}/index", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *runsKnowledgeKeyInput) (*knowledgeIndexOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.knowledgeIndexGet(ctx, knowledge.Identity{Scope: runScope(in.RunPathInput), Key: key})
	})
	mount(group, p.PassagesGet, huma.Operation{
		OperationID: "read-runs-knowledge-passage", Summary: "Read an exact passage of a run-scope knowledge entry",
		Method: http.MethodGet, Path: prefix + "/{key}/passages/{passage}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *runsKnowledgePassageInput) (*knowledgeContentOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.knowledgePassageGet(ctx, knowledge.Identity{Scope: runScope(in.RunPathInput), Key: key}, in.Passage, in.Revision)
	})
	mount(group, p.RevisionsGet, huma.Operation{
		OperationID: "read-runs-knowledge-revision", Summary: "Read a retained revision of a run-scope knowledge entry",
		Method: http.MethodGet, Path: prefix + "/{key}/revisions/{revision}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *runsKnowledgeRevisionInput) (*knowledgeRevisionOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.knowledgeRevisionGet(ctx, knowledge.Identity{Scope: runScope(in.RunPathInput), Key: key}, in.Revision)
	})
}

// --- workflow scope: /api/v1/workflows/{workflow}/knowledge/... ---

type workflowsKnowledgeListInput struct {
	WorkflowPathInput
	KnowledgeListQuery
}
type workflowsKnowledgeKeyInput struct {
	WorkflowPathInput
	ObjectKeyInput
}
type workflowsKnowledgeGetInput struct {
	WorkflowPathInput
	ObjectKeyInput
	Revision int64 `query:"revision" minimum:"0"`
	Offset   int64 `query:"offset" minimum:"0"`
	Limit    int   `query:"limit" minimum:"4"`
}
type workflowsKnowledgeMetadataInput struct {
	WorkflowPathInput
	ObjectKeyInput
	IfMatch string `header:"If-Match"`
	Body    knowledge.Metadata
}
type workflowsKnowledgePutInput struct {
	WorkflowPathInput
	ObjectKeyInput
	IfMatch      string `header:"If-Match"`
	AllowMissing bool   `query:"allowMissing"`
	Body         knowledge.Publication
}
type workflowsKnowledgeMutationInput struct {
	WorkflowPathInput
	ObjectKeyInput
	IfMatch string `header:"If-Match"`
}
type workflowsKnowledgePassageInput struct {
	WorkflowPathInput
	ObjectKeyInput
	Passage  string `path:"passage" maxLength:"27"`
	Revision int64  `query:"revision" required:"true" minimum:"1"`
}
type workflowsKnowledgeRevisionInput struct {
	WorkflowPathInput
	ObjectKeyInput
	Revision int64 `path:"revision" minimum:"1"`
}

func (s *Server) mountWorkflowsKnowledgeFamily(group huma.API, p knowledgeFamilyPermissions) {
	prefix := "/workflows/{workflow}/knowledge"
	mw := huma.Middlewares{s.knowledgeRequest()}
	workflowScope := func(in WorkflowPathInput) corpus.Scope {
		return corpus.Scope{Kind: corpus.WorkflowScope, ID: in.Workflow}
	}

	mount(group, p.List, huma.Operation{
		OperationID: "list-workflows-knowledge", Summary: "List a workflow's knowledge entries",
		Method: http.MethodGet, Path: prefix, Errors: refusals, Middlewares: mw,
	}, func(ctx context.Context, in *workflowsKnowledgeListInput) (*knowledgeListOutput, error) {
		return s.knowledgeList(ctx, workflowScope(in.WorkflowPathInput), in.KnowledgeListQuery)
	})
	mount(group, p.Get, huma.Operation{
		OperationID: "head-workflows-knowledge", Summary: "Read a workflow-scope knowledge entry's metadata",
		Method: http.MethodHead, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *workflowsKnowledgeKeyInput) (*knowledgeMetaOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.knowledgeHead(ctx, knowledge.Identity{Scope: workflowScope(in.WorkflowPathInput), Key: key})
	})
	mount(group, p.Get, huma.Operation{
		OperationID: "read-workflows-knowledge", Summary: "Read a workflow-scope knowledge entry",
		Description: "Metadata plus a page of content in one response.",
		Method:      http.MethodGet, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *workflowsKnowledgeGetInput) (*knowledgeGetOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.knowledgeGet(ctx, knowledge.Identity{Scope: workflowScope(in.WorkflowPathInput), Key: key}, in.Revision, in.Offset, in.Limit)
	})
	mount(group, p.Update, huma.Operation{
		OperationID: "update-workflows-knowledge", Summary: "Update a workflow-scope knowledge entry's metadata",
		Description: "The body carries metadata only; content is replaced through PUT.",
		Method:      http.MethodPatch, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *workflowsKnowledgeMetadataInput) (*knowledgeWriteOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.knowledgePatchMetadata(ctx, knowledge.Identity{Scope: workflowScope(in.WorkflowPathInput), Key: key}, in.IfMatch, in.Body)
	})
	mount(group, p.Update, huma.Operation{
		OperationID: "write-workflows-knowledge", Summary: "Create or replace a workflow-scope knowledge entry",
		Description: "Fails with 404 unless it already exists, or allowMissing=true is given to create it.",
		Method:      http.MethodPut, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *workflowsKnowledgePutInput) (*knowledgeWriteOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.knowledgePut(ctx, knowledge.Identity{Scope: workflowScope(in.WorkflowPathInput), Key: key}, in.IfMatch, in.AllowMissing, in.Body)
	})
	mount(group, p.Delete, huma.Operation{
		OperationID: "delete-workflows-knowledge", Summary: "Delete a workflow-scope knowledge entry",
		Method: http.MethodDelete, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *workflowsKnowledgeMutationInput) (*knowledgeWriteOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.knowledgeDelete(ctx, knowledge.Identity{Scope: workflowScope(in.WorkflowPathInput), Key: key}, in.IfMatch)
	})
	mount(group, p.Exclude, huma.Operation{
		OperationID: "exclude-workflows-knowledge", Summary: "Hide a workflow-scope knowledge entry from search, keep it stored",
		Method: http.MethodPost, Path: prefix + "/{key}:exclude", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *workflowsKnowledgeMutationInput) (*knowledgeWriteOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.knowledgeState(ctx, knowledge.Identity{Scope: workflowScope(in.WorkflowPathInput), Key: key}, in.IfMatch, knowledge.Exclude)
	})
	mount(group, p.Include, huma.Operation{
		OperationID: "include-workflows-knowledge", Summary: "Reverse excluding a workflow-scope knowledge entry",
		Method: http.MethodPost, Path: prefix + "/{key}:include", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *workflowsKnowledgeMutationInput) (*knowledgeWriteOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.knowledgeState(ctx, knowledge.Identity{Scope: workflowScope(in.WorkflowPathInput), Key: key}, in.IfMatch, knowledge.Include)
	})
	mount(group, p.IndexGet, huma.Operation{
		OperationID: "read-workflows-knowledge-index", Summary: "Read a workflow-scope knowledge entry's indexing state",
		Method: http.MethodGet, Path: prefix + "/{key}/index", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *workflowsKnowledgeKeyInput) (*knowledgeIndexOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.knowledgeIndexGet(ctx, knowledge.Identity{Scope: workflowScope(in.WorkflowPathInput), Key: key})
	})
	mount(group, p.PassagesGet, huma.Operation{
		OperationID: "read-workflows-knowledge-passage", Summary: "Read an exact passage of a workflow-scope knowledge entry",
		Method: http.MethodGet, Path: prefix + "/{key}/passages/{passage}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *workflowsKnowledgePassageInput) (*knowledgeContentOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.knowledgePassageGet(ctx, knowledge.Identity{Scope: workflowScope(in.WorkflowPathInput), Key: key}, in.Passage, in.Revision)
	})
	mount(group, p.RevisionsGet, huma.Operation{
		OperationID: "read-workflows-knowledge-revision", Summary: "Read a retained revision of a workflow-scope knowledge entry",
		Method: http.MethodGet, Path: prefix + "/{key}/revisions/{revision}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *workflowsKnowledgeRevisionInput) (*knowledgeRevisionOutput, error) {
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.knowledgeRevisionGet(ctx, knowledge.Identity{Scope: workflowScope(in.WorkflowPathInput), Key: key}, in.Revision)
	})
}

// --- bare, cross-scope: /api/v1/knowledge:* ---

type knowledgeLookupInput struct {
	Body knowledge.LookupRequest
}
type knowledgeSearchInput struct {
	Body knowledge.SearchRequest
}

type knowledgeIDInput struct {
	ID       string `path:"id" maxLength:"64"`
	Revision int64  `query:"revision" minimum:"0"`
	Offset   int64  `query:"offset" minimum:"0"`
	Limit    int    `query:"limit" minimum:"4"`
}
type knowledgeIDRevisionInput struct {
	ID       string `path:"id" maxLength:"64"`
	Revision int64  `path:"revision" minimum:"1"`
	Offset   int64  `query:"offset" minimum:"0"`
	Limit    int    `query:"limit" minimum:"4"`
}

func (s *Server) mountBareKnowledgeFamily(group huma.API, p knowledgeBarePermissions) {
	mw := huma.Middlewares{s.knowledgeRequest()}
	mount(group, p.Get, huma.Operation{
		OperationID: "knowledge-get", Summary: "Read a knowledge entry by ID",
		Method: http.MethodGet, Path: "/knowledge/{id}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *knowledgeIDInput) (*knowledgeGetOutput, error) {
		value, err := knowledgeSession(ctx).Service.Get(ctx, in.ID)
		if err != nil {
			return nil, s.knowledgeError(ctx, err, false)
		}
		return s.knowledgeRead(ctx, value, in.Revision, in.Offset, in.Limit)
	})
	mount(group, p.RevisionsGet, huma.Operation{
		OperationID: "knowledge-revisions-get", Summary: "Read a retained knowledge entry revision by ID",
		Method: http.MethodGet, Path: "/knowledge/{id}/revisions/{revision}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *knowledgeIDRevisionInput) (*knowledgeGetOutput, error) {
		value, err := knowledgeSession(ctx).Service.Version(ctx, in.ID, in.Revision)
		if err != nil {
			return nil, s.knowledgeError(ctx, err, false)
		}
		limit := knowledgeSession(ctx).Limits.ContentPageKiB * 1024
		if in.Limit > 0 {
			limit = min(limit, in.Limit)
		}
		text, next, err := retainedContentPage(value.Text, in.Offset, limit)
		if err != nil {
			return nil, s.knowledgeError(ctx, err, false)
		}
		page := knowledge.ContentPage{ID: value.ID, Revision: value.Revision, Offset: in.Offset, Content: text, TotalBytes: int64(len(value.Text)), NextOffset: next}
		return &knowledgeGetOutput{ETag: corpusETag(value.ID, value.Revision), CacheControl: "no-store", Body: knowledgeEnvelope{Entry: value.Entry, Content: page}}, nil
	})

	mount(group, p.Lookup, huma.Operation{
		OperationID: "knowledge-lookup", Summary: "Resolve an opaque knowledge entry reference",
		Description: "Resolve an opaque knowledge entry ID found in another record (a run activity record, a read reference, the audit journal) back to a fetchable scope/key address.",
		Method:      http.MethodPost, Path: "/knowledge:lookup", Errors: refusals, Middlewares: mw,
	}, func(ctx context.Context, in *knowledgeLookupInput) (*knowledgeStatOutput, error) {
		return s.knowledgeLookup(ctx, in.Body.ID)
	})
	mount(group, p.Search, huma.Operation{
		OperationID: "knowledge-search", Summary: "Search knowledge entries across scopes",
		Method: http.MethodPost, Path: "/knowledge:search", Errors: refusals, Middlewares: mw,
	}, func(ctx context.Context, in *knowledgeSearchInput) (*knowledgeSearchOutput, error) {
		return s.knowledgeSearch(ctx, in.Body)
	})
	mount(group, p.Reindex, huma.Operation{
		OperationID: "knowledge-reindex", Summary: "Request reindexing of knowledge entries", DefaultStatus: 202,
		Method: http.MethodPost, Path: "/knowledge:reindex", Errors: refusals, Middlewares: mw,
	}, s.knowledgeReindex)
}

// --- job-scoped: /api/v1/jobRuns/{jobRun}/knowledge/... ---

// JobKnowledgeScopeInput selects a scope; run and element IDs come from the job token.
type JobKnowledgeScopeInput struct {
	Scope corpus.ScopeKind `query:"scope" enum:"project,element,run,workflow" required:"true"`
}

func (in JobKnowledgeScopeInput) resolve(service *knowledge.Service) (corpus.Scope, error) {
	return service.ResolveScope(corpus.Scope{Kind: in.Scope})
}

type jobKnowledgeListInput struct {
	JobKnowledgeScopeInput
	KnowledgeListQuery
}
type jobKnowledgeKeyInput struct {
	JobKnowledgeScopeInput
	ObjectKeyInput
}
type jobKnowledgeGetInput struct {
	JobKnowledgeScopeInput
	ObjectKeyInput
	Revision int64 `query:"revision" minimum:"0"`
	Offset   int64 `query:"offset" minimum:"0"`
	Limit    int   `query:"limit" minimum:"4"`
}
type jobKnowledgeMetadataInput struct {
	JobKnowledgeScopeInput
	ObjectKeyInput
	IfMatch string `header:"If-Match"`
	Body    knowledge.Metadata
}
type jobKnowledgePutInput struct {
	JobKnowledgeScopeInput
	ObjectKeyInput
	IfMatch      string `header:"If-Match"`
	AllowMissing bool   `query:"allowMissing"`
	Body         knowledge.Publication
}
type jobKnowledgeMutationInput struct {
	JobKnowledgeScopeInput
	ObjectKeyInput
	IfMatch string `header:"If-Match"`
}
type jobKnowledgePassageInput struct {
	JobKnowledgeScopeInput
	ObjectKeyInput
	Passage  string `path:"passage" maxLength:"27"`
	Revision int64  `query:"revision" required:"true" minimum:"1"`
}

func (s *Server) mountJobKnowledgeFamily(group huma.API) {
	prefix := "/{jobRun}/knowledge"
	mw := huma.Middlewares{s.knowledgeRequest()}

	huma.Register(group, huma.Operation{
		OperationID: "job-list-knowledge", Summary: "List knowledge entry metadata",
		Method: http.MethodGet, Path: prefix, Errors: refusals, Middlewares: mw,
	}, func(ctx context.Context, in *jobKnowledgeListInput) (*knowledgeListOutput, error) {
		// knowledgeList resolves the scope itself, through Select's own
		// ResolveScope call; resolving it again here first would hand Select an
		// already-resolved scope carrying a run/element ID, which a job may not
		// supply directly (see Service.ResolveScope).
		return s.knowledgeList(ctx, corpus.Scope{Kind: in.Scope}, in.KnowledgeListQuery)
	})
	huma.Register(group, huma.Operation{
		OperationID: "job-head-knowledge", Summary: "Read a knowledge entry's metadata",
		Method: http.MethodHead, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *jobKnowledgeKeyInput) (*knowledgeMetaOutput, error) {
		service := knowledgeSession(ctx).Service
		scope, err := in.resolve(service)
		if err != nil {
			return nil, s.knowledgeError(ctx, err, false)
		}
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.knowledgeHead(ctx, knowledge.Identity{Scope: scope, Key: key})
	})
	huma.Register(group, huma.Operation{
		OperationID: "job-read-knowledge", Summary: "Read a knowledge entry",
		Description: "Metadata plus a page of content in one response.",
		Method:      http.MethodGet, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *jobKnowledgeGetInput) (*knowledgeGetOutput, error) {
		service := knowledgeSession(ctx).Service
		scope, err := in.resolve(service)
		if err != nil {
			return nil, s.knowledgeError(ctx, err, false)
		}
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.knowledgeGet(ctx, knowledge.Identity{Scope: scope, Key: key}, in.Revision, in.Offset, in.Limit)
	})
	huma.Register(group, huma.Operation{
		OperationID: "job-update-knowledge", Summary: "Update a knowledge entry's metadata",
		Description: "The body carries metadata only; content is replaced through PUT.",
		Method:      http.MethodPatch, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *jobKnowledgeMetadataInput) (*knowledgeWriteOutput, error) {
		service := knowledgeSession(ctx).Service
		scope, err := in.resolve(service)
		if err != nil {
			return nil, s.knowledgeError(ctx, err, false)
		}
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.knowledgePatchMetadata(ctx, knowledge.Identity{Scope: scope, Key: key}, in.IfMatch, in.Body)
	})
	huma.Register(group, huma.Operation{
		OperationID: "job-write-knowledge", Summary: "Create or replace a knowledge entry",
		Description: "Fails with 404 unless it already exists, or allowMissing=true is given to create it.",
		Method:      http.MethodPut, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *jobKnowledgePutInput) (*knowledgeWriteOutput, error) {
		service := knowledgeSession(ctx).Service
		scope, err := in.resolve(service)
		if err != nil {
			return nil, s.knowledgeError(ctx, err, false)
		}
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.knowledgePut(ctx, knowledge.Identity{Scope: scope, Key: key}, in.IfMatch, in.AllowMissing, in.Body)
	})
	huma.Register(group, huma.Operation{
		OperationID: "job-delete-knowledge", Summary: "Delete a knowledge entry",
		Method: http.MethodDelete, Path: prefix + "/{key}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *jobKnowledgeMutationInput) (*knowledgeWriteOutput, error) {
		service := knowledgeSession(ctx).Service
		scope, err := in.resolve(service)
		if err != nil {
			return nil, s.knowledgeError(ctx, err, false)
		}
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.knowledgeDelete(ctx, knowledge.Identity{Scope: scope, Key: key}, in.IfMatch)
	})
	huma.Register(group, huma.Operation{
		OperationID: "job-read-knowledge-index", Summary: "Read a knowledge entry's indexing state",
		Method: http.MethodGet, Path: prefix + "/{key}/index", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *jobKnowledgeKeyInput) (*knowledgeIndexOutput, error) {
		service := knowledgeSession(ctx).Service
		scope, err := in.resolve(service)
		if err != nil {
			return nil, s.knowledgeError(ctx, err, false)
		}
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.knowledgeIndexGet(ctx, knowledge.Identity{Scope: scope, Key: key})
	})
	huma.Register(group, huma.Operation{
		OperationID: "job-read-knowledge-passage", Summary: "Read an exact passage of a knowledge entry",
		Method: http.MethodGet, Path: prefix + "/{key}/passages/{passage}", Errors: corpusOpErrors(), Middlewares: mw,
	}, func(ctx context.Context, in *jobKnowledgePassageInput) (*knowledgeContentOutput, error) {
		service := knowledgeSession(ctx).Service
		scope, err := in.resolve(service)
		if err != nil {
			return nil, s.knowledgeError(ctx, err, false)
		}
		key, err := decodeObjectKey(in.Key)
		if err != nil {
			return nil, err
		}
		return s.knowledgePassageGet(ctx, knowledge.Identity{Scope: scope, Key: key}, in.Passage, in.Revision)
	})

	huma.Register(group, huma.Operation{
		OperationID: "job-knowledge-lookup", Summary: "Resolve an opaque knowledge entry reference",
		Method: http.MethodPost, Path: "/{jobRun}/knowledge:lookup", Errors: refusals, Middlewares: mw,
	}, func(ctx context.Context, in *struct {
		JobRun string `path:"jobRun"`
		Body   knowledge.LookupRequest
	}) (*knowledgeStatOutput, error) {
		return s.knowledgeLookup(ctx, in.Body.ID)
	})
	huma.Register(group, huma.Operation{
		OperationID: "job-knowledge-search", Summary: "Search knowledge entries",
		Method: http.MethodPost, Path: "/{jobRun}/knowledge:search", Errors: refusals, Middlewares: mw,
	}, func(ctx context.Context, in *struct {
		JobRun string `path:"jobRun"`
		Body   knowledge.SearchRequest
	}) (*knowledgeSearchOutput, error) {
		return s.knowledgeSearch(ctx, in.Body)
	})
}

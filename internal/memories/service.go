package memories

import (
	"context"
	"slices"
	"time"
	"unicode/utf8"

	"code.kilantis.com/ordos/internal/corpus"
)

// Store keeps mutations atomic; callers supply a request-scoped implementation
// whose writes check the authenticated attempt in the same transaction.
type Store interface {
	StorageLimits() corpus.Limits
	RecordAccess(context.Context, string, string, string, []Memory) error
	Activity(context.Context, ActivityQuery) (corpus.Page[Activity], error)
	IndexOverview(context.Context, string) (corpus.IndexOverview, error)
	IndexStatus(context.Context, string) (corpus.IndexStatus, error)
	IndexPending(context.Context, SearchQuery) (int64, error)
	HasVectors(context.Context, SearchQuery) (bool, error)
	Materialize(context.Context, SearchQuery, []corpus.Hit) ([]Match, bool, error)
	CurrentMatches(context.Context, SearchQuery, []Match) ([]Match, error)
	Reindex(context.Context, string, int64) (string, error)
	Get(context.Context, string) (Memory, error)
	Lookup(context.Context, Identity) (Memory, error)
	Content(context.Context, string) (Content, error)
	Create(context.Context, Identity, Publication, string) (Memory, error)
	Replace(context.Context, string, int64, Publication, string) (Result, error)
	Apply(context.Context, string, int64, Action, string) (Result, error)
	List(context.Context, ListQuery) (corpus.Page[ListItem], error)
	Elements(context.Context, ElementsQuery) (corpus.Page[ElementActivity], error)
	Search(context.Context, SearchQuery) ([]Match, error)
	ReadContent(context.Context, string, int64, int64, int, bool) (ContentPage, error)
	RecordRead(context.Context, string, string, string, int64) error
	Revision(context.Context, string, int64) (Revision, error)
	Version(context.Context, string, int64) (Content, error)
	ActivityVersion(context.Context, string, string, int64) (Content, error)
	Journal(context.Context, JournalQuery) (corpus.Page[Mutation], error)
	ReadReferences(context.Context, string, int, string) (corpus.Page[ReadReference], error)
}

type ContentPage struct {
	ID         string `json:"id"`
	Revision   int64  `json:"revision"`
	Offset     int64  `json:"offset"`
	Content    string `json:"content"`
	TotalBytes int64  `json:"totalBytes"`
	NextOffset *int64 `json:"nextOffset,omitempty"`
}

// Revision contains the title and text retained for a memory revision.
type Revision struct {
	Memory   string `json:"memory"`
	Revision int64  `json:"revision"`
	Title    string `json:"title"`
	Text     string `json:"text"`
}

type ReadReference struct {
	Key      string    `json:"key"`
	Attempt  string    `json:"attempt"`
	Memory   string    `json:"memory"`
	Revision int64     `json:"revision"`
	At       time.Time `json:"at"`
}

// OperatorRights are an operator's coarse rights over memories. Unlike a
// knowledge entry, a memory has no external author, so an operator may write one
// directly — the memory editor in the interface does exactly that.
type OperatorRights struct{ List, Read, Write, Delete, Exclude, Audit, Reindex bool }

// Access is constructed from authenticated server state, never decoded from a request.
type Access struct {
	Actor       string
	Job         string
	RunID       string
	Element     corpus.Scope
	Languages   corpus.Languages
	Read, Write corpus.Filter
	// ElementTypes are the element types whose memories a job reads in every
	// element of that type, beyond Read. They grant no write.
	ElementTypes []string
	Operator     *OperatorRights
}

type Service struct {
	store  Store
	engine *corpus.Engine
	access Access
}

func NewService(store Store, access Access, engine *corpus.Engine) *Service {
	return &Service{store: store, access: access, engine: engine}
}

func (s *Service) canRead(d Memory) bool {
	if s.access.Operator != nil {
		return s.access.Operator.Read
	}
	return d.State == corpus.Active && s.reads(d.Scope, d.Key)
}

// reads reports whether a job's grants cover reading one address: its
// declared scopes, or an element of a type it reads in every element.
func (s *Service) reads(scope corpus.Scope, key string) bool {
	return s.access.Read.Allows(scope, key) || s.elementGranted(scope)
}

// elementGranted reports whether a job reads the memories of the element
// scope through its element type grant.
func (s *Service) elementGranted(scope corpus.Scope) bool {
	return s.access.Operator == nil && scope.Kind == corpus.ElementScope && scope.Validate() == nil &&
		slices.Contains(s.access.ElementTypes, scope.Type)
}

func (s *Service) canWrite(d Memory) bool {
	if s.access.Operator != nil {
		return s.access.Operator.Write
	}
	return s.access.Write.Allows(d.Scope, d.Key)
}

// visible is Stat's broader visibility: a memory the caller may read or
// write, in any state (including excluded or deleted), unlike canRead's
// currently-readable-only check.
func (s *Service) visible(d Memory) bool {
	if s.access.Operator == nil {
		return s.reads(d.Scope, d.Key) || s.access.Write.Allows(d.Scope, d.Key)
	}
	return s.canRead(d)
}

// readDenied reports a job reading outside its declared read access, whether or
// not a memory exists there. Operators are checked by their route permission.
func (s *Service) readDenied(scope corpus.Scope, key string) bool {
	return s.access.Operator == nil && !s.reads(scope, key)
}

func (s *Service) Get(ctx context.Context, id string) (Memory, error) {
	d, err := s.store.Get(ctx, id)
	if err != nil {
		return Memory{}, err
	}
	if s.readDenied(d.Scope, d.Key) {
		return Memory{}, corpus.ErrForbidden
	}
	if !s.canRead(d) {
		return Memory{}, corpus.ErrNotFound
	}
	return d, nil
}

// GetByIdentity resolves an address and checks read access.
func (s *Service) GetByIdentity(ctx context.Context, identity Identity) (Memory, error) {
	if s.readDenied(identity.Scope, identity.Key) {
		return Memory{}, corpus.ErrForbidden
	}
	d, err := s.store.Lookup(ctx, identity)
	if err != nil {
		return Memory{}, err
	}
	if !s.canRead(d) {
		return Memory{}, corpus.ErrNotFound
	}
	return d, nil
}

// ResolveIdentity resolves an address; the following operation must authorize access.
func (s *Service) ResolveIdentity(ctx context.Context, identity Identity) (Memory, error) {
	return s.store.Lookup(ctx, identity)
}

type Stat struct {
	Identity
	ID       string       `json:"id"`
	Revision int64        `json:"revision"`
	State    corpus.State `json:"state"`
}

type WriteResult struct {
	Stat
	Changed bool `json:"changed"`
}

func stat(d Memory) Stat {
	return Stat{Identity: d.Identity, ID: d.ID, Revision: d.Revision, State: d.State}
}
func written(r Result) WriteResult { return WriteResult{Stat: stat(r.Memory), Changed: r.Changed} }

// Stat resolves an internal ID to its current address for an authorized reader or writer.
func (s *Service) Stat(ctx context.Context, id string) (Stat, error) {
	d, err := s.store.Get(ctx, id)
	if err != nil {
		return Stat{}, err
	}
	if s.access.Operator == nil && !s.visible(d) {
		return Stat{}, corpus.ErrForbidden
	}
	if !s.visible(d) {
		return Stat{}, corpus.ErrNotFound
	}
	return stat(d), nil
}

func (s *Service) Create(ctx context.Context, id Identity, p Publication) (WriteResult, error) {
	if err := id.Validate(); err != nil {
		return WriteResult{}, err
	}
	if !s.canWrite(Memory{Identity: id}) {
		return WriteResult{}, corpus.ErrForbidden
	}
	if p.Language == "" {
		p.Language = s.access.Languages.Documentation
	}
	d, err := s.store.Create(ctx, id, p, s.access.Actor)
	if err == nil {
		s.engine.Wake()
	}
	return WriteResult{Stat: stat(d), Changed: err == nil}, err
}

func (s *Service) Replace(ctx context.Context, id string, revision int64, p Publication) (WriteResult, error) {
	d, err := s.store.Get(ctx, id)
	if err != nil {
		return WriteResult{}, err
	}
	if !s.canWrite(d) {
		return WriteResult{}, corpus.ErrNotFound
	}
	if p.Language == "" {
		p.Language = d.Language
		if p.Language == "" {
			p.Language = s.access.Languages.Documentation
		}
	}
	result, err := s.store.Replace(ctx, id, revision, p, s.access.Actor)
	if err == nil && result.Changed {
		s.engine.Wake()
	}
	return written(result), err
}

// ReplaceMetadata keeps the current text and uses Replace to check the revision
// and update the search index.
func (s *Service) ReplaceMetadata(ctx context.Context, id string, revision int64, m Metadata) (WriteResult, error) {
	content, err := s.store.Content(ctx, id)
	if err != nil {
		return WriteResult{}, err
	}
	if !s.canWrite(content.Memory) {
		return WriteResult{}, corpus.ErrNotFound
	}
	return s.Replace(ctx, id, revision, Publication{Metadata: m, Text: content.Text})
}

// Apply runs a state action.
func (s *Service) Apply(ctx context.Context, id string, revision int64, action Action) (WriteResult, error) {
	d, err := s.store.Get(ctx, id)
	if err != nil {
		return WriteResult{}, err
	}
	allowed := false
	if s.access.Operator != nil {
		switch action {
		case Delete:
			allowed = s.access.Operator.Delete
		case Exclude, Include:
			allowed = s.access.Operator.Exclude
		}
	} else if action == Delete {
		allowed = s.canWrite(d)
	}
	if !allowed {
		return WriteResult{}, corpus.ErrNotFound
	}
	result, err := s.store.Apply(ctx, id, revision, action, s.access.Actor)
	if err == nil && result.Changed {
		s.engine.Wake()
	}
	return written(result), err
}

func (s *Service) ReadContent(ctx context.Context, id string, revision, offset int64, limit int) (ContentPage, error) {
	if _, err := s.Get(ctx, id); err != nil {
		return ContentPage{}, err
	}
	page, err := s.store.ReadContent(ctx, id, revision, offset, limit, s.access.Operator != nil)
	if err != nil {
		return ContentPage{}, err
	}
	if s.access.Job != "" {
		if err = s.store.RecordRead(ctx, s.access.Job, s.access.RunID, id, page.Revision); err != nil {
			return ContentPage{}, err
		}
	}
	return page, nil
}

func (s *Service) ReadPassage(ctx context.Context, id, passage string, revision int64, limit int) (ContentPage, error) {
	if _, err := s.Get(ctx, id); err != nil {
		return ContentPage{}, err
	}
	span, err := corpus.ParsePassage(passage)
	if err != nil {
		return ContentPage{}, err
	}
	length := span.End - span.Start
	if revision < 1 || length > int64(limit) || limit < 4 {
		return ContentPage{}, &corpus.ValidationError{Field: "passage", Problem: "requires a revision and a range within the content page limit"}
	}
	page, err := s.store.ReadContent(ctx, id, revision, span.Start, max(4, int(length)), s.access.Operator != nil)
	if err != nil {
		return ContentPage{}, err
	}
	if length > int64(len(page.Content)) || !utf8.ValidString(page.Content[:length]) {
		return ContentPage{}, &corpus.ValidationError{Field: "passage", Problem: "must end at a UTF-8 boundary within the content"}
	}
	page.Content, page.NextOffset = page.Content[:length], nil
	if s.access.Job != "" {
		if err := s.store.RecordRead(ctx, s.access.Job, s.access.RunID, id, page.Revision); err != nil {
			return ContentPage{}, err
		}
	}
	return page, nil
}

// ResolveScope refuses client-supplied identities on job routes.
func (s *Service) ResolveScope(scope corpus.Scope) (corpus.Scope, error) {
	if s.access.Operator != nil {
		return scope, scope.Validate()
	}
	if scope.ID != "" || scope.Type != "" {
		if s.elementGranted(scope) {
			return scope, nil
		}
		return corpus.Scope{}, &corpus.ValidationError{Field: "scope", Problem: "job scopes cannot supply element IDs"}
	}
	switch scope.Kind {
	case corpus.ProjectScope:
		return scope, nil
	case corpus.ElementScope:
		return s.access.Element, nil
	default:
		return corpus.Scope{}, &corpus.ValidationError{Field: "scope", Problem: "must be project or element"}
	}
}

// Select narrows the caller's grants with the scopes and keys a request names.
func (s *Service) Select(scopes []corpus.Scope, keys []string, list bool) (corpus.Filter, error) {
	resolved := make([]corpus.Scope, 0, len(scopes))
	for _, scope := range scopes {
		scope, err := s.ResolveScope(scope)
		if err != nil {
			return nil, err
		}
		resolved = append(resolved, scope)
	}
	granted, err := s.readFilter(list, resolved)
	if err != nil {
		return nil, err
	}
	// The scopes are resolved above: a second resolution would refuse the
	// run's own element, which a job never names by its ID.
	return corpus.Select(granted, resolved, keys, func(scope corpus.Scope) (corpus.Scope, error) { return scope, nil })
}

// readFilter returns the caller's read grants for a request naming scopes. A
// job's element type grant covers only the elements a request names, so a
// request naming no scope reads the job's declared scopes alone.
func (s *Service) readFilter(list bool, scopes []corpus.Scope) (corpus.Filter, error) {
	if s.access.Operator != nil {
		if list && !s.access.Operator.List || !list && !s.access.Operator.Read {
			return nil, corpus.ErrForbidden
		}
		return corpus.Filter{{AllScopes: true}}, nil
	}
	granted := slices.Clone(s.access.Read)
	for _, scope := range scopes {
		if s.elementGranted(scope) && !s.access.Read.Allows(scope, "") {
			granted = append(granted, corpus.Selector{Scope: scope})
		}
	}
	if len(granted) == 0 {
		return nil, corpus.ErrForbidden
	}
	return granted, nil
}

// Filter intersects a requested filter with the caller's grants.
func (s *Service) Filter(requested corpus.Filter, keys []string, list bool) (corpus.Filter, error) {
	var scopes []corpus.Scope
	for _, selector := range requested {
		if !selector.AllScopes {
			scopes = append(scopes, selector.Scope)
		}
	}
	allowed, err := s.readFilter(list, scopes)
	if err != nil {
		return nil, err
	}
	return corpus.Restrict(requested, allowed, keys)
}

func (s *Service) List(ctx context.Context, q ListQuery) (corpus.Page[ListItem], error) {
	filter, err := s.Filter(q.Filter, nil, true)
	if err != nil {
		return corpus.Page[ListItem]{}, err
	}
	if s.access.Operator == nil {
		for _, state := range q.States {
			if state != corpus.Active {
				return corpus.Page[ListItem]{}, corpus.ErrForbidden
			}
		}
	}
	q.Filter = filter
	page, err := s.store.List(ctx, q)
	if err != nil {
		return page, err
	}
	refs := make([]Memory, 0, len(page.Items))
	for _, item := range page.Items {
		refs = append(refs, item.Memory)
	}
	if err = s.RecordAccess(ctx, "list", refs); err != nil {
		return corpus.Page[ListItem]{}, err
	}
	if s.access.Operator == nil {
		for i := range page.Items {
			page.Items[i].Index.Error = ""
			page.Items[i].Index.Attempts = 0
			page.Items[i].Index.NextAttempt = nil
		}
	}
	return page, err
}

// Elements lists the elements of one type holding active memories, the least
// recently changed first. A job lists only the types it reads in every
// element; an operator needs the list right.
func (s *Service) Elements(ctx context.Context, q ElementsQuery) (corpus.Page[ElementActivity], error) {
	if !corpus.ValidElementType(q.Type) {
		return corpus.Page[ElementActivity]{}, &corpus.ValidationError{Field: "type", Problem: "must be an element type"}
	}
	if s.access.Operator != nil {
		if !s.access.Operator.List {
			return corpus.Page[ElementActivity]{}, corpus.ErrForbidden
		}
	} else if !slices.Contains(s.access.ElementTypes, q.Type) {
		return corpus.Page[ElementActivity]{}, corpus.ErrForbidden
	}
	return s.store.Elements(ctx, q)
}

func (s *Service) IndexStatus(ctx context.Context, id string) (corpus.IndexStatus, error) {
	if _, err := s.Stat(ctx, id); err != nil {
		return corpus.IndexStatus{}, err
	}
	status, err := s.store.IndexStatus(ctx, id)
	if s.access.Operator == nil {
		status.Error = ""
		status.Attempts = 0
		status.NextAttempt = nil
	}
	return status, err
}

func (s *Service) Reindex(ctx context.Context, id string, revision int64) (string, error) {
	if s.access.Operator == nil || !s.access.Operator.Reindex {
		return "", corpus.ErrForbidden
	}
	request, err := s.store.Reindex(ctx, id, revision)
	if err == nil {
		s.engine.Wake()
	}
	return request, err
}

func (s *Service) Journal(ctx context.Context, q JournalQuery) (corpus.Page[Mutation], error) {
	if s.access.Operator == nil || !s.access.Operator.Audit {
		return corpus.Page[Mutation]{}, corpus.ErrForbidden
	}
	return s.store.Journal(ctx, q)
}

func (s *Service) ReadReferences(ctx context.Context, runID string, limit int, after string) (corpus.Page[ReadReference], error) {
	if s.access.Operator == nil || !s.access.Operator.Read {
		return corpus.Page[ReadReference]{}, corpus.ErrForbidden
	}
	return s.store.ReadReferences(ctx, runID, limit, after)
}

// Revision reads a current or retained body after checking read access.
func (s *Service) Revision(ctx context.Context, id string, revision int64) (Revision, error) {
	if _, err := s.Get(ctx, id); err != nil {
		return Revision{}, err
	}
	return s.store.Revision(ctx, id, revision)
}

func (s *Service) IndexOverview(ctx context.Context, request string) (corpus.IndexOverview, error) {
	if s.access.Operator == nil || !s.access.Operator.List {
		return corpus.IndexOverview{}, corpus.ErrForbidden
	}
	if len(request) > 64 {
		return corpus.IndexOverview{}, corpus.ErrNotFound
	}
	overview, err := s.store.IndexOverview(ctx, request)
	if err != nil {
		return overview, err
	}
	if s.engine != nil {
		overview.Engine = s.engine.Status()
		usage := s.engine.DiskUsage(ctx)
		overview.Disk = &usage
	} else {
		overview.Engine.Error = "native text index is not included in this build"
	}
	return overview, nil
}

func (s *Service) Activity(ctx context.Context, q ActivityQuery) (corpus.Page[Activity], error) {
	if s.access.Operator == nil || !s.access.Operator.Read {
		return corpus.Page[Activity]{}, corpus.ErrForbidden
	}
	return s.store.Activity(ctx, q)
}

func (s *Service) RecordAccess(ctx context.Context, operation string, items []Memory) error {
	if s.access.Job == "" {
		return nil
	}
	return s.store.RecordAccess(ctx, s.access.RunID, s.access.Job, operation, items)
}

func (s *Service) ActivityVersion(ctx context.Context, runID, id string, revision int64) (Content, error) {
	if s.access.Operator == nil || !s.access.Operator.Read {
		return Content{}, corpus.ErrForbidden
	}
	return s.store.ActivityVersion(ctx, runID, id, revision)
}

// Version returns metadata and content captured at the requested revision.
func (s *Service) Version(ctx context.Context, id string, revision int64) (Content, error) {
	if _, err := s.Get(ctx, id); err != nil {
		return Content{}, err
	}
	return s.store.Version(ctx, id, revision)
}

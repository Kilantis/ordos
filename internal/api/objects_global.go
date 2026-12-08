package api

import (
	"context"
	"io"
	"net/http"

	"code.kilantis.com/ordos/internal/access"
	"code.kilantis.com/ordos/internal/objects"
	"github.com/danielgtaylor/huma/v2"
)

// GlobalObjectCatalog reads objects across namespaces using their stable IDs.
// The route permission grants this access without additional scope checks.
type GlobalObjectCatalog interface {
	GetByID(context.Context, string) (objects.Object, error)
	Revision(context.Context, string, int64) (objects.Object, error)
	OpenRevision(context.Context, string, int64, string, objects.Range) (io.ReadCloser, objects.Object, error)
	SearchAcrossScopes(context.Context, objects.SearchQuery) (objects.SearchPage, error)
}

type objectSearchBody struct {
	Scope       objects.Scope `json:"scope,omitempty" enum:"project,element,run,workflow,input,output,assets"`
	ElementType string        `json:"elementType,omitempty"`
	ElementID   string        `json:"elementId,omitempty"`
	WorkflowID  string        `json:"workflowId,omitempty" doc:"Search one workflow's storage. Requires scope workflow or no scope, without runId or element filters."`
	RunID       string        `json:"runId,omitempty" doc:"Filter run and input namespaces. With scope assets, search the legacy asset snapshot of an older run instead of the shared collection. Output filtering by run is not supported."`
	Text        string        `json:"q,omitempty" maxLength:"512"`
	Prefix      string        `json:"prefix,omitempty" maxLength:"2048"`
	Cursor      string        `json:"cursor,omitempty"`
	Limit       int           `json:"limit,omitempty" default:"50" minimum:"1" maximum:"200"`
}
type objectSearchInput struct{ Body objectSearchBody }
type objectSearchOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         objects.SearchPage
}
type objectIDInput struct {
	ID string `path:"id"`
}
type objectRevisionInput struct {
	ID       string `path:"id"`
	Revision int64  `path:"revision" minimum:"1"`
}
type objectIDContentInput struct {
	ID      string `path:"id"`
	IfMatch string `header:"If-Match"`
	Offset  int64  `query:"offset" minimum:"0"`
	Length  int64  `query:"length" default:"-1" minimum:"-1"`
}
type objectRevisionContentInput struct {
	ID       string `path:"id"`
	IfMatch  string `header:"If-Match"`
	Offset   int64  `query:"offset" minimum:"0"`
	Length   int64  `query:"length" default:"-1" minimum:"-1"`
	Revision int64  `path:"revision" minimum:"1"`
}

func (s *Server) mountGlobalObjects(group huma.API) {
	mount(group, access.ObjectsSearch, huma.Operation{
		OperationID: "search-objects", Method: http.MethodPost, Path: "/objects:search",
		Summary: "Search objects across scopes", Errors: objectOpErrors(),
	}, func(ctx context.Context, in *objectSearchInput) (*objectSearchOutput, error) {
		q := in.Body
		if q.RunID != "" && q.Scope == objects.Output {
			return nil, Refuse(InvalidArgument, "runId cannot filter output objects")
		}
		page, err := s.opts.Objects.SearchAcrossScopes(ctx, objects.SearchQuery{Scope: q.Scope, ElementType: q.ElementType, ElementID: q.ElementID, RunID: q.RunID, WorkflowID: q.WorkflowID, Text: q.Text, Prefix: q.Prefix, Cursor: q.Cursor, Limit: q.Limit})
		if err != nil {
			return nil, s.objectError(ctx, err)
		}
		return &objectSearchOutput{CacheControl: "no-store", Body: page}, nil
	})
	mount(group, access.ObjectsMetadataGet, huma.Operation{
		OperationID: "read-object-metadata", Method: http.MethodGet, Path: "/objects/{id}/metadata", Summary: "Read current object metadata by ID", Errors: objectOpErrors(),
	}, func(ctx context.Context, in *objectIDInput) (*objectOutput, error) {
		obj, err := s.opts.Objects.GetByID(ctx, in.ID)
		if err != nil {
			return nil, s.objectError(ctx, err)
		}
		return objectResponse(obj), nil
	})
	mount(group, access.ObjectsGet, huma.Operation{
		OperationID: "read-object", Method: http.MethodGet, Path: "/objects/{id}", Summary: "Read current object content by ID", Errors: objectOpErrors(), Responses: binaryContentResponses(),
	}, func(ctx context.Context, in *objectIDContentInput) (*huma.StreamResponse, error) {
		obj, err := s.opts.Objects.GetByID(ctx, in.ID)
		if err != nil {
			return nil, s.objectError(ctx, err)
		}
		return s.readObjectRevision(ctx, in.ID, obj.Revision, in.IfMatch, in.Offset, in.Length)
	})
	mount(group, access.ObjectsRevisionsMetadataGet, huma.Operation{
		OperationID: "read-object-revision-metadata", Method: http.MethodGet, Path: "/objects/{id}/revisions/{revision}/metadata", Summary: "Read an object revision's metadata", Errors: objectOpErrors(),
	}, func(ctx context.Context, in *objectRevisionInput) (*objectOutput, error) {
		obj, err := s.opts.Objects.Revision(ctx, in.ID, in.Revision)
		if err != nil {
			return nil, s.objectError(ctx, err)
		}
		return objectResponse(obj), nil
	})
	mount(group, access.ObjectsRevisionsGet, huma.Operation{
		OperationID: "read-object-revision", Method: http.MethodGet, Path: "/objects/{id}/revisions/{revision}", Summary: "Read an object revision's content", Errors: objectOpErrors(), Responses: binaryContentResponses(),
	}, func(ctx context.Context, in *objectRevisionContentInput) (*huma.StreamResponse, error) {
		return s.readObjectRevision(ctx, in.ID, in.Revision, in.IfMatch, in.Offset, in.Length)
	})
}
func (s *Server) readObjectRevision(ctx context.Context, id string, revision int64, ifMatch string, offset, length int64) (*huma.StreamResponse, error) {
	match, err := objectMatch(ifMatch)
	if err != nil {
		return nil, err
	}
	body, obj, err := s.opts.Objects.OpenRevision(ctx, id, revision, match, objects.Range{Offset: offset, Length: length})
	if err != nil {
		return nil, s.objectError(ctx, err)
	}
	return s.streamObject(body, obj, offset, length), nil
}

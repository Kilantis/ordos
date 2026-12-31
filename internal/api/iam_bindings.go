package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"code.kilantis.com/ordos/internal/access"
	"github.com/danielgtaylor/huma/v2"
)

// IAMBindings reads and edits assignments for accounts, federated identities,
// workflows and jobs. The set is addressed as a whole, by principal or by
// role; both views answer the same stored assignments.
type IAMBindings interface {
	ReadBindingSet(context.Context, access.BindingScope, string, int) (access.BindingPage, error)
	EditBindingSet(context.Context, access.BindingScope, access.BindingEdit, access.Caller) error
}

type bindingItem struct {
	Principal string              `json:"principal" minLength:"1" maxLength:"2048"`
	Roles     []access.Assignment `json:"roles"`
}
type bindingListInput struct {
	Principal string      `query:"principal"`
	Role      access.Role `query:"role"`
	After     string      `query:"after"`
	Limit     int         `query:"limit" default:"50" minimum:"1" maximum:"200"`
}
type bindingConditionInput struct {
	IfMatch      string `header:"If-Match"`
	IfNoneMatch  string `header:"If-None-Match"`
	AllowMissing bool   `query:"allowMissing"`
}
type replaceBindingsInput struct {
	IfMatch      string `header:"If-Match"`
	IfNoneMatch  string `header:"If-None-Match"`
	AllowMissing bool   `query:"allowMissing"`
	Body         struct {
		Bindings []bindingItem `json:"bindings"`
	}
}
type bindingView struct {
	Principal string              `json:"principal"`
	Roles     []access.Assignment `json:"roles"`
	Kind      string              `json:"kind"`
	ETag      string              `json:"etag"`
}
type bindingListOutput struct {
	ETag         string `header:"ETag"`
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Items []bindingView `json:"items"`
		Next  string        `json:"next,omitempty"`
	}
}
type principalBindingInput struct {
	Principal string `path:"principal"`
}
type deletePrincipalBindingInput struct {
	Principal string `path:"principal"`
	IfMatch   string `header:"If-Match"`
}
type principalBindingOutput struct {
	ETag         string `header:"ETag"`
	CacheControl string `header:"Cache-Control"`
	Body         bindingView
}
type putPrincipalBindingInput struct {
	Principal    string `path:"principal"`
	IfMatch      string `header:"If-Match"`
	IfNoneMatch  string `header:"If-None-Match"`
	AllowMissing bool   `query:"allowMissing"`
	Body         struct {
		Roles []access.Assignment `json:"roles"`
	}
}
type patchPrincipalBindingInput struct {
	Principal string `path:"principal"`
	Body      struct {
		Add    []access.Assignment `json:"add,omitempty"`
		Remove []access.Assignment `json:"remove,omitempty" doc:"Assignments to withdraw, each with its condition."`
	}
}

// roleHolder is one principal of a role. A principal has several when it holds
// the role under several conditions.
type roleHolder struct {
	Principal string           `json:"principal" minLength:"1" maxLength:"2048"`
	Condition access.Condition `json:"condition,omitzero" doc:"What the role is limited to. Omission sets no limit."`
}
type roleBindingInput struct {
	Role access.Role `path:"role"`
}
type deleteRoleBindingInput struct {
	Role    access.Role `path:"role"`
	IfMatch string      `header:"If-Match"`
}
type roleBindingListInput struct {
	Role  access.Role `path:"role"`
	After string      `query:"after"`
	Limit int         `query:"limit" default:"50" minimum:"1" maximum:"200"`
}
type roleBindingOutput struct {
	ETag         string `header:"ETag"`
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Principals []roleHolder `json:"principals"`
		Next       string       `json:"next,omitempty"`
	}
}
type putRoleBindingInput struct {
	Role         access.Role `path:"role"`
	IfMatch      string      `header:"If-Match"`
	IfNoneMatch  string      `header:"If-None-Match"`
	AllowMissing bool        `query:"allowMissing"`
	Body         struct {
		Principals []roleHolder `json:"principals"`
	}
}
type patchRoleBindingInput struct {
	Role access.Role `path:"role"`
	Body struct {
		Add    []roleHolder `json:"add,omitempty"`
		Remove []roleHolder `json:"remove,omitempty"`
	}
}

func (s *Server) mountIAMBindings() {
	group := huma.NewGroup(s.api, userRoutes)
	group.UseMiddleware(operatorGuard(s.opts))
	group.UseSimpleModifier(s.operatorSecurity)
	mount(group, access.IAMBindingsList, huma.Operation{OperationID: "list-iam-bindings", Method: http.MethodGet, Path: "/iam/bindings", Errors: refusals}, func(ctx context.Context, in *bindingListInput) (*bindingListOutput, error) {
		page, err := s.opts.IAMBindings.ReadBindingSet(ctx, access.BindingScope{Prefix: in.Principal, Role: in.Role}, in.After, in.Limit)
		if err != nil {
			return nil, s.bindingsError(ctx, err)
		}
		out := &bindingListOutput{ETag: strconv.Quote(page.ETag), CacheControl: "no-store"}
		out.Body.Items = []bindingView{}
		out.Body.Next = page.Next
		for _, item := range page.Items {
			out.Body.Items = append(out.Body.Items, bindingView{Principal: item.Principal, Roles: item.Roles, Kind: item.Kind, ETag: strconv.Quote(item.ETag)})
		}
		return out, nil
	})
	mount(group, access.IAMBindingsUpdate, huma.Operation{OperationID: "replace-all-iam-bindings", Method: http.MethodPut, Path: "/iam/bindings", DefaultStatus: http.StatusNoContent, MaxBodyBytes: 1 << 20, Errors: versionedRefusals}, func(ctx context.Context, in *replaceBindingsInput) (*struct{}, error) {
		condition, err := bindingCondition(bindingConditionInput{IfMatch: in.IfMatch, IfNoneMatch: in.IfNoneMatch, AllowMissing: in.AllowMissing}, false)
		if err != nil {
			return nil, err
		}
		items := []access.Binding{}
		seen := map[string]bool{}
		for _, item := range in.Body.Bindings {
			if seen[item.Principal] {
				return nil, Refuse(InvalidArgument, "duplicate principal")
			}
			seen[item.Principal] = true
			items = append(items, access.Binding{Principal: item.Principal, Roles: item.Roles})
		}
		return nil, s.editBindings(ctx, access.BindingScope{}, access.BindingEdit{Replace: &items, Condition: condition})
	})
	mount(group, access.IAMBindingsGet, huma.Operation{OperationID: "get-principal-bindings", Method: http.MethodGet, Path: "/iam/bindings/principals/{principal}", Errors: refusals}, func(ctx context.Context, in *principalBindingInput) (*principalBindingOutput, error) {
		page, err := s.opts.IAMBindings.ReadBindingSet(ctx, access.BindingScope{Principal: in.Principal}, "", 1)
		if err != nil {
			return nil, s.bindingsError(ctx, err)
		}
		return &principalBindingOutput{ETag: strconv.Quote(page.ETag), CacheControl: "no-store", Body: bindingView{Principal: in.Principal, Roles: page.Items[0].Roles, Kind: page.Items[0].Kind, ETag: strconv.Quote(page.ETag)}}, nil
	})
	mount(group, access.IAMBindingsUpdate, huma.Operation{OperationID: "replace-principal-bindings", Method: http.MethodPut, Path: "/iam/bindings/principals/{principal}", DefaultStatus: http.StatusNoContent, Errors: versionedRefusals}, func(ctx context.Context, in *putPrincipalBindingInput) (*struct{}, error) {
		condition, err := bindingCondition(bindingConditionInput{IfMatch: in.IfMatch, IfNoneMatch: in.IfNoneMatch, AllowMissing: in.AllowMissing}, true)
		if err != nil {
			return nil, err
		}
		items := []access.Binding{{Principal: in.Principal, Roles: in.Body.Roles}}
		return nil, s.editBindings(ctx, access.BindingScope{Principal: in.Principal}, access.BindingEdit{Replace: &items, Condition: condition})
	})
	mount(group, access.IAMBindingsUpdate, huma.Operation{OperationID: "patch-principal-bindings", Method: http.MethodPatch, Path: "/iam/bindings/principals/{principal}", DefaultStatus: http.StatusNoContent, Errors: refusals}, func(ctx context.Context, in *patchPrincipalBindingInput) (*struct{}, error) {
		return nil, s.editBindings(ctx, access.BindingScope{Principal: in.Principal}, access.BindingEdit{
			Add: []access.Binding{{Principal: in.Principal, Roles: in.Body.Add}}, Remove: []access.Binding{{Principal: in.Principal, Roles: in.Body.Remove}},
			Condition: access.BindingCondition{AllowMissing: len(in.Body.Add) > 0},
		})
	})
	mount(group, access.IAMBindingsUpdate, huma.Operation{OperationID: "delete-principal-bindings", Method: http.MethodDelete, Path: "/iam/bindings/principals/{principal}", DefaultStatus: http.StatusNoContent, Errors: conditionalRefusals}, func(ctx context.Context, in *deletePrincipalBindingInput) (*struct{}, error) {
		return nil, s.clearBindings(ctx, access.BindingScope{Principal: in.Principal}, in.IfMatch)
	})
	mount(group, access.IAMBindingsGet, huma.Operation{OperationID: "get-role-bindings", Method: http.MethodGet, Path: "/iam/bindings/roles/{role}", Errors: refusals}, func(ctx context.Context, in *roleBindingListInput) (*roleBindingOutput, error) {
		page, err := s.opts.IAMBindings.ReadBindingSet(ctx, access.BindingScope{Role: in.Role}, in.After, in.Limit)
		if err != nil {
			return nil, s.bindingsError(ctx, err)
		}
		out := &roleBindingOutput{ETag: strconv.Quote(page.ETag), CacheControl: "no-store"}
		out.Body.Principals = []roleHolder{}
		out.Body.Next = page.Next
		for _, item := range page.Items {
			for _, assignment := range item.Roles {
				if assignment.Role == in.Role {
					out.Body.Principals = append(out.Body.Principals, roleHolder{Principal: item.Principal, Condition: assignment.Condition})
				}
			}
		}
		return out, nil
	})
	mount(group, access.IAMBindingsUpdate, huma.Operation{OperationID: "replace-role-bindings", Method: http.MethodPut, Path: "/iam/bindings/roles/{role}", DefaultStatus: http.StatusNoContent, Errors: versionedRefusals}, func(ctx context.Context, in *putRoleBindingInput) (*struct{}, error) {
		condition, err := bindingCondition(bindingConditionInput{IfMatch: in.IfMatch, IfNoneMatch: in.IfNoneMatch, AllowMissing: in.AllowMissing}, false)
		if err != nil {
			return nil, err
		}
		items := roleAssignments(in.Role, in.Body.Principals)
		return nil, s.editBindings(ctx, access.BindingScope{Role: in.Role}, access.BindingEdit{Replace: &items, Condition: condition})
	})
	mount(group, access.IAMBindingsUpdate, huma.Operation{OperationID: "patch-role-bindings", Method: http.MethodPatch, Path: "/iam/bindings/roles/{role}", DefaultStatus: http.StatusNoContent, Errors: refusals}, func(ctx context.Context, in *patchRoleBindingInput) (*struct{}, error) {
		return nil, s.editBindings(ctx, access.BindingScope{Role: in.Role}, access.BindingEdit{Add: roleAssignments(in.Role, in.Body.Add), Remove: roleAssignments(in.Role, in.Body.Remove)})
	})
	mount(group, access.IAMBindingsUpdate, huma.Operation{OperationID: "delete-role-bindings", Method: http.MethodDelete, Path: "/iam/bindings/roles/{role}", DefaultStatus: http.StatusNoContent, Errors: conditionalRefusals}, func(ctx context.Context, in *deleteRoleBindingInput) (*struct{}, error) {
		return nil, s.clearBindings(ctx, access.BindingScope{Role: in.Role}, in.IfMatch)
	})
}

func (s *Server) clearBindings(ctx context.Context, scope access.BindingScope, ifMatch string) error {
	tag, err := strongETag(ifMatch)
	if err != nil {
		return err
	}
	items := []access.Binding{}
	return s.editBindings(ctx, scope, access.BindingEdit{Replace: &items, Condition: access.BindingCondition{ETag: tag}})
}

func roleAssignments(role access.Role, holders []roleHolder) []access.Binding {
	items := []access.Binding{}
	for _, holder := range holders {
		items = append(items, access.Binding{Principal: holder.Principal, Roles: []access.Assignment{{Role: role, Condition: holder.Condition}}})
	}
	return items
}

func bindingCondition(in bindingConditionInput, canCreate bool) (access.BindingCondition, error) {
	if in.IfNoneMatch != "" {
		if in.IfNoneMatch != "*" || in.IfMatch != "" || !canCreate || !in.AllowMissing {
			return access.BindingCondition{}, Refuse(InvalidArgument, "creation requires allowMissing=true and If-None-Match: *")
		}
		return access.BindingCondition{CreateOnly: true, AllowMissing: true}, nil
	}
	if in.IfMatch == "" {
		return access.BindingCondition{}, Refuse(PreconditionRequired, "replacement requires If-Match")
	}
	tag, err := strongETag(in.IfMatch)
	if err != nil {
		return access.BindingCondition{}, err
	}
	if tag == "" {
		return access.BindingCondition{}, Refuse(InvalidArgument, "If-Match requires a specific version")
	}
	return access.BindingCondition{ETag: tag, AllowMissing: in.AllowMissing && canCreate}, nil
}

func (s *Server) editBindings(ctx context.Context, scope access.BindingScope, edit access.BindingEdit) error {
	caller, _ := CallerOf(ctx)
	return s.bindingsError(ctx, s.opts.IAMBindings.EditBindingSet(ctx, scope, edit, caller))
}

func (s *Server) bindingsError(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, access.ErrBindingConflict):
		return refusePrecondition(RevisionConflict, err.Error())
	case errors.Is(err, access.ErrNoBinding), errors.Is(err, access.ErrNoIdentity), errors.Is(err, access.ErrNoFederation):
		return Refuse(NotFound, err.Error())
	case errors.Is(err, access.ErrIdentityExists):
		return Refuse(Conflict, err.Error())
	case errors.Is(err, access.ErrNoRole), errors.Is(err, access.ErrUnknownAttribute), errors.Is(err, access.ErrInvalidPrincipal), errors.Is(err, access.ErrInvalidIdentity), errors.Is(err, access.ErrInvalidRole), errors.Is(err, access.ErrInvalidCondition):
		return Refuse(InvalidArgument, err.Error())
	case errors.Is(err, access.ErrLastAdministrator):
		return Refuse(Conflict, err.Error())
	default:
		return translateError(ctx, s.opts.Log, "manage IAM bindings", err)
	}
}

package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"code.kilantis.com/ordos/internal/access"
	"github.com/danielgtaylor/huma/v2"
)

// Roles resolves permissions and manages custom roles.
type Roles interface {
	ListRoles(ctx context.Context) ([]access.RoleDescriptor, error)
	GetRole(ctx context.Context, name string) (access.RoleDescriptor, error)
	PutRole(ctx context.Context, role access.CustomRole, allowMissing bool) error
	DeleteRole(ctx context.Context, name, expected string) error
	ResolveGrants(ctx context.Context, assignments []access.Assignment) ([]access.Grant, error)
}

type roleNameInput struct {
	Name string `path:"name"`
}
type deleteRoleInput struct {
	Name    string `path:"name"`
	IfMatch string `header:"If-Match"`
}
type putRoleInput struct {
	IfMatch      string `header:"If-Match"`
	IfNoneMatch  string `header:"If-None-Match"`
	Name         string `path:"name"`
	AllowMissing bool   `query:"allowMissing"`
	Body         struct {
		Permissions []access.Permission `json:"permissions"`
	}
}

// RoleSummary names a role without its permissions.
type RoleSummary struct {
	ETag       string                  `json:"etag,omitempty"`
	Name       string                  `json:"name"`
	Builtin    bool                    `json:"builtin"`
	Conditions []access.ConditionField `json:"conditions" doc:"What an assignment of the role can be limited to."`
}

type roleListOutput struct{ Body []RoleSummary }
type roleOutput struct {
	ETag string `header:"ETag"`
	Body struct {
		access.RoleDescriptor
		Version string `json:"etag"`
	}
}
type permissionListOutput struct{ Body []access.PermissionDescriptor }

func (s *Server) mountRoles(group huma.API) {
	mount(group, access.IAMRolesList, huma.Operation{
		OperationID: "list-roles", Summary: "List role names",
		Description: "Names the builtin and custom roles, with what can limit their assignments; read one role for its permissions.",
		Method:      http.MethodGet, Path: "/iam/roles", Errors: refusals,
	}, func(ctx context.Context, _ *struct{}) (*roleListOutput, error) {
		items, err := s.opts.Roles.ListRoles(ctx)
		if err != nil {
			return nil, s.rolesError(ctx, err)
		}
		summaries := make([]RoleSummary, 0, len(items))
		for _, item := range items {
			summaries = append(summaries, RoleSummary{ETag: strconv.Quote(item.ETag()), Name: item.Name, Builtin: item.Builtin, Conditions: access.LimitedBy(item.Permissions)})
		}
		return &roleListOutput{Body: summaries}, nil
	})
	mount(group, access.IAMRolesGet, huma.Operation{OperationID: "read-role", Summary: "Read one role with its permissions", Method: http.MethodGet, Path: "/iam/roles/{name}", Errors: refusals}, func(ctx context.Context, in *roleNameInput) (*roleOutput, error) {
		item, err := s.opts.Roles.GetRole(ctx, in.Name)
		out := &roleOutput{ETag: strconv.Quote(item.ETag())}
		out.Body.RoleDescriptor = item
		out.Body.Version = out.ETag
		return out, s.rolesError(ctx, err)
	})
	mount(group, access.IAMRolesUpdate, huma.Operation{
		OperationID: "put-role", Summary: "Create or replace a custom role",
		Description: "Fails with 404 unless the role already exists, or allowMissing=true is given to create it. " + conditionalWrite,
		Method:      http.MethodPut, Path: "/iam/roles/{name}", DefaultStatus: http.StatusNoContent, MaxBodyBytes: 4096, Errors: conditionalRefusals,
	}, func(ctx context.Context, in *putRoleInput) (*struct{}, error) {
		caller, _ := CallerOf(ctx)
		if err := access.CheckCeiling(caller, in.Body.Permissions, access.Condition{}); err != nil {
			return nil, s.rolesError(ctx, err)
		}
		role := access.CustomRole{Name: in.Name, Permissions: in.Body.Permissions}
		var err error
		role.CreateOnly, role.IfMatch, err = optionalPrecondition(in.IfMatch, in.IfNoneMatch, in.AllowMissing)
		if err != nil {
			return nil, err
		}
		return nil, s.rolesError(ctx, s.opts.Roles.PutRole(ctx, role, in.AllowMissing))
	})
	mount(group, access.IAMRolesDelete, huma.Operation{OperationID: "delete-role", Method: http.MethodDelete, Path: "/iam/roles/{name}", DefaultStatus: http.StatusNoContent, Errors: conditionalRefusals}, func(ctx context.Context, in *deleteRoleInput) (*struct{}, error) {
		tag, err := strongETag(in.IfMatch)
		if err != nil {
			return nil, err
		}
		return nil, s.rolesError(ctx, s.opts.Roles.DeleteRole(ctx, in.Name, tag))
	})
	mountAuthenticated(group, huma.Operation{OperationID: "list-permissions", Method: http.MethodGet, Path: "/iam/permissions", Errors: refusals}, func(ctx context.Context, _ *struct{}) (*permissionListOutput, error) {
		return &permissionListOutput{Body: permissionCatalog()}, nil
	})
}

func (s *Server) rolesError(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, access.ErrRoleConflict):
		return refusePrecondition(RevisionConflict, err.Error())
	case errors.Is(err, access.ErrRoleExists):
		return refusePrecondition(AlreadyExists, err.Error())
	case errors.Is(err, access.ErrNoRole):
		return Refuse(NotFound, err.Error())
	case errors.Is(err, access.ErrBuiltinRole):
		return Refuse(Forbidden, err.Error())
	case errors.Is(err, access.ErrLastAdministrator), errors.Is(err, access.ErrRoleInUse):
		return Refuse(Conflict, err.Error())
	case errors.Is(err, access.ErrInvalidRole):
		return Refuse(InvalidArgument, err.Error())
	default:
		return translateError(ctx, s.opts.Log, "manage roles", err)
	}
}

func permissionCatalog() []access.PermissionDescriptor {
	descriptions := map[access.Permission]string{
		access.MemoriesList:           "List global memories.",
		access.MemoriesGet:            "Read and search global memories, with their revisions.",
		access.MemoriesUpdate:         "Create, replace, exclude or include global memories.",
		access.MemoriesDelete:         "Delete global memories.",
		access.KnowledgeList:          "List knowledge entries.",
		access.KnowledgeGet:           "Read and search knowledge entries, with their revisions.",
		access.KnowledgeUpdate:        "Create, replace, exclude or include knowledge entries.",
		access.KnowledgeDelete:        "Delete knowledge entries.",
		access.FilesList:              "List global files.",
		access.FilesGet:               "Read global files and their labels.",
		access.FilesUpdate:            "Create, replace or label global files. Renaming one also needs files.delete.",
		access.FilesDelete:            "Delete global files.",
		access.ContextsList:           "List the elements that changed memory or files for themselves, and what they changed.",
		access.ContextsGet:            "Read and search what elements changed in memory, and read what they changed in files.",
		access.ContextsUpdate:         "Create, replace, exclude or include an element's memories, and create, replace or label its files.",
		access.ContextsDelete:         "Drop what an element changed in memory or files.",
		access.IndexGet:               "Read the state of the search index.",
		access.IndexRebuild:           "Compute the search index again, for one entry or for all of them.",
		access.ConversationsList:      "List the conversations of agents.",
		access.ConversationsGet:       "Read a conversation with its messages.",
		access.ConversationsCreate:    "Upload a conversation.",
		access.RunsGet:                "Read a run with its events, workflow, inputs, outputs and job executions.",
		access.RunsStop:               "Stop a run or its current step.",
		access.RunsPause:              "Pause a run.",
		access.RunsResume:             "Resume a paused run.",
		access.TrialsList:             "List trials.",
		access.TrialsGet:              "Read a trial with its inputs, outputs, job executions, their output and its activity.",
		access.TrialsCreate:           "Try a workflow of a draft. Assigning temporary roles also needs iam.bindings.update.",
		access.TrialsActivityDelete:   "Forget the recorded activity of a trial.",
		access.TrialsStop:             "Stop, pause or resume a trial.",
		access.RunsActivityGet:        "List the calls a run's jobs made and read the versions they recorded.",
		access.RunsActivityDelete:     "Delete a run's recorded activity.",
		access.WorkflowsPause:         "Pause a workflow.",
		access.WorkflowsResume:        "Resume a paused workflow.",
		access.AuditList:              "List the requests recorded in the audit, whoever made them.",
		access.ProjectGet:             "Read the project status and the latest installation check.",
		access.ProjectStandby:         "Stop accepting new work.",
		access.ProjectResume:          "Resume accepting work.",
		access.ProjectSelftest:        "Run installation checks.",
		access.RunsCreate:             "Start a workflow run for an element.",
		access.RunsJobsLogsGet:        "Read a job execution's output, live or archived.",
		access.TriggersCallsList:      "List received trigger calls.",
		access.TriggersCallsGet:       "Read a received trigger call's full details, including its body and headers.",
		access.ElementsGet:            "Read an element with its statuses.",
		access.ElementsClose:          "Close an element.",
		access.ElementsOpen:           "Reopen a closed element.",
		access.DefinitionsGet:         "Read the published workflows and triggers.",
		access.DefinitionsVersionsGet: "Read a definitions version with its assets and export.",
		access.DefinitionsDraftsGet:   "Read a draft with its assets, its export and the tabs working on it.",
		access.DefinitionsDraftsUpdate: "Change a draft: save, import, restore, rebase, validate, write its assets " +
			"and signal work on it.",

		access.IAMUsersGet:            "Read a user.",
		access.IAMUsersList:           "List users.",
		access.IAMUsersCreate:         "Create a user.",
		access.IAMUsersUpdate:         "Update a user's name or whether it is enabled.",
		access.IAMUsersDelete:         "Delete a user.",
		access.IAMUsersResetPassword:  "Set a user's password without knowing the current one.",
		access.IAMUsersSessionsList:   "List a user's sessions.",
		access.IAMUsersSessionsRevoke: "Revoke a user's session.",

		access.IAMServiceAccountsGet:            "Read a service account with its public keys.",
		access.IAMServiceAccountsList:           "List service accounts.",
		access.IAMServiceAccountsCreate:         "Create a service account.",
		access.IAMServiceAccountsUpdate:         "Update a service account's name or whether it is enabled.",
		access.IAMServiceAccountsDelete:         "Delete a service account.",
		access.IAMServiceAccountsSessionsList:   "List a service account's sessions.",
		access.IAMServiceAccountsSessionsRevoke: "Revoke a service account's session.",
		access.IAMServiceAccountsKeysCreate:     "Register or generate a service account key.",
		access.IAMServiceAccountsKeysDelete:     "Delete a service account key.",

		access.IAMBindingsList:   "List role assignments.",
		access.IAMBindingsGet:    "Read the roles of a principal or the principals of a role.",
		access.IAMBindingsUpdate: "Grant, revoke or replace role assignments.",

		access.IAMRolesList:   "List role names.",
		access.IAMRolesGet:    "Read a role with its permissions.",
		access.IAMRolesUpdate: "Create or replace a custom role.",
		access.IAMRolesDelete: "Delete a custom role.",

		access.FederationsGet:    "Read configured incoming federations.",
		access.FederationsCreate: "Create an incoming federation.",
		access.FederationsUpdate: "Update an incoming federation.",
		access.FederationsDelete: "Delete an incoming federation.",

		access.SigningKeysRotate:  "Rotate the active signing key.",
		access.SigningKeysDelete:  "Delete a signing key.",
		access.WorkloadKeysRotate: "Rotate the active workload identity signing key.",
		access.WorkloadKeysDelete: "Delete a workload identity signing key.",
	}
	out := make([]access.PermissionDescriptor, 0, len(access.Permissions()))
	for _, permission := range access.Permissions() {
		resource, verb := splitPermission(permission)
		description := descriptions[permission]
		if description == "" {
			description = humanizeVerb(verb) + " " + strings.NewReplacer("-", " ", ".", " ").Replace(resource) + "."
		}
		out = append(out, access.PermissionDescriptor{Name: permission, Resource: resource, Verb: verb, Description: description, Conditions: permission.ConditionFields()})
	}
	return out
}

// splitPermission separates a dotted permission into the resource it acts on
// and its action: the action is the final segment, so sub-resource levels
// ("iam.serviceAccounts.keys" of "iam.serviceAccounts.keys.create") stay with
// the resource.
func splitPermission(permission access.Permission) (resource, verb string) {
	separator := strings.LastIndexByte(string(permission), '.')
	if separator < 0 {
		return string(permission), ""
	}
	return string(permission)[:separator], string(permission)[separator+1:]
}

func humanizeVerb(verb string) string {
	switch verb {
	case "list":
		return "List"
	case "get":
		return "Read"
	case "create", "update":
		return "Manage"
	case "delete":
		return "Delete"
	case "use":
		return "Use"
	}
	if verb == "" {
		return "Access"
	}
	return strings.ToUpper(verb[:1]) + verb[1:]
}

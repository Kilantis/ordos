package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"code.kilantis.com/ordos/internal/access"
	"github.com/danielgtaylor/huma/v2"
)

// Roles resolves permissions and manages custom roles.
type Roles interface {
	ListRoles(ctx context.Context) ([]access.RoleDescriptor, error)
	GetRole(ctx context.Context, name string) (access.RoleDescriptor, error)
	PutRole(ctx context.Context, role access.CustomRole, allowMissing bool) error
	DeleteRole(ctx context.Context, name string) error
	ResolvePermissions(ctx context.Context, roles []access.Role) ([]access.Permission, error)
}

type roleNameInput struct {
	Name string `path:"name"`
}
type putRoleInput struct {
	Name         string `path:"name"`
	AllowMissing bool   `query:"allowMissing"`
	Body         struct {
		Permissions []access.Permission `json:"permissions"`
	}
}
type roleListOutput struct{ Body []access.RoleDescriptor }
type roleOutput struct{ Body access.RoleDescriptor }
type permissionListOutput struct{ Body []access.PermissionDescriptor }

func (s *Server) mountRoles(group huma.API) {
	mount(group, access.IAMRolesList, huma.Operation{OperationID: "list-roles", Method: http.MethodGet, Path: "/iam/roles", Errors: refusals}, func(ctx context.Context, _ *struct{}) (*roleListOutput, error) {
		items, err := s.opts.Roles.ListRoles(ctx)
		return &roleListOutput{Body: items}, s.rolesError(ctx, err)
	})
	mount(group, access.IAMRolesList, huma.Operation{OperationID: "read-role", Method: http.MethodGet, Path: "/iam/roles/{name}", Errors: refusals}, func(ctx context.Context, in *roleNameInput) (*roleOutput, error) {
		item, err := s.opts.Roles.GetRole(ctx, in.Name)
		return &roleOutput{Body: item}, s.rolesError(ctx, err)
	})
	mount(group, access.IAMRolesUpdate, huma.Operation{
		OperationID: "put-role", Summary: "Create or replace a custom role",
		Description: "Fails with 404 unless the role already exists, or allowMissing=true is given to create it.",
		Method:      http.MethodPut, Path: "/iam/roles/{name}", DefaultStatus: http.StatusNoContent, MaxBodyBytes: 4096, Errors: refusals,
	}, func(ctx context.Context, in *putRoleInput) (*struct{}, error) {
		caller, _ := CallerOf(ctx)
		if err := access.CheckCeiling(caller, in.Body.Permissions); err != nil {
			return nil, s.rolesError(ctx, err)
		}
		err := s.opts.Roles.PutRole(ctx, access.CustomRole{Name: in.Name, Permissions: in.Body.Permissions}, in.AllowMissing)
		return nil, s.rolesError(ctx, err)
	})
	mount(group, access.IAMRolesDelete, huma.Operation{OperationID: "delete-role", Method: http.MethodDelete, Path: "/iam/roles/{name}", DefaultStatus: http.StatusNoContent, Errors: refusals}, func(ctx context.Context, in *roleNameInput) (*struct{}, error) {
		return nil, s.rolesError(ctx, s.opts.Roles.DeleteRole(ctx, in.Name))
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
		access.ObjectsSearch:                  "Search objects across scopes.",
		access.ObjectsGet:                     "Read an object's current content by ID.",
		access.ObjectsMetadataGet:             "Read an object's current metadata by ID.",
		access.ObjectsRevisionsGet:            "Read a retained object revision.",
		access.ObjectsRevisionsMetadataGet:    "Read a retained object revision's metadata.",
		access.KnowledgeGet:                   "Read a knowledge entry by ID across scopes.",
		access.KnowledgeRevisionsGet:          "Read a retained knowledge entry revision across scopes.",
		access.MemoriesGet:                    "Read a memory by ID across scopes.",
		access.MemoriesRevisionsGet:           "Read a retained memory revision across scopes.",
		access.RunsActivityList:               "List a run's object, knowledge entry and memory operations.",
		access.RunsActivityObjectsGet:         "Read an object revision observed by a run.",
		access.RunsActivityObjectsMetadataGet: "Read metadata of an object revision observed by a run.",
		access.RunsActivityKnowledgeGet:       "Read a knowledge entry revision observed by a run.",
		access.RunsActivityMemoriesGet:        "Read a memory revision observed by a run.",
		access.RunsActivityDelete:             "Delete a run's recorded resource activity.",
		access.AuditsKnowledgeGet:             "Read knowledge entry change history.",
		access.AuditsMemoriesGet:              "Read memory change history.",
		access.AuditsSecretsGet:               "Read the secret access and change journal.",
		access.ProjectStandby:                 "Stop accepting new work.",
		access.ProjectResume:                  "Resume accepting work.",
		access.ProjectSelftest:                "Run installation checks.",
		access.RunsCreate:                     "Start a workflow run for an element.",
		access.RunsJobsLogsGet:                "Read a job execution's output, live or archived.",
		access.TriggersCallsList:              "List received trigger calls.",
		access.TriggersCallsGet:               "Read a received trigger call's full details, including its body and headers.",

		access.AssetsObjectsGet:    "Read an asset object's content and metadata.",
		access.AssetsObjectsUpdate: "Create or replace an asset object.",

		access.IAMUsersGet:            "Read a user.",
		access.IAMUsersList:           "List users.",
		access.IAMUsersCreate:         "Create a user.",
		access.IAMUsersUpdate:         "Update a user's name or whether it is enabled.",
		access.IAMUsersDelete:         "Delete a user.",
		access.IAMUsersResetPassword:  "Set a user's password without knowing the current one.",
		access.IAMUsersSessionsList:   "List a user's sessions.",
		access.IAMUsersSessionsRevoke: "Revoke a user's session.",

		access.IAMServiceAccountsGet:            "Read a service account.",
		access.IAMServiceAccountsList:           "List service accounts.",
		access.IAMServiceAccountsCreate:         "Create a service account.",
		access.IAMServiceAccountsUpdate:         "Update a service account's name or whether it is enabled.",
		access.IAMServiceAccountsDelete:         "Delete a service account.",
		access.IAMServiceAccountsSessionsList:   "List a service account's sessions.",
		access.IAMServiceAccountsSessionsRevoke: "Revoke a service account's session.",

		access.IAMServiceAccountsKeysList:   "List a service account's public keys.",
		access.IAMServiceAccountsKeysCreate: "Register or generate a service account key.",
		access.IAMServiceAccountsKeysDelete: "Delete a service account key.",
		access.IAMServiceAccountsKeysGet:    "Read a service account public key.",

		access.IAMBindingsList:             "List role assignments.",
		access.IAMBindingsReplaceAll:       "Replace all role assignments.",
		access.IAMBindingsPrincipalsGet:    "Read a principal's roles.",
		access.IAMBindingsPrincipalsUpdate: "Grant or revoke a principal's roles.",
		access.IAMBindingsPrincipalsDelete: "Revoke all roles from a principal.",
		access.IAMBindingsRolesGet:         "List a role's principals.",
		access.IAMBindingsRolesUpdate:      "Grant or revoke a role for principals.",
		access.IAMBindingsRolesDelete:      "Revoke a role from every principal.",

		access.IAMRolesList:   "List roles and read their permissions.",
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
		out = append(out, access.PermissionDescriptor{Name: permission, Resource: resource, Verb: verb, Description: description})
	}
	return out
}

// splitPermission separates a dotted permission into the resource it acts on
// and its action: the action is the final segment, so sub-resource levels
// ("iam.serviceAccounts.keys" of "iam.serviceAccounts.keys.list") stay with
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

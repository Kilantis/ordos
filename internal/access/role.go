package access

// Role is a named set of permissions assigned to a caller. The built-in roles
// are nested, but authorization uses their union rather than a rank, allowing
// additional roles with independent permission sets. Public health checks do
// not require a role.
type Role string

const (
	// RoleOperator grants all permissions, including stopping work and putting
	// ordos on standby.
	RoleOperator Role = "operator"

	// RoleUser permits reading, editing/publishing definitions, and starting runs.
	// Stopping existing work requires RoleOperator.
	RoleUser Role = "user"

	// RoleViewer grants read-only access to runs, logs, and received hooks.
	RoleViewer Role = "viewer"
)

// roles lists built-in roles from most to fewest permissions.
var roles = []Role{RoleOperator, RoleUser, RoleViewer}

// Roles returns a copy of the built-in roles, from most to fewest permissions.
func Roles() []Role {
	result := make([]Role, len(roles))
	copy(result, roles)
	return result
}

// String returns the role as it is written.
func (r Role) String() string { return string(r) }

// rolePermissions keeps grants in declaration order to make omissions easy to
// review. The small permission sets use slices for deterministic iteration.
var rolePermissions = map[Role][]Permission{
	RoleOperator: {
		ProjectKnowledgeList, ProjectKnowledgeGet, ProjectKnowledgeUpdate,
		ProjectKnowledgeDelete, ProjectKnowledgeExclude, ProjectKnowledgeInclude,
		ProjectKnowledgeIndexGet, ProjectKnowledgePassagesGet, ProjectKnowledgeRevisionsGet,
		ElementsKnowledgeList, ElementsKnowledgeGet, ElementsKnowledgeUpdate,
		ElementsKnowledgeDelete, ElementsKnowledgeExclude, ElementsKnowledgeInclude,
		ElementsKnowledgeIndexGet, ElementsKnowledgePassagesGet, ElementsKnowledgeRevisionsGet,
		WorkflowsKnowledgeList, WorkflowsKnowledgeGet, WorkflowsKnowledgeUpdate,
		WorkflowsKnowledgeDelete, WorkflowsKnowledgeExclude, WorkflowsKnowledgeInclude,
		WorkflowsKnowledgeIndexGet, WorkflowsKnowledgePassagesGet, WorkflowsKnowledgeRevisionsGet,
		RunsKnowledgeList, RunsKnowledgeGet, RunsKnowledgeUpdate,
		RunsKnowledgeDelete, RunsKnowledgeExclude, RunsKnowledgeInclude,
		RunsKnowledgeIndexGet, RunsKnowledgePassagesGet, RunsKnowledgeRevisionsGet,
		KnowledgeGet, KnowledgeRevisionsGet, KnowledgeLookup, KnowledgeSearch, KnowledgeReindex,
		ProjectMemoriesList, ProjectMemoriesGet, ProjectMemoriesUpdate,
		ProjectMemoriesDelete, ProjectMemoriesExclude, ProjectMemoriesInclude,
		ProjectMemoriesIndexGet, ProjectMemoriesPassagesGet, ProjectMemoriesRevisionsGet,
		ElementsMemoriesList, ElementsMemoriesGet, ElementsMemoriesUpdate,
		ElementsMemoriesDelete, ElementsMemoriesExclude, ElementsMemoriesInclude,
		ElementsMemoriesIndexGet, ElementsMemoriesPassagesGet, ElementsMemoriesRevisionsGet,
		WorkflowsMemoriesList, WorkflowsMemoriesGet, WorkflowsMemoriesUpdate,
		WorkflowsMemoriesDelete, WorkflowsMemoriesExclude, WorkflowsMemoriesInclude,
		WorkflowsMemoriesIndexGet, WorkflowsMemoriesPassagesGet, WorkflowsMemoriesRevisionsGet,
		RunsMemoriesList, RunsMemoriesGet, RunsMemoriesUpdate,
		RunsMemoriesDelete, RunsMemoriesExclude, RunsMemoriesInclude,
		RunsMemoriesIndexGet, RunsMemoriesPassagesGet, RunsMemoriesRevisionsGet,
		MemoriesGet, MemoriesRevisionsGet, MemoriesLookup, MemoriesSearch, MemoriesReindex,
		IndexesKnowledgeGet, IndexesMemoriesGet,
		AuditsKnowledgeGet, AuditsMemoriesGet, AuditsSecretsGet,
		SettingsGet, SettingsUpdate, ModelsList, ModelsGet, ModelsUpdate, ModelsDelete,
		ProjectGet,
		ProjectStandby,
		ProjectResume,
		ProjectSelftest,
		RunsList,
		StatisticsUsageGet, StatisticsRunsGet, StatisticsJobsGet, ElementsList, ElementsGet,
		ElementsUpdate, ElementsClose, ElementsOpen,
		ElementsEntriesList, ElementsEntriesUpdate, ElementsEntriesDelete, ElementsEntriesApprove,
		RunsGet,
		RunsJobsLogsGet,
		RunsCreate,
		RunsStop,
		RunsPause,
		RunsResume,
		WorkflowsPause,
		WorkflowsResume,
		WorkflowsStop,
		DefinitionsGet,
		DefinitionsVersionsList, DefinitionsVersionsGet,
		DefinitionsDraftsList, DefinitionsDraftsGet,
		DefinitionsDraftsCreate, DefinitionsDraftsUpdate, DefinitionsDraftsDelete,
		DefinitionsDraftsPublish,
		ObjectsSearch, ObjectsGet,
		ProjectObjectsList, ProjectObjectsGet, ProjectObjectsUpdate, ProjectObjectsDelete,
		ElementsObjectsList, ElementsObjectsGet, ElementsObjectsUpdate, ElementsObjectsDelete,
		WorkflowsObjectsList, WorkflowsObjectsGet, WorkflowsObjectsUpdate, WorkflowsObjectsDelete,
		RunsObjectsList, RunsObjectsGet, RunsObjectsUpdate, RunsObjectsDelete,
		RunsActivityGet, RunsActivityDelete,
		TriggersCallsList,
		TriggersCallsGet,
		AssetsObjectsList, AssetsObjectsGet, AssetsObjectsUpdate, AssetsObjectsDelete,
		IAMUsersList, IAMUsersGet, IAMUsersCreate, IAMUsersUpdate, IAMUsersResetPassword, IAMUsersDelete,
		IAMUsersSessionsList, IAMUsersSessionsRevoke,
		IAMServiceAccountsList, IAMServiceAccountsGet, IAMServiceAccountsCreate, IAMServiceAccountsUpdate, IAMServiceAccountsDelete,
		IAMServiceAccountsSessionsList, IAMServiceAccountsSessionsRevoke,
		IAMServiceAccountsKeysCreate, IAMServiceAccountsKeysDelete,
		IAMBindingsList, IAMBindingsUpdate, IAMBindingsGet,
		SecretsList, SecretsUpdate, SecretsDelete, SecretsUse,
		VariablesList, VariablesGet, VariablesUpdate, VariablesDelete,
		RegistriesList, RegistriesUpdate, RegistriesDelete,
		SigningKeysList, SigningKeysRotate, SigningKeysDelete,
		WorkloadKeysList, WorkloadKeysRotate, WorkloadKeysDelete,
		IAMRolesList, IAMRolesGet, IAMRolesUpdate, IAMRolesDelete,
		FederationsList, FederationsGet, FederationsCreate, FederationsUpdate, FederationsDelete,
	},
	RoleUser: {
		ProjectKnowledgeList, ProjectKnowledgeGet, ProjectKnowledgeUpdate,
		ProjectKnowledgeIndexGet, ProjectKnowledgePassagesGet, ProjectKnowledgeRevisionsGet,
		ElementsKnowledgeList, ElementsKnowledgeGet, ElementsKnowledgeUpdate,
		ElementsKnowledgeIndexGet, ElementsKnowledgePassagesGet, ElementsKnowledgeRevisionsGet,
		WorkflowsKnowledgeList, WorkflowsKnowledgeGet, WorkflowsKnowledgeUpdate,
		WorkflowsKnowledgeIndexGet, WorkflowsKnowledgePassagesGet, WorkflowsKnowledgeRevisionsGet,
		RunsKnowledgeList, RunsKnowledgeGet, RunsKnowledgeUpdate,
		RunsKnowledgeIndexGet, RunsKnowledgePassagesGet, RunsKnowledgeRevisionsGet,
		KnowledgeGet, KnowledgeRevisionsGet, KnowledgeLookup, KnowledgeSearch,
		ProjectMemoriesList, ProjectMemoriesGet, ProjectMemoriesUpdate,
		ProjectMemoriesIndexGet, ProjectMemoriesPassagesGet, ProjectMemoriesRevisionsGet,
		ElementsMemoriesList, ElementsMemoriesGet, ElementsMemoriesUpdate,
		ElementsMemoriesIndexGet, ElementsMemoriesPassagesGet, ElementsMemoriesRevisionsGet,
		WorkflowsMemoriesList, WorkflowsMemoriesGet, WorkflowsMemoriesUpdate,
		WorkflowsMemoriesIndexGet, WorkflowsMemoriesPassagesGet, WorkflowsMemoriesRevisionsGet,
		RunsMemoriesList, RunsMemoriesGet, RunsMemoriesUpdate,
		RunsMemoriesIndexGet, RunsMemoriesPassagesGet, RunsMemoriesRevisionsGet,
		MemoriesGet, MemoriesRevisionsGet, MemoriesLookup, MemoriesSearch,
		IndexesKnowledgeGet, IndexesMemoriesGet,
		AuditsSecretsGet,
		SettingsGet, ModelsList, ModelsGet,
		ProjectGet,
		RunsList,
		StatisticsUsageGet, StatisticsRunsGet, StatisticsJobsGet, ElementsList, ElementsGet,
		ElementsUpdate, ElementsClose, ElementsOpen,
		ElementsEntriesList, ElementsEntriesUpdate, ElementsEntriesDelete, ElementsEntriesApprove,
		RunsGet,
		RunsJobsLogsGet,
		RunsCreate,
		DefinitionsGet,
		DefinitionsVersionsList, DefinitionsVersionsGet,
		DefinitionsDraftsList, DefinitionsDraftsGet,
		DefinitionsDraftsCreate, DefinitionsDraftsUpdate, DefinitionsDraftsDelete,
		DefinitionsDraftsPublish,
		ObjectsSearch, ObjectsGet,
		ProjectObjectsList, ProjectObjectsGet, ProjectObjectsUpdate, ProjectObjectsDelete,
		ElementsObjectsList, ElementsObjectsGet, ElementsObjectsUpdate, ElementsObjectsDelete,
		WorkflowsObjectsList, WorkflowsObjectsGet, WorkflowsObjectsUpdate, WorkflowsObjectsDelete,
		RunsObjectsList, RunsObjectsGet, RunsObjectsUpdate, RunsObjectsDelete,
		RunsActivityGet,
		TriggersCallsList,
		TriggersCallsGet,
		AssetsObjectsList, AssetsObjectsGet, AssetsObjectsUpdate, AssetsObjectsDelete,
		SecretsList, SecretsUse,
		VariablesList, VariablesGet,
		IAMRolesList, IAMRolesGet,
	},
	RoleViewer: {
		ProjectKnowledgeList, ProjectKnowledgeGet, ProjectKnowledgeIndexGet, ProjectKnowledgePassagesGet, ProjectKnowledgeRevisionsGet,
		ElementsKnowledgeList, ElementsKnowledgeGet, ElementsKnowledgeIndexGet, ElementsKnowledgePassagesGet, ElementsKnowledgeRevisionsGet,
		WorkflowsKnowledgeList, WorkflowsKnowledgeGet, WorkflowsKnowledgeIndexGet, WorkflowsKnowledgePassagesGet, WorkflowsKnowledgeRevisionsGet,
		RunsKnowledgeList, RunsKnowledgeGet, RunsKnowledgeIndexGet, RunsKnowledgePassagesGet, RunsKnowledgeRevisionsGet,
		KnowledgeGet, KnowledgeRevisionsGet, KnowledgeLookup, KnowledgeSearch,
		ProjectMemoriesList, ProjectMemoriesGet, ProjectMemoriesIndexGet, ProjectMemoriesPassagesGet, ProjectMemoriesRevisionsGet,
		ElementsMemoriesList, ElementsMemoriesGet, ElementsMemoriesIndexGet, ElementsMemoriesPassagesGet, ElementsMemoriesRevisionsGet,
		WorkflowsMemoriesList, WorkflowsMemoriesGet, WorkflowsMemoriesIndexGet, WorkflowsMemoriesPassagesGet, WorkflowsMemoriesRevisionsGet,
		RunsMemoriesList, RunsMemoriesGet, RunsMemoriesIndexGet, RunsMemoriesPassagesGet, RunsMemoriesRevisionsGet,
		MemoriesGet, MemoriesRevisionsGet, MemoriesLookup, MemoriesSearch,
		IndexesKnowledgeGet, IndexesMemoriesGet,
		SettingsGet, ModelsList, ModelsGet,
		ProjectGet,
		RunsList,
		StatisticsUsageGet, StatisticsRunsGet, StatisticsJobsGet, ElementsList, ElementsGet,
		ElementsEntriesList,
		RunsGet,
		RunsJobsLogsGet,
		DefinitionsGet,
		DefinitionsVersionsList, DefinitionsVersionsGet,
		DefinitionsDraftsList, DefinitionsDraftsGet,
		ObjectsSearch, ObjectsGet,
		ProjectObjectsList, ProjectObjectsGet,
		ElementsObjectsList, ElementsObjectsGet,
		WorkflowsObjectsList, WorkflowsObjectsGet,
		RunsObjectsList, RunsObjectsGet,
		RunsActivityGet,
		TriggersCallsList,
		TriggersCallsGet,
		AssetsObjectsList, AssetsObjectsGet,
		VariablesList, VariablesGet,
		IAMRolesList, IAMRolesGet,
	},
}

// Valid reports whether the role is supported. Unknown roles grant nothing.
func (r Role) Valid() bool {
	_, known := rolePermissions[r]
	return known
}

// Holds reports whether the role grants the permission. Unknown roles grant none.
func (r Role) Holds(want Permission) bool {
	for _, permission := range rolePermissions[r] {
		if permission == want {
			return true
		}
	}
	return false
}

// Permissions returns a copy of the role's grants in declaration order, or an
// empty slice for an unknown role.
func (r Role) Permissions() []Permission {
	permissions := rolePermissions[r]
	out := make([]Permission, len(permissions))
	copy(out, permissions)
	return out
}

// Grants returns the union of the roles' permissions in declaration order without
// duplicates. It supports privilege-ceiling checks and permission displays.
func Grants(assignedRoles []Role) []Permission {
	var out []Permission
	for _, permission := range permissions {
		for _, role := range assignedRoles {
			if role.Holds(permission) {
				out = append(out, permission)
				break
			}
		}
	}
	return out
}

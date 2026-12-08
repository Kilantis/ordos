package access

import "strings"

// Permission identifies a route action as "resource.verb". Routes use named
// constants to catch misspellings at compile time; values parsed from text
// must also pass Valid. The string form is included in API responses.
// Related methods may share a permission, such as PUT and PATCH updates.
type Permission string

// Each permission controls an action in the user API. Other endpoints use
// separate access rules: job routes require scoped tokens, trigger endpoints
// authenticate their request bodies, and contracts and schemas require an
// authenticated caller without an action-specific permission. Health checks
// are public for monitoring; the worker download is public because containers
// fetch that release asset before the worker starts.
const (
	// Permissions distinguish resource, scope and operation.
	ProjectKnowledgeList         Permission = "project.knowledge.list"
	ProjectKnowledgeGet          Permission = "project.knowledge.get"
	ProjectKnowledgeUpdate       Permission = "project.knowledge.update"
	ProjectKnowledgeDelete       Permission = "project.knowledge.delete"
	ProjectKnowledgeExclude      Permission = "project.knowledge.exclude"
	ProjectKnowledgeInclude      Permission = "project.knowledge.include"
	ProjectKnowledgeIndexGet     Permission = "project.knowledge.index.get"
	ProjectKnowledgePassagesGet  Permission = "project.knowledge.passages.get"
	ProjectKnowledgeRevisionsGet Permission = "project.knowledge.revisions.get"

	ElementsKnowledgeList          Permission = "elements.knowledge.list"
	ElementsKnowledgeGet           Permission = "elements.knowledge.get"
	ElementsKnowledgeUpdate        Permission = "elements.knowledge.update"
	ElementsKnowledgeDelete        Permission = "elements.knowledge.delete"
	ElementsKnowledgeExclude       Permission = "elements.knowledge.exclude"
	ElementsKnowledgeInclude       Permission = "elements.knowledge.include"
	ElementsKnowledgeIndexGet      Permission = "elements.knowledge.index.get"
	ElementsKnowledgePassagesGet   Permission = "elements.knowledge.passages.get"
	ElementsKnowledgeRevisionsGet  Permission = "elements.knowledge.revisions.get"
	WorkflowsKnowledgeList         Permission = "workflows.knowledge.list"
	WorkflowsKnowledgeGet          Permission = "workflows.knowledge.get"
	WorkflowsKnowledgeUpdate       Permission = "workflows.knowledge.update"
	WorkflowsKnowledgeDelete       Permission = "workflows.knowledge.delete"
	WorkflowsKnowledgeExclude      Permission = "workflows.knowledge.exclude"
	WorkflowsKnowledgeInclude      Permission = "workflows.knowledge.include"
	WorkflowsKnowledgeIndexGet     Permission = "workflows.knowledge.index.get"
	WorkflowsKnowledgePassagesGet  Permission = "workflows.knowledge.passages.get"
	WorkflowsKnowledgeRevisionsGet Permission = "workflows.knowledge.revisions.get"

	RunsKnowledgeList         Permission = "runs.knowledge.list"
	RunsKnowledgeGet          Permission = "runs.knowledge.get"
	RunsKnowledgeUpdate       Permission = "runs.knowledge.update"
	RunsKnowledgeDelete       Permission = "runs.knowledge.delete"
	RunsKnowledgeExclude      Permission = "runs.knowledge.exclude"
	RunsKnowledgeInclude      Permission = "runs.knowledge.include"
	RunsKnowledgeIndexGet     Permission = "runs.knowledge.index.get"
	RunsKnowledgePassagesGet  Permission = "runs.knowledge.passages.get"
	RunsKnowledgeRevisionsGet Permission = "runs.knowledge.revisions.get"

	KnowledgeGet          Permission = "knowledge.get"
	KnowledgeRevisionsGet Permission = "knowledge.revisions.get"
	KnowledgeLookup       Permission = "knowledge.lookup"
	KnowledgeSearch       Permission = "knowledge.search"
	KnowledgeReindex      Permission = "knowledge.reindex"

	ProjectMemoriesList         Permission = "project.memories.list"
	ProjectMemoriesGet          Permission = "project.memories.get"
	ProjectMemoriesUpdate       Permission = "project.memories.update"
	ProjectMemoriesDelete       Permission = "project.memories.delete"
	ProjectMemoriesExclude      Permission = "project.memories.exclude"
	ProjectMemoriesInclude      Permission = "project.memories.include"
	ProjectMemoriesIndexGet     Permission = "project.memories.index.get"
	ProjectMemoriesPassagesGet  Permission = "project.memories.passages.get"
	ProjectMemoriesRevisionsGet Permission = "project.memories.revisions.get"

	ElementsMemoriesList          Permission = "elements.memories.list"
	ElementsMemoriesGet           Permission = "elements.memories.get"
	ElementsMemoriesUpdate        Permission = "elements.memories.update"
	ElementsMemoriesDelete        Permission = "elements.memories.delete"
	ElementsMemoriesExclude       Permission = "elements.memories.exclude"
	ElementsMemoriesInclude       Permission = "elements.memories.include"
	ElementsMemoriesIndexGet      Permission = "elements.memories.index.get"
	ElementsMemoriesPassagesGet   Permission = "elements.memories.passages.get"
	ElementsMemoriesRevisionsGet  Permission = "elements.memories.revisions.get"
	WorkflowsMemoriesList         Permission = "workflows.memories.list"
	WorkflowsMemoriesGet          Permission = "workflows.memories.get"
	WorkflowsMemoriesUpdate       Permission = "workflows.memories.update"
	WorkflowsMemoriesDelete       Permission = "workflows.memories.delete"
	WorkflowsMemoriesExclude      Permission = "workflows.memories.exclude"
	WorkflowsMemoriesInclude      Permission = "workflows.memories.include"
	WorkflowsMemoriesIndexGet     Permission = "workflows.memories.index.get"
	WorkflowsMemoriesPassagesGet  Permission = "workflows.memories.passages.get"
	WorkflowsMemoriesRevisionsGet Permission = "workflows.memories.revisions.get"

	RunsMemoriesList         Permission = "runs.memories.list"
	RunsMemoriesGet          Permission = "runs.memories.get"
	RunsMemoriesUpdate       Permission = "runs.memories.update"
	RunsMemoriesDelete       Permission = "runs.memories.delete"
	RunsMemoriesExclude      Permission = "runs.memories.exclude"
	RunsMemoriesInclude      Permission = "runs.memories.include"
	RunsMemoriesIndexGet     Permission = "runs.memories.index.get"
	RunsMemoriesPassagesGet  Permission = "runs.memories.passages.get"
	RunsMemoriesRevisionsGet Permission = "runs.memories.revisions.get"

	MemoriesGet          Permission = "memories.get"
	MemoriesRevisionsGet Permission = "memories.revisions.get"
	MemoriesLookup       Permission = "memories.lookup"
	MemoriesSearch       Permission = "memories.search"
	MemoriesReindex      Permission = "memories.reindex"

	// IndexesKnowledgeGet and IndexesMemoriesGet gate the whole-system
	// indexing overview of each resource: knowledge entries and memories are indexed
	// separately, so each answers about its own index.
	IndexesKnowledgeGet Permission = "indexes.knowledge.get"
	IndexesMemoriesGet  Permission = "indexes.memories.get"

	// AuditsKnowledgeGet and AuditsMemoriesGet gate each resource's own
	// mutation journal.
	AuditsKnowledgeGet Permission = "audits.knowledge.get"
	AuditsMemoriesGet  Permission = "audits.memories.get"

	// AuditsSecretsGet gates reading the secret access and change journal,
	// separate from reading current secret metadata.
	AuditsSecretsGet Permission = "audits.secrets.get"

	// ModelsList gates listing current model tariffs, distinct from
	// ModelsGet's single tariff by model name.
	ModelsList   Permission = "models.list"
	ModelsGet    Permission = "models.get"
	ModelsUpdate Permission = "models.update"
	ModelsDelete Permission = "models.delete"

	SettingsGet    Permission = "settings.get"
	SettingsUpdate Permission = "settings.update"

	// ProjectGet gates GET /api/v1/project/status. It reveals only admission
	// state and execution counts, which every interface page shows.
	ProjectGet Permission = "project.get"

	// ProjectStandby gates POST /api/v1/project:standby. Forced standby stops active jobs;
	// ordinary standby lets them finish.
	ProjectStandby Permission = "project.standby"

	// ProjectResume gates POST /api/v1/project:resume. Resuming admission preserves
	// consumed execution budgets and historical timestamps.
	ProjectResume Permission = "project.resume"

	// ProjectSelftest gates POST /api/v1/project:selftest. A check starts real
	// containers on the installation, ignores ordos pause, and removes the
	// run it created, so it is granted with the other execution controls.
	ProjectSelftest Permission = "project.selftest"

	// ProjectSelftestGet gates reading the latest installation check report.
	ProjectSelftestGet Permission = "project.selftest.get"

	// RunsList gates GET /api/v1/runs. It is separate from RunsGet because
	// listing reveals runs and elements whose identifiers the caller may not know.
	RunsList Permission = "runs.list"

	// StatisticsUsageGet, StatisticsRunsGet, StatisticsJobsGet and ElementsList each
	// gate a distinct aggregate query over runs; all require knowing runs
	// exist without a specific ID, like RunsList.
	StatisticsUsageGet Permission = "statistics.usage.get"
	StatisticsRunsGet  Permission = "statistics.runs.get"
	StatisticsJobsGet  Permission = "statistics.jobs.get"
	ElementsList       Permission = "elements.list"

	// RunsGet gates GET /api/v1/runs/{run}. It requires a known run ID.
	RunsGet Permission = "runs.get"

	// RunsEventsGet gates a run's /events endpoint. Engine events are not
	// command output; reading command output requires RunsJobsLogsGet.
	RunsEventsGet Permission = "runs.events.get"

	// RunsWorkflowGet gates reading the workflow definition captured for a run.
	RunsWorkflowGet Permission = "runs.workflow.get"

	// RunsInputGet gates reading a run's incoming trigger events and the
	// object attachments each one references.
	RunsInputGet Permission = "runs.input.get"

	// RunsJobsList gates listing every job execution in a run.
	// RunsJobsGet gates reading one of them, with its captured instructions
	// and usage summary. RunsJobsLogsGet and RunsJobsUsageGet gate that job's
	// output and its raw incremental usage reports; logs stay separate from
	// RunsGet because command output can disclose information absent from run
	// metadata.
	RunsJobsList     Permission = "runs.jobs.list"
	RunsJobsGet      Permission = "runs.jobs.get"
	RunsJobsLogsGet  Permission = "runs.jobs.logs.get"
	RunsJobsUsageGet Permission = "runs.jobs.usage.get"

	// RunsCreate gates POST /api/v1/runs, which starts a workflow run for an
	// element. Job tokens cannot access this operator route.
	RunsCreate Permission = "runs.create"

	// RunsStop gates POST /api/v1/runs/{run}:stop.
	RunsStop Permission = "runs.stop"

	// RunsPause gates POST /api/v1/runs/{run}:pause.
	RunsPause Permission = "runs.pause"

	// RunsResume gates POST /api/v1/runs/{run}:resume.
	RunsResume Permission = "runs.resume"

	// RunsStepsStop gates POST /api/v1/runs/{run}/steps/{step}:stop with the requested
	// grace period. The permission applies globally despite the nested URL.
	RunsStepsStop Permission = "runs.steps.stop"

	// WorkflowsPause gates POST /api/v1/workflows/{workflow}:pause. Existing work
	// can finish, but the workflow does not advance.
	WorkflowsPause Permission = "workflows.pause"

	// WorkflowsResume gates POST /api/v1/workflows/{workflow}:resume.
	WorkflowsResume Permission = "workflows.resume"

	// WorkflowsStop gates POST /api/v1/workflows/{workflow}:stop.
	WorkflowsStop Permission = "workflows.stop"

	// DefinitionsGet gates reading published workflows and triggers together.
	DefinitionsGet Permission = "definitions.get"

	// DefinitionsVersionsList and DefinitionsVersionsGet gate listing the
	// versions recorded by publications and reading one version's definitions.
	DefinitionsVersionsList Permission = "definitions.versions.list"
	DefinitionsVersionsGet  Permission = "definitions.versions.get"

	// DefinitionsWorkflowsList and DefinitionsWorkflowsGet gate reading
	// published workflow definitions, separate from the execution-control
	// actions under bare /workflows/{workflow}.
	DefinitionsWorkflowsList Permission = "definitions.workflows.list"
	DefinitionsWorkflowsGet  Permission = "definitions.workflows.get"

	// DefinitionsTriggersList and DefinitionsTriggersGet gate reading
	// published trigger definitions. A trigger's definition is not a
	// separate CRUD resource; it goes through the same draft/publish
	// lifecycle as workflows.
	DefinitionsTriggersList Permission = "definitions.triggers.list"
	DefinitionsTriggersGet  Permission = "definitions.triggers.get"

	// DefinitionsDraftsList and DefinitionsDraftsGet gate reading the
	// shared draft by its current address and by ID.
	DefinitionsDraftsList         Permission = "definitions.drafts.list"
	DefinitionsDraftsGet          Permission = "definitions.drafts.get"
	DefinitionsDraftsRevisionsGet Permission = "definitions.drafts.revisions.get"

	// DefinitionsDraftsCreate, DefinitionsDraftsUpdate, DefinitionsDraftsValidate
	// and DefinitionsDraftsDelete each gate a distinct draft-editing operation.
	DefinitionsDraftsCreate   Permission = "definitions.drafts.create"
	DefinitionsDraftsUpdate   Permission = "definitions.drafts.update"
	DefinitionsDraftsValidate Permission = "definitions.drafts.validate"
	DefinitionsDraftsDelete   Permission = "definitions.drafts.delete"

	DefinitionsDraftsPublish Permission = "definitions.drafts.publish"

	// DefinitionsDraftsPresenceUpdate and DefinitionsDraftsPresenceList gate
	// signalling that a tab works on the shared draft and listing those tabs.
	// Built-in roles grant them with DefinitionsDraftsUpdate.
	DefinitionsDraftsPresenceUpdate Permission = "definitions.drafts.presence.update"
	DefinitionsDraftsPresenceList   Permission = "definitions.drafts.presence.list"

	// Renaming also requires delete permission in the same scope.
	// Label permissions are independent of content writes.
	ObjectsSearch               Permission = "objects.search"
	ObjectsGet                  Permission = "objects.get"
	ObjectsMetadataGet          Permission = "objects.metadata.get"
	ObjectsRevisionsGet         Permission = "objects.revisions.get"
	ObjectsRevisionsMetadataGet Permission = "objects.revisions.metadata.get"

	ProjectObjectsList           Permission = "project.objects.list"
	ProjectObjectsGet            Permission = "project.objects.get"
	ProjectObjectsUpdate         Permission = "project.objects.update"
	ProjectObjectsRename         Permission = "project.objects.rename"
	ProjectObjectsDelete         Permission = "project.objects.delete"
	ProjectObjectsMetadataGet    Permission = "project.objects.metadata.get"
	ProjectObjectsMetadataUpdate Permission = "project.objects.metadata.update"

	ElementsObjectsList            Permission = "elements.objects.list"
	ElementsObjectsGet             Permission = "elements.objects.get"
	ElementsObjectsUpdate          Permission = "elements.objects.update"
	ElementsObjectsRename          Permission = "elements.objects.rename"
	ElementsObjectsDelete          Permission = "elements.objects.delete"
	ElementsObjectsMetadataGet     Permission = "elements.objects.metadata.get"
	ElementsObjectsMetadataUpdate  Permission = "elements.objects.metadata.update"
	WorkflowsObjectsList           Permission = "workflows.objects.list"
	WorkflowsObjectsGet            Permission = "workflows.objects.get"
	WorkflowsObjectsUpdate         Permission = "workflows.objects.update"
	WorkflowsObjectsRename         Permission = "workflows.objects.rename"
	WorkflowsObjectsDelete         Permission = "workflows.objects.delete"
	WorkflowsObjectsMetadataGet    Permission = "workflows.objects.metadata.get"
	WorkflowsObjectsMetadataUpdate Permission = "workflows.objects.metadata.update"

	RunsObjectsList           Permission = "runs.objects.list"
	RunsObjectsGet            Permission = "runs.objects.get"
	RunsObjectsUpdate         Permission = "runs.objects.update"
	RunsObjectsRename         Permission = "runs.objects.rename"
	RunsObjectsDelete         Permission = "runs.objects.delete"
	RunsObjectsMetadataGet    Permission = "runs.objects.metadata.get"
	RunsObjectsMetadataUpdate Permission = "runs.objects.metadata.update"

	// Activity records reads and writes across objects, knowledge entries and memories.
	// Content and object metadata have separate permissions; deleting activity
	// releases versions retained only by that run.
	RunsActivityList               Permission = "runs.activity.list"
	RunsActivityObjectsMetadataGet Permission = "runs.activity.objects.metadata.get"
	RunsActivityObjectsGet         Permission = "runs.activity.objects.get"
	RunsActivityKnowledgeGet       Permission = "runs.activity.knowledge.get"
	RunsActivityMemoriesGet        Permission = "runs.activity.memories.get"
	RunsActivityDelete             Permission = "runs.activity.delete"

	// ElementsGet gates reading one element's record and figures, the parent
	// resource for its objects/knowledge/memories sub-resources. Distinct
	// from ElementsList, which finds elements across runs.
	ElementsGet Permission = "elements.get"

	// ElementsUpdate gates setting an element's title and link;
	// ElementsClose and ElementsOpen gate changing its status.
	ElementsUpdate Permission = "elements.update"
	ElementsClose  Permission = "elements.close"
	ElementsOpen   Permission = "elements.open"

	// ElementsEntries{List,Update,Delete} gate reading, writing and deleting
	// an element's entries. ElementsEntriesApprove gates approving or
	// refusing an open entry awaiting a person, without editing entries.
	ElementsEntriesList    Permission = "elements.entries.list"
	ElementsEntriesUpdate  Permission = "elements.entries.update"
	ElementsEntriesDelete  Permission = "elements.entries.delete"
	ElementsEntriesApprove Permission = "elements.entries.approve"

	// TriggersCallsList permits listing received trigger calls and reading
	// their full details. Bodies, headers and paths can contain sender
	// secrets absent from run metadata. Separate from DefinitionsTriggers*,
	// which reads trigger definitions rather than runtime call history.
	TriggersCallsList Permission = "triggers.calls.list"

	// TriggersCallsGet permits reading one received trigger call's full details.
	TriggersCallsGet Permission = "triggers.calls.get"

	// AssetsObjects{List,Get,Update,Rename,Delete} gate the asset-scope object
	// routes nested under /assets/objects, ordos files every job can
	// read. They are the same grants as the other object scopes, on the
	// same route shape, and AssetsObjectsRename likewise requires
	// AssetsObjectsDelete alongside it.
	AssetsObjectsList           Permission = "assets.objects.list"
	AssetsObjectsGet            Permission = "assets.objects.get"
	AssetsObjectsUpdate         Permission = "assets.objects.update"
	AssetsObjectsRename         Permission = "assets.objects.rename"
	AssetsObjectsDelete         Permission = "assets.objects.delete"
	AssetsObjectsMetadataGet    Permission = "assets.objects.metadata.get"
	AssetsObjectsMetadataUpdate Permission = "assets.objects.metadata.update"

	// IAMUsersList gates listing user accounts.
	IAMUsersList Permission = "iam.users.list"
	IAMUsersGet  Permission = "iam.users.get"
	// IAMUsersCreate, IAMUsersUpdate and IAMUsersDelete gate distinct mutations of a
	// user account.
	IAMUsersCreate        Permission = "iam.users.create"
	IAMUsersUpdate        Permission = "iam.users.update"
	IAMUsersResetPassword Permission = "iam.users.resetPassword"
	IAMUsersDelete        Permission = "iam.users.delete"
	// Sessions list metadata, never credentials.
	IAMUsersSessionsList Permission = "iam.users.sessions.list"
	// IAMUsersSessionsRevoke gates revoking a user's session by ID.
	IAMUsersSessionsRevoke Permission = "iam.users.sessions.revoke"

	// IAMServiceAccountsList gates listing service accounts.
	IAMServiceAccountsList Permission = "iam.serviceAccounts.list"
	IAMServiceAccountsGet  Permission = "iam.serviceAccounts.get"
	// IAMServiceAccountsCreate, IAMServiceAccountsUpdate and IAMServiceAccountsDelete
	// gate distinct mutations of a service account.
	IAMServiceAccountsCreate Permission = "iam.serviceAccounts.create"
	IAMServiceAccountsUpdate Permission = "iam.serviceAccounts.update"
	IAMServiceAccountsDelete Permission = "iam.serviceAccounts.delete"
	// IAMServiceAccountsSessionsList gates listing a service account's sessions.
	IAMServiceAccountsSessionsList Permission = "iam.serviceAccounts.sessions.list"
	// IAMServiceAccountsSessionsRevoke gates revoking a service account's session.
	IAMServiceAccountsSessionsRevoke Permission = "iam.serviceAccounts.sessions.revoke"

	// IAMServiceAccountsKeysList gates listing a service account's public keys.
	IAMServiceAccountsKeysList   Permission = "iam.serviceAccounts.keys.list"
	IAMServiceAccountsKeysCreate Permission = "iam.serviceAccounts.keys.create"
	IAMServiceAccountsKeysDelete Permission = "iam.serviceAccounts.keys.delete"
	IAMServiceAccountsKeysGet    Permission = "iam.serviceAccounts.keys.get"

	IAMBindingsList             Permission = "iam.bindings.list"
	IAMBindingsReplaceAll       Permission = "iam.bindings.replaceAll"
	IAMBindingsPrincipalsGet    Permission = "iam.bindings.principals.get"
	IAMBindingsPrincipalsUpdate Permission = "iam.bindings.principals.update"
	IAMBindingsPrincipalsDelete Permission = "iam.bindings.principals.delete"
	IAMBindingsRolesGet         Permission = "iam.bindings.roles.get"
	IAMBindingsRolesUpdate      Permission = "iam.bindings.roles.update"
	IAMBindingsRolesDelete      Permission = "iam.bindings.roles.delete"

	// RegistriesList and RegistriesUpdate gate /api/v1/registries. Listing shows
	// hosts and usernames only; passwords are never returned by any route.
	RegistriesList   Permission = "registries.list"
	RegistriesUpdate Permission = "registries.update"
	RegistriesDelete Permission = "registries.delete"

	SecretsList   Permission = "secrets.list"
	SecretsUpdate Permission = "secrets.update"
	SecretsDelete Permission = "secrets.delete"
	SecretsUse    Permission = "secrets.use"

	// VariablesList and VariablesGet gate /api/v1/variables. Variables hold
	// non-secret configuration, so reading one returns its value; a workflow
	// referencing a variable needs only VariablesGet, with no separate use
	// permission.
	VariablesList   Permission = "variables.list"
	VariablesGet    Permission = "variables.get"
	VariablesUpdate Permission = "variables.update"
	VariablesDelete Permission = "variables.delete"

	// SigningKeysRotate gates POST /api/v1/signingKeys:rotate.
	SigningKeysList   Permission = "signingKeys.list"
	SigningKeysRotate Permission = "signingKeys.rotate"
	SigningKeysDelete Permission = "signingKeys.delete"

	// WorkloadKeysList, WorkloadKeysRotate and WorkloadKeysDelete manage the
	// RSA keys behind outgoing workload identity tokens: a distinct namespace
	// from the signing keyring above.
	WorkloadKeysList   Permission = "workloadKeys.list"
	WorkloadKeysRotate Permission = "workloadKeys.rotate"
	WorkloadKeysDelete Permission = "workloadKeys.delete"

	// IAMRolesUpdate and IAMRolesDelete gate PUT/DELETE /iam/roles/{name}. Reading
	// roles and the permission catalog requires only authentication, not a permission.
	IAMRolesUpdate Permission = "iam.roles.update"
	IAMRolesDelete Permission = "iam.roles.delete"

	// FederationsList and FederationsGet gate GET /federations and
	// /federations/{id}.
	FederationsList Permission = "federations.list"
	FederationsGet  Permission = "federations.get"
	// FederationsCreate, FederationsUpdate and FederationsDelete gate
	// POST/PUT/DELETE /federations and /federations/{id}.
	FederationsCreate Permission = "federations.create"
	FederationsUpdate Permission = "federations.update"
	FederationsDelete Permission = "federations.delete"
)

// permissions lists supported permissions in route order.
var permissions = []Permission{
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
	ProjectSelftestGet,
	RunsList,
	StatisticsUsageGet, StatisticsRunsGet, StatisticsJobsGet, ElementsList, ElementsGet,
	ElementsUpdate, ElementsClose, ElementsOpen,
	ElementsEntriesList, ElementsEntriesUpdate, ElementsEntriesDelete, ElementsEntriesApprove,
	RunsGet,
	RunsEventsGet,
	RunsWorkflowGet,
	RunsInputGet,
	RunsJobsList, RunsJobsGet, RunsJobsLogsGet, RunsJobsUsageGet,
	RunsCreate,
	RunsStop,
	RunsPause,
	RunsResume,
	RunsStepsStop,
	WorkflowsPause,
	WorkflowsResume,
	WorkflowsStop,
	DefinitionsGet,
	DefinitionsVersionsList, DefinitionsVersionsGet,
	DefinitionsWorkflowsList, DefinitionsWorkflowsGet,
	DefinitionsTriggersList, DefinitionsTriggersGet,
	DefinitionsDraftsList, DefinitionsDraftsGet, DefinitionsDraftsRevisionsGet,
	DefinitionsDraftsCreate, DefinitionsDraftsUpdate, DefinitionsDraftsValidate, DefinitionsDraftsDelete,
	DefinitionsDraftsPublish,
	DefinitionsDraftsPresenceUpdate, DefinitionsDraftsPresenceList,
	ObjectsSearch, ObjectsGet, ObjectsMetadataGet, ObjectsRevisionsGet, ObjectsRevisionsMetadataGet,
	ProjectObjectsList, ProjectObjectsGet, ProjectObjectsUpdate, ProjectObjectsRename, ProjectObjectsDelete,
	ProjectObjectsMetadataGet, ProjectObjectsMetadataUpdate,
	ElementsObjectsList, ElementsObjectsGet, ElementsObjectsUpdate, ElementsObjectsRename, ElementsObjectsDelete,
	ElementsObjectsMetadataGet, ElementsObjectsMetadataUpdate,
	WorkflowsObjectsList, WorkflowsObjectsGet, WorkflowsObjectsUpdate, WorkflowsObjectsRename, WorkflowsObjectsDelete,
	WorkflowsObjectsMetadataGet, WorkflowsObjectsMetadataUpdate,
	RunsObjectsList, RunsObjectsGet, RunsObjectsUpdate, RunsObjectsRename, RunsObjectsDelete,
	RunsObjectsMetadataGet, RunsObjectsMetadataUpdate,
	RunsActivityList, RunsActivityObjectsMetadataGet, RunsActivityObjectsGet, RunsActivityKnowledgeGet, RunsActivityMemoriesGet, RunsActivityDelete,
	TriggersCallsList,
	TriggersCallsGet,
	AssetsObjectsList, AssetsObjectsGet, AssetsObjectsUpdate, AssetsObjectsRename, AssetsObjectsDelete,
	AssetsObjectsMetadataGet, AssetsObjectsMetadataUpdate,
	IAMUsersList, IAMUsersGet, IAMUsersCreate, IAMUsersUpdate, IAMUsersResetPassword, IAMUsersDelete,
	IAMUsersSessionsList, IAMUsersSessionsRevoke,
	IAMServiceAccountsList, IAMServiceAccountsGet, IAMServiceAccountsCreate, IAMServiceAccountsUpdate, IAMServiceAccountsDelete,
	IAMServiceAccountsSessionsList, IAMServiceAccountsSessionsRevoke,
	IAMServiceAccountsKeysList, IAMServiceAccountsKeysCreate, IAMServiceAccountsKeysDelete, IAMServiceAccountsKeysGet,
	IAMBindingsList, IAMBindingsReplaceAll, IAMBindingsPrincipalsGet, IAMBindingsPrincipalsUpdate, IAMBindingsPrincipalsDelete, IAMBindingsRolesGet, IAMBindingsRolesUpdate, IAMBindingsRolesDelete,
	SecretsList, SecretsUpdate, SecretsDelete, SecretsUse,
	VariablesList, VariablesGet, VariablesUpdate, VariablesDelete,
	RegistriesList, RegistriesUpdate, RegistriesDelete,
	SigningKeysList, SigningKeysRotate, SigningKeysDelete,
	WorkloadKeysList, WorkloadKeysRotate, WorkloadKeysDelete,
	IAMRolesUpdate, IAMRolesDelete,
	FederationsList, FederationsGet, FederationsCreate, FederationsUpdate, FederationsDelete,
}

// Permissions returns a copy of the supported permissions in route order.
func Permissions() []Permission {
	result := make([]Permission, len(permissions))
	copy(result, permissions)
	return result
}

// String returns the permission name used in API responses.
func (p Permission) String() string { return string(p) }

// Valid reports whether a permission is supported, including values parsed
// from external text rather than supplied through named constants.
func (p Permission) Valid() bool {
	for _, known := range permissions {
		if known == p {
			return true
		}
	}
	return false
}

// verb returns the suffix after the last dot, or an empty string if absent.
func (p Permission) verb() string {
	separator := strings.LastIndexByte(string(p), '.')
	if separator < 0 {
		return ""
	}
	return string(p[separator+1:])
}

// readingVerbs identifies read-only actions. Listing a collection and reading
// a known item stay separate so either can be granted independently.
var readingVerbs = map[string]struct{}{
	"list": {}, "get": {},
	// lookup and search are read-only AIP-136 custom actions (POST, since
	// they take a filter/query body), not resource mutations.
	"lookup": {}, "search": {},
}

// Changes reports whether a permission requires the session origin check.
// Unknown verbs count as mutations so the check fails closed.
func (p Permission) Changes() bool {
	_, reads := readingVerbs[p.verb()]
	return !reads
}

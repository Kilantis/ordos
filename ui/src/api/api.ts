// Typed API calls. Wire types are generated from the server OpenAPI document.
import type {
  Assignment,
  Attempt,
  JobList,
  BindingView as Binding,
  Component,
  Definitions,
  DefinitionsDraft,
  DefinitionsDraftList,
  DefinitionsDraftSummary,
  DefinitionsTriggersListOutputBody,
  MergeConflict,
  MergeResolution,
  DefinitionsVersion,
  DefinitionsVersionPage,
  DraftCheck,
  DraftImport,
  DraftPresenceList,
  Element,
  ElementPage,
  ElementSummary,
  Execution,
  Federation,
  FederationBody,
  HealthPage,
  RunEvents,
  HookEndpoint,
  EventEntry,
  JwksOutputBody,
  Log,
  Login,
  Patch,
  Principal,
  PermissionDescriptor,
  Record as LogRecord,
  Identity as Account,
  RegistryMetadata,
  Result,
  RoleDescriptor,
  RoleSummary,
  Run,
  NewTrial,
  RunList,
  SecretAudit,
  SecretMetadata,
  SelftestReport,
  ServiceKey,
  Session,
  Settings,
  SigningKeyMetadata,
  StateStatistic,
  StatisticsPage,
  Status,
  TriggerCall,
  TriggerCallList,
  UsageGroup,
  UsagePage,
  UsageSummary,
  WorkflowDefinition,
  WorkflowDefinitionsResponseBody,
} from "./contract";
import type { ApiResult } from "./http";
import { clearCsrfToken, get, setCsrfToken, mutate } from "./http";

export type { ApiError, FieldViolation, ApiResult } from "./http";
import type { ApiError } from "./http";
export type {
  NewTrial,
  RunTrial,
  AffectedPath,
  Assignment,
  Attempt,
  Attribute,
  BindingView as Binding,
  Component,
  ComputeAmounts,
  ComputeResources,
  Condition,
  Definitions,
  DefinitionsDraft,
  DefinitionsVersion,
  DefinitionsVersionPage,
  DefinitionsVersionSummary,
  MergeConflict,
  MergeResolution,
  DraftCheck,
  DraftImport,
  DraftPresence,
  DraftPresenceTab,
  Element,
  ElementSummary,
  EndpointDeclaration,
  Event,
  Federation,
  FederationBody,
  HookEndpoint,
  TriggerCall,
  TriggerOutcome,
  Execution,
  EventEntry,
  Identity as Account,
  PermissionDescriptor,
  SecretAudit,
  SecretMetadata,
  SelftestReport,
  SelftestStage,
  ServiceKey,
  SigningKeyMetadata,
  Limits,
  LimitsPatch,
  Log,
  Patch,
  Prompt,
  Record as LogRecord,
  RegistryMetadata,
  Result,
  RoleChange,
  RoleDescriptor,
  RoleSummary,
  Run,
  Settings,
  StateStatistic,
  Status,
  Trigger,
  TriggerSubscription,
  UsageGroup,
  UsageSummary,
  WorkflowDefinition,
  WorkflowJob,
  WorkflowSpec,
  WorkflowStep,
  WorkflowTransition,
} from "./contract";

export type State = Run["state"];

export type AttemptState = Attempt["state"];

export type FailureKind = NonNullable<Result["failure"]>;

export interface ProjectStatus {
  paused: boolean;
  capacity: number;
  jobsRunning: number;
  runsRunning: number;
  runsQueued: number;
  components: Component[];
}

export interface DashboardRuns {
  counts: Record<string, number>;
  running: Run[];
  failed: Run[];
  queued: Run[];
  paused: Run[];
}

export interface RunFilters {
  q?: string;
  sort?: "created" | "workflow" | "state" | "element";
  order?: "asc" | "desc";
  state?: State;
  /** Several states; takes precedence over state. */
  states?: State[];
  /** Runs that ended in [endedFrom, endedTo), as RFC3339 timestamps. */
  endedFrom?: string;
  endedTo?: string;
  workflow?: string;
  element?: Element;
  /** Lists trials instead of runs. */
  trials?: boolean;
  /** The draft the trials run. */
  draft?: string;
}

export interface StartRunInput {
  workflow: string;
  element: string;
  name?: string;
  content?: string;
}

export interface Statistics {
  from: string;
  to: string;
  workflow?: string;
  runs: StateStatistic[];
  elementCount?: number;
  perWorkflow?: StateStatistic[];
  perStep?: StateStatistic[];
  usage: UsageSummary;
  byModel: UsageGroup[];
  byWorkflow: UsageGroup[];
}

export interface Credentials {
  id: string;
  password: string;
}

export interface Identity {
  permissions?: string[];
  id: string;
  kind: string;
  roles: Assignment[];
}

export const windows = ["24 hours", "7 days", "30 days"];

function since(window: string): string {
  const hours =
    window === "24 hours" ? 24 : window === "7 days" ? 24 * 7 : 24 * 30;
  return new Date(Date.now() - hours * 3600 * 1000).toISOString();
}

export async function projectStatus(): Promise<ApiResult<ProjectStatus>> {
  const [status, health] = await Promise.all([
    get<Status>("/project/status"),
    get<HealthPage>("/health"),
  ]);
  if (!status.ok) return status;
  return {
    ok: true,
    value: {
      ...status.value,
      components: health.ok ? health.value.components : [],
    },
  };
}

export async function runCounts(): Promise<ApiResult<Record<string, number>>> {
  const answer = await get<StatisticsPage>("/statistics/runs");
  if (!answer.ok) return answer;
  const counts: Record<string, number> = {};
  for (const one of answer.value.items)
    counts[one.state] = (counts[one.state] ?? 0) + one.count;
  return { ok: true, value: counts };
}

const pageSize = 200;

export async function dashboardRuns(): Promise<ApiResult<DashboardRuns>> {
  const states = ["running", "failed", "queued", "paused"] as const;
  const [answers, counts] = await Promise.all([
    Promise.all(states.map((state) => runPage({ state }, { limit: 20 }))),
    runCounts(),
  ]);
  if (!counts.ok) return counts;
  const error = answers.find((answer) => !answer.ok);
  if (error !== undefined && !error.ok) return error;
  const [running, failed, queued, paused] = answers.map((answer) =>
    answer.ok ? answer.value.runs : [],
  );
  return {
    ok: true,
    value: { running, failed, queued, paused, counts: counts.value },
  };
}

export interface PageRequest {
  cursor?: string;
  limit?: number;
}

export async function runPage(
  filters: RunFilters,
  page: PageRequest = {},
): Promise<ApiResult<RunList>> {
  return get<RunList>(filters.trials ? "/trials" : "/runs", {
    query: {
      draft: filters.trials ? filters.draft : undefined,
      q: filters.q,
      sort: filters.sort,
      order: filters.order,
      state:
        filters.states ??
        (filters.state === undefined ? undefined : [filters.state]),
      endedFrom: filters.endedFrom,
      endedTo: filters.endedTo,
      workflow: filters.workflow,
      element: filters.element?.type,
      id: filters.element?.id,
      limit: page.limit ?? 50,
      cursor: page.cursor,
    },
  });
}

export async function runs(filters: RunFilters): Promise<ApiResult<Run[]>> {
  const answer = await runPage(filters, { limit: pageSize });
  return answer.ok ? { ok: true, value: answer.value.runs } : answer;
}

export async function run(id: string): Promise<ApiResult<Run>> {
  return get<Run>(`/runs/${encodeURIComponent(id)}`);
}

export async function attempts(id: string): Promise<ApiResult<Attempt[]>> {
  return collectPages<JobList, Attempt>(
    `/runs/${encodeURIComponent(id)}/jobs`,
    {},
    (response) => response.jobs,
  );
}

export function historyPage(
  id: string,
  problemsOnly = false,
  page: PageRequest = {},
): Promise<ApiResult<RunEvents>> {
  return get<RunEvents>(`/runs/${encodeURIComponent(id)}/events`, {
    query: { problemsOnly, limit: page.limit ?? 50, cursor: page.cursor },
  });
}

export async function history(id: string): Promise<ApiResult<EventEntry[]>> {
  return collectPages<RunEvents, EventEntry>(
    `/runs/${encodeURIComponent(id)}/events`,
    {},
    (response) => response.entries,
  );
}

export function runWorkflow(
  id: string,
): Promise<ApiResult<WorkflowDefinition>> {
  return get<WorkflowDefinition>(`/runs/${encodeURIComponent(id)}/workflow`);
}

export async function workflowDefinition(
  workflow: string,
): Promise<ApiResult<WorkflowDefinition>> {
  return get<WorkflowDefinition>(
    `/definitions/workflows/${encodeURIComponent(workflow)}`,
  );
}

// The published workflows with their name, description and last change only:
// steps and jobs are empty. Read one workflow or the definitions for the rest.
export async function listWorkflows(): Promise<
  ApiResult<WorkflowDefinition[]>
> {
  return collectPages<WorkflowDefinitionsResponseBody, WorkflowDefinition>(
    "/definitions/workflows",
    { summary: "true" },
    (response) => response.items,
  );
}

export async function definitions(): Promise<ApiResult<Definitions>> {
  return get<Definitions>("/definitions");
}

// A draft without its definitions, as the list of drafts gives it.
export type DraftSummary = DefinitionsDraftSummary;

// The drafts, each with its starting point.
export async function listDrafts(): Promise<ApiResult<DraftSummary[]>> {
  const answer = await get<DefinitionsDraftList>("/definitions/drafts");
  return answer.ok ? { ok: true, value: answer.value.items } : answer;
}

// One draft, or undefined when it no longer exists.
export async function getDraft(
  id: string,
): Promise<ApiResult<DefinitionsDraft | undefined>> {
  const answer = await get<DefinitionsDraft>(
    `/definitions/drafts/${encodeURIComponent(id)}`,
  );
  if (answer.ok) return answer;
  return answer.error.code === "NOT_FOUND"
    ? { ok: true, value: undefined }
    : answer;
}

// A new draft holding the definitions and assets of version `from`, the
// current one when omitted.
export async function createDraft(
  start: { name?: string; from?: number; empty?: boolean } = {},
): Promise<ApiResult<DefinitionsDraft>> {
  const body: { name?: string; from?: number; empty?: boolean } = {};
  if (start.name) body.name = start.name;
  if (start.empty) body.empty = true;
  else if (start.from !== undefined) body.from = start.from;
  return mutate<DefinitionsDraft>("POST", "/definitions/drafts", { body });
}

// Carry the draft's changes over the current published version. Conflicts
// refuse the update until `resolutions` settles each of them.
export async function rebaseDraft(
  id: string,
  etag: string,
  resolutions?: MergeResolution[],
): Promise<ApiResult<DefinitionsDraft>> {
  return mutate<DefinitionsDraft>(
    "POST",
    `/definitions/drafts/${encodeURIComponent(id)}:rebase`,
    { body: { etag, ...(resolutions ? { resolutions } : {}) } },
  );
}

// The conflicts an update refusal reports, if it reports any.
export function updateConflicts(error: ApiError): MergeConflict[] {
  return (error.details ?? []).flatMap((detail) => {
    const list = (detail as { conflicts?: unknown }).conflicts;
    return Array.isArray(list) ? (list as MergeConflict[]) : [];
  });
}

export async function saveDraft(
  id: string,
  contents: Definitions,
  etag: string,
): Promise<ApiResult<DefinitionsDraft>> {
  return mutate<DefinitionsDraft>(
    "PUT",
    `/definitions/drafts/${encodeURIComponent(id)}`,
    {
      body: { definitions: contents, etag },
    },
  );
}

// restoreDraftVersion replaces the draft named by etag with the definitions
// and assets of a published version, without publishing them.
export async function restoreDraftVersion(
  id: string,
  version: number,
  etag: string,
): Promise<ApiResult<DefinitionsDraft>> {
  return mutate<DefinitionsDraft>(
    "POST",
    `/definitions/drafts/${encodeURIComponent(id)}:restore`,
    { body: { version, etag } },
  );
}

// importDraftArchive uploads a definitions folder archive's assets, then saves its
// definitions in the draft version named by etag, without publishing them.
export async function importDraftArchive(
  id: string,
  archive: Blob,
  etag: string,
): Promise<ApiResult<DraftImport>> {
  return mutate<DraftImport>(
    "POST",
    `/definitions/drafts/${encodeURIComponent(id)}:import`,
    { query: { etag }, rawBody: archive },
  );
}

// checkDraft runs the checks of a publication on a draft, without publishing
// it, and says which roles the publication would change.
export async function checkDraft(id: string): Promise<ApiResult<DraftCheck>> {
  return mutate<DraftCheck>(
    "POST",
    `/definitions/drafts/${encodeURIComponent(id)}:validate`,
  );
}

// publishDraft publishes the draft read with etag and records a definitions
// version carrying its short name and the metadata, when there are any.
// A draft that did not start from the current version is refused unless
// `asIs` publishes its contents as they are.
export async function publishDraft(
  id: string,
  etag: string,
  metadata: Record<string, string> = {},
  asIs = false,
  name = "",
): Promise<ApiResult<void>> {
  const body = {
    ...(name ? { name } : {}),
    ...(Object.keys(metadata).length > 0 ? { metadata } : {}),
    ...(asIs ? { asIs: true } : {}),
  };
  return mutate<void>(
    "POST",
    `/definitions/drafts/${encodeURIComponent(id)}:publish`,
    {
      query: { etag },
      ...(Object.keys(body).length > 0 ? { body } : {}),
      responseFormat: "none",
    },
  );
}

// Published definitions versions, most recent first, without their contents.
export function definitionsVersions(
  page: PageRequest = {},
): Promise<ApiResult<DefinitionsVersionPage>> {
  return get<DefinitionsVersionPage>("/definitions/versions", {
    query: { limit: page.limit ?? 50, cursor: page.cursor },
  });
}

export function definitionsVersion(
  version: number,
): Promise<ApiResult<DefinitionsVersion>> {
  return get<DefinitionsVersion>(`/definitions/versions/${version}`);
}

// Signal that this tab works on a draft and what it shows.
export function signalDraftPresence(
  draft: string,
  tab: string,
  open?: string,
): Promise<ApiResult<void>> {
  return mutate<void>(
    "PUT",
    `/definitions/drafts/${encodeURIComponent(draft)}/presence`,
    {
      body: { tab, ...(open === undefined ? {} : { open }) },
      responseFormat: "none",
    },
  );
}

// The tabs working on a draft, by identity, the caller's included.
export function draftPresence(
  draft: string,
): Promise<ApiResult<DraftPresenceList>> {
  return get<DraftPresenceList>(
    `/definitions/drafts/${encodeURIComponent(draft)}/presence`,
  );
}

export async function discardDraft(id: string): Promise<ApiResult<void>> {
  return mutate<void>(
    "DELETE",
    `/definitions/drafts/${encodeURIComponent(id)}`,
    {
      responseFormat: "none",
    },
  );
}

export async function pauseWorkflow(
  workflow: string,
): Promise<ApiResult<void>> {
  return mutate<void>(
    "POST",
    `/workflows/${encodeURIComponent(workflow)}:pause`,
    {
      responseFormat: "none",
    },
  );
}

export async function resumeWorkflow(
  workflow: string,
): Promise<ApiResult<void>> {
  return mutate<void>(
    "POST",
    `/workflows/${encodeURIComponent(workflow)}:resume`,
    {
      responseFormat: "none",
    },
  );
}

export async function stopWorkflow(workflow: string): Promise<ApiResult<void>> {
  return mutate<void>(
    "POST",
    `/workflows/${encodeURIComponent(workflow)}:stop`,
    {
      responseFormat: "none",
    },
  );
}

export function hookDeliveryPage(
  result?: string,
  page: PageRequest = {},
  search?: string,
): Promise<ApiResult<TriggerCallList>> {
  return get<TriggerCallList>("/triggers/calls", {
    query: { result, search, limit: page.limit ?? 50, cursor: page.cursor },
  });
}

export async function listHookDeliveries(): Promise<ApiResult<TriggerCall[]>> {
  const answer = await get<TriggerCallList>("/triggers/calls", {
    query: { limit: pageSize },
  });
  return answer.ok ? { ok: true, value: answer.value.calls } : answer;
}

export async function hookDelivery(
  id: string,
): Promise<ApiResult<TriggerCall>> {
  return get<TriggerCall>(`/triggers/calls/${encodeURIComponent(id)}`);
}

export async function endpoints(): Promise<ApiResult<HookEndpoint[]>> {
  return collectPages<DefinitionsTriggersListOutputBody, HookEndpoint>(
    "/definitions/triggers",
    {},
    (response) => response.items,
  );
}

export async function accounts(
  kind: "users" | "serviceAccounts",
  after?: string,
  limit = 50,
  name?: string,
): Promise<ApiResult<Account[]>> {
  return get<Account[]>(`/iam/${kind}`, { query: { limit, after, name } });
}

export async function writeAccount(
  kind: "users" | "serviceAccounts",
  id: string,
  details: { name?: string; enabled?: boolean; password?: string },
  create = false,
): Promise<ApiResult<void>> {
  return mutate<void>(
    create ? "POST" : "PATCH",
    `/iam/${kind}/${encodeURIComponent(id)}`,
    {
      body: details,
      responseFormat: "none",
    },
  );
}

export async function setUserPassword(
  id: string,
  password: string,
): Promise<ApiResult<void>> {
  return mutate<void>(
    "POST",
    `/iam/users/${encodeURIComponent(id)}:resetPassword`,
    {
      body: { password },
      responseFormat: "none",
    },
  );
}

export async function deleteAccount(
  kind: "users" | "serviceAccounts",
  id: string,
): Promise<ApiResult<void>> {
  return mutate<void>("DELETE", `/iam/${kind}/${encodeURIComponent(id)}`, {
    responseFormat: "none",
  });
}

// Role and permission catalogs: builtin roles plus any custom ones, and the
// full permission list a role's permissions are picked from.
export async function roles(): Promise<ApiResult<RoleSummary[]>> {
  return get<RoleSummary[]>("/iam/roles");
}

export async function role(name: string): Promise<ApiResult<RoleDescriptor>> {
  return get<RoleDescriptor>(`/iam/roles/${encodeURIComponent(name)}`);
}

export async function putRole(
  name: string,
  permissions: string[],
  allowMissing: boolean,
): Promise<ApiResult<void>> {
  return mutate<void>("PUT", `/iam/roles/${encodeURIComponent(name)}`, {
    query: { allowMissing },
    responseFormat: "none",
    body: { permissions },
  });
}

export async function deleteRole(name: string): Promise<ApiResult<void>> {
  return mutate<void>("DELETE", `/iam/roles/${encodeURIComponent(name)}`, {
    responseFormat: "none",
  });
}

export async function permissions(): Promise<
  ApiResult<PermissionDescriptor[]>
> {
  return get<PermissionDescriptor[]>("/iam/permissions");
}

export interface BindingFilters {
  principal?: string;
  role?: string;
}

export async function bindings(
  filters: BindingFilters = {},
  after?: string,
  limit = 50,
): Promise<ApiResult<Binding[]>> {
  const answer = await get<{ items: Binding[]; next?: string }>(
    "/iam/bindings",
    {
      query: { principal: filters.principal, role: filters.role, after, limit },
    },
  );
  return answer.ok ? { ...answer, value: answer.value.items } : answer;
}

export function createBinding(
  principal: string,
  roles: Assignment[],
): Promise<ApiResult<void>> {
  return mutate<void>(
    "PUT",
    `/iam/bindings/principals/${encodeURIComponent(principal)}`,
    {
      query: { allowMissing: true },
      createOnly: true,
      body: { roles },
      responseFormat: "none",
    },
  );
}

export function putBinding(
  principal: string,
  roles: Assignment[],
  etag: string,
): Promise<ApiResult<void>> {
  return mutate<void>(
    "PUT",
    `/iam/bindings/principals/${encodeURIComponent(principal)}`,
    {
      etag,
      body: { roles },
      responseFormat: "none",
    },
  );
}

export function deleteBinding(principal: string): Promise<ApiResult<void>> {
  return mutate<void>(
    "DELETE",
    `/iam/bindings/principals/${encodeURIComponent(principal)}`,
    { responseFormat: "none" },
  );
}

// Trusted external identity federations and the roles their grants carry.
export async function federations(
  after?: string,
  limit = 50,
  name?: string,
): Promise<ApiResult<Federation[]>> {
  return get<Federation[]>("/federations", { query: { after, limit, name } });
}

// Every federation, for a name lookup or a select — not a list view, so it
// follows the cursor to the end rather than stopping at one server page.
export async function allFederations(): Promise<ApiResult<Federation[]>> {
  const result: Federation[] = [];
  let cursor: string | undefined;
  for (;;) {
    const page = await federations(cursor, pageSize);
    if (!page.ok) return page;
    result.push(...page.value);
    if (page.value.length < pageSize) return { ok: true, value: result };
    cursor = page.value.at(-1)?.id;
  }
}

export async function federation(id: string): Promise<ApiResult<Federation>> {
  return get<Federation>(`/federations/${encodeURIComponent(id)}`);
}

export async function createFederation(
  body: FederationBody,
): Promise<ApiResult<Federation>> {
  return mutate<Federation>("POST", "/federations", { body });
}

export async function putFederation(
  id: string,
  body: FederationBody,
): Promise<ApiResult<Federation>> {
  return mutate<Federation>("PUT", `/federations/${encodeURIComponent(id)}`, {
    body,
  });
}

export async function deleteFederation(id: string): Promise<ApiResult<void>> {
  return mutate<void>("DELETE", `/federations/${encodeURIComponent(id)}`, {
    responseFormat: "none",
  });
}

// Public key set for a service account's own key-issued tokens; display only.
export function serviceAccountJwksUrl(publicId: string): string {
  return `/api/v1/iam/serviceAccounts/${encodeURIComponent(publicId)}/jwks.json`;
}

export async function serviceAccountJwks(
  publicId: string,
): Promise<ApiResult<JwksOutputBody>> {
  return get<JwksOutputBody>(
    `/iam/serviceAccounts/${encodeURIComponent(publicId)}/jwks.json`,
  );
}

export async function sessions(
  kind: "users" | "serviceAccounts",
  id: string,
  after?: string,
  limit = 50,
): Promise<ApiResult<Session[]>> {
  return get<Session[]>(`/iam/${kind}/${encodeURIComponent(id)}/sessions`, {
    query: { limit, after },
  });
}

export async function revokeSession(
  kind: "users" | "serviceAccounts",
  id: string,
  session: string,
): Promise<ApiResult<void>> {
  return mutate<void>(
    "DELETE",
    `/iam/${kind}/${encodeURIComponent(id)}/sessions/${encodeURIComponent(session)}`,
    { responseFormat: "none" },
  );
}

export async function keys(
  id: string,
  after?: string,
  limit = 50,
): Promise<ApiResult<ServiceKey[]>> {
  return get<ServiceKey[]>(
    `/iam/serviceAccounts/${encodeURIComponent(id)}/keys`,
    {
      query: { limit, after },
    },
  );
}

export async function generateKey(id: string): Promise<ApiResult<string>> {
  const result = await mutate<{ credentials: unknown }>(
    "POST",
    `/iam/serviceAccounts/${encodeURIComponent(id)}/keys`,
    { body: { mode: "generate" } },
  );
  return result.ok
    ? { ok: true, value: JSON.stringify(result.value.credentials, null, 2) }
    : result;
}

export async function deleteKey(
  id: string,
  key: string,
): Promise<ApiResult<void>> {
  return mutate<void>(
    "DELETE",
    `/iam/serviceAccounts/${encodeURIComponent(id)}/keys/${encodeURIComponent(key)}`,
    { responseFormat: "none" },
  );
}

export async function signingKeys(
  after?: string,
  limit = 50,
): Promise<ApiResult<SigningKeyMetadata[]>> {
  return get<SigningKeyMetadata[]>("/signingKeys", {
    query: { limit, after },
  });
}

export async function rotateSigningKey(): Promise<
  ApiResult<SigningKeyMetadata>
> {
  return mutate<SigningKeyMetadata>("POST", "/signingKeys:rotate");
}

export async function deleteSigningKey(
  id: string,
  force = false,
): Promise<ApiResult<void>> {
  return mutate<void>("DELETE", `/signingKeys/${encodeURIComponent(id)}`, {
    query: { force: force ? true : undefined },
    responseFormat: "none",
  });
}

export async function secrets(
  after?: string,
  limit = 50,
  name?: string,
  order: "asc" | "desc" = "asc",
): Promise<ApiResult<SecretMetadata[]>> {
  return get<SecretMetadata[]>("/secrets", {
    query: { limit, after, name, order },
  });
}

export async function putSecret(
  key: string,
  value: string,
  allowMissing: boolean,
): Promise<ApiResult<void>> {
  return mutate<void>("PUT", `/secrets/${encodeURIComponent(key)}`, {
    query: { allowMissing },
    body: { value },
    responseFormat: "none",
  });
}

export async function deleteSecret(key: string): Promise<ApiResult<void>> {
  return mutate<void>("DELETE", `/secrets/${encodeURIComponent(key)}`, {
    responseFormat: "none",
  });
}

// Registry credentials authenticate image pulls. Listing returns hosts and
// accounts; no route returns a password.
export async function registries(
  after?: string,
  limit = 50,
  name?: string,
  order: "asc" | "desc" = "asc",
): Promise<ApiResult<RegistryMetadata[]>> {
  return get<RegistryMetadata[]>("/registries", {
    query: { limit, after, name, order },
  });
}

export async function putRegistry(
  host: string,
  username: string,
  password: string,
  allowMissing: boolean,
): Promise<ApiResult<void>> {
  return mutate<void>("PUT", `/registries/${encodeURIComponent(host)}`, {
    query: { allowMissing },
    body: { username, password },
    responseFormat: "none",
  });
}

export async function deleteRegistry(host: string): Promise<ApiResult<void>> {
  return mutate<void>("DELETE", `/registries/${encodeURIComponent(host)}`, {
    responseFormat: "none",
  });
}

export async function secretAudit(
  after?: string,
  limit = 50,
  filters: {
    resource?: string;
    actor?: string;
    operation?: string;
    order?: "asc" | "desc";
  } = {},
): Promise<ApiResult<SecretAudit[]>> {
  return get<SecretAudit[]>("/audits/secrets", {
    query: { limit, after, ...filters },
  });
}

export function elementPage(
  search?: string,
  page: PageRequest = {},
): Promise<ApiResult<ElementPage>> {
  return get<ElementPage>("/elements", {
    query: {
      search: search || undefined,
      limit: page.limit ?? 50,
      cursor: page.cursor,
    },
  });
}

export async function elements(
  search?: string,
): Promise<ApiResult<ElementSummary[]>> {
  const answer = await get<ElementPage>("/elements", {
    query: { search: search === "" ? undefined : search, limit: pageSize },
  });
  return answer.ok ? { ok: true, value: answer.value.items } : answer;
}

export async function stopRun(id: string): Promise<ApiResult<void>> {
  return mutate<void>("POST", `/runs/${encodeURIComponent(id)}:stop`, {
    responseFormat: "none",
  });
}

export async function pauseRun(id: string): Promise<ApiResult<void>> {
  return mutate<void>("POST", `/runs/${encodeURIComponent(id)}:pause`, {
    responseFormat: "none",
  });
}

export async function resumeRun(id: string): Promise<ApiResult<void>> {
  return mutate<void>("POST", `/runs/${encodeURIComponent(id)}:resume`, {
    responseFormat: "none",
  });
}

// An element typed as type/id. The server refuses a missing part.
export function parseElement(text: string): Element {
  const cut = text.indexOf("/");
  return cut < 0
    ? { type: text, id: "" }
    : { type: text.slice(0, cut), id: text.slice(cut + 1) };
}

export function startTrial(trial: NewTrial): Promise<ApiResult<Run>> {
  return mutate<Run>("POST", "/trials", { body: trial });
}

export async function startRun(
  starting: StartRunInput,
): Promise<ApiResult<Run>> {
  const element = parseElement(starting.element);
  return mutate<Run>("POST", "/runs", {
    body: {
      workflow: starting.workflow,
      element,
      ...(starting.name === undefined && starting.content === undefined
        ? {}
        : { event: { name: starting.name, content: starting.content } }),
    },
  });
}

export async function execution(
  run: string,
  id: string,
): Promise<ApiResult<Execution>> {
  return get<Execution>(
    `/runs/${encodeURIComponent(run)}/jobs/${encodeURIComponent(id)}`,
  );
}

export async function log(
  run: string,
  id: string,
  after?: number,
  signal?: AbortSignal,
): Promise<ApiResult<Log>> {
  return get<Log>(
    `/runs/${encodeURIComponent(run)}/jobs/${encodeURIComponent(id)}/logs`,
    { query: { after, limit: pageSize }, signal },
  );
}

const logPollIntervalMs = 1500;

export function followLogs(
  run: string,
  id: string,
  from: number,
  onRecords: (records: LogRecord[], closed: boolean) => void,
  onError?: (error: import("./http").ApiError) => void,
): () => void {
  let cursor = from;
  let stopped = false;
  let waiting: ReturnType<typeof setTimeout> | undefined;
  const controller = new AbortController();

  const poll = async (): Promise<void> => {
    const answer = await log(run, id, cursor, controller.signal);
    if (stopped) return;
    if (answer.ok) {
      cursor = answer.value.next;
      onRecords(
        answer.value.records,
        answer.value.closed && answer.value.records.length === 0,
      );
      if (answer.value.closed && answer.value.records.length === 0) return;
    }
    if (!answer.ok) {
      onError?.(answer.error);
      if (
        !["UNREACHABLE", "INTERNAL", "RATE_LIMITED"].includes(answer.error.code)
      )
        return;
    }
    if (stopped) return;
    waiting = setTimeout(
      () => void poll(),
      answer.ok && answer.value.records.length >= pageSize
        ? 0
        : logPollIntervalMs,
    );
  };

  waiting = setTimeout(() => void poll(), 0);
  return () => {
    stopped = true;
    controller.abort();
    if (waiting !== undefined) clearTimeout(waiting);
  };
}

export async function standby(): Promise<ApiResult<Status>> {
  return mutate<Status>("POST", "/project:standby", { body: { force: false } });
}

export async function resumeProject(): Promise<ApiResult<Status>> {
  return mutate<Status>("POST", "/project:resume");
}

// Starting a check answers while it runs; the page reads the report to follow it.
export async function startSelftest(): Promise<ApiResult<SelftestReport>> {
  return mutate<SelftestReport>("POST", "/project:selftest");
}

export async function selftest(): Promise<ApiResult<SelftestReport>> {
  return get<SelftestReport>("/project/selftest");
}

export async function settings(): Promise<ApiResult<Settings>> {
  return get<Settings>("/settings");
}

export async function changeSettings(
  changed: Patch,
): Promise<ApiResult<Settings>> {
  return mutate<Settings>("PATCH", "/settings", { body: changed });
}

export interface StatisticsInterval {
  from: string;
  to: string;
}

export async function statistics(
  window: string,
  workflow?: string,
  interval?: StatisticsInterval,
  include = { usage: true, jobs: true },
): Promise<ApiResult<Statistics>> {
  if (interval === undefined && !windows.includes(window)) {
    return {
      ok: false,
      error: {
        code: "INVALID_ARGUMENT",
        message: `want one of ${windows.join(", ")}, got ${window}`,
        args: { window },
      },
    };
  }
  const from = interval?.from ?? since(window);
  const to = interval?.to ?? new Date().toISOString();
  const filters = { from, to, workflow };

  const [runs, grouped, usage, byModel, byWorkflow] = await Promise.all([
    get<StatisticsPage>("/statistics/runs", {
      query: { ...filters, limit: pageSize },
    }),
    workflow !== undefined && !include.jobs
      ? undefined
      : stateStatistics(
          workflow === undefined ? "/statistics/runs" : "/statistics/jobs",
          { ...filters, groupBy: workflow === undefined ? "workflow" : "step" },
        ),
    include.usage ? usageStatistics(filters) : undefined,
    include.usage
      ? usageStatistics({ ...filters, groupBy: "model" })
      : undefined,
    include.usage
      ? usageStatistics({ ...filters, groupBy: "workflow" })
      : undefined,
  ]);
  if (!runs.ok) return runs;
  if (grouped && !grouped.ok) return grouped;
  if (usage && !usage.ok) return usage;
  if (byModel && !byModel.ok) return byModel;
  if (byWorkflow && !byWorkflow.ok) return byWorkflow;

  return {
    ok: true,
    value: {
      from,
      to,
      workflow,
      runs: runs.value.items,
      elementCount: runs.value.elementCount,
      perWorkflow: workflow === undefined ? grouped?.value : undefined,
      perStep: workflow === undefined ? undefined : grouped?.value,
      usage: usage?.value[0]?.usage ?? {
        counts: {},
        costs: {},
        lines: [],
        tokens: "0",
        unpricedTokens: "0",
      },
      byModel: byModel?.value ?? [],
      byWorkflow: byWorkflow?.value ?? [],
    },
  };
}

// The runs and the usage of each arm of an experiment, over the interval or
// the window. Without permission to read usage, `usage` is absent.
export interface ArmStatistics {
  runs: StateStatistic[];
  usage?: UsageGroup[];
}

export async function armStatistics(
  experiment: string,
  window: string,
  workflow?: string,
  interval?: StatisticsInterval,
  includeUsage = true,
): Promise<ApiResult<ArmStatistics>> {
  const filters = {
    from: interval?.from ?? since(window),
    to: interval?.to ?? new Date().toISOString(),
    workflow,
    groupBy: "arm",
    experiment,
  };
  const [runs, usage] = await Promise.all([
    stateStatistics("/statistics/runs", filters),
    includeUsage ? usageStatistics(filters) : undefined,
  ]);
  if (!runs.ok) return runs;
  if (usage && !usage.ok) return usage;
  return { ok: true, value: { runs: runs.value, usage: usage?.value } };
}

interface StatisticsFilters {
  from: string;
  to: string;
  workflow?: string;
  groupBy?: string;
  experiment?: string;
}

async function stateStatistics(
  path: string,
  filters: StatisticsFilters,
): Promise<ApiResult<StateStatistic[]>> {
  return collectPages<StatisticsPage, StateStatistic>(
    path,
    { ...filters },
    (response) => response.items,
  );
}

async function usageStatistics(
  filters: StatisticsFilters,
): Promise<ApiResult<UsageGroup[]>> {
  return collectPages<UsagePage, UsageGroup>(
    "/statistics/usage",
    { ...filters },
    (response) => response.items,
  );
}

export async function signIn(
  credentials: Credentials,
): Promise<ApiResult<Session>> {
  const answer = await mutate<Login>("POST", "/auth/login", {
    body: credentials,
  });
  if (!answer.ok) return answer;
  setCsrfToken(answer.value.csrf);
  return { ok: true, value: answer.value.session };
}

export async function signOut(): Promise<ApiResult<void>> {
  const result = await mutate<void>("POST", "/auth/logout", {
    responseFormat: "none",
  });
  if (result.ok) clearCsrfToken();
  return result;
}

// Every session the account holds ends with the password, this one included.
export async function changePassword(
  current: string,
  next: string,
): Promise<ApiResult<void>> {
  return mutate<void>("PUT", "/auth/password", {
    body: { current, next },
    responseFormat: "none",
  });
}

export async function identity(): Promise<ApiResult<Identity>> {
  const answer = await get<Principal>("/auth/me");
  if (!answer.ok) return answer;
  setCsrfToken(answer.value.csrf);
  return {
    ok: true,
    value: {
      id: answer.value.id ?? "",
      kind: answer.value.proof,
      roles: answer.value.roles,
      permissions: answer.value.permissions,
    },
  };
}

// Details and aggregates need every page. Global activity lists remain paged views.
export async function collectPages<P extends { next?: string }, T>(
  path: string,
  query: Record<string, string | number | string[] | undefined>,
  items: (response: P) => T[],
): Promise<ApiResult<T[]>> {
  const result: T[] = [];
  let cursor: string | undefined;
  do {
    const response: ApiResult<P> = await get<P>(path, {
      query: { ...query, limit: pageSize, cursor },
    });
    if (!response.ok) return response;
    result.push(...items(response.value));
    cursor = response.value.next;
  } while (cursor);
  return { ok: true, value: result };
}

export type { Command } from "./contract";

export interface WorkloadDiscovery {
  issuer: string;
  jwks_uri: string;
}

export async function workloadDiscovery(): Promise<
  ApiResult<WorkloadDiscovery>
> {
  try {
    const response = await fetch("/.well-known/openid-configuration", {
      credentials: "omit",
    });
    if (!response.ok)
      return {
        ok: false,
        error: {
          code: "UNREACHABLE",
          message: "Could not read identity discovery metadata.",
        },
      };
    return { ok: true, value: (await response.json()) as WorkloadDiscovery };
  } catch {
    return {
      ok: false,
      error: {
        code: "UNREACHABLE",
        message: "Could not read identity discovery metadata.",
      },
    };
  }
}

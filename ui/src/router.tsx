import { validRunOrigin } from "./shell/run-navigation";
import { DefinitionsEditorScope } from "./pages/definitions-actions";
import { ModelPrices } from "./pages/model-prices";
import { ErrorState } from "../../design-system/src/components/states";
import {
  currentLanguage,
  defineMessages,
  useMessages,
} from "../../design-system/src/i18n";
import { Variables } from "./pages/variables";
import { Files } from "./pages/files";
import type { FileLocation } from "./pages/files";
import { Knowledge } from "./pages/knowledge";
import { Memories } from "./pages/memories";
import type { KnowledgeCitation } from "./pages/knowledge-entry";
import { KnowledgeEntryPage } from "./pages/knowledge-entry";
import type { MemoryCitation } from "./pages/memory";
import { MemoryPage, NewMemory } from "./pages/memory";
import {
  knowledgeIndexOperation,
  type KnowledgeFilters,
  type KnowledgeLocation,
} from "./api/knowledge";
import {
  memoryIndexOperation,
  type MemoryFilters,
  type MemoryLocation,
} from "./api/memories";
import { decodeBase64Url } from "./api/base64url";
import { MySessions } from "./pages/sessions";
import { CliLogin } from "./pages/cli-login";
import { Workflows } from "./pages/workflows";
import { HookTriggers } from "./pages/hook-triggers";
import { DefinitionAssets } from "./pages/definition-assets";
import { DefinitionsInfo } from "./pages/definitions-info";
import { DefinitionsVariables } from "./pages/definitions-variables";
import { DefinitionsPrompts } from "./pages/definitions-prompts";
import { DefinitionsSource } from "./pages/definitions-source";
import {
  definitionsParam,
  readDraftParam,
  readVersionParam,
} from "./pages/definitions-versions";
import {
  createRootRoute,
  createRoute,
  createRouter,
  redirect,
  Outlet,
  useLocation,
} from "@tanstack/react-router";
import { useLayoutEffect } from "react";
import type { ReactElement } from "react";
import { Card } from "./parts/card";
import {
  Elements,
  readElementListSearch,
  type ElementListSearch,
} from "./pages/elements";
import {
  ElementPage,
  readElementTab,
  type ElementPageSearch,
} from "./pages/element";
import {
  Credentials,
  IAMRoles,
  IAMServiceAccounts,
  IAMUsers,
  SigningKeys,
  WorkloadIdentity,
} from "./pages/access-settings";
import { IAMAssignments } from "./pages/iam-assignments";
import { IAMFederations } from "./pages/iam-federations";
import { Administration } from "./pages/administration";
import type { AdminSection } from "./pages/administration";
import { Hooks } from "./pages/hooks";
import { Dashboard } from "./pages/dashboard";
import { readDashboardSelection } from "./pages/dashboard-period";
import { ExecutionPage } from "./pages/job";
import { RunList } from "./pages/runs";
import type { RunListSelection } from "./pages/runs";
import { RunPage } from "./pages/run";
import { SignIn, signInPath } from "./pages/sign-in";
import { Statistics } from "./pages/statistics";
import { readStatisticsInterval } from "./pages/statistics-period";
import type { RouteHeading } from "./shell/heading";
import type { OperationId } from "./api/contract";
import type { RouteAccess } from "./shell/permissions";
import { useHeading } from "./shell/heading";
import { Shell } from "./shell/shell";

// Normalize router-parsed scalar search values to strings.
function searchValue(value: unknown): string {
  if (typeof value === "string") {
    return value;
  }
  if (typeof value === "number" || typeof value === "boolean") {
    return String(value);
  }
  return "";
}

// Set the browser title for every route, including sign-in.
const root = createRootRoute({
  component: PageTitle,
  errorComponent: PageError,
  notFoundComponent: NotFound,
  staticData: {
    heading: () => messages[currentLanguage()].notAPage,
  } satisfies RouteHeading,
});

function PageTitle(): ReactElement {
  const title = useHeading();
  const { pathname } = useLocation();
  useLayoutEffect(() => {
    document.title = `ordos — ${title}`;
  }, [title]);
  return (
    <>
      <Outlet />
      {(pathname === signInPath || pathname === "/cli-login") && (
        <footer className="build-version">
          {import.meta.env.VITE_BUILD_VERSION ?? "dev"}
        </footer>
      )}
    </>
  );
}

const cliLogin = createRoute({
  getParentRoute: () => root,
  path: "/cli-login",
  component: CliLogin,
  staticData: {
    heading: () => messages[currentLanguage()].connectCli,
  } satisfies RouteHeading,
});

const signingIn = createRoute({
  getParentRoute: () => root,
  path: signInPath,
  component: SignIn,
  staticData: {
    heading: () => messages[currentLanguage()].signIn,
  } satisfies RouteHeading,
});

// The sign-in page is outside the application shell.
const framed = createRoute({
  getParentRoute: () => root,
  id: "framed",
  errorComponent: () => (
    <Shell>
      <PageError />
    </Shell>
  ),
  component: () => (
    <Shell>
      <Outlet />
    </Shell>
  ),
});

const mySessions = createRoute({
  getParentRoute: () => framed,
  path: "/sessions",
  component: MySessions,
  staticData: {
    access: "list-own-sessions",
    heading: () => messages[currentLanguage()].mySessions,
  } satisfies RouteHeading & RouteAccess,
});

const dashboard = createRoute({
  getParentRoute: () => framed,
  path: "/",
  component: () => <Dashboard selection={dashboard.useSearch()} />,
  // Store the period and workflow filter in the URL.
  validateSearch: readDashboardSelection,
  staticData: {
    access: "query-run-statistics",
    heading: () => messages[currentLanguage()].dashboard,
  } satisfies RouteHeading & RouteAccess,
});

const runs = createRoute({
  getParentRoute: () => framed,
  path: "/runs",
  component: () => <RunList filters={runs.useSearch()} />,
  // Store filters in the URL for navigation and sharing.
  validateSearch: (search: Record<string, unknown>): RunListSelection => ({
    q: searchValue(search.q) || undefined,
    sort:
      search.sort === "created" ||
      search.sort === "workflow" ||
      search.sort === "element" ||
      search.sort === "state"
        ? search.sort
        : undefined,
    order:
      search.order === "asc" || search.order === "desc"
        ? search.order
        : undefined,
    state: searchValue(search.state) || undefined,
    workflow: searchValue(search.workflow) || undefined,
    elementType: searchValue(search.elementType) || undefined,
    elementId: searchValue(search.elementId) || undefined,
  }),
  staticData: {
    access: "list-runs",
    heading: () => messages[currentLanguage()].runs,
  } satisfies RouteHeading & RouteAccess,
});

const oneRun = createRoute({
  getParentRoute: () => framed,
  path: "/runs/$run",
  component: () => {
    const { run } = oneRun.useParams();
    return <RunPage run={run} showResources={oneRun.useSearch().resources} />;
  },
  validateSearch: (
    search: Record<string, unknown>,
  ): RunListSelection & {
    resources?: boolean;
    from?: string;
    tab?: "jobs" | "resources";
  } => ({
    q: searchValue(search.q) || undefined,
    sort:
      search.sort === "created" ||
      search.sort === "workflow" ||
      search.sort === "element" ||
      search.sort === "state"
        ? search.sort
        : undefined,
    order:
      search.order === "asc" || search.order === "desc"
        ? search.order
        : undefined,
    state: searchValue(search.state) || undefined,
    workflow: searchValue(search.workflow) || undefined,
    elementType: searchValue(search.elementType) || undefined,
    elementId: searchValue(search.elementId) || undefined,
    from: validRunOrigin(search.from),
    tab:
      search.tab === "jobs" || search.tab === "resources"
        ? search.tab
        : undefined,
    resources:
      search.resources === true || search.resources === "true"
        ? true
        : undefined,
  }),
  // The run page updates its title after loading.
  staticData: {
    access: "read-run",
    heading: () => messages[currentLanguage()].run,
  } satisfies RouteHeading & RouteAccess,
});

const oneAttempt = createRoute({
  getParentRoute: () => framed,
  path: "/runs/$run/attempts/$attempt",
  validateSearch: (
    search: Record<string, unknown>,
  ): RunListSelection & {
    from?: string;
    resources?: boolean;
    tab?: "jobs" | "resources";
  } => ({
    from: validRunOrigin(search.from),
    tab:
      search.tab === "jobs" || search.tab === "resources"
        ? search.tab
        : undefined,
    resources:
      search.resources === true || search.resources === "true"
        ? true
        : undefined,
    q: searchValue(search.q) || undefined,
    sort:
      search.sort === "created" ||
      search.sort === "workflow" ||
      search.sort === "element" ||
      search.sort === "state"
        ? search.sort
        : undefined,
    order:
      search.order === "asc" || search.order === "desc"
        ? search.order
        : undefined,
    state: searchValue(search.state) || undefined,
    workflow: searchValue(search.workflow) || undefined,
    elementType: searchValue(search.elementType) || undefined,
    elementId: searchValue(search.elementId) || undefined,
  }),
  component: () => {
    const { run, attempt } = oneAttempt.useParams();
    // Reset local state when navigating to another attempt.
    return (
      <ExecutionPage key={`${run}/${attempt}`} run={run} attempt={attempt} />
    );
  },
  staticData: {
    access: "read-run-job",
    heading: () => messages[currentLanguage()].attempt,
  } satisfies RouteHeading & RouteAccess,
});

const statistics = createRoute({
  getParentRoute: () => framed,
  path: "/statistics",
  component: () => {
    const { window: period, workflow, from, to } = statistics.useSearch();
    return (
      <Statistics window={period} workflow={workflow} from={from} to={to} />
    );
  },
  // Store the reporting period and workflow filter in the URL.
  validateSearch: (
    search: Record<string, unknown>,
  ): { window: string; workflow: string; from?: string; to?: string } => ({
    window: searchValue(search.window),
    workflow: searchValue(search.workflow),
    ...readStatisticsInterval(search),
  }),
  staticData: {
    access: "query-run-statistics",
    heading: () => messages[currentLanguage()].statistics,
  } satisfies RouteHeading & RouteAccess,
});

// The two sides of a comparison: a draft (d:<id>), a version (v<n>) or
// nothing (none).
function comparedSides(search: Record<string, unknown>): {
  compare?: string;
  against?: string;
} {
  const side = (value: unknown) =>
    typeof value === "string" && /^(d:[\w-]+|v\d+|none)$/.test(value)
      ? value
      : undefined;
  const compare = side(search.compare);
  const against = side(search.against);
  return {
    ...(compare ? { compare } : {}),
    ...(against ? { against } : {}),
  };
}

// A definitions page reads a draft, a published version, or by default the
// current definitions, according to its address.
function definitionsAccess(current: OperationId): RouteAccess["access"] {
  return (search) =>
    readDraftParam(search.draft) !== undefined
      ? "read-definitions-draft"
      : typeof readVersionParam(search.version) === "number"
        ? "read-definitions-version"
        : current;
}

const workflows = createRoute({
  getParentRoute: () => framed,
  path: "/workflows",
  component: () => {
    const { workflow, changes, compare, against, ...search } =
      workflows.useSearch();
    return (
      <DefinitionsEditorScope>
        <Workflows
          key={JSON.stringify(definitionsParam(search))}
          workflow={workflow}
          version={definitionsParam(search)}
          changes={changes}
        />
      </DefinitionsEditorScope>
    );
  },
  // An empty workflow parameter lists the definitions. `draft` names a draft
  // and `version` a published version (`published` is the current one, also
  // shown without either); `changes` shows what the definitions shown change.
  validateSearch: (
    search: Record<string, unknown>,
  ): {
    workflow: string;
    draft?: string;
    version?: number | "published";
    changes?: boolean;
    compare?: string;
    against?: string;
  } => ({
    workflow: searchValue(search.workflow),
    draft: readDraftParam(search.draft),
    version: readVersionParam(search.version),
    changes: search.changes === true || search.changes === "true" || undefined,
    ...comparedSides(search),
  }),
  staticData: {
    access: definitionsAccess("list-definitions-workflows"),
    heading: () => messages[currentLanguage()].workflows,
  } satisfies RouteHeading & RouteAccess,
});

// Redirect old editor URLs to the shared workflows page.
const designing = createRoute({
  getParentRoute: () => framed,
  path: "/workflows/new",
  beforeLoad: () => {
    throw redirect({ to: "/workflows", search: { workflow: "new" } });
  },
});

const redesigning = createRoute({
  getParentRoute: () => framed,
  path: "/workflows/$workflow/edit",
  beforeLoad: ({ params }) => {
    throw redirect({ to: "/workflows", search: { workflow: params.workflow } });
  },
});

const received = createRoute({
  getParentRoute: () => framed,
  path: "/received",
  component: Hooks,
  staticData: {
    access: "list-trigger-calls",
    heading: () => messages[currentLanguage()].hooks,
  } satisfies RouteHeading & RouteAccess,
});

const elements = createRoute({
  getParentRoute: () => framed,
  path: "/elements",
  component: () => <Elements filters={elements.useSearch()} />,
  validateSearch: (search: Record<string, unknown>): ElementListSearch =>
    readElementListSearch(search),
  staticData: {
    access: "query-elements",
    heading: () => messages[currentLanguage()].elements,
  } satisfies RouteHeading & RouteAccess,
});

const oneElement = createRoute({
  getParentRoute: () => framed,
  path: "/elements/$type/$id",
  component: () => {
    const { type, id } = oneElement.useParams();
    return (
      <ElementPage element={{ type, id }} search={oneElement.useSearch()} />
    );
  },
  validateSearch: (search: Record<string, unknown>): ElementPageSearch => ({
    ...readElementListSearch(search),
    tab: readElementTab(search.tab),
  }),
  staticData: {
    access: "read-element",
    heading: () => messages[currentLanguage()].elements,
  } satisfies RouteHeading & RouteAccess,
});

const hookTriggers = createRoute({
  getParentRoute: () => framed,
  path: "/hook-triggers",
  component: () => {
    const { endpoint, changes, compare, against, ...search } =
      hookTriggers.useSearch();
    return (
      <DefinitionsEditorScope>
        <HookTriggers
          key={JSON.stringify(definitionsParam(search))}
          endpoint={endpoint}
          version={definitionsParam(search)}
          changes={changes}
        />
      </DefinitionsEditorScope>
    );
  },
  validateSearch: (
    search: Record<string, unknown>,
  ): {
    endpoint?: string;
    draft?: string;
    version?: number | "published";
    changes?: boolean;
    compare?: string;
    against?: string;
  } => ({
    endpoint: searchValue(search.endpoint) || undefined,
    draft: readDraftParam(search.draft),
    version: readVersionParam(search.version),
    changes: search.changes === true || search.changes === "true" || undefined,
    ...comparedSides(search),
  }),
  staticData: {
    access: definitionsAccess("list-definitions-triggers"),
    heading: () => messages[currentLanguage()].hookTriggers,
  } satisfies RouteHeading & RouteAccess,
});

// The information and the workflow variables of the definitions shown.
const definitionInfo = createRoute({
  getParentRoute: () => framed,
  path: "/definition-info",
  component: () => {
    const search = definitionInfo.useSearch();
    return (
      <DefinitionsEditorScope>
        <DefinitionsInfo version={definitionsParam(search)} />
      </DefinitionsEditorScope>
    );
  },
  validateSearch: (
    search: Record<string, unknown>,
  ): { draft?: string; version?: number | "published" } => ({
    draft: readDraftParam(search.draft),
    version: readVersionParam(search.version),
  }),
  staticData: {
    access: definitionsAccess("read-published-definitions"),
    heading: () => messages[currentLanguage()].definitionInfo,
  } satisfies RouteHeading & RouteAccess,
});

const definitionVariables = createRoute({
  getParentRoute: () => framed,
  path: "/definition-variables",
  component: () => {
    const search = definitionVariables.useSearch();
    return (
      <DefinitionsEditorScope>
        <DefinitionsVariables
          key={JSON.stringify(definitionsParam(search))}
          version={definitionsParam(search)}
        />
      </DefinitionsEditorScope>
    );
  },
  validateSearch: (
    search: Record<string, unknown>,
  ): { draft?: string; version?: number | "published" } => ({
    draft: readDraftParam(search.draft),
    version: readVersionParam(search.version),
  }),
  staticData: {
    access: definitionsAccess("read-published-definitions"),
    heading: () => messages[currentLanguage()].definitionVariables,
  } satisfies RouteHeading & RouteAccess,
});

const definitionPrompts = createRoute({
  getParentRoute: () => framed,
  path: "/definition-prompts",
  component: () => {
    const search = definitionPrompts.useSearch();
    return (
      <DefinitionsEditorScope>
        <DefinitionsPrompts
          key={JSON.stringify(definitionsParam(search))}
          version={definitionsParam(search)}
        />
      </DefinitionsEditorScope>
    );
  },
  validateSearch: (
    search: Record<string, unknown>,
  ): { draft?: string; version?: number | "published" } => ({
    draft: readDraftParam(search.draft),
    version: readVersionParam(search.version),
  }),
  staticData: {
    access: definitionsAccess("read-published-definitions"),
    heading: () => messages[currentLanguage()].definitionPrompts,
  } satisfies RouteHeading & RouteAccess,
});

// Every definition of the definitions shown as one YAML text.
const definitionSource = createRoute({
  getParentRoute: () => framed,
  path: "/definition-source",
  component: () => {
    const search = definitionSource.useSearch();
    return (
      <DefinitionsEditorScope>
        <DefinitionsSource
          key={JSON.stringify(definitionsParam(search))}
          version={definitionsParam(search)}
        />
      </DefinitionsEditorScope>
    );
  },
  validateSearch: (
    search: Record<string, unknown>,
  ): { draft?: string; version?: number | "published" } => ({
    draft: readDraftParam(search.draft),
    version: readVersionParam(search.version),
  }),
  staticData: {
    access: definitionsAccess("read-published-definitions"),
    heading: () => messages[currentLanguage()].definitionSource,
  } satisfies RouteHeading & RouteAccess,
});

const definitionAssets = createRoute({
  getParentRoute: () => framed,
  path: "/definition-assets",
  component: () => {
    const { prefix, ...search } = definitionAssets.useSearch();
    return (
      <DefinitionsEditorScope>
        <DefinitionAssets version={definitionsParam(search)} prefix={prefix} />
      </DefinitionsEditorScope>
    );
  },
  validateSearch: (
    search: Record<string, unknown>,
  ): {
    draft?: string;
    version?: number | "published";
    prefix?: string;
  } => ({
    draft: readDraftParam(search.draft),
    version: readVersionParam(search.version),
    prefix: searchValue(search.prefix) || undefined,
  }),
  staticData: {
    access: (search) =>
      readDraftParam(search.draft) !== undefined
        ? "list-draft-assets"
        : typeof readVersionParam(search.version) === "number"
          ? "list-version-assets"
          : {
              allOf: [
                "list-version-assets",
                "list-definitions-versions",
                "read-published-definitions",
              ],
            },
    heading: () => messages[currentLanguage()].definitionAssets,
  } satisfies RouteHeading & RouteAccess,
});

const files = createRoute({
  getParentRoute: () => framed,
  path: "/files",
  component: () => <Files location={files.useSearch()} />,
  validateSearch: (search: Record<string, unknown>): FileLocation => ({
    scope: ["project", "assets", "element", "run", "workflow"].includes(
      String(search.scope),
    )
      ? (String(search.scope) as FileLocation["scope"])
      : undefined,
    elementType: searchValue(search.elementType) || undefined,
    elementId: searchValue(search.elementId) || undefined,
    runId: searchValue(search.runId) || undefined,
    workflowId: searchValue(search.workflowId) || undefined,
    q: searchValue(search.q) || undefined,
    prefix: searchValue(search.prefix) || undefined,
    description: searchValue(search.description) || undefined,
    sort: searchValue(search.sort) === "size" ? "size" : undefined,
    order: searchValue(search.order) === "desc" ? "desc" : undefined,
  }),
  staticData: {
    access: (search) => {
      if (searchValue(search.q)) return "search-objects";
      if (search.scope === "assets") return "list-assets-objects";
      // The location picker can switch scopes or start a global search.
      return {
        anyOf: [
          "list-project-objects",
          "list-elements-objects",
          "list-runs-objects",
          "list-workflows-objects",
          "search-objects",
        ],
      };
    },
    heading: () => messages[currentLanguage()].objects,
  } satisfies RouteHeading & RouteAccess,
});

const knowledge = createRoute({
  getParentRoute: () => framed,
  path: "/knowledge",
  component: () => <Knowledge filters={knowledge.useSearch()} />,
  validateSearch: (search: Record<string, unknown>): KnowledgeFilters => ({
    ...listSearch(search),
    source: searchValue(search.source) || undefined,
  }),
  staticData: {
    heading: () => messages[currentLanguage()].knowledge,
  } satisfies RouteHeading,
});
const memories = createRoute({
  getParentRoute: () => framed,
  path: "/memories",
  component: () => <Memories filters={memories.useSearch()} />,
  validateSearch: (search: Record<string, unknown>): MemoryFilters =>
    listSearch(search),
  staticData: {
    heading: () => messages[currentLanguage()].memories,
  } satisfies RouteHeading,
});

// Knowledge and memories share these list filters.
// The knowledge route adds its source filter separately.
function listSearch(search: Record<string, unknown>): MemoryFilters {
  return {
    sort:
      search.sort === "updated" || search.sort === "title"
        ? search.sort
        : undefined,
    order:
      search.order === "asc" || search.order === "desc"
        ? search.order
        : undefined,
    ...locationSearch(search),
    state: searchValue(search.state) || "active",
    language: searchValue(search.language) || undefined,
    indexState: searchValue(search.indexState) || undefined,
    q: searchValue(search.q) || undefined,
    mode:
      search.mode === "text" || search.mode === "vector"
        ? search.mode
        : "hybrid",
  };
}

function locationSearch(search: Record<string, unknown>): KnowledgeLocation {
  return {
    scope:
      search.scope === "project" ||
      search.scope === "element" ||
      search.scope === "run" ||
      search.scope === "workflow"
        ? search.scope
        : undefined,
    elementType: searchValue(search.elementType) || undefined,
    elementId: searchValue(search.elementId) || undefined,
    runId: searchValue(search.runId) || undefined,
    workflowId: searchValue(search.workflowId) || undefined,
  };
}
const newMemory = createRoute({
  getParentRoute: () => framed,
  path: "/memories/new",
  component: () => <NewMemory location={newMemory.useSearch()} />,
  validateSearch: (search: Record<string, unknown>): MemoryLocation =>
    locationSearch(search),
  staticData: {
    heading: () => messages[currentLanguage()].newMemory,
  } satisfies RouteHeading,
});
// Knowledge entry keys use base64url path segments; the scope travels in query parameters.
const oneKnowledgeEntry = createRoute({
  getParentRoute: () => framed,
  path: "/knowledge/$key",
  component: () => (
    <KnowledgeEntryPage
      location={oneKnowledgeEntry.useSearch()}
      entryKey={decodeBase64Url(oneKnowledgeEntry.useParams().key)}
      citation={oneKnowledgeEntry.useSearch()}
    />
  ),
  validateSearch: (
    search: Record<string, unknown>,
  ): KnowledgeLocation & KnowledgeCitation => ({
    ...locationSearch(search),
    id: searchValue(search.id) || undefined,
    revision: searchValue(search.revision) || undefined,
    passage: searchValue(search.passage) || undefined,
  }),
  staticData: {
    heading: () => messages[currentLanguage()].knowledgeEntry,
  } satisfies RouteHeading,
});
const oneMemory = createRoute({
  getParentRoute: () => framed,
  path: "/memories/$key",
  component: () => (
    <MemoryPage
      location={oneMemory.useSearch()}
      memoryKey={decodeBase64Url(oneMemory.useParams().key)}
      citation={oneMemory.useSearch()}
    />
  ),
  validateSearch: (
    search: Record<string, unknown>,
  ): MemoryLocation & MemoryCitation => ({
    ...locationSearch(search),
    id: searchValue(search.id) || undefined,
    revision: searchValue(search.revision) || undefined,
    passage: searchValue(search.passage) || undefined,
  }),
  staticData: {
    heading: () => messages[currentLanguage()].memory,
  } satisfies RouteHeading,
});

const modelPrices = createRoute({
  getParentRoute: () => framed,
  path: "/model-prices",
  component: ModelPrices,
  staticData: {
    access: "list-models",
    heading: () => messages[currentLanguage()].modelPrices,
  } satisfies RouteHeading & RouteAccess,
});

const administration = createRoute({
  getParentRoute: () => framed,
  path: "/administration",
  component: () => (
    <Administration section={administration.useSearch().section} />
  ),
  validateSearch: (
    search: Record<string, unknown>,
  ): { section: AdminSection } => ({
    section:
      search.section === "execution" ||
      search.section === "access" ||
      search.section === "search-index"
        ? search.section
        : "overview",
  }),
  staticData: {
    access: (search) =>
      search.section === "search-index"
        ? {
            anyOf: [
              "read-settings",
              knowledgeIndexOperation,
              memoryIndexOperation,
            ],
          }
        : search.section === "execution"
          ? "read-settings"
          : search.section === "access"
            ? undefined
            : "read-project-status",
    heading: () => messages[currentLanguage()].administration,
  } satisfies RouteHeading & RouteAccess,
});

// The old ?section= URLs keep working, redirected to their child route.
const iam = createRoute({
  getParentRoute: () => framed,
  path: "/iam",
  validateSearch: (
    search: Record<string, unknown>,
  ): { section: "users" | "services" | "assignments" | "roles" } => ({
    section:
      search.section === "services" ||
      search.section === "assignments" ||
      search.section === "roles"
        ? search.section
        : "users",
  }),
  beforeLoad: ({ search }) => {
    const target =
      search.section === "services"
        ? "/iam/serviceAccounts"
        : search.section === "assignments"
          ? "/iam/assignments"
          : search.section === "roles"
            ? "/iam/roles"
            : "/iam/users";
    throw redirect({ to: target });
  },
});

const iamUsers = createRoute({
  getParentRoute: () => framed,
  path: "/iam/users",
  component: IAMUsers,
  staticData: {
    access: "list-users",
    heading: () => messages[currentLanguage()].users,
  } satisfies RouteHeading & RouteAccess,
});

const iamServiceAccounts = createRoute({
  getParentRoute: () => framed,
  path: "/iam/serviceAccounts",
  component: IAMServiceAccounts,
  staticData: {
    access: "list-service-accounts",
    heading: () => messages[currentLanguage()].serviceAccounts,
  } satisfies RouteHeading & RouteAccess,
});

const iamFederations = createRoute({
  getParentRoute: () => framed,
  path: "/iam/federations",
  component: IAMFederations,
  staticData: {
    access: "list-federations",
    heading: () => messages[currentLanguage()].federations,
  } satisfies RouteHeading & RouteAccess,
});

const iamAssignments = createRoute({
  getParentRoute: () => framed,
  path: "/iam/assignments",
  component: IAMAssignments,
  staticData: {
    access: "list-iam-bindings",
    heading: () => messages[currentLanguage()].iam,
  } satisfies RouteHeading & RouteAccess,
});

const iamRoles = createRoute({
  getParentRoute: () => framed,
  path: "/iam/roles",
  component: IAMRoles,
  staticData: {
    access: "list-roles",
    heading: () => messages[currentLanguage()].roles,
  } satisfies RouteHeading & RouteAccess,
});
const projectVariables = createRoute({
  getParentRoute: () => framed,
  path: "/variables",
  component: Variables,
  staticData: {
    access: "list-variables",
    heading: () => messages[currentLanguage()].variables,
  } satisfies RouteHeading & RouteAccess,
});
const credentials = createRoute({
  getParentRoute: () => framed,
  path: "/credentials",
  component: () => <Credentials section={credentials.useSearch().section} />,
  validateSearch: (
    search: Record<string, unknown>,
  ): { section: "secrets" | "audit" | "registries" } => ({
    section:
      search.section === "audit" || search.section === "registries"
        ? search.section
        : "secrets",
  }),
  staticData: {
    access: (search) =>
      search.section === "audit"
        ? "list-secret-audit"
        : search.section === "registries"
          ? "list-registries"
          : "list-secrets",
    heading: () => messages[currentLanguage()].credentials,
  } satisfies RouteHeading & RouteAccess,
});
const signingKeys = createRoute({
  getParentRoute: () => framed,
  path: "/signingKeys",
  component: () => (
    <>
      <WorkloadIdentity />
      <SigningKeys />
    </>
  ),
  staticData: {
    access: "list-signing-keys",
    heading: () => messages[currentLanguage()].signingKeys,
  } satisfies RouteHeading & RouteAccess,
});

function NotFound(): ReactElement {
  const { pathname } = useLocation();
  const text = useMessages(messages);
  return (
    <Shell>
      <Card>{text.noPage(pathname)}</Card>
    </Shell>
  );
}

const tree = root.addChildren([
  signingIn,
  cliLogin,
  framed.addChildren([
    mySessions,
    dashboard,
    runs,
    oneRun,
    oneAttempt,
    statistics,
    workflows,
    hookTriggers,
    definitionAssets,
    definitionInfo,
    definitionVariables,
    definitionPrompts,
    definitionSource,
    designing,
    redesigning,
    received,
    administration,
    modelPrices,
    iam,
    iamUsers,
    iamServiceAccounts,
    iamFederations,
    iamAssignments,
    iamRoles,
    projectVariables,
    credentials,
    signingKeys,
    elements,
    oneElement,
    files,
    knowledge,
    oneKnowledgeEntry,
    memories,
    newMemory,
    oneMemory,
  ]),
]);

// Restore scroll position when navigating back.
export const router = createRouter({
  routeTree: tree,
  scrollRestoration: true,
});

declare module "@tanstack/react-router" {
  interface Register {
    router: typeof router;
  }
}

function PageError(): ReactElement {
  const text = useMessages(messages);
  return (
    <ErrorState
      title={text.openFailed}
      description={<a href="/">{text.backToOverview}</a>}
      retryLabel={text.reload}
      onRetry={() => window.location.reload()}
    />
  );
}

const messages = defineMessages({
  en: {
    notAPage: "not a page",
    connectCli: "connect CLI",
    signIn: "sign in",
    mySessions: "my sessions",
    dashboard: "dashboard",
    runs: "runs",
    run: "a run",
    attempt: "an attempt",
    statistics: "statistics",
    workflows: "workflows",
    hooks: "hooks",
    elements: "elements",
    hookTriggers: "endpoints",
    definitionAssets: "assets of the definitions",
    definitionInfo: "information on the definitions",
    definitionVariables: "variables of the workflows",
    definitionPrompts: "project prompts",
    definitionSource: "all the definitions as YAML",
    objects: "Objects",
    knowledge: "knowledge",
    memories: "memories",
    newMemory: "new memory",
    knowledgeEntry: "knowledge entry",
    memory: "memory",
    modelPrices: "model prices",
    administration: "administration",
    users: "users",
    serviceAccounts: "service accounts",
    federations: "identity federations",
    iam: "IAM",
    roles: "roles",
    variables: "variables",
    credentials: "credentials",
    signingKeys: "signing keys",
    noPage: (path: string) => (
      <>
        ordos serves no page at <code>{path}</code>.
      </>
    ),
    openFailed: "Could not open this page",
    backToOverview: "Back to overview",
    reload: "Reload page",
  },
  fr: {
    notAPage: "page introuvable",
    connectCli: "connecter la CLI",
    signIn: "connexion",
    mySessions: "mes sessions",
    dashboard: "tableau de bord",
    runs: "runs",
    run: "un run",
    attempt: "une tentative",
    statistics: "statistiques",
    workflows: "workflows",
    hooks: "hooks",
    elements: "éléments",
    hookTriggers: "endpoints",
    definitionAssets: "assets des définitions",
    definitionInfo: "informations sur les définitions",
    definitionVariables: "variables des workflows",
    definitionPrompts: "prompts du projet",
    definitionSource: "toutes les définitions en YAML",
    objects: "Objets",
    knowledge: "connaissances",
    memories: "mémoires",
    newMemory: "nouvelle mémoire",
    knowledgeEntry: "entrée de connaissance",
    memory: "mémoire",
    modelPrices: "prix des modèles",
    administration: "administration",
    users: "utilisateurs",
    serviceAccounts: "comptes de service",
    federations: "fédérations d'identité",
    iam: "IAM",
    roles: "rôles",
    variables: "variables",
    credentials: "identifiants",
    signingKeys: "clés de signature",
    noPage: (path) => (
      <>
        ordos ne propose aucune page à l'adresse <code>{path}</code>.
      </>
    ),
    openFailed: "Impossible d'ouvrir cette page",
    backToOverview: "Retour à la synthèse",
    reload: "Recharger la page",
  },
});

import { useAllowed } from "../shell/permissions";
import { RunPipeline, useRunClock } from "../parts/run-pipeline";
import { isRunTerminal } from "../api/run-summary";
import { Expand } from "../../../design-system/src/components/icons";
import {
  Table,
  type Column,
  type Sort,
} from "../../../design-system/src/components/Table";
import {
  DisplayMenu,
  type Density,
} from "../../../design-system/src/components/DisplayMenu";
import { useRunNavigationSearch } from "../shell/run-navigation";
import { useState, useRef, useEffect } from "react";
import { useQueryClient } from "@tanstack/react-query";
import type { ReactElement } from "react";
import { Link, useNavigate } from "@tanstack/react-router";
import { listDrafts, listWorkflows, runPage } from "../api/api";
import { draftLabel } from "./definitions-drafts";
import { trialPart } from "./trial-facts";
import {
  useWorkflowNames,
  workflowChoice,
  workflowTitle,
} from "../shell/workflow-names";
import type { RunFilters, Run } from "../api/api";
import {
  formatDuration,
  formatDateTime,
  formatMinute,
  formatElement,
  elapsedSeconds,
} from "../format";
import { Note } from "../parts/note";
import { errorMessage } from "../api/errors";
import { Pill, stateName } from "../parts/pill";
import { useApiQuery } from "../shell/queries";
import "./runs.css";
import { Pagination, usePageCursor } from "../parts/pagination";
import { FilterTags } from "../parts/filter-tags";
import type { FilterFieldOption, FilterTag } from "../parts/filter-tags";
import { StartRunDialog } from "../shell/starting";
import { PageActions } from "../shell/actions";
import { RunPage } from "./run";
import { Button } from "../../../design-system/src/components/Button";
import {
  Preview,
  PreviewLayout,
  usePreviewFits,
} from "../../../design-system/src/components/Preview";
import {
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";

// Keep the active filter in the URL.
export interface RunListSelection {
  state?: string;
  workflow?: string;
  elementType?: string;
  elementId?: string;
  q?: string;
  sort?: "created" | "workflow" | "state" | "element";
  order?: "asc" | "desc";
  // The draft that trials run.
  draft?: string;
}

const states = [
  "failed",
  "running",
  "queued",
  "paused",
  "succeeded",
  "cancelled",
] as const;

// One element/id tag, split back into the two query parameters the server
// filters on together (RunFilters.element).
function elementTagValue(filters: RunListSelection): string | undefined {
  return filters.elementType && filters.elementId
    ? `${filters.elementType}/${filters.elementId}`
    : undefined;
}

function tagsFromFilters(filters: RunListSelection): FilterTag[] {
  const tags: FilterTag[] = [];
  if (filters.q) tags.push({ field: "text", value: filters.q });
  if (filters.state) tags.push({ field: "state", value: filters.state });
  if (filters.workflow)
    tags.push({ field: "workflow", value: filters.workflow });
  const element = elementTagValue(filters);
  if (element) tags.push({ field: "element", value: element });
  if (filters.draft) tags.push({ field: "draft", value: filters.draft });
  return tags;
}

function filtersFromTags(tags: FilterTag[]): RunListSelection {
  const element = tags.find((tag) => tag.field === "element")?.value;
  const parts = element?.split("/");
  const valid = parts?.length === 2 && parts[0] !== "" && parts[1] !== "";
  return {
    q: tags.find((tag) => tag.field === "text")?.value,
    state: tags.find((tag) => tag.field === "state")?.value,
    workflow: tags.find((tag) => tag.field === "workflow")?.value,
    elementType: valid ? parts![0] : undefined,
    elementId: valid ? parts![1] : undefined,
    draft: tags.find((tag) => tag.field === "draft")?.value,
  };
}

// The runs of the published workflows, or the trials of drafts.
export function RunList({
  filters,
  trials = false,
}: {
  filters: RunListSelection;
  trials?: boolean;
}): ReactElement {
  const text = useMessages(messages);
  const words = useMessages(trials ? trialWords : runWords);
  const list = trials ? "/trials" : "/runs";
  const navigate = useNavigate();
  const runSearch = useRunNavigationSearch();
  const cache = useQueryClient();
  const can = useAllowed(trials);
  const canRead = can("read-run");
  const [starting, setStarting] = useState(false);
  const [visibleColumns, setVisibleColumns] = useState(
    trials
      ? ["element", "workflow", "draft", "state", "pipeline", "created"]
      : [
          "id",
          "element",
          "workflow",
          "state",
          "pipeline",
          "created",
          "duration",
        ],
  );
  const [density, setDensity] = useState<Density>("comfortable");
  const sort: Sort = {
    field: filters.sort ?? "created",
    direction: filters.order ?? "desc",
  };
  const changeSort = (next: Sort) =>
    void navigate({
      to: list,
      search: {
        ...filters,
        sort: next.field as RunListSelection["sort"],
        order: next.direction,
      },
    });
  const position = usePageCursor(JSON.stringify(filters), 50, list);
  const [preview, setPreview] = useState<string>();
  const {
    ref: collection,
    width: availableWidth,
    fits: canPreview,
  } = usePreviewFits({ minListWidth: 640, minPanelWidth: 360 });
  const returnFocus = useRef<HTMLElement | null>(null);
  function closePreview(): void {
    setPreview(undefined);
    returnFocus.current?.focus();
  }
  useEffect(() => {
    if (!preview || !canRead) return;
    if (!canPreview) {
      void navigate({
        to: "/runs/$run",
        params: { run: preview },
        search: runSearch,
      });
      return;
    }
    const escape = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        event.preventDefault();
        closePreview();
      }
    };
    window.addEventListener("keydown", escape);
    return () => window.removeEventListener("keydown", escape);
  }, [preview, canRead, canPreview, navigate, runSearch]);
  const scope = JSON.stringify([filters, position.cursor, position.limit]);
  useEffect(() => setPreview(undefined), [scope]);
  // Load workflow names for the filters.
  const workflowQuery = useApiQuery(
    ["published-workflows"],
    listWorkflows,
    () => false,
    !can("list-definitions-workflows"),
  );
  const workflowIds = (
    workflowQuery !== undefined && workflowQuery.ok ? workflowQuery.value : []
  ).map((one) => one.id);
  const names = useWorkflowNames();
  const draftQuery = useApiQuery(
    ["drafts"],
    listDrafts,
    () => false,
    !trials || !can("list-definitions-drafts"),
  );
  const drafts = new Map(
    (draftQuery?.ok ? draftQuery.value : []).map((one) => [
      one.id,
      draftLabel(one),
    ]),
  );
  const answer = useApiQuery(
    [
      "run-page",
      list,
      filters.draft,
      filters.state,
      filters.workflow,
      filters.elementType,
      filters.elementId,
      filters.q,
      filters.sort,
      filters.order,
      position.cursor,
      position.limit,
    ],
    () =>
      runPage(
        {
          ...runFilters(filters),
          trials,
          sort: filters.sort ?? "created",
          order: filters.order ?? "desc",
        },
        {
          cursor: position.cursor,
          limit: position.limit,
        },
      ),
    () => position.page === 1,
  );
  const runs = answer?.ok ? answer.value.runs : [];
  useRunClock(runs.some((run) => !isRunTerminal(run)));

  const filterFields: FilterFieldOption[] = [
    {
      key: "text",
      label: text.text,
      default: true,
      placeholder: words.search,
    },
    {
      key: "state",
      label: text.state,
      options: states.map((state) => ({ value: state, label: stateName(state) })),
    },
    {
      key: "workflow",
      label: "Workflow",
      options: workflowIds.map((workflow) => ({
        value: workflow,
        label: workflowChoice(workflow, names),
      })),
    },
    {
      key: "element",
      label: text.element,
      placeholder: text.elementPlaceholder,
    },
    ...(trials
      ? [
          {
            key: "draft",
            label: text.draft,
            options: [...drafts].map(([value, label]) => ({ value, label })),
          },
        ]
      : []),
  ];

  const columns: Column<Run>[] = [
    {
      key: "id",
      header: words.id,
      width: "180px",
      secondary: true,
      cell: (run) => canRead ? (
        <Link
          className="run-id"
          to="/runs/$run"
          params={{ run: run.id }}
          search={runSearch}
          title={run.id}
        >
          {run.id}
        </Link>
      ) : <span className="run-id">{run.id}</span>,
    },
    {
      key: "element",
      header: text.element,
      sortable: true,
      width: "220px",
      cell: (run) => (
        <span
          className="run-cell run-element"
          title={formatElement(run.element)}
        >
          {formatElement(run.element)}
        </span>
      ),
    },
    {
      key: "workflow",
      header: "Workflow",
      sortable: true,
      width: "200px",
      cell: (run) => {
        const label = (
          <>
            {workflowTitle(run.workflow.id, names)}
            {run.trial && (run.trial.job ?? run.trial.step) && (
              <small className="run-part">{trialPart(run.trial)}</small>
            )}
          </>
        );
        return canRead ? (
          <Link className="run-cell run-workflow" to="/runs/$run"
            params={{ run: run.id }} search={runSearch} title={run.workflow.id}>
            {label}
          </Link>
        ) : (
          <span className="run-cell run-workflow" title={run.workflow.id}>{label}</span>
        );
      },
    },
    ...(trials
      ? [
          {
            key: "draft",
            header: text.draft,
            width: "140px",
            secondary: true,
            cell: ({ trial }: Run) =>
              trial && (
                <span className="run-cell" title={trial.draft}>
                  {drafts.get(trial.draft) ??
                    (draftQuery?.ok ? text.deletedDraft : trial.draft)}
                </span>
              ),
          },
        ]
      : []),
    {
      key: "state",
      header: text.state,
      sortable: true,
      width: "120px",
      cell: (run) => <Pill state={run.state} />,
    },
    {
      key: "pipeline",
      header: "Pipeline",
      width: "120px",
      cell: (run) => (
        <RunPipeline
          steps={run.pipeline ?? []}
          current={run.step}
          terminal={isRunTerminal(run)}
        />
      ),
    },
    {
      key: "created",
      header: text.started,
      width: "170px",
      secondary: true,
      cell: (run) =>
        run.startedAt ? (
          <time dateTime={run.startedAt} title={formatDateTime(run.startedAt)}>
            {startedAt(run.startedAt)}
          </time>
        ) : (
          "—"
        ),
    },
    {
      key: "duration",
      header: text.duration,
      width: "100px",
      secondary: true,
      cell: (run) => {
        const elapsed = elapsedSeconds(run.startedAt, run.endedAt);
        return elapsed === undefined ? "—" : formatDuration(elapsed);
      },
    },
  ];

  return (
    <div className="runs-page">
      <PageActions>
        {!trials && can("start-run") && (
          <Button
            variant="quiet"
            icon={<span aria-hidden="true">+</span>}
            onClick={() => setStarting(true)}
          >
            {text.startRun}
          </Button>
        )}
      </PageActions>
      <PreviewLayout className="runs-layout" ref={collection}>
        <div className="runs-collection">
          <FilterTags
            fields={filterFields}
            tags={tagsFromFilters(filters)}
            onChange={(tags) =>
              void navigate({
                to: list,
                search: {
                  ...filtersFromTags(tags),
                  sort: filters.sort,
                  order: filters.order,
                },
              })
            }
            label={words.filters}
            trailing={
              <DisplayMenu
                columns={columns.map((column) => ({
                  key: column.key,
                  label: String(column.header),
                  fixed: column.key === "element",
                }))}
                visibleColumns={visibleColumns}
                onVisibleColumnsChange={setVisibleColumns}
                density={density}
                onDensityChange={setDensity}
                sort={sort}
                sortOptions={[
                  { field: "created", label: text.created },
                  { field: "workflow", label: "Workflow" },
                  { field: "state", label: text.state },
                ]}
                onSortChange={changeSort}
              />
            }
          />

          {workflowQuery !== undefined && !workflowQuery.ok && (
            <Note error>{errorMessage(workflowQuery.error)}</Note>
          )}
          {answer === undefined && <Note>{words.loading}</Note>}
          {answer !== undefined && !answer.ok && (
            <div>
              <Note error>{errorMessage(answer.error)}</Note>
              <Button
                onClick={() =>
                  void cache.invalidateQueries({ queryKey: ["run-page"] })
                }
              >
                {text.retry}
              </Button>
            </div>
          )}
          {answer?.ok && (
            <div className="runs-table">
              <Table
                caption={words.caption}
                appearance="cards"
                rows={runs}
                rowKey={(run) => run.id}
                columns={columns.filter((column) =>
                  visibleColumns.includes(column.key),
                )}
                sort={sort}
                onSortChange={changeSort}
                density={density}
                isRowSelected={(run) => preview === run.id}
                onRowActivate={!canRead ? undefined : (run, row) => {
                  returnFocus.current =
                    row.querySelector<HTMLAnchorElement>(".run-card__view");
                  if (!canPreview)
                    void navigate({
                      to: "/runs/$run",
                      params: { run: run.id },
                      search: runSearch,
                    });
                  else setPreview(preview === run.id ? undefined : run.id);
                }}
                rowActions={!canRead ? undefined : (run) => (
                  <Link
                    className="run-card__view ds-button ds-button--quiet"
                    aria-label={text.view}
                    title={text.openFullPage}
                    to="/runs/$run"
                    params={{ run: run.id }}
                    search={runSearch}
                  >
                    <Expand />
                  </Link>
                )}
                empty={
                  filters.q || tagsFromFilters(filters).length
                    ? words.noMatch
                    : words.none
                }
              />
            </div>
          )}
          <Pagination
            label={words.pages}
            rowCount={answer?.ok ? runs.length : undefined}
            position={position}
            next={answer?.ok ? answer.value.next : undefined}
          />
        </div>
        {preview && canRead && (
          <Preview
            title={words.preview}
            defaultWidth={480}
            minWidth={360}
            onClose={closePreview}
            maxWidth={Math.max(360, availableWidth - 640)}
            fullPage={
              <Link
                to="/runs/$run"
                params={{ run: preview }}
                search={runSearch}
                aria-label={text.openFullPage}
              >
                <Expand />
              </Link>
            }
            onPrevious={
              runs.findIndex((run) => run.id === preview) > 0
                ? () =>
                    setPreview(
                      runs[runs.findIndex((run) => run.id === preview) - 1].id,
                    )
                : undefined
            }
            onNext={
              runs.findIndex((run) => run.id === preview) >= 0 &&
              runs.findIndex((run) => run.id === preview) < runs.length - 1
                ? () =>
                    setPreview(
                      runs[runs.findIndex((run) => run.id === preview) + 1].id,
                    )
                : undefined
            }
          >
            <RunPage run={preview} preview />
          </Preview>
        )}
      </PreviewLayout>
      {starting && can("start-run") && (
        <StartRunDialog close={() => setStarting(false)} />
      )}
    </div>
  );
}

// Runs of the day carry their clock time; older ones carry their date.
function startedAt(at: string): string {
  const when = new Date(at);
  if (Number.isNaN(when.getTime())) return "—";
  return when.toDateString() === new Date().toDateString()
    ? formatMinute(at)
    : formatDateTime(at);
}

export function runFilters(filters: RunListSelection): RunFilters {
  const state = states.find((state) => state === filters.state);
  const element =
    filters.elementType && filters.elementId
      ? { type: filters.elementType, id: filters.elementId }
      : undefined;
  return {
    ...(state ? { state } : {}),
    ...(filters.q ? { q: filters.q } : {}),
    ...(filters.sort ? { sort: filters.sort } : {}),
    ...(filters.order ? { order: filters.order } : {}),
    ...(filters.workflow ? { workflow: filters.workflow } : {}),
    ...(element ? { element } : {}),
    ...(filters.draft ? { draft: filters.draft } : {}),
  };
}

const messages = defineMessages({
  en: {
    text: "Text",
    state: "State",
    element: "Element",
    elementPlaceholder: "type/identifier",
    draft: "Draft",
    deletedDraft: "Deleted draft",
    started: "Started",
    duration: "Duration",
    startRun: "Start a run",
    created: "Created",
    retry: "Retry",
    view: "View",
    openFullPage: "Open full page",
  },
  fr: {
    text: "Texte",
    state: "État",
    element: "Élément",
    elementPlaceholder: "type/identifiant",
    draft: "Brouillon",
    deletedDraft: "Brouillon supprimé",
    started: "Début",
    duration: "Durée",
    startRun: "Démarrer un run",
    created: "Création",
    retry: "Réessayer",
    view: "Afficher",
    openFullPage: "Ouvrir en pleine page",
  },
});

const runWords = defineMessages({
  en: {
    caption: "Runs",
    id: "Run ID",
    filters: "Run filters",
    search: "Search element or run ID, workflow…",
    loading: "Loading runs…",
    noMatch: "No runs match this search.",
    none: "No runs yet.",
    pages: "Run pages",
    preview: "Run preview",
  },
  fr: {
    caption: "Runs",
    id: "ID du run",
    filters: "Filtres des runs",
    search: "Rechercher un élément, un ID de run, un workflow…",
    loading: "Chargement des runs…",
    noMatch: "Aucun run ne correspond à cette recherche.",
    none: "Aucun run pour l'instant.",
    pages: "Pages des runs",
    preview: "Aperçu du run",
  },
});

const trialWords = defineMessages({
  en: {
    caption: "Trials",
    id: "Trial ID",
    filters: "Trial filters",
    search: "Search element or trial ID, workflow…",
    loading: "Loading trials…",
    noMatch: "No trials match this search.",
    none: "No trials yet. Open a draft of the definitions and choose Try.",
    pages: "Trial pages",
    preview: "Trial preview",
  },
  fr: {
    caption: "Essais",
    id: "ID de l'essai",
    filters: "Filtres des essais",
    search: "Rechercher un élément, un ID d'essai, un workflow…",
    loading: "Chargement des essais…",
    noMatch: "Aucun essai ne correspond à cette recherche.",
    none: "Aucun essai pour l'instant. Ouvrez un brouillon des définitions et choisissez Essayer.",
    pages: "Pages des essais",
    preview: "Aperçu de l'essai",
  },
});

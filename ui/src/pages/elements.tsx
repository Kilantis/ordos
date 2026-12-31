import { useEffect, type ReactElement } from "react";
import { Link, useNavigate } from "@tanstack/react-router";
import { Status } from "../../../design-system/src/components/Status";
import {
  Table,
  type Column,
} from "../../../design-system/src/components/Table";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import { errorMessage } from "../api/errors";
import {
  elementRows,
  type ElementRow,
  type ElementStatus,
} from "../api/element-page";
import { formatMoney, formatRelative } from "../format";
import { FilterTags, type FilterTag } from "../parts/filter-tags";
import { Note } from "../parts/note";
import { Pagination, usePageCursor } from "../parts/pagination";
import { useAllowed } from "../shell/permissions";
import { useApiQuery } from "../shell/queries";
import "./elements.css";

export interface ElementListSearch {
  q?: string;
  status?: ElementStatus | "all";
  type?: string;
  // An old /elements?element=type/id link, redirected to the element page.
  element?: string;
}

function text(value: unknown): string | undefined {
  return typeof value === "string" && value !== "" ? value : undefined;
}

export function readElementListSearch(
  search: Record<string, unknown>,
): ElementListSearch {
  const status = search.status;
  return {
    q: text(search.q),
    status:
      status === "open" || status === "closed" || status === "all"
        ? status
        : undefined,
    type: text(search.type),
    element: text(search.element),
  };
}

// The list keeps its filters in the URL; the element page carries them back.
export function listSearch(search: ElementListSearch): ElementListSearch {
  return { q: search.q, status: search.status, type: search.type };
}

export function Elements({
  filters,
}: {
  filters: ElementListSearch;
}): ReactElement {
  const text = useMessages(messages);
  const navigate = useNavigate();
  const canRead = useAllowed()("read-element");
  const legacy = canRead ? parseElement(filters.element ?? "") : undefined;
  useEffect(() => {
    if (legacy)
      void navigate({
        to: "/elements/$type/$id",
        params: legacy,
        search: {},
        replace: true,
      });
  }, [legacy?.type, legacy?.id]);

  const status = filters.status ?? "open";
  const signature = JSON.stringify([filters.q, status, filters.type]);
  const position = usePageCursor(signature, 50, "elements");
  const answer = useApiQuery(
    [
      "element-rows",
      filters.q,
      status,
      filters.type,
      position.cursor,
      position.limit,
    ],
    () =>
      elementRows(
        { q: filters.q, status, type: filters.type },
        { cursor: position.cursor, limit: position.limit },
      ),
    (result) =>
      result.ok && result.value.items.some((one) => one.active.length > 0),
  );
  const rows = answer?.ok ? answer.value.items : [];

  const tags: FilterTag[] = [
    ...(filters.q ? [{ field: "name", value: filters.q }] : []),
    ...(status !== "open" ? [{ field: "status", value: status }] : []),
    ...(filters.type ? [{ field: "type", value: filters.type }] : []),
  ];
  function setTags(next: FilterTag[]): void {
    const value = (field: string) =>
      [...next].reverse().find((tag) => tag.field === field)?.value;
    const chosen = value("status");
    void navigate({
      to: "/elements",
      search: {
        q: value("name"),
        status: chosen === "closed" || chosen === "all" ? chosen : undefined,
        type: value("type"),
      },
      replace: true,
    });
  }
  const back = listSearch({ ...filters, status: filters.status });

  const columns: Column<ElementRow>[] = [
    {
      key: "element",
      header: text.element,
      cell: (row) => (
        <span className="elist__identity">
          {canRead ? (
            <Link
              className="elist__title"
              to="/elements/$type/$id"
              params={{ type: row.type, id: row.id }}
              search={back}
            >
              {row.title ?? `${row.type}/${row.id}`}
            </Link>
          ) : (
            <span className="elist__title">
              {row.title ?? `${row.type}/${row.id}`}
            </span>
          )}
          {row.title && (
            <span className="elist__id">
              {row.type}/{row.id}
            </span>
          )}
        </span>
      ),
    },
    {
      key: "activity",
      header: text.running,
      cell: (row) => <Activity row={row} />,
      secondary: true,
    },
    {
      key: "awaiting",
      header: text.awaiting,
      width: "120px",
      cell: (row) =>
        row.awaitingPerson > 0 ? (
          <span title={text.awaitingCount(row.awaitingPerson)}>
            <Status tone="waiting">{String(row.awaitingPerson)}</Status>
          </span>
        ) : (
          <span className="elist__none">—</span>
        ),
    },
    ...(status === "open"
      ? []
      : [
          {
            key: "status",
            header: text.status,
            width: "96px",
            cell: (row: ElementRow) => (
              <span className={`elist__status elist__status--${row.status}`}>
                {row.status === "open" ? text.open : text.closed}
              </span>
            ),
            secondary: true,
          },
        ]),
    {
      key: "cost",
      header: text.cost,
      align: "end",
      width: "110px",
      cell: (row) => (
        <span className="elist__nowrap">
          {Object.keys(row.costs).length ? formatMoney(row.costs) : "—"}
        </span>
      ),
      secondary: true,
    },
    {
      key: "last",
      header: text.lastActivity,
      align: "end",
      width: "150px",
      cell: (row) => (
        <time dateTime={row.lastActivityAt} className="elist__when">
          {formatRelative(row.lastActivityAt)}
        </time>
      ),
    },
  ];

  return (
    <div className="elist">
      <div className="elist__filters">
        <FilterTags
          label={text.filters}
          fields={[
            {
              key: "name",
              label: text.name,
              default: true,
              placeholder: text.searchElements,
            },
            {
              key: "status",
              label: text.status,
              options: [
                { value: "open", label: text.open },
                { value: "closed", label: text.closed },
                { value: "all", label: text.all },
              ],
            },
            { key: "type", label: text.type },
          ]}
          tags={tags}
          onChange={setTags}
        />
      </div>
      {answer === undefined && <Note>{text.loading}</Note>}
      {answer !== undefined && !answer.ok && (
        <Note error>{errorMessage(answer.error)}</Note>
      )}
      {answer?.ok && (
        <Table
          appearance="rows"
          columns={columns}
          rows={rows}
          rowKey={(row) => `${row.type}/${row.id}`}
          caption={text.elements}
          onRowActivate={
            !canRead
              ? undefined
              : (row) =>
                  void navigate({
                    to: "/elements/$type/$id",
                    params: { type: row.type, id: row.id },
                    search: back,
                  })
          }
          mobileMetadata={(row) => (
            <span className="elist__mobile">
              <Activity row={row} />
              <span>{formatRelative(row.lastActivityAt)}</span>
            </span>
          )}
          empty={
            <Note>
              {status === "open" && !filters.q && !filters.type
                ? text.noOpen
                : text.noMatch}
            </Note>
          }
        />
      )}
      <Pagination
        label={text.pages}
        rowCount={rows.length}
        position={position}
        next={answer?.ok ? answer.value.next : undefined}
      />
    </div>
  );
}

function Activity({ row }: { row: ElementRow }): ReactElement {
  const text = useMessages(messages);
  if (row.active.length === 0) return <span className="elist__none">—</span>;
  const started = row.active.filter((one) => one.state !== "queued");
  const queued = row.active.length - started.length;
  return (
    <span className="elist__activity">
      {started.map((one) => (
        <Status
          key={one.id}
          tone={one.state === "running" ? "running" : "waiting"}
        >
          {one.step ? `${one.workflow} · ${one.step}` : one.workflow}
        </Status>
      ))}
      {queued > 0 && <span className="elist__more">{text.queued(queued)}</span>}
    </span>
  );
}

function parseElement(value: string): { type: string; id: string } | undefined {
  const at = value.indexOf("/");
  if (at <= 0 || at === value.length - 1) return undefined;
  return { type: value.slice(0, at), id: value.slice(at + 1) };
}

const messages = defineMessages({
  en: {
    elements: "Elements",
    filters: "Filter elements",
    element: "Element",
    name: "Name",
    type: "Type",
    status: "Status",
    open: "Open",
    closed: "Closed",
    all: "All",
    running: "Running",
    awaiting: "For a person",
    awaitingCount: (count: number) =>
      count === 1
        ? "1 entry awaits a person"
        : `${count} entries await a person`,
    cost: "Cost",
    lastActivity: "Last activity",
    searchElements: "Search by key or title…",
    loading: "Loading elements…",
    noOpen: "No open element. Elements open with their first run.",
    noMatch: "No element matches these filters.",
    pages: "Element pages",
    queued: (count: number) => `+${count} queued`,
  },
  fr: {
    elements: "Éléments",
    filters: "Filtrer les éléments",
    element: "Élément",
    name: "Nom",
    type: "Type",
    status: "Statut",
    open: "Ouvert",
    closed: "Fermé",
    all: "Tous",
    running: "En cours",
    awaiting: "À traiter",
    awaitingCount: (count) =>
      count <= 1
        ? `${count} entrée attend une personne`
        : `${count} entrées attendent une personne`,
    cost: "Coût",
    lastActivity: "Dernière activité",
    searchElements: "Rechercher par clé ou titre…",
    loading: "Chargement des éléments…",
    noOpen: "Aucun élément ouvert. Un élément s'ouvre à son premier run.",
    noMatch: "Aucun élément ne correspond à ces filtres.",
    pages: "Pages d'éléments",
    queued: (count) => `+${count} en file`,
  },
});

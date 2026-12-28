import type { ReactElement } from "react";
import { Link } from "@tanstack/react-router";
import { Table } from "../../../design-system/src/components/Table";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import type { Context } from "../api/contract";
import { contextPage, type ContextFilters } from "../api/entries";
import { errorMessage } from "../api/errors";
import { formatDateTime } from "../format";
import { Note } from "../parts/note";
import { Pagination, usePageCursor } from "../parts/pagination";
import { useAllowed } from "../shell/permissions";
import { useApiQuery } from "../shell/queries";

const elementName = (context: Context) =>
  `${context.elementType}/${context.elementId}`;

// The elements whose runs changed memory or files. Each leads to what it
// changed in the content of the page.
export function ContextTable({
  filters,
  page,
}: {
  filters: ContextFilters;
  page: "/memories" | "/files";
}): ReactElement {
  const can = useAllowed();
  const text = useMessages(messages);
  const allowed = can("list-contexts");
  const position = usePageCursor(JSON.stringify(filters));
  const answer = useApiQuery(
    ["contexts", filters, position.cursor, position.limit],
    () => contextPage(filters, position.cursor, position.limit),
    () => false,
    !allowed,
  );
  if (allowed === undefined) return <Note>{text.loadingPermissions}</Note>;
  if (!allowed) return <Note>{text.denied}</Note>;
  if (!answer) return <Note>{text.loading}</Note>;
  if (!answer.ok) return <Note error>{errorMessage(answer.error)}</Note>;
  const filtered = Object.values(filters).some(Boolean);
  return (
    <>
      <Table
        caption={text.caption}
        rows={answer.value.items}
        rowKey={elementName}
        empty={filtered ? text.noMatch : text.none}
        columns={[
          {
            key: "element",
            header: text.element,
            cell: (row: Context) => (
              <Link to={page} search={{ element: elementName(row) }}>
                {elementName(row)}
              </Link>
            ),
          },
          {
            key: "memories",
            header: text.memories,
            secondary: page !== "/memories",
            cell: (row: Context) => row.memories,
          },
          {
            key: "files",
            header: text.files,
            secondary: page !== "/files",
            cell: (row: Context) => row.files,
          },
          {
            key: "hidden",
            header: text.hidden,
            secondary: true,
            cell: (row: Context) => row.hidden,
          },
          {
            key: "stale",
            header: text.stale,
            secondary: true,
            cell: (row: Context) => row.stale,
          },
          {
            key: "updated",
            header: text.lastChange,
            secondary: true,
            cell: (row: Context) => formatDateTime(row.updatedAt),
          },
        ]}
      />
      <Pagination
        position={position}
        next={answer.value.nextPageToken}
        label={text.pages}
        rowCount={answer.value.items.length}
      />
    </>
  );
}

const messages = defineMessages({
  en: {
    caption: "By element",
    loadingPermissions: "Loading permissions…",
    denied: "You do not have permission to read this list.",
    loading: "Loading…",
    noMatch: "Nothing matches.",
    none: "No element has changed memory or files.",
    element: "Element",
    memories: "Memories",
    files: "Files",
    hidden: "Deleted",
    stale: "Behind the global version",
    lastChange: "Last change",
    pages: "Pages",
  },
  fr: {
    caption: "Par élément",
    loadingPermissions: "Chargement des permissions…",
    denied: "Vous n'avez pas la permission de lire cette liste.",
    loading: "Chargement…",
    noMatch: "Aucun résultat.",
    none: "Aucun élément n'a changé la mémoire ou les fichiers.",
    element: "Élément",
    memories: "Mémoires",
    files: "Fichiers",
    hidden: "Supprimés",
    stale: "En retard sur la version globale",
    lastChange: "Dernier changement",
    pages: "Pages",
  },
});

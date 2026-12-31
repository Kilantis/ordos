import { useState, type ReactElement } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { Button } from "../../../design-system/src/components/Button";
import { Disclosure } from "../../../design-system/src/components/Disclosure";
import { Menu } from "../../../design-system/src/components/Menu";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import type { TextEntryContent, TextEntryDetail } from "../api/contract";
import {
  entryOperation,
  entryRevisions,
  entryRoute,
  readEntry,
  readGlobal,
  readRevision,
  splitElement,
  type Collection,
  type EntryLocation,
} from "../api/entries";
import { errorMessage } from "../api/errors";
import { knowledgeFiles } from "../api/files";
import { formatDateTime } from "../format";
import { AsyncTextDiff } from "../parts/async-text-diff";
import { EntryLink, EntryMarkdown } from "../parts/markdown";
import { Note } from "../parts/note";
import { Pagination, usePageCursor } from "../parts/pagination";
import { PageActions, useTrail } from "../shell/actions";
import { useAllowed } from "../shell/permissions";
import { useApiQuery } from "../shell/queries";
import { indexStateLabel, stateLabel } from "./entry-card";
import { EntryEditor } from "./entry-editor";
import { refreshEntries, useEntryActions } from "./entries";
import { FileBrowser } from "./files";
import "./entries.css";

const lists = { memory: "/memories", knowledge: "/knowledge" } as const;

// One entry: its current content, or the revision the URL names.
export function EntryPage({
  location,
  entryKey,
  revision,
}: {
  location: EntryLocation;
  entryKey: string;
  revision?: number;
}): ReactElement {
  const text = useMessages(messages);
  const [editing, setEditing] = useState(false);
  useTrail(() => entryKey, [entryKey]);
  const answer = useApiQuery(
    ["entry", location, entryKey],
    () => readEntry(location, entryKey),
    (answer) =>
      answer.ok &&
      answer.value.state === "active" &&
      answer.value.index.state === "pending",
    editing,
  );
  if (!answer) return <Note>{text.loading}</Note>;
  if (!answer.ok)
    return (
      <section className="entry-detail" aria-label={entryKey}>
        <h2>{entryKey}</h2>
        <Note error={answer.error.code !== "NOT_FOUND"}>
          {answer.error.code === "NOT_FOUND"
            ? text.gone
            : errorMessage(answer.error)}
        </Note>
        {answer.error.code === "NOT_FOUND" && (
          <>
            {revision !== undefined && (
              <Revision
                location={location}
                entryKey={entryKey}
                revision={revision}
              />
            )}
            <History location={location} entryKey={entryKey} open />
          </>
        )}
      </section>
    );
  if (editing)
    return (
      <EntryEditor
        location={location}
        initial={answer.value}
        onClose={() => setEditing(false)}
      />
    );
  return (
    <Detail
      location={location}
      entry={answer.value}
      revision={revision}
      onEdit={() => setEditing(true)}
    />
  );
}

function Detail({
  location,
  entry,
  revision,
  onEdit,
}: {
  location: EntryLocation;
  entry: TextEntryDetail;
  revision?: number;
  onEdit: () => void;
}): ReactElement {
  const can = useAllowed();
  const cache = useQueryClient();
  const navigate = useNavigate();
  const text = useMessages(messages);
  const [message, setMessage] = useState("");
  const { actions, failure } = useEntryActions(entry, async (said, action) => {
    setMessage(said);
    await refreshEntries(cache);
    if (action === "delete")
      await navigate({
        to: lists[location.collection],
        search: { element: location.element },
      });
  });
  const past = revision !== undefined && revision !== entry.revision;
  return (
    <>
      <PageActions>
        <Link
          className="ds-button ds-button--quiet"
          to={lists[location.collection]}
          search={{ element: location.element }}
        >
          <span aria-hidden="true">←</span> {text.back(location.collection)}
        </Link>
        <Button
          variant="quiet"
          type="button"
          onClick={() => {
            void refreshEntries(cache);
            void cache.invalidateQueries({ queryKey: ["files"] });
          }}
        >
          {text.refresh}
        </Button>
        <div className="entry-page-actions">
          {!past && can(entryOperation("write", location)) && (
            <Button variant="outline" type="button" onClick={onEdit}>
              {text.edit}
            </Button>
          )}
          {!past && actions.length > 0 && (
            <Menu label={text.actions} items={actions} />
          )}
        </div>
      </PageActions>
      <section className="entry-detail" aria-label={entry.key}>
        <h2>{entry.key}</h2>
        {!past && <EntryMetadata entry={entry} />}
        {message && <p role="status">{message}</p>}
        {failure && <Note error>{failure}</Note>}
        {!past && entry.stale && <Stale entry={entry} />}
        {past ? (
          <Revision
            location={location}
            entryKey={entry.key}
            revision={revision}
            current={entry}
          />
        ) : (
          entry.state !== "hidden" && <Content entry={entry} />
        )}
        {!past && location.collection === "knowledge" && (
          <EntryFiles entryKey={entry.key} />
        )}
        <History location={location} entryKey={entry.key} shown={revision} />
      </section>
    </>
  );
}

function EntryMetadata({
  entry,
}: {
  entry: TextEntryContent | TextEntryDetail;
}): ReactElement {
  const text = useMessages(messages);
  const can = useAllowed();
  return (
    <>
      <p className="entry-lead">{entry.summary}</p>
      {entry.state === "hidden" && <Note>{text.hidden}</Note>}
      {entry.state === "excluded" && <Note>{text.excluded}</Note>}
      <dl className="entry-metadata">
        {entry.element && (
          <>
            <dt>{text.element}</dt>
            <dd>
              {can("read-element") ? (
                <Link
                  to="/elements/$type/$id"
                  params={splitElement(entry.element)}
                  search={{ tab: "memory" }}
                >
                  {entry.element}
                </Link>
              ) : (
                entry.element
              )}
            </dd>
          </>
        )}
        {entry.source && (
          <>
            <dt>{text.source}</dt>
            <dd>
              <EntryLink href={entry.source.url}>
                {[entry.source.name, entry.source.id, entry.source.version]
                  .filter(Boolean)
                  .join(" · ")}
              </EntryLink>
            </dd>
          </>
        )}
        <dt>{text.changed}</dt>
        <dd>
          {formatDateTime(entry.updatedAt)} · {entry.updatedBy}
        </dd>
        <dt>{text.state}</dt>
        <dd>{stateLabel(entry.state)}</dd>
        <dt>{text.language}</dt>
        <dd>{entry.language}</dd>
        {"index" in entry && entry.state === "active" && (
          <>
            <dt>{text.index}</dt>
            <dd>
              {indexStateLabel(entry.index.state)}
              {entry.index.error && <Note error>{entry.index.error}</Note>}
            </dd>
          </>
        )}
        {!!entry.refs?.length && (
          <>
            <dt>{text.references}</dt>
            <dd>
              {entry.refs.map((ref, at) => (
                <div key={at}>
                  <EntryLink href={ref.url}>
                    {[ref.type, ref.id].filter(Boolean).join("/") || ref.url}
                  </EntryLink>
                </div>
              ))}
            </dd>
          </>
        )}
      </dl>
    </>
  );
}

function Content({
  entry,
}: {
  entry: Pick<TextEntryContent, "content" | "mediaType">;
}): ReactElement {
  const text = useMessages(messages);
  return (
    <section className="entry-content" aria-label={text.content}>
      {entry.mediaType === "text/plain" ? (
        <pre className="entry-text">{entry.content}</pre>
      ) : (
        <EntryMarkdown>{entry.content}</EntryMarkdown>
      )}
    </section>
  );
}

// The files that go with a knowledge entry.
function EntryFiles({ entryKey }: { entryKey: string }): ReactElement {
  const text = useMessages(messages);
  const [prefix, setPrefix] = useState<string>();
  return (
    <section className="file-browser" aria-label={text.files}>
      <FileBrowser
        title={text.files}
        set={knowledgeFiles(entryKey)}
        filters={{ prefix }}
        Folder={({ prefix: folder, children }) => (
          <button
            type="button"
            className="file-name"
            onClick={() => setPrefix(folder)}
          >
            {children}
          </button>
        )}
      />
    </section>
  );
}

// What separates an element's entry from the global one, which has changed
// since.
function Stale({ entry }: { entry: TextEntryDetail }): ReactElement {
  const text = useMessages(messages);
  const [open, setOpen] = useState(false);
  const allowed = useAllowed()("read-memories");
  const global = useApiQuery(
    ["entry", "global", entry.key],
    () => readGlobal(entry.key),
    () => false,
    !open || !allowed,
  );
  if (!allowed) return <Note>{text.stale}</Note>;
  return (
    <>
      <Note>{text.stale}</Note>
      <Disclosure title={text.compareGlobal} open={open} onOpenChange={setOpen}>
        {!open ? null : !global ? (
          <Note>{text.loading}</Note>
        ) : !global.ok ? (
          <Note error>{errorMessage(global.error)}</Note>
        ) : (
          <AsyncTextDiff before={global.value.content} after={entry.content} />
        )}
      </Disclosure>
    </>
  );
}

function Revision({
  location,
  entryKey,
  revision,
  current,
}: {
  location: EntryLocation;
  entryKey: string;
  revision: number;
  current?: TextEntryDetail;
}): ReactElement {
  const text = useMessages(messages);
  const [comparing, setComparing] = useState(false);
  const answer = useApiQuery(
    ["entry", location, entryKey, "revision", revision],
    () => readRevision(location, entryKey, revision),
    () => false,
  );
  return (
    <>
      <Note>{text.pastRevision(revision)}</Note>
      {current && (
        <div className="entry-actions">
          <Link
            className="ds-button ds-button--outline"
            {...entryRoute(location, entryKey)}
          >
            {text.readCurrent}
          </Link>
          <Button
            variant="outline"
            type="button"
            onClick={() => setComparing(!comparing)}
          >
            {comparing ? text.showContent : text.compareCurrent}
          </Button>
        </div>
      )}
      {!answer && <Note>{text.loading}</Note>}
      {answer && !answer.ok && <Note error>{errorMessage(answer.error)}</Note>}
      {answer?.ok && (
        <>
          <EntryMetadata entry={answer.value} />
          {comparing && current ? (
            <AsyncTextDiff
              before={answer.value.content}
              after={current.content}
            />
          ) : (
            <Content entry={answer.value} />
          )}
        </>
      )}
    </>
  );
}

function History({
  location,
  entryKey,
  shown,
  open: initiallyOpen = false,
}: {
  location: EntryLocation;
  entryKey: string;
  shown?: number;
  open?: boolean;
}): ReactElement | null {
  const can = useAllowed();
  const text = useMessages(messages);
  const [open, setOpen] = useState(initiallyOpen || shown !== undefined);
  const position = usePageCursor(JSON.stringify([location, entryKey]));
  const allowed = can(entryOperation("revisions", location));
  const answer = useApiQuery(
    ["entry", location, entryKey, "revisions", position.cursor, position.limit],
    () => entryRevisions(location, entryKey, position.cursor, position.limit),
    () => false,
    !open || !allowed,
  );
  // An entry that never existed has no history.
  if (!allowed || (answer?.ok === false && answer.error.code === "NOT_FOUND"))
    return null;
  return (
    <Disclosure title={text.history} open={open} onOpenChange={setOpen}>
      {open && !answer && <Note>{text.loading}</Note>}
      {answer && !answer.ok && <Note error>{errorMessage(answer.error)}</Note>}
      {answer?.ok && (
        <>
          <ul className="entry-history">
            {answer.value.items.map((item) => {
              const name = text.revision(item.revision);
              const route = entryRoute(location, entryKey);
              return (
                <li key={item.revision}>
                  {item.available ? (
                    <Link
                      {...route}
                      search={{ ...route.search, revision: item.revision }}
                      aria-current={item.revision === shown || undefined}
                    >
                      {name}
                    </Link>
                  ) : (
                    name
                  )}{" "}
                  · {text.change(item.action)} · {item.actor} ·{" "}
                  {formatDateTime(item.at)}
                </li>
              );
            })}
          </ul>
          <Pagination
            position={position}
            next={answer.value.nextPageToken}
            label={text.historyPages}
            rowCount={answer.value.items.length}
          />
        </>
      )}
    </Disclosure>
  );
}

const messages = defineMessages({
  en: {
    loading: "Loading…",
    gone: "This entry does not exist, or was deleted.",
    back: (of: Collection): string =>
      of === "memory" ? "Memories" : "Knowledge",
    refresh: "Refresh",
    edit: "Edit",
    actions: "Entry actions",
    hidden:
      "The element's runs deleted this memory for themselves. The global memory is unchanged.",
    excluded: "This entry is hidden from job contexts and searches.",
    stale:
      "Global memory has changed since the element's runs wrote this version.",
    compareGlobal: "Compare with global memory",
    element: "Element",
    source: "Source",
    changed: "Last change",
    state: "State",
    language: "Language",
    index: "Search index",
    references: "References",
    content: "Content",
    files: "Files",
    pastRevision: (revision: number) => `This is revision ${revision}.`,
    readCurrent: "Read the current version",
    compareCurrent: "Compare with the current version",
    showContent: "Show the content",
    history: "History",
    historyPages: "History pages",
    revision: (revision: number) => `Revision ${revision}`,
    change: (action: string) =>
      ({
        write: "written",
        delete: "deleted",
        hide: "deleted for the element",
        exclude: "excluded",
        include: "included",
      })[action] ?? action,
  },
  fr: {
    loading: "Chargement…",
    gone: "Cette entrée n'existe pas, ou a été supprimée.",
    back: (of) => (of === "memory" ? "Mémoires" : "Connaissances"),
    refresh: "Actualiser",
    edit: "Modifier",
    actions: "Actions de l'entrée",
    hidden:
      "Les runs de l'élément ont supprimé cette mémoire pour eux-mêmes. La mémoire globale est inchangée.",
    excluded:
      "Cette entrée est masquée dans le contexte des jobs et dans les recherches.",
    stale:
      "La mémoire globale a changé depuis que les runs de l'élément ont écrit cette version.",
    compareGlobal: "Comparer avec la mémoire globale",
    element: "Élément",
    source: "Source",
    changed: "Dernier changement",
    state: "État",
    language: "Langue",
    index: "Index de recherche",
    references: "Références",
    content: "Contenu",
    files: "Fichiers",
    pastRevision: (revision) => `Ceci est la révision ${revision}.`,
    readCurrent: "Lire la version actuelle",
    compareCurrent: "Comparer avec la version actuelle",
    showContent: "Afficher le contenu",
    history: "Historique",
    historyPages: "Pages de l'historique",
    revision: (revision) => `Révision ${revision}`,
    change: (action) =>
      ({
        write: "écrite",
        delete: "supprimée",
        hide: "supprimée pour l'élément",
        exclude: "exclue",
        include: "incluse",
      })[action] ?? action,
  },
});

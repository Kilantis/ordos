import { useState, type ReactElement, type ReactNode } from "react";
import { useQueryClient, type QueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { Button } from "../../../design-system/src/components/Button";
import { DisplayMenu } from "../../../design-system/src/components/DisplayMenu";
import type { MenuItem } from "../../../design-system/src/components/Menu";
import { Table } from "../../../design-system/src/components/Table";
import { Tabs } from "../../../design-system/src/components/Tabs";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import type { Context, TextEntryItem, TextSearchResult } from "../api/contract";
import {
  changeEntry,
  contextPage,
  entryOperation,
  entryPage,
  entryRoute,
  locationOf,
  reindexEntry,
  searchContexts,
  searchEntries,
  searchOperation,
  splitElement,
  type Collection,
  type EntryLocation,
} from "../api/entries";
import { errorMessage } from "../api/errors";
import type { ApiResult } from "../api/http";
import { formatDateTime } from "../format";
import { FilterTags } from "../parts/filter-tags";
import { EntryLink } from "../parts/markdown";
import { Note } from "../parts/note";
import { Pagination, usePageCursor } from "../parts/pagination";
import { PageActions } from "../shell/actions";
import { useAllowed } from "../shell/permissions";
import { useApiQuery } from "../shell/queries";
import { EntryCard, indexStateLabel, previewText } from "./entry-card";
import {
  applyEntryTags,
  contextFields,
  entryFields,
  entryTags,
  messages as filterMessages,
  type EntryListSearch,
} from "./entry-list";
import "./entries.css";

const paths = { memory: "/memories", knowledge: "/knowledge" } as const;

// The list of a collection. Memory also shows what elements changed in it.
export function Entries({
  collection,
  search,
}: {
  collection: Collection;
  search: EntryListSearch;
}): ReactElement {
  const navigate = useNavigate();
  const cache = useQueryClient();
  const can = useAllowed();
  const text = useMessages(messages);
  const { element } = search;
  const location = { collection, element };
  const ofElements = search.view === "elements" && !element;
  const show = (next: EntryListSearch) =>
    void navigate({ to: paths[collection], search: next });

  const list = (
    <>
      {element && (
        <p className="entries__owner">
          {text.changedBy}{" "}
          <Link
            to="/elements/$type/$id"
            params={splitElement(element)}
            search={{ tab: "memory" }}
          >
            {element}
          </Link>
        </p>
      )}
      {ofElements ? (
        <Contexts search={search} show={show} />
      ) : (
        <List location={location} search={search} show={show} />
      )}
    </>
  );
  return (
    <div className="entries">
      <PageActions>
        <Button
          variant="quiet"
          type="button"
          onClick={() => void refreshEntries(cache)}
        >
          {text.refresh}
        </Button>
        {(can("read-search-index") || can("read-settings")) && (
          <Link
            className="ds-button ds-button--quiet"
            to="/administration"
            search={{ section: "search-index" }}
          >
            {text.indexSettings}
          </Link>
        )}
        {!ofElements && can(entryOperation("write", location)) && (
          <Link
            className="ds-button ds-button--primary"
            to={collection === "memory" ? "/memories/new" : "/knowledge/new"}
            search={{ element }}
          >
            {text.create(collection)}
          </Link>
        )}
      </PageActions>
      {collection === "memory" ? (
        <Tabs
          label={text.views}
          active={ofElements || element ? "elements" : "global"}
          onChange={(key) =>
            show(key === "elements" ? { view: "elements" } : {})
          }
          tabs={[
            { key: "global", label: text.global },
            { key: "elements", label: text.byElement },
          ]}
        >
          {list}
        </Tabs>
      ) : (
        list
      )}
    </div>
  );
}

// What an element changed in memory, on the element's own page.
export function ElementMemory({ element }: { element: string }): ReactElement {
  const navigate = useNavigate();
  const can = useAllowed();
  const text = useMessages(messages);
  const location: EntryLocation = { collection: "memory", element };
  return (
    <div className="entries">
      {can(entryOperation("write", location)) && (
        <PageActions>
          <Link
            className="ds-button ds-button--quiet"
            to="/memories/new"
            search={{ element }}
          >
            {text.create("memory")}
          </Link>
        </PageActions>
      )}
      <p className="entries__owner">{text.elementIntro}</p>
      <List
        location={location}
        search={{ element }}
        show={(search) => void navigate({ to: "/memories", search })}
      />
    </div>
  );
}

export function refreshEntries(cache: QueryClient) {
  return Promise.all(
    ["entries", "entry", "contexts"].map((queryKey) =>
      cache.invalidateQueries({ queryKey: [queryKey] }),
    ),
  );
}

function List({
  location,
  search,
  show,
}: {
  location: EntryLocation;
  search: EntryListSearch;
  show: (search: EntryListSearch) => void;
}): ReactElement {
  const cache = useQueryClient();
  const can = useAllowed();
  const text = useMessages(messages);
  const filterText = useMessages(filterMessages);
  const [message, setMessage] = useState("");
  const position = usePageCursor(JSON.stringify([location, search]));
  const searching = search.q !== undefined && !location.element;
  const allowed = can(
    searching ? searchOperation(location) : entryOperation("list", location),
  );
  // A search reads active entries, whatever their place in the index.
  const refused = searching && Boolean(search.state ?? search.indexState);
  const listing = useApiQuery(
    ["entries", location, search, position.cursor, position.limit],
    () => entryPage(location, search, position.cursor, position.limit),
    () => false,
    searching || !allowed,
  );
  const results = useApiQuery(
    ["entries", "search", location, search],
    () => searchEntries(location.collection, search),
    () => false,
    !searching || refused || !allowed,
  );
  const tags = entryTags(search);
  let body: ReactNode;
  if (allowed === undefined) body = <Note>{text.loadingPermissions}</Note>;
  else if (!allowed) body = <Note>{text.denied}</Note>;
  else if (refused) body = <Note error>{text.searchFilters}</Note>;
  else if (searching)
    body = (
      <Results
        answer={results}
        wordsAsked={search.mode === "text"}
        onWordsOnly={() => show({ ...search, mode: "text" })}
      />
    );
  else if (!listing) body = <Note>{text.loading}</Note>;
  else if (!listing.ok) body = <Note error>{errorMessage(listing.error)}</Note>;
  else
    body = (
      <>
        {listing.value.items.length === 0 && (
          <Note>
            {tags.length > 0
              ? text.noMatch
              : location.element
                ? text.nothingChanged
                : text.empty(location.collection)}
          </Note>
        )}
        {listing.value.items.map((item) => (
          <Row
            key={item.id}
            item={item}
            onDone={async (said) => {
              setMessage(said);
              await refreshEntries(cache);
            }}
          />
        ))}
        <Pagination
          position={position}
          next={listing.value.nextPageToken}
          label={text.pages}
          rowCount={listing.value.items.length}
        />
      </>
    );
  return (
    <>
      <div className="entries__search">
        <FilterTags
          fields={entryFields(location, filterText)}
          tags={tags}
          onChange={(next) => show(applyEntryTags(search, next))}
          label={text.filter(location.collection)}
          trailing={
            !searching && (
              <DisplayMenu
                sort={{ field: search.orderBy ?? "", direction: "asc" }}
                sortOptions={[
                  { field: "", label: text.byKey },
                  { field: "updated", label: text.latestFirst },
                ]}
                onSortChange={(sort) =>
                  show({
                    ...search,
                    orderBy: sort.field === "updated" ? "updated" : undefined,
                  })
                }
              />
            )
          }
        />
      </div>
      {message && (
        <p className="entries__msg" role="status">
          {message}
        </p>
      )}
      <section
        className="entries__list"
        aria-label={text.title(location.collection)}
      >
        {body}
      </section>
    </>
  );
}

function Row({
  item,
  onDone,
}: {
  item: TextEntryItem;
  onDone: (message: string) => Promise<void>;
}): ReactElement {
  const navigate = useNavigate();
  const text = useMessages(messages);
  const location = locationOf(item);
  const route = entryRoute(location, item.key);
  const { actions, failure } = useEntryActions(item, onDone);
  return (
    <EntryCard
      titleLink={
        <Link className="entry__t" {...route}>
          {item.key}
        </Link>
      }
      state={item.state}
      meta={[
        text.updated(formatDateTime(item.updatedAt), item.updatedBy),
        ...(item.stale ? [<strong key="stale">{text.stale}</strong>] : []),
        ...(item.state === "active" && item.index.state !== "ready"
          ? [text.index(indexStateLabel(item.index.state))]
          : []),
      ]}
      actions={actions}
      actionsLabel={text.actionsFor(item.key)}
      onOpen={() => void navigate(route)}
    >
      <p className="entry__p">{item.summary}</p>
      {item.source && (
        <p className="entry__s">
          <EntryLink href={item.source.url}>{item.source.name}</EntryLink>
        </p>
      )}
      {item.index.error && <Note error>{item.index.error}</Note>}
      {failure && <Note error>{failure}</Note>}
    </EntryCard>
  );
}

type StateChange = "exclude" | "include" | "delete";

// The changes the caller may make to an entry, for the version it was shown.
export function useEntryActions(
  entry: {
    collection: string;
    element?: string;
    key: string;
    state: string;
    etag: string;
  },
  onDone: (message: string, action: StateChange | "reindex") => Promise<void>,
): { actions: MenuItem[]; failure: string } {
  const can = useAllowed();
  const text = useMessages(messages);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState("");
  const location = locationOf(entry);

  async function run(
    action: StateChange | "reindex",
    change: () => Promise<ApiResult<unknown>>,
    done: string,
  ): Promise<void> {
    setBusy(true);
    setFailure("");
    try {
      const answer = await change();
      if (answer.ok) await onDone(done, action);
      else setFailure(errorMessage(answer.error));
    } finally {
      setBusy(false);
    }
  }
  const change = (action: StateChange) =>
    void run(
      action,
      () => changeEntry(location, entry.key, entry.etag, action),
      text.done(action, entry.key),
    );

  const actions: MenuItem[] = [];
  const excluded = entry.state === "excluded";
  if (entry.state === "active" || excluded) {
    const action = excluded ? "include" : "exclude";
    if (can(entryOperation(action, location)))
      actions.push({
        key: action,
        label: text.action(action),
        disabled: busy,
        onSelect: () => change(action),
      });
  }
  if (entry.state === "active" && can(entryOperation("reindex", location)))
    actions.push({
      key: "reindex",
      label: text.reindex,
      disabled: busy,
      onSelect: () =>
        void run(
          "reindex",
          () => reindexEntry(location, entry.key),
          text.reindexing(entry.key),
        ),
    });
  if (entry.state !== "deleted" && can(entryOperation("delete", location)))
    actions.push({
      key: "delete",
      label: entry.element ? text.revert : text.action("delete"),
      danger: true,
      disabled: busy,
      onSelect: () => {
        if (
          window.confirm(
            entry.element
              ? text.confirmRevert(entry.key, entry.element)
              : text.confirmDelete(entry.key),
          )
        )
          change("delete");
      },
    });
  return { actions, failure };
}

function Results({
  answer,
  wordsAsked,
  onWordsOnly,
}: {
  answer: ApiResult<TextSearchResult> | undefined;
  wordsAsked: boolean;
  onWordsOnly: () => void;
}): ReactElement {
  const navigate = useNavigate();
  const text = useMessages(messages);
  if (!answer) return <Note>{text.searching}</Note>;
  if (!answer.ok)
    return (
      <div className="entries__fail">
        <Note error>{errorMessage(answer.error)}</Note>
        {answer.error.code === "INDEX_UNAVAILABLE" && (
          <Button variant="outline" type="button" onClick={onWordsOnly}>
            {text.wordsOnly}
          </Button>
        )}
      </div>
    );
  const { items, indexingPending, mode } = answer.value;
  return (
    <>
      {mode === "text" && !wordsAsked && <Note>{text.wordsSearched}</Note>}
      {mode !== "text" && indexingPending > 0 && (
        <Note>{text.pending(indexingPending)}</Note>
      )}
      {items.length === 0 && <Note>{text.noMatch}</Note>}
      {items.map((item) => {
        const route = entryRoute(locationOf(item), item.key);
        return (
          <EntryCard
            key={item.id}
            titleLink={
              <Link className="entry__t" {...route}>
                {item.key}
              </Link>
            }
            meta={[
              ...(item.element ? [item.element] : []),
              text.updated(formatDateTime(item.updatedAt), item.updatedBy),
            ]}
            onOpen={() => void navigate(route)}
          >
            <p className="entry__p">{item.summary}</p>
            {item.excerpts.slice(0, 2).map((excerpt) => (
              <div className="entry__x" key={`${excerpt.start}:${excerpt.end}`}>
                {excerpt.section && (
                  <strong className="entry__xk">{excerpt.section}</strong>
                )}
                <p className="entry-excerpt">
                  {previewText(excerpt.text, 600)}
                </p>
              </div>
            ))}
          </EntryCard>
        );
      })}
    </>
  );
}

function Contexts({
  search,
  show,
}: {
  search: EntryListSearch;
  show: (search: EntryListSearch) => void;
}): ReactElement {
  const can = useAllowed();
  const text = useMessages(messages);
  const filterText = useMessages(filterMessages);
  const position = usePageCursor(JSON.stringify(search));
  const searching = search.q !== undefined;
  const allowed = can(searching ? "search-contexts" : "list-contexts");
  const listing = useApiQuery(
    ["contexts", search, position.cursor, position.limit],
    () => contextPage(search, position.cursor, position.limit),
    () => false,
    searching || !allowed,
  );
  const results = useApiQuery(
    ["contexts", "search", search],
    () => searchContexts(search),
    () => false,
    !searching || !allowed,
  );
  let body: ReactNode;
  if (allowed === undefined) body = <Note>{text.loadingPermissions}</Note>;
  else if (!allowed) body = <Note>{text.denied}</Note>;
  else if (searching)
    body = (
      <Results
        answer={results}
        wordsAsked={search.mode === "text"}
        onWordsOnly={() => show({ ...search, mode: "text" })}
      />
    );
  else if (!listing) body = <Note>{text.loading}</Note>;
  else if (!listing.ok) body = <Note error>{errorMessage(listing.error)}</Note>;
  else
    body = (
      <>
        <Table
          caption={text.byElement}
          rows={listing.value.items}
          rowKey={elementName}
          empty={entryTags(search).length > 0 ? text.noMatch : text.noElement}
          columns={[
            {
              key: "element",
              header: text.element,
              cell: (row: Context) => (
                <Link to="/memories" search={{ element: elementName(row) }}>
                  {elementName(row)}
                </Link>
              ),
            },
            {
              key: "memories",
              header: text.changed,
              cell: (row: Context) => row.memories,
            },
            {
              key: "hidden",
              header: text.hidden,
              secondary: true,
              cell: (row: Context) => row.hidden,
            },
            {
              key: "stale",
              header: text.behind,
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
          next={listing.value.nextPageToken}
          label={text.pages}
          rowCount={listing.value.items.length}
        />
      </>
    );
  return (
    <>
      <div className="entries__search">
        <FilterTags
          fields={contextFields(filterText)}
          tags={entryTags(search)}
          onChange={(next) => show(applyEntryTags(search, next))}
          label={text.filterElements}
        />
      </div>
      <section className="entries__list" aria-label={text.byElement}>
        {body}
      </section>
    </>
  );
}

const elementName = (context: Context) =>
  `${context.elementType}/${context.elementId}`;

const messages = defineMessages({
  en: {
    title: (of: Collection): string =>
      of === "memory" ? "Memories" : "Knowledge",
    create: (of: Collection): string =>
      of === "memory" ? "New memory" : "New knowledge entry",
    filter: (of: Collection): string =>
      of === "memory"
        ? "Search and filter memories"
        : "Search and filter knowledge",
    empty: (of: Collection): string =>
      of === "memory"
        ? "No global memories yet. Open By element to see what jobs have written."
        : "No knowledge yet. Workflows copy it from your project's sources.",
    refresh: "Refresh",
    indexSettings: "Index & settings",
    views: "Memory views",
    global: "Global",
    byElement: "By element",
    changedBy: "What the runs of this element changed in memory:",
    elementIntro:
      "What this element's runs changed in memory. The other memories they read are the global ones.",
    loadingPermissions: "Loading permissions…",
    denied: "You do not have permission to read this list.",
    searchFilters:
      "A search reads active entries only. Clear the state filters to search.",
    loading: "Loading…",
    searching: "Searching…",
    noMatch: "Nothing matches.",
    nothingChanged: "The runs of this element changed no memory.",
    pages: "Pages",
    byKey: "By key",
    latestFirst: "Latest change first",
    updated: (at: string, by: string) => `Changed ${at} by ${by}`,
    stale: "Global memory has changed since",
    behind: "Behind global memory",
    index: (state: string) => `Index ${state}`,
    actionsFor: (key: string) => `Actions for ${key}`,
    action: (action: StateChange) =>
      ({ exclude: "Exclude", include: "Include", delete: "Delete" })[action],
    done: (action: StateChange, key: string) =>
      ({
        exclude: `${key} is excluded: jobs and searches no longer see it.`,
        include: `${key} is visible again.`,
        delete: `${key} is deleted.`,
      })[action],
    revert: "Return to global memory",
    confirmDelete: (key: string) => `Delete ${key}?`,
    confirmRevert: (key: string, element: string) =>
      `Drop what ${element} changed in ${key}? Its runs will see the global memory again.`,
    reindex: "Reindex this entry",
    reindexing: (key: string) => `${key} will be indexed again.`,
    wordsOnly: "Search by words only",
    wordsSearched:
      "Only words were searched: searching by meaning is unavailable now.",
    pending: (count: number) =>
      count === 1
        ? "1 entry is still being indexed."
        : `${count} entries are still being indexed.`,
    noElement: "No element has changed memory.",
    element: "Element",
    changed: "Changed",
    hidden: "Deleted",
    lastChange: "Last change",
    filterElements: "Search and filter the elements' memories",
  },
  fr: {
    title: (of) => (of === "memory" ? "Mémoires" : "Connaissances"),
    create: (of) =>
      of === "memory" ? "Nouvelle mémoire" : "Nouvelle connaissance",
    filter: (of) =>
      of === "memory"
        ? "Rechercher et filtrer les mémoires"
        : "Rechercher et filtrer les connaissances",
    empty: (of) =>
      of === "memory"
        ? "Aucune mémoire globale pour l'instant. Ouvrez l'onglet Par élément pour voir ce que les jobs ont écrit."
        : "Aucune connaissance pour l'instant. Les workflows les copient depuis les sources de votre projet.",
    refresh: "Actualiser",
    indexSettings: "Index et paramètres",
    views: "Vues de la mémoire",
    global: "Globale",
    byElement: "Par élément",
    changedBy: "Ce que les runs de cet élément ont changé dans la mémoire :",
    elementIntro:
      "Ce que les runs de cet élément ont changé dans la mémoire. Les autres mémoires qu'ils lisent sont les mémoires globales.",
    loadingPermissions: "Chargement des permissions…",
    denied: "Vous n'avez pas la permission de lire cette liste.",
    searchFilters:
      "Une recherche ne lit que les entrées actives. Retirez les filtres d'état pour rechercher.",
    loading: "Chargement…",
    searching: "Recherche…",
    noMatch: "Aucun résultat.",
    nothingChanged: "Les runs de cet élément n'ont changé aucune mémoire.",
    pages: "Pages",
    byKey: "Par clé",
    latestFirst: "Changement le plus récent d'abord",
    updated: (at, by) => `Modifié le ${at} par ${by}`,
    stale: "La mémoire globale a changé depuis",
    behind: "En retard sur la mémoire globale",
    index: (state) => `Index ${state}`,
    actionsFor: (key) => `Actions pour ${key}`,
    action: (action) =>
      ({ exclude: "Exclure", include: "Inclure", delete: "Supprimer" })[action],
    done: (action, key) =>
      ({
        exclude: `${key} est exclue : les jobs et les recherches ne la voient plus.`,
        include: `${key} est de nouveau visible.`,
        delete: `${key} est supprimée.`,
      })[action],
    revert: "Revenir à la mémoire globale",
    confirmDelete: (key) => `Supprimer ${key} ?`,
    confirmRevert: (key, element) =>
      `Abandonner ce que ${element} a changé dans ${key} ? Ses runs verront de nouveau la mémoire globale.`,
    reindex: "Réindexer cette entrée",
    reindexing: (key) => `${key} sera de nouveau indexée.`,
    wordsOnly: "Rechercher par mots uniquement",
    wordsSearched:
      "Seuls les mots ont été recherchés : la recherche par sens est indisponible pour le moment.",
    pending: (count) =>
      count <= 1
        ? `${count} entrée est encore en cours d'indexation.`
        : `${count} entrées sont encore en cours d'indexation.`,
    noElement: "Aucun élément n'a changé la mémoire.",
    element: "Élément",
    changed: "Modifiées",
    hidden: "Supprimées",
    lastChange: "Dernier changement",
    filterElements: "Rechercher et filtrer les mémoires des éléments",
  },
});

import { DisplayMenu } from "../../../design-system/src/components/DisplayMenu";
import type { MenuItem } from "../../../design-system/src/components/Menu";
import { Button } from "../../../design-system/src/components/Button";
import { PageActions } from "../shell/actions";
import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import type { MemoryListItem } from "../api/contract";
import {
  memory as readMemory,
  memoryContent,
  memoryPage,
  memoryRoute,
  changeMemoryState,
  reindexMemories,
  searchMemories,
  locationOf,
  memoriesPermission,
  bareMemoriesPermission,
} from "../api/memories";
import type { MemoryFilters } from "../api/memories";
import { errorMessage } from "../api/errors";
import { formatDateTime } from "../format";
import { Note } from "../parts/note";
import { Pagination, usePageCursor } from "../parts/pagination";
import { FilterTags } from "../parts/filter-tags";
import type { FilterFieldOption, FilterTag } from "../parts/filter-tags";
import { useApiQuery } from "../shell/queries";
import { usePermissions } from "../shell/permissions";
import {
  ResourceLocation,
  locationReady,
  locationLabel,
} from "../parts/resource-location";
import {
  EntryCard,
  indexStateLabel,
  previewBytes,
  previewText,
  scopeLabel,
  stateLabel,
} from "./entry-card";
import {
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";
import "./entries.css";

const searchModes = { hyb: "hybrid", text: "text", vector: "vector" } as const;

// A memory has no source, so this list has no source filter.
function memoryFilterFields(
  text: (typeof messages)["en"],
): FilterFieldOption[] {
  return [
    {
      key: "hyb",
      label: text.hybrid,
      default: true,
      placeholder: text.searchPlaceholder,
    },
    { key: "text", label: text.text },
    { key: "vector", label: text.semantic },
    {
      key: "state",
      label: text.state,
      options: [
        { value: "active", label: stateLabel("active") },
        { value: "excluded", label: stateLabel("excluded") },
        { value: "deleted", label: stateLabel("deleted") },
      ],
    },
    {
      key: "language",
      label: text.language,
      placeholder: text.languagePlaceholder,
    },
    {
      key: "indexState",
      label: text.indexState,
      options: [
        { value: "pending", label: indexStateLabel("pending") },
        { value: "ready", label: indexStateLabel("ready") },
        { value: "failed", label: indexStateLabel("failed") },
        { value: "excluded", label: indexStateLabel("excluded") },
        { value: "deleted", label: indexStateLabel("deleted") },
      ],
    },
  ];
}

export function memoryTags(filters: MemoryFilters): FilterTag[] {
  const tags: FilterTag[] = [];
  if (filters.q)
    tags.push({
      field:
        filters.mode === "text"
          ? "text"
          : filters.mode === "vector"
            ? "vector"
            : "hyb",
      value: filters.q,
    });
  if (filters.state && filters.state !== "active")
    tags.push({ field: "state", value: filters.state });
  if (filters.language)
    tags.push({ field: "language", value: filters.language });
  if (filters.indexState)
    tags.push({ field: "indexState", value: filters.indexState });
  return tags;
}

export function applyMemoryTags(
  filters: MemoryFilters,
  tags: FilterTag[],
): MemoryFilters {
  const state = tags.find((tag) => tag.field === "state")?.value;
  const query = [...tags]
    .reverse()
    .find((tag) => Object.hasOwn(searchModes, tag.field));
  return {
    ...filters,
    q: query?.value,
    mode: query
      ? searchModes[query.field as keyof typeof searchModes]
      : undefined,
    state: state ?? "active",
    language: tags.find((tag) => tag.field === "language")?.value,
    indexState: tags.find((tag) => tag.field === "indexState")?.value,
  };
}

export function Memories({ filters }: { filters: MemoryFilters }) {
  const navigate = useNavigate();
  const cache = useQueryClient();
  const can = usePermissions();
  const text = useMessages(messages);
  const signature = JSON.stringify(filters);
  const position = usePageCursor(signature);
  const [message, setMessage] = useState("");
  const searching = Boolean(filters.q);
  const identified = locationReady(filters);
  const location =
    !searching && !filters.scope
      ? { ...filters, scope: "project" as const }
      : filters;
  const allowed = can(
    searching
      ? bareMemoriesPermission("search")
      : memoriesPermission("list", filters.scope),
  );
  const invalidSearch =
    searching &&
    Boolean(
      filters.indexState || (filters.state && filters.state !== "active"),
    );
  const listing = useApiQuery(
    ["memories", filters, position.cursor, position.limit],
    () => memoryPage(filters, position.cursor, position.limit),
    () => false,
    searching || !identified || !can(memoriesPermission("list", filters.scope)),
  );
  const search = useApiQuery(
    ["memory-search", filters],
    () => searchMemories(filters),
    () => false,
    !searching ||
      !identified ||
      invalidSearch ||
      !can(bareMemoriesPermission("search")),
  );

  async function refresh() {
    await Promise.all([
      cache.invalidateQueries({ queryKey: ["memories"] }),
      cache.invalidateQueries({ queryKey: ["memory-search"] }),
      cache.invalidateQueries({ queryKey: ["memory-preview"] }),
    ]);
  }

  return (
    <div className="entries">
      <PageActions>
        <Button variant="quiet" type="button" onClick={() => void refresh()}>
          {text.refresh}
        </Button>
        <Link
          className="ds-button ds-button--quiet"
          to="/administration"
          search={{ section: "search-index" }}
        >
          {text.indexSettings}
        </Link>
        {can(memoriesPermission("update", filters.scope)) && (
          <Link
            className="ds-button ds-button--quiet"
            to="/memories/new"
            search={{ ...filters }}
          >
            {text.newMemory}
          </Link>
        )}
      </PageActions>

      <ResourceLocation
        resource="memories"
        value={location}
        allowAll={searching}
        onChange={(next) =>
          void navigate({
            to: "/memories",
            search: {
              ...filters,
              scope: next.scope as MemoryFilters["scope"],
              elementType: next.elementType,
              elementId: next.elementId,
              runId: next.runId,
              workflowId: next.workflowId,
            },
          })
        }
      />
      <div className="entries__search">
        <FilterTags
          fields={memoryFilterFields(text)}
          tags={memoryTags(filters)}
          onChange={(tags) =>
            void navigate({
              to: "/memories",
              search: applyMemoryTags(filters, tags),
            })
          }
          label={text.searchAndFilter}
          trailing={
            !searching && (
              <DisplayMenu
                sort={
                  filters.sort
                    ? { field: filters.sort, direction: filters.order ?? "asc" }
                    : null
                }
                sortOptions={[
                  { field: "", label: text.originalOrder },
                  { field: "updated", label: text.updatedSort },
                  { field: "title", label: text.title },
                ]}
                onSortChange={(sort) =>
                  void navigate({
                    to: "/memories",
                    search: {
                      ...filters,
                      sort: sort.field
                        ? (sort.field as MemoryFilters["sort"])
                        : undefined,
                      order: sort.field ? sort.direction : undefined,
                    },
                  })
                }
              />
            )
          }
        />
      </div>

      {invalidSearch && (
        <Note error>{text.invalidSearch}</Note>
      )}
      {message && (
        <p className="entries__msg" role="status">
          {message}
        </p>
      )}

      {allowed === undefined ? (
        <Note>{text.loadingPermissions}</Note>
      ) : !allowed ? (
        <Note>{text.denied(searching)}</Note>
      ) : !identified ? (
        <Note>{text.chooseOwner}</Note>
      ) : !searching ? (
        <section className="entries__list" aria-label={text.memories}>
          {!listing && <Note>{text.loading}</Note>}
          {listing && !listing.ok && (
            <Note error>{errorMessage(listing.error)}</Note>
          )}
          {listing?.ok && (
            <>
              {!listing.value.items.length && (
                <div className="note">
                  <p>
                    {text.empty(
                      locationLabel(location),
                      memoryTags(filters).length > 0,
                    )}
                  </p>
                  {memoryTags(filters).length || filters.scope ? (
                    <Link to="/memories" search={{}}>
                      {text.clearFilters}
                    </Link>
                  ) : (
                    <p>{text.emptyHint}</p>
                  )}
                </div>
              )}
              {listing.value.items.map((item) => (
                <MemoryRow
                  key={item.id}
                  item={item}
                  onDone={async (said) => {
                    setMessage(said);
                    await refresh();
                  }}
                />
              ))}
              <Pagination
                position={position}
                next={listing.value.next}
                label={text.pages}
                rowCount={listing.value.items.length}
              />
            </>
          )}
        </section>
      ) : (
        !invalidSearch && (
          <section className="entries__list" aria-label={text.results}>
            {!search && <Note>{text.searching}</Note>}
            {search && !search.ok && (
              <div className="entries__fail">
                <Note error>{errorMessage(search.error)}</Note>
                {search.error.code === "INDEX_UNAVAILABLE" && (
                  <Button
                    variant="outline"
                    type="button"
                    onClick={() =>
                      void navigate({
                        to: "/memories",
                        search: { ...filters, mode: "text" },
                      })
                    }
                  >
                    {text.searchTextOnly}
                  </Button>
                )}
              </div>
            )}
            {search?.ok && (
              <>
                {search.value.partial && (
                  <Note>{text.partial}</Note>
                )}
                {search.value.indexingPending > 0 && (
                  <Note>{text.indexing(search.value.indexingPending)}</Note>
                )}
                {!search.value.results.length && (
                  <Note>{text.noMatch}</Note>
                )}
                {search.value.results.map((item) => {
                  const location = locationOf(item.scope);
                  const route = memoryRoute(location, item.key);
                  const cited = {
                    ...route.search,
                    id: item.id,
                    revision: String(item.revision),
                  };
                  return (
                    <EntryCard
                      key={item.id}
                      titleLink={
                        <Link
                          className="entry__t"
                          to="/memories/$key"
                          {...route}
                          search={cited}
                        >
                          {item.title || item.key}
                        </Link>
                      }
                      subtitle={
                        item.title && item.title !== item.key
                          ? item.key
                          : undefined
                      }
                      meta={[scopeLabel(item.scope)]}
                      onOpen={() =>
                        void navigate({
                          to: "/memories/$key",
                          ...route,
                          search: cited,
                        })
                      }
                    >
                      {item.excerpts.slice(0, 2).map((excerpt) => (
                        <div className="entry__x" key={excerpt.passage}>
                          {excerpt.section && (
                            <strong className="entry__xk">
                              {excerpt.section}
                            </strong>
                          )}
                          <p className="entry-excerpt">
                            {previewText(excerpt.text, 600)}
                          </p>
                          <Link to="/memories/$key" {...route} search={cited}>
                            {text.readRevision}
                          </Link>
                        </div>
                      ))}
                    </EntryCard>
                  );
                })}
              </>
            )}
          </section>
        )
      )}
    </div>
  );
}

function MemoryRow({
  item,
  onDone,
}: {
  item: MemoryListItem;
  onDone: (message: string) => Promise<void>;
}) {
  const navigate = useNavigate();
  const can = usePermissions();
  const text = useMessages(messages);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState("");
  const name = item.title || item.key;
  const location = locationOf(item.scope);
  const route = memoryRoute(location, item.key);

  async function act(action: "exclude" | "include" | "delete" | "reindex") {
    if (busy) return;
    if (
      action === "delete" &&
      !window.confirm(text.confirmDelete(name))
    )
      return;
    setBusy(true);
    setFailure("");
    try {
      // The list carries no entity tag; read the memory to change it safely.
      const current = await readMemory(location, item.key);
      if (!current.ok) {
        setFailure(errorMessage(current.error));
        return;
      }
      if (current.etag === undefined) {
        setFailure(text.unchangeable);
        return;
      }
      const answer =
        action === "reindex"
          ? await reindexMemories(item.id, current.etag)
          : await changeMemoryState(location, item.key, current.etag, action);
      if (!answer.ok) {
        setFailure(errorMessage(answer.error));
        return;
      }
      await onDone(
        action === "reindex"
          ? text.reindexRequested(name)
          : text.changed(name, action),
      );
    } finally {
      setBusy(false);
    }
  }

  const actions: MenuItem[] = [
    {
      key: "view",
      label: text.view,
      onSelect: () => void navigate({ to: "/memories/$key", ...route }),
    },
  ];
  if (
    can(
      memoriesPermission(
        item.state === "excluded" ? "include" : "exclude",
        item.scope.kind,
      ),
    ) &&
    item.state !== "deleted"
  )
    actions.push({
      key: "exclude",
      label: item.state === "excluded" ? text.include : text.exclude,
      disabled: busy,
      onSelect: () =>
        void act(item.state === "excluded" ? "include" : "exclude"),
    });
  if (can(bareMemoriesPermission("reindex")) && item.state === "active")
    actions.push({
      key: "reindex",
      label: text.reindex,
      disabled: busy,
      onSelect: () => void act("reindex"),
    });
  if (
    can(memoriesPermission("delete", item.scope.kind)) &&
    item.state !== "deleted"
  )
    actions.push({
      key: "delete",
      label: text.delete,
      danger: true,
      disabled: busy,
      onSelect: () => void act("delete"),
    });
  return (
    <EntryCard
      titleLink={
        <Link className="entry__t" to="/memories/$key" {...route}>
          {name}
        </Link>
      }
      subtitle={item.title && item.title !== item.key ? item.key : undefined}
      state={item.state}
      meta={[
        scopeLabel(item.scope),
        text.updated(formatDateTime(item.updatedAt)),
        ...(item.index.state !== "ready"
          ? [text.index(indexStateLabel(item.index.state))]
          : []),
      ]}
      actions={actions}
      actionsLabel={text.actionsFor(name)}
      onOpen={() => void navigate({ to: "/memories/$key", ...route })}
    >
      <MemoryPreview item={item} />
      {item.index.error && <Note error>{item.index.error}</Note>}
      {failure && <Note error>{failure}</Note>}
    </EntryCard>
  );
}

function MemoryPreview({ item }: { item: MemoryListItem }) {
  const can = usePermissions();
  const location = locationOf(item.scope);
  const readable =
    item.state === "active" &&
    (item.mediaType.startsWith("text/") ||
      item.mediaType === "application/json");
  const answer = useApiQuery(
    ["memory-preview", item.id, item.revision],
    () =>
      memoryContent(
        location,
        item.key,
        item.revision,
        0,
        undefined,
        undefined,
        previewBytes,
      ),
    () => false,
    !readable || !can(memoriesPermission("get", item.scope.kind)),
  );
  if (!readable || !answer?.ok) return null;
  const text = previewText(answer.value.content);
  if (!text) return null;
  return <p className="entry__p">{text}</p>;
}

const messages = defineMessages({
  en: {
    hybrid: "Hybrid",
    searchPlaceholder: "Search memories or add a filter…",
    text: "Text",
    semantic: "Semantic",
    state: "State",
    language: "Language",
    languagePlaceholder: "e.g. en",
    indexState: "Index state",
    refresh: "Refresh",
    indexSettings: "Index & settings",
    newMemory: "New memory",
    searchAndFilter: "Search and filter memories",
    originalOrder: "Original order",
    updatedSort: "Updated",
    title: "Title",
    invalidSearch:
      "Search reads active memories only and cannot filter by index state. Clear those two filters to search.",
    loadingPermissions: "Loading permissions…",
    denied: (searching: boolean) =>
      `You do not have permission to ${searching ? "search" : "list"} memories.`,
    chooseOwner: "Choose an owner to browse this location.",
    memories: "Memories",
    loading: "Loading memories…",
    empty: (location: string, filtered: boolean) =>
      `No memories in ${location}${filtered ? " match these filters" : ""}.`,
    clearFilters: "Clear filters",
    emptyHint:
      "Memories saved by workflows or created here appear in their project, element or run scope.",
    pages: "Memory pages",
    results: "Search results",
    searching: "Searching memories…",
    searchTextOnly: "Search text only",
    partial: "These results are partial. Refine the query or the filters.",
    indexing: (count: number) =>
      `${count} matching memories are still being indexed.`,
    noMatch: "No memory matches this search.",
    readRevision: "Read revision",
    confirmDelete: (name: string) => `Delete ${name}? Its content is removed.`,
    unchangeable: "This memory cannot be changed from the list.",
    reindexRequested: (name: string) => `Index rebuild requested for ${name}.`,
    changed: (name: string, action: "exclude" | "include" | "delete") =>
      `${name} is now ${action === "delete" ? "deleted" : action === "exclude" ? "excluded" : "active"}.`,
    view: "View",
    include: "Include",
    exclude: "Exclude",
    reindex: "Rebuild search index",
    delete: "Delete",
    updated: (at: string) => `Updated ${at}`,
    index: (state: string) => `Index ${state}`,
    actionsFor: (name: string) => `Actions for ${name}`,
  },
  fr: {
    hybrid: "Hybride",
    searchPlaceholder: "Rechercher des mémoires ou ajouter un filtre…",
    text: "Texte",
    semantic: "Sémantique",
    state: "État",
    language: "Langue",
    languagePlaceholder: "p. ex. fr",
    indexState: "État de l'index",
    refresh: "Actualiser",
    indexSettings: "Index et paramètres",
    newMemory: "Nouvelle mémoire",
    searchAndFilter: "Rechercher et filtrer les mémoires",
    originalOrder: "Ordre d'origine",
    updatedSort: "Mise à jour",
    title: "Titre",
    invalidSearch:
      "La recherche ne lit que les mémoires actives et ne peut pas filtrer par état de l'index. Retirez ces deux filtres pour rechercher.",
    loadingPermissions: "Chargement des permissions…",
    denied: (searching) =>
      searching
        ? "Vous n'avez pas la permission de rechercher des mémoires."
        : "Vous n'avez pas la permission de lister les mémoires.",
    chooseOwner: "Choisissez un propriétaire pour parcourir cet emplacement.",
    memories: "Mémoires",
    loading: "Chargement des mémoires…",
    empty: (location, filtered) =>
      `Aucune mémoire dans ${location}${filtered ? " ne correspond à ces filtres" : ""}.`,
    clearFilters: "Effacer les filtres",
    emptyHint:
      "Les mémoires enregistrées par les workflows ou créées ici apparaissent dans leur portée : projet, élément ou run.",
    pages: "Pages de mémoires",
    results: "Résultats de recherche",
    searching: "Recherche dans les mémoires…",
    searchTextOnly: "Rechercher dans le texte uniquement",
    partial: "Ces résultats sont partiels. Affinez la requête ou les filtres.",
    indexing: (count) =>
      count <= 1
        ? `${count} mémoire correspondante est encore en cours d'indexation.`
        : `${count} mémoires correspondantes sont encore en cours d'indexation.`,
    noMatch: "Aucune mémoire ne correspond à cette recherche.",
    readRevision: "Lire la révision",
    confirmDelete: (name) => `Supprimer ${name} ? Son contenu sera supprimé.`,
    unchangeable: "Cette mémoire ne peut pas être modifiée depuis la liste.",
    reindexRequested: (name) =>
      `Reconstruction de l'index demandée pour ${name}.`,
    changed: (name, action) =>
      `${name} est maintenant ${action === "delete" ? "supprimée" : action === "exclude" ? "exclue" : "active"}.`,
    view: "Afficher",
    include: "Inclure",
    exclude: "Exclure",
    reindex: "Reconstruire l'index de recherche",
    delete: "Supprimer",
    updated: (at) => `Mis à jour le ${at}`,
    index: (state) => `Index ${state}`,
    actionsFor: (name) => `Actions pour ${name}`,
  },
});

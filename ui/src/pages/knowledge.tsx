import { DisplayMenu } from "../../../design-system/src/components/DisplayMenu";
import type { MenuItem } from "../../../design-system/src/components/Menu";
import { Button } from "../../../design-system/src/components/Button";
import { PageActions } from "../shell/actions";
import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import type { KnowledgeListItem } from "../api/contract";
import {
  knowledgeEntry as readKnowledgeEntry,
  knowledgeContent,
  knowledgePage,
  knowledgeRoute,
  changeKnowledgeState,
  reindexKnowledge,
  searchKnowledge,
  locationOf,
  knowledgePermission,
  bareKnowledgePermission,
} from "../api/knowledge";
import type { KnowledgeFilters } from "../api/knowledge";
import { errorMessage } from "../api/errors";
import { formatDateTime } from "../format";
import { Note } from "../parts/note";
import { EntryLink } from "../parts/markdown";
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

export { previewText, scopeLabel };

const searchModes = { hyb: "hybrid", text: "text", vector: "vector" } as const;

function knowledgeFilterFields(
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
    { key: "source", label: text.source, placeholder: text.sourcePlaceholder },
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

export function knowledgeTags(filters: KnowledgeFilters): FilterTag[] {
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
  if (filters.source) tags.push({ field: "source", value: filters.source });
  if (filters.language)
    tags.push({ field: "language", value: filters.language });
  if (filters.indexState)
    tags.push({ field: "indexState", value: filters.indexState });
  return tags;
}

export function applyKnowledgeTags(
  filters: KnowledgeFilters,
  tags: FilterTag[],
): KnowledgeFilters {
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
    source: tags.find((tag) => tag.field === "source")?.value,
    language: tags.find((tag) => tag.field === "language")?.value,
    indexState: tags.find((tag) => tag.field === "indexState")?.value,
  };
}

export function Knowledge({ filters }: { filters: KnowledgeFilters }) {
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
      ? bareKnowledgePermission("search")
      : knowledgePermission("list", filters.scope),
  );
  const invalidSearch =
    searching &&
    Boolean(
      filters.indexState || (filters.state && filters.state !== "active"),
    );
  const listing = useApiQuery(
    ["knowledge", filters, position.cursor, position.limit],
    () => knowledgePage(filters, position.cursor, position.limit),
    () => false,
    searching ||
      !identified ||
      !can(knowledgePermission("list", filters.scope)),
  );
  const search = useApiQuery(
    ["knowledge-search", filters],
    () => searchKnowledge(filters),
    () => false,
    !searching ||
      !identified ||
      invalidSearch ||
      !can(bareKnowledgePermission("search")),
  );

  async function refresh() {
    await Promise.all([
      cache.invalidateQueries({ queryKey: ["knowledge"] }),
      cache.invalidateQueries({ queryKey: ["knowledge-search"] }),
      cache.invalidateQueries({ queryKey: ["knowledge-preview"] }),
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
      </PageActions>

      <ResourceLocation
        resource="knowledge"
        value={location}
        allowAll={searching}
        onChange={(next) =>
          void navigate({
            to: "/knowledge",
            search: {
              ...filters,
              scope: next.scope as KnowledgeFilters["scope"],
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
          fields={knowledgeFilterFields(text)}
          tags={knowledgeTags(filters)}
          onChange={(tags) =>
            void navigate({
              to: "/knowledge",
              search: applyKnowledgeTags(filters, tags),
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
                    to: "/knowledge",
                    search: {
                      ...filters,
                      sort: sort.field
                        ? (sort.field as KnowledgeFilters["sort"])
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
        <section className="entries__list" aria-label={text.knowledge}>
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
                      knowledgeTags(filters).length > 0,
                    )}
                  </p>
                  {knowledgeTags(filters).length || filters.scope ? (
                    <Link to="/knowledge" search={{}}>
                      {text.clearFilters}
                    </Link>
                  ) : (
                    <p>{text.emptyHint}</p>
                  )}
                </div>
              )}
              {listing.value.items.map((item) => (
                <KnowledgeRow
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
                        to: "/knowledge",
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
                  const route = knowledgeRoute(location, item.key);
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
                          to="/knowledge/$key"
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
                          to: "/knowledge/$key",
                          ...route,
                          search: cited,
                        })
                      }
                    >
                      {item.source && (
                        <p className="entry__s">
                          <EntryLink href={item.source.url}>
                            {item.source.name}
                          </EntryLink>
                        </p>
                      )}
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
                          <Link to="/knowledge/$key" {...route} search={cited}>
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

function KnowledgeRow({
  item,
  onDone,
}: {
  item: KnowledgeListItem;
  onDone: (message: string) => Promise<void>;
}) {
  const navigate = useNavigate();
  const can = usePermissions();
  const text = useMessages(messages);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState("");
  const name = item.title || item.key;
  const location = locationOf(item.scope);
  const route = knowledgeRoute(location, item.key);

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
      // The list carries no entity tag; read the entry to change it safely.
      const current = await readKnowledgeEntry(location, item.key);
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
          ? await reindexKnowledge(item.id, current.etag)
          : await changeKnowledgeState(
              location,
              item.key,
              current.etag,
              action,
            );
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
      onSelect: () => void navigate({ to: "/knowledge/$key", ...route }),
    },
  ];
  if (
    can(
      knowledgePermission(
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
  if (can(bareKnowledgePermission("reindex")) && item.state === "active")
    actions.push({
      key: "reindex",
      label: text.reindex,
      disabled: busy,
      onSelect: () => void act("reindex"),
    });
  if (
    can(knowledgePermission("delete", item.scope.kind)) &&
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
        <Link className="entry__t" to="/knowledge/$key" {...route}>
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
      onOpen={() => void navigate({ to: "/knowledge/$key", ...route })}
    >
      {item.source && (
        <p className="entry__s">
          <EntryLink href={item.source.url}>{item.source.name}</EntryLink>
        </p>
      )}
      <KnowledgePreview item={item} />
      {item.index.error && <Note error>{item.index.error}</Note>}
      {failure && <Note error>{failure}</Note>}
    </EntryCard>
  );
}

// One bounded content request per listed row; the response is capped server-side.
function KnowledgePreview({ item }: { item: KnowledgeListItem }) {
  const can = usePermissions();
  const location = locationOf(item.scope);
  const readable =
    item.state === "active" &&
    (item.mediaType.startsWith("text/") ||
      item.mediaType === "application/json");
  const answer = useApiQuery(
    ["knowledge-preview", item.id, item.revision],
    () =>
      knowledgeContent(
        location,
        item.key,
        item.revision,
        0,
        undefined,
        undefined,
        previewBytes,
      ),
    () => false,
    !readable || !can(knowledgePermission("get", item.scope.kind)),
  );
  if (!readable || !answer?.ok) return null;
  const text = previewText(answer.value.content);
  if (!text) return null;
  return <p className="entry__p">{text}</p>;
}

const messages = defineMessages({
  en: {
    hybrid: "Hybrid",
    searchPlaceholder: "Search knowledge or add a filter…",
    text: "Text",
    semantic: "Semantic",
    state: "State",
    source: "Source",
    sourcePlaceholder: "Part of the source name",
    language: "Language",
    languagePlaceholder: "e.g. en",
    indexState: "Index state",
    refresh: "Refresh",
    indexSettings: "Index & settings",
    searchAndFilter: "Search and filter knowledge",
    originalOrder: "Original order",
    updatedSort: "Updated",
    title: "Title",
    invalidSearch:
      "Search reads active knowledge entries only and cannot filter by index state. Clear those two filters to search.",
    loadingPermissions: "Loading permissions…",
    denied: (searching: boolean) =>
      `You do not have permission to ${searching ? "search" : "list"} knowledge.`,
    chooseOwner: "Choose an owner to browse this location.",
    knowledge: "Knowledge",
    loading: "Loading knowledge…",
    empty: (location: string, filtered: boolean) =>
      `No knowledge entries in ${location}${filtered ? " match these filters" : ""}.`,
    clearFilters: "Clear filters",
    emptyHint:
      "Workflows add and update knowledge entries from your project sources.",
    pages: "Knowledge pages",
    results: "Search results",
    searching: "Searching knowledge…",
    searchTextOnly: "Search text only",
    partial: "These results are partial. Refine the query or the filters.",
    indexing: (count: number) =>
      `${count} matching knowledge entries are still being indexed.`,
    noMatch: "No knowledge entry matches this search.",
    readRevision: "Read revision",
    confirmDelete: (name: string) => `Delete ${name}? Its content is removed.`,
    unchangeable: "This knowledge entry cannot be changed from the list.",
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
    searchPlaceholder:
      "Rechercher dans les connaissances ou ajouter un filtre…",
    text: "Texte",
    semantic: "Sémantique",
    state: "État",
    source: "Source",
    sourcePlaceholder: "Partie du nom de la source",
    language: "Langue",
    languagePlaceholder: "p. ex. fr",
    indexState: "État de l'index",
    refresh: "Actualiser",
    indexSettings: "Index et paramètres",
    searchAndFilter: "Rechercher et filtrer les connaissances",
    originalOrder: "Ordre d'origine",
    updatedSort: "Mise à jour",
    title: "Titre",
    invalidSearch:
      "La recherche ne lit que les entrées de connaissance actives et ne peut pas filtrer par état de l'index. Retirez ces deux filtres pour rechercher.",
    loadingPermissions: "Chargement des permissions…",
    denied: (searching) =>
      searching
        ? "Vous n'avez pas la permission de rechercher dans les connaissances."
        : "Vous n'avez pas la permission de lister les connaissances.",
    chooseOwner: "Choisissez un propriétaire pour parcourir cet emplacement.",
    knowledge: "Connaissances",
    loading: "Chargement des connaissances…",
    empty: (location, filtered) =>
      `Aucune entrée de connaissance dans ${location}${filtered ? " ne correspond à ces filtres" : ""}.`,
    clearFilters: "Effacer les filtres",
    emptyHint:
      "Les workflows ajoutent et mettent à jour les entrées de connaissance à partir des sources de votre projet.",
    pages: "Pages de connaissances",
    results: "Résultats de recherche",
    searching: "Recherche dans les connaissances…",
    searchTextOnly: "Rechercher dans le texte uniquement",
    partial: "Ces résultats sont partiels. Affinez la requête ou les filtres.",
    indexing: (count) =>
      count <= 1
        ? `${count} entrée de connaissance correspondante est encore en cours d'indexation.`
        : `${count} entrées de connaissance correspondantes sont encore en cours d'indexation.`,
    noMatch: "Aucune entrée de connaissance ne correspond à cette recherche.",
    readRevision: "Lire la révision",
    confirmDelete: (name) => `Supprimer ${name} ? Son contenu sera supprimé.`,
    unchangeable:
      "Cette entrée de connaissance ne peut pas être modifiée depuis la liste.",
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

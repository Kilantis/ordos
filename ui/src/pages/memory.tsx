import {
  Menu,
  type MenuItem,
} from "../../../design-system/src/components/Menu";
import { PageActions } from "../shell/actions";
import { Button } from "../../../design-system/src/components/Button";
import { formatDateTime } from "../format";
import { useState } from "react";
import { Link, useNavigate } from "@tanstack/react-router";
import { useQueryClient } from "@tanstack/react-query";
import type { ApiResult } from "../api/http";
import type { MemoryEnvelope, MemoryWriteResponse } from "../api/contract";
import {
  memory as readMemory,
  memoryContent,
  memoryById,
  memoryContentById,
  memoryIndex,
  memoryAudit,
  memoryRoute,
  locationOf,
  changeMemoryState,
  reindexMemories,
  memoryAuditPermission,
  bareMemoriesPermission,
  memoriesPermission,
} from "../api/memories";
import type { MemoryLocation } from "../api/memories";
import { errorMessage } from "../api/errors";
import { Note } from "../parts/note";
import { EntryLink } from "../parts/markdown";
import { Pagination, usePageCursor } from "../parts/pagination";
import { useApiQuery } from "../shell/queries";
import { useTrail } from "../shell/actions";
import { usePermissions } from "../shell/permissions";
import { EntryContent } from "./entry-content";
import { MemoryEditor } from "./memory-editor";
import { indexStateLabel, scopeLabel, stateLabel } from "./entry-card";
import {
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";
import "./entries.css";

export interface MemoryCitation {
  id?: string;
  revision?: string;
  passage?: string;
}

export function MemoryPage({
  location,
  memoryKey,
  citation,
}: {
  location: MemoryLocation;
  memoryKey: string;
  citation: MemoryCitation;
}) {
  const can = usePermissions();
  const text = useMessages(messages);
  const readable = !citation.id || can(bareMemoriesPermission("get"));
  const metadata = useApiQuery(
    ["memory", location, memoryKey, citation.id],
    () =>
      citation.id ? memoryById(citation.id) : readMemory(location, memoryKey),
    () => false,
    !readable,
  );
  const [loaded, setLoaded] =
    useState<Extract<ApiResult<MemoryEnvelope>, { ok: true }>>();
  if (metadata?.ok && metadata !== loaded) setLoaded(metadata);
  const sameScope =
    loaded?.value.scope.kind === (location.scope ?? "project") &&
    (location.scope !== "element" ||
      (loaded.value.scope.type === location.elementType &&
        loaded.value.scope.id === location.elementId)) &&
    (location.scope !== "run" || loaded.value.scope.id === location.runId) &&
    (location.scope !== "workflow" ||
      loaded.value.scope.id === location.workflowId);
  const current = metadata?.ok
    ? metadata
    : (
          citation.id
            ? loaded?.value.id === citation.id
            : sameScope && loaded?.value.key === memoryKey
        )
      ? loaded
      : undefined;
  if (!readable)
    return <Note>{text.denied}</Note>;
  return (
    <>
      {metadata && !metadata.ok && (
        <Note error>{errorMessage(metadata.error)}</Note>
      )}
      {!current && !metadata && <Note>{text.loading}</Note>}
      {current && (
        <MemoryDetail
          key={current.value.id}
          location={location}
          memoryKey={memoryKey}
          memory={current.value}
          etag={current.etag}
          citation={citation}
        />
      )}
    </>
  );
}

function MemoryDetail({
  location,
  memoryKey,
  memory: item,
  etag,
  citation,
}: {
  location: MemoryLocation;
  memoryKey: string;
  memory: MemoryEnvelope;
  etag?: string;
  citation: MemoryCitation;
}) {
  const can = usePermissions();
  const cache = useQueryClient();
  const navigate = useNavigate();
  const text = useMessages(messages);
  const [editing, setEditing] = useState(false);
  const owner = locationOf(item.scope);
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState("");
  const [history, setHistory] = useState(false);
  useTrail(() => item.title || item.key, [item.id, item.title, item.key]);
  const index = useApiQuery(
    ["memory-index", location, memoryKey],
    () => memoryIndex(location, memoryKey),
    (answer) => answer.ok && answer.value.state === "pending",
    Boolean(citation.id),
  );
  const revision =
    citation.revision === undefined ? item.revision : Number(citation.revision);
  const invalidCitation =
    !Number.isSafeInteger(revision) ||
    revision < 1 ||
    (citation.passage !== undefined && citation.revision === undefined);
  const stale = !invalidCitation && revision !== item.revision;

  async function refresh() {
    await Promise.all([
      cache.invalidateQueries({ queryKey: ["memory", location, memoryKey] }),
      cache.invalidateQueries({
        queryKey: ["memory-index", location, memoryKey],
      }),
      cache.invalidateQueries({ queryKey: ["memories"] }),
      cache.invalidateQueries({ queryKey: ["memory-audit", item.id] }),
      cache.invalidateQueries({ queryKey: ["memory-search"] }),
      cache.invalidateQueries({ queryKey: ["entry-content"] }),
    ]);
  }
  async function current() {
    await refresh();
    await navigate({
      to: "/memories/$key",
      ...memoryRoute(owner, item.key),
      search: { ...memoryRoute(owner, item.key).search, id: citation.id },
    });
  }
  async function action(name: "exclude" | "include" | "delete" | "reindex") {
    if (!etag || busy) return;
    if (
      name === "delete" &&
      !window.confirm(text.confirmDelete(item.title || item.key))
    )
      return;
    setBusy(true);
    setMessage("");
    try {
      const answer =
        name === "reindex"
          ? await reindexMemories(item.id, etag)
          : await changeMemoryState(owner, item.key, etag, name);
      if (!answer.ok) {
        setMessage(errorMessage(answer.error));
        return;
      }
      setMessage(
        name === "reindex" ? text.reindexRequested : text.updatedMemory,
      );
      await refresh();
    } finally {
      setBusy(false);
    }
  }
  async function saved(_result: MemoryWriteResponse) {
    setEditing(false);
    await current();
  }

  const actions: MenuItem[] = [];
  if (
    can(
      memoriesPermission(
        item.state === "excluded" ? "include" : "exclude",
        owner.scope,
      ),
    ) &&
    item.state !== "deleted"
  )
    actions.push({
      key: "exclude",
      label: item.state === "excluded" ? text.include : text.exclude,
      disabled: busy || !etag,
      onSelect: () =>
        void action(item.state === "excluded" ? "include" : "exclude"),
    });
  if (can(bareMemoriesPermission("reindex")) && item.state === "active")
    actions.push({
      key: "reindex",
      label: text.reindex,
      disabled: busy || !etag,
      onSelect: () => void action("reindex"),
    });
  if (
    can(memoriesPermission("delete", owner.scope)) &&
    item.state !== "deleted"
  )
    actions.push({
      key: "delete",
      label: text.delete,
      danger: true,
      disabled: busy || !etag,
      onSelect: () => void action("delete"),
    });
  return (
    <>
      {!editing && (
        <PageActions>
          <Link
            className="ds-button ds-button--quiet"
            to="/memories"
            search={{ ...owner }}
          >
            <span aria-hidden="true">←</span> {text.memories}
          </Link>

          <Button
            variant="quiet"
            type="button"
            disabled={busy}
            onClick={() => void refresh()}
          >
            {text.refresh}
          </Button>
          <div className="entry-page-actions">
            {!stale &&
              !invalidCitation &&
              can(memoriesPermission("update", owner.scope)) && (
                <Button
                  variant="quiet"
                  type="submit"
                  disabled={busy || !etag}
                  onClick={() => setEditing(true)}
                >
                  {text.edit}
                </Button>
              )}
            {actions.length > 0 && (
              <Menu label={text.actions} items={actions} />
            )}
          </div>
        </PageActions>
      )}
      <section
        className="entry-detail"
        aria-label={text.details}
        hidden={editing}
      >
        <h2>{item.title || item.key}</h2>
        <p className="entry__m entry-summary">
          <span>{text.memory}</span>
          <span>{scopeLabel(item.scope)}</span>
          <span>{text.updatedAt(formatDateTime(item.updatedAt))}</span>
        </p>
        <details className="entry-properties">
          <summary>{text.detailsSummary}</summary>
          <dl className="entry-metadata">
            <dt>{text.key}</dt>
            <dd>{item.key}</dd>
            <dt>{text.scope}</dt>
            <dd>{scopeLabel(item.scope)}</dd>
            <dt>{text.currentRevision}</dt>
            <dd>{item.revision}</dd>
            <dt>{text.state}</dt>
            <dd>{stateLabel(item.state)}</dd>
            <dt>{text.language}</dt>
            <dd>{item.language || "—"}</dd>
            <dt>{text.format}</dt>
            <dd>{item.mediaType || "—"}</dd>
            <dt>{text.updated}</dt>
            <dd>
              {formatDateTime(item.updatedAt)} · {item.updatedBy}
            </dd>
            {index?.ok && (
              <>
                <dt>{text.index}</dt>
                <dd>
                  {text.indexed(
                    indexStateLabel(index.value.state),
                    index.value.indexedRevision,
                  )}
                  {index.value.error && <Note error>{index.value.error}</Note>}
                </dd>
              </>
            )}
          </dl>
        </details>
        {!!item.refs?.length && (
          <section aria-label={text.references}>
            <h3>{text.references}</h3>
            <ul>
              {item.refs.map((ref, n) => (
                <li key={n}>
                  <EntryLink href={ref.url}>
                    {[ref.type, ref.id].filter(Boolean).join("/") || ref.url}
                  </EntryLink>
                </li>
              ))}
            </ul>
          </section>
        )}
        {index && !index.ok && <Note error>{errorMessage(index.error)}</Note>}
        {message && <p role="status">{message}</p>}
        {!editing &&
          (invalidCitation ? (
            <Note error>{text.invalidCitation}</Note>
          ) : stale ? (
            <>
              <Note error>{text.staleCitation(revision, item.revision)}</Note>
              <Button
                variant="outline"
                type="submit"
                onClick={() => void current()}
              >
                {text.readCurrent}
              </Button>
            </>
          ) : item.state === "deleted" ? (
            <Note>{text.deletedContent}</Note>
          ) : (
            <EntryContent
              cacheKey={["memories", location, memoryKey, citation.id]}
              resource="memory"
              label={text.content}
              read={(revision, offset, limit) =>
                citation.id
                  ? memoryContentById(citation.id, revision, offset, limit)
                  : memoryContent(
                      location,
                      memoryKey,
                      revision,
                      offset,
                      citation.passage,
                      undefined,
                      limit,
                    )
              }
              revision={revision}
              mediaType={item.mediaType}
              passage={citation.id ? undefined : citation.passage}
              onCurrent={() => void current()}
            />
          ))}
        {can(memoryAuditPermission) && (
          <Button
            variant="outline"
            type="submit"
            onClick={() => setHistory(!history)}
          >
            {history ? text.hideHistory : text.showHistory}
          </Button>
        )}
        {history && can(memoryAuditPermission) && (
          <MemoryHistory id={item.id} />
        )}
      </section>
      {editing && etag && (
        <MemoryEditor
          location={location}
          initial={{ memory: item, etag }}
          onSaved={(result) => void saved(result)}
          onCancel={() => setEditing(false)}
        />
      )}
    </>
  );
}

function MemoryHistory({ id }: { id: string }) {
  const text = useMessages(messages);
  const position = usePageCursor(id);
  const answer = useApiQuery(
    ["memory-audit", id, position.cursor, position.limit],
    () => memoryAudit(id, position.cursor, position.limit),
    () => false,
  );
  return (
    <section className="entry-history" aria-label={text.historyLabel}>
      <h3>{text.history}</h3>
      {!answer && <Note>{text.loadingHistory}</Note>}
      {answer && !answer.ok && <Note error>{errorMessage(answer.error)}</Note>}
      {answer?.ok && (
        <>
          <ul>
            {answer.value.items.map((event, at) => (
              <li key={at}>
                {formatDateTime(event.at)} · {event.actor} · {event.action} ·{" "}
                {text.revision(event.revision)}
              </li>
            ))}
          </ul>
          <Pagination position={position} next={answer.value.next} />
        </>
      )}
    </section>
  );
}

export function NewMemory({ location }: { location: MemoryLocation }) {
  const can = usePermissions();
  const navigate = useNavigate();
  const cache = useQueryClient();
  const text = useMessages(messages);
  const allowed = can(memoriesPermission("update", location.scope));
  if (allowed === undefined) return <Note>{text.loadingPermissions}</Note>;
  if (!allowed) return <Note>{text.createDenied}</Note>;
  return (
    <MemoryEditor
      location={location}
      onCancel={() => void navigate({ to: "/memories", search: {} })}
      onSaved={(result) => {
        void cache.invalidateQueries({ queryKey: ["memories"] });
        void navigate({
          to: "/memories/$key",
          ...memoryRoute(locationOf(result.scope), result.key),
        });
      }}
    />
  );
}

const messages = defineMessages({
  en: {
    denied: "You do not have permission to read this memory.",
    loading: "Loading memory…",
    confirmDelete: (name: string) =>
      `Delete ${name}? Its content will be removed.`,
    reindexRequested: "Reindexing requested.",
    updatedMemory: "Memory updated.",
    include: "Include",
    exclude: "Exclude",
    reindex: "Rebuild search index",
    delete: "Delete memory",
    memories: "Memories",
    refresh: "Refresh",
    edit: "Edit memory",
    actions: "Memory actions",
    details: "Memory details",
    memory: "Memory",
    updatedAt: (at: string) => `Updated ${at}`,
    detailsSummary: "Details",
    key: "Key",
    scope: "Scope",
    currentRevision: "Current revision",
    state: "State",
    language: "Language",
    format: "Format",
    updated: "Updated",
    index: "Index",
    indexed: (state: string, revision: number) =>
      `${state} · indexed revision ${revision}`,
    references: "References",
    invalidCitation:
      "Invalid memory citation. A passage requires its revision.",
    staleCitation: (revision: number, current: number) =>
      `This citation refers to revision ${revision}. The current revision is ${current}.`,
    readCurrent: "Read current revision",
    deletedContent:
      "The content was deleted. Publishing again at this scope and key replaces it.",
    content: "Memory content",
    hideHistory: "Hide history",
    showHistory: "Show history",
    historyLabel: "Memory history",
    history: "History",
    loadingHistory: "Loading history…",
    revision: (revision: number) => `revision ${revision}`,
    loadingPermissions: "Loading permissions…",
    createDenied: "Memory creation requires write permission.",
  },
  fr: {
    denied: "Vous n'avez pas la permission de lire cette mémoire.",
    loading: "Chargement de la mémoire…",
    confirmDelete: (name) => `Supprimer ${name} ? Son contenu sera supprimé.`,
    reindexRequested: "Réindexation demandée.",
    updatedMemory: "Mémoire mise à jour.",
    include: "Inclure",
    exclude: "Exclure",
    reindex: "Reconstruire l'index de recherche",
    delete: "Supprimer la mémoire",
    memories: "Mémoires",
    refresh: "Actualiser",
    edit: "Modifier la mémoire",
    actions: "Actions de la mémoire",
    details: "Détails de la mémoire",
    memory: "Mémoire",
    updatedAt: (at) => `Mis à jour le ${at}`,
    detailsSummary: "Détails",
    key: "Clé",
    scope: "Portée",
    currentRevision: "Révision actuelle",
    state: "État",
    language: "Langue",
    format: "Format",
    updated: "Mise à jour",
    index: "Index",
    indexed: (state, revision) => `${state} · révision indexée ${revision}`,
    references: "Références",
    invalidCitation:
      "Citation de mémoire invalide. Un passage nécessite sa révision.",
    staleCitation: (revision, current) =>
      `Cette citation fait référence à la révision ${revision}. La révision actuelle est la ${current}.`,
    readCurrent: "Lire la révision actuelle",
    deletedContent:
      "Le contenu a été supprimé. Une nouvelle publication avec cette portée et cette clé le remplace.",
    content: "Contenu de la mémoire",
    hideHistory: "Masquer l'historique",
    showHistory: "Afficher l'historique",
    historyLabel: "Historique de la mémoire",
    history: "Historique",
    loadingHistory: "Chargement de l'historique…",
    revision: (revision) => `révision ${revision}`,
    loadingPermissions: "Chargement des permissions…",
    createDenied:
      "La création d'une mémoire nécessite la permission d'écriture.",
  },
});

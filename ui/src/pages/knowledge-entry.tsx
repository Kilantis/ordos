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
import type { KnowledgeEnvelope } from "../api/contract";
import {
  knowledgeEntry as readKnowledgeEntry,
  knowledgeContent,
  knowledgeEntryById,
  knowledgeContentById,
  knowledgeEntryIndex,
  knowledgeAudit,
  knowledgeRoute,
  locationOf,
  changeKnowledgeState,
  reindexKnowledge,
  knowledgeAuditPermission,
  bareKnowledgePermission,
  knowledgePermission,
} from "../api/knowledge";
import type { KnowledgeLocation } from "../api/knowledge";
import { errorMessage } from "../api/errors";
import { Note } from "../parts/note";
import { EntryLink } from "../parts/markdown";
import { Pagination, usePageCursor } from "../parts/pagination";
import { useApiQuery } from "../shell/queries";
import { useTrail } from "../shell/actions";
import { usePermissions } from "../shell/permissions";
import { EntryContent } from "./entry-content";
import { indexStateLabel, scopeLabel, stateLabel } from "./entry-card";
import {
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";
import "./entries.css";

export interface KnowledgeCitation {
  id?: string;
  revision?: string;
  passage?: string;
}

export function KnowledgeEntryPage({
  location,
  entryKey,
  citation,
}: {
  location: KnowledgeLocation;
  entryKey: string;
  citation: KnowledgeCitation;
}) {
  const can = usePermissions();
  const text = useMessages(messages);
  const readable = !citation.id || can(bareKnowledgePermission("get"));
  const metadata = useApiQuery(
    ["knowledge-entry", location, entryKey, citation.id],
    () =>
      citation.id
        ? knowledgeEntryById(citation.id)
        : readKnowledgeEntry(location, entryKey),
    () => false,
    !readable,
  );
  const [loaded, setLoaded] =
    useState<Extract<ApiResult<KnowledgeEnvelope>, { ok: true }>>();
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
            : sameScope && loaded?.value.key === entryKey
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
        <KnowledgeEntryDetail
          key={current.value.id}
          location={location}
          entryKey={entryKey}
          entry={current.value}
          etag={current.etag}
          citation={citation}
        />
      )}
    </>
  );
}

function KnowledgeEntryDetail({
  location,
  entryKey,
  entry,
  etag,
  citation,
}: {
  location: KnowledgeLocation;
  entryKey: string;
  entry: KnowledgeEnvelope;
  etag?: string;
  citation: KnowledgeCitation;
}) {
  const can = usePermissions();
  const cache = useQueryClient();
  const navigate = useNavigate();
  const text = useMessages(messages);
  const owner = locationOf(entry.scope);
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState("");
  const [history, setHistory] = useState(false);
  useTrail(() => entry.title || entry.key, [entry.id, entry.title, entry.key]);
  const index = useApiQuery(
    ["knowledge-index", location, entryKey],
    () => knowledgeEntryIndex(location, entryKey),
    (answer) => answer.ok && answer.value.state === "pending",
    Boolean(citation.id),
  );
  const revision =
    citation.revision === undefined
      ? entry.revision
      : Number(citation.revision);
  const invalidCitation =
    !Number.isSafeInteger(revision) ||
    revision < 1 ||
    (citation.passage !== undefined && citation.revision === undefined);
  const stale = !invalidCitation && revision !== entry.revision;

  async function refresh() {
    await Promise.all([
      cache.invalidateQueries({
        queryKey: ["knowledge-entry", location, entryKey, citation.id],
      }),
      cache.invalidateQueries({
        queryKey: ["knowledge-index", location, entryKey],
      }),
      cache.invalidateQueries({ queryKey: ["knowledge"] }),
      cache.invalidateQueries({ queryKey: ["knowledge-audit", entry.id] }),
      cache.invalidateQueries({ queryKey: ["knowledge-search"] }),
      cache.invalidateQueries({ queryKey: ["entry-content"] }),
    ]);
  }
  async function current() {
    await refresh();
    await navigate({
      to: "/knowledge/$key",
      ...knowledgeRoute(owner, entry.key),
      search: {
        ...knowledgeRoute(owner, entry.key).search,
        id: citation.id,
      },
    });
  }
  async function action(name: "exclude" | "include" | "delete" | "reindex") {
    if (!etag || busy) return;
    if (
      name === "delete" &&
      !window.confirm(text.confirmDelete(entry.title || entry.key))
    )
      return;
    setBusy(true);
    setMessage("");
    try {
      const answer =
        name === "reindex"
          ? await reindexKnowledge(entry.id, etag)
          : await changeKnowledgeState(owner, entry.key, etag, name);
      if (!answer.ok) {
        setMessage(errorMessage(answer.error));
        return;
      }
      setMessage(
        name === "reindex" ? text.reindexRequested : text.updatedEntry,
      );
      await refresh();
    } finally {
      setBusy(false);
    }
  }

  const actions: MenuItem[] = [];
  if (
    can(
      knowledgePermission(
        entry.state === "excluded" ? "include" : "exclude",
        owner.scope,
      ),
    ) &&
    entry.state !== "deleted"
  )
    actions.push({
      key: "exclude",
      label: entry.state === "excluded" ? text.include : text.exclude,
      disabled: busy || !etag,
      onSelect: () =>
        void action(entry.state === "excluded" ? "include" : "exclude"),
    });
  if (can(bareKnowledgePermission("reindex")) && entry.state === "active")
    actions.push({
      key: "reindex",
      label: text.reindex,
      disabled: busy || !etag,
      onSelect: () => void action("reindex"),
    });
  if (
    can(knowledgePermission("delete", owner.scope)) &&
    entry.state !== "deleted"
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
      <PageActions>
        <Link
          className="ds-button ds-button--quiet"
          to="/knowledge"
          search={{ ...owner }}
        >
          <span aria-hidden="true">←</span> {text.knowledge}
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
          {actions.length > 0 && (
            <Menu label={text.actions} items={actions} />
          )}
        </div>
      </PageActions>
      <section className="entry-detail" aria-label={text.details}>
        <h2>{entry.title || entry.key}</h2>
        <p className="entry__m entry-summary">
          <span>{text.entry}</span>
          <span>{scopeLabel(entry.scope)}</span>
          <span>{text.updatedAt(formatDateTime(entry.updatedAt))}</span>
        </p>
        <details className="entry-properties">
          <summary>{text.detailsSummary}</summary>
          <dl className="entry-metadata">
            <dt>{text.key}</dt>
            <dd>{entry.key}</dd>
            <dt>{text.scope}</dt>
            <dd>{scopeLabel(entry.scope)}</dd>
            <dt>{text.currentRevision}</dt>
            <dd>{entry.revision}</dd>
            <dt>{text.state}</dt>
            <dd>{stateLabel(entry.state)}</dd>
            <dt>{text.language}</dt>
            <dd>{entry.language || "—"}</dd>
            <dt>{text.format}</dt>
            <dd>{entry.mediaType || "—"}</dd>
            <dt>{text.updated}</dt>
            <dd>
              {formatDateTime(entry.updatedAt)} · {entry.updatedBy}
            </dd>
            {entry.source && (
              <>
                <dt>{text.source}</dt>
                <dd>
                  <EntryLink href={entry.source.url}>
                    {entry.source.name} · {entry.source.id}
                    {entry.source.version ? ` · ${entry.source.version}` : ""}
                  </EntryLink>
                </dd>
              </>
            )}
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
        {!!entry.refs?.length && (
          <section aria-label={text.references}>
            <h3>{text.references}</h3>
            <ul>
              {entry.refs.map((ref, n) => (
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
        {invalidCitation ? (
          <Note error>{text.invalidCitation}</Note>
        ) : stale ? (
          <>
            <Note error>{text.staleCitation(revision, entry.revision)}</Note>
            <Button
              variant="outline"
              type="submit"
              onClick={() => void current()}
            >
              {text.readCurrent}
            </Button>
          </>
        ) : entry.state === "deleted" ? (
          <Note>{text.deletedContent}</Note>
        ) : (
          <EntryContent
            cacheKey={["knowledge", location, entryKey, citation.id]}
            resource="knowledge"
            read={(revision, offset, limit) =>
              citation.id
                ? knowledgeContentById(citation.id, revision, offset, limit)
                : knowledgeContent(
                    location,
                    entryKey,
                    revision,
                    offset,
                    citation.passage,
                    undefined,
                    limit,
                  )
            }
            revision={revision}
            mediaType={entry.mediaType}
            passage={citation.id ? undefined : citation.passage}
            onCurrent={() => void current()}
          />
        )}
        {can(knowledgeAuditPermission) && (
          <Button
            variant="outline"
            type="submit"
            onClick={() => setHistory(!history)}
          >
            {history ? text.hideHistory : text.showHistory}
          </Button>
        )}
        {history && can(knowledgeAuditPermission) && (
          <KnowledgeEntryHistory id={entry.id} />
        )}
      </section>
    </>
  );
}

function KnowledgeEntryHistory({ id }: { id: string }) {
  const text = useMessages(messages);
  const position = usePageCursor(id);
  const answer = useApiQuery(
    ["knowledge-audit", id, position.cursor, position.limit],
    () => knowledgeAudit(id, position.cursor, position.limit),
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

const messages = defineMessages({
  en: {
    denied: "You do not have permission to read this knowledge entry.",
    loading: "Loading knowledge entry…",
    confirmDelete: (name: string) =>
      `Delete ${name}? Its content will be removed.`,
    reindexRequested: "Reindexing requested.",
    updatedEntry: "Knowledge entry updated.",
    include: "Include",
    exclude: "Exclude",
    reindex: "Rebuild search index",
    delete: "Delete knowledge entry",
    knowledge: "Knowledge",
    refresh: "Refresh",
    actions: "Knowledge entry actions",
    details: "Knowledge entry details",
    entry: "Knowledge entry",
    updatedAt: (at: string) => `Updated ${at}`,
    detailsSummary: "Details",
    key: "Key",
    scope: "Scope",
    currentRevision: "Current revision",
    state: "State",
    language: "Language",
    format: "Format",
    updated: "Updated",
    source: "Source",
    index: "Index",
    indexed: (state: string, revision: number) =>
      `${state} · indexed revision ${revision}`,
    references: "References",
    invalidCitation:
      "Invalid knowledge citation. A passage requires its revision.",
    staleCitation: (revision: number, current: number) =>
      `This citation refers to revision ${revision}. The current revision is ${current}.`,
    readCurrent: "Read current revision",
    deletedContent:
      "The content was deleted. Publishing again at this scope and key replaces it.",
    hideHistory: "Hide history",
    showHistory: "Show history",
    historyLabel: "Knowledge entry history",
    history: "History",
    loadingHistory: "Loading history…",
    revision: (revision: number) => `revision ${revision}`,
  },
  fr: {
    denied:
      "Vous n'avez pas la permission de lire cette entrée de connaissance.",
    loading: "Chargement de l'entrée de connaissance…",
    confirmDelete: (name) => `Supprimer ${name} ? Son contenu sera supprimé.`,
    reindexRequested: "Réindexation demandée.",
    updatedEntry: "Entrée de connaissance mise à jour.",
    include: "Inclure",
    exclude: "Exclure",
    reindex: "Reconstruire l'index de recherche",
    delete: "Supprimer l'entrée de connaissance",
    knowledge: "Connaissances",
    refresh: "Actualiser",
    actions: "Actions de l'entrée de connaissance",
    details: "Détails de l'entrée de connaissance",
    entry: "Entrée de connaissance",
    updatedAt: (at) => `Mis à jour le ${at}`,
    detailsSummary: "Détails",
    key: "Clé",
    scope: "Portée",
    currentRevision: "Révision actuelle",
    state: "État",
    language: "Langue",
    format: "Format",
    updated: "Mise à jour",
    source: "Source",
    index: "Index",
    indexed: (state, revision) => `${state} · révision indexée ${revision}`,
    references: "Références",
    invalidCitation:
      "Citation de connaissance invalide. Un passage nécessite sa révision.",
    staleCitation: (revision, current) =>
      `Cette citation fait référence à la révision ${revision}. La révision actuelle est la ${current}.`,
    readCurrent: "Lire la révision actuelle",
    deletedContent:
      "Le contenu a été supprimé. Une nouvelle publication avec cette portée et cette clé le remplace.",
    hideHistory: "Masquer l'historique",
    showHistory: "Afficher l'historique",
    historyLabel: "Historique de l'entrée de connaissance",
    history: "Historique",
    loadingHistory: "Chargement de l'historique…",
    revision: (revision) => `révision ${revision}`,
  },
});

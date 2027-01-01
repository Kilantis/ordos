import { useEffect, useState, type ReactElement } from "react";
import { Link, useNavigate } from "@tanstack/react-router";
import { useQueryClient } from "@tanstack/react-query";
import { Button } from "../../../design-system/src/components/Button";
import { Dialog } from "../../../design-system/src/components/Dialog";
import { Tabs } from "../../../design-system/src/components/Tabs";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import type { Element } from "../api/api";
import { errorMessage } from "../api/errors";
import {
  closeElement,
  elementDetail,
  elementRuns,
  openElement,
  type Author,
  type ElementDetail,
} from "../api/element-page";
import {
  elapsedSeconds,
  formatArms,
  formatDateTime,
  formatDuration,
  formatMoney,
  formatRelative,
  formatTokens,
} from "../format";
import { Note } from "../parts/note";
import { stateName } from "../parts/pill";
import { useTrail } from "../shell/actions";
import { useTitle } from "../shell/heading";
import { useAllowed } from "../shell/permissions";
import { useApiQuery } from "../shell/queries";
import { useWorkflowNames, workflowTitle } from "../shell/workflow-names";
import { ElementConversations } from "./conversations";
import { ElementFiles } from "./files";
import { ElementMemory } from "./entries";
import {
  ElementRunLink,
  ElementRunsTab,
  ElementStatisticsTab,
  OriginText,
} from "./element-runs";
import { ElementTracking } from "./element-tracking";
import { listSearch, type ElementListSearch } from "./elements";
import "./element.css";

const tabs = [
  "overview",
  "runs",
  "statistics",
  "files",
  "memory",
  "conversations",
] as const;
export type ElementTab = (typeof tabs)[number];

export interface ElementPageSearch extends ElementListSearch {
  tab?: ElementTab;
}

export function readElementTab(value: unknown): ElementTab | undefined {
  return tabs.includes(value as ElementTab) && value !== "overview"
    ? (value as ElementTab)
    : undefined;
}

export function ElementPage({
  element,
  search,
}: {
  element: Element;
  search: ElementPageSearch;
}): ReactElement {
  const text = useMessages(messages);
  const answer = useApiQuery(
    ["element", element.type, element.id],
    () => elementDetail(element),
    (result) => result.ok && result.value.active.length > 0,
  );
  const identity = `${element.type}/${element.id}`;
  useTrail(() => <>{identity}</>, [identity]);
  useTitle(answer?.ok && answer.value.title ? answer.value.title : identity);
  const back = listSearch(search);
  if (answer === undefined) return <Note>{text.loading}</Note>;
  if (!answer.ok) {
    return (
      <div className="elp">
        <BackLink search={back} />
        <Note error>{errorMessage(answer.error)}</Note>
      </div>
    );
  }
  return (
    <ElementView
      key={identity}
      element={element}
      detail={answer.value}
      search={search}
      back={back}
    />
  );
}

function BackLink({ search }: { search: ElementListSearch }): ReactElement {
  const text = useMessages(messages);
  if (!useAllowed()("query-elements")) return <></>;
  return (
    <Link className="elp__back" to="/elements" search={search}>
      ← {text.elements}
    </Link>
  );
}

function ElementView({
  element,
  detail,
  search,
  back,
}: {
  element: Element;
  detail: ElementDetail;
  search: ElementPageSearch;
  back: ElementListSearch;
}): ReactElement {
  const text = useMessages(messages);
  const can = useAllowed();
  const navigate = useNavigate();
  const cache = useQueryClient();
  const [statusDialog, setStatusDialog] = useState<"close" | "open">();
  const available = [
    { key: "overview", label: text.overview },
    ...(can("list-element-runs") ? [{ key: "runs", label: text.runs }] : []),
    ...(can("read-element-statistics")
      ? [{ key: "statistics", label: text.statistics }]
      : []),
    ...(can("list-context-files") ? [{ key: "files", label: text.files }] : []),
    ...(can("list-context-memories") ||
    can("write-context-memories") ||
    can("search-contexts")
      ? [{ key: "memory", label: text.memory }]
      : []),
    ...(can("list-conversations")
      ? [{ key: "conversations", label: text.conversations }]
      : []),
  ];
  const tab =
    available.find((item) => item.key === search.tab)?.key ?? "overview";
  const closed = detail.status === "closed";
  const mayChangeStatus = can(closed ? "open-element" : "close-element");

  async function refresh(): Promise<void> {
    await cache.invalidateQueries({
      queryKey: ["element", element.type, element.id],
    });
    await cache.invalidateQueries({ queryKey: ["element-rows"] });
    await cache.invalidateQueries({
      queryKey: ["element-runs", element.type, element.id],
    });
  }
  function show(next: ElementTab): void {
    void navigate({
      to: "/elements/$type/$id",
      params: element,
      search: { ...back, tab: next === "overview" ? undefined : next },
      replace: true,
    });
  }

  return (
    <div className="elp">
      <BackLink search={back} />
      <header className="elp__hero">
        <div className="elp__identity">
          <p className="elp__kicker">
            <span className="elp__type">{detail.type}</span>
            <span className="elp__id">{detail.id}</span>
          </p>
          <h1 className="elp__title">
            {detail.title ?? `${detail.type}/${detail.id}`}
          </h1>
          <p className="elp__meta">
            {detail.link && (
              <a href={detail.link} target="_blank" rel="noreferrer">
                {hostOf(detail.link)} ↗
              </a>
            )}
            <StatusLine detail={detail} />
            <span>
              {text.lastActivity(formatRelative(detail.lastActivityAt))}
            </span>
            {detail.arms && <span>{text.arms(formatArms(detail.arms))}</span>}
          </p>
        </div>
        <div className="elp__actions">
          <span className={`elp__pill elp__pill--${detail.status}`}>
            <span className="elp__pill-dot" aria-hidden="true" />
            {closed ? text.closed : text.open}
          </span>
          {detail.awaitingPerson > 0 && (
            <span
              className="elp__pill elp__pill--todo"
              title={text.awaiting(detail.awaitingPerson)}
            >
              {text.toHandle(detail.awaitingPerson)}
            </span>
          )}
          {mayChangeStatus && (
            <Button
              variant="outline"
              onClick={() => setStatusDialog(closed ? "open" : "close")}
            >
              {closed ? text.reopen : text.close}
            </Button>
          )}
        </div>
      </header>

      <Tabs
        label={text.sections}
        active={tab}
        onChange={(next) => show(next as ElementTab)}
        tabs={available}
      >
        <div className="elp__panel">
          {tab === "overview" && (
            <>
              <Figures detail={detail} />
              <div className="elp__columns">
                {can("list-element-entries") && (
                  <ElementTracking element={element} closed={closed} />
                )}
                <aside className="elp__rail">
                  <Live element={element} detail={detail} />
                  {can("list-element-runs") && (
                    <History element={element} onAll={() => show("runs")} />
                  )}
                </aside>
              </div>
            </>
          )}
          {tab === "runs" && <ElementRunsTab element={element} />}
          {tab === "statistics" && (
            <ElementStatisticsTab element={element} detail={detail} />
          )}
          {tab === "files" && (
            <ElementFiles element={`${element.type}/${element.id}`} />
          )}
          {tab === "memory" && (
            <ElementMemory element={`${element.type}/${element.id}`} />
          )}
          {tab === "conversations" && (
            <ElementConversations
              elementType={element.type}
              elementId={element.id}
            />
          )}
        </div>
      </Tabs>

      {statusDialog && (
        <StatusDialog
          element={element}
          closing={statusDialog === "close"}
          onDone={async (changed) => {
            setStatusDialog(undefined);
            if (changed) await refresh();
          }}
        />
      )}
    </div>
  );
}

function StatusLine({ detail }: { detail: ElementDetail }): ReactElement {
  const text = useMessages(messages);
  const names = useWorkflowNames();
  const who = authorName(detail.statusBy, names, text.migration);
  const since = formatRelative(detail.statusChangedAt);
  return (
    <span title={formatDateTime(detail.statusChangedAt)}>
      {detail.status === "open"
        ? text.openedAt(since)
        : text.closedBy(since, who)}
      {detail.statusNote ? ` · « ${detail.statusNote} »` : ""}
    </span>
  );
}

export function authorName(
  author: Author | undefined,
  names: ReadonlyMap<string, string>,
  project: string,
): string {
  if (!author) return project;
  if (author.kind === "person") return author.name ?? author.id ?? project;
  if (author.kind === "run")
    return workflowTitle(author.workflow ?? author.run ?? "", names);
  return project;
}

function Figures({ detail }: { detail: ElementDetail }): ReactElement {
  const text = useMessages(messages);
  const span = elapsedSeconds(detail.firstRunAt, detail.closedAt);
  const cards: {
    key: string;
    label: string;
    value: string;
    note?: string;
    gauge?: number;
  }[] = [
    {
      key: "cost",
      label: text.cost,
      value: Object.keys(detail.costs).length ? formatMoney(detail.costs) : "—",
      note: text.runCount(detail.runs),
    },
    {
      key: "tokens",
      label: text.tokens,
      value:
        Number(detail.tokens) > 0 ? formatTokens(Number(detail.tokens)) : "—",
    },
    {
      key: "compute",
      label: text.compute,
      value: detail.computeSeconds
        ? formatDuration(detail.computeSeconds)
        : "—",
      note: span === undefined ? undefined : text.elapsed(formatDuration(span)),
    },
    ...detail.counters.map((counter) => {
      const number = Number(counter.value);
      return {
        key: `counter:${counter.key}`,
        label: counter.title,
        value:
          counter.value === undefined
            ? "—"
            : formatNumber(counter.value) +
              (counter.unit ? ` ${counter.unit}` : ""),
        note:
          counter.unit === "%" && counter.value !== undefined
            ? undefined
            : counter.mode === "last"
              ? text.lastValue
              : text.total,
        gauge:
          counter.unit === "%" && Number.isFinite(number)
            ? Math.max(0, Math.min(100, number))
            : undefined,
      };
    }),
  ];
  return (
    <dl className="elp__figures" aria-label={text.figures}>
      {cards.map((card) => (
        <div className="elp__figure" key={card.key}>
          <dt>{card.label}</dt>
          <dd>{card.value}</dd>
          {card.gauge !== undefined && (
            <span className="elp__gauge" aria-hidden="true">
              <i style={{ width: `${card.gauge}%` }} />
            </span>
          )}
          {card.note && <span className="elp__figure-note">{card.note}</span>}
        </div>
      ))}
    </dl>
  );
}

// Re-render every second while something runs, so timers advance.
function useNow(active: boolean): number {
  const [now, setNow] = useState(Date.now());
  useEffect(() => {
    if (!active) return;
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [active]);
  return now;
}

function Live({
  element,
  detail,
}: {
  element: Element;
  detail: ElementDetail;
}): ReactElement {
  const text = useMessages(messages);
  const names = useWorkflowNames();
  const started = detail.active.filter((run) => run.state !== "queued");
  const queued = detail.active.filter((run) => run.state === "queued");
  const now = useNow(started.length > 0);
  return (
    <section className="elp__card elp__live" aria-label={text.live}>
      <h2 className="elp__card-title">
        {started.length > 0 && (
          <span className="elp__pulse" aria-hidden="true" />
        )}
        {text.live}
      </h2>
      {detail.active.length === 0 && (
        <p className="elp__quiet">{text.nothingRunning}</p>
      )}
      {started.map((run) => (
        <article key={run.id} className={`elp__run elp__run--${run.state}`}>
          <div className="elp__run-top">
            <ElementRunLink id={run.id}>
              {workflowTitle(run.workflow, names)}
            </ElementRunLink>
            <span className="elp__timer">
              {run.state === "paused"
                ? text.paused
                : formatDuration(
                    Math.max(
                      0,
                      Math.round((now - Date.parse(run.since)) / 1000),
                    ),
                  )}
            </span>
          </div>
          {run.steps && run.steps.length > 0 ? (
            <ol className="elp__steps" aria-label={text.progress}>
              {run.steps.map((step) => (
                <li
                  key={step.name}
                  className={`elp__step elp__step--${step.state}`}
                >
                  <span className="elp__step-dot" aria-hidden="true" />
                  <span className="elp__step-name" title={step.name}>
                    {step.name}
                  </span>
                </li>
              ))}
            </ol>
          ) : (
            run.step && <p className="elp__quiet">{run.step}</p>
          )}
          {run.origin && <OriginText origin={run.origin} element={element} />}
        </article>
      ))}
      {queued.length > 0 && (
        <ul className="elp__queue" aria-label={text.queue}>
          {queued.map((run) => (
            <li key={run.id}>
              <span className="elp__queue-dot" aria-hidden="true" />
              {text.queuedRun}{" "}
              <ElementRunLink id={run.id}>
                {workflowTitle(run.workflow, names)}
              </ElementRunLink>
              {run.origin && (
                <>
                  {" · "}
                  <OriginText origin={run.origin} element={element} plain />
                </>
              )}
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}

function History({
  element,
  onAll,
}: {
  element: Element;
  onAll: () => void;
}): ReactElement | null {
  const text = useMessages(messages);
  const names = useWorkflowNames();
  const answer = useApiQuery(
    ["element-runs", element.type, element.id],
    () => elementRuns(element),
    () => true,
  );
  if (answer === undefined) return <Note>{text.loading}</Note>;
  if (!answer.ok) return <Note error>{errorMessage(answer.error)}</Note>;
  const finished = answer.value.runs.filter(
    (run) =>
      run.state !== "queued" &&
      run.state !== "running" &&
      run.state !== "paused",
  );
  if (finished.length === 0) return null;
  return (
    <section className="elp__card elp__history" aria-label={text.history}>
      <h2 className="elp__card-title">{text.history}</h2>
      <ol>
        {finished.slice(0, 6).map((run) => {
          const seconds = elapsedSeconds(run.startedAt, run.endedAt);
          return (
            <li key={run.id} className={`elp__past elp__past--${run.state}`}>
              <div className="elp__past-top">
                <ElementRunLink id={run.id}>
                  {workflowTitle(run.workflow, names)}
                </ElementRunLink>
                <time dateTime={run.endedAt}>
                  {run.endedAt ? formatRelative(run.endedAt) : ""}
                </time>
              </div>
              <p className="elp__past-meta">
                {[
                  run.state === "succeeded" ? undefined : stateName(run.state),
                  seconds === undefined ? undefined : formatDuration(seconds),
                  Object.keys(run.costs).length
                    ? formatMoney(run.costs)
                    : undefined,
                ]
                  .filter(Boolean)
                  .join(" · ")}
                {run.origin && (
                  <>
                    {" · "}
                    <OriginText origin={run.origin} element={element} plain />
                  </>
                )}
              </p>
            </li>
          );
        })}
      </ol>
      <button type="button" className="elp__more" onClick={onAll}>
        {text.allRuns} →
      </button>
    </section>
  );
}

function StatusDialog({
  element,
  closing,
  onDone,
}: {
  element: Element;
  closing: boolean;
  onDone: (changed: boolean) => void;
}): ReactElement {
  const text = useMessages(messages);
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  async function submit(): Promise<void> {
    setBusy(true);
    setError("");
    const answer = closing
      ? await closeElement(element, note.trim())
      : await openElement(element, note.trim());
    setBusy(false);
    if (!answer.ok) {
      setError(errorMessage(answer.error));
      return;
    }
    onDone(true);
  }
  return (
    <Dialog
      open
      beforeClose={() => !busy}
      title={closing ? text.closeTitle : text.reopenTitle}
      description={closing ? text.closeHelp : text.reopenHelp}
      onClose={() => {
        if (!busy) onDone(false);
      }}
      footer={
        <>
          <Button
            variant="primary"
            disabled={busy}
            onClick={() => void submit()}
          >
            {closing ? text.close : text.reopen}
          </Button>
          <Button variant="quiet" disabled={busy} onClick={() => onDone(false)}>
            {text.cancel}
          </Button>
        </>
      }
    >
      <div className="fld">
        <label className="fld__k" htmlFor="element-status-note">
          {text.note}
        </label>
        <textarea
          id="element-status-note"
          rows={3}
          disabled={busy}
          value={note}
          placeholder={closing ? text.closePlaceholder : ""}
          onChange={(event) => setNote(event.target.value)}
        />
      </div>
      {error && (
        <p className="elp__error" role="alert">
          {error}
        </p>
      )}
    </Dialog>
  );
}

function hostOf(link: string): string {
  try {
    return new URL(link).host;
  } catch {
    return link;
  }
}

export function formatNumber(value: string): string {
  const number = Number(value);
  if (!Number.isFinite(number)) return value;
  return new Intl.NumberFormat(undefined, {
    maximumFractionDigits: 1,
  }).format(number);
}

const messages = defineMessages({
  en: {
    elements: "Elements",
    loading: "Loading the element…",
    close: "Close the element",
    reopen: "Reopen the element",
    closeTitle: "Close this element",
    reopenTitle: "Reopen this element",
    closeHelp:
      "Running workflows continue and entries keep their current state. Open entries no longer count as awaiting a person.",
    reopenHelp: "The element appears again among open elements.",
    closePlaceholder: "For example: merged into develop",
    note: "Note (optional)",
    cancel: "Cancel",
    open: "Open",
    closed: "Closed",
    openedAt: (since: string) => `Opened ${since}`,
    closedBy: (since: string, who: string) => `Closed ${since} by ${who}`,
    lastActivity: (since: string) => `Last activity ${since}`,
    arms: (arms: string) => `Experiments: ${arms}`,
    migration: "ordos",
    awaiting: (count: number) =>
      count === 1
        ? "1 entry awaits a person"
        : `${count} entries await a person`,
    toHandle: (count: number) => `${count} to handle`,
    figures: "Figures",
    cost: "Cost",
    tokens: "Tokens",
    compute: "Compute time",
    elapsed: (duration: string) => `over ${duration} elapsed`,
    runCount: (count: number) => (count === 1 ? "1 run" : `${count} runs`),
    lastValue: "latest value",
    total: "total",
    live: "Live",
    nothingRunning: "Nothing runs on this element.",
    paused: "paused",
    progress: "Progress",
    queue: "Queued runs",
    queuedRun: "Queued:",
    history: "History",
    allRuns: "See all runs",
    sections: "Element sections",
    overview: "Overview",
    runs: "Runs",
    statistics: "Statistics",
    files: "Files",
    memory: "Memory",
    conversations: "Conversations",
  },
  fr: {
    elements: "Éléments",
    loading: "Chargement de l'élément…",
    close: "Fermer l'élément",
    reopen: "Rouvrir l'élément",
    closeTitle: "Fermer cet élément",
    reopenTitle: "Rouvrir cet élément",
    closeHelp:
      "Les workflows en cours continuent et les entrées restent telles quelles ; les entrées ouvertes ne comptent plus comme attentes.",
    reopenHelp: "L'élément revient parmi les éléments ouverts.",
    closePlaceholder: "Par exemple : fusionné dans develop",
    note: "Note (facultative)",
    cancel: "Annuler",
    open: "Ouvert",
    closed: "Fermé",
    openedAt: (since) => `Ouvert ${since}`,
    closedBy: (since, who) => `Fermé ${since} par ${who}`,
    lastActivity: (since) => `Dernière activité ${since}`,
    arms: (arms) => `Expériences : ${arms}`,
    migration: "ordos",
    awaiting: (count) =>
      count <= 1
        ? `${count} entrée attend une personne`
        : `${count} entrées attendent une personne`,
    toHandle: (count) => `${count} à traiter`,
    figures: "Chiffres",
    cost: "Coût",
    tokens: "Jetons",
    compute: "Temps de calcul",
    elapsed: (duration) => `sur ${duration} écoulées`,
    runCount: (count) => `${count} run${count > 1 ? "s" : ""}`,
    lastValue: "dernière valeur",
    total: "cumul",
    live: "En direct",
    nothingRunning: "Rien ne tourne sur cet élément.",
    paused: "en pause",
    progress: "Avancement",
    queue: "Runs en file",
    queuedRun: "En file :",
    history: "Historique",
    allRuns: "Voir tous les runs",
    sections: "Sections de l'élément",
    overview: "Vue d'ensemble",
    runs: "Runs",
    statistics: "Statistiques",
    files: "Fichiers",
    memory: "Mémoire",
    conversations: "Conversations",
  },
});

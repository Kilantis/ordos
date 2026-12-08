import { useState, type ReactElement } from "react";
import { Link } from "@tanstack/react-router";
import { useQueryClient } from "@tanstack/react-query";
import { Button } from "../../../design-system/src/components/Button";
import { Dialog } from "../../../design-system/src/components/Dialog";
import {
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";
import type { Element } from "../api/api";
import { errorMessage } from "../api/errors";
import {
  decideEntry,
  elementEntries,
  entryHistory,
  type Entry,
  type EntryChange,
  type EntrySection,
  type Watcher,
} from "../api/element-page";
import { formatDateTime, formatRelative } from "../format";
import { Note } from "../parts/note";
import { usePermissions } from "../shell/permissions";
import { useApiQuery } from "../shell/queries";
import { useWorkflowNames, workflowTitle } from "../shell/workflow-names";
import { authorName } from "./element";

const other = "";
type Texts = (typeof messages)["en"];

export function ElementTracking({
  element,
  closed,
}: {
  element: Element;
  closed: boolean;
}): ReactElement {
  const text = useMessages(messages);
  const cache = useQueryClient();
  const answer = useApiQuery(
    ["element-entries", element.type, element.id],
    () => elementEntries(element),
    () => true,
  );
  async function refresh(): Promise<void> {
    await cache.invalidateQueries({
      queryKey: ["element-entries", element.type, element.id],
    });
    await cache.invalidateQueries({
      queryKey: ["element", element.type, element.id],
    });
    await cache.invalidateQueries({
      queryKey: ["element-runs", element.type, element.id],
    });
    await cache.invalidateQueries({ queryKey: ["element-rows"] });
  }
  if (answer === undefined) return <Note>{text.loading}</Note>;
  if (!answer.ok) return <Note error>{errorMessage(answer.error)}</Note>;
  const { sections, entries } = answer.value;
  const declared = new Set(sections.map((section) => section.key));
  const groups: { section: EntrySection; entries: Entry[] }[] = [
    ...sections.map((section) => ({
      section,
      entries: entries.filter((entry) => entry.section === section.key),
    })),
    {
      section: { key: other, title: text.other, watchers: [] },
      entries: entries.filter(
        (entry) =>
          entry.section === undefined || !declared.has(entry.section),
      ),
    },
  ].filter((group) => group.entries.length > 0);

  return (
    <div className="elt">
      {closed && <p className="elt__closed">{text.closedNote}</p>}
      {groups.length === 0 && <Note>{text.empty}</Note>}
      {groups.map((group) => (
        <Section
          key={group.section.key}
          element={element}
          section={group.section}
          entries={group.entries}
          refresh={refresh}
        />
      ))}
    </div>
  );
}

function Section({
  element,
  section,
  entries,
  refresh,
}: {
  element: Element;
  section: EntrySection;
  entries: Entry[];
  refresh: () => Promise<void>;
}): ReactElement {
  const text = useMessages(messages);
  const stateful = entries.filter((entry) => entry.state !== undefined);
  const settled = stateful.filter((entry) => entry.state !== "open").length;
  return (
    <section className="elt__section" aria-label={section.title}>
      <header className="elt__head">
        <h3>{section.title}</h3>
        {stateful.length > 0 && (
          <>
            <span className="elt__segments" aria-hidden="true">
              {stateful.map((entry) => (
                <i
                  key={entry.key}
                  className={`elt__segment elt__segment--${tone(entry)}`}
                />
              ))}
            </span>
            <span
              className="elt__progress"
              title={text.settled(settled, stateful.length)}
            >
              {settled} / {stateful.length}
            </span>
          </>
        )}
        <Watchers watchers={section.watchers} />
      </header>
      <ul className="elt__entries">
        {entries.map((entry) => (
          <EntryRow
            key={entry.key}
            element={element}
            entry={entry}
            refresh={refresh}
          />
        ))}
      </ul>
    </section>
  );
}

// One look per situation: settled, awaiting someone here, or watched by ordos.
function tone(
  entry: Entry,
): "done" | "failed" | "cancelled" | "person" | "watch" | "info" | "open" {
  switch (entry.state) {
    case "done":
      return "done";
    case "failed":
      return "failed";
    case "cancelled":
      return "cancelled";
    case "open":
      return entry.who === "person"
        ? "person"
        : entry.who === "ordos"
          ? "watch"
          : "open";
    default:
      return "info";
  }
}

function Watchers({
  watchers,
}: {
  watchers: Watcher[];
}): ReactElement | null {
  const text = useMessages(messages);
  const names = useWorkflowNames();
  if (watchers.length === 0) return null;
  return (
    <span className="elt__watchers">
      {watchers.map((watcher, index) => (
        <span
          key={`${index}:${watcher.trigger}`}
          title={text.trigger(watcher.trigger)}
        >
          <span aria-hidden="true">⚡</span> {text.when(watcher.on)} →{" "}
          <b>
            {watcher.workflows
              .map((one) => workflowTitle(one, names))
              .join(", ")}
          </b>
        </span>
      ))}
    </span>
  );
}

function stateLabel(entry: Entry, text: Texts): string {
  switch (tone(entry)) {
    case "done":
      return text.done;
    case "failed":
      return entry.who === "person" ? text.refused : text.failed;
    case "cancelled":
      return text.cancelled;
    case "person":
      return text.awaitingPerson;
    case "watch":
      return text.awaitingOrdos;
    case "open":
      return text.stateName("open");
    default:
      return text.information;
  }
}

const glyphs = {
  done: "✓",
  failed: "✕",
  cancelled: "–",
  person: "!",
  watch: "◷",
  open: "○",
  info: "↗",
} as const;

function EntryRow({
  element,
  entry,
  refresh,
}: {
  element: Element;
  entry: Entry;
  refresh: () => Promise<void>;
}): ReactElement {
  const text = useMessages(messages);
  const can = usePermissions();
  const names = useWorkflowNames();
  const [showHistory, setShowHistory] = useState(false);
  const [refusing, setRefusing] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const look = tone(entry);
  const decidable =
    entry.state === "open" &&
    entry.who === "person" &&
    can("elements.entries.approve");

  async function approve(): Promise<void> {
    setBusy(true);
    setError("");
    const answer = await decideEntry(element, entry.key, "approve", "");
    setBusy(false);
    if (!answer.ok) setError(errorMessage(answer.error));
    else await refresh();
  }

  return (
    <li className={`elt__entry elt__entry--${look}`}>
      <span
        className={`elt__icon elt__icon--${look}`}
        title={stateLabel(entry, text)}
      >
        <span aria-hidden="true">{glyphs[look]}</span>
        <span className="elt__sr">{stateLabel(entry, text)}</span>
      </span>
      <span className="elt__body">
        {entry.link ? (
          <a
            className="elt__title"
            href={entry.link}
            target="_blank"
            rel="noreferrer"
          >
            {entry.title}
            <span className="elt__out" aria-hidden="true">
              {" "}
              ↗
            </span>
          </a>
        ) : (
          <span className="elt__title">{entry.title}</span>
        )}
        {entry.detail && (
          <span className="elt__detail">{entry.detail}</span>
        )}
        {entry.watchers && entry.watchers.length > 0 && (
          <Watchers watchers={entry.watchers} />
        )}
        {error && (
          <span className="elt__error" role="alert">
            {error}
          </span>
        )}
      </span>
      <span className="elt__side">
        {decidable && (
          <span className="elt__decide">
            <Button
              variant="primary"
              disabled={busy}
              onClick={() => void approve()}
            >
              {text.approve}
            </Button>
            <Button
              variant="outline"
              disabled={busy}
              onClick={() => setRefusing(true)}
            >
              {text.refuse}
            </Button>
          </span>
        )}
        {look === "watch" && (
          <span className="elt__auto">{text.automatic}</span>
        )}
        <span className="elt__by" title={formatDateTime(entry.updatedAt)}>
          {entry.updatedBy.kind === "run" && entry.updatedBy.run ? (
            <Link
              to="/runs/$run"
              params={{ run: entry.updatedBy.run }}
              search={{}}
            >
              {workflowTitle(
                entry.updatedBy.workflow ?? entry.updatedBy.run,
                names,
              )}
            </Link>
          ) : (
            authorName(entry.updatedBy, names, text.ordos)
          )}
          {" · "}
          {formatRelative(entry.updatedAt)}
        </span>
        <Button
          variant="quiet"
          aria-expanded={showHistory}
          aria-label={text.historyOf(entry.title)}
          onClick={() => setShowHistory((value) => !value)}
        >
          {showHistory ? text.hideHistory : text.history}
        </Button>
      </span>
      {showHistory && <History element={element} entry={entry} />}
      {refusing && (
        <RefuseDialog
          element={element}
          entry={entry}
          onDone={async (changed) => {
            setRefusing(false);
            if (changed) await refresh();
          }}
        />
      )}
    </li>
  );
}

function History({
  element,
  entry,
}: {
  element: Element;
  entry: Entry;
}): ReactElement {
  const text = useMessages(messages);
  const names = useWorkflowNames();
  const answer = useApiQuery(
    ["entry-history", element.type, element.id, entry.key, entry.updatedAt],
    () => entryHistory(element, entry.key),
    () => false,
  );
  return (
    <div className="elt__history">
      {answer === undefined && <Note>{text.loading}</Note>}
      {answer !== undefined && !answer.ok && (
        <Note error>{errorMessage(answer.error)}</Note>
      )}
      {answer?.ok && answer.value.items.length === 0 && (
        <Note>{text.noHistory}</Note>
      )}
      {answer?.ok && answer.value.items.length > 0 && (
        <ol>
          {answer.value.items.map((change, index) => (
            <li key={index}>
              <time dateTime={change.at} title={formatDateTime(change.at)}>
                {formatRelative(change.at)}
              </time>
              <span className="elt__who">
                {authorName(change.author, names, text.ordos)}
              </span>
              <span>{describe(change, text)}</span>
            </li>
          ))}
        </ol>
      )}
    </div>
  );
}

function describe(change: EntryChange, text: Texts): string {
  if (change.action === "approved") return text.approved(change.comment);
  if (change.action === "refused")
    return text.refusedChange(change.comment);
  if (change.action === "deleted") return text.deletedChange;
  const parts = Object.entries(change.changes)
    .filter(([field]) => field !== "title" || change.action !== "created")
    .map(([field, [before, after]]) => {
      const name = text.field(field);
      const show = (value: string | null) =>
        value === null
          ? text.nothing
          : field === "state"
            ? text.stateName(value)
            : field === "who"
              ? text.actor(value)
              : value;
      return change.action === "created"
        ? `${name} : ${show(after)}`
        : `${name} : ${show(before)} → ${show(after)}`;
    });
  const head =
    change.action === "created" ? text.createdChange : text.updatedChange;
  return parts.length ? `${head} — ${parts.join(" · ")}` : head;
}

function RefuseDialog({
  element,
  entry,
  onDone,
}: {
  element: Element;
  entry: Entry;
  onDone: (changed: boolean) => void;
}): ReactElement {
  const text = useMessages(messages);
  const [comment, setComment] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  async function submit(): Promise<void> {
    setBusy(true);
    setError("");
    const answer = await decideEntry(
      element,
      entry.key,
      "refuse",
      comment.trim(),
    );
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
      title={text.refuseTitle(entry.title)}
      description={text.refuseHelp}
      onClose={() => {
        if (!busy) onDone(false);
      }}
      footer={
        <>
          <Button
            variant="danger"
            disabled={busy}
            onClick={() => void submit()}
          >
            {text.refuse}
          </Button>
          <Button
            variant="quiet"
            disabled={busy}
            onClick={() => onDone(false)}
          >
            {text.cancel}
          </Button>
        </>
      }
    >
      <div className="fld">
        <label className="fld__k" htmlFor="entry-refusal">
          {text.reason}
        </label>
        <textarea
          id="entry-refusal"
          rows={3}
          disabled={busy}
          autoFocus
          value={comment}
          onChange={(event) => setComment(event.target.value)}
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

const messages = defineMessages({
  en: {
    loading: "Loading…",
    other: "Other",
    empty: "No entry yet. Workflows add them as the work goes.",
    closedNote:
      "This element is closed: open entries no longer count as awaiting a person.",
    settled: (settled: number, total: number) =>
      `${settled} of ${total} settled`,
    trigger: (name: string) => `Entries trigger ${name}`,
    when: (on: Watcher["on"]): string =>
      on === "all-done"
        ? "once all are settled"
        : on === "any-failed"
          ? "as soon as one fails"
          : "at each change",
    awaitingPerson: "Awaits a person",
    awaitingOrdos: "Watched by ordos",
    automatic: "detected automatically",
    information: "Information",
    done: "Done",
    refused: "Refused",
    failed: "Failed",
    cancelled: "Cancelled",
    approve: "Approve",
    refuse: "Refuse",
    history: "History",
    hideHistory: "Hide history",
    historyOf: (title: string) => `History of ${title}`,
    cancel: "Cancel",
    ordos: "ordos",
    noHistory: "No recorded change.",
    approved: (comment?: string) =>
      comment ? `approved — “${comment}”` : "approved",
    refusedChange: (comment?: string) =>
      comment ? `refused — “${comment}”` : "refused",
    deletedChange: "deleted the entry",
    createdChange: "created the entry",
    updatedChange: "updated",
    nothing: "none",
    field: (name: string) =>
      ({
        title: "title",
        section: "section",
        state: "state",
        who: "who acts",
        link: "link",
        detail: "detail",
      })[name] ?? name,
    stateName: (state: string) =>
      ({
        open: "open",
        done: "done",
        failed: "failed",
        cancelled: "cancelled",
      })[state] ?? state,
    actor: (actor: string) =>
      ({ person: "A person", ordos: "ordos" })[actor] ?? actor,
    refuseTitle: (title: string) => `Refuse “${title}”`,
    refuseHelp:
      "The entry becomes refused. The reason appears beside it and in its history.",
    reason: "Reason (optional)",
  },
  fr: {
    loading: "Chargement…",
    other: "Autres",
    empty: "Aucune entrée pour l'instant. Les workflows en ajoutent au fil du travail.",
    closedNote:
      "Cet élément est fermé : les entrées ouvertes ne comptent plus comme attentes.",
    settled: (settled, total) =>
      `${settled} sur ${total} réglée${settled > 1 ? "s" : ""}`,
    trigger: (name) => `Trigger d'entrées ${name}`,
    when: (on) =>
      on === "all-done"
        ? "une fois toutes réglées"
        : on === "any-failed"
          ? "dès qu'une échoue"
          : "à chaque changement",
    awaitingPerson: "Attend une personne",
    awaitingOrdos: "Surveillé par ordos",
    automatic: "détection automatique",
    information: "Information",
    done: "Fait",
    refused: "Refusé",
    failed: "Échoué",
    cancelled: "Annulé",
    approve: "Valider",
    refuse: "Refuser",
    history: "Historique",
    hideHistory: "Masquer l'historique",
    historyOf: (title) => `Historique de ${title}`,
    cancel: "Annuler",
    ordos: "ordos",
    noHistory: "Aucun changement enregistré.",
    approved: (comment) =>
      comment ? `a validé — « ${comment} »` : "a validé",
    refusedChange: (comment) =>
      comment ? `a refusé — « ${comment} »` : "a refusé",
    deletedChange: "a supprimé l'entrée",
    createdChange: "a créé l'entrée",
    updatedChange: "a modifié",
    nothing: "rien",
    field: (name) =>
      ({
        title: "titre",
        section: "section",
        state: "état",
        who: "qui agit",
        link: "lien",
        detail: "détail",
      })[name] ?? name,
    stateName: (state) =>
      ({
        open: "ouvert",
        done: "fait",
        failed: "échoué",
        cancelled: "annulé",
      })[state] ?? state,
    actor: (actor) =>
      ({ person: "Une personne", ordos: "ordos" })[actor] ?? actor,
    refuseTitle: (title) => `Refuser « ${title} »`,
    refuseHelp:
      "L'entrée passe à refusé. Le motif s'affiche à côté et dans son historique.",
    reason: "Motif (facultatif)",
  },
});

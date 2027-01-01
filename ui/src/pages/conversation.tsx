import { useEffect, useState, type ReactElement } from "react";
import { Link } from "@tanstack/react-router";
import { Button } from "../../../design-system/src/components/Button";
import { Disclosure } from "../../../design-system/src/components/Disclosure";
import { Status } from "../../../design-system/src/components/Status";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import {
  conversation,
  conversationMessages,
  type Conversation,
  type StoredMessage,
} from "../api/conversations";
import { errorMessage } from "../api/errors";
import { formatBytes, formatDateTime, formatTime } from "../format";
import { EntryMarkdown } from "../parts/markdown";
import { Note } from "../parts/note";
import { useTrail } from "../shell/actions";
import { useTitle } from "../shell/heading";
import { useAllowed } from "../shell/permissions";
import { useApiQuery } from "../shell/queries";
import "./entries.css";
import "./conversation.css";

const pollMs = 2000;
// How many messages are read before asking to go on.
const readAtOnce = 500;
// Instructions start closed when they are longer than this, and those of a job
// always do: they begin with its brief.
const longText = 2000;

// One conversation, with what it is about.
export function ConversationPage({ id }: { id: string }): ReactElement {
  const text = useMessages(messages);
  const answer = useApiQuery(
    ["conversation", id],
    () => conversation(id),
    (result) => result.ok && !result.value.closed,
  );
  const name = answer?.ok ? conversationName(answer.value) : undefined;
  useTrail(() => <>{name ?? id}</>, [name, id]);
  useTitle(name ?? text.conversation);
  if (answer === undefined) return <Note>{text.reading}</Note>;
  if (!answer.ok) return <Note error>{errorMessage(answer.error)}</Note>;
  return (
    <div className="conversation-page">
      <Facts about={answer.value} />
      <ConversationMessages key={id} about={answer.value} />
    </div>
  );
}

// For untitled conversations, prefer the step and job over the agent name.
export const conversationName = (about: Conversation): string | undefined =>
  about.title ??
  (about.job ? `${about.step} · ${about.job}` : undefined) ??
  about.agent;

export function ConversationState({
  about,
}: {
  about: Conversation;
}): ReactElement {
  const text = useMessages(messages);
  if (!about.closed) return <Status tone="running">{text.open}</Status>;
  if (about.source === "upload")
    return <Status tone="neutral">{text.uploaded}</Status>;
  if (about.stopReason === "end_turn")
    return <Status tone="success">{text.finished}</Status>;
  return <Status tone="failure">{text.stopped(about.stopReason)}</Status>;
}

function Facts({ about }: { about: Conversation }): ReactElement {
  const text = useMessages(messages);
  const can = useAllowed(about.elementType === "trial");
  const element = `${about.elementType}/${about.elementId}`;
  const place = [about.workflow, about.step, about.job]
    .filter(Boolean)
    .join(" · ");
  return (
    <section
      className="card admin-card conversation-facts"
      aria-label={text.about}
    >
      <dl className="kv">
        <dt>{text.state}</dt>
        <dd>
          <ConversationState about={about} />
        </dd>
        <dt>{text.agent}</dt>
        <dd>{about.agent ?? "—"}</dd>
        <dt>{text.element}</dt>
        <dd>
          {can("read-element") && about.elementType !== "trial" ? (
            <Link
              to="/elements/$type/$id"
              params={{ type: about.elementType, id: about.elementId }}
            >
              {element}
            </Link>
          ) : (
            element
          )}
        </dd>
        {about.runId && (
          <>
            <dt>{text.run}</dt>
            <dd>
              {about.jobRunId && can("read-run-job") ? (
                <Link
                  to="/runs/$run/attempts/$attempt"
                  params={{ run: about.runId, attempt: about.jobRunId }}
                >
                  {place || about.runId}
                </Link>
              ) : can("read-run") ? (
                <Link to="/runs/$run" params={{ run: about.runId }}>
                  {place || about.runId}
                </Link>
              ) : (
                place || about.runId
              )}
            </dd>
          </>
        )}
        <dt>{text.author}</dt>
        <dd>{about.author}</dd>
        <dt>{text.began}</dt>
        <dd>
          <time dateTime={about.createdAt}>
            {formatDateTime(about.createdAt)}
          </time>
        </dd>
        <dt>{text.size}</dt>
        <dd>
          {text.count(about.messages)} · {formatBytes(about.bytes)}
        </dd>
      </dl>
    </section>
  );
}

interface Reading {
  items: StoredMessage[];
  next: number;
  // Waiting for the reader before reading more.
  paused: boolean;
  ended: boolean;
  error?: string;
}

const start: Reading = { items: [], next: 0, paused: false, ended: false };

// Reads the messages in order and follows an open conversation.
function useMessagesOf(id: string): [Reading, () => void] {
  const [reading, setReading] = useState<Reading>(start);
  const [limit, setLimit] = useState(readAtOnce);
  const { next, paused, ended } = reading;
  useEffect(() => {
    if (paused || ended) return;
    let stopped = false;
    let timer: number | undefined;
    const read = async (): Promise<void> => {
      const answer = await conversationMessages(id, next);
      if (stopped) return;
      if (!answer.ok) {
        setReading((now) => ({ ...now, error: errorMessage(answer.error) }));
        timer = window.setTimeout(() => void read(), pollMs * 5);
        return;
      }
      const page = answer.value;
      if (page.items.length === 0 && !page.closed) {
        setReading((now) => (now.error ? { ...now, error: undefined } : now));
        timer = window.setTimeout(() => void read(), pollMs);
        return;
      }
      setReading((now) => ({
        items: [...now.items, ...page.items],
        next: page.next,
        paused: now.items.length + page.items.length >= limit,
        ended: page.items.length === 0,
      }));
    };
    void read();
    return () => {
      stopped = true;
      window.clearTimeout(timer);
    };
  }, [id, next, paused, ended, limit]);
  return [
    reading,
    () => {
      setLimit(reading.items.length + readAtOnce);
      setReading({ ...reading, paused: false });
    },
  ];
}

export function ConversationMessages({
  about,
}: {
  about: Conversation;
}): ReactElement {
  const text = useMessages(messages);
  const [reading, more] = useMessagesOf(about.id);
  const { items, paused, ended, error } = reading;
  return (
    <section className="conversation" aria-label={text.messages}>
      <ol>
        {items.map((message) => (
          <li
            key={message.number}
            className={`conversation__message conversation__${message.role}`}
          >
            <Message
              message={message}
              collected={about.source === "acp"}
            />
          </li>
        ))}
      </ol>
      {error && <Note error>{error}</Note>}
      {ended && items.length === 0 && <Note>{text.none}</Note>}
      {ended && about.truncated && <Note>{text.leftOut}</Note>}
      {!ended && !paused && !error && (
        <Note>{about.closed ? text.reading : text.waiting}</Note>
      )}
      {paused && <Button onClick={more}>{text.more}</Button>}
    </section>
  );
}

function Message({
  message,
  collected,
}: {
  message: StoredMessage;
  collected: boolean;
}): ReactElement {
  const text = useMessages(messages);
  const said = message.text ?? "";
  const cut = message.truncated && (
    <p className="conversation__cut">{text.cut}</p>
  );
  const time = message.at && (
    <time dateTime={message.at} title={formatDateTime(message.at)}>
      {formatTime(message.at)}
    </time>
  );
  if (message.tool) {
    const { title, status, input, output } = message.tool;
    return (
      <Disclosure
        title={
          <span className="conversation__title">
            <strong>{title}</strong>
            {status && status !== "completed" && <span>{status}</span>}
            {time}
          </span>
        }
      >
        {input && <Part label={text.input} content={input} />}
        {output && <Part label={text.output} content={output} />}
        {!input && !output && <p>{text.noDetail}</p>}
        {cut}
      </Disclosure>
    );
  }
  if (message.role === "thought")
    return (
      <Disclosure
        title={
          <span className="conversation__title">
            {text.thought}
            {time}
          </span>
        }
      >
        <EntryMarkdown>{said}</EntryMarkdown>
        {cut}
      </Disclosure>
    );
  if (message.role === "user")
    return (
      <Disclosure
        defaultOpen={!collected && said.length <= longText}
        title={
          <span className="conversation__title">
            <strong>{text.user}</strong>
            {time}
          </span>
        }
      >
        <pre>{said}</pre>
        {cut}
      </Disclosure>
    );
  return (
    <article>
      <p className="conversation__title">
        <strong>{text.agent}</strong>
        {time}
      </p>
      <EntryMarkdown>{said}</EntryMarkdown>
      {cut}
    </article>
  );
}

function Part({
  label,
  content,
}: {
  label: string;
  content: string;
}): ReactElement {
  return (
    <>
      <p className="conversation__part">{label}</p>
      <pre>{content}</pre>
    </>
  );
}

const messages = defineMessages({
  en: {
    conversation: "Conversation",
    reading: "Reading the conversation…",
    waiting: "The agent is working…",
    about: "About this conversation",
    messages: "Messages",
    state: "State",
    open: "In progress",
    finished: "Finished",
    stopped: (reason?: string): string => {
      if (reason === "max_tokens") return "Out of tokens";
      if (reason === "max_turn_requests") return "Too many requests";
      if (reason === "refusal") return "Refused";
      if (reason === "cancelled") return "Cancelled";
      return reason ?? "Interrupted";
    },
    uploaded: "Uploaded",
    agent: "Agent",
    element: "Element",
    run: "Run",
    author: "Added by",
    began: "Began",
    size: "Size",
    count: (count: number): string =>
      `${count.toLocaleString("en")} message${count === 1 ? "" : "s"}`,
    user: "Instructions",
    thought: "Thought",
    input: "Input",
    output: "Output",
    noDetail: "The agent gave no detail.",
    cut: "The message was truncated because it reached the size limit.",
    none: "This conversation has no messages.",
    leftOut:
      "The conversation reached the project size limit. Later messages were omitted.",
    more: "Show the next messages",
  },
  fr: {
    conversation: "Conversation",
    reading: "Lecture de la conversation…",
    waiting: "L'agent travaille…",
    about: "À propos de cette conversation",
    messages: "Messages",
    state: "État",
    open: "En cours",
    finished: "Terminée",
    stopped: (reason) => {
      if (reason === "max_tokens") return "Limite de jetons";
      if (reason === "max_turn_requests") return "Trop de requêtes";
      if (reason === "refusal") return "Refusée";
      if (reason === "cancelled") return "Annulée";
      return reason ?? "Interrompue";
    },
    uploaded: "Envoyée",
    agent: "Agent",
    element: "Élément",
    run: "Run",
    author: "Ajoutée par",
    began: "Début",
    size: "Taille",
    count: (count) =>
      `${count.toLocaleString("fr")} message${count > 1 ? "s" : ""}`,
    user: "Instructions",
    thought: "Réflexion",
    input: "Entrée",
    output: "Sortie",
    noDetail: "L'agent n'a donné aucun détail.",
    cut: "La fin a été laissée de côté à cause de sa taille.",
    none: "Cette conversation n'a aucun message.",
    leftOut:
      "La conversation a atteint la limite de taille du projet. Les messages suivants ont été omis.",
    more: "Afficher les messages suivants",
  },
});

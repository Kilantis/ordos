import { useRef, useState, type FormEvent, type ReactElement } from "react";
import { flushSync } from "react-dom";
import { Link, useNavigate } from "@tanstack/react-router";
import { useQueryClient } from "@tanstack/react-query";
import { Button } from "../../../design-system/src/components/Button";
import { FileDropzone } from "../../../design-system/src/components/FileDropzone";
import { Table } from "../../../design-system/src/components/Table";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import {
  conversations,
  uploadConversation,
  type Conversation,
  type ConversationFilters,
  type NewConversation,
} from "../api/conversations";
import { readMessages } from "../api/conversation-file";
import { errorMessage } from "../api/errors";
import { formatDateTime } from "../format";
import { confirmDiscard, Drawer } from "../parts/drawer";
import { Choice, Text } from "../parts/field";
import { FilterTags, type FilterTag } from "../parts/filter-tags";
import { Note } from "../parts/note";
import { Pagination, usePageCursor } from "../parts/pagination";
import { PageActions } from "../shell/actions";
import { useAllowed } from "../shell/permissions";
import { useApiQuery } from "../shell/queries";
import {
  ConversationMessages,
  conversationName,
  ConversationState,
} from "./conversation";
import "./credential-lists.css";
import "./run-inputs.css";
import "./conversations.css";

const sources: Conversation["source"][] = ["acp", "upload"];
const tagged = [
  "q",
  "elementType",
  "elementId",
  "run",
  "jobRun",
  "source",
] as const;

export type ConversationSelection = ConversationFilters;

export function readConversationSelection(
  search: Record<string, unknown>,
): ConversationSelection {
  const text = (value: unknown) =>
    typeof value === "string" || typeof value === "number"
      ? String(value) || undefined
      : undefined;
  return {
    q: text(search.q),
    elementType: text(search.elementType),
    elementId: text(search.elementId),
    run: text(search.run),
    jobRun: text(search.jobRun),
    source: sources.find((one) => one === search.source),
  };
}

// The conversations of agents in the project.
export function Conversations({
  selection,
}: {
  selection: ConversationSelection;
}): ReactElement {
  const text = useMessages(messages);
  const sourceNames = useMessages(sourceLabels);
  const navigate = useNavigate();
  const can = useAllowed();
  const [uploading, setUploading] = useState(false);
  const show = (next: ConversationSelection) =>
    void navigate({ to: "/conversations", search: next });
  return (
    <section
      className="admin-card admin-wide credential-list conversation-list"
      aria-label={text.title}
    >
      {can("upload-conversation") && (
        <PageActions>
          <Button variant="primary" onClick={() => setUploading(true)}>
            {text.upload}
          </Button>
        </PageActions>
      )}
      <FilterTags
        fields={[
          {
            key: "q",
            label: text.text,
            default: true,
            placeholder: text.search,
          },
          { key: "elementType", label: text.elementType },
          { key: "elementId", label: text.elementId },
          { key: "run", label: text.run },
          { key: "jobRun", label: text.jobRun },
          {
            key: "source",
            label: text.source,
            options: sources.map((value) => ({
              value,
              label: sourceNames[value],
            })),
          },
        ]}
        tags={tagged.flatMap((field): FilterTag[] => {
          const value = selection[field];
          return value ? [{ field, value }] : [];
        })}
        onChange={(tags) =>
          show(
            readConversationSelection(
              Object.fromEntries(tags.map((tag) => [tag.field, tag.value])),
            ),
          )
        }
      />
      <ConversationTable filters={selection} place />
      {uploading && <UploadDrawer close={() => setUploading(false)} />}
    </section>
  );
}

function ConversationLink({ id, label }: { id: string; label: string }) {
  const can = useAllowed();
  return can("read-conversation") ? (
    <Link to="/conversations/$conversation" params={{ conversation: id }}>
      {label}
    </Link>
  ) : (
    <span>{label}</span>
  );
}

function ConversationTable({
  filters,
  place = false,
}: {
  filters: ConversationFilters;
  // Whether to show the element and the run of each.
  place?: boolean;
}): ReactElement {
  const text = useMessages(messages);
  const sourceNames = useMessages(sourceLabels);
  const position = usePageCursor(JSON.stringify(filters), 50);
  const answer = useApiQuery(
    ["conversations", filters, position.cursor, position.limit],
    () => conversations(filters, position),
    (result) => result.ok && result.value.items.some((one) => !one.closed),
  );
  const rows = answer?.ok ? answer.value.items : [];
  return (
    <>
      {answer === undefined && <Note>{text.reading}</Note>}
      {answer !== undefined && !answer.ok && (
        <Note error>{errorMessage(answer.error)}</Note>
      )}
      <Table
        caption={text.title}
        rows={rows}
        rowKey={(one) => one.id}
        columns={[
          {
            key: "title",
            header: text.conversation,
            cell: (one) => (
              <div className="conversation-list__name">
                <ConversationLink
                  id={one.id}
                  label={conversationName(one) ?? text.untitled}
                />
                <span>
                  {[
                    one.agent,
                    sourceNames[one.source],
                    text.count(one.messages),
                  ]
                    .filter(Boolean)
                    .join(" · ")}
                </span>
              </div>
            ),
          },
          {
            key: "place",
            header: place ? text.element : text.job,
            width: "28%",
            cell: (one) => (
              <div className="conversation-list__name">
                {place && `${one.elementType}/${one.elementId}`}
                <span>
                  {[one.workflow, one.step, one.job]
                    .filter(Boolean)
                    .join(" · ")}
                </span>
              </div>
            ),
          },
          {
            key: "state",
            header: text.state,
            width: "15%",
            cell: (one) => <ConversationState about={one} />,
          },
          {
            key: "when",
            header: text.when,
            width: "17%",
            cell: (one) => (
              <time dateTime={one.createdAt}>
                {formatDateTime(one.createdAt)}
              </time>
            ),
          },
        ]}
        empty={answer?.ok ? text.none : undefined}
      />
      <Pagination
        position={position}
        next={answer?.ok ? answer.value.nextPageToken : undefined}
        label={text.pages}
        rowCount={rows.length}
      />
    </>
  );
}

// The conversations about an element, those of its runs included.
export function ElementConversations({
  elementType,
  elementId,
}: {
  elementType: string;
  elementId: string;
}): ReactElement {
  const text = useMessages(messages);
  const can = useAllowed();
  const [uploading, setUploading] = useState(false);
  return (
    <section
      className="conversation-list conversation-list--tab"
      aria-label={text.title}
    >
      {can("upload-conversation") && (
        <PageActions>
          <Button onClick={() => setUploading(true)}>{text.upload}</Button>
        </PageActions>
      )}
      <ConversationTable filters={{ elementType, elementId }} />
      {uploading && (
        <UploadDrawer
          place={{ elementType, elementId }}
          close={() => setUploading(false)}
        />
      )}
    </section>
  );
}

const firstPage = { limit: 50 };

// The conversations of a run, or nothing when it has none.
export function RunConversations({
  run,
  elementType,
  active,
}: {
  run: string;
  elementType: string;
  active: boolean;
}): ReactElement | null {
  const text = useMessages(messages);
  const can = useAllowed();
  const answer = useApiQuery(
    ["conversations", "run", run, elementType, active],
    () => conversations({ run, elementType }, firstPage),
    (result) =>
      active || (result.ok && result.value.items.some((one) => !one.closed)),
    !can("list-conversations"),
  );
  if (!answer) return null;
  if (!answer.ok) return <Note error>{errorMessage(answer.error)}</Note>;
  if (answer.value.items.length === 0) return null;
  return (
    <section className="run-items run-conversations" aria-label={text.title}>
      <h2>{text.title}</h2>
      <ul>
        {answer.value.items.map((one) => (
          <li key={one.id}>
            <ConversationLink
              id={one.id}
              label={conversationName(one) ?? text.untitled}
            />
            <span>
              {[one.step, one.job, one.agent, text.count(one.messages)]
                .filter(Boolean)
                .join(" · ")}
            </span>
            <ConversationState about={one} />
          </li>
        ))}
      </ul>
      {answer.value.nextPageToken && (
        <Link to="/conversations" search={{ run, elementType }}>
          {text.all}
        </Link>
      )}
    </section>
  );
}

// The conversations of one job run, first command first.
export function useJobConversations(
  jobRun: string,
  elementType: string,
  active: boolean,
) {
  const can = useAllowed();
  const answer = useApiQuery(
    ["conversations", "job", jobRun, elementType, active],
    () => conversations({ jobRun, elementType }, firstPage),
    (result) =>
      active || (result.ok && result.value.items.some((one) => !one.closed)),
    !can("list-conversations"),
  );
  return {
    items: answer?.ok ? [...answer.value.items].reverse() : [],
    more: answer?.ok && !!answer.value.nextPageToken,
    error: answer && !answer.ok ? errorMessage(answer.error) : undefined,
  };
}

export function JobConversations({
  items,
  more,
}: {
  items: Conversation[];
  more?: boolean;
}): ReactElement {
  const text = useMessages(messages);
  const [shown, setShown] = useState(items[0]?.id);
  const current = items.find((one) => one.id === shown) ?? items[0];
  const can = useAllowed();
  if (!current) return <Note>{text.none}</Note>;
  const names = new Map(
    items.map((one, at) => [
      one.id,
      `${at + 1}. ${one.title ?? one.agent ?? text.untitled}`,
    ]),
  );
  return (
    <div className="job-conversations">
      {more && (
        <Link
          to="/conversations"
          search={{
            jobRun: current.jobRunId,
            elementType: current.elementType,
          }}
        >
          {text.allJob}
        </Link>
      )}
      {items.length > 1 && (
        <Choice
          label={text.conversation}
          value={current.id}
          options={items.map((one) => one.id)}
          optionLabel={(id) => names.get(id) ?? id}
          set={setShown}
        />
      )}
      <p className="job-conversations__name">
        <ConversationLink
          id={current.id}
          label={current.title ?? current.agent ?? text.untitled}
        />
        <ConversationState about={current} />
      </p>
      {can("read-conversation-messages") && (
        <ConversationMessages key={current.id} about={current} />
      )}
    </div>
  );
}

type Place = { elementType: string; elementId: string };

// Attaches a conversation kept elsewhere to an element or a run.
function UploadDrawer({
  place,
  close,
}: {
  // The element it is about, when the page is that of an element.
  place?: Place;
  close: () => void;
}): ReactElement {
  const text = useMessages(messages);
  const navigate = useNavigate();
  const can = useAllowed();
  const cache = useQueryClient();
  const frame = useRef<HTMLDialogElement>(null);
  const [title, setTitle] = useState("");
  const [agent, setAgent] = useState("");
  const [to, setTo] = useState<"element" | "run">("element");
  const [element, setElement] = useState<Place>({
    elementType: "",
    elementId: "",
  });
  const [run, setRun] = useState("");
  const [file, setFile] = useState<File>();
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState("");
  const target: Partial<NewConversation> =
    place ?? (to === "run" ? { runId: run.trim() } : element);
  const ready =
    title.trim() !== "" &&
    file !== undefined &&
    Object.values(target).every((value) => value !== "");
  const dirty =
    title !== "" ||
    agent !== "" ||
    file !== undefined ||
    run !== "" ||
    element.elementType !== "" ||
    element.elementId !== "";

  async function send(event: FormEvent): Promise<void> {
    event.preventDefault();
    if (!ready || busy) return;
    if (file.size > 100 * 1024 * 1024) {
      setFailure(text.tooLarge);
      return;
    }
    setFailure("");
    setBusy(true);
    let content: NewConversation["messages"];
    try {
      const bytes = await file.arrayBuffer();
      const decoded = new TextDecoder("utf-8", { fatal: true }).decode(bytes);
      content = readMessages(file.name, decoded);
    } catch {
      setBusy(false);
      setFailure(text.malformed(file.name));
      return;
    }
    if (content.length === 0) {
      setBusy(false);
      setFailure(text.empty(file.name));
      return;
    }
    const answer = await uploadConversation({
      ...target,
      title: title.trim(),
      ...(agent.trim() ? { agent: agent.trim() } : {}),
      messages: content,
    });
    if (!answer.ok) {
      setBusy(false);
      setFailure(errorMessage(answer.error));
      return;
    }
    await cache.invalidateQueries({ queryKey: ["conversations"] });
    // An open drawer refuses the navigation.
    flushSync(close);
    if (!place && can("read-conversation"))
      void navigate({
        to: "/conversations/$conversation",
        params: { conversation: answer.value.id },
      });
  }

  return (
    <Drawer
      frame={frame}
      title={text.upload}
      busy={busy}
      dirty={dirty}
      onClose={close}
    >
      <form onSubmit={(event) => void send(event)}>
        <fieldset className="conversation-upload" disabled={busy}>
          <Text label={text.name} value={title} set={setTitle} required focus />
          <Text
            label={text.agent}
            hint={text.agentHint}
            value={agent}
            set={setAgent}
          />
          {!place && (
            <>
              <Choice
                label={text.attach}
                value={to}
                options={["element", "run"]}
                optionLabel={(value) =>
                  value === "run" ? text.run : text.element
                }
                set={(value) => setTo(value as typeof to)}
              />
              {to === "run" ? (
                <Text label={text.runId} value={run} set={setRun} required />
              ) : (
                <>
                  <Text
                    label={text.elementType}
                    value={element.elementType}
                    set={(elementType) =>
                      setElement({ ...element, elementType })
                    }
                    required
                  />
                  <Text
                    label={text.elementId}
                    value={element.elementId}
                    set={(elementId) => setElement({ ...element, elementId })}
                    required
                  />
                </>
              )}
            </>
          )}
          <div>
            <FileDropzone
              file={file}
              onSelect={setFile}
              disabled={busy}
              label={text.drop}
            />
            <p className="sub">{text.fileHint}</p>
          </div>
          {failure && <Note error>{failure}</Note>}
          <div className="conversation-upload__actions">
            <Button
              onClick={() => {
                if (confirmDiscard(dirty)) close();
              }}
              disabled={busy}
            >
              {text.cancel}
            </Button>
            <Button variant="primary" type="submit" disabled={!ready || busy}>
              {text.send}
            </Button>
          </div>
        </fieldset>
      </form>
    </Drawer>
  );
}

const sourceLabels = defineMessages({
  en: { acp: "Collected", upload: "Uploaded" },
  fr: { acp: "Collectée", upload: "Envoyée" },
});

const messages = defineMessages({
  en: {
    title: "Conversations",
    conversation: "Conversation",
    reading: "Reading the conversations…",
    none: "No conversations.",
    pages: "Pages of conversations",
    all: "All the conversations of this run",
    allJob: "All conversations of this job attempt",
    untitled: "Untitled conversation",
    count: (count: number): string =>
      `${count.toLocaleString("en")} message${count === 1 ? "" : "s"}`,
    text: "Text",
    search: "Search a title, an agent or a job",
    source: "Origin",
    element: "Element",
    elementType: "Element type",
    elementId: "Element ID",
    run: "Run",
    runId: "Run ID",
    job: "Job",
    jobRun: "Job run ID",
    state: "State",
    when: "Began",
    upload: "Upload a conversation",
    name: "Title",
    agent: "Agent",
    agentHint: "Name and version, if known.",
    attach: "Attach to",
    drop: "Drop a file here",
    fileHint:
      "A .json, .jsonl or .ndjson file holds messages with their role. Other text is split into agent messages of up to 128 KiB.",
    tooLarge: "Choose a file up to 100 MiB.",
    malformed: (file: string) =>
      `${file} is not UTF-8 text, or not valid JSON for a file of messages.`,
    empty: (file: string) => `${file} contains no messages.`,
    cancel: "Cancel",
    send: "Upload",
  },
  fr: {
    title: "Conversations",
    conversation: "Conversation",
    reading: "Lecture des conversations…",
    none: "Aucune conversation.",
    pages: "Pages de conversations",
    all: "Toutes les conversations de ce run",
    allJob: "Toutes les conversations de cette tentative",
    untitled: "Conversation sans titre",
    count: (count) =>
      `${count.toLocaleString("fr")} message${count > 1 ? "s" : ""}`,
    text: "Texte",
    search: "Rechercher un titre, un agent ou un job",
    source: "Origine",
    element: "Élément",
    elementType: "Type de l'élément",
    elementId: "ID de l'élément",
    run: "Run",
    runId: "ID du run",
    jobRun: "ID de la tentative",
    job: "Job",
    state: "État",
    when: "Début",
    upload: "Envoyer une conversation",
    name: "Titre",
    agent: "Agent",
    agentHint: "Nom et version, si vous les connaissez.",
    attach: "Rattacher à",
    drop: "Déposez un fichier ici",
    fileHint:
      "Un fichier .json, .jsonl ou .ndjson contient des messages avec leur rôle. Les autres textes sont découpés en messages de 128 Kio maximum.",
    tooLarge: "Choisissez un fichier de 100 Mio maximum.",
    malformed: (file) =>
      `${file} n'est pas du texte UTF-8, ou pas du JSON valide pour un fichier de messages.`,
    empty: (file) => `${file} ne contient aucun message.`,
    cancel: "Annuler",
    send: "Envoyer",
  },
});

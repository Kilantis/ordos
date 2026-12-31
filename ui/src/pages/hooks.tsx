import { Pill } from "../parts/pill";
import { useAllowed } from "../shell/permissions";
import { isRunTerminal } from "../api/run-summary";
import { Link } from "@tanstack/react-router";
import {
  Preview,
  PreviewLayout,
  usePreviewFits,
} from "../../../design-system/src/components/Preview";
import { useEffect, useMemo, useRef, useState } from "react";
import type { ReactElement } from "react";
import { endpoints, hookDelivery, hookDeliveryPage, run } from "../api/api";
import type { HookEndpoint, TriggerCall, TriggerOutcome } from "../api/api";
import { errorMessage } from "../api/errors";
import { formatTime, formatElement } from "../format";
import { DefinitionId } from "../parts/definition-label";
import { FilterTags } from "../parts/filter-tags";
import { Note } from "../parts/note";
import { useApiQuery } from "../shell/queries";
import { useWorkflowNames, workflowTitle } from "../shell/workflow-names";
import {
  currentLanguage,
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";
import "./hooks.css";
import { Pagination, usePageCursor } from "../parts/pagination";

// Published trigger definitions by delivery path, or by ID for the entries
// source. A call names the path that received it, or the entries trigger
// definition; one no published trigger has any more stays shown as is.
type PublishedTriggers = ReadonlyMap<string, HookEndpoint>;

function usePublishedTriggers(): PublishedTriggers {
  const can = useAllowed();
  const allowed = can("list-definitions-triggers") === true;
  const answer = useApiQuery(
    ["published-triggers"],
    endpoints,
    () => false,
    !allowed,
  );
  return useMemo(() => {
    const byPath = new Map<string, HookEndpoint>();
    // An entry change names its entries trigger definition by ID.
    if (allowed && answer?.ok)
      for (const one of answer.value)
        byPath.set(
          one.definition.source === "entries" ? one.id : one.definition.path,
          one,
        );
    return byPath;
  }, [allowed, answer]);
}

// The trigger that received a call: its name, or its ID, or the path.
function triggerTitle(path: string, triggers: PublishedTriggers): string {
  const trigger = triggers.get(path);
  return trigger?.definition.name || trigger?.id || path;
}

// The trigger that received a call, with its ID beside its name.
function TriggerLabel({
  path,
  triggers,
}: {
  path: string;
  triggers: PublishedTriggers;
}): ReactElement {
  const trigger = triggers.get(path);
  if (trigger === undefined) return <code>{path}</code>;
  if (!trigger.definition.name) return <code>{trigger.id}</code>;
  return (
    <>
      {trigger.definition.name} <DefinitionId id={trigger.id} />
    </>
  );
}

function hasRun(request: TriggerCall): boolean {
  return request.triggered.some((one) => one.run !== undefined);
}

const filters = [
  { id: "", label: "all" },
  { id: "started", label: "startedRun" },
  { id: "none", label: "noRun" },
  { id: "fault", label: "errors" },
] as const;

export function Hooks(): ReactElement {
  const [filter, setFilter] = useState("");
  const text = useMessages(messages);
  const [open, setOpen] = useState<string>();
  const [search, setSearch] = useState("");
  const [full, setFull] = useState(false);
  const { ref: collection, fits: canPreview } = usePreviewFits({
    minListWidth: 580,
    minPanelWidth: 360,
  });
  const position = usePageCursor(JSON.stringify([filter, search]));
  const rows = useRef(new Map<string, HTMLButtonElement>());
  const restore = useRef<string | undefined>(undefined);
  const answer = useApiQuery(
    ["hook-page", filter, search, position.cursor, position.limit],
    () =>
      hookDeliveryPage(
        filter || undefined,
        {
          cursor: position.cursor,
          limit: position.limit,
        },
        search || undefined,
      ),
    () => position.page === 1 && open === undefined,
  );
  const deliveries = answer?.ok ? answer.value.calls : [];
  const triggers = usePublishedTriggers();
  const opened = deliveries.find((delivery) => delivery.id === open);

  // Give focus back to the row the operator came from, when it is still listed.
  useEffect(() => {
    if (opened !== undefined || restore.current === undefined) return;
    rows.current.get(restore.current)?.focus();
    restore.current = undefined;
  });

  const detail = opened && (
    <DeliveryDetails
      key={opened.id}
      request={opened}
      triggers={triggers}
      onBack={() => {
        restore.current = opened.id;
        setOpen(undefined);
        setFull(false);
      }}
    />
  );
  if (opened && (full || !canPreview))
    return <div className="hook-calls">{detail}</div>;

  return (
    <div className="hook-calls">
      <div className="page__h">
        <span className="sub">{text.receivedCalls}</span>
      </div>
      <FilterTags
        fields={[
          {
            key: "search",
            label: text.search,
            default: true,
            placeholder: text.searchCalls,
          },
          {
            key: "result",
            label: text.result,
            options: filters
              .filter((one) => one.id !== "")
              .map((one) => ({ value: one.id, label: text[one.label] })),
          },
        ]}
        tags={[
          ...(search ? [{ field: "search", value: search }] : []),
          ...(filter ? [{ field: "result", value: filter }] : []),
        ]}
        onChange={(tags) => {
          setSearch(tags.find((tag) => tag.field === "search")?.value ?? "");
          setFilter(tags.find((tag) => tag.field === "result")?.value ?? "");
          setOpen(undefined);
        }}
      />
      {answer === undefined && <Note>{text.loadingCalls}</Note>}
      {answer && !answer.ok && <Note error>{errorMessage(answer.error)}</Note>}
      <PreviewLayout ref={collection}>
        <div className="list">
          <div className="head">
            <span>{text.time}</span>
            <span>{text.trigger}</span>
            <span>{text.element}</span>
            <span>{text.runs}</span>
            <span />
          </div>
          {deliveries.map((request) => (
            <DeliveryRow
              key={request.id}
              request={request}
              triggers={triggers}
              hold={(node) => {
                if (node) rows.current.set(request.id, node);
                else rows.current.delete(request.id);
              }}
              press={() => {
                setOpen(request.id);
                setFull(false);
              }}
            />
          ))}
          {answer?.ok && deliveries.length === 0 && (
            <div className="empty">{text.noMatch}</div>
          )}
        </div>
        {opened && (
          <Preview
            title={triggerTitle(opened.endpoint, triggers)}
            minWidth={360}
            defaultWidth={440}
            onClose={() => {
              restore.current = opened.id;
              setOpen(undefined);
            }}
            onOpenFullPage={() => setFull(true)}
          >
            <div className="hook-calls hook-preview">{detail}</div>
          </Preview>
        )}
      </PreviewLayout>
      <Pagination
        position={position}
        rowCount={deliveries.length}
        next={answer?.ok ? answer.value.next : undefined}
      />
    </div>
  );
}

function DeliveryRow({
  request,
  triggers,
  hold,
  press,
}: {
  request: TriggerCall;
  triggers: PublishedTriggers;
  hold: (node: HTMLButtonElement | null) => void;
  press: () => void;
}): ReactElement {
  const text = useMessages(messages);
  return (
    <button className="ev" type="button" ref={hold} onClick={press}>
      <span className="ev__d">
        <span className="ev__k">{text.time}</span>
        <span className="ev__t">{formatTime(request.at)}</span>
      </span>
      <span className="ev__d">
        <span className="ev__k">{text.trigger}</span>
        <span className="ev__n">
          <TriggerLabel path={request.endpoint} triggers={triggers} />
        </span>
        {request.fault !== undefined && (
          <span className="ev__g">{request.fault}</span>
        )}
      </span>
      <span className="ev__d">
        <span className="ev__k">{text.element}</span>
        <span className="ev__e">{deliveryElement(request)}</span>
      </span>
      <span className="ev__d">
        <span className="ev__k">{text.runs}</span>
        <span
          className={hasRun(request) ? "ev__o ev__o--run" : "ev__o ev__o--none"}
        >
          {hasRun(request) ? deliveryRuns(request) : text.noRun}
        </span>
      </span>
      <span className="ev__c" aria-hidden="true">
        ›
      </span>
    </button>
  );
}

function DeliveryDetails({
  request,
  triggers,
  onBack,
}: {
  request: TriggerCall;
  triggers: PublishedTriggers;
  onBack: () => void;
}): ReactElement {
  const can = useAllowed();
  const heading = useRef<HTMLHeadingElement>(null);
  const text = useMessages(messages);
  useEffect(() => heading.current?.focus(), []);
  return (
    <div className="pane">
      <div className="pane__h">
        <button className="pane__back" type="button" onClick={onBack}>
          {text.back}
        </button>
        <h2 className="pane__n" ref={heading} tabIndex={-1}>
          <TriggerLabel path={request.endpoint} triggers={triggers} />
        </h2>
        <div className="pane__s">
          {text.received} {formatTime(request.at)}
        </div>
      </div>
      <div className="pane__b">
        <section>
          <h3 className="pane__k">{text.request}</h3>
          <dl className="kv">
            {request.path && (
              <>
                <dt>{text.path}</dt>
                <dd>{request.path}</dd>
              </>
            )}
            <dt>{text.status}</dt>
            <dd>{request.fault ?? text.accepted}</dd>
          </dl>
        </section>
        <section>
          <h3 className="pane__k">{text.workflows}</h3>
          {request.triggered
            .filter((one) => one.matched || one.fault)
            .map((one, at) => (
              <TriggerResult
                key={`${one.workflow} ${one.step ?? ""} ${at}`}
                triggered={one}
              />
            ))}
          {!request.triggered.some((one) => one.matched || one.fault) && (
            <div className="ev__c">{text.noWorkflows}</div>
          )}
        </section>
        {can("read-trigger-call") && <DeliveryBody id={request.id} />}
      </div>
    </div>
  );
}

function TriggerResult({
  triggered,
}: {
  triggered: TriggerOutcome;
}): ReactElement {
  const text = useMessages(messages);
  const names = useWorkflowNames();
  const workflow = triggered.workflow
    ? workflowTitle(triggered.workflow, names)
    : undefined;
  return (
    <dl className="kv">
      <dt title={triggered.workflow || undefined}>
        {[triggered.trigger, workflow].filter(Boolean).join(" · ") ||
          text.trigger}
      </dt>
      <dd>
        {!triggered.matched && triggered.fault === undefined && text.notMatched}
        {triggered.fault !== undefined && triggered.fault}
        {triggered.matched && triggered.fault === undefined && (
          <>
            {triggered.element === undefined
              ? text.matched
              : formatElement(triggered.element)}
            {triggered.step === undefined ? "" : text.atStep(triggered.step)}
            {triggered.run && <TriggeredRun id={triggered.run} />}
          </>
        )}
      </dd>
    </dl>
  );
}

function TriggeredRun({ id }: { id: string }) {
  const can = useAllowed();
  const text = useMessages(messages);
  const answer = useApiQuery(
    ["trigger-run", id],
    () => run(id),
    (value) => value.ok && !isRunTerminal(value.value),
    !can("read-run"),
  );
  if (!can("read-run")) return <span className="trigger-run">{id}</span>;
  return (
    <div className="trigger-run">
      <Link to="/runs/$run" params={{ run: id }}>
        {text.viewRun} {id}
      </Link>
      {answer?.ok && (
        <>
          <Pill state={answer.value.state} />
          <span>
            {text.step} {answer.value.step}
          </span>
        </>
      )}
    </div>
  );
}

function DeliveryBody({ id }: { id: string }): ReactElement {
  const text = useMessages(messages);
  const answer = useApiQuery(
    ["hook-delivery", id],
    () => hookDelivery(id),
    () => false,
  );
  if (!answer) return <Note>{text.loadingRequest}</Note>;
  if (!answer.ok) return <Note error>{errorMessage(answer.error)}</Note>;
  const request = answer.value;
  const body = decodeBody(request.body);
  let content = body;
  try {
    content = JSON.stringify(JSON.parse(body), null, 2);
  } catch {
    /* Non-JSON payloads keep their original text. */
  }
  return (
    <section className="hook-payload">
      <h3 className="pane__k">{text.requestBody}</h3>
      <pre>{content}</pre>
      <details>
        <summary>{text.headers}</summary>
        <dl className="kv">
          {Object.entries(request.headers ?? {}).map(([name, values]) => (
            <div key={name}>
              <dt>{name}</dt>
              <dd>{values.join(", ")}</dd>
            </div>
          ))}
        </dl>
      </details>
    </section>
  );
}

// Decode retained payload bytes for display; preserve base64 when they are not valid UTF-8.
function decodeBody(body: string | undefined): string {
  if (body === undefined || body === "") {
    return messages[currentLanguage()].noBody;
  }
  try {
    const bytes = Uint8Array.from(atob(body), (one) => one.charCodeAt(0));
    return new TextDecoder("utf-8", { fatal: true }).decode(bytes);
  } catch {
    return body;
  }
}

function deliveryElement(request: TriggerCall): string {
  const found = request.triggered.find((one) => one.element !== undefined);
  return found?.element === undefined ? "—" : found.element.id;
}

function deliveryRuns(request: TriggerCall): string {
  return request.triggered
    .filter((one) => one.run !== undefined)
    .map((one) => one.run)
    .join(", ");
}

const messages = defineMessages({
  en: {
    all: "All",
    startedRun: "Started a run",
    noRun: "No run",
    errors: "Errors",
    receivedCalls: "Received calls · newest first",
    search: "Search",
    searchCalls: "Search trigger calls…",
    result: "Result",
    loadingCalls: "Loading trigger calls…",
    time: "Time",
    trigger: "Trigger",
    element: "Element",
    runs: "Runs",
    noMatch: "No matching calls.",
    back: "← Back to calls",
    received: "Received",
    request: "Request",
    path: "Path",
    status: "Status",
    accepted: "Accepted",
    workflows: "Workflows",
    noWorkflows: "No workflows triggered.",
    notMatched: "Not matched",
    matched: "Matched",
    atStep: (step: string) => ` · at ${step}`,
    viewRun: "View run",
    step: "Step",
    loadingRequest: "Loading request…",
    requestBody: "Request body",
    headers: "Headers",
    noBody: "No body",
  },
  fr: {
    all: "Tous",
    startedRun: "A lancé un run",
    noRun: "Aucun run",
    errors: "Erreurs",
    receivedCalls: "Appels reçus · plus récents en premier",
    search: "Rechercher",
    searchCalls: "Rechercher des appels de déclencheurs…",
    result: "Résultat",
    loadingCalls: "Chargement des appels de déclencheurs…",
    time: "Heure",
    trigger: "Déclencheur",
    element: "Élément",
    runs: "Runs",
    noMatch: "Aucun appel correspondant.",
    back: "← Retour aux appels",
    received: "Reçu à",
    request: "Requête",
    path: "Chemin",
    status: "État",
    accepted: "Accepté",
    workflows: "Workflows",
    noWorkflows: "Aucun workflow déclenché.",
    notMatched: "Non correspondant",
    matched: "Correspondant",
    atStep: (step) => ` · étape ${step}`,
    viewRun: "Voir le run",
    step: "Étape",
    loadingRequest: "Chargement de la requête…",
    requestBody: "Corps de la requête",
    headers: "En-têtes",
    noBody: "Aucun corps",
  },
});

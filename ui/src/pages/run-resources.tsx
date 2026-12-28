import { useEffect, useState, type ReactElement } from "react";
import { Link } from "@tanstack/react-router";
import { Button } from "../../../design-system/src/components/Button";
import { Table } from "../../../design-system/src/components/Table";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import { attempts } from "../api/api";
import { errorMessage } from "../api/errors";
import { runActivity, type Call } from "../api/run-activity";
import { formatDateTime } from "../format";
import { FilterTags, type FilterTag } from "../parts/filter-tags";
import { Note } from "../parts/note";
import { Pagination, usePageCursor } from "../parts/pagination";
import { useAllowed } from "../shell/permissions";
import { useApiQuery } from "../shell/queries";
import {
  CallDetails,
  callPlace,
  callTitle,
  messages as callMessages,
} from "./run-call";
import "./run-resources.css";

const resources: Call["resource"][] = [
  "memory",
  "knowledge",
  "files",
  "scratch",
  "attachments",
  "input",
  "output",
  "resources",
  "api",
];
const outcomes: Call["outcome"][] = ["retained", "unretained", "refused"];

// What a run's jobs, or one of them, did to memory, knowledge and files. A
// command that transferred several files is one row, which opens its calls.
export function RunResources({
  trial = false,
  run,
  job,
  stepEntry,
  active,
}: {
  run: string;
  trial?: boolean;
  job?: string;
  stepEntry?: number;
  active: boolean;
}): ReactElement {
  const text = useMessages(messages);
  const callText = useMessages(callMessages);
  const allowed = useAllowed(trial)("list-run-activity");
  const [tags, setTags] = useState<FilterTag[]>([]);
  const [selected, setSelected] = useState<Call>();
  const [command, setCommand] = useState<Call>();
  const chosen = (field: string) =>
    tags.find((tag) => tag.field === field)?.value;
  const root = {
    stepEntry,
    jobRunId: job ?? chosen("job"),
    resource: chosen("resource"),
    direction: chosen("direction"),
    outcome: chosen("outcome"),
    q: chosen("text"),
  };
  const filters = command
    ? { ...root, jobRunId: command.jobRunId, groupId: command.group!.id }
    : { ...root, grouped: true };
  const selection = JSON.stringify([run, filters]);
  // Leaving a command returns to the page it was opened from.
  const rootPosition = usePageCursor(JSON.stringify([run, root]));
  const commandPosition = usePageCursor(selection);
  const position = command ? commandPosition : rootPosition;
  const jobs = useApiQuery(
    ["attempts", run],
    () => attempts(run),
    () => active,
    !allowed,
  );
  const answer = useApiQuery(
    ["run-activity", selection, position.cursor, position.limit],
    () => runActivity(run, filters, position.cursor, position.limit),
    () => active && position.page === 1,
    !allowed,
  );
  useEffect(() => setSelected(undefined), [selection]);
  useEffect(() => setCommand(undefined), [run, job, stepEntry]);

  if (allowed === undefined) return <Note>{text.loadingPermissions}</Note>;
  if (!allowed) return <Note>{text.denied}</Note>;

  const commandOf = (call: Call) => (command ? undefined : call.group);
  const open = (call: Call) =>
    commandOf(call) ? setCommand(call) : setSelected(call);
  const attemptsRead = jobs?.ok ? jobs.value : [];
  function jobLabel(id: string): string {
    const found = attemptsRead.find((item) => item.id === id);
    return found
      ? text.jobLabel(found.step, found.job, found.stepEntry, found.number)
      : id;
  }
  return (
    <section className="run-resources" aria-label={text.title}>
      {command && (
        <div className="resource-group-navigation">
          <Button variant="quiet" onClick={() => setCommand(undefined)}>
            {text.back}
          </Button>
          <strong>
            {command.group!.operation} {command.group!.root}
          </strong>
        </div>
      )}
      <FilterTags
        label={text.filters}
        tags={tags}
        onChange={setTags}
        fields={[
          {
            key: "text",
            label: text.contains,
            default: true,
            placeholder: text.containsHint,
          },
          {
            key: "resource",
            label: text.resource,
            options: resources.map((value) => ({
              value,
              label: callText.resourceName(value),
            })),
          },
          {
            key: "direction",
            label: text.access,
            options: [
              { value: "read", label: text.read },
              { value: "write", label: text.write },
            ],
          },
          {
            key: "outcome",
            label: callText.outcome,
            options: outcomes.map((value) => ({
              value,
              label: callText.outcomeName(value),
            })),
          },
          ...(job
            ? []
            : [
                {
                  key: "job",
                  label: "Job",
                  options: attemptsRead
                    .filter(
                      (item) =>
                        stepEntry === undefined || item.stepEntry === stepEntry,
                    )
                    .map(({ id }) => ({ value: id, label: jobLabel(id) })),
                },
              ]),
        ]}
      />
      {!answer ? (
        <Note>{text.loading}</Note>
      ) : !answer.ok ? (
        <Note error>{errorMessage(answer.error)}</Note>
      ) : (
        <>
          <Table
            caption={text.title}
            rows={answer.value.items}
            rowKey={(call) => String(call.id)}
            onRowActivate={open}
            columns={[
              {
                key: "resource",
                header: text.resource,
                cell: (call) => {
                  const group = commandOf(call);
                  return (
                    <div className="resource-operation__name">
                      <button type="button" onClick={() => open(call)}>
                        {group
                          ? `${group.operation} ${group.root}`
                          : callTitle(call)}
                      </button>
                      <span>
                        {callPlace(call)}
                        {group && ` · ${text.calls(group.count ?? 1)}`}
                      </span>
                    </div>
                  );
                },
              },
              {
                key: "operation",
                header: callText.operation,
                cell: (call) =>
                  [
                    commandOf(call)?.operation ??
                      callText.operationName(call.operation),
                    ...(call.outcome === "retained"
                      ? []
                      : [callText.outcomeName(call.outcome)]),
                  ].join(" · "),
              },
              ...(job
                ? []
                : [
                    {
                      key: "job",
                      header: "Job",
                      secondary: true,
                      cell: (call: Call) => (
                        <Link
                          to="/runs/$run/attempts/$attempt"
                          search={true}
                          params={{ run, attempt: call.jobRunId }}
                        >
                          {jobLabel(call.jobRunId)}
                        </Link>
                      ),
                    },
                  ]),
              {
                key: "at",
                header: callText.time,
                secondary: true,
                cell: (call) => (
                  <time dateTime={call.at}>{formatDateTime(call.at)}</time>
                ),
              },
            ]}
            empty={text.none}
            mobileMetadata={(call) => formatDateTime(call.at)}
          />
          <Pagination
            label={text.pages}
            position={position}
            next={answer.value.nextPageToken}
            rowCount={answer.value.items.length}
          />
        </>
      )}
      {selected && (
        <CallDetails
          trial={trial}
          key={selected.id}
          run={run}
          call={selected}
          jobLabel={jobLabel(selected.jobRunId)}
          close={() => setSelected(undefined)}
        />
      )}
    </section>
  );
}

const messages = defineMessages({
  en: {
    title: "Resource activity",
    loadingPermissions: "Loading permissions…",
    denied: "You do not have permission to read this activity.",
    loading: "Loading activity…",
    none: "No matching call.",
    pages: "Activity pages",
    back: "Back to activity",
    filters: "Filter the activity",
    contains: "Contains",
    containsHint: "Text in a key or a search…",
    resource: "Resource",
    access: "Access",
    read: "Read",
    write: "Write",
    calls: (count: number) => (count === 1 ? "1 call" : `${count} calls`),
    jobLabel: (step: string, job: string, visit: number, attempt: number) =>
      `${step} / ${job} · visit ${visit} · attempt ${attempt}`,
  },
  fr: {
    title: "Activité des ressources",
    loadingPermissions: "Chargement des permissions…",
    denied: "Vous n'avez pas la permission de lire cette activité.",
    loading: "Chargement de l'activité…",
    none: "Aucun appel correspondant.",
    pages: "Pages de l'activité",
    back: "Retour à l'activité",
    filters: "Filtrer l'activité",
    contains: "Contient",
    containsHint: "Texte d'une clé ou d'une recherche…",
    resource: "Ressource",
    access: "Accès",
    read: "Lecture",
    write: "Écriture",
    calls: (count) => (count <= 1 ? `${count} appel` : `${count} appels`),
    jobLabel: (step, job, visit, attempt) =>
      `${step} / ${job} · passage ${visit} · tentative ${attempt}`,
  },
});

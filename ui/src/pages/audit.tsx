import type { ReactElement } from "react";
import { Link, useNavigate } from "@tanstack/react-router";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import { Status } from "../../../design-system/src/components/Status";
import { Table } from "../../../design-system/src/components/Table";
import {
  auditRecords,
  type AuditClass,
  type AuditFilters,
  type AuditRecord,
} from "../api/audit";
import { errorMessage } from "../api/errors";
import { formatDateTime } from "../format";
import { FilterTags, type FilterTag } from "../parts/filter-tags";
import { Note } from "../parts/note";
import { Pagination, usePageCursor } from "../parts/pagination";
import { useAllowed } from "../shell/permissions";
import { useApiQuery } from "../shell/queries";
import { dayAfter, parseDay } from "./dashboard-period";
import "./credential-lists.css";
import "./audit.css";

const classes: AuditClass[] = ["writes", "refusals", "reads"];
const tagged = [
  "text",
  "class",
  "principal",
  "operation",
  "run",
  "jobRun",
] as const;

// What the list shows, kept in the URL. from and to are local days, both
// included.
export type AuditSelection = AuditFilters;

export function readAuditSelection(
  search: Record<string, unknown>,
): AuditSelection {
  const text = (value: unknown) =>
    typeof value === "string" || typeof value === "number"
      ? String(value) || undefined
      : undefined;
  const day = (value: unknown) =>
    typeof value === "string" && parseDay(value) ? value : undefined;
  return {
    text: text(search.text),
    class: classes.find((one) => one === search.class),
    principal: text(search.principal),
    operation: text(search.operation),
    run: text(search.run),
    jobRun: text(search.jobRun),
    from: day(search.from),
    to: day(search.to),
  };
}

function requested({ from, to, ...rest }: AuditSelection): AuditFilters {
  return {
    ...rest,
    from: from && parseDay(from)!.toISOString(),
    to: to && dayAfter(parseDay(to)!).toISOString(),
  };
}

// Who called ordos and with what result.
export function Audit({
  selection,
}: {
  selection: AuditSelection;
}): ReactElement {
  const text = useMessages(messages);
  const classNames = useMessages(classLabels);
  const navigate = useNavigate();
  const can = useAllowed();
  const position = usePageCursor(JSON.stringify(selection), 50, "audit");
  const answer = useApiQuery(
    ["audit", selection, position.cursor, position.limit],
    () => auditRecords(requested(selection), position),
    () => false,
  );
  const records = answer?.ok ? answer.value.items : [];
  const show = (next: AuditSelection) =>
    void navigate({ to: "/audit", search: next });
  const day = (field: "from" | "to") => (
    <label className="audit-day">
      {text[field]}
      <input
        type="date"
        value={selection[field] ?? ""}
        onChange={(event) =>
          show({ ...selection, [field]: event.target.value || undefined })
        }
      />
    </label>
  );
  return (
    <section
      className="admin-card admin-wide credential-list audit-list"
      aria-label={text.title}
    >
      <FilterTags
        fields={[
          {
            key: "text",
            label: text.path,
            default: true,
            placeholder: text.searchPath,
          },
          {
            key: "class",
            label: text.result,
            options: classes.map((value) => ({
              value,
              label: classNames[value],
            })),
          },
          { key: "principal", label: text.principal },
          { key: "operation", label: text.operation },
          { key: "run", label: text.run },
          { key: "jobRun", label: text.job },
        ]}
        tags={tagged.flatMap((field): FilterTag[] => {
          const value = selection[field];
          return value ? [{ field, value }] : [];
        })}
        onChange={(tags) =>
          show({
            ...readAuditSelection(
              Object.fromEntries(tags.map((tag) => [tag.field, tag.value])),
            ),
            from: selection.from,
            to: selection.to,
          })
        }
        trailing={
          <div className="audit-days">
            {day("from")}
            {day("to")}
          </div>
        }
      />
      {answer === undefined && <Note>{text.reading}</Note>}
      {answer !== undefined && !answer.ok && (
        <Note error>{errorMessage(answer.error)}</Note>
      )}
      <Table
        caption={text.requests}
        rows={records}
        rowKey={(record) => String(record.id)}
        columns={[
          {
            key: "request",
            header: text.request,
            cell: (record) => <Request record={record} />,
          },
          {
            key: "principal",
            header: text.principal,
            width: "26%",
            cell: (record) => (
              <>
                <button
                  className="credential-name"
                  type="button"
                  title={text.onlyPrincipal(record.principal)}
                  onClick={() =>
                    show({ ...selection, principal: record.principal })
                  }
                >
                  {record.principal}
                </button>
                {record.runId && can("read-run") && (
                  <span className="audit-run">
                    <Link to="/runs/$run" params={{ run: record.runId }}>
                      {text.openRun(record.runId)}
                    </Link>
                  </span>
                )}
              </>
            ),
          },
          {
            key: "result",
            header: text.result,
            width: "14%",
            cell: (record) => <Result record={record} />,
          },
          {
            key: "when",
            header: text.when,
            width: "17%",
            cell: (record) => (
              <time dateTime={record.at}>{formatDateTime(record.at)}</time>
            ),
          },
        ]}
        empty={answer?.ok ? text.none : undefined}
      />
      <Pagination
        position={position}
        next={answer?.ok ? answer.value.nextPageToken : undefined}
        label={text.pages}
        rowCount={records.length}
      />
    </section>
  );
}

function Request({ record }: { record: AuditRecord }): ReactElement {
  return (
    <div className="audit-request">
      <code>
        {record.method} {record.path}
      </code>
      <span>{record.operation}</span>
      {record.objects?.map((path) => (
        <code key={path}>{path}</code>
      ))}
    </div>
  );
}

function Result({ record }: { record: AuditRecord }): ReactElement {
  const text = useMessages(messages);
  const classNames = useMessages(classLabels);
  const failed = record.status >= 400;
  // A job's write outside its grant is answered but not retained.
  const label =
    record.class === "refusals" && !failed
      ? text.unretained
      : record.class !== "refusals" && failed
        ? text.failed
        : classNames[record.class];
  const tone =
    record.class === "refusals"
      ? "failure"
      : failed
        ? "waiting"
        : record.class === "writes"
          ? "success"
          : "neutral";
  return (
    <span className="audit-result">
      <Status tone={tone}>{label}</Status>
      <span>{record.status}</span>
    </span>
  );
}

export const classLabels = defineMessages({
  en: { reads: "Read", writes: "Change", refusals: "Refused" },
  fr: { reads: "Lecture", writes: "Changement", refusals: "Refusé" },
});

const messages = defineMessages({
  en: {
    title: "Audit",
    reading: "Reading the audit…",
    requests: "Recorded requests",
    request: "Request",
    path: "Path",
    searchPath: "Search a path",
    result: "Result",
    principal: "Caller",
    operation: "Operation",
    run: "Run",
    job: "Job run",
    from: "From",
    to: "To",
    when: "When",
    onlyPrincipal: (principal: string) => `Show only ${principal}`,
    openRun: (run: string) => `Run ${run}`,
    unretained: "Not retained",
    failed: "Failed",
    none: "No recorded request matches.",
    pages: "Audit pages",
  },
  fr: {
    title: "Audit",
    reading: "Lecture de l'audit…",
    requests: "Requêtes enregistrées",
    request: "Requête",
    path: "Chemin",
    searchPath: "Rechercher un chemin",
    result: "Résultat",
    principal: "Appelant",
    operation: "Opération",
    run: "Run",
    job: "Exécution de job",
    from: "Du",
    to: "Au",
    when: "Date",
    onlyPrincipal: (principal) => `Ne montrer que ${principal}`,
    openRun: (run) => `Run ${run}`,
    unretained: "Non retenu",
    failed: "Échec",
    none: "Aucune requête enregistrée ne correspond.",
    pages: "Pages de l'audit",
  },
});

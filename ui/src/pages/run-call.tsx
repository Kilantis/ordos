import { useRef, useState, type ReactElement } from "react";
import { Link } from "@tanstack/react-router";
import { Button } from "../../../design-system/src/components/Button";
import { Disclosure } from "../../../design-system/src/components/Disclosure";
import { Properties } from "../../../design-system/src/components/Properties";
import {
  currentLanguage,
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";
import { errorMessage } from "../api/errors";
import { previewBytes } from "../api/files";
import type { ApiError, ApiResult } from "../api/http";
import {
  comparable,
  holdsEntries,
  readRecordedEntry,
  readRecordedFile,
  recordedFilePath,
  runActivity,
  type ActivityVersion,
  type Call,
  type Comparable,
} from "../api/run-activity";
import { formatBytes, formatDateTime } from "../format";
import { AsyncTextDiff } from "../parts/async-text-diff";
import { Drawer } from "../parts/drawer";
import { Note } from "../parts/note";
import { Pagination, usePageCursor } from "../parts/pagination";
import { useAllowed } from "../shell/permissions";
import { useApiQuery } from "../shell/queries";
import { FileContent, kindLabel } from "./file-panels";

export function callTitle({ key, query }: Call): string {
  return key || (query ? `“${query}”` : messages[currentLanguage()].allKeys);
}

// What the call addressed: memory and files are an element's or global.
export function callPlace({ resource, element }: Call): string {
  const text = messages[currentLanguage()];
  const layered = resource === "memory" || resource === "files";
  return (
    text.resourceName(resource) +
    (layered ? ` · ${element ?? text.global}` : "")
  );
}

// The versions a comparison puts side by side.
type Versions = Pick<Call, "before" | "version">;

export function CallDetails({
  trial = false,
  run,
  call,
  jobLabel,
  close,
}: {
  run: string;
  call: Call;
  jobLabel: string;
  trial?: boolean;
  close: () => void;
}): ReactElement {
  const text = useMessages(messages);
  const frame = useRef<HTMLDialogElement>(null);
  const [comparing, setComparing] = useState(false);
  const [shown, setShown] = useState<Versions>(call);
  const can = useAllowed(trial);
  const recorded = call.version !== undefined || call.before !== undefined;
  const mayRead = can(
    holdsEntries(call) ? "read-run-activity-entry" : "read-run-activity-file",
  );
  let body: ReactElement;
  if (call.submitted)
    body = <pre className="resource-operation__content">{call.submitted}</pre>;
  else if (!recorded) body = <Note>{text.noContent(call)}</Note>;
  else if (!mayRead) body = <Note>{text.denied}</Note>;
  else
    body = (
      <>
        <RecordedVersions
          run={run}
          call={call}
          onView={(version) => {
            setShown({ version });
            setComparing(false);
          }}
          onCompare={(before) => {
            setShown({ before, version: shown.version });
            setComparing(true);
          }}
        />
        {shown.before && (
          <Button variant="outline" onClick={() => setComparing(!comparing)}>
            {comparing ? text.hideDiff : text.viewDiff}
          </Button>
        )}
        {comparing ? (
          <VersionDiff run={run} call={call} versions={shown} />
        ) : (
          <>
            {!shown.version && <Note>{text.beforeDeletion}</Note>}
            <RecordedContent
              run={run}
              call={call}
              version={(shown.version ?? shown.before)!}
            />
          </>
        )}
      </>
    );
  return (
    <Drawer
      frame={frame}
      title={callTitle(call)}
      busy={false}
      onClose={close}
    >
      <div className="resource-operation__detail">
        <Properties
          items={[
            { label: text.location, value: callPlace(call) },
            {
              label: text.operation,
              value: text.operationName(call.operation),
            },
            ...(call.outcome === "retained"
              ? []
              : [
                  {
                    label: text.outcome,
                    value: text.outcomeDetail(call),
                  },
                ]),
            ...(call.query ? [{ label: text.query, value: call.query }] : []),
            {
              label: "Job",
              value: (
                <Link
                  to="/runs/$run/attempts/$attempt"
                  search={true}
                  params={{ run, attempt: call.jobRunId }}
                >
                  {jobLabel}
                </Link>
              ),
            },
            { label: text.time, value: formatDateTime(call.at) },
          ]}
        />
        {body}
      </div>
    </Drawer>
  );
}

// The versions the run's jobs met under the key of a call: the global ones and
// the element's.
function RecordedVersions({
  run,
  call,
  onView,
  onCompare,
}: {
  run: string;
  call: Call;
  onView: (version: ActivityVersion) => void;
  onCompare: (version: ActivityVersion) => void;
}): ReactElement {
  const text = useMessages(messages);
  const [open, setOpen] = useState(false);
  const filters = { resource: call.resource, key: call.key };
  const position = usePageCursor(JSON.stringify([run, filters]));
  const answer = useApiQuery(
    ["run-activity", run, filters, position.cursor, position.limit],
    () => runActivity(run, filters, position.cursor, position.limit),
    () => false,
    !open,
  );
  const versions = new Map<
    string,
    { version: ActivityVersion; at: string; place: string }
  >();
  if (answer?.ok)
    for (const met of answer.value.items)
      for (const version of [met.before, met.version]) {
        if (!version) continue;
        versions.set(`${version.item}:${version.revision}`, {
          version,
          at: met.at,
          // A deletion alone does not identify the layer of the old version.
          place: !met.version && met.element
            ? text.resourceName(met.resource)
            : callPlace(
                version.item === met.version?.item
                  ? met
                  : { ...met, element: undefined },
              ),
        });
      }
  return (
    <section aria-label={text.recordedVersions}>
      <Button variant="quiet" onClick={() => setOpen(!open)}>
        {open ? text.hideVersions : text.versionHistory}
      </Button>
      {open &&
        (!answer ? (
          <Note>{text.loading}</Note>
        ) : !answer.ok ? (
          <Note error>{errorMessage(answer.error)}</Note>
        ) : (
          <>
            <ul className="resource-version-list">
              {[...versions].map(([key, { version, at, place }]) => (
                <li key={key}>
                  <strong>
                    {text.revisionNumber(version.revision)} · {place}
                  </strong>
                  <time dateTime={at}>{formatDateTime(at)}</time>
                  <Button variant="quiet" onClick={() => onView(version)}>
                    {text.view}
                  </Button>
                  <Button
                    variant="quiet"
                    title={text.compareTitle}
                    onClick={() => onCompare(version)}
                  >
                    {text.compare}
                  </Button>
                </li>
              ))}
            </ul>
            <Pagination
              label={text.versionPages}
              position={position}
              next={answer.value.nextPageToken}
              rowCount={answer.value.items.length}
            />
          </>
        ))}
    </section>
  );
}

function RecordedContent({
  run,
  call,
  version,
}: {
  run: string;
  call: Call;
  version: ActivityVersion;
}): ReactElement {
  return holdsEntries(call) ? (
    <RecordedEntry run={run} version={version} />
  ) : (
    <RecordedFile run={run} version={version} />
  );
}

function Missing({ error }: { error: ApiError }): ReactElement {
  const text = useMessages(messages);
  return error.code === "NOT_FOUND" ? (
    <Note>{text.notKept}</Note>
  ) : (
    <Note error>{errorMessage(error)}</Note>
  );
}

function RecordedEntry({
  run,
  version,
}: {
  run: string;
  version: ActivityVersion;
}): ReactElement {
  const text = useMessages(messages);
  const answer = useApiQuery(
    ["recorded-entry", run, version],
    () => readRecordedEntry(run, version),
    () => false,
  );
  if (!answer) return <Note>{text.loading}</Note>;
  if (!answer.ok) return <Missing error={answer.error} />;
  return (
    <>
      <Properties
        items={[
          { label: text.summary, value: answer.value.summary },
          { label: text.revision, value: answer.value.revision },
        ]}
      />
      <pre className="resource-operation__content">{answer.value.content}</pre>
    </>
  );
}

function RecordedFile({
  run,
  version,
}: {
  run: string;
  version: ActivityVersion;
}): ReactElement {
  const text = useMessages(messages);
  const answer = useApiQuery(
    ["recorded-file", run, version],
    () => readRecordedFile(run, version),
    () => false,
  );
  if (!answer) return <Note>{text.loading}</Note>;
  if (!answer.ok) return <Missing error={answer.error} />;
  const file = answer.value;
  return (
    <section className="file-preview" aria-label={text.recordedContent}>
      <Properties
        items={[
          { label: text.type, value: kindLabel(file.kind) },
          { label: text.size, value: formatBytes(file.size) },
          { label: text.mode, value: file.mode.toString(8) },
          { label: text.revision, value: file.revision },
          ...Object.entries(file.labels ?? {}).map(([label, value]) => ({
            label,
            value,
          })),
        ]}
      />
      <FileContent path={recordedFilePath(run, version)} file={file} />
    </section>
  );
}

const nothing: Comparable = { size: 0, text: "", about: {} };

function useComparable(
  run: string,
  call: Call,
  version: ActivityVersion | undefined,
): ApiResult<Comparable> | undefined {
  const answer = useApiQuery(
    ["comparable-version", run, version],
    () => comparable(run, call, version!),
    () => false,
    !version,
  );
  return version ? answer : { ok: true, value: nothing };
}

export function VersionDiff({
  run,
  call,
  versions,
}: {
  run: string;
  call: Call;
  versions: Versions;
}): ReactElement {
  const text = useMessages(messages);
  const [detailsOpen, setDetailsOpen] = useState(false);
  const before = useComparable(run, call, versions.before);
  const after = useComparable(run, call, versions.version);
  if (!before || !after) return <Note>{text.loading}</Note>;
  if (!before.ok) return <Missing error={before.error} />;
  if (!after.ok) return <Missing error={after.error} />;
  const [old, now] = [before.value, after.value];
  const about = [old, now].map((side) => JSON.stringify(side.about, null, 2));
  return (
    <>
      {old.text === undefined || now.text === undefined ? (
        <Note>
          {[
            text.contentChanged(formatBytes(old.size), formatBytes(now.size)),
            Math.max(old.size, now.size) > previewBytes
              ? text.tooLong
              : text.notText,
          ].join(" ")}
        </Note>
      ) : (
        <AsyncTextDiff before={old.text} after={now.text} />
      )}
      {about[0] !== about[1] && (
        <Disclosure
          title={text.detailChanges}
          open={detailsOpen}
          onOpenChange={setDetailsOpen}
        >
          {detailsOpen && (
            <AsyncTextDiff before={about[0]!} after={about[1]!} />
          )}
        </Disclosure>
      )}
    </>
  );
}

export const messages = defineMessages({
  en: {
    resourceName: (resource: Call["resource"]): string =>
      ({
        memory: "Memory",
        knowledge: "Knowledge",
        files: "Files",
        scratch: "Temporary files",
        attachments: "Files of knowledge",
        input: "Inputs",
        output: "Outputs",
        resources: "Definition resources",
        api: "ordos API",
      })[resource],
    operationName: (operation: Call["operation"]): string =>
      ({
        read: "read",
        list: "list",
        search: "search",
        write: "write",
        delete: "delete",
        label: "describe",
      })[operation],
    outcomeName: (outcome: Call["outcome"]): string =>
      ({
        retained: "retained",
        unretained: "not retained",
        refused: "refused",
      })[outcome],
    outcomeDetail: ({ outcome, contentRemoved }: Call): string =>
      outcome === "refused"
        ? "Refused: the job's access or roles do not allow this call."
        : contentRemoved
          ? "Not retained: the job's access does not allow this write."
          : "Not retained: the job's access does not allow this write. It is kept here only.",
    global: "Global",
    allKeys: "All keys",
    location: "Location",
    operation: "Operation",
    outcome: "Outcome",
    query: "Search",
    time: "Time",
    noContent: ({
      operation,
      resource,
      outcome,
      contentRemoved,
    }: Call): string => {
      if (contentRemoved)
        return "The lifecycle deleted what this call sent.";
      if (outcome === "refused") return "No content was recorded for this call.";
      return operation === "list" && resource === "input"
        ? "This call read the inputs of the job."
        : operation === "list"
          ? "This call listed keys. It read no content."
          : resource === "output"
            ? "The run's overview shows what its jobs added as outputs."
            : "No content was recorded for this call.";
    },
    denied: "You do not have permission to read what this call recorded.",
    hideDiff: "Hide diff",
    viewDiff: "View diff",
    beforeDeletion: "Content just before this deletion.",
    recordedVersions: "Recorded versions",
    hideVersions: "Hide versions",
    versionHistory: "Version history in this run",
    versionPages: "Version pages",
    revisionNumber: (revision: number) => `Revision ${revision}`,
    view: "View",
    compare: "Compare",
    compareTitle: "Compare with the version shown",
    loading: "Loading…",
    notKept: "The content of this version is no longer kept.",
    recordedContent: "Recorded content",
    summary: "Summary",
    revision: "Revision",
    type: "Type",
    size: "Size",
    mode: "Mode",
    detailChanges: "Changes to the description",
    contentChanged: (before: string, after: string) =>
      `Content changed: ${before} → ${after}.`,
    tooLong: "It is too long to compare as text.",
    notText: "It is not text, so there are no lines to compare.",
  },
  fr: {
    resourceName: (resource) =>
      ({
        memory: "Mémoire",
        knowledge: "Connaissances",
        files: "Fichiers",
        scratch: "Fichiers temporaires",
        attachments: "Fichiers des connaissances",
        input: "Entrées",
        output: "Sorties",
        resources: "Ressources des définitions",
        api: "API ordos",
      })[resource],
    operationName: (operation) =>
      ({
        read: "lecture",
        list: "liste",
        search: "recherche",
        write: "écriture",
        delete: "suppression",
        label: "description",
      })[operation],
    outcomeName: (outcome) =>
      ({
        retained: "retenu",
        unretained: "non retenu",
        refused: "refusé",
      })[outcome],
    outcomeDetail: ({ outcome, contentRemoved }) =>
      outcome === "refused"
        ? "Refusé : l'accès ou les rôles du job ne permettent pas cet appel."
        : contentRemoved
          ? "Non retenu : l'accès du job ne permet pas cette écriture."
          : "Non retenu : l'accès du job ne permet pas cette écriture. Elle n'est conservée qu'ici.",
    global: "Global",
    allKeys: "Toutes les clés",
    location: "Emplacement",
    operation: "Opération",
    outcome: "Résultat",
    query: "Recherche",
    time: "Heure",
    noContent: ({ operation, resource, outcome, contentRemoved }) => {
      if (contentRemoved)
        return "Le cycle de vie a supprimé ce que cet appel a envoyé.";
      if (outcome === "refused") return "Aucun contenu n'a été enregistré pour cet appel.";
      return operation === "list" && resource === "input"
        ? "Cet appel a lu les entrées du job."
        : operation === "list"
          ? "Cet appel a listé des clés. Il n'a lu aucun contenu."
          : resource === "output"
            ? "La synthèse du run montre ce que ses jobs ont ajouté en sortie."
            : "Aucun contenu n'a été enregistré pour cet appel.";
    },
    denied:
      "Vous n'avez pas la permission de lire ce que cet appel a enregistré.",
    hideDiff: "Masquer le diff",
    viewDiff: "Afficher le diff",
    beforeDeletion: "Contenu juste avant cette suppression.",
    recordedVersions: "Versions enregistrées",
    hideVersions: "Masquer les versions",
    versionHistory: "Historique des versions dans ce run",
    versionPages: "Pages des versions",
    revisionNumber: (revision) => `Révision ${revision}`,
    view: "Afficher",
    compare: "Comparer",
    compareTitle: "Comparer avec la version affichée",
    loading: "Chargement…",
    notKept: "Le contenu de cette version n'est plus conservé.",
    recordedContent: "Contenu enregistré",
    summary: "Résumé",
    revision: "Révision",
    type: "Type",
    size: "Taille",
    mode: "Mode",
    detailChanges: "Changements de la description",
    contentChanged: (before, after) =>
      `Contenu modifié : ${before} → ${after}.`,
    tooLong: "Il est trop long pour être comparé en texte.",
    notText: "Ce n'est pas du texte, il n'y a donc pas de lignes à comparer.",
  },
});

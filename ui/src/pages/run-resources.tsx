import { useEffect, useRef, useState } from "react";
import { Link } from "@tanstack/react-router";
import { Tabs } from "../../../design-system/src/components/Tabs";
import { Table } from "../../../design-system/src/components/Table";
import { Properties } from "../../../design-system/src/components/Properties";
import { Button } from "../../../design-system/src/components/Button";
import { attempts } from "../api/api";
import { apiUrl, get } from "../api/http";
import type {
  ActivityVersion,
  Object as StoredObject,
  RunActivityItem,
  TextEntryContent,
} from "../api/contract";
import {
  activityObjectPath,
  readRecordedEntry,
  recordedVersions,
  resourceActivity,
} from "../api/resource-activity";
import type { ResourceKind } from "../api/resource-activity";
import { errorMessage } from "../api/errors";
import { formatBytes, formatDateTime } from "../format";
import { useApiQuery } from "../shell/queries";
import { useAllowed } from "../shell/permissions";
import { FilterTags } from "../parts/filter-tags";
import type { FilterTag } from "../parts/filter-tags";
import { Pagination, usePageCursor } from "../parts/pagination";
import { Note } from "../parts/note";
import { Drawer } from "../parts/drawer";
import { AsyncTextDiff } from "../parts/async-text-diff";
import { Disclosure } from "../../../design-system/src/components/Disclosure";
import {
  currentLanguage,
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";
import "./run-resources.css";

// Large files can be downloaded, but are not compared from a partial preview.
const previewLimit = 65536;

function decodeText(bytes: Uint8Array, size: number): string | undefined {
  try {
    const decoded = new TextDecoder("utf-8", { fatal: true }).decode(bytes, {
      stream: size > previewLimit,
    });
    if (!/[\x00-\x08\x0e-\x1f]/.test(decoded)) return decoded;
  } catch {
    /* Non-text files can be downloaded. */
  }
  return undefined;
}

// The operation as if it had replaced and left the given versions.
function withVersions(
  item: RunActivityItem,
  before: ActivityVersion | undefined,
  version: ActivityVersion | undefined,
): RunActivityItem {
  return item.objects
    ? {
        ...item,
        objects: {
          ...item.objects,
          revision: version?.revision ?? 0,
          beforeRevision: before?.revision,
        },
      }
    : { ...item, entry: { ...item.entry, before, version } };
}

export function RunResources({
  run,
  job,
  stepEntry,
  active,
}: {
  run: string;
  job?: string;
  stepEntry?: number;
  active: boolean;
}) {
  const text = useMessages(messages);
  const can = useAllowed();
  const [kind, setKind] = useState<ResourceKind>("objects");
  const [tags, setTags] = useState<FilterTag[]>([]);
  const [selected, setSelected] = useState<RunActivityItem>();
  const [group, setGroup] = useState<RunActivityItem>();
  const tabs = can("list-run-activity")
    ? [
        { key: "objects", label: text.objects },
        { key: "memory", label: text.memories },
        { key: "knowledge", label: text.knowledge },
      ]
    : [];
  const current = (
    tabs.some((tab) => tab.key === kind) ? kind : (tabs[0]?.key ?? kind)
  ) as ResourceKind;
  const allowed = tabs.length > 0;
  const filters = {
    stepEntry,
    groupId: group?.groupId,
    grouped: current === "objects" && !group ? true : undefined,
    jobRunId:
      group?.jobRunId ?? job ?? tags.find((tag) => tag.field === "job")?.value,
    direction: tags.find((tag) => tag.field === "direction")?.value,
    outcome: tags.find((tag) => tag.field === "outcome")?.value,
    scope: tags.find((tag) => tag.field === "scope")?.value,
    q: tags.find((tag) => tag.field === "text")?.value,
  };
  const selection = JSON.stringify([run, current, filters]);
  const rootPosition = usePageCursor(
    JSON.stringify([
      run,
      current,
      {
        ...filters,
        groupId: undefined,
        grouped: current === "objects" ? true : undefined,
        jobRunId: job ?? tags.find((tag) => tag.field === "job")?.value,
      },
    ]),
  );
  const groupPosition = usePageCursor(selection);
  const position = group ? groupPosition : rootPosition;
  const jobs = useApiQuery(
    ["attempts", run],
    () => attempts(run),
    () => active,
    !allowed,
  );
  const answer = useApiQuery(
    ["resource-activity", selection, position.cursor, position.limit],
    () =>
      resourceActivity(run, current, filters, position.cursor, position.limit),
    () => active && position.page === 1,
    !allowed,
  );
  useEffect(() => setSelected(undefined), [selection]);
  useEffect(() => setGroup(undefined), [run, job, stepEntry, current]);
  function open(row: RunActivityItem) {
    if (row.groupId && !group) setGroup(row);
    else setSelected(row);
  }
  function jobLabel(id: string) {
    const found = jobs?.ok
      ? jobs.value.find((item) => item.id === id)
      : undefined;
    return found
      ? text.jobLabel(found.step, found.job, found.stepEntry, found.number)
      : id;
  }
  return (
    <section className="run-resources" aria-label={text.resourceActivity}>
      {!allowed ? (
        <Note>
          {can("list-run-activity") === undefined
            ? text.loadingPermissions
            : text.noInspectPermission}
        </Note>
      ) : (
        <>
          <Tabs
            label={text.resourceTypes}
            tabs={tabs}
            active={current}
            onChange={(key) => {
              setKind(key as ResourceKind);
              setTags(
                tags.filter(
                  (tag) => tag.field !== "scope" && tag.field !== "outcome",
                ),
              );
            }}
          />
          {group && (
            <div className="resource-group-navigation">
              <Button variant="quiet" onClick={() => setGroup(undefined)}>
                {text.backToActivity}
              </Button>
              <strong>
                {group.groupOperation} {group.groupRoot}
              </strong>
            </div>
          )}
          <FilterTags
            label={text.resourceFilters}
            tags={tags}
            onChange={setTags}
            fields={[
              {
                key: "text",
                label: text.name,
                default: true,
                placeholder: text.findResource,
              },
              current === "objects"
                ? {
                    key: "scope",
                    label: text.scope,
                    options: [
                      "project",
                      "workflow",
                      "element",
                      "run",
                      "input",
                      "output",
                      "assets",
                    ].map((value) => ({ value, label: value })),
                  }
                : {
                    key: "outcome",
                    label: text.outcome,
                    options: (
                      ["retained", "unretained", "refused"] as const
                    ).map((value) => ({
                      value,
                      label: text.outcomeName(value),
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
              ...(!job
                ? [
                    {
                      key: "job",
                      label: "Job",
                      options: jobs?.ok
                        ? jobs.value
                            .filter(
                              (item) =>
                                stepEntry === undefined ||
                                item.stepEntry === stepEntry,
                            )
                            .map((item) => ({
                              value: item.id,
                              label: jobLabel(item.id),
                            }))
                        : [],
                    },
                  ]
                : []),
            ]}
          />
          {!answer ? (
            <Note>{text.loadingActivity}</Note>
          ) : !answer.ok ? (
            <Note error>{errorMessage(answer.error)}</Note>
          ) : (
            <>
              <Table
                caption={text.activity(current)}
                rows={answer.value.items}
                rowKey={(row) => `${row.resource}:${row.id}`}
                onRowActivate={open}
                columns={[
                  {
                    key: "resource",
                    header: text.resource,
                    cell: (row) => (
                      <div className="resource-operation__name">
                        <button type="button" onClick={() => open(row)}>
                          {!group && row.groupId
                            ? `${row.groupOperation} ${row.groupRoot}`
                            : operationTitle(row)}
                        </button>
                        <span title={row.objects?.namespace}>
                          {operationLocation(row)}
                        </span>
                        {!group && row.groupId && (
                          <span>
                            {row.groupCount}{" "}
                            {text.operationUnit(row.groupCount ?? 0)}
                          </span>
                        )}
                      </div>
                    ),
                  },
                  {
                    key: "operation",
                    header: text.operation,
                    cell: (row) => (
                      <span>
                        {!group && row.groupId
                          ? row.groupOperation
                          : row.operation}
                        {row.outcome !== "retained" &&
                          ` · ${text.outcomeName(row.outcome)}`}
                      </span>
                    ),
                  },
                  ...(!job
                    ? [
                        {
                          key: "job",
                          header: "Job",
                          secondary: true,
                          cell: (row: RunActivityItem) => (
                            <Link
                              to="/runs/$run/attempts/$attempt"
                              search={true}
                              params={{ run, attempt: row.jobRunId }}
                            >
                              {jobLabel(row.jobRunId)}
                            </Link>
                          ),
                        },
                      ]
                    : []),
                  {
                    key: "at",
                    header: text.time,
                    secondary: true,
                    cell: (row) => (
                      <time dateTime={row.at}>{formatDateTime(row.at)}</time>
                    ),
                  },
                ]}
                empty={text.noOperations}
                mobileMetadata={(row) => formatDateTime(row.at)}
              />
              <Pagination
                label={text.activityPages}
                position={position}
                next={answer.value.next}
                rowCount={answer.value.items.length}
              />
            </>
          )}
        </>
      )}
      {selected && (
        <OperationDetails
          key={`${current}:${selected.id}`}
          run={run}
          item={selected}
          jobLabel={jobLabel(selected.jobRunId)}
          close={() => setSelected(undefined)}
        />
      )}
    </section>
  );
}

export function OperationDetails({
  run,
  item,
  jobLabel,
  close,
}: {
  run: string;
  item: RunActivityItem;
  jobLabel: string;
  close: () => void;
}) {
  const text = useMessages(messages);
  const frame = useRef<HTMLDialogElement>(null);
  const [diff, setDiff] = useState(false);
  const [chosen, setChosen] = useState(item);
  const can = useAllowed();
  const canRead =
    can(
      item.objects ? "read-run-activity-content" : "read-run-activity-entry",
    ) === true;
  const canReadMetadata = can("read-run-activity-metadata") === true;
  const canView = item.objects ? canRead || canReadMetadata : canRead;
  const canCompare = canRead && (!item.objects || canReadMetadata);
  const { before, version } = recordedVersions(chosen);
  const showDiffAction = canCompare && before !== undefined;
  return (
    <Drawer
      frame={frame}
      title={operationTitle(item)}
      busy={false}
      onClose={close}
    >
      <div className="resource-operation__detail">
        <Properties
          items={[
            { label: text.location, value: operationLocation(item) },
            { label: text.operation, value: item.operation },
            ...(item.outcome === "retained"
              ? []
              : [
                  {
                    label: text.outcome,
                    value: text.outcomeDetail(item.outcome),
                  },
                ]),
            ...(item.entry?.query
              ? [{ label: text.query, value: item.entry.query }]
              : []),
            {
              label: "Job",
              value: (
                <Link
                  to="/runs/$run/attempts/$attempt"
                  search={true}
                  params={{ run, attempt: item.jobRunId }}
                >
                  {jobLabel}
                </Link>
              ),
            },
            { label: text.time, value: formatDateTime(item.at) },
            ...(item.entry?.version
              ? [
                  {
                    label: text.recordedRevision,
                    value: item.entry.version.revision,
                  },
                ]
              : []),
          ]}
        />
        {item.operation !== "list" && (item.objects || version) && canView && (
          <ActivityVersions
            run={run}
            item={item}
            canCompare={canCompare}
            onView={(version) => {
              setChosen(withVersions(item, undefined, version));
              setDiff(false);
            }}
            onCompare={(before) => {
              setChosen(withVersions(chosen, before, version));
              setDiff(true);
            }}
          />
        )}
        {showDiffAction && (
          <Button variant="outline" onClick={() => setDiff((was) => !was)}>
            {diff ? text.hideDiff : text.viewDiff}
          </Button>
        )}
        {!canView && item.operation !== "list" ? (
          <Note>{text.noReadResource}</Note>
        ) : diff && showDiffAction ? (
          item.objects ? (
            <ObjectDiff run={run} item={chosen} />
          ) : (
            <EntryDiff run={run} item={chosen} />
          )
        ) : item.objects ? (
          item.operation === "list" ? (
            <Note>{text.listedPrefix}</Note>
          ) : (
            <ObjectContent
              run={run}
              item={chosen}
              canRead={canRead}
              canReadMetadata={canReadMetadata}
            />
          )
        ) : (
          <EntryActivityContent run={run} item={chosen} />
        )}
      </div>
    </Drawer>
  );
}
function ActivityVersions({
  run,
  item,
  onView,
  onCompare,
  canCompare,
}: {
  run: string;
  item: RunActivityItem;
  onView: (version: ActivityVersion) => void;
  onCompare: (version: ActivityVersion) => void;
  canCompare: boolean;
}) {
  const text = useMessages(messages);
  const [open, setOpen] = useState(false);
  // Every version of an object, or every version the run's jobs met under the
  // key of an entry: the global one, and the element's.
  const filters = item.objects
    ? { objectId: item.objects.id }
    : { key: item.key };
  const selection = JSON.stringify([run, item.resource, filters]);
  const position = usePageCursor(selection);
  const answer = useApiQuery(
    ["activity-versions", selection, position.cursor, position.limit],
    () =>
      resourceActivity(
        run,
        item.resource,
        filters,
        position.cursor,
        position.limit,
      ),
    () => false,
    !open,
  );
  const versions = new Map<
    string,
    { version: ActivityVersion; at: string; element?: string }
  >();
  if (answer?.ok)
    for (const operation of answer.value.items) {
      const { before, version } = recordedVersions(operation);
      for (const found of [before, version]) {
        if (!found) continue;
        versions.set(`${found.item}:${found.revision}`, {
          version: found,
          at: operation.at,
          // A call on an element replaces its own version, or the global one.
          element:
            found.item === version?.item
              ? operation.entry?.element
              : undefined,
        });
      }
    }
  return (
    <section aria-label={text.recordedVersions}>
      <Button variant="quiet" onClick={() => setOpen((value) => !value)}>
        {open ? text.hideVersions : text.versionHistory}
      </Button>
      {open &&
        (!answer ? (
          <Note>{text.loadingVersions}</Note>
        ) : !answer.ok ? (
          <Note error>{errorMessage(answer.error)}</Note>
        ) : (
          <>
            <ul className="resource-version-list">
              {[...versions].map(([key, { version, at, element }]) => (
                <li key={key}>
                  <strong>
                    {text.revisionNumber(version.revision)}
                    {item.entry && ` · ${element ?? text.global}`}
                  </strong>
                  <time dateTime={at}>{formatDateTime(at)}</time>
                  <Button variant="quiet" onClick={() => onView(version)}>
                    {text.view}
                  </Button>
                  <Button
                    variant="quiet"
                    disabled={!canCompare}
                    title={text.compareTitle}
                    onClick={() => onCompare(version)}
                  >
                    {text.compare}
                  </Button>
                </li>
              ))}
            </ul>
            <Pagination
              label={text.historyPages}
              position={position}
              next={answer.value.next}
              rowCount={answer.value.items.length}
            />
          </>
        ))}
    </section>
  );
}

function useRecordedEntry(run: string, version: ActivityVersion | undefined) {
  return useApiQuery(
    ["activity-entry", run, version],
    () => readRecordedEntry(run, version!),
    () => false,
    version === undefined,
  );
}

function EntryActivityContent({
  run,
  item,
}: {
  run: string;
  item: RunActivityItem;
}) {
  const text = useMessages(messages);
  const { before, version } = recordedVersions(item);
  const deleted = item.operation === "delete" && before !== undefined;
  const shown = deleted ? before : version;
  const answer = useRecordedEntry(run, shown);
  if (!shown) return <Note>{text.noContent}</Note>;
  if (!answer) return <Note>{text.loadingRecorded}</Note>;
  if (!answer.ok)
    return (
      <Note error={answer.error.code !== "NOT_FOUND"}>
        {answer.error.code === "NOT_FOUND"
          ? text.notRetained
          : errorMessage(answer.error)}
      </Note>
    );
  return (
    <>
      {deleted && <Note>{text.beforeDeletion}</Note>}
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

export function EntryDiff({
  run,
  item,
}: {
  run: string;
  item: RunActivityItem;
}) {
  const text = useMessages(messages);
  const [metadataOpen, setMetadataOpen] = useState(false);
  const versions = recordedVersions(item);
  const before = useRecordedEntry(run, versions.before);
  const after = useRecordedEntry(run, versions.version);
  if ((versions.version && !after) || (versions.before && !before))
    return <Note>{text.loadingCompare}</Note>;
  if (after && !after.ok)
    return (
      <Note error>
        {after.error.code === "NOT_FOUND"
          ? text.laterMissing
          : errorMessage(after.error)}
      </Note>
    );
  if (before && !before.ok)
    return (
      <Note error>
        {before.error.code === "NOT_FOUND"
          ? text.earlierMissing
          : errorMessage(before.error)}
      </Note>
    );
  const metadataBefore = describedMetadata(before?.value);
  const metadataAfter = describedMetadata(after?.value);
  return (
    <>
      <AsyncTextDiff
        before={before?.value.content ?? ""}
        after={after?.value.content ?? ""}
      />
      {metadataBefore !== metadataAfter && (
        <Disclosure
          title={text.metadataChanges}
          open={metadataOpen}
          onOpenChange={setMetadataOpen}
        >
          {metadataOpen && (
            <AsyncTextDiff before={metadataBefore} after={metadataAfter} />
          )}
        </Disclosure>
      )}
    </>
  );
}

// What a writer says of an entry, besides its content.
function describedMetadata(entry: TextEntryContent | undefined): string {
  if (!entry) return "";
  const { summary, mediaType, language, source, refs } = entry;
  return JSON.stringify(
    { summary, mediaType, language, source, refs },
    null,
    2,
  );
}

function ObjectContent({
  run,
  item,
  canRead,
  canReadMetadata,
}: {
  run: string;
  item: RunActivityItem;
  canRead: boolean;
  canReadMetadata: boolean;
}) {
  const text = useMessages(messages);
  const object = item.objects!;
  const revision = object.revision || object.beforeRevision;
  const path = activityObjectPath(run, object.id, revision ?? 0);
  const answer = useApiQuery(
    ["activity-object", run, object.id, revision],
    () => get<StoredObject>(`${path}/metadata`),
    () => false,
    !canReadMetadata || !revision,
  );
  if (!revision) return <Note>{text.noContent}</Note>;
  if (!canReadMetadata)
    return (
      <a className="ds-button ds-button--outline" href={apiUrl(path)} download>
        {text.downloadRecorded}
      </a>
    );
  if (!answer) return <Note>{text.loadingRecorded}</Note>;
  if (!answer.ok)
    return (
      <Note error={answer.error.code !== "NOT_FOUND"}>
        {answer.error.code === "NOT_FOUND"
          ? text.notRetained
          : errorMessage(answer.error)}
      </Note>
    );
  return (
    <>
      <h3>{text.recordedContent}</h3>
      {item.operation === "delete" && !object.revision && (
        <Note>{text.beforeDeletion}</Note>
      )}
      <Properties
        items={[
          { label: text.kind, value: answer.value.kind },
          { label: text.size, value: formatBytes(answer.value.size) },
          { label: text.mode, value: answer.value.mode.toString(8) },
          ...Object.entries(answer.value.metadata ?? {}).map(
            ([label, value]) => ({ label, value }),
          ),
          {
            label: text.updated,
            value: formatDateTime(answer.value.updatedAt),
          },
        ]}
      />
      {answer.value.kind === "symlink" ? (
        <p>
          {text.linkTarget} <code>{answer.value.target}</code>
        </p>
      ) : !canRead ? (
        <Note>{text.noReadContent}</Note>
      ) : (
        <FileContent path={path} object={answer.value} />
      )}
    </>
  );
}
function FileContent({ path, object }: { path: string; object: StoredObject }) {
  const labels = useMessages(messages);
  const answer = useApiQuery(
    ["activity-content", path, object.etag],
    () =>
      get<Uint8Array>(path, {
        query: { offset: 0, length: previewLimit },
        etag: JSON.stringify(object.etag),
        responseFormat: "bytes",
      }),
    () => false,
  );
  const text = answer?.ok ? decodeText(answer.value, object.size) : undefined;
  return (
    <>
      <a
        className="ds-button ds-button--outline"
        href={apiUrl(path)}
        download={object.key.split("/").at(-1) || "file"}
      >
        {labels.download}
      </a>
      {!answer ? (
        <Note>{labels.loadingPreview}</Note>
      ) : !answer.ok ? (
        <Note error>{errorMessage(answer.error)}</Note>
      ) : text === undefined ? (
        <Note>{labels.noTextPreview}</Note>
      ) : (
        <>
          <pre className="resource-operation__content">{text}</pre>
          {object.size > previewLimit && (
            <Note>{labels.previewLimit}</Note>
          )}
        </>
      )}
    </>
  );
}

type ObjectSide =
  | { status: "loading" }
  | { status: "error"; message: string }
  | { status: "missing" }
  | { status: "ready"; size: number; text?: string; metadata?: StoredObject };

function useObjectSide(
  path: string,
  tag: string,
  disabled: boolean,
): ObjectSide {
  const object = useApiQuery(
    ["activity-object", path, tag],
    () => get<StoredObject>(`${path}/metadata`),
    () => false,
    disabled,
  );
  const resolved = !disabled && object?.ok ? object.value : undefined;
  const isSymlink = resolved?.kind === "symlink";
  const withinPreview = resolved !== undefined && resolved.size <= previewLimit;
  const content = useApiQuery(
    ["activity-content", path, tag, resolved?.etag ?? ""],
    () =>
      get<Uint8Array>(path, {
        query: { offset: 0, length: previewLimit },
        etag: JSON.stringify(resolved?.etag ?? ""),
        responseFormat: "bytes",
      }),
    () => false,
    disabled || !resolved || isSymlink || !withinPreview,
  );
  if (disabled) return { status: "ready", size: 0, text: "" };
  if (!object) return { status: "loading" };
  if (!object.ok) {
    return object.error.code === "NOT_FOUND"
      ? { status: "missing" }
      : { status: "error", message: errorMessage(object.error) };
  }
  if (isSymlink)
    return {
      status: "ready",
      size: object.value.size,
      text: object.value.target,
      metadata: object.value,
    };
  if (!withinPreview)
    return { status: "ready", size: object.value.size, metadata: object.value };
  if (!content) return { status: "loading" };
  if (!content.ok)
    return { status: "error", message: errorMessage(content.error) };
  return {
    status: "ready",
    size: object.value.size,
    text: decodeText(content.value, object.value.size),
    metadata: object.value,
  };
}

export function ObjectDiff({
  run,
  item,
}: {
  run: string;
  item: RunActivityItem;
}) {
  const text = useMessages(messages);
  const left = useObjectSide(
    activityObjectPath(
      run,
      item.objects!.id,
      item.objects!.beforeRevision ?? 0,
    ),
    "left",
    !item.objects!.beforeRevision,
  );
  const right = useObjectSide(
    activityObjectPath(run, item.objects!.id, item.objects!.revision),
    "right",
    !item.objects!.revision,
  );
  if (left.status === "loading" || right.status === "loading")
    return <Note>{text.loadingCompare}</Note>;
  if (left.status === "error") return <Note error>{left.message}</Note>;
  if (right.status === "error") return <Note error>{right.message}</Note>;
  if (left.status === "missing")
    return <Note>{text.earlierMissing}</Note>;
  if (right.status === "missing")
    return <Note>{text.laterMissing}</Note>;
  return <ObjectDiffResult left={left} right={right} />;
}
function ObjectDiffResult({
  left,
  right,
}: {
  left: Extract<ObjectSide, { status: "ready" }>;
  right: Extract<ObjectSide, { status: "ready" }>;
}) {
  const text = useMessages(messages);
  const [metadataOpen, setMetadataOpen] = useState(false);
  const beforeMetadata = JSON.stringify(left.metadata ?? {}, null, 2);
  const afterMetadata = JSON.stringify(right.metadata ?? {}, null, 2);
  const metadata =
    beforeMetadata !== afterMetadata ? (
      <Disclosure
        title={text.metadataChanges}
        open={metadataOpen}
        onOpenChange={setMetadataOpen}
      >
        {metadataOpen && (
          <AsyncTextDiff before={beforeMetadata} after={afterMetadata} />
        )}
      </Disclosure>
    ) : null;
  if (left.text === undefined || right.text === undefined) {
    const oversized = left.size > previewLimit || right.size > previewLimit;
    return (
      <>
        <Note>
          {`${text.contentChanged(
            formatBytes(left.size),
            formatBytes(right.size),
          )} ${oversized ? text.tooLarge : text.notText}`}
        </Note>
        {metadata}
      </>
    );
  }
  return (
    <>
      <AsyncTextDiff before={left.text} after={right.text} />
      {metadata}
    </>
  );
}

function operationTitle(item: RunActivityItem): string {
  const text = messages[currentLanguage()];
  if (item.key) return item.key;
  return item.entry?.query ? `“${item.entry.query}”` : text.allKeys;
}

function operationLocation(item: RunActivityItem): string {
  return item.objects
    ? resourceLocation(item.objects.namespace)
    : (item.entry?.element ?? messages[currentLanguage()].global);
}

// Stored namespaces retain "storage" even though the API uses "objects".
function resourceLocation(value: string): string {
  const text = messages[currentLanguage()];
  const parts = value.split("/");
  if (parts[0] === "run") {
    const scope = parts[2] ?? "storage";
    return scope === "storage"
      ? "Run"
      : scope === "input"
        ? `${text.input}${parts[3] ? ` · ${parts[3]}` : ""}`
        : scope === "assets"
          ? text.runStartAssets
          : value;
  }
  if (parts[0] === "project") return text.project;
  if (parts[0] === "output") return text.output;
  if (parts[0] === "assets") return "Assets";
  if (parts[0] === "element") {
    try {
      return `${text.element} · ${parts.slice(1).map(decodeURIComponent).join("/")}`;
    } catch {
      return value;
    }
  }
  return value;
}

const messages = defineMessages({
  en: {
    objects: "Objects",
    knowledge: "Knowledge",
    memories: "Memories",
    jobLabel: (step: string, job: string, visit: number, attempt: number) =>
      `${step} / ${job} · visit ${visit} · attempt ${attempt}`,
    resourceActivity: "Resource activity",
    loadingPermissions: "Loading permissions…",
    noInspectPermission: "You do not have permission to inspect resources.",
    resourceTypes: "Resource types",
    backToActivity: "Back to activity",
    resourceFilters: "Resource filters",
    name: "Name",
    findResource: "Find a resource…",
    scope: "Scope",
    access: "Access",
    read: "Read",
    write: "Write",
    loadingActivity: "Loading resource activity…",
    activity: (kind: ResourceKind): string => `${kind} activity`,
    resource: "Resource",
    allKeys: "All keys",
    operationUnit: (count: number): string =>
      count === 1 ? "operation" : "operations",
    operation: "Operation",
    time: "Time",
    noOperations: "No matching operations recorded.",
    activityPages: "Resource activity pages",
    global: "Global",
    outcome: "Outcome",
    outcomeName: (outcome: RunActivityItem["outcome"]): string =>
      ({
        retained: "retained",
        unretained: "not retained",
        refused: "refused",
      })[outcome],
    outcomeDetail: (outcome: RunActivityItem["outcome"]): string =>
      outcome === "refused"
        ? "Refused: the job's access does not allow this call."
        : "Not retained: the job's access does not allow this write. It is kept here only.",
    query: "Search",
    location: "Location",
    recordedRevision: "Recorded revision",
    hideDiff: "Hide diff",
    viewDiff: "View diff",
    noReadResource:
      "You do not have permission to read this recorded resource.",
    listedPrefix:
      "Listed this prefix. No file content was read by this operation.",
    recordedVersions: "Recorded versions",
    hideVersions: "Hide versions",
    versionHistory: "Version history in this run",
    loadingVersions: "Loading versions…",
    revisionNumber: (revision: number) => `Revision ${revision}`,
    view: "View",
    compareTitle: "Compare with displayed version",
    compare: "Compare",
    historyPages: "History pages",
    loadingRecorded: "Loading recorded content…",
    summary: "Summary",
    revision: "Revision",
    loadingCompare: "Loading versions to compare…",
    earlierMissing: "The earlier version is no longer available.",
    laterMissing: "The later version is no longer available.",
    metadataChanges: "Metadata changes",
    noContent: "No content recorded for this operation.",
    downloadRecorded: "Download recorded file",
    notRetained: "This operation's content is no longer retained.",
    recordedContent: "Recorded content",
    beforeDeletion: "Content as it stood immediately before this deletion.",
    kind: "Kind",
    size: "Size",
    mode: "Mode",
    updated: "Updated",
    linkTarget: "Link target:",
    noReadContent: "You do not have permission to read this recorded content.",
    download: "Download",
    loadingPreview: "Loading preview…",
    noTextPreview: "No text preview for this file.",
    previewLimit:
      "Preview shows the first 64 KiB. Download to read the whole file.",
    contentChanged: (before: string, after: string) =>
      `Content changed: ${before} → ${after}.`,
    tooLarge: "Too large to compare as text.",
    notText: "Not text content; no line difference to show.",
    input: "Input",
    runStartAssets: "Assets at run start",
    project: "Project",
    output: "Output",
    element: "Element",
  },
  fr: {
    objects: "Objets",
    knowledge: "Connaissances",
    memories: "Mémoires",
    jobLabel: (step, job, visit, attempt) =>
      `${step} / ${job} · passage ${visit} · tentative ${attempt}`,
    resourceActivity: "Activité des ressources",
    loadingPermissions: "Chargement des permissions…",
    noInspectPermission:
      "Vous n'avez pas la permission d'inspecter les ressources.",
    resourceTypes: "Types de ressources",
    backToActivity: "Retour à l'activité",
    resourceFilters: "Filtres des ressources",
    name: "Nom",
    findResource: "Rechercher une ressource…",
    scope: "Portée",
    access: "Accès",
    read: "Lecture",
    write: "Écriture",
    loadingActivity: "Chargement de l'activité des ressources…",
    activity: (kind) =>
      ({
        objects: "Activité des objets",
        knowledge: "Activité des connaissances",
        memory: "Activité des mémoires",
      })[kind],
    resource: "Ressource",
    allKeys: "Toutes les clés",
    operationUnit: (count) => (count <= 1 ? "opération" : "opérations"),
    operation: "Opération",
    time: "Heure",
    noOperations: "Aucune opération correspondante enregistrée.",
    activityPages: "Pages de l'activité des ressources",
    global: "Globale",
    outcome: "Résultat",
    outcomeName: (outcome) =>
      ({
        retained: "retenu",
        unretained: "non retenu",
        refused: "refusé",
      })[outcome],
    outcomeDetail: (outcome) =>
      outcome === "refused"
        ? "Refusé : l'accès du job ne permet pas cet appel."
        : "Non retenu : l'accès du job ne permet pas cette écriture. Elle n'est conservée qu'ici.",
    query: "Recherche",
    location: "Emplacement",
    recordedRevision: "Révision enregistrée",
    hideDiff: "Masquer le diff",
    viewDiff: "Afficher le diff",
    noReadResource:
      "Vous n'avez pas la permission de lire cette ressource enregistrée.",
    listedPrefix:
      "Ce préfixe a été listé. Cette opération n'a lu aucun contenu de fichier.",
    recordedVersions: "Versions enregistrées",
    hideVersions: "Masquer les versions",
    versionHistory: "Historique des versions dans ce run",
    loadingVersions: "Chargement des versions…",
    revisionNumber: (revision) => `Révision ${revision}`,
    view: "Afficher",
    compareTitle: "Comparer avec la version affichée",
    compare: "Comparer",
    historyPages: "Pages de l'historique",
    loadingRecorded: "Chargement du contenu enregistré…",
    summary: "Résumé",
    revision: "Révision",
    loadingCompare: "Chargement des versions à comparer…",
    earlierMissing: "La version antérieure n'est plus disponible.",
    laterMissing: "La version ultérieure n'est plus disponible.",
    metadataChanges: "Modifications des métadonnées",
    noContent: "Aucun contenu enregistré pour cette opération.",
    downloadRecorded: "Télécharger le fichier enregistré",
    notRetained: "Le contenu de cette opération n'est plus conservé.",
    recordedContent: "Contenu enregistré",
    beforeDeletion: "Contenu tel qu'il était juste avant cette suppression.",
    kind: "Type",
    size: "Taille",
    mode: "Mode",
    updated: "Mis à jour",
    linkTarget: "Cible du lien :",
    noReadContent:
      "Vous n'avez pas la permission de lire ce contenu enregistré.",
    download: "Télécharger",
    loadingPreview: "Chargement de l'aperçu…",
    noTextPreview: "Aucun aperçu texte pour ce fichier.",
    previewLimit:
      "L'aperçu affiche les 64 premiers Kio. Téléchargez le fichier pour le lire en entier.",
    contentChanged: (before, after) =>
      `Contenu modifié : ${before} → ${after}.`,
    tooLarge: "Trop volumineux pour être comparé en texte.",
    notText: "Contenu non textuel ; aucune différence de ligne à afficher.",
    input: "Entrée",
    runStartAssets: "Assets au démarrage du run",
    project: "Projet",
    output: "Sortie",
    element: "Élément",
  },
});

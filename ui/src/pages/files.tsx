import { Properties } from "../../../design-system/src/components/Properties";
import { FileDropzone } from "../../../design-system/src/components/FileDropzone";
import { PageActions } from "../shell/actions";
import { Button } from "../../../design-system/src/components/Button";
import { IconButton } from "../../../design-system/src/components/IconButton";
import { Refresh } from "../../../design-system/src/components/icons";
import { useEffect, useRef, useState } from "react";
import type { ReactElement, ReactNode } from "react";
import { Link, useNavigate } from "@tanstack/react-router";
import { useQueryClient } from "@tanstack/react-query";
import {
  objectsPage,
  searchObjects,
  objectByIdDownload,
  objectPreview,
  objectDownload,
  objectPut,
  objectRename,
  objectDelete,
  objectMetadataUpdate,
} from "../api/objects";
import type { ObjectLocation, ObjectOrder, StoredObject } from "../api/objects";
import { DisplayMenu } from "../../../design-system/src/components/DisplayMenu";
import { Menu } from "../../../design-system/src/components/Menu";
import type { ApiError, ApiResult } from "../api/http";
import type { OperationId } from "../api/contract";
import { errorMessage } from "../api/errors";
import { useApiQuery } from "../shell/queries";
import { useAllowed } from "../shell/permissions";
import { Pagination, usePageCursor } from "../parts/pagination";
import { FilterTags } from "../parts/filter-tags";
import { ResourceLocation, locationLabel } from "../parts/resource-location";
import { Drawer } from "../parts/drawer";
import { Note } from "../parts/note";
import { formatBytes, formatDateTime } from "../format";
import {
  currentLanguage,
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";
import "./files.css";

// FileLocation is what the browser reads from the URL: which collection to
// show, and in which order to show it.
export type FileLocation = ObjectLocation & ObjectOrder & { q?: string };

// Each object scope has its own operations, and so its own permissions.
const objectVerbs = {
  list: "list",
  update: "write",
  delete: "delete",
  rename: "rename",
  "metadata.update": "update",
} as const;
function objectOperation(
  scope: NonNullable<FileLocation["scope"]>,
  action: keyof typeof objectVerbs,
): OperationId {
  const resource =
    scope === "element"
      ? "elements"
      : scope === "run"
        ? "runs"
        : scope === "workflow"
          ? "workflows"
          : scope === "assets"
            ? "assets"
            : "project";
  return action === "metadata.update"
    ? (`update-${resource}-objects-metadata` as const)
    : (`${objectVerbs[action]}-${resource}-objects` as const);
}

export function Files({ location }: { location: FileLocation }) {
  const can = useAllowed();
  const text = useMessages(messages);
  const searching = !!location.q;
  const scope = location.scope ?? "project";
  const identified =
    scope === "element"
      ? !!(location.elementType && location.elementId)
      : scope === "run"
        ? !!location.runId
        : scope === "workflow"
          ? !!location.workflowId
          : true;
  const canList = can(
    searching ? "search-objects" : objectOperation(scope, "list"),
  );
  return (
    <section className="file-browser" aria-label={text.objects}>
      <LocationForm
        key={`location:${JSON.stringify(location)}`}
        location={location}
      />
      {canList === undefined ? (
        <Note>{text.loadingPermissions}</Note>
      ) : !canList ? (
        <Note>{text.noPermission}</Note>
      ) : searching ? (
        <ObjectSearch location={location} />
      ) : !identified ? (
        <Note>
          {scope === "element"
            ? text.enterElement
            : scope === "workflow"
              ? text.enterWorkflow
              : text.enterRun}
        </Note>
      ) : (
        <Objects
          key={`objects:${JSON.stringify(location)}`}
          location={location}
          canWrite={!!can(objectOperation(scope, "update"))}
          canDelete={!!can(objectOperation(scope, "delete"))}
          // Labelling is its own grant: a reader who may not replace an
          // object may still be allowed to describe it, and the reverse.
          canLabel={!!can(objectOperation(scope, "metadata.update"))}
          // A rename removes the old key, so the server asks for the scope's
          // delete grant alongside its rename grant.
          canRename={
            !!can(objectOperation(scope, "rename")) &&
            !!can(objectOperation(scope, "delete"))
          }
        />
      )}
    </section>
  );
}

function LocationForm({ location }: { location: FileLocation }) {
  const navigate = useNavigate();
  const text = useMessages(messages);
  return (
    <>
      <ResourceLocation
        resource="objects"
        value={location}
        allowAll={!!location.q}
        // The ordering is a reading preference, not part of the address, so
        // it follows the reader to the collection they move to.
        onChange={(next) =>
          void navigate({
            to: "/files",
            search: {
              ...next,
              q: location.q,
              sort: location.sort,
              order: location.order,
            },
          })
        }
      />
      <FilterTags
        fields={[
          {
            key: "q",
            label: text.search,
            default: true,
            placeholder: text.searchObjects,
          },
          {
            key: "prefix",
            label: text.prefix,
            placeholder: text.findPath,
          },
          {
            key: "description",
            label: text.description,
            placeholder: text.descriptionStarts,
          },
        ]}
        tags={[
          ...(location.q ? [{ field: "q", value: location.q }] : []),
          ...(location.prefix
            ? [{ field: "prefix", value: location.prefix }]
            : []),
          ...(location.description
            ? [{ field: "description", value: location.description }]
            : []),
        ]}
        onChange={(tags) =>
          void navigate({
            to: "/files",
            search: {
              ...location,
              q: tags.find((tag) => tag.field === "q")?.value,
              prefix: tags.find((tag) => tag.field === "prefix")?.value,
              description: tags.find((tag) => tag.field === "description")
                ?.value,
            },
          })
        }
        trailing={
          !location.q && (
            <DisplayMenu
              sort={{
                field: location.sort ?? "key",
                direction: location.order ?? "asc",
              }}
              sortOptions={[
                { field: "key", label: text.name },
                { field: "size", label: text.size },
              ]}
              onSortChange={(sort) =>
                void navigate({
                  to: "/files",
                  search: {
                    ...location,
                    sort: sort.field === "size" ? "size" : undefined,
                    order: sort.direction === "desc" ? "desc" : undefined,
                  },
                })
              }
            />
          )
        }
      />
    </>
  );
}

function ObjectSearch({ location }: { location: FileLocation }) {
  const can = useAllowed();
  const text = useMessages(messages);
  const position = usePageCursor(`object-search:${JSON.stringify(location)}`);
  const answer = useApiQuery(
    ["object-search", location, position.cursor, position.limit],
    () =>
      searchObjects({
        scope: location.scope,
        elementType: location.elementType,
        elementId: location.elementId,
        runId: location.runId,
        workflowId: location.workflowId,
        q: location.q,
        prefix: location.prefix,
        cursor: position.cursor,
        limit: position.limit,
      }),
    () => false,
    !!location.description,
  );
  if (location.description) return <Note>{text.clearDescription}</Note>;
  if (!answer) return <Note>{text.searching}</Note>;
  if (!answer.ok) return <Note error>{errorMessage(answer.error)}</Note>;
  return (
    <section aria-label={text.searchResults}>
      <div className="file-table-wrap">
        <table className="file-table">
          <thead>
            <tr>
              <th>{text.name}</th>
              <th>{text.scope}</th>
              <th>{text.revision}</th>
              <th>{text.size}</th>
              <th>{text.actions}</th>
            </tr>
          </thead>
          <tbody>
            {answer.value.items.map((object) => (
              <tr key={object.id}>
                <td>
                  {object.key}
                  <div className="sub">{object.id}</div>
                </td>
                <td>{object.namespace}</td>
                <td>{object.revision}</td>
                <td>{formatBytes(object.size)}</td>
                <td>
                  {can("read-object") && (
                    <a href={objectByIdDownload(object.id)} download>
                      {text.download}
                    </a>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {!answer.value.items.length && <Note>{text.noSearchMatch}</Note>}
      <Pagination
        position={position}
        next={answer.value.next}
        rowCount={answer.value.items.length}
        label={text.searchPages}
      />
    </section>
  );
}

type Panel =
  | { type: "preview" | "delete" | "rename" | "label"; object: StoredObject }
  | { type: "upload"; object?: StoredObject };

// A link to a folder of the collection shown; no prefix is its root.
export type FolderLink = (props: {
  prefix?: string;
  children: ReactNode;
}) => ReactElement;

export function Objects({
  location,
  canWrite,
  canDelete,
  canRename,
  canLabel,
  Folder = ({ prefix, children }) => (
    <Link to="/files" search={{ ...location, prefix }}>
      {children}
    </Link>
  ),
  ownRefresh = true,
  ownUpload = true,
  folderArchive,
}: {
  location: FileLocation;
  canWrite: boolean;
  canDelete: boolean;
  canRename: boolean;
  canLabel: boolean;
  Folder?: FolderLink;
  // False where the page already offers to reload the listing.
  ownRefresh?: boolean;
  // False where the page offers its own uploads.
  ownUpload?: boolean;
  // The address of an archive of the files under a folder, when there is one.
  folderArchive?: (prefix: string) => string;
}) {
  const [panel, setPanel] = useState<Panel>();
  const text = useMessages(messages);
  const position = usePageCursor(JSON.stringify(location));
  const queryClient = useQueryClient();
  const ordering = { sort: location.sort, order: location.order };
  const answer = useApiQuery(
    ["objects", location, position.cursor, position.limit],
    () => objectsPage(location, ordering, position.cursor, position.limit),
    () => false,
  );
  const refresh = () =>
    void queryClient.invalidateQueries({ queryKey: ["objects"] });
  const done = () => {
    setPanel(undefined);
    refresh();
  };
  const prefix = location.prefix ?? "";
  const segments = prefix.split("/");
  return (
    <>
      <PageActions>
        {ownRefresh && (
          <IconButton
            label={text.refresh}
            onClick={() => {
              setPanel(undefined);
              refresh();
            }}
          >
            <Refresh />
          </IconButton>
        )}
        {canWrite && ownUpload && (
          <Button
            variant="quiet"
            type="submit"
            onClick={() => setPanel({ type: "upload" })}
          >
            {text.uploadFile}
          </Button>
        )}
      </PageActions>
      <div className="file-toolbar">
        {prefix && (
          <nav className="file-breadcrumbs" aria-label={text.objectsPrefix}>
            <Folder>{text.root}</Folder>
            {segments.map(
              (segment, index) =>
                segment !== "" && (
                  <span key={index}>
                    {" "}
                    /{" "}
                    <Folder
                      prefix={
                        segments.slice(0, index + 1).join("/") +
                        (index < segments.length - 1 ? "/" : "")
                      }
                    >
                      {segment}
                    </Folder>
                  </span>
                ),
            )}
          </nav>
        )}
        {location.sort === "size" && <Note>{text.orderedBySize}</Note>}
      </div>
      {panel?.type === "preview" && (
        <Preview
          key={panel.object.etag}
          location={location}
          object={panel.object}
          close={() => setPanel(undefined)}
        />
      )}
      {panel?.type === "upload" && (
        <Upload
          key={panel.object?.etag ?? "new"}
          location={location}
          previous={panel.object}
          close={() => setPanel(undefined)}
          done={done}
        />
      )}
      {panel?.type === "label" && (
        <Label
          key={`label:${panel.object.key}`}
          location={location}
          object={panel.object}
          close={() => setPanel(undefined)}
          done={done}
        />
      )}
      {panel?.type === "rename" && (
        <Rename
          location={location}
          object={panel.object}
          close={() => setPanel(undefined)}
          done={done}
        />
      )}
      {panel?.type === "delete" && (
        <Delete
          location={location}
          object={panel.object}
          close={() => setPanel(undefined)}
          done={done}
        />
      )}
      {answer === undefined ? (
        <Note>{text.loadingObjects}</Note>
      ) : !answer.ok ? (
        <Note error>{errorMessage(answer.error)}</Note>
      ) : (
        <>
          {(answer.value.items.length > 0 ||
            answer.value.prefixes.length > 0) && (
            <div className="file-table-wrap">
              <table className="file-table">
                <thead>
                  <tr>
                    <th>{text.name}</th>
                    <th>{text.description}</th>
                    <th>{text.type}</th>
                    <th>{text.size}</th>
                    <th>{text.updated}</th>
                    <th>
                      <span className="sr-only">{text.actions}</span>
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {answer.value.prefixes.map((folder) => (
                    <tr key={`prefix:${folder}`}>
                      <td>
                        <Folder prefix={folder}>{folder}</Folder>
                      </td>
                      <td>—</td>
                      <td>{text.prefix}</td>
                      <td>—</td>
                      <td>—</td>
                      <td>
                        {folderArchive && (
                          <Menu
                            label={text.actionsFor(folder)}
                            items={[
                              {
                                key: "download",
                                label: text.downloadArchive,
                                onSelect: () =>
                                  download(folderArchive(folder), ""),
                              },
                            ]}
                          />
                        )}
                      </td>
                    </tr>
                  ))}
                  {answer.value.items.map((object) => (
                    <tr key={`object:${object.key}`}>
                      <td>
                        <button
                          className="file-name"
                          onClick={() => setPanel({ type: "preview", object })}
                        >
                          {object.key}
                        </button>
                      </td>
                      <td className="file-description">
                        {object.metadata?.description || "—"}
                      </td>
                      <td>
                        {object.kind === "symlink" ? text.link : text.file}
                      </td>
                      <td>{formatBytes(object.size)}</td>
                      <td>{formatDateTime(object.updatedAt)}</td>
                      <td>
                        <Menu
                          label={text.actionsFor(object.key)}
                          items={[
                            {
                              key: "download",
                              label: text.download,
                              onSelect: () =>
                                download(
                                  objectDownload(location, object.key),
                                  object.key.split("/").at(-1) || "object",
                                ),
                            },
                            ...(canWrite
                              ? [
                                  {
                                    key: "replace",
                                    label: text.replace,
                                    onSelect: () =>
                                      setPanel({ type: "upload", object }),
                                  },
                                ]
                              : []),
                            ...(canLabel
                              ? [
                                  {
                                    key: "describe",
                                    label: text.describe,
                                    onSelect: () =>
                                      setPanel({ type: "label", object }),
                                  },
                                ]
                              : []),
                            ...(canRename
                              ? [
                                  {
                                    key: "rename",
                                    label: text.rename,
                                    onSelect: () =>
                                      setPanel({ type: "rename", object }),
                                  },
                                ]
                              : []),
                            ...(canDelete
                              ? [
                                  {
                                    key: "delete",
                                    label: text.delete,
                                    danger: true,
                                    onSelect: () =>
                                      setPanel({ type: "delete", object }),
                                  },
                                ]
                              : []),
                          ]}
                        />
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          {!answer.value.items.length && !answer.value.prefixes.length && (
            <div className="file-empty">
              <p>
                {text.noFiles(
                  locationLabel({
                    ...location,
                    scope: location.scope ?? "project",
                  }),
                  prefix,
                )}
              </p>
              {prefix && <Folder>{text.clearPrefix}</Folder>}
            </div>
          )}
          {(answer.value.items.length > 0 ||
            answer.value.prefixes.length > 0 ||
            position.cursor) && (
            <Pagination position={position} next={answer.value.next} />
          )}
        </>
      )}
    </>
  );
}

// Download the file at `href`, under `name` when given.
function download(href: string, name: string): void {
  const link = document.createElement("a");
  link.href = href;
  link.download = name;
  link.click();
}

function conflict(error: ApiError, creating = false) {
  if (error.code !== "CONFLICT" && error.code !== "REVISION_CONFLICT")
    return errorMessage(error);
  const text = messages[currentLanguage()];
  return creating ? text.keyExists : text.objectChanged;
}

function Preview({
  location,
  object,
  close,
}: {
  location: FileLocation;
  object: StoredObject;
  close: () => void;
}) {
  const frame = useRef<HTMLDialogElement>(null);
  const text = useMessages(messages);
  const [answer, set] = useState<ApiResult<Uint8Array>>();
  useEffect(() => {
    if (object.kind === "symlink") return;
    const controller = new AbortController();
    void objectPreview(location, object, controller.signal).then((result) => {
      if (!controller.signal.aborted) set(result);
    });
    return () => controller.abort();
  }, [location, object]);
  let content: string | undefined;
  if (answer?.ok) {
    try {
      const decoded = new TextDecoder("utf-8", { fatal: true }).decode(
        answer.value,
        { stream: object.size > 65536 },
      );
      if (!/[\x00-\x08\x0e-\x1f]/.test(decoded)) content = decoded;
    } catch {
      /* Binary content remains downloadable. */
    }
  }
  return (
    <Drawer
      frame={frame}
      title={text.previewKey(object.key)}
      busy={false}
      onClose={close}
    >
      <section
        className="drawer__b file-preview"
        aria-label={text.previewKey(object.key)}
      >
        <Properties
          items={[
            {
              label: text.location,
              value: locationLabel({
                ...location,
                scope: location.scope ?? "project",
              }),
            },
            { label: text.size, value: formatBytes(object.size) },
            {
              label: text.type,
              value: object.kind === "symlink" ? text.link : text.file,
            },
            { label: text.updated, value: formatDateTime(object.updatedAt) },
            ...Object.entries(object.metadata ?? {}).map(([name, value]) => ({
              label: name,
              value,
            })),
          ]}
        />
        <a
          className="ds-button ds-button--outline"
          href={objectDownload(location, object.key)}
          download={object.key.split("/").at(-1) || "object"}
        >
          {text.download}
        </a>
        {object.kind === "symlink" ? (
          <p>
            {text.linkTarget} <code>{object.target}</code>
          </p>
        ) : !answer ? (
          <Note>{text.loadingPreview}</Note>
        ) : !answer.ok ? (
          <Note error>{conflict(answer.error)}</Note>
        ) : content === undefined ? (
          <p>{text.noTextPreview}</p>
        ) : (
          <>
            <pre>{content}</pre>
            {object.size > 65536 && <p>{text.truncated}</p>}
          </>
        )}
      </section>
    </Drawer>
  );
}

function Upload({
  location,
  previous,
  close,
  done,
}: {
  location: FileLocation;
  previous?: StoredObject;
  close: () => void;
  done: () => void;
}) {
  const frame = useRef<HTMLDialogElement>(null);
  const [key, setKey] = useState(previous?.key ?? location.prefix ?? "");
  const [file, setFile] = useState<File>();
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const text = useMessages(messages);
  return (
    <Drawer
      frame={frame}
      title={previous ? text.replaceKey(previous.key) : text.uploadFile}
      busy={busy}
      dirty={
        file !== undefined || key !== (previous?.key ?? location.prefix ?? "")
      }
      onClose={close}
    >
      <form
        className="drawer__b"
        aria-label={previous ? text.replaceKey(previous.key) : text.uploadFile}
        onSubmit={async (event) => {
          event.preventDefault();
          if (busy) return;
          if (!file) {
            setError(text.chooseFile);
            return;
          }
          if (!key) {
            setError(text.enterKey);
            return;
          }
          setBusy(true);
          setError("");
          const answer = await objectPut(location, key, file, previous);
          setBusy(false);
          if (answer.ok) done();
          else setError(conflict(answer.error, !previous));
        }}
      >
        <label>
          {text.objectKey}
          <input
            required
            value={key}
            disabled={!!previous || busy}
            onChange={(event) => setKey(event.target.value)}
          />
        </label>
        <FileDropzone
          file={file}
          disabled={busy}
          onSelect={(selected) => {
            setFile(selected);
            if (!previous) setKey((location.prefix ?? "") + selected.name);
          }}
        />
        {previous && <p>{text.replaceWarning}</p>}
        {previous?.kind === "symlink" && <p>{text.linkReplaced}</p>}
        {error && <Note error>{error}</Note>}
        <div className="file-actions">
          <Button
            variant="outline"
            type="submit"
            disabled={!file || !key || busy}
          >
            {busy ? text.uploading : previous ? text.replace : text.upload}
          </Button>
          <Button
            variant="outline"
            type="button"
            disabled={busy}
            onClick={() =>
              frame.current?.dispatchEvent(
                new Event("cancel", { cancelable: true }),
              )
            }
          >
            {text.cancel}
          </Button>
        </div>
      </form>
    </Drawer>
  );
}
// Update the description without replacing other labels.
function Label({
  location,
  object,
  close,
  done,
}: {
  location: FileLocation;
  object: StoredObject;
  close: () => void;
  done: () => void;
}) {
  const frame = useRef<HTMLDialogElement>(null);
  const current = object.metadata?.description ?? "";
  const [description, setDescription] = useState(current);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const text = useMessages(messages);
  return (
    <Drawer
      frame={frame}
      title={text.describeKey(object.key)}
      busy={busy}
      dirty={description !== current}
      onClose={close}
    >
      <form
        className="drawer__b"
        aria-label={text.describeKey(object.key)}
        onSubmit={async (event) => {
          event.preventDefault();
          if (busy) return;
          setBusy(true);
          setError("");
          const answer = description
            ? await objectMetadataUpdate(location, object, {
                description,
              })
            : await objectMetadataUpdate(location, object, {}, ["description"]);
          setBusy(false);
          if (answer.ok) done();
          else setError(conflict(answer.error));
        }}
      >
        <label>
          {text.description}
          <input
            autoFocus
            value={description}
            disabled={busy}
            onChange={(event) => setDescription(event.target.value)}
          />
        </label>
        <p>{text.descriptionNote}</p>
        {error && <Note error>{error}</Note>}
        <div className="file-actions">
          <Button
            variant="outline"
            type="submit"
            disabled={busy || description === current}
          >
            {busy ? text.saving : text.saveDescription}
          </Button>
          <Button
            variant="outline"
            type="button"
            disabled={busy}
            onClick={() =>
              frame.current?.dispatchEvent(
                new Event("cancel", { cancelable: true }),
              )
            }
          >
            {text.cancel}
          </Button>
        </div>
      </form>
    </Drawer>
  );
}
function Rename({
  location,
  object,
  close,
  done,
}: {
  location: FileLocation;
  object: StoredObject;
  close: () => void;
  done: () => void;
}) {
  const frame = useRef<HTMLDialogElement>(null);
  const [key, setKey] = useState(object.key);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const text = useMessages(messages);
  return (
    <Drawer
      frame={frame}
      title={text.renameKey(object.key)}
      busy={busy}
      dirty={key !== object.key}
      onClose={close}
    >
      <form
        className="drawer__b"
        aria-label={text.renameKey(object.key)}
        onSubmit={async (event) => {
          event.preventDefault();
          if (busy || key === object.key) return;
          setBusy(true);
          setError("");
          const answer = await objectRename(location, object, key);
          setBusy(false);
          if (answer.ok) done();
          else if (
            answer.error.code === "CONFLICT" ||
            answer.error.code === "REVISION_CONFLICT"
          )
            setError(text.renameConflict);
          else setError(errorMessage(answer.error));
        }}
      >
        <label>
          {text.newKey}
          <input
            required
            autoFocus
            value={key}
            disabled={busy}
            onChange={(event) => setKey(event.target.value)}
          />
        </label>
        <p>{text.renameNote}</p>
        {error && <Note error>{error}</Note>}
        <div className="file-actions">
          <Button
            variant="outline"
            type="submit"
            disabled={busy || !key || key === object.key}
          >
            {busy ? text.renaming : text.rename}
          </Button>
          <Button
            variant="outline"
            type="button"
            disabled={busy}
            onClick={() =>
              frame.current?.dispatchEvent(
                new Event("cancel", { cancelable: true }),
              )
            }
          >
            {text.cancel}
          </Button>
        </div>
      </form>
    </Drawer>
  );
}
function Delete({
  location,
  object,
  close,
  done,
}: {
  location: FileLocation;
  object: StoredObject;
  close: () => void;
  done: () => void;
}) {
  const frame = useRef<HTMLDialogElement>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const text = useMessages(messages);
  return (
    <Drawer
      frame={frame}
      title={text.deleteKey(object.key)}
      busy={busy}
      onClose={close}
    >
      <section className="drawer__b" aria-label={text.deleteKey(object.key)}>
        <h2>{text.deleteQuestion(object.key)}</h2>
        <p>{text.deleteNote}</p>
        {error && <Note error>{error}</Note>}
        <div className="file-actions">
          <Button
            variant="outline"
            type="submit"
            disabled={busy}
            onClick={async () => {
              setBusy(true);
              const answer = await objectDelete(location, object);
              setBusy(false);
              if (answer.ok) done();
              else setError(conflict(answer.error));
            }}
          >
            {busy ? text.deleting : text.deleteObject}
          </Button>
          <Button
            variant="outline"
            type="submit"
            autoFocus
            disabled={busy}
            onClick={close}
          >
            {text.cancel}
          </Button>
        </div>
      </section>
    </Drawer>
  );
}

const messages = defineMessages({
  en: {
    objects: "Objects",
    loadingPermissions: "Loading permissions…",
    noPermission: "You do not have permission to read objects.",
    enterElement: "Enter the element type and ID to browse its objects.",
    enterRun: "Enter a run ID to browse its objects.",
    enterWorkflow: "Choose a workflow to browse its objects.",
    search: "Search",
    searchObjects: "Search objects…",
    prefix: "Prefix",
    findPath: "Find a path…",
    description: "Description",
    descriptionStarts: "Description starts with…",
    name: "Name",
    size: "Size",
    clearDescription: "Clear the description filter to search objects.",
    searching: "Searching objects…",
    searchResults: "Object search results",
    scope: "Scope",
    revision: "Revision",
    actions: "Actions",
    actionsFor: (key: string) => `Actions for ${key}`,
    downloadArchive: "Download as a ZIP archive",
    download: "Download",
    noSearchMatch: "No objects match this search.",
    searchPages: "Object search pages",
    refresh: "Refresh",
    uploadFile: "Upload file",
    uploading: "Uploading…",
    objectsPrefix: "Objects prefix",
    root: "Root",
    orderedBySize: "Ordered by size, without folders.",
    loadingObjects: "Loading objects…",
    type: "Type",
    updated: "Updated",
    link: "Link",
    file: "File",
    replace: "Replace",
    replaceKey: (key: string) => `Replace ${key}`,
    describe: "Describe",
    describeKey: (key: string) => `Describe ${key}`,
    rename: "Rename",
    renameKey: (key: string) => `Rename ${key}`,
    delete: "Delete",
    deleteKey: (key: string) => `Delete ${key}`,
    noFiles: (location: string, prefix: string) =>
      prefix ? (
        <>
          No files in {location} with prefix <code>{prefix}</code>.
        </>
      ) : (
        `No files in ${location} at the root.`
      ),
    clearPrefix: "Clear prefix",
    keyExists:
      "An object with this key already exists. Open it and use Replace to change it.",
    objectChanged:
      "The object changed. Refresh the list and review the current version before trying again.",
    previewKey: (key: string) => `Preview ${key}`,
    location: "Location",
    linkTarget: "Link target:",
    loadingPreview: "Loading preview…",
    noTextPreview:
      "No text preview available. Download the file to inspect it.",
    truncated:
      "Showing the first 64 KiB. Download the file for the full content.",
    chooseFile: "Choose a file to upload.",
    enterKey: "Enter an object key.",
    objectKey: "Object key",
    replaceWarning:
      "This replaces the version currently shown in the list. A concurrent change will be refused.",
    linkReplaced: "The link will be replaced by the uploaded regular file.",
    upload: "Upload",
    cancel: "Cancel",
    descriptionNote:
      "The description survives content replacement and renaming. Clear it to remove it.",
    saving: "Saving…",
    saveDescription: "Save description",
    renameConflict:
      "That key is taken, or this object changed since the list was read. Refresh and try again.",
    newKey: "New object key",
    renameNote: "Choose an unused key. The content and version stay unchanged.",
    renaming: "Renaming…",
    deleteQuestion: (key: string) => `Delete ${key}?`,
    deleteNote:
      "Only this object is deleted. Objects under a matching prefix are kept.",
    deleting: "Deleting…",
    deleteObject: "Delete object",
  },
  fr: {
    objects: "Objets",
    loadingPermissions: "Chargement des permissions…",
    noPermission: "Vous n'avez pas la permission de lire les objets.",
    enterElement:
      "Saisissez le type et l'ID de l'élément pour parcourir ses objets.",
    enterRun: "Saisissez l'ID d'un run pour parcourir ses objets.",
    enterWorkflow: "Choisissez un workflow pour parcourir ses objets.",
    search: "Rechercher",
    searchObjects: "Rechercher des objets…",
    prefix: "Préfixe",
    findPath: "Trouver un chemin…",
    description: "Description",
    descriptionStarts: "La description commence par…",
    name: "Nom",
    size: "Taille",
    clearDescription:
      "Retirez le filtre de description pour rechercher des objets.",
    searching: "Recherche d'objets…",
    searchResults: "Résultats de recherche d'objets",
    scope: "Portée",
    revision: "Révision",
    actions: "Actions",
    actionsFor: (key) => `Actions sur ${key}`,
    downloadArchive: "Télécharger en archive ZIP",
    download: "Télécharger",
    noSearchMatch: "Aucun objet ne correspond à cette recherche.",
    searchPages: "Pages de résultats d'objets",
    refresh: "Actualiser",
    uploadFile: "Importer un fichier",
    uploading: "Import en cours…",
    objectsPrefix: "Préfixe des objets",
    root: "Racine",
    orderedBySize: "Triés par taille, sans dossiers.",
    loadingObjects: "Chargement des objets…",
    type: "Type",
    updated: "Mis à jour",
    link: "Lien",
    file: "Fichier",
    replace: "Remplacer",
    replaceKey: (key) => `Remplacer ${key}`,
    describe: "Décrire",
    describeKey: (key) => `Décrire ${key}`,
    rename: "Renommer",
    renameKey: (key) => `Renommer ${key}`,
    delete: "Supprimer",
    deleteKey: (key) => `Supprimer ${key}`,
    noFiles: (location, prefix) =>
      prefix ? (
        <>
          Aucun fichier dans {location} avec le préfixe <code>{prefix}</code>.
        </>
      ) : (
        `Aucun fichier dans ${location}, à la racine.`
      ),
    clearPrefix: "Retirer le préfixe",
    keyExists:
      "Un objet avec cette clé existe déjà. Ouvrez-le et utilisez Remplacer pour le modifier.",
    objectChanged:
      "L'objet a changé. Actualisez la liste et vérifiez la version actuelle avant de réessayer.",
    previewKey: (key) => `Aperçu de ${key}`,
    location: "Emplacement",
    linkTarget: "Cible du lien :",
    loadingPreview: "Chargement de l'aperçu…",
    noTextPreview:
      "Aucun aperçu texte disponible. Téléchargez le fichier pour l'examiner.",
    truncated:
      "Affichage des 64 premiers Kio. Téléchargez le fichier pour obtenir le contenu complet.",
    chooseFile: "Choisissez un fichier à importer.",
    enterKey: "Saisissez une clé d'objet.",
    objectKey: "Clé de l'objet",
    replaceWarning:
      "Ceci remplace la version actuellement affichée dans la liste. Une modification concurrente sera refusée.",
    linkReplaced: "Le lien sera remplacé par le fichier normal importé.",
    upload: "Importer",
    cancel: "Annuler",
    descriptionNote:
      "La description est conservée lors du remplacement du contenu et du renommage. Videz-la pour la supprimer.",
    saving: "Enregistrement…",
    saveDescription: "Enregistrer la description",
    renameConflict:
      "Cette clé est déjà prise, ou cet objet a changé depuis la lecture de la liste. Actualisez et réessayez.",
    newKey: "Nouvelle clé de l'objet",
    renameNote:
      "Choisissez une clé inutilisée. Le contenu et la version restent inchangés.",
    renaming: "Renommage…",
    deleteQuestion: (key) => `Supprimer ${key} ?`,
    deleteNote:
      "Seul cet objet est supprimé. Les objets sous un préfixe correspondant sont conservés.",
    deleting: "Suppression…",
    deleteObject: "Supprimer l'objet",
  },
});

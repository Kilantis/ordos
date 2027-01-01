import { useState, type ReactElement, type ReactNode } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { Button } from "../../../design-system/src/components/Button";
import { DisplayMenu } from "../../../design-system/src/components/DisplayMenu";
import { IconButton } from "../../../design-system/src/components/IconButton";
import { Menu } from "../../../design-system/src/components/Menu";
import type { MenuItem } from "../../../design-system/src/components/Menu";
import { Tabs } from "../../../design-system/src/components/Tabs";
import { Refresh } from "../../../design-system/src/components/icons";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import { splitElement, type ContextFilters } from "../api/entries";
import { errorMessage } from "../api/errors";
import {
  elementFiles,
  fileDownload,
  fileName,
  filePage,
  globalFiles,
  inFolders,
  type FileFilters,
  type FileSet,
  type StoredFile,
} from "../api/files";
import { formatBytes, formatDateTime } from "../format";
import { FilterTags, type FilterFieldOption } from "../parts/filter-tags";
import { Note } from "../parts/note";
import { Pagination, usePageCursor } from "../parts/pagination";
import { PageActions } from "../shell/actions";
import { useAllowed } from "../shell/permissions";
import { useApiQuery } from "../shell/queries";
import { ContextTable } from "./contexts";
import {
  elementFields,
  elementOf,
  messages as filterMessages,
  oneOf,
  readContextFilters,
  textParam,
} from "./entry-list";
import {
  DeletePanel,
  DescribePanel,
  PreviewPanel,
  RenamePanel,
  UploadPanel,
  kindLabel,
} from "./file-panels";
import "./files.css";

// File browser filters and view options stored in the URL.
export interface FilesSearch extends FileFilters, ContextFilters {
  // The elements that changed files, instead of the global files.
  view?: "elements";
  // One of those elements, as type/id.
  element?: string;
}

export const readFilesSearch = (
  search: Record<string, unknown>,
): FilesSearch => ({
  view: oneOf(search.view, ["elements"]),
  element: elementOf(search.element),
  prefix: textParam(search.prefix),
  q: textParam(search.q),
  description: textParam(search.description),
  orderBy: oneOf(search.orderBy, ["size", "updated"]),
  order: oneOf(search.order, ["asc", "desc"]),
  ...readContextFilters(search),
});

export function Files({ search }: { search: FilesSearch }): ReactElement {
  const navigate = useNavigate();
  const text = useMessages(messages);
  const { element } = search;
  const can = useAllowed();
  const ofElements = search.view === "elements" && !element;
  const show = (next: FilesSearch) =>
    void navigate({ to: "/files", search: next });
  return (
    <div className="file-browser">
      <Tabs
        label={text.views}
        active={ofElements || element ? "elements" : "global"}
        onChange={(key) => show(key === "elements" ? { view: "elements" } : {})}
        tabs={[
          { key: "global", label: text.global },
          { key: "elements", label: text.byElement },
        ]}
      >
        {element && (
          <p className="file-browser__note">
            {text.changedBy}{" "}
            {can("read-element") ? (
              <Link
                to="/elements/$type/$id"
                params={splitElement(element)}
                search={{ tab: "files" }}
              >
                {element}
              </Link>
            ) : (
              element
            )}
          </p>
        )}
        {ofElements ? (
          <ElementsWithFiles search={search} show={show} />
        ) : (
          <FileList search={search} show={show} />
        )}
      </Tabs>
    </div>
  );
}

// What an element changed in files, on the element's own page.
export function ElementFiles({ element }: { element: string }): ReactElement {
  const navigate = useNavigate();
  const text = useMessages(messages);
  return (
    <div className="file-browser">
      <p className="file-browser__note">{text.elementIntro}</p>
      <FileList
        search={{ element }}
        show={(search) => void navigate({ to: "/files", search })}
      />
    </div>
  );
}

// Filters whose fields are named after the search parameters they set.
function Filters({
  fields,
  search,
  show,
  label,
  trailing,
}: {
  fields: FilterFieldOption[];
  search: FilesSearch;
  show: (search: FilesSearch) => void;
  label: string;
  trailing?: ReactNode;
}): ReactElement {
  const { view, element, orderBy, order, ...values } = search;
  return (
    <FilterTags
      label={label}
      fields={fields}
      tags={fields.flatMap(({ key }) => {
        const value = values[key as keyof typeof values];
        return value ? [{ field: key, value }] : [];
      })}
      onChange={(tags) =>
        show({
          view,
          element,
          orderBy,
          order,
          ...Object.fromEntries(tags.map(({ field, value }) => [field, value])),
        })
      }
      trailing={trailing}
    />
  );
}

function ElementsWithFiles({
  search,
  show,
}: {
  search: FilesSearch;
  show: (search: FilesSearch) => void;
}): ReactElement {
  const text = useMessages(messages);
  const [type, ...others] = elementFields(useMessages(filterMessages));
  const { elementType, elementState, updatedAfter, updatedBefore } = search;
  return (
    <>
      <Filters
        label={text.filterElements}
        fields={[{ ...type!, default: true }, ...others]}
        search={search}
        show={show}
      />
      <section aria-label={text.byElement}>
        <ContextTable
          page="/files"
          filters={{ elementType, elementState, updatedAfter, updatedBefore }}
        />
      </section>
    </>
  );
}

function FileList({
  search,
  show,
}: {
  search: FilesSearch;
  show: (search: FilesSearch) => void;
}): ReactElement {
  const text = useMessages(messages);
  const { element, prefix, q, description, orderBy, order } = search;
  return (
    <>
      <Filters
        label={text.filter}
        fields={[
          {
            key: "q",
            label: text.contains,
            default: true,
            placeholder: text.containsHint,
          },
          { key: "prefix", label: text.prefix, placeholder: "reports/" },
          {
            key: "description",
            label: text.descriptionStarts,
            placeholder: text.descriptionHint,
          },
        ]}
        search={search}
        show={show}
        trailing={
          <DisplayMenu
            sort={{ field: orderBy ?? "key", direction: order ?? "asc" }}
            sortOptions={[
              { field: "key", label: text.key },
              { field: "size", label: text.size },
              { field: "updated", label: text.updated },
            ]}
            onSortChange={({ field, direction }) =>
              show({
                ...search,
                orderBy: oneOf(field, ["size", "updated"]),
                order: direction,
              })
            }
          />
        }
      />
      <section aria-label={text.files}>
        <FileBrowser
          key={element ?? ""}
          set={element ? elementFiles(element) : globalFiles}
          filters={{ prefix, q, description, orderBy, order }}
          empty={element ? text.nothingChanged : undefined}
          Folder={({ prefix: folder, children }) => (
            <Link to="/files" search={{ ...search, prefix: folder }}>
              {children}
            </Link>
          )}
        />
      </section>
    </>
  );
}

type Panel =
  | { type: "preview" | "describe" | "rename" | "delete"; file: StoredFile }
  | { type: "upload"; file?: StoredFile };

// A link to a folder of the set shown; no prefix is its root.
export type FolderLink = (props: {
  prefix?: string;
  children: ReactNode;
}) => ReactElement;

// The files of a set, with what the caller may do to them.
export function FileBrowser({
  set,
  filters,
  Folder,
  empty,
  title,
  readOnly = false,
  ownRefresh = true,
  ownUpload = true,
  folderArchive,
}: {
  set: FileSet;
  filters: FileFilters;
  Folder: FolderLink;
  // What to say when an unfiltered set has no file.
  empty?: string;
  // The title of the files within a page about something else, which keeps the
  // page's own actions.
  title?: string;
  readOnly?: boolean;
  // False where the page already offers to reload the list.
  ownRefresh?: boolean;
  // False where the page offers its own uploads.
  ownUpload?: boolean;
  // The address of an archive of the files under a folder, when there is one.
  folderArchive?: (prefix: string) => string;
}): ReactElement {
  const [panel, setPanel] = useState<Panel>();
  const text = useMessages(messages);
  const cache = useQueryClient();
  const can = useAllowed();
  const { list, read, write, delete: remove, rename, label } = set.operations;
  const allowed = list && can(list);
  const may = (...needed: (typeof list)[]) =>
    !readOnly &&
    needed.every((operation) => operation !== undefined && can(operation));
  const position = usePageCursor(JSON.stringify([set.path, filters]));
  const answer = useApiQuery(
    ["files", set.path, filters, position.cursor, position.limit],
    () => filePage(set, filters, position.cursor, position.limit),
    () => false,
    !allowed,
  );
  if (allowed === undefined) return <Note>{text.loadingPermissions}</Note>;
  if (!allowed) return <Note>{text.denied}</Note>;

  const close = () => setPanel(undefined);
  const done = () => {
    close();
    void cache.invalidateQueries({ queryKey: ["files"] });
    void cache.invalidateQueries({ queryKey: ["contexts"] });
    // A draft's assetsETag changes with its files.
    void cache.invalidateQueries({ queryKey: ["draft"] });
  };
  const prefix = filters.prefix ?? "";
  const actions = (file: StoredFile): MenuItem[] => {
    const open = (type: Panel["type"], name: string, danger = false) => ({
      key: type,
      label: name,
      danger,
      onSelect: () => setPanel({ type, file }),
    });
    const hidden = file.kind === "hidden";
    return [
      ...(!hidden && read && can(read)
        ? [
            {
              key: "download",
              label: text.download,
              onSelect: () =>
                download(fileDownload(set, file.key), fileName(file.key)),
            },
          ]
        : []),
      ...(!hidden && may(write) ? [open("upload", text.replace)] : []),
      ...(!hidden && may(label) ? [open("describe", text.describe)] : []),
      // A rename removes the old key.
      ...(!hidden && may(rename, remove) ? [open("rename", text.rename)] : []),
      ...(may(remove)
        ? [open("delete", file.element ? text.revert : text.delete, true)]
        : []),
    ];
  };
  const upload = ownUpload && may(write) && (
    <Button
      variant="quiet"
      type="button"
      onClick={() => setPanel({ type: "upload" })}
    >
      {text.upload}
    </Button>
  );
  return (
    <>
      {title ? (
        <header className="file-browser__head">
          <h3>{title}</h3>
          {upload}
        </header>
      ) : (
        <PageActions>
          {ownRefresh && (
            <IconButton label={text.refresh} onClick={done}>
              <Refresh />
            </IconButton>
          )}
          {upload}
        </PageActions>
      )}
      {prefix && <Breadcrumbs prefix={prefix} Folder={Folder} />}
      {!inFolders(filters) && <Note>{text.withoutFolders}</Note>}
      {panel?.type === "preview" && (
        <PreviewPanel set={set} file={panel.file} close={close} />
      )}
      {panel?.type === "upload" && (
        <UploadPanel
          set={set}
          folder={prefix}
          previous={panel.file}
          close={close}
          done={done}
        />
      )}
      {panel?.type === "describe" && (
        <DescribePanel set={set} file={panel.file} close={close} done={done} />
      )}
      {panel?.type === "rename" && (
        <RenamePanel set={set} file={panel.file} close={close} done={done} />
      )}
      {panel?.type === "delete" && (
        <DeletePanel set={set} file={panel.file} close={close} done={done} />
      )}
      {answer === undefined ? (
        <Note>{text.loading}</Note>
      ) : !answer.ok ? (
        <Note error>{errorMessage(answer.error)}</Note>
      ) : answer.value.items.length + answer.value.prefixes.length === 0 ? (
        <div className="file-empty">
          <p>
            {filters.prefix || filters.q || filters.description
              ? text.noMatch
              : (empty ?? text.none)}
          </p>
          {prefix && <Folder>{text.clearPrefix}</Folder>}
        </div>
      ) : (
        <div className="file-table-wrap">
          <table className="file-table">
            <thead>
              <tr>
                <th>{text.key}</th>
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
                <tr key={`folder:${folder}`}>
                  <td>
                    <Folder prefix={folder}>{folder}</Folder>
                  </td>
                  <td>—</td>
                  <td>{text.folder}</td>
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
                            onSelect: () => download(folderArchive(folder), ""),
                          },
                        ]}
                      />
                    )}
                  </td>
                </tr>
              ))}
              {answer.value.items.map((file) => (
                <FileRow
                  key={file.key}
                  file={file}
                  actions={actions(file)}
                  onOpen={
                    read && can(read) && file.kind !== "hidden"
                      ? () => setPanel({ type: "preview", file })
                      : undefined
                  }
                />
              ))}
            </tbody>
          </table>
        </div>
      )}
      {answer?.ok && (answer.value.nextPageToken || position.cursor) && (
        <Pagination position={position} next={answer.value.nextPageToken} />
      )}
    </>
  );
}

function FileRow({
  file,
  actions,
  onOpen,
}: {
  file: StoredFile;
  actions: MenuItem[];
  onOpen?: () => void;
}): ReactElement {
  const text = useMessages(messages);
  const hidden = file.kind === "hidden";
  return (
    <tr>
      <td>
        {onOpen ? (
          <button className="file-name" onClick={onOpen}>
            {file.key}
          </button>
        ) : (
          file.key
        )}
        {file.stale && <div className="sub">{text.stale}</div>}
      </td>
      <td className="file-description">{file.labels?.description || "—"}</td>
      <td>{kindLabel(file.kind)}</td>
      <td>{hidden ? "—" : formatBytes(file.size)}</td>
      <td>{formatDateTime(file.updatedAt)}</td>
      <td>
        {actions.length > 0 && (
          <Menu label={text.actionsFor(file.key)} items={actions} />
        )}
      </td>
    </tr>
  );
}

function Breadcrumbs({
  prefix,
  Folder,
}: {
  prefix: string;
  Folder: FolderLink;
}): ReactElement {
  const text = useMessages(messages);
  const segments = prefix.split("/");
  return (
    <nav className="file-breadcrumbs" aria-label={text.folderShown}>
      <Folder>{text.root}</Folder>
      {segments.map(
        (segment, index) =>
          segment !== "" && (
            <span key={index}>
              {" / "}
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
  );
}

// Download the file at `href`, under `name` when given.
function download(href: string, name: string): void {
  const link = document.createElement("a");
  link.href = href;
  link.download = name;
  link.click();
}

const messages = defineMessages({
  en: {
    files: "Files",
    views: "File views",
    global: "Global",
    byElement: "By element",
    changedBy: "File changes for",
    elementIntro:
      "This list shows file changes for this element. Its runs use global files for all other keys.",
    filter: "Search and filter files",
    filterElements: "Filter the elements",
    contains: "Contains",
    containsHint: "Text in a key or a label…",
    prefix: "Key starts with",
    description: "Description",
    descriptionStarts: "Description starts with",
    descriptionHint: "Beginning of the description",
    key: "Key",
    type: "Type",
    size: "Size",
    updated: "Updated",
    actions: "Actions",
    actionsFor: (key: string) => `Actions for ${key}`,
    loadingPermissions: "Loading permissions…",
    denied: "You do not have permission to list these files.",
    loading: "Loading files…",
    none: "No files yet.",
    noMatch: "Nothing matches.",
    nothingChanged: "No file changes for this element.",
    withoutFolders: "Every matching file is listed, without folders.",
    folderShown: "Folder shown",
    root: "Root",
    clearPrefix: "Back to the root",
    folder: "Folder",
    stale: "The global file has changed since this version was saved",
    refresh: "Refresh",
    upload: "Upload file",
    download: "Download",
    downloadArchive: "Download as a ZIP archive",
    replace: "Replace",
    describe: "Describe",
    rename: "Rename",
    delete: "Delete",
    revert: "Return to the global file",
  },
  fr: {
    files: "Fichiers",
    views: "Vues des fichiers",
    global: "Globaux",
    byElement: "Par élément",
    changedBy: "Ce que les runs de cet élément ont changé dans les fichiers :",
    elementIntro:
      "Ce que les runs de cet élément ont changé dans les fichiers. Les autres fichiers qu'ils lisent sont les fichiers globaux.",
    filter: "Rechercher et filtrer les fichiers",
    filterElements: "Filtrer les éléments",
    contains: "Contient",
    containsHint: "Texte d'une clé ou d'un label…",
    prefix: "Clé commençant par",
    description: "Description",
    descriptionStarts: "Description commençant par",
    descriptionHint: "Début de la description",
    key: "Clé",
    type: "Type",
    size: "Taille",
    updated: "Mis à jour",
    actions: "Actions",
    actionsFor: (key) => `Actions pour ${key}`,
    loadingPermissions: "Chargement des permissions…",
    denied: "Vous n'avez pas la permission de lister ces fichiers.",
    loading: "Chargement des fichiers…",
    none: "Aucun fichier pour l'instant.",
    noMatch: "Aucun résultat.",
    nothingChanged: "Les runs de cet élément n'ont changé aucun fichier.",
    withoutFolders:
      "Tous les fichiers correspondants sont listés, sans dossiers.",
    folderShown: "Dossier affiché",
    root: "Racine",
    clearPrefix: "Revenir à la racine",
    folder: "Dossier",
    stale: "Le fichier global a changé depuis",
    refresh: "Actualiser",
    upload: "Importer un fichier",
    download: "Télécharger",
    downloadArchive: "Télécharger en archive ZIP",
    replace: "Remplacer",
    describe: "Décrire",
    rename: "Renommer",
    delete: "Supprimer",
    revert: "Revenir au fichier global",
  },
});

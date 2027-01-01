import { useRef, useState } from "react";
import type { ReactElement, ReactNode } from "react";
import { Button } from "../../../design-system/src/components/Button";
import { Checkbox } from "../../../design-system/src/components/Checkbox";
import { FileDropzone } from "../../../design-system/src/components/FileDropzone";
import { Properties } from "../../../design-system/src/components/Properties";
import {
  currentLanguage,
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";
import {
  deleteFile,
  describeFile,
  decodeText,
  fileName,
  filePath,
  filePreview,
  globalFileVersion,
  previewBytes,
  renameFile,
  writeFile,
  type FileSet,
  type StoredFile,
} from "../api/files";
import { errorMessage } from "../api/errors";
import { apiUrl, type ApiError, type ApiResult } from "../api/http";
import { formatBytes, formatDateTime } from "../format";
import { Drawer } from "../parts/drawer";
import { Note } from "../parts/note";
import { useApiQuery } from "../shell/queries";

export function kindLabel(kind: StoredFile["kind"]): string {
  const text = messages[currentLanguage()];
  if (kind === "symlink") return text.link;
  return kind === "hidden" ? text.deletedKind : text.file;
}

export interface PanelProps {
  set: FileSet;
  file: StoredFile;
  close: () => void;
  done: () => void;
}

export function PreviewPanel({
  set,
  file,
  close,
}: Omit<PanelProps, "done">): ReactElement {
  const frame = useRef<HTMLDialogElement>(null);
  const text = useMessages(messages);
  const title = text.previewKey(file.key);
  return (
    <Drawer frame={frame} title={title} busy={false} onClose={close}>
      <section className="drawer__b file-preview" aria-label={title}>
        <Properties
          items={[
            { label: text.size, value: formatBytes(file.size) },
            { label: text.type, value: kindLabel(file.kind) },
            { label: text.updated, value: formatDateTime(file.updatedAt) },
            ...Object.entries(file.labels ?? {}).map(([name, value]) => ({
              label: name,
              value,
            })),
          ]}
        />
        <FileContent path={filePath(set, file.key)} file={file} />
      </section>
    </Drawer>
  );
}

// A file's text, or its target, with a link to download it from its path in
// the API.
export function FileContent({
  path,
  file,
}: {
  path: string;
  file: StoredFile;
}): ReactElement {
  const text = useMessages(messages);
  const link = file.kind === "symlink";
  const answer = useApiQuery(
    ["file-preview", path, file.etag],
    () => filePreview(path, file),
    () => false,
    link,
  );
  const whole = file.size <= previewBytes;
  const content = answer?.ok ? decodeText(answer.value, whole) : undefined;
  return (
    <>
      <a
        className="ds-button ds-button--outline"
        href={apiUrl(path)}
        download={fileName(file.key)}
      >
        {text.download}
      </a>
      {link ? (
        <p>
          {text.linkTarget} <code>{file.target}</code>
        </p>
      ) : !answer ? (
        <Note>{text.loadingPreview}</Note>
      ) : !answer.ok ? (
        <Note error>{failure(answer.error)}</Note>
      ) : content === undefined ? (
        <p>{text.noTextPreview}</p>
      ) : (
        <>
          <pre>{content}</pre>
          {!whole && <p>{text.truncated}</p>}
        </>
      )}
    </>
  );
}

function failure(error: ApiError, conflict?: string): string {
  if (error.code !== "CONFLICT" && error.code !== "REVISION_CONFLICT")
    return errorMessage(error);
  return conflict ?? messages[currentLanguage()].changed;
}

// A change to one file: its fields, then the button that applies it.
function ChangePanel({
  title,
  action,
  running,
  ready = true,
  dirty,
  conflict,
  change,
  close,
  done,
  children,
}: {
  title: string;
  action: string;
  running: string;
  ready?: boolean;
  dirty: boolean;
  // What a refusal means, when the file has not simply changed.
  conflict?: string;
  change: () => Promise<ApiResult<unknown>>;
  close: () => void;
  done: () => void;
  children: (busy: boolean) => ReactNode;
}): ReactElement {
  const frame = useRef<HTMLDialogElement>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const text = useMessages(messages);
  async function submit(): Promise<void> {
    if (busy || !ready) return;
    setBusy(true);
    setError("");
    const answer = await change();
    setBusy(false);
    if (answer.ok) done();
    else setError(failure(answer.error, conflict));
  }
  return (
    <Drawer
      frame={frame}
      title={title}
      busy={busy}
      dirty={dirty}
      onClose={close}
    >
      <form
        className="drawer__b"
        aria-label={title}
        onSubmit={(event) => {
          event.preventDefault();
          void submit();
        }}
      >
        {children(busy)}
        {error && <Note error>{error}</Note>}
        <div className="file-actions">
          <Button variant="outline" type="submit" disabled={busy || !ready}>
            {busy ? running : action}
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

export function UploadPanel({
  set,
  folder,
  previous,
  close,
  done,
}: {
  set: FileSet;
  // Where a new file goes, as the beginning of its key.
  folder: string;
  previous?: StoredFile;
  close: () => void;
  done: () => void;
}): ReactElement {
  const text = useMessages(messages);
  const start = previous?.key ?? folder;
  const [key, setKey] = useState(start);
  const [content, setContent] = useState<File>();
  const [upToDate, setUpToDate] = useState(false);
  async function change(): Promise<ApiResult<unknown>> {
    if (!upToDate) return writeFile(set, key, content!, { previous });
    const global = await globalFileVersion(key);
    return global.ok
      ? writeFile(set, key, content!, { previous, base: global.value })
      : global;
  }
  return (
    <ChangePanel
      title={previous ? text.replaceKey(previous.key) : text.uploadFile}
      action={previous ? text.replace : text.upload}
      running={text.uploading}
      ready={content !== undefined && key !== ""}
      dirty={content !== undefined || key !== start}
      conflict={previous ? undefined : text.keyExists}
      change={change}
      close={close}
      done={done}
    >
      {(busy) => (
        <>
          <label>
            {text.key}
            <input
              required
              value={key}
              disabled={!!previous || busy}
              onChange={(event) => setKey(event.target.value)}
            />
          </label>
          <FileDropzone
            file={content}
            disabled={busy}
            onSelect={(selected) => {
              setContent(selected);
              if (!previous) setKey(folder + selected.name);
            }}
          />
          {previous && <p>{text.replaceNote}</p>}
          {previous?.kind === "symlink" && <p>{text.linkReplaced}</p>}
          {previous?.stale && (
            <Checkbox
              label={text.upToDate}
              checked={upToDate}
              disabled={busy}
              onChange={(event) => setUpToDate(event.target.checked)}
            />
          )}
        </>
      )}
    </ChangePanel>
  );
}

// Changes the description and keeps the other labels.
export function DescribePanel({
  set,
  file,
  close,
  done,
}: PanelProps): ReactElement {
  const text = useMessages(messages);
  const current = file.labels?.description ?? "";
  const [description, setDescription] = useState(current);
  return (
    <ChangePanel
      title={text.describeKey(file.key)}
      action={text.saveDescription}
      running={text.saving}
      ready={description !== current}
      dirty={description !== current}
      change={() => describeFile(set, file, description)}
      close={close}
      done={done}
    >
      {(busy) => (
        <>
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
        </>
      )}
    </ChangePanel>
  );
}

export function RenamePanel({
  set,
  file,
  close,
  done,
}: PanelProps): ReactElement {
  const text = useMessages(messages);
  const [key, setKey] = useState(file.key);
  const changed = key !== file.key;
  return (
    <ChangePanel
      title={text.renameKey(file.key)}
      action={text.rename}
      running={text.renaming}
      ready={changed && key !== ""}
      dirty={changed}
      conflict={text.renameConflict}
      change={() => renameFile(set, file, key)}
      close={close}
      done={done}
    >
      {(busy) => (
        <>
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
        </>
      )}
    </ChangePanel>
  );
}

// Deleting an element's version makes its runs see the global file again.
export function DeletePanel({
  set,
  file,
  close,
  done,
}: PanelProps): ReactElement {
  const text = useMessages(messages);
  const { element } = file;
  return (
    <ChangePanel
      title={element ? text.revertKey(file.key) : text.deleteKey(file.key)}
      action={element ? text.revert : text.delete}
      running={text.deleting}
      dirty={false}
      change={() => deleteFile(set, file)}
      close={close}
      done={done}
    >
      {() => <p>{element ? text.revertNote(element) : text.deleteNote}</p>}
    </ChangePanel>
  );
}

const messages = defineMessages({
  en: {
    previewKey: (key: string) => `Preview ${key}`,
    size: "Size",
    type: "Type",
    updated: "Updated",
    file: "File",
    link: "Link",
    deletedKind: "Deleted for the element",
    download: "Download",
    linkTarget: "Link target:",
    loadingPreview: "Loading preview…",
    noTextPreview:
      "No text preview available. Download the file to inspect it.",
    truncated:
      "Showing the first 64 KiB. Download the file for the full content.",
    changed:
      "The file changed. Refresh the list and review the current version before trying again.",
    cancel: "Cancel",
    uploadFile: "Upload file",
    upload: "Upload",
    uploading: "Uploading…",
    replace: "Replace",
    replaceKey: (key: string) => `Replace ${key}`,
    key: "Key",
    keyExists:
      "A file with this key already exists. Use Replace to change it.",
    replaceNote:
      "This replaces the listed version only. If the file has changed, refresh the list before trying again.",
    linkReplaced: "The link becomes the uploaded file.",
    upToDate: "This content takes the current global file into account",
    describeKey: (key: string) => `Describe ${key}`,
    description: "Description",
    saveDescription: "Save description",
    saving: "Saving…",
    descriptionNote:
      "The description stays when the content or the key changes. Clear it to remove it.",
    rename: "Rename",
    renameKey: (key: string) => `Rename ${key}`,
    renaming: "Renaming…",
    renameConflict:
      "That key is taken, or the file changed since the list was read. Refresh and try again.",
    newKey: "New key",
    renameNote: "Choose a free key. The content stays unchanged.",
    delete: "Delete",
    deleteKey: (key: string) => `Delete ${key}`,
    deleting: "Deleting…",
    deleteNote: "Only this file is deleted.",
    revert: "Return to the global file",
    revertKey: (key: string) => `Return to the global ${key}`,
    revertNote: (element: string) =>
      `This removes the file override for ${element}. Its runs will use the global file again, if one exists.`,
  },
  fr: {
    previewKey: (key) => `Aperçu de ${key}`,
    size: "Taille",
    type: "Type",
    updated: "Mis à jour",
    file: "Fichier",
    link: "Lien",
    deletedKind: "Supprimé pour l'élément",
    download: "Télécharger",
    linkTarget: "Cible du lien :",
    loadingPreview: "Chargement de l'aperçu…",
    noTextPreview:
      "Aucun aperçu texte disponible. Téléchargez le fichier pour l'examiner.",
    truncated:
      "Affichage des 64 premiers Kio. Téléchargez le fichier pour obtenir le contenu complet.",
    changed:
      "Le fichier a changé. Actualisez la liste et vérifiez la version actuelle avant de réessayer.",
    cancel: "Annuler",
    uploadFile: "Importer un fichier",
    upload: "Importer",
    uploading: "Import en cours…",
    replace: "Remplacer",
    replaceKey: (key) => `Remplacer ${key}`,
    key: "Clé",
    keyExists:
      "Un fichier avec cette clé existe déjà. Utilisez Remplacer pour le modifier.",
    replaceNote:
      "Ceci remplace la version affichée dans la liste. Si quelqu'un a modifié le fichier depuis, rien ne se passe.",
    linkReplaced: "Le lien devient le fichier importé.",
    upToDate: "Ce contenu tient compte du fichier global actuel",
    describeKey: (key) => `Décrire ${key}`,
    description: "Description",
    saveDescription: "Enregistrer la description",
    saving: "Enregistrement…",
    descriptionNote:
      "La description reste quand le contenu ou la clé change. Videz-la pour la supprimer.",
    rename: "Renommer",
    renameKey: (key) => `Renommer ${key}`,
    renaming: "Renommage…",
    renameConflict:
      "Cette clé est déjà prise, ou le fichier a changé depuis la lecture de la liste. Actualisez et réessayez.",
    newKey: "Nouvelle clé",
    renameNote: "Choisissez une clé libre. Le contenu reste inchangé.",
    delete: "Supprimer",
    deleteKey: (key) => `Supprimer ${key}`,
    deleting: "Suppression…",
    deleteNote: "Seul ce fichier est supprimé.",
    revert: "Revenir au fichier global",
    revertKey: (key) => `Revenir au ${key} global`,
    revertNote: (element) =>
      `Ce que ${element} a changé dans ce fichier est abandonné. Ses runs voient de nouveau le fichier global, s'il existe.`,
  },
});

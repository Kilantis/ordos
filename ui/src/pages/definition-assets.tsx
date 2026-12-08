import { useEffect, useRef, useState } from "react";
import type { ChangeEvent, ReactElement } from "react";
import { Link, useNavigate } from "@tanstack/react-router";
import { useQueryClient } from "@tanstack/react-query";
import { Button } from "../../../design-system/src/components/Button";
import { Menu } from "../../../design-system/src/components/Menu";
import {
  ChevronDown,
  Download,
  Upload,
} from "../../../design-system/src/components/icons";
import { errorMessage } from "../api/errors";
import { objectWrite } from "../api/objects";
import type { ObjectLocation } from "../api/objects";
import type { DefinitionsDraft } from "../api/api";
import { Note } from "../parts/note";
import { usePermissions } from "../shell/permissions";
import { PageActions } from "../shell/actions";
import { DefinitionsBar } from "./definitions-bar";
import {
  DefinitionsTabs,
  assetsLocation,
  assetsReadPermission,
  assetsTarget,
  exportUrl,
} from "./definitions-tabs";
import { ArchiveImport } from "./archive-import";
import { useDefinitionsView, versionSearch } from "./definitions-versions";
import type { VersionParam } from "./definitions-versions";
import { Objects } from "./files";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";

// The files published with the definitions shown, common to all their
// workflows: those of the draft can change, a published version's cannot.
export function DefinitionAssets({
  version,
  prefix,
}: {
  version?: VersionParam;
  prefix?: string;
}): ReactElement {
  const text = useMessages(messages);
  const can = usePermissions();
  const view = useDefinitionsView(version);
  const navigate = useNavigate();

  useEffect(() => {
    if (view.redirect)
      void navigate({
        to: "/definition-assets",
        search: prefix ? { prefix } : {},
        replace: true,
      });
  }, [view.redirect, prefix, navigate]);

  if (!view.loaded || !view.published)
    return view.error ? (
      <Note error>{view.error}</Note>
    ) : (
      <Note>{text.reading}</Note>
    );

  function go(next: VersionParam | undefined, changes = false): void {
    if (changes) {
      void navigate({
        to: "/workflows",
        search: {
          workflow: "",
          ...versionSearch(next),
          changes: true,
        },
      });
      return;
    }
    void navigate({
      to: "/definition-assets",
      search: versionSearch(next),
    });
  }

  const target = assetsTarget(view);
  const inDraft = target !== undefined && "draft" in target;
  const editable =
    inDraft && !view.readOnly && !!can("definitions.drafts.update");
  const shownSearch = versionSearch(version);
  return (
    <>
      <DefinitionsBar
        view={{ ...view, published: view.published }}
        setVersion={(next) => go(next)}
        changes={false}
        setChanges={(open) => open && go(version, true)}
        unsaved={false}
        reset={() => undefined}
      />
      <DefinitionsTabs
        tab="assets"
        version={version}
        view={view}
        shown={view.shown}
      />
      <section className="file-browser" aria-label={text.assets}>
        {target === undefined ? (
          <Note>{text.none}</Note>
        ) : !can(assetsReadPermission(target)) ? (
          <Note>{text.noPermission}</Note>
        ) : (
          <Objects
            key={JSON.stringify([target, prefix])}
            location={{ ...assetsLocation(target), prefix }}
            canWrite={editable}
            canDelete={editable}
            canLabel={false}
            canRename={editable}
            ownUpload={false}
            folderArchive={(folder) => exportUrl(target, { prefix: folder })}
            Folder={({ prefix: folder, children }) => (
              <Link
                to="/definition-assets"
                search={{
                  ...shownSearch,
                  ...(folder ? { prefix: folder } : {}),
                }}
              >
                {children}
              </Link>
            )}
            ownRefresh={false}
          />
        )}
        {target !== undefined && can(assetsReadPermission(target)) && (
          <AssetsActions
            location={{ ...assetsLocation(target), prefix }}
            draft={editable && view.draft ? view.draft : undefined}
            archive={exportUrl(target, { prefix })}
            folder={!!prefix}
          />
        )}
      </section>
    </>
  );
}

// Import files, a folder or an archive into the draft's assets, under the
// folder shown; download the assets shown as an archive.
function AssetsActions({
  location,
  draft,
  archive,
  folder,
}: {
  location: ObjectLocation;
  // The draft whose assets can change; none for a published version.
  draft?: DefinitionsDraft;
  archive: string;
  // A folder is shown, not every asset.
  folder: boolean;
}): ReactElement {
  const text = useMessages(messages);
  const files = useRef<HTMLInputElement>(null);
  const directory = useRef<HTMLInputElement>(null);
  const archiveImport = useRef<(() => void) | null>(null);
  const queryClient = useQueryClient();
  const [state, setState] = useState("");
  const [failed, setFailed] = useState("");
  useEffect(() => {
    directory.current?.setAttribute("webkitdirectory", "");
  }, []);
  async function upload(chosen: File[]): Promise<void> {
    setFailed("");
    let done = 0;
    for (const file of chosen) {
      setState(text.uploading(done, chosen.length));
      const key =
        (location.prefix ?? "") + (file.webkitRelativePath || file.name);
      const result = await objectWrite(location, key, file);
      if (!result.ok) {
        setFailed(`${key}: ${errorMessage(result.error)}`);
        break;
      }
      done++;
    }
    setState(text.uploaded(done));
    await queryClient.invalidateQueries({ queryKey: ["objects"] });
  }
  const chosen = (event: ChangeEvent<HTMLInputElement>) => {
    const list = [...(event.target.files ?? [])];
    event.target.value = "";
    if (list.length) void upload(list);
  };
  return (
    <>
      <PageActions>
        {draft && (
          <Menu
            label={text.import}
            align="start"
            renderTrigger={(props) => (
              <Button {...props} variant="quiet">
                <Upload size={16} /> {text.import} <ChevronDown size={14} />
              </Button>
            )}
            items={[
              {
                key: "files",
                label: text.files,
                onSelect: () => files.current?.click(),
              },
              {
                key: "folder",
                label: text.folder,
                onSelect: () => directory.current?.click(),
              },
              {
                key: "archive",
                label: text.archive,
                onSelect: () => archiveImport.current?.(),
              },
            ]}
          />
        )}
        <Button
          variant="quiet"
          onClick={() => {
            const link = document.createElement("a");
            link.href = archive;
            link.download = "";
            link.click();
          }}
        >
          <Download size={16} />{" "}
          {folder ? text.downloadFolder : text.downloadAll}
        </Button>
        <input
          ref={files}
          hidden
          type="file"
          multiple
          aria-label={text.files}
          onChange={chosen}
        />
        <input
          ref={directory}
          hidden
          type="file"
          multiple
          aria-label={text.folder}
          onChange={chosen}
        />
        {draft && <ArchiveImport draft={draft} opener={archiveImport} />}
      </PageActions>
      {(state || failed) && (
        <div className="file-browser__note">
          {state && <p role="status">{state}</p>}
          {failed && <Note error>{failed}</Note>}
        </div>
      )}
    </>
  );
}

const messages = defineMessages({
  en: {
    reading: "Reading the definitions…",
    assets: "Assets of the definitions",
    none: "No published version has assets yet.",
    noPermission: "You are not allowed to read these assets.",
    import: "Import",
    files: "Files…",
    folder: "A folder…",
    archive: "An archive (.zip)…",
    downloadAll: "Download all",
    downloadFolder: "Download this folder",
    uploading: (done: number, total: number) => `Uploading ${done}/${total}…`,
    uploaded: (n: number) => `${n} ${n === 1 ? "file" : "files"} uploaded.`,
  },
  fr: {
    reading: "Lecture des définitions…",
    assets: "Assets des définitions",
    none: "Aucune version publiée n'a encore d'assets.",
    noPermission: "Vous n'avez pas le droit de lire ces assets.",
    import: "Importer",
    files: "Des fichiers…",
    folder: "Un dossier…",
    archive: "Une archive (.zip)…",
    downloadAll: "Tout télécharger",
    downloadFolder: "Télécharger ce dossier",
    uploading: (done, total) => `Envoi ${done}/${total}…`,
    uploaded: (n) =>
      `${n} fichier${n > 1 ? "s" : ""} envoyé${n > 1 ? "s" : ""}.`,
  },
});

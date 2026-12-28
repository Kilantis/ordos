import { useRef, useState } from "react";
import type { RefObject } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Button } from "../../../design-system/src/components/Button";
import { Dialog } from "../../../design-system/src/components/Dialog";
import { createDraft, getDraft, importDraftArchive } from "../api/api";
import type {
  ApiError,
  DefinitionChange,
  DefinitionsDraft,
  DraftImport,
} from "../api/api";
import {
  categoryMessage,
  draftChangedText,
  refusedRevision,
  violations,
} from "../api/errors";
import { useIdentityId } from "../shell/permissions";
import { rememberDraft } from "./definitions-sync";
import { importDefinitionFiles } from "./definition-upload";
import {
  currentLanguage,
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";

// The server refuses larger archives; checking first avoids a useless upload.
const maxArchiveBytes = 1024 * 1024 * 1024;

type ImportResult =
  | { imported: DraftImport }
  | { files: number }
  | { failure: string; problems: string[] };

const definitionFile = /\.(ya?ml|json)$/i;

const kinds = [
  "workflows",
  "triggers",
  "variables",
  "experiments",
  "prompts",
  "elements",
  "context",
  "resources",
] as const;
type Kind = (typeof kinds)[number];
type Change = DefinitionChange["change"];

// importLines describes what an import changed, one line per kind of object and
// kind of change.
export function importLines(changes: DefinitionChange[]): string[] {
  const text = messages[currentLanguage()];
  const lines: string[] = [];
  for (const kind of kinds)
    for (const change of [
      "created",
      "updated",
      "removed",
      "unchanged",
    ] as const) {
      const names = changes
        .filter(
          (one) =>
            one.change === change &&
            (one.path === kind || one.path.startsWith(`${kind}/`)),
        )
        .map((one) => one.path.slice(kind.length + 1));
      if (names.length > 0)
        lines.push(
          kind === "context"
            ? text.context(change)
            : text.changed(kind, change, names.join(", ")),
        );
    }
  return lines;
}

// A refusal because the draft changed names who changed it and when.
function importError(error: ApiError, me?: string): ImportResult {
  const change = refusedRevision(error);
  return {
    failure:
      error.code === "CONFLICT"
        ? `${change ? `${draftChangedText(change, me)} ` : ""}${
            messages[currentLanguage()].draftChanged
          }`
        : categoryMessage(error),
    problems: violations(error),
  };
}

async function importArchive(
  file: File,
  id: string,
  me?: string,
): Promise<ImportResult> {
  if (file.size > maxArchiveBytes)
    return { failure: messages[currentLanguage()].tooLarge, problems: [] };
  const draft = await getDraft(id);
  if (!draft.ok) return importError(draft.error, me);
  if (!draft.value)
    return { failure: messages[currentLanguage()].draftGone, problems: [] };
  const imported = await importDraftArchive(
    draft.value.id,
    file,
    draft.value.etag,
  );
  return imported.ok
    ? { imported: imported.value }
    : importError(imported.error, me);
}

// The draft name an import gives a new draft: the file name without its
// extensions.
function draftName(files: File[]): string {
  const name = files[0]?.name.replace(/(\.[A-Za-z0-9]+)+$/, "") ?? "";
  return files.length === 1 ? name.slice(0, 100) : "";
}

// ArchiveImport imports the archive of a project folder into `draft`: its assets
// go to the draft's assets, then its definitions are saved. Without `draft`, it
// creates a draft from the current version, named after the file, and
// `onDraft` shows it. Publication stays separate.
export function ArchiveImport({
  draft,
  onDraft,
  onImported,
  disabled = false,
  reason,
  opener,
}: {
  draft?: DefinitionsDraft;
  onDraft?: (id: string) => void;
  onImported?: () => void;
  disabled?: boolean;
  // Why the import is unavailable.
  reason?: string;
  // Given, the import has no button of its own: calling it chooses the files.
  opener?: RefObject<(() => void) | null>;
}) {
  const text = useMessages(messages);
  const input = useRef<HTMLInputElement>(null);
  const cache = useQueryClient();
  const me = useIdentityId();
  const [busy, setBusy] = useState(false);
  const [outcome, setOutcome] = useState<ImportResult>();
  if (opener)
    opener.current = disabled || busy ? null : () => input.current?.click();
  async function upload(files: File[]) {
    setBusy(true);
    try {
      const definitions = files.every((file) =>
        definitionFile.test(file.name),
      );
      if (!definitions && files.length !== 1) {
        setOutcome({ failure: text.mixed, problems: [] });
        return;
      }
      let id = draft?.id;
      if (id === undefined) {
        const made = await createDraft({ name: draftName(files) });
        if (!made.ok) {
          setOutcome(importError(made.error, me));
          return;
        }
        rememberDraft(cache, made.value);
        id = made.value.id;
        onDraft?.(id);
      }
      if (definitions) {
        try {
          const count = await importDefinitionFiles(files, id, cache, me);
          onImported?.();
          setOutcome({ files: count });
        } catch (error) {
          setOutcome({
            failure: error instanceof Error ? error.message : text.failed,
            problems: [],
          });
        }
        return;
      }
      const result = await importArchive(files[0], id, me);
      if ("imported" in result) {
        // The page shows the imported draft as this tab's own change.
        const current = await getDraft(id);
        if (current.ok && current.value)
          rememberDraft(cache, current.value);
        else await cache.invalidateQueries({ queryKey: ["draft", id] });
        void cache.invalidateQueries({ queryKey: ["files"] });
        onImported?.();
      }
      setOutcome(result);
    } finally {
      setBusy(false);
    }
  }
  let lines: string[] = [];
  let title = text.notImported;
  let description: string | undefined;
  if (outcome) {
    if ("files" in outcome) {
      title = text.definitionsImported;
      description = text.filesImported(outcome.files);
    } else if ("imported" in outcome) {
      lines = importLines(outcome.imported.changes);
      title = text.imported;
      description = lines.length === 0 ? text.empty : text.saved;
    } else {
      lines = outcome.problems;
      description = outcome.failure;
    }
  }
  return (
    <div className="definition-upload">
      {opener ? (
        busy && (
          <span className="definition-upload__busy" role="status">
            {text.importing}
          </span>
        )
      ) : (
        <Button
          variant="quiet"
          disabled={busy || disabled}
          title={reason}
          onClick={() => input.current?.click()}
        >
          {busy ? text.importing : text.importArchive}
        </Button>
      )}
      <input
        ref={input}
        hidden
        aria-label={text.archive}
        type="file"
        multiple
        accept=".zip,.tar.gz,.tgz,.gz,.yaml,.yml,.json"
        onChange={(event) => {
          const files = Array.from(event.target.files ?? []);
          event.target.value = "";
          if (files.length) void upload(files);
        }}
      />
      <Dialog
        open={outcome !== undefined}
        title={title}
        description={description}
        onClose={() => setOutcome(undefined)}
        footer={
          <Button onClick={() => setOutcome(undefined)}>
            {text.close}
          </Button>
        }
      >
        {lines.length > 0 && (
          <ul className="archive-import-lines">
            {lines.map((line) => (
              <li key={line}>{line}</li>
            ))}
          </ul>
        )}
      </Dialog>
    </div>
  );
}

const messages = defineMessages({
  en: {
    changed: (
      kind: Exclude<Kind, "context">,
      change: Change,
      names: string,
    ) =>
      `${{ workflows: "Workflows", triggers: "Endpoints", variables: "Variables", experiments: "Experiments", prompts: "Prompts", elements: "Element types", resources: "Assets" }[kind]} ${change}: ${names}`,
    context: (change: Change) => `Project context ${change}`,
    draftChanged:
      "The draft changed during the import: import the archive again.",
    tooLarge: "The archive exceeds the 1 GiB import limit.",
    notImported: "Nothing was imported",
    imported: "Archive imported",
    empty: "The archive contains no definitions or assets.",
    saved:
      "The definitions and assets are saved in the draft. Publish the draft to apply them.",
    importing: "Importing…",
    importArchive: "Import",
    archive:
      "Project pack (.zip or .tar.gz) or definition files (.yaml, .json)",
    definitionsImported: "Definitions imported",
    filesImported: (count: number) =>
      `${count} file${count === 1 ? "" : "s"} added to the draft. Publish the draft to apply ${count === 1 ? "it" : "them"}.`,
    mixed: "Choose one pack, or definition files only.",
    failed: "Import failed.",
    close: "Close",
    draftGone: "The draft no longer exists: nothing was imported.",
  },
  fr: {
    changed: (kind, change, names) =>
      kind === "variables" || kind === "experiments"
        ? `${kind === "variables" ? "Variables" : "Expériences"} ${
            {
              created: "créées",
              updated: "modifiées",
              removed: "supprimées",
              unchanged: "inchangées",
            }[change]
          } : ${names}`
        : `${{ workflows: "Workflows", triggers: "Endpoints", prompts: "Prompts", elements: "Types d'éléments", resources: "Assets" }[kind]} ${
            {
              created: "créés",
              updated: "modifiés",
              removed: "supprimés",
              unchanged: "inchangés",
            }[change]
          } : ${names}`,
    context: (change) =>
      `Contexte du projet ${{ created: "créé", updated: "modifié", removed: "supprimé", unchanged: "inchangé" }[change]}`,
    draftChanged:
      "Le brouillon a changé pendant l'import : importez l'archive à nouveau.",
    tooLarge: "L'archive dépasse la limite d'import de 1 Gio.",
    notImported: "Rien n'a été importé",
    imported: "Archive importée",
    empty: "L'archive ne contient ni définition ni asset.",
    saved:
      "Les définitions et les assets sont enregistrés dans le brouillon. Publiez le brouillon pour les appliquer.",
    importing: "Import…",
    importArchive: "Importer",
    archive:
      "Pack d'ordos (.zip ou .tar.gz) ou fichiers de définitions (.yaml, .json)",
    definitionsImported: "Définitions importées",
    filesImported: (count) =>
      `${count <= 1 ? `${count} fichier ajouté` : `${count} fichiers ajoutés`} au brouillon. Publiez le brouillon pour ${count <= 1 ? "l'" : "les "}appliquer.`,
    mixed:
      "Choisissez un seul pack, ou seulement des fichiers de définitions.",
    failed: "L'import a échoué.",
    close: "Fermer",
    draftGone: "Le brouillon n'existe plus : rien n'a été importé.",
  },
});

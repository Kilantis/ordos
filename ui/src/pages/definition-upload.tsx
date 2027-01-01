import type { QueryClient } from "@tanstack/react-query";
import { getDraft, saveDraft } from "../api/api";
import type { Definitions } from "../api/api";
import {
  draftChangedText,
  draftErrorMessage,
  errorMessage,
  refusedRevision,
} from "../api/errors";
import { rememberDraft } from "./definitions-sync";
import { readDefinitionsYAML } from "./definitions-yaml";
import { readText } from "./text-file";
import {
  currentLanguage,
  defineMessages,
} from "../../../design-system/src/i18n";

const collections = [
  "workflows",
  "triggers",
  "variables",
  "experiments",
  "prompts",
  "elements",
] as const;

// Merge only new names. The caller distinguishes duplicates in the input from existing definitions.
function withDefinitions(
  definitions: Definitions,
  added: Definitions,
  refused: (name: string) => Error,
): Definitions {
  const result = { ...definitions } as Record<string, unknown>;
  for (const collection of collections) {
    const existing = definitions[collection];
    const incoming = added[collection];
    if (!incoming) continue;
    for (const name of Object.keys(incoming))
      if (Object.hasOwn(existing ?? {}, name)) throw refused(name);
    result[collection] = { ...existing, ...incoming };
  }
  if (added.context !== undefined) {
    if (definitions.context !== undefined) throw refused("context");
    result.context = added.context;
  }
  return result as unknown as Definitions;
}

// The definitions that YAML or JSON files declare, one or more documents each.
export async function readDefinitions(
  files: readonly File[],
): Promise<Definitions> {
  const text = messages[currentLanguage()];
  let result: Definitions = { workflows: {}, triggers: {} };
  for (const file of files) {
    if (file.size > 1024 * 1024) throw new Error(text.tooLarge(file.name));
    const source = await readText(file);
    try {
      result = withDefinitions(
        result,
        readDefinitionsYAML(source),
        (name) => new Error(text.twice(name)),
      );
    } catch (error) {
      throw new Error(
        text.fileError(
          file.name,
          error instanceof Error ? error.message : text.invalidDefinition,
        ),
      );
    }
  }
  return result;
}

// Add definition files to the draft `id`, refusing names it already holds.
// Returns the number of files imported, or throws an Error to show.
export async function importDefinitionFiles(
  files: File[],
  id: string,
  cache: QueryClient,
  me?: string,
): Promise<number> {
  const text = messages[currentLanguage()];
  const incoming = await readDefinitions(files);
  const read = await getDraft(id);
  if (!read.ok) throw new Error(errorMessage(read.error));
  if (!read.value) throw new Error(text.draftGone);
  const draft = read.value;
  const saved = await saveDraft(
    draft.id,
    withDefinitions(
      draft.definitions,
      incoming,
      (name) => new Error(text.exists(name)),
    ),
    draft.etag,
  );
  if (!saved.ok) {
    const change = refusedRevision(saved.error);
    throw new Error(
      change
        ? `${draftChangedText(change, me)} ${text.uploadAgain}`
        : draftErrorMessage(saved.error, me),
    );
  }
  rememberDraft(cache, saved.value);
  return files.length;
}

const messages = defineMessages({
  en: {
    tooLarge: (name: string) => `${name}: file exceeds 1 MiB.`,
    twice: (name: string) => `${name} is defined twice.`,
    invalidDefinition: "Invalid definition.",
    fileError: (name: string, message: string) => `${name}: ${message}`,
    exists: (id: string) => `${id} already exists. Edit its draft instead.`,
    uploadAgain: "Nothing was imported: upload the files again.",
    draftGone: "The draft no longer exists: nothing was imported.",
  },
  fr: {
    tooLarge: (name) => `${name} : le fichier dépasse 1 Mio.`,
    twice: (name) => `${name} est défini deux fois.`,
    invalidDefinition: "Définition invalide.",
    fileError: (name, message) => `${name} : ${message}`,
    exists: (id) => `${id} existe déjà. Modifiez plutôt son brouillon.`,
    uploadAgain: "Rien n'a été importé : importez de nouveau les fichiers.",
    draftGone: "Le brouillon n'existe plus : rien n'a été importé.",
  },
});

import type { QueryClient } from "@tanstack/react-query";
import { parseDocument } from "yaml";
import { getDraft, saveDraft } from "../api/api";
import type { Definitions } from "../api/api";
import {
  draftChangedText,
  draftErrorMessage,
  errorMessage,
  refusedRevision,
} from "../api/errors";
import { rememberDraft } from "./definitions-sync";
import { applySource } from "./selection-source";
import { blank } from "./workflow-draft";
import { workflowSpec } from "./workflow-contract";
import { isTriggerDefinitions } from "./workflow-contract";
import {
  currentLanguage,
  defineMessages,
} from "../../../design-system/src/i18n";

export async function readDefinitions(
  files: readonly File[],
  triggersOnly = false,
): Promise<Definitions> {
  const errors = messages[currentLanguage()];
  const result: Definitions = { workflows: {}, triggers: {} };
  for (const file of files) {
    if (file.size > 1024 * 1024) throw new Error(errors.tooLarge(file.name));
    try {
      const text = await file.text();
      const document = parseDocument(text, { uniqueKeys: true });
      if (document.errors.length) throw document.errors[0];
      const value = document.toJS({ maxAliasCount: 50 });
      if (
        !value ||
        typeof value !== "object" ||
        Array.isArray(value) ||
        typeof value.id !== "string" ||
        !value.id.trim()
      )
        throw new Error(errors.expectedDefinition);
      if (value.type === "workflow" && !triggersOnly) {
        if (Object.hasOwn(result.workflows, value.id))
          throw new Error(errors.duplicateWorkflow(value.id));
        const draft = applySource(blank(), { what: "workflow" }, text);
        Object.defineProperty(result.workflows, value.id, {
          value: workflowSpec(draft, true),
          enumerable: true,
        });
      } else if (value.type === "trigger") {
        if (
          Object.keys(value).some(
            (key) => !["type", "id", "definition"].includes(key),
          ) ||
          !isTriggerDefinitions({ [value.id]: value.definition })
        )
          throw new Error(errors.expectedTrigger);
        if (Object.hasOwn(result.triggers, value.id))
          throw new Error(errors.duplicateTrigger(value.id));
        Object.defineProperty(result.triggers, value.id, {
          value: value.definition,
          enumerable: true,
        });
      } else
        throw new Error(
          triggersOnly ? errors.expectedTriggerType : errors.expectedType,
        );
    } catch (error) {
      throw new Error(
        errors.fileError(
          file.name,
          error instanceof Error ? error.message : errors.invalidDefinition,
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
  const current = draft.definitions;
  for (const kind of ["workflows", "triggers"] as const) {
    for (const id of Object.keys(incoming[kind])) {
      if (Object.hasOwn(current[kind], id)) throw new Error(text.exists(id));
    }
  }
  const saved = await saveDraft(
    draft.id,
    {
      ...current,
      workflows: { ...current.workflows, ...incoming.workflows },
      triggers: { ...current.triggers, ...incoming.triggers },
    },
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
    expectedDefinition: "Expected a definition with type and id.",
    duplicateWorkflow: (id: string) => `Duplicate workflow ${id}.`,
    expectedTrigger:
      "Expected a trigger definition with path, proof and triggers.",
    duplicateTrigger: (id: string) => `Duplicate trigger ${id}.`,
    expectedTriggerType: "Expected type: trigger.",
    expectedType: "Expected type: workflow or type: trigger.",
    invalidDefinition: "Invalid definition.",
    fileError: (name: string, message: string) => `${name}: ${message}`,
    exists: (id: string) => `${id} already exists. Edit its draft instead.`,
    imported: (count: number) =>
      `${count} file${count === 1 ? "" : "s"} imported into draft.`,
    uploadAgain: "Nothing was imported: upload the files again.",
    draftGone: "The draft no longer exists: nothing was imported.",
  },
  fr: {
    tooLarge: (name) => `${name} : le fichier dépasse 1 Mio.`,
    expectedDefinition: "Une définition avec type et id est attendue.",
    duplicateWorkflow: (id) => `Workflow ${id} en double.`,
    expectedTrigger:
      "Une définition de déclencheur avec path, proof et triggers est attendue.",
    duplicateTrigger: (id) => `Déclencheur ${id} en double.`,
    expectedTriggerType: "Attendu : type: trigger.",
    expectedType: "Attendu : type: workflow ou type: trigger.",
    invalidDefinition: "Définition invalide.",
    fileError: (name, message) => `${name} : ${message}`,
    exists: (id) => `${id} existe déjà. Modifiez plutôt son brouillon.`,
    imported: (count) =>
      count <= 1
        ? `${count} fichier importé dans le brouillon.`
        : `${count} fichiers importés dans le brouillon.`,
    uploadAgain: "Rien n'a été importé : importez de nouveau les fichiers.",
    draftGone: "Le brouillon n'existe plus : rien n'a été importé.",
  },
});

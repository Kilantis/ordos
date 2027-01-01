// Definitions as YAML text, one document per workflow, endpoint, variables file
// and project file, as in a project folder.
import { parseAllDocuments, parseDocument, stringify } from "yaml";
import type { Definitions } from "../api/api";
import {
  pieceOf,
  piecesOf,
  promptValue,
  type PromptPiece,
} from "../prompts/pieces";
import { workflowYAML } from "./definitions-diff";
import {
  readVariables,
  variableSetOf,
  variablesYAML,
} from "./definitions-variable-set";
import {
  elementDeclarationsValue,
  readElementDeclarations,
} from "./project-elements";
import { applySource } from "./selection-source";
import {
  isTriggerDefinitions,
  promptPiece,
  workflowSpec,
} from "./workflow-contract";
import { blank } from "./workflow-draft";
import {
  currentLanguage,
  defineMessages,
} from "../../../design-system/src/i18n";

// The prompts and the context of the project.
interface ProjectPrompts {
  prompts: Record<string, string>;
  context: PromptPiece[];
}

// The final project document groups prompts, context and element declarations.
export function definitionsYAML(definitions: Definitions): string {
  const documents = [
    ...Object.keys(definitions.workflows)
      .sort()
      .map((id) => workflowYAML(id, definitions.workflows[id])),
    ...Object.keys(definitions.triggers)
      .sort()
      .map((id) =>
        stringify({
          type: "trigger",
          id,
          definition: definitions.triggers[id],
        }),
      ),
    ...(Object.keys(definitions.variables ?? {}).length > 0 ||
    Object.keys(definitions.experiments ?? {}).length > 0
      ? [variablesYAML(variableSetOf(definitions))]
      : []),
    ...(Object.keys(definitions.prompts ?? {}).length > 0 ||
    definitions.context !== undefined ||
    Object.keys(definitions.elements ?? {}).length > 0
      ? [
          stringify({
            type: "project",
            ...(definitions.prompts
              ? { prompts: definitions.prompts }
              : {}),
            ...(definitions.context !== undefined
              ? { context: definitions.context }
              : {}),
            ...(definitions.elements
              ? { elements: elementDeclarationsValue(definitions.elements) }
              : {}),
          }),
        ]
      : []),
  ];
  return documents.join("---\n");
}

// The definitions a YAML text holds; throws on the first problem.
export function readDefinitionsYAML(source: string): Definitions {
  const text = messages[currentLanguage()];
  const result: Definitions = { workflows: {}, triggers: {} };
  const documents = parseAllDocuments(source, { uniqueKeys: true, stringKeys: true });
  const list = Array.isArray(documents) ? documents : [documents];
  list.forEach((document, index) => {
    const at = index + 1;
    if (document.errors.length)
      throw new Error(text.documentError(at, document.errors[0].message));
    const value: unknown = document.toJS({ maxAliasCount: 50 });
    if (value === null || value === undefined) return;
    if (typeof value !== "object" || Array.isArray(value))
      throw new Error(text.documentError(at, text.expected));
    const fragment = value as { type?: unknown; id?: unknown };
    if (fragment.type === "project") {
      try {
        const { elements, ...promptFields } = value as Record<
          string,
          unknown
        >;
        const project = readPrompts(promptFields);
        if (elements !== undefined) {
          const declarations = readElementDeclarations(elements);
          for (const type of Object.keys(declarations)) {
            if (Object.hasOwn(result.elements ?? {}, type))
              throw new Error(text.twice(type));
          }
          result.elements = { ...result.elements, ...declarations };
        }
        for (const name of Object.keys(project.prompts))
          if (Object.hasOwn(result.prompts ?? {}, name))
            throw new Error(text.twice(name));
        result.prompts = { ...result.prompts, ...project.prompts };
        if (project.context.length)
          result.context = promptValue([
            ...piecesOf(result.context),
            ...project.context,
          ]);
      } catch (error) {
        throw new Error(
          text.documentError(
            at,
            error instanceof Error ? error.message : text.expected,
          ),
        );
      }
      return;
    }
    if (fragment.type === "variables") {
      try {
        const set = readVariables(value);
        for (const kind of ["variables", "experiments"] as const) {
          for (const name of Object.keys(set[kind]))
            if (Object.hasOwn(result[kind] ?? {}, name))
              throw new Error(text.twice(name));
        }
        if (Object.keys(set.variables).length > 0)
          result.variables = { ...result.variables, ...set.variables };
        if (Object.keys(set.experiments).length > 0)
          result.experiments = { ...result.experiments, ...set.experiments };
      } catch (error) {
        throw new Error(
          text.documentError(
            at,
            error instanceof Error ? error.message : text.expected,
          ),
        );
      }
      return;
    }
    if (typeof fragment.id !== "string" || fragment.id.trim() === "")
      throw new Error(text.documentError(at, text.expected));
    const id = fragment.id;
    if (fragment.type === "workflow") {
      if (Object.hasOwn(result.workflows, id))
        throw new Error(text.documentError(at, text.twice(id)));
      try {
        const draft = applySource(
          { ...blank(), workflow: id },
          { what: "workflow" },
          document.toString(),
        );
        Object.defineProperty(result.workflows, id, {
          value: workflowSpec(draft, true),
          enumerable: true,
        });
      } catch (error) {
        throw new Error(
          text.documentError(
            at,
            error instanceof Error ? error.message : text.expected,
          ),
        );
      }
      return;
    }
    if (fragment.type === "trigger") {
      const definition = (value as { definition?: unknown }).definition;
      if (
        Object.keys(value).some(
          (key) => !["type", "id", "definition"].includes(key),
        ) ||
        !isTriggerDefinitions({ [id]: definition })
      )
        throw new Error(text.documentError(at, text.trigger(id)));
      if (Object.hasOwn(result.triggers, id))
        throw new Error(text.documentError(at, text.twice(id)));
      Object.defineProperty(result.triggers, id, {
        value: definition,
        enumerable: true,
      });
      return;
    }
    throw new Error(text.documentError(at, text.expected));
  });
  return result;
}

// The YAML form of the project prompts, as in a project folder's
// project.yaml, with each text written in place.
export function promptsYAML(project: ProjectPrompts): string {
  return stringify({
    type: "project",
    ...(project.context.length
      ? { context: promptValue(project.context) }
      : {}),
    ...(Object.keys(project.prompts).length
      ? { prompts: project.prompts }
      : {}),
  });
}

export function readPromptsYAML(source: string): ProjectPrompts {
  const document = parseDocument(source, { uniqueKeys: true, stringKeys: true });
  if (document.errors.length) throw document.errors[0];
  return readPrompts(document.toJS({ maxAliasCount: 50 }));
}

function readPrompts(value: unknown): ProjectPrompts {
  if (value === null || typeof value !== "object" || Array.isArray(value))
    throw new Error("type: project");
  const fragment = value as {
    type?: unknown;
    prompts?: unknown;
    context?: unknown;
  };
  if (fragment.type !== "project") throw new Error("type: project");
  for (const key of Object.keys(fragment))
    if (!["type", "prompts", "context"].includes(key)) throw new Error(key);
  const prompts = fragment.prompts ?? {};
  if (typeof prompts !== "object" || Array.isArray(prompts))
    throw new Error("prompts");
  const result = Object.fromEntries(
    Object.entries(prompts as object).map(([name, value]) => {
      if (typeof value !== "string") throw new Error(name);
      return [name, value];
    }),
  );
  const pieces = (
    fragment.context === undefined
      ? []
      : Array.isArray(fragment.context)
        ? fragment.context
        : [fragment.context]
  ) as unknown[];
  const context = pieces.map((piece): PromptPiece => {
    if (promptPiece(piece)) return pieceOf(piece);
    throw new Error("context");
  });
  return { prompts: result, context };
}

const messages = defineMessages({
  en: {
    documentError: (at: number, problem: string) =>
      `Document ${at}: ${problem}`,
    expected:
      "expected type: workflow or type: trigger with an id, type: variables or type: project.",
    twice: (id: string) => `${id} is defined twice.`,
    trigger: (id: string) => `the endpoint ${id} is not valid.`,
  },
  fr: {
    documentError: (at, problem) => `Document ${at} : ${problem}`,
    expected:
      "attendu type: workflow ou type: trigger avec un id, type: variables ou type: project.",
    twice: (id) => `${id} est défini deux fois.`,
    trigger: (id) => `l'endpoint ${id} n'est pas valide.`,
  },
});

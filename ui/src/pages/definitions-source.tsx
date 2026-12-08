// All the definitions shown as one YAML text, one document per workflow,
// endpoint and the variables, as in a definitions folder. A draft's text can be
// edited: saving replaces its definitions with those of the text.
import { readPromptsYAML } from "./definitions-prompts";
import {
  elementDeclarationsValue,
  readElementDeclarations,
} from "./project-elements";
import { piecesOf, promptValue } from "../prompts/pieces";
import { useEffect, useMemo, useState } from "react";
import type { ReactElement } from "react";
import { useLocation, useNavigate } from "@tanstack/react-router";
import { useQueryClient } from "@tanstack/react-query";
import { parseAllDocuments, stringify } from "yaml";
import { getDraft, saveDraft } from "../api/api";
import type { Definitions } from "../api/api";
import { draftErrorMessage, errorMessage } from "../api/errors";
import { Note } from "../parts/note";
import { useIdentityId, usePermissions } from "../shell/permissions";
import { useEditorActions, useLeaveGuard } from "./definitions-actions";
import { DefinitionsBar } from "./definitions-bar";
import { workflowYAML } from "./definitions-diff";
import { rememberDraft } from "./definitions-sync";
import { DefinitionsTabBar } from "./definitions-tabs";
import { isTriggerDefinitions } from "./workflow-contract";
import { applySource } from "./selection-source";
import { workflowSpec } from "./workflow-contract";
import { blank } from "./workflow-draft";
import { useDefinitionsView, versionSearch } from "./definitions-versions";
import type { VersionParam } from "./definitions-versions";
import {
  currentLanguage,
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";
import "./definitions-source.css";

// The YAML documents of definitions: workflows, endpoints, variables, then
// the project prompts.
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
    ...(Object.keys(definitions.variables ?? {}).length > 0
      ? [stringify({ type: "variables", variables: definitions.variables })]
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
  const documents = parseAllDocuments(source, { uniqueKeys: true });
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
    if (fragment.type === "project" || fragment.type === "prompts") {
      try {
        const { elements, ...promptFields } = value as Record<
          string,
          unknown
        >;
        const project = readPromptsYAML(stringify(promptFields));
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
      for (const key of Object.keys(value))
        if (!["type", "variables"].includes(key))
          throw new Error(text.documentError(at, text.unknownField(key)));
      const variables = (value as { variables?: unknown }).variables ?? {};
      if (typeof variables !== "object" || Array.isArray(variables))
        throw new Error(text.documentError(at, text.variables));
      for (const [name, one] of Object.entries(variables as object))
        if (typeof one !== "string")
          throw new Error(text.documentError(at, text.variable(name)));
      for (const name of Object.keys(variables))
        if (Object.hasOwn(result.variables ?? {}, name))
          throw new Error(text.documentError(at, text.twice(name)));
      result.variables = {
        ...result.variables,
        ...(variables as Record<string, string>),
      };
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

export function DefinitionsSource({
  version,
}: {
  version?: VersionParam;
}): ReactElement {
  const text = useMessages(messages);
  const can = usePermissions();
  const me = useIdentityId();
  const view = useDefinitionsView(version);
  const navigate = useNavigate();
  // The page the text was opened from, which Back returns to.
  const from = useLocation({
    select: (location) =>
      (
        location.state as typeof location.state & {
          definitionsFrom?: string;
        }
      ).definitionsFrom,
  });
  const queryClient = useQueryClient();
  // The text being edited, with the draft revision it started from.
  const [edit, setEdit] = useState<{ text: string; etag: string }>();
  const [saving, setSaving] = useState(false);
  const [message, setMessage] = useState<{
    text: string;
    error: boolean;
  }>();

  useEffect(() => {
    if (view.redirect)
      void navigate({
        to: "/definition-source",
        search: {},
        replace: true,
      });
  }, [view.redirect, navigate]);

  const draft = view.choice === "draft" ? view.draft : undefined;
  const editable =
    draft !== undefined && !view.readOnly && !!can("definitions.drafts.update");
  const shownText = useMemo(
    () => (view.shown ? definitionsYAML(view.shown) : ""),
    [view.shown],
  );
  const value = edit?.text ?? shownText;
  const dirty = edit !== undefined && edit.text !== shownText;
  let problem: string | undefined;
  let parsed: Definitions | undefined;
  if (dirty)
    try {
      parsed = readDefinitionsYAML(value);
    } catch (error) {
      problem = error instanceof Error ? error.message : text.expected;
    }

  function reset(): void {
    setEdit(undefined);
    setMessage(undefined);
  }

  async function save(): Promise<boolean> {
    if (!draft || saving || !edit) return false;
    if (!parsed) return false;
    setSaving(true);
    setMessage(undefined);
    try {
      const current = await getDraft(draft.id);
      if (!current.ok) {
        setMessage({ text: errorMessage(current.error), error: true });
        return false;
      }
      if (!current.value) {
        setMessage({ text: text.draftGone, error: true });
        return false;
      }
      if (current.value.etag !== edit.etag) {
        setMessage({ text: text.changedMeanwhile, error: true });
        return false;
      }
      const saved = await saveDraft(draft.id, parsed, current.value.etag);
      if (!saved.ok) {
        setMessage({
          text: draftErrorMessage(saved.error, me),
          error: true,
        });
        return false;
      }
      rememberDraft(queryClient, saved.value);
      setEdit(undefined);
      setMessage({ text: text.saved, error: false });
      return true;
    } finally {
      setSaving(false);
    }
  }

  useEditorActions({
    dirty: editable && dirty,
    saving,
    blocked: problem,
    state: editable && dirty ? text.unsaved : undefined,
    editable,
    save: () => void save(),
    cancel: reset,
  });
  const leaveGuard = useLeaveGuard(editable && dirty, save, reset);

  if (!view.loaded || !view.published)
    return view.error ? (
      <Note error>{view.error}</Note>
    ) : (
      <Note>{text.reading}</Note>
    );

  function go(next: VersionParam | undefined, changes = false): void {
    void navigate(
      changes
        ? {
            to: "/workflows",
            search: { workflow: "", ...versionSearch(next), changes: true },
          }
        : {
            to: "/definition-source",
            search: versionSearch(next),
            state: (state) => ({ ...state, definitionsFrom: from }),
          },
    );
  }

  return (
    <>
      {leaveGuard}
      <DefinitionsBar
        view={{ ...view, published: view.published }}
        setVersion={(next) => go(next)}
        changes={false}
        setChanges={(open) => open && go(version, true)}
        unsaved={dirty}
        reset={reset}
        crumbs={[{ key: "source", label: text.title }]}
        back={() =>
          void (from?.startsWith("/")
            ? navigate({ href: from })
            : navigate({
                to: "/workflows",
                search: { workflow: "", ...versionSearch(version) },
              }))
        }
      />
      <DefinitionsTabBar />
      <section className="definitions-source" aria-label={text.title}>
        <p className="definitions-source__intro">
          {editable ? text.introEdit : text.intro}
        </p>
        {message && (
          <p
            className={message.error ? "draft-bar__failure" : "sub"}
            role={message.error ? "alert" : "status"}
          >
            {message.text}
          </p>
        )}
        <textarea
          aria-label={text.title}
          spellCheck={false}
          readOnly={!editable || saving}
          value={value}
          onChange={(event) =>
            setEdit({
              text: event.target.value,
              etag: edit?.etag ?? draft?.etag ?? "",
            })
          }
        />
        {problem && (
          <p className="ds-field__error" role="alert">
            {problem}
          </p>
        )}
      </section>
    </>
  );
}

const messages = defineMessages({
  en: {
    title: "All as YAML",
    intro:
      "Every workflow, endpoint, the variables and the project prompts of the definitions shown, one YAML document each, as in a definitions folder.",
    introEdit:
      "Every workflow, endpoint, the variables and the project prompts of the draft, one YAML document each. Saving replaces the draft's definitions with those of this text; its assets do not change.",
    reading: "Reading the definitions…",
    unsaved: "Unsaved changes",
    saved: "Draft saved.",
    draftGone: "The draft no longer exists.",
    changedMeanwhile:
      "The draft changed since this text was opened: reload the page, then apply your changes again.",
    documentError: (at: number, problem: string) =>
      `Document ${at}: ${problem}`,
    expected:
      "expected type: workflow or type: trigger with an id, type: variables or type: project.",
    unknownField: (key: string) => `Unknown field ${key}.`,
    variables: "variables must map names to text.",
    variable: (name: string) => `the variable ${name} must be text.`,
    twice: (id: string) => `${id} is defined twice.`,
    trigger: (id: string) => `the endpoint ${id} is not valid.`,
  },
  fr: {
    title: "Tout en YAML",
    intro:
      "Tous les workflows, endpoints, variables et prompts du projet des définitions affichées, un document YAML chacun, comme dans un dossier de définitions.",
    introEdit:
      "Tous les workflows, endpoints, variables et prompts du projet du brouillon, un document YAML chacun. L'enregistrement remplace les définitions du brouillon par celles de ce texte ; ses assets ne changent pas.",
    reading: "Lecture des définitions…",
    unsaved: "Modifications non enregistrées",
    saved: "Brouillon enregistré.",
    draftGone: "Le brouillon n'existe plus.",
    changedMeanwhile:
      "Le brouillon a changé depuis l'ouverture de ce texte : rechargez la page, puis refaites vos modifications.",
    documentError: (at, problem) => `Document ${at} : ${problem}`,
    expected:
      "attendu type: workflow ou type: trigger avec un id, type: variables ou type: project.",
    unknownField: (key) => `Champ inconnu ${key}.`,
    variables: "variables doit associer des noms à du texte.",
    variable: (name) => `la variable ${name} doit être du texte.`,
    twice: (id) => `${id} est défini deux fois.`,
    trigger: (id) => `l'endpoint ${id} n'est pas valide.`,
  },
});

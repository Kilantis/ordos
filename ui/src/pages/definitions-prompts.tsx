import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import type { ReactElement } from "react";
import { useNavigate } from "@tanstack/react-router";
import { parseDocument, stringify } from "yaml";
import { IconButton } from "../../../design-system/src/components/IconButton";
import { Close } from "../../../design-system/src/components/icons";
import type { Definitions } from "../api/api";
import { Note } from "../parts/note";
import { useAllowed } from "../shell/permissions";
import { useEditorActions, useLeaveGuard } from "./definitions-actions";
import { DefinitionsBar } from "./definitions-bar";
import { ConflictPanel } from "./definitions-conflicts";
import {
  conflictAuthor,
  useDraftEditing,
  type EditorHandle,
} from "./definitions-sync";
import { DefinitionsTabs } from "./definitions-tabs";
import { promptPiece } from "./workflow-contract";
import { useDefinitionsView, versionSearch } from "./definitions-versions";
import type { VersionParam } from "./definitions-versions";
import { ReadOnlyContext } from "../parts/read-only";
import { CONTEXT, PromptLibrary } from "../prompts/library";
import { projectUses } from "../prompts/usages";
import {
  pieceOf,
  piecesOf,
  promptFile,
  promptName,
  promptValue,
  type PromptPiece,
} from "../prompts/pieces";
import { ProjectPromptsContext } from "../prompts/project";
import {
  renameProjectPrompt,
  projectRenameConflicts,
} from "../prompts/project-prompts";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import "./definitions-variables.css";

// The prompts and the context of the project, as edited.
interface Project {
  prompts: Record<string, string>;
  context: PromptPiece[];
  // The renames made, in order, which workflows follow on saving.
  renames: [string, string][];
}

// The definitions with these prompts and context, without the fields when
// they are empty.
function withProject(
  definitions: Definitions,
  prompts: Record<string, string>,
  context: PromptPiece[],
): Definitions {
  const { prompts: _prompts, context: _context, ...rest } = definitions;
  return {
    ...rest,
    ...(Object.keys(prompts).length ? { prompts } : {}),
    ...(context.length ? { context: promptValue(context) } : {}),
  };
}

function renameContext(
  context: PromptPiece[],
  name: string,
  next: string,
): PromptPiece[] {
  return context.map((piece) =>
    "prompt" in piece && piece.prompt === name ? { prompt: next } : piece,
  );
}

function projectOf(definitions: Definitions | undefined): Project {
  return {
    prompts: definitions?.prompts ?? {},
    context: piecesOf(definitions?.context),
    renames: [],
  };
}

// The YAML form of the project prompts, as in a definitions folder's
// project.yaml, with each text written in place.
export function promptsYAML(
  project: Pick<Project, "prompts" | "context">,
): string {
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

export function readPromptsYAML(source: string): Omit<Project, "renames"> {
  const document = parseDocument(source, { uniqueKeys: true });
  if (document.errors.length) throw document.errors[0];
  const value = document.toJS({ maxAliasCount: 50 }) as unknown;
  if (value === null || typeof value !== "object" || Array.isArray(value))
    throw new Error("type: project");
  const fragment = value as {
    type?: unknown;
    prompts?: unknown;
    context?: unknown;
  };
  // The type prompts reads as project.
  if (fragment.type !== "project" && fragment.type !== "prompts")
    throw new Error("type: project");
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

// Why the server would refuse a prompt name or two names of one file.
function nameProblems(prompts: Record<string, string>): boolean {
  const files = Object.keys(prompts).map(promptFile);
  return (
    Object.keys(prompts).some((name) => !promptName.test(name)) ||
    new Set(files).size !== files.length
  );
}

// The prompts of the project, which every workflow of the draft or
// version shown reads unless it declares one of the same name, and the
// project context that agent commands inherit by default.
export function DefinitionsPrompts({
  version,
}: {
  version?: VersionParam;
}): ReactElement {
  const text = useMessages(messages);
  const can = useAllowed();
  const view = useDefinitionsView(version);
  const navigate = useNavigate();
  // The project being edited; undefined while the one shown is kept.
  const [edits, setEdits] = useState<Project>();
  const [yamlShown, setYamlShown] = useState(false);
  const [source, setSource] = useState<{ text: string; error: string }>();
  const [saving, setSaving] = useState(false);
  const [message, setMessage] = useState<{
    text: string;
    error: boolean;
  }>();
  const [selected, setSelected] = useState(CONTEXT);

  useEffect(() => {
    if (view.redirect)
      void navigate({
        to: "/definition-prompts",
        search: {},
        replace: true,
      });
  }, [view.redirect, navigate]);

  const draft = view.choice === "draft" ? view.draft : undefined;
  const editable =
    draft !== undefined && !view.readOnly && !!can("save-definitions-draft");
  const upstream = useMemo(
    () =>
      editable && draft
        ? { draft, definitions: draft.definitions, version: view.current }
        : undefined,
    [editable, draft, view.current],
  );
  const editor = useRef<EditorHandle | null>(null);
  const editing = useDraftEditing({
    upstream,
    dirty: edits !== undefined,
    hold: !!source?.error,
    editor,
  });
  // The definitions the edits build on: the draft as last merged.
  const current = editable
    ? (editing.base?.definitions ?? view.shown)
    : view.shown;
  const shown = projectOf(current);
  const project = edits ?? shown;
  const dirty =
    edits !== undefined &&
    JSON.stringify([edits.prompts, edits.context]) !==
      JSON.stringify([shown.prompts, shown.context]);
  const blocked = source?.error
    ? text.invalidYaml
    : nameProblems(project.prompts)
      ? text.fixNames
      : undefined;

  // The merge reads the edits between renders.
  const editsRef = useRef(edits);
  editsRef.current = edits;
  const blockedRef = useRef(blocked);
  blockedRef.current = blocked;
  // The edits applied to base: the renames followed by its workflows, then
  // the prompts and context edited.
  function contents(base: Definitions): Definitions {
    const project = editsRef.current;
    if (project === undefined)
      return withProject(base, base.prompts ?? {}, piecesOf(base.context));
    if (blockedRef.current) throw new Error(blockedRef.current);
    let renamed = base;
    for (const [name, next] of project.renames)
      renamed = renameProjectPrompt(renamed, name, next);
    return withProject(renamed, project.prompts, project.context);
  }
  useLayoutEffect(() => {
    if (!editable) return;
    editor.current = {
      contents,
      show: (next, base) => {
        const after = projectOf(next);
        const before = projectOf(base);
        const same =
          JSON.stringify([after.prompts, after.context]) ===
          JSON.stringify([before.prompts, before.context]);
        // The renames stay, so that the next merge applies them to the
        // workflows of the new base.
        editsRef.current = same
          ? undefined
          : { ...after, renames: editsRef.current?.renames ?? [] };
        setEdits(editsRef.current);
        setSource(undefined);
      },
      normalize: (definitions) =>
        withProject(
          definitions,
          definitions.prompts ?? {},
          piecesOf(definitions.context),
        ),
      save: async () => {
        await save();
      },
    };
    return () => {
      editor.current = null;
    };
  });

  function reset(): void {
    setEdits(undefined);
    setSource(undefined);
    setMessage(undefined);
    editing.restart();
  }

  // A rename that would make a workflow read another prompt of the same name.
  function renameRefusal(project: Project): string | undefined {
    let checked = current;
    if (!checked) return undefined;
    for (const [name, next] of project.renames) {
      const affected = projectRenameConflicts(checked, name, next);
      if (affected.length)
        return text.renameConflict(next, affected.join(", "));
      checked = withProject(
        renameProjectPrompt(checked, name, next),
        {},
        renameContext(piecesOf(checked.context), name, next),
      );
    }
    return undefined;
  }

  // Save the edits, merged with what others saved since; competing changes
  // open the conflict panel.
  async function save(): Promise<boolean> {
    if (!draft || saving || blocked || !edits) return false;
    const refused = renameRefusal(edits);
    if (refused) {
      setMessage({ text: refused, error: true });
      return false;
    }
    setSaving(true);
    setMessage(undefined);
    try {
      const outcome = await editing.save(contents);
      if ("saved" in outcome) {
        setEdits(undefined);
        setSource(undefined);
        if (outcome.merged) setMessage({ text: outcome.merged, error: false });
        return true;
      }
      if ("failed" in outcome)
        setMessage({ text: outcome.failed, error: true });
      return false;
    } finally {
      setSaving(false);
    }
  }

  useEditorActions({
    dirty: editable && (dirty || !!source?.error),
    saving,
    blocked,
    state: editable && dirty ? text.unsaved : undefined,
    editable,
    save: () => void save(),
    cancel: reset,
    yaml: {
      shown: yamlShown,
      available: true,
      show: (next) => {
        if (!next && source?.error) return;
        if (!next) setSource(undefined);
        setYamlShown(next);
      },
    },
  });

  const leaveGuard = useLeaveGuard(
    editable && (dirty || !!source?.error),
    save,
    reset,
  );

  if (!view.loaded || !view.shown)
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
        : { to: "/definition-prompts", search: versionSearch(next) },
    );
  }

  function edit(next: Partial<Project>): void {
    setEdits({ ...project, ...next });
    setMessage(undefined);
  }

  const definitions = current ?? view.shown;
  return (
    <>
      {leaveGuard}
      <DefinitionsBar
        view={view}
        setVersion={(next) => go(next)}
        changes={false}
        setChanges={(open) => open && go(version, true)}
        unsaved={dirty}
        reset={reset}
        conflicts={
          !editable || editing.conflicts.length === 0
            ? undefined
            : {
                count: editing.conflicts.length,
                who: conflictAuthor(editing.conflicts, editing.me),
                open: editing.openPanel,
              }
        }
      />
      <DefinitionsTabs
        tab="prompts"
        version={version}
        view={view}
        shown={current}
      />
      <ConflictPanel editing={editing} />
      <section className="definitions-variables" aria-label={text.prompts}>
        {editable && editing.notice && (
          <div className="definitions-variables__update" role="status">
            <p>{editing.notice}</p>
            <IconButton label={text.dismiss} onClick={editing.dismiss}>
              <Close size={16} />
            </IconButton>
          </div>
        )}
        {message && (
          <p
            className={message.error ? "draft-bar__failure" : "sub"}
            role={message.error ? "alert" : "status"}
          >
            {message.text}
          </p>
        )}
        {yamlShown ? (
          <div className="definitions-variables__yaml">
            <textarea
              aria-label={text.yaml}
              spellCheck={false}
              readOnly={!editable || saving}
              value={source?.text ?? promptsYAML(project)}
              onChange={(event) => {
                const next = event.target.value;
                try {
                  edit(readPromptsYAML(next));
                  setSource({ text: next, error: "" });
                } catch (error) {
                  setSource({
                    text: next,
                    error: error instanceof Error ? error.message : "YAML",
                  });
                }
              }}
            />
            {source?.error && (
              <p className="ds-field__error" role="alert">
                {text.invalidYaml} {source.error}
              </p>
            )}
          </div>
        ) : (
          <ProjectPromptsContext.Provider
            value={{
              prompts: project.prompts,
              context: project.context,
              variables: definitions.variables ?? {},
            }}
          >
            <ReadOnlyContext.Provider value={!editable || saving}>
              <PromptLibrary
                label={text.prompts}
                origin="project"
                own={project.prompts}
                available={project.prompts}
                origins={Object.fromEntries(
                  Object.keys(project.prompts).map((name) => [
                    name,
                    "project" as const,
                  ]),
                )}
                directory="prompts/"
                selected={selected}
                select={setSelected}
                context={{
                  title: text.context,
                  hint: text.contextHint,
                  pieces: project.context,
                  set: (context) => edit({ context }),
                  notes: (
                    <ContextExceptions workflows={definitions.workflows} />
                  ),
                }}
                uses={(name) =>
                  projectUses(
                    definitions.workflows,
                    project.context,
                    name,
                    definitions.variables,
                  )
                }
                openUse={(use) =>
                  use.workflow === undefined
                    ? setSelected(CONTEXT)
                    : void navigate({
                        to: "/workflows",
                        search: {
                          workflow: use.workflow,
                          ...versionSearch(version),
                        },
                      })
                }
                change={(prompts) => edit({ prompts })}
                nameProblem={(name, next) =>
                  name === undefined
                    ? undefined
                    : renameRefusal({
                        ...project,
                        renames: [...project.renames, [name, next]],
                      })
                }
                rename={(name, next) =>
                  edit({
                    prompts: Object.fromEntries(
                      Object.entries(project.prompts).map(([key, body]) => [
                        key === name ? next : key,
                        body,
                      ]),
                    ),
                    context: renameContext(project.context, name, next),
                    renames: [...project.renames, [name, next]],
                  })
                }
              />
            </ReadOnlyContext.Provider>
          </ProjectPromptsContext.Provider>
        )}
      </section>
    </>
  );
}

// The workflows, steps and jobs that do not keep the inherited context, so
// that their agents do not receive the project's.
function ContextExceptions({
  workflows,
}: {
  workflows: Definitions["workflows"];
}): ReactElement | null {
  const text = useMessages(messages);
  const places: string[] = [];
  for (const [id, spec] of Object.entries(workflows)) {
    const name = spec.name || id;
    if (spec.inheritContext === false) places.push(text.wholeWorkflow(name));
    for (const step of spec.steps ?? [])
      if (step.inheritContext === false)
        places.push(text.stepOf(step.name, name));
    for (const [job, declared] of Object.entries(spec.jobs ?? {}))
      if (declared.inheritContext === false) places.push(text.jobOf(job, name));
  }
  if (!places.length) return null;
  return (
    <p className="prompt-library__exceptions">
      {text.notReceivedBy(places.join(", "))}
    </p>
  );
}

const messages = defineMessages({
  en: {
    reading: "Reading the definitions…",
    renameConflict: (name: string, workflows: string) =>
      `Renaming to ${name} would change which prompt is used in ${workflows}. Choose another name or adjust the prompts of these workflows first.`,
    prompts: "Project prompts",
    context: "Project context",
    contextHint:
      "Every agent command of every workflow receives this context before its own prompt, unless a workflow, step or job does not keep the inherited context.",
    yaml: "YAML of the project prompts",
    notReceivedBy: (places: string) =>
      `Not received by: ${places}, which do not keep the inherited context.`,
    wholeWorkflow: (name: string) => `the workflow ${name}`,
    stepOf: (step: string, workflow: string) => `step ${step} (${workflow})`,
    jobOf: (job: string, workflow: string) => `job ${job} (${workflow})`,
    invalidYaml: "Invalid YAML:",
    fixNames: "Correct the prompt names first.",
    unsaved: "Unsaved changes",
    dismiss: "Dismiss this message",
  },
  fr: {
    reading: "Lecture des définitions…",
    renameConflict: (name, workflows) =>
      `Renommer en ${name} changerait le prompt utilisé dans ${workflows}. Choisissez un autre nom ou adaptez d'abord les prompts de ces workflows.`,
    prompts: "Prompts du projet",
    context: "Contexte du projet",
    contextHint:
      "Chaque commande d'agent de chaque workflow reçoit ce contexte avant son propre prompt, sauf si un workflow, une étape ou un job ne garde pas le contexte hérité.",
    yaml: "YAML des prompts du projet",
    notReceivedBy: (places) =>
      `Ne le reçoivent pas : ${places}, qui ne gardent pas le contexte hérité.`,
    wholeWorkflow: (name) => `le workflow ${name}`,
    stepOf: (step, workflow) => `étape ${step} (${workflow})`,
    jobOf: (job, workflow) => `job ${job} (${workflow})`,
    invalidYaml: "YAML invalide :",
    fixNames: "Corrigez d'abord les noms des prompts.",
    unsaved: "Modifications non enregistrées",
    dismiss: "Masquer ce message",
  },
});

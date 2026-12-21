import { PromptLinksContext } from "../prompts/agent-context";
import { CONTEXT } from "../prompts/library";
import { WorkflowPrompts } from "./workflow-prompts";
import { ProjectPromptsContext } from "../prompts/project";
import { piecesOf } from "../prompts/pieces";
import { ReadOnlyContext } from "../parts/read-only";
import {
  ConfirmDialog,
  Dialog,
} from "../../../design-system/src/components/Dialog";
import { Menu } from "../../../design-system/src/components/Menu";
import { Button } from "../../../design-system/src/components/Button";
import { Picker } from "../../../design-system/src/components/Picker";
import { removeUnreferencedJobs } from "./workflow-draft";
import { fromWorkflow, workflowSpec } from "./workflow-contract";

import { type TriggerDefinitions } from "./hook-triggers";
import {
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import type { ReactElement, RefObject } from "react";
import { useNavigate } from "@tanstack/react-router";
import type { Definitions, TriggerSubscription } from "../api/api";
import { PageActions } from "../shell/actions";
import { useAllowed } from "../shell/permissions";
import { Note } from "../parts/note";
import { Text } from "../parts/field";
import { DefinitionId } from "../parts/definition-label";
import { copyId, copyName, idFixedText, idProblem } from "./definition-names";
import { WorkflowSettings } from "./designer";
import { blank, emptyStep } from "./workflow-draft";
import type { WorkflowDraft } from "./workflow-draft";
import { jobSelection, SelectionSource } from "./selection-source";
import type { FileSelection } from "./selection-source";
import { StepBoard } from "./workflow-steps";
import { StepPanel } from "./workflow-step-panel";
import { JobsPanel } from "./workflow-jobs";
import {
  Preview,
  usePreviewFits,
} from "../../../design-system/src/components/Preview";
import { ChangeBadge, DefinitionsBar } from "./definitions-bar";
import { useEditorActions, useLeaveGuard } from "./definitions-actions";
import { WorkflowInfo } from "./workflow-info";
import { Studio } from "../studio/studio";
import type { StudioPick } from "../studio/studio";
import { DefinitionsTabBar, DefinitionsTabs } from "./definitions-tabs";
import { DefinitionsChanges } from "./definitions-changes";
import { ConflictPanel } from "./definitions-conflicts";
import {
  changeOf,
  definitionChanges,
  sameDefinition,
  withPublishedWorkflow,
  withWorkflowCopy,
  withoutWorkflow,
} from "./definitions-draft";
import type { Change } from "./definitions-draft";
import {
  alsoEditingWorkflow,
  openWorkflow,
  openWorkflows,
  showing,
  useDraftPresence,
} from "./definitions-presence";
import { conflictAuthor, useDraftEditing } from "./definitions-sync";
import type { EditorHandle, SaveOutcome } from "./definitions-sync";
import { useDefinitionsView, versionSearch } from "./definitions-versions";
import type { VersionParam } from "./definitions-versions";
import { IconButton } from "../../../design-system/src/components/IconButton";
import { Close } from "../../../design-system/src/components/icons";
import {
  currentLanguage,
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";
import "./workflows.css";

// Edit the selected draft or view a published version.
// `changes` opens the comparison with the published definitions.
export function Workflows({
  workflow,
  version,
  changes: comparing = false,
}: {
  workflow: string;
  version?: VersionParam;
  changes?: boolean;
}): ReactElement {
  const text = useMessages(messages);
  const can = useAllowed();
  const view = useDefinitionsView(version);
  const navigate = useNavigate();
  const [generation, setGeneration] = useState(0);
  // Workflows created on this page and not saved yet.
  const [local, setLocal] = useState<Record<string, WorkflowDraft>>({});
  const [unsaved, setUnsaved] = useState(false);
  // The step shown in place of the diagram, which the trail shows and Back
  // closes; a step beside the diagram closes with its panel.
  const [step, setStep] = useState<{ label: string; close: () => void }>();
  // The open workflow's YAML needs correction: merges wait.
  const [held, setHeld] = useState(false);
  const [removal, setRemoval] = useState<string>();
  // The workflow the copy dialog copies.
  const [copying, setCopying] = useState<string>();
  const [changing, setChanging] = useState(false);
  const [notice, setNotice] = useState<{
    at: string;
    text: string;
    error: boolean;
  }>();
  const readOnly = view.readOnly || can("save-definitions-draft") !== true;
  const editor = useRef<EditorHandle | null>(null);
  const upstream = useMemo(
    () =>
      view.loaded && !readOnly && view.draft
        ? {
            draft: view.draft,
            definitions: view.draft.definitions,
            version: view.current,
          }
        : undefined,
    [view.loaded, readOnly, view.draft, view.current],
  );
  const editing = useDraftEditing({
    upstream,
    dirty: unsaved,
    hold: held,
    editor,
  });
  // The draft view shows the server state the edits build on.
  const adopted = readOnly ? undefined : editing.base;
  const draft = adopted ? adopted.draft : view.draft;
  const publishedDefinitions = view.published;
  const editable =
    adopted?.definitions ?? view.draft?.definitions ?? publishedDefinitions;
  const shown = readOnly ? view.shown : editable;
  const colleagues = useDraftPresence(
    !view.loaded || readOnly
      ? undefined
      : workflow !== "" &&
          editable &&
          Object.hasOwn(editable.workflows, workflow)
        ? openWorkflow(workflow)
        : openWorkflows,
    view.draft?.id,
  );
  const changes = useMemo(
    () =>
      publishedDefinitions && editable
        ? definitionChanges(publishedDefinitions, editable)
        : undefined,
    [publishedDefinitions, editable],
  );
  const removedHere =
    !readOnly &&
    !!changes &&
    changeOf(changes, "workflows", workflow) === "removed";
  const spec =
    removedHere && publishedDefinitions
      ? publishedDefinitions.workflows[workflow]
      : shown && Object.hasOwn(shown.workflows, workflow)
        ? shown.workflows[workflow]
        : undefined;
  // Decode once per server answer so command IDs stay stable between renders.
  const opened = useMemo(():
    | { draft: WorkflowDraft; error?: undefined }
    | { draft?: undefined; error: string }
    | undefined => {
    if (workflow === "") return undefined;
    if (!readOnly && Object.hasOwn(local, workflow))
      return { draft: local[workflow] };
    if (!readOnly && workflow === "new" && spec === undefined)
      return { draft: blank() };
    if (spec === undefined) return undefined;
    try {
      return { draft: fromWorkflow(spec, { ...blank(), workflow }) };
    } catch (error) {
      return {
        error: error instanceof Error ? error.message : text.unreadable,
      };
    }
  }, [workflow, readOnly, local, spec, text]);

  // A notice belongs to the page that reported it.
  const here = `${JSON.stringify(version ?? "current")}:${workflow}`;
  const dismissUpdate = editing.dismiss;
  useEffect(() => {
    setNotice((shown) => (shown?.at === here ? shown : undefined));
    dismissUpdate();
    // Only a change of page dismisses the update.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [here]);

  // A draft that no longer exists leaves the page on the current version.
  useEffect(() => {
    if (view.redirect)
      void navigate({
        to: "/workflows",
        search: { workflow, ...(comparing ? { changes: true } : {}) },
        replace: true,
        ignoreBlocker: true,
      });
  }, [view.redirect, workflow, comparing, navigate]);

  // `version: "current"` shows the current published version.
  function go(
    next: {
      workflow?: string;
      version?: VersionParam | "current";
      changes?: boolean;
    },
    options: { replace?: boolean; ignoreBlocker?: boolean } = {},
  ): Promise<void> {
    const target =
      next.version === undefined
        ? version
        : next.version === "current"
          ? undefined
          : next.version;
    return navigate({
      to: "/workflows",
      search: {
        workflow: next.workflow ?? workflow,
        ...versionSearch(target),
        ...((next.changes ?? comparing) ? { changes: true } : {}),
      },
      ...options,
    });
  }
  function createWorkflow() {
    const id = `draft-${crypto.randomUUID()}`;
    setLocal((all) => ({ ...all, [id]: blank() }));
    void go({ workflow: id });
  }
  if (!view.loaded)
    return view.error ? (
      <Note error>{view.error}</Note>
    ) : (
      <Note>{text.reading}</Note>
    );
  // Without a published baseline, keep existing IDs fixed and omit change badges.
  const current = (editable ?? view.shown)!;
  const before = view.published ?? current;
  const canChange = !readOnly && !!can("save-definitions-draft");
  // The number of the published version shown, when known.
  const shownNumber =
    typeof view.choice === "number" ? view.choice : view.version?.version;

  function reset(): void {
    setLocal({});
    setUnsaved(false);
    setNotice(undefined);
    setGeneration((n) => n + 1);
    editing.restart();
  }
  const bar = (
    <>
      <DefinitionsBar
        view={{ ...view, draft }}
        setVersion={(next) => void go({ version: next ?? "current" })}
        changes={comparing}
        setChanges={(open) => void go({ changes: open })}
        unsaved={unsaved}
        reset={reset}
        crumbs={
          comparing
            ? [{ key: "compare", label: text.compare }]
            : workflow === ""
              ? []
              : [
                  {
                    key: "workflows",
                    label: text.workflowsCrumb,
                    onClick: () => void go({ workflow: "" }),
                  },
                  {
                    key: "workflow",
                    label:
                      shown &&
                      (nameIn(shown, workflow) || nameIn(current, workflow))
                        ? nameIn(shown, workflow) || nameIn(current, workflow)
                        : workflow === "new" || workflow.startsWith("draft-")
                          ? text.newWorkflow
                          : workflow,
                    onClick: step?.close,
                  },
                  ...(step ? [{ key: "step", label: step.label }] : []),
                ]
        }
        back={comparing ? () => void go({ changes: false }) : undefined}
        colleagues={readOnly ? [] : colleagues}
        conflicts={
          readOnly || editing.conflicts.length === 0
            ? undefined
            : {
                count: editing.conflicts.length,
                who: conflictAuthor(editing.conflicts, editing.me),
                open: editing.openPanel,
              }
        }
      />
      {!comparing &&
        (workflow === "" ? (
          <DefinitionsTabs
            tab="workflows"
            version={version}
            view={view}
            shown={shown}
          />
        ) : (
          <DefinitionsTabBar flush />
        ))}
    </>
  );
  if (comparing)
    return (
      <>
        {bar}
        <DefinitionsChanges view={view} />
      </>
    );
  if (shown === undefined)
    return (
      <>
        {bar}
        <div className="wl">
          {view.error ? (
            <Note error>{view.error}</Note>
          ) : (
            <Note>{text.reading}</Note>
          )}
        </div>
      </>
    );
  const hooks: TriggerDefinitions = shown.triggers;
  function save(edited: WorkflowDraft): Promise<SaveOutcome> {
    return editing.save((definitions) =>
      withWorkflow(definitions, workflow, edited),
    );
  }
  function requestRemoval(id: string): void {
    setNotice(undefined);
    try {
      withoutWorkflow(current, id);
      setRemoval(id);
    } catch (error) {
      setNotice({
        at: here,
        text: error instanceof Error ? error.message : text.changeFailed,
        error: true,
      });
    }
  }
  // Write a removal or restoration, merged with what others saved since;
  // `at` is the page that reports it.
  async function change(
    contents: (definitions: Definitions) => Definitions,
    done: string,
    at = here,
  ): Promise<boolean> {
    if (changing) return false;
    setChanging(true);
    setNotice(undefined);
    try {
      const outcome = await editing.apply(contents);
      if ("saved" in outcome) {
        setNotice({
          at,
          text: outcome.merged ? `${outcome.merged} ${done}` : done,
          error: false,
        });
        return true;
      }
      setNotice({
        at: here,
        text: "failed" in outcome ? outcome.failed : text.changeFailed,
        error: true,
      });
      return false;
    } finally {
      setChanging(false);
    }
  }
  // A workflow that was never published leaves its page once removed; a
  // published one stays readable until the draft is published.
  async function remove(id: string): Promise<void> {
    const neverPublished = !Object.hasOwn(before.workflows, id);
    const leave = neverPublished && workflow === id;
    const removed = await change(
      (definitions) => withoutWorkflow(definitions, id),
      neverPublished ? text.removedNew(titleOf(id)) : text.removed(titleOf(id)),
      leave ? `${JSON.stringify(version ?? "current")}:` : here,
    );
    setRemoval(undefined);
    if (removed && leave) await go({ workflow: "" }, { ignoreBlocker: true });
  }
  function restore(id: string): void {
    void change(
      (definitions) => withPublishedWorkflow(definitions, before, id),
      text.restored(titleOf(id)),
    );
  }
  // Copy a workflow of the draft under a new ID, then open the copy.
  async function duplicate(source: string, id: string): Promise<void> {
    const copied = await change(
      (definitions) =>
        withWorkflowCopy(
          definitions,
          source,
          id,
          copyName(source, nameIn(definitions, source)),
        ),
      text.copied(id),
      `${JSON.stringify(version ?? "current")}:${id}`,
    );
    setCopying(undefined);
    if (copied) await go({ workflow: id });
  }

  // A workflow's name where it has one, otherwise its ID.
  const titleOf = (id: string): string =>
    nameIn(shown, id) || nameIn(current, id) || nameIn(before, id) || id;

  const entries =
    readOnly || !changes
      ? Object.entries(shown.workflows).map(([id, value]) => ({
          id,
          name: value.name,
          description: value.description,
          change: undefined as Change | undefined,
          editors: [] as string[],
        }))
      : [
          ...Object.entries(current.workflows),
          ...changes.workflows.removed.map(
            (id) => [id, before.workflows[id]] as const,
          ),
        ].map(([id, value]) => ({
          id,
          name: value.name,
          description: value.description,
          change: changeOf(changes, "workflows", id),
          editors: showing(colleagues, openWorkflow(id)),
        }));
  entries.sort(
    (a, b) =>
      (a.name || a.id).localeCompare(b.name || b.id) ||
      (a.id < b.id ? -1 : a.id > b.id ? 1 : 0),
  );
  const inDraft = Object.hasOwn(current.workflows, workflow);
  return (
    <>
      {bar}
      <ConflictPanel editing={editing} />
      <div className="wl">
        <ConfirmDialog
          open={removal !== undefined}
          title={text.removeTitle(
            removal === undefined ? "" : titleOf(removal),
          )}
          description={
            removal !== undefined && Object.hasOwn(before.workflows, removal)
              ? text.removeDescription(titleOf(removal))
              : text.removeNewDescription(
                  removal === undefined ? "" : titleOf(removal),
                )
          }
          confirmLabel={text.remove}
          cancelLabel={text.keepWorkflow}
          tone="danger"
          busy={changing}
          onCancel={() => setRemoval(undefined)}
          onConfirm={() => {
            if (removal !== undefined) void remove(removal);
          }}
        />
        <CopyDialog
          key={copying}
          source={copying}
          title={copying === undefined ? "" : titleOf(copying)}
          subscribed={
            copying !== undefined &&
            Object.hasOwn(current.workflows, copying) &&
            (current.workflows[copying].triggers?.length ?? 0) > 0
          }
          taken={(id) => Object.hasOwn(current.workflows, id)}
          busy={changing}
          cancel={() => setCopying(undefined)}
          confirm={(id) => {
            if (copying !== undefined) void duplicate(copying, id);
          }}
        />
        {!readOnly && editing.notice && (
          <div className="wl-notice wl-notice--update" role="status">
            <p>{editing.notice}</p>
            <IconButton label={text.dismiss} onClick={editing.dismiss}>
              <Close size={16} />
            </IconButton>
          </div>
        )}
        {notice && notice.at === here && (
          <p
            className={
              notice.error ? "wl-notice wl-notice--error" : "wl-notice"
            }
            role={notice.error ? "alert" : "status"}
          >
            {notice.text}
          </p>
        )}
        {workflow === "" ? (
          <Directory
            workflows={entries}
            open={(id) => void go({ workflow: id })}
            create={readOnly ? undefined : createWorkflow}
            remove={canChange ? requestRemoval : undefined}
            restore={canChange ? restore : undefined}
            duplicate={canChange ? setCopying : undefined}
            busy={changing}
          />
        ) : opened?.draft !== undefined ? (
          <ProjectPromptsContext.Provider
            value={{
              prompts: shown.prompts ?? {},
              context: piecesOf(shown.context),
            }}
          >
            <Project
              key={`${workflow}:${JSON.stringify(version ?? "current")}:${removedHere}:${generation}`}
              openProjectPrompts={() =>
                void navigate({
                  to: "/definition-prompts",
                  search: versionSearch(version),
                })
              }
              original={workflow}
              fixed={
                readOnly ||
                removedHere ||
                Object.hasOwn(before.workflows, workflow)
              }
              taken={(id) =>
                id !== workflow && Object.hasOwn(current.workflows, id)
              }
              handle={readOnly || removedHere ? undefined : editor}
              reportHeld={setHeld}
              editors={
                readOnly ? [] : showing(colleagues, openWorkflow(workflow))
              }
              hooks={hooks}
              workflows={Object.fromEntries(
                Object.entries(shown.workflows).map(([id, spec]) => [
                  id,
                  (spec.steps ?? []).map((step) => step.name),
                ]),
              )}
              initial={opened.draft}
              readOnly={
                readOnly
                  ? view.choice === "draft"
                    ? text.noEditPermission
                    : text.readOnlyState(shownNumber)
                  : removedHere
                    ? text.removedState
                    : undefined
              }
              change={
                readOnly || !changes
                  ? undefined
                  : changeOf(changes, "workflows", workflow)
              }
              reportUnsaved={setUnsaved}
              reportStep={setStep}
              save={save}
              settled={(edited) => {
                if (!edited.workflow || edited.workflow === workflow) return;
                const previous = workflow;
                void go(
                  { workflow: edited.workflow },
                  { replace: true, ignoreBlocker: true },
                ).then(() =>
                  setLocal((all) => {
                    const next = { ...all };
                    delete next[previous];
                    return next;
                  }),
                );
              }}
              requestRemoval={
                canChange && inDraft
                  ? () => requestRemoval(workflow)
                  : undefined
              }
              duplicate={
                canChange && inDraft ? () => setCopying(workflow) : undefined
              }
              restore={
                canChange && removedHere ? () => restore(workflow) : undefined
              }
              busy={changing}
            />
          </ProjectPromptsContext.Provider>
        ) : (
          <div className="wl-unavailable">
            <Note error={!!opened?.error}>
              {opened?.error ??
                (readOnly ? text.notInVersion(shownNumber) : text.unavailable)}
            </Note>
            <Button variant="quiet" onClick={() => void go({ workflow: "" })}>
              {text.allWorkflows}
            </Button>
          </div>
        )}
      </div>
    </>
  );
}

// The definitions with the edited workflow, saved under its name: `original`
// is the ID it was opened with.
function withWorkflow(
  definitions: Definitions,
  original: string,
  edited: WorkflowDraft,
): Definitions {
  const name = edited.workflow || original;
  const workflows = { ...definitions.workflows };
  if (name !== original) {
    if (Object.hasOwn(workflows, name))
      throw new Error(messages[currentLanguage()].uniqueNames);
    delete workflows[original];
  }
  workflows[name] = workflowSpec(edited, true);
  return { ...definitions, workflows };
}

// The named workflows as the editor writes them back, so that opening and
// saving a workflow is no change for the merge.
function editorForm(definitions: Definitions, ids: string[]): Definitions {
  const workflows = { ...definitions.workflows };
  for (const id of ids) {
    if (!id || !Object.hasOwn(workflows, id)) continue;
    try {
      workflows[id] = workflowSpec(
        fromWorkflow(workflows[id], { ...blank(), workflow: id }),
        true,
      );
    } catch {
      // A definition the editor cannot read is merged as stored.
    }
  }
  return { ...definitions, workflows };
}

// The step shown in a workflow whose steps may have moved: the step of the
// same name, else the same place while it exists.
function followStep(
  at: number | undefined,
  before: WorkflowDraft,
  after: WorkflowDraft,
): number | undefined {
  if (at === undefined) return undefined;
  const name = before.steps[at]?.name;
  const found = name ? after.steps.findIndex((step) => step.name === name) : -1;
  if (found >= 0) return found;
  return at < after.steps.length ? at : undefined;
}

// The studio's choice in a workflow whose steps may have moved.
function followPick(
  pick: StudioPick,
  before: WorkflowDraft,
  after: WorkflowDraft,
): StudioPick {
  if (pick?.kind === "step") {
    const at = followStep(pick.at, before, after);
    return at === undefined ? undefined : { kind: "step", at };
  }
  if (pick?.kind === "job" && pick.at !== undefined)
    return { ...pick, at: followStep(pick.at, before, after) };
  return pick;
}

// Whether this browser opens workflows in the studio.
const studioKey = "ordos.workflow-editor";
function studioChosen(): boolean {
  try {
    return window.localStorage.getItem(studioKey) === "studio";
  } catch {
    return false;
  }
}
function chooseStudio(chosen: boolean): void {
  try {
    if (chosen) window.localStorage.setItem(studioKey, "studio");
    else window.localStorage.removeItem(studioKey);
  } catch {
    // The choice then lasts until the page is left.
  }
}

// The name of a new step that no step of the workflow uses.
function nextStepName(draft: WorkflowDraft): string {
  const names = new Set(draft.steps.map((step) => step.name));
  let index = 1;
  while (names.has(`step-${index}`)) index++;
  return `step-${index}`;
}

type WorkflowView = "schema" | "jobs" | "prompts" | "triggers";

// One workflow, read in its draft or a published version. `readOnly` says why
// it cannot be edited; `change` is its state in the draft. An editable
// workflow registers in `handle` for the merge with others' changes.
function Project({
  original,
  fixed,
  taken,
  handle,
  reportHeld,
  editors,
  hooks,
  workflows,
  initial,
  readOnly,
  change: state,
  reportUnsaved,
  reportStep,
  save,
  settled,
  requestRemoval,
  restore,
  duplicate,
  busy,
  openProjectPrompts,
}: {
  // Opens the project prompts of the definitions shown.
  openProjectPrompts: () => void;
  original: string;
  // The ID was published: it can no longer change.
  fixed: boolean;
  // Another workflow of the draft has this ID.
  taken: (id: string) => boolean;
  handle?: RefObject<EditorHandle | null>;
  reportHeld: (held: boolean) => void;
  // Other identities that have this workflow open.
  editors: string[];
  hooks: TriggerDefinitions;
  // The other workflows of the definitions shown, with their step names.
  workflows: Record<string, string[]>;
  initial: WorkflowDraft;
  readOnly?: string;
  change?: Change;
  reportUnsaved: (unsaved: boolean) => void;
  // The step shown in place of the diagram, and how to close it.
  reportStep: (step?: { label: string; close: () => void }) => void;
  save: (draft: WorkflowDraft) => Promise<SaveOutcome>;
  settled: (draft: WorkflowDraft) => void;
  requestRemoval?: () => void;
  restore?: () => void;
  duplicate?: () => void;
  busy: boolean;
}) {
  const text = useMessages(messages);
  const [draft, setDraft] = useState(initial),
    [baseline, setBaseline] = useState(JSON.stringify(initial));
  // The draft shown, for the merge, which reads it between renders.
  const draftRef = useRef(draft);
  draftRef.current = draft;
  const [view, setView] = useState<WorkflowView>("schema");
  // The prompt chosen in the Prompts view, the context by default.
  const [promptChosen, choosePrompt] = useState(CONTEXT);
  // The step whose panel is open, by index.
  const [openStep, setOpenStep] = useState<number>();
  const openStepRef = useRef(openStep);
  openStepRef.current = openStep;
  // The job shown in the Jobs view, and the step it was opened from.
  const [jobName, setJobName] = useState<string>();
  const [jobStep, setJobStep] = useState<number>();
  // The studio replaces the diagram and the jobs views when chosen.
  const [studio, setStudio] = useState(studioChosen);
  const [studioPick, setStudioPick] = useState<StudioPick>();
  const studioPickRef = useRef(studioPick);
  studioPickRef.current = studioPick;
  // A read-only workflow follows the definitions shown.
  useEffect(() => {
    if (!readOnly) return;
    setDraft(initial);
    setBaseline(JSON.stringify(initial));
  }, [initial, readOnly]);

  // A draft's workflow opens editable; a published version's reads only.
  const mode = readOnly ? "view" : "edit";
  const [yamlOpen, setYamlOpen] = useState(false);
  const [saving, setSaving] = useState(false);
  const [sourceBuffers, setSourceBuffers] = useState<
    Record<string, { text: string; error: string }>
  >({});
  const sourceDirty = Object.keys(sourceBuffers).length > 0;
  const canEdit = mode === "edit" && !sourceDirty && !saving;
  // The YAML shown is that of the view: the step whose panel is open, the job
  // chosen, the prompts or the triggers, otherwise the whole workflow.
  const selection =
    studio && (view === "schema" || view === "jobs")
      ? yamlSelection(
          draft,
          studioPick?.kind === "job" ? "jobs" : "schema",
          studioPick?.kind === "step" ? studioPick.at : undefined,
          studioPick?.kind === "job" ? studioPick.name : undefined,
          studioPick?.kind === "job" ? studioPick.at : undefined,
          text,
        )
      : yamlSelection(draft, view, openStep, jobName, jobStep, text);
  const sourceKey = JSON.stringify(selection.selected);
  const panel = usePreviewFits({ minListWidth: 520, minPanelWidth: 380 });

  const [notice, setNotice] = useState("");
  const dirty = JSON.stringify(draft) !== baseline;
  // Why the ID typed for a workflow never published cannot be saved; shown
  // once typed, or after an attempt to save without one.
  const idTrouble = fixed
    ? undefined
    : idProblem(draft.workflow, taken(draft.workflow));
  const [triedSaving, setTriedSaving] = useState(false);
  const title = draft.name?.trim() || draft.workflow || text.newWorkflow;
  function cancel(): void {
    const stored = JSON.parse(baseline) as WorkflowDraft;
    setDraft(stored);
    setBaseline(JSON.stringify(stored));
    setSourceBuffers({});
    setOpenStep(followStep(openStepRef.current, draftRef.current, stored));
    setNotice(text.changesDiscarded);
  }

  useEffect(
    () => reportUnsaved(dirty || sourceDirty),
    [dirty, sourceDirty, reportUnsaved],
  );
  useEffect(() => () => reportUnsaved(false), [reportUnsaved]);
  useEffect(() => reportHeld(sourceDirty), [sourceDirty, reportHeld]);
  useEffect(() => () => reportHeld(false), [reportHeld]);

  // Show merged contents; `base` is the saved state they build on.
  function show(contents: Definitions, base: Definitions): void {
    const current = draftRef.current;
    const name = current.workflow || original;
    if (!Object.hasOwn(contents.workflows, name)) return;
    try {
      const next = fromWorkflow(contents.workflows[name], current);
      const savedName = Object.hasOwn(base.workflows, original)
        ? original
        : name;
      if (Object.hasOwn(base.workflows, savedName))
        setBaseline(
          JSON.stringify(
            fromWorkflow(base.workflows[savedName], {
              ...current,
              workflow: savedName,
            }),
          ),
        );
      draftRef.current = next;
      setDraft(next);
      setOpenStep(followStep(openStepRef.current, current, next));
      // A message about the previous contents no longer applies.
      setNotice("");
    } catch {
      // Contents the editor cannot read stay unshown; saving still merges.
    }
  }
  useLayoutEffect(() => {
    if (!handle || readOnly) return;
    handle.current = {
      contents: (base) => withWorkflow(base, original, draftRef.current),
      show,
      normalize: (definitions) =>
        editorForm(definitions, [original, draftRef.current.workflow]),
      save: async () => {
        await saveDraft();
      },
    };
    return () => {
      handle.current = null;
    };
  });

  // The section bar saves or cancels these edits, the tab bar shows the YAML.
  useEditorActions({
    dirty: !readOnly && (dirty || sourceDirty),
    saving,
    blocked: sourceDirty ? text.sourceInvalid : undefined,
    state: !readOnly && (dirty || sourceDirty) ? text.unsaved : undefined,
    editable: !readOnly,
    save: () => {
      if (!readOnly) void saveDraft();
    },
    cancel: () => {
      if (!readOnly) cancel();
    },
  });

  // A change from the forms: a job no step uses any more leaves the workflow.
  function change(what: Partial<WorkflowDraft>): boolean {
    if (!canEdit) return false;
    setDraft((old) => removeUnreferencedJobs(old, { ...old, ...what }));
    return true;
  }
  // A change from the step panel or the jobs, written as it is.
  function replace(next: WorkflowDraft): void {
    if (!canEdit) return;
    setOpenStep(followStep(openStepRef.current, draftRef.current, next));
    setJobStep(followStep(jobStep, draftRef.current, next));
    setStudioPick(followPick(studioPickRef.current, draftRef.current, next));
    setDraft(next);
  }
  function addStep(): void {
    if (!canEdit) return;
    const steps = [
      ...draft.steps,
      { ...emptyStep(nextStepName(draft)), jobs: [] },
    ];
    setDraft({ ...draft, steps });
    if (studio) setStudioPick({ kind: "step", at: steps.length - 1 });
    else setOpenStep(steps.length - 1);
  }
  function openJob(name: string, at?: number): void {
    if (studio) {
      setStudioPick({ kind: "job", name, at });
      setView("schema");
      return;
    }
    setJobName(name);
    setJobStep(at);
    setOpenStep(undefined);
    setView("jobs");
  }
  async function saveDraft(): Promise<boolean> {
    if (saving || sourceDirty) return false;
    if (idTrouble) {
      setTriedSaving(true);
      setNotice(idTrouble);
      return false;
    }
    setNotice("");
    setSaving(true);
    const sent = draftRef.current;
    try {
      const outcome = await save(sent);
      if ("saved" in outcome) {
        // The workflow as stored: with the changes of others a merge
        // brought, and in the server's form, such as 45m0s for 45m.
        const name = sent.workflow || original;
        const stored = outcome.saved.definitions.workflows;
        let shown = sent;
        if (
          Object.hasOwn(stored, name) &&
          !sameDefinition(stored[name], workflowSpec(sent, true))
        ) {
          shown = fromWorkflow(stored[name], sent);
          draftRef.current = shown;
          setDraft(shown);
        }
        setBaseline(JSON.stringify(shown));
        setNotice(
          outcome.merged
            ? `${outcome.merged} ${text.draftSaved}`
            : text.draftSaved,
        );
        settled(sent);
        return true;
      }
      if ("failed" in outcome) setNotice(outcome.failed);
      return false;
    } catch (error) {
      setNotice(error instanceof Error ? error.message : text.saveFailed);
      return false;
    } finally {
      setSaving(false);
    }
  }
  const leaveGuard = useLeaveGuard(dirty || sourceDirty, saveDraft, () =>
    setSourceBuffers({}),
  );

  const stepPanel =
    view === "schema" &&
    !studio &&
    !yamlOpen &&
    openStep !== undefined &&
    draft.steps[openStep] !== undefined ? (
      <StepPanel
        draft={draft}
        at={openStep}
        editable={canEdit}
        write={replace}
        workflows={Object.fromEntries(
          Object.entries(workflows).filter(([id]) => id !== draft.workflow),
        )}
        hooks={hooks}
        openJob={openJob}
        closed={() => setOpenStep(undefined)}
      />
    ) : undefined;
  const stepTitle =
    openStep === undefined
      ? ""
      : text.stepTitle(draft.steps[openStep]?.name || text.unnamedStep);
  const shownStep = stepPanel && !panel.fits ? stepTitle : undefined;
  useEffect(
    () =>
      reportStep(
        shownStep === undefined
          ? undefined
          : { label: shownStep, close: () => setOpenStep(undefined) },
      ),
    [shownStep, reportStep],
  );
  useEffect(() => () => reportStep(undefined), [reportStep]);
  return (
    <PromptLinksContext.Provider
      value={{
        project: openProjectPrompts,
        workflow: () => {
          choosePrompt(CONTEXT);
          setView("prompts");
        },
        step: (name) => {
          const at = draft.steps.findIndex((step) => step.name === name);
          setView("schema");
          if (at >= 0) {
            if (studio) setStudioPick({ kind: "step", at });
            else setOpenStep(at);
          }
        },
      }}
    >
      <ReadOnlyContext.Provider
        value={sourceDirty || saving || mode === "view"}
      >
        {leaveGuard}
        <PageActions>
          <div className="wl-head">
            <h2>{title}</h2>
            {draft.workflow && title !== draft.workflow && (
              <DefinitionId id={draft.workflow} />
            )}
            {state && <ChangeBadge change={state} />}
            {readOnly && state === "removed" && (
              <span className="wl-head__state">{readOnly}</span>
            )}
            {editors.length > 0 && (
              <span className="wl-people">{alsoEditingWorkflow(editors)}</span>
            )}
            <span className="wl-head__end">
              {restore && (
                <Button variant="outline" disabled={busy} onClick={restore}>
                  {text.restore}
                </Button>
              )}
              {(duplicate || requestRemoval) && !readOnly && (
                <Menu
                  label={text.actions}
                  items={[
                    ...(duplicate
                      ? [
                          {
                            key: "duplicate-workflow",
                            label: text.duplicate,
                            disabled: busy || saving,
                            onSelect: duplicate,
                          },
                        ]
                      : []),
                    ...(requestRemoval
                      ? [
                          {
                            key: "remove-workflow",
                            label: text.removeWorkflow,
                            danger: true,
                            disabled: busy || saving,
                            onSelect: requestRemoval,
                          },
                        ]
                      : []),
                  ]}
                />
              )}
            </span>
          </div>
        </PageActions>
        <div className="wl-viewbar">
          <div
            className="wl-views"
            role="tablist"
            aria-label={text.configuration}
          >
            {(studio
              ? ([
                  ["schema", text.studioView],
                  ["prompts", text.prompts],
                  ["triggers", text.triggers],
                ] as const)
              : ([
                  ["schema", text.schema],
                  ["jobs", text.jobs],
                  ["prompts", text.prompts],
                  ["triggers", text.triggers],
                ] as const)
            ).map(([key, label]) => (
              <button
                key={key}
                type="button"
                role="tab"
                aria-selected={
                  view === key || (studio && key === "schema" && view === "jobs")
                }
                className="wl-views__tab"
                onClick={() => {
                  setView(key);
                  setNotice("");
                }}
              >
                {label}
              </button>
            ))}
          </div>
          <Button
            variant="quiet"
            className="wl-studio-switch"
            aria-pressed={studio}
            onClick={() => {
              const next = !studio;
              setStudio(next);
              chooseStudio(next);
              if (view === "jobs") setView("schema");
              if (next && openStep !== undefined)
                setStudioPick({ kind: "step", at: openStep });
            }}
          >
            {text.studioSwitch}
          </Button>
          <div
            className="definitions-tab-bar__display"
            role="group"
            aria-label={text.display}
          >
            <Button
              variant="quiet"
              aria-pressed={!yamlOpen}
              onClick={() => setYamlOpen(false)}
            >
              {text.form}
            </Button>
            <Button
              variant="quiet"
              aria-pressed={yamlOpen}
              onClick={() => setYamlOpen(true)}
            >
              YAML
            </Button>
          </div>
        </div>
        {notice && (
          <p className="wl-notice" role="status">
            {notice}
          </p>
        )}
        <div className="wl-project">
          {sourceDirty && (
            <div className="wl-source-warning" role="alert">
              <p>{text.sourceInvalid}</p>
              {Object.values(sourceBuffers).map((buffer) => (
                <Button
                  key={buffer.error}
                  variant="quiet"
                  onClick={() => setYamlOpen(true)}
                >
                  {text.sourceError("workflow", buffer.error.split("\n")[0])}
                </Button>
              ))}
            </div>
          )}
          {yamlOpen ? (
            <section className="wl-yaml" aria-label={text.yaml}>
              <h3 className="wl-yaml__title">{selection.label}</h3>
              <SelectionSource
                key={sourceKey}
                draft={draft}
                selected={selection.selected}
                change={(next) => {
                  if (next.workflow !== draft.workflow) {
                    if (fixed) throw new Error(idFixedText());
                    const problem = idProblem(
                      next.workflow,
                      taken(next.workflow),
                    );
                    if (problem) throw new Error(problem);
                  }
                  setDraft(next);
                }}
                buffer={sourceBuffers[sourceKey]}
                retain={(buffer) =>
                  setSourceBuffers((current) => {
                    const next = { ...current };
                    if (buffer) next[sourceKey] = buffer;
                    else delete next[sourceKey];
                    return next;
                  })
                }
                dirty={() => {}}
                editable={
                  !saving &&
                  mode === "edit" &&
                  (canEdit || !!sourceBuffers[sourceKey])
                }
              />
            </section>
          ) : stepPanel && !panel.fits ? (
            <section className="wl-step-page" aria-label={stepTitle}>
              <h3>{stepTitle}</h3>
              {stepPanel}
            </section>
          ) : (
            <section
              className="wl-content"
              aria-label={text.content}
              ref={panel.ref}
            >
              {studio && (view === "schema" || view === "jobs") && (
                <>
                  <WorkflowInfo
                    draft={draft}
                    edit={canEdit ? (what) => void change(what) : undefined}
                    identity={{
                      fixed,
                      problem:
                        draft.workflow !== "" || triedSaving
                          ? idTrouble
                          : undefined,
                    }}
                  />
                  <Studio
                    draft={draft}
                    editable={canEdit}
                    write={replace}
                    pick={studioPick}
                    setPick={setStudioPick}
                    addStep={addStep}
                    workflows={Object.fromEntries(
                      Object.entries(workflows).filter(
                        ([id]) => id !== draft.workflow,
                      ),
                    )}
                    hooks={hooks}
                    notify={setNotice}
                  />
                  <details className="wl-advanced">
                    <summary>{text.sharedSettings}</summary>
                    <div className="wl-editor wl-general">
                      <WorkflowSettings draft={draft} change={change} />
                    </div>
                  </details>
                </>
              )}
              {!studio && view === "schema" && (
                <>
                  <WorkflowInfo
                    draft={draft}
                    edit={canEdit ? (what) => void change(what) : undefined}
                    identity={{
                      fixed,
                      problem:
                        draft.workflow !== "" || triedSaving
                          ? idTrouble
                          : undefined,
                    }}
                  />
                  <StepBoard
                    draft={draft}
                    hooks={hooks}
                    selected={openStep}
                    canEdit={canEdit}
                    openStep={(at) =>
                      setOpenStep(openStep === at ? undefined : at)
                    }
                    openJob={openJob}
                    addStep={addStep}
                  />
                  <div className="wl-editor wl-general">
                    <WorkflowSettings draft={draft} change={change} />
                  </div>
                </>
              )}
              {!studio && view === "jobs" && (
                <JobsPanel
                  draft={draft}
                  editable={canEdit}
                  write={replace}
                  selected={jobName}
                  step={jobStep}
                  select={(name, at) => {
                    setJobName(name);
                    setJobStep(at);
                  }}
                  notify={setNotice}
                />
              )}
              {view === "prompts" && (
                <WorkflowPrompts
                  draft={draft}
                  change={(what) => void change(what)}
                  selected={promptChosen}
                  select={choosePrompt}
                  openUse={(use) => {
                    if (use.origin === "job" && use.name) openJob(use.name);
                    else if (use.origin === "step") {
                      const at = draft.steps.findIndex(
                        (step) => step.name === use.name,
                      );
                      setView("schema");
                      if (at >= 0) setOpenStep(at);
                    } else if (use.what === "context") choosePrompt(CONTEXT);
                    else setView("schema");
                  }}
                />
              )}
              {view === "triggers" && (
                <IncomingTriggersEditor
                  hooks={hooks}
                  subscriptions={draft.triggers}
                  steps={draft.steps.map((s) => s.name)}
                  editable={canEdit}
                  change={(triggers) => change({ triggers })}
                />
              )}
            </section>
          )}
          {stepPanel && panel.fits && !yamlOpen && (
            <Preview
              title={stepTitle}
              onClose={() => setOpenStep(undefined)}
              defaultWidth={460}
              minWidth={380}
              maxWidth={720}
            >
              {stepPanel}
            </Preview>
          )}
        </div>
      </ReadOnlyContext.Provider>
    </PromptLinksContext.Provider>
  );
}

// The part of a workflow its YAML shows for a view, and its title.
function yamlSelection(
  draft: WorkflowDraft,
  view: WorkflowView,
  openStep: number | undefined,
  jobName: string | undefined,
  jobStep: number | undefined,
  text: (typeof messages)["en"],
): { selected: FileSelection; label: string } {
  if (view === "schema" && openStep !== undefined && draft.steps[openStep])
    return {
      selected: { what: "step", at: openStep },
      label: text.yamlOfStep(draft.steps[openStep].name),
    };
  if (view === "jobs" && jobName !== undefined) {
    const selected = jobSelection(draft, jobName, jobStep);
    if (selected) return { selected, label: text.yamlOfJob(jobName) };
  }
  if (view === "prompts")
    return {
      selected: { what: "workflow", fields: ["prompts"] },
      label: text.yamlOfPrompts,
    };
  if (view === "triggers")
    return {
      selected: {
        what: "workflow",
        path: "workflow",
        fields: ["triggers"],
      },
      label: text.yamlOfTriggers,
    };
  return { selected: { what: "workflow" }, label: text.yamlOfWorkflow };
}

export function IncomingTriggersEditor({
  hooks,
  subscriptions,
  steps,
  editable,
  change,
}: {
  hooks: TriggerDefinitions;
  subscriptions: TriggerSubscription[];
  steps: string[];
  editable: boolean;
  change: (subscriptions: TriggerSubscription[]) => void;
}): ReactElement {
  const text = useMessages(messages);
  const id = useId();
  const endpointIds = Object.keys(hooks);
  return (
    <fieldset
      className="wl-section-fields wl-subscriptions"
      disabled={!editable}
      aria-label={text.incomingHookTriggers}
    >
      <header>
        <h3>{text.incomingTriggers}</h3>
        <p>{text.incomingTriggersIntro}</p>
      </header>
      {subscriptions.length === 0 && (
        <p className="wl-muted">{text.noIncomingTrigger}</p>
      )}
      {subscriptions.length > 0 && (
        <div className="wl-subscriptions__list">
          <div className="wl-subscriptions__head" aria-hidden="true">
            <span>{text.endpointColumn}</span>
            <span>{text.triggerColumn}</span>
            <span>{text.entryStepColumn}</span>
            <span />
          </div>
          {subscriptions.map((subscription, at) => {
            const triggerNames = Object.keys(
              hooks[subscription.endpoint]?.triggers ?? {},
            );
            function write(patch: Partial<TriggerSubscription>): void {
              change(
                subscriptions.map((s, i) =>
                  i === at ? { ...s, ...patch } : s,
                ),
              );
            }
            return (
              <div className="wl-subscriptions__row" key={at}>
                <Picker
                  id={`${id}-${at}-endpoint`}
                  aria-label={text.triggerEndpoint(at + 1)}
                  value={subscription.endpoint}
                  options={[
                    ...new Set([subscription.endpoint, ...endpointIds]),
                  ].map((endpoint) => {
                    const name = Object.hasOwn(hooks, endpoint)
                      ? hooks[endpoint].name
                      : "";
                    return {
                      value: endpoint,
                      label: name ? `${name} (${endpoint})` : endpoint,
                    };
                  })}
                  onValueChange={(endpoint) => write({ endpoint, trigger: "" })}
                />
                <Picker
                  id={`${id}-${at}-trigger`}
                  aria-label={text.triggerTrigger(at + 1)}
                  value={subscription.trigger}
                  options={[
                    ...new Set([subscription.trigger, ...triggerNames]),
                  ].map((trigger) => ({ value: trigger, label: trigger }))}
                  onValueChange={(trigger) => write({ trigger })}
                />
                <Picker
                  id={`${id}-${at}-step`}
                  aria-label={text.triggerStep(at + 1)}
                  value={subscription.step ?? ""}
                  options={[
                    ...new Set(["", subscription.step ?? "", ...steps]),
                  ].map((step) => ({
                    value: step,
                    label: step || text.firstStep,
                  }))}
                  onValueChange={(step) => write({ step: step || undefined })}
                />
                {!editable && <span />}
                {editable && (
                  <Button
                    variant="outline"
                    type="submit"
                    aria-label={text.removeTrigger(at + 1)}
                    onClick={() =>
                      change(subscriptions.filter((_, i) => i !== at))
                    }
                  >
                    {text.removeSubscription}
                  </Button>
                )}
              </div>
            );
          })}
        </div>
      )}
      {editable && (
        <Button
          className="wl-subscriptions__add"
          variant="outline"
          type="submit"
          disabled={endpointIds.length === 0}
          onClick={() => {
            const endpoint = endpointIds[0] ?? "";
            const trigger =
              Object.keys(hooks[endpoint]?.triggers ?? {})[0] ?? "";
            change([...subscriptions, { endpoint, trigger }]);
          }}
        >
          {text.addTrigger}
        </Button>
      )}
      {editable && endpointIds.length === 0 && (
        <p className="wl-muted">{text.noTriggers}</p>
      )}
    </fieldset>
  );
}

function Directory({
  workflows,
  open,
  create,
  remove,
  restore,
  duplicate,
  busy,
}: {
  workflows: {
    id: string;
    name?: string;
    description?: string;
    change?: Change;
    // Other identities that have the workflow open.
    editors: string[];
  }[];
  open: (id: string) => void;
  create?: () => void;
  remove?: (id: string) => void;
  restore?: (id: string) => void;
  duplicate?: (id: string) => void;
  busy: boolean;
}) {
  const text = useMessages(messages);
  const states = useId();
  const [search, setSearch] = useState("");
  const wanted = search.trim().toLocaleLowerCase();
  const found = workflows.filter((one) =>
    [one.id, one.name ?? ""].some((value) =>
      value.toLocaleLowerCase().includes(wanted),
    ),
  );
  return (
    <div className="wl-directory">
      <div className="wl-directory-head">
        <PageActions>
          {create && (
            <Button variant="quiet" type="button" onClick={create}>
              {text.newWorkflow}
            </Button>
          )}
        </PageActions>
      </div>
      <input
        className="wl-directory-find"
        type="search"
        aria-label={text.search}
        placeholder={text.searchPlaceholder}
        value={search}
        onChange={(event) => setSearch(event.target.value)}
      />
      {found.length > 0 && (
        <div className="wl-directory-columns" aria-hidden="true">
          <span>{text.nameColumn}</span>
          <span>{text.descriptionColumn}</span>
        </div>
      )}
      <ul className="wl-directory-list">
        {found.map((one) => (
          <li
            key={one.id}
            className={
              one.change === "removed"
                ? "wl-directory-card wl-directory-card--removed"
                : "wl-directory-card"
            }
          >
            <button
              className="wl-directory-item"
              type="button"
              aria-label={text.open(one.name || one.id)}
              aria-describedby={
                [
                  one.change && `${states}-${one.id}`,
                  one.editors.length > 0 && `${states}-${one.id}-people`,
                ]
                  .filter(Boolean)
                  .join(" ") || undefined
              }
              onClick={() => open(one.id)}
            >
              <span className="wl-directory-main">
                <span className="wl-directory-title">
                  <strong>{one.name || one.id}</strong>
                  {one.change && (
                    <span id={`${states}-${one.id}`}>
                      <ChangeBadge change={one.change} />
                    </span>
                  )}
                </span>
                {one.name && <DefinitionId id={one.id} />}
                {one.editors.length > 0 && (
                  <span id={`${states}-${one.id}-people`} className="wl-people">
                    {alsoEditingWorkflow(one.editors)}
                  </span>
                )}
              </span>
              <span
                className={
                  one.description
                    ? "wl-directory-description"
                    : "wl-directory-description wl-directory-description--none"
                }
              >
                {one.description || text.noDescription}
              </span>
            </button>
            {one.change === "removed"
              ? restore && (
                  <Button
                    variant="outline"
                    className="wl-directory-action"
                    disabled={busy}
                    aria-label={text.restoreNamed(one.name || one.id)}
                    onClick={() => restore(one.id)}
                  >
                    {text.restore}
                  </Button>
                )
              : remove && (
                  <Menu
                    className="wl-directory-action"
                    label={text.cardActions(one.name || one.id)}
                    items={[
                      {
                        key: "open",
                        label: text.openItem,
                        onSelect: () => open(one.id),
                      },
                      ...(duplicate
                        ? [
                            {
                              key: "duplicate",
                              label: text.duplicate,
                              disabled: busy,
                              onSelect: () => duplicate(one.id),
                            },
                          ]
                        : []),
                      {
                        key: "remove",
                        label: text.remove,
                        danger: true,
                        disabled: busy,
                        onSelect: () => remove(one.id),
                      },
                    ]}
                  />
                )}
          </li>
        ))}
      </ul>
      {found.length === 0 && (
        <Note>{workflows.length === 0 ? text.noWorkflow : text.noMatch}</Note>
      )}
    </div>
  );
}

// The name of a workflow of `definitions`; empty when it has none.
function nameIn(definitions: Definitions, id: string): string {
  return Object.hasOwn(definitions.workflows, id)
    ? (definitions.workflows[id].name ?? "")
    : "";
}

// Ask for the ID of a copy of `source`: one that no workflow of the draft
// uses, following the rule for new identifiers.
function CopyDialog({
  source,
  title,
  subscribed,
  taken,
  busy,
  cancel,
  confirm,
}: {
  source?: string;
  title: string;
  // The source starts from triggers, and so will the copy.
  subscribed: boolean;
  taken: (id: string) => boolean;
  busy: boolean;
  cancel: () => void;
  confirm: (id: string) => void;
}): ReactElement {
  const text = useMessages(messages);
  const [id, setId] = useState(() =>
    source === undefined ? "" : copyId(source, taken),
  );
  const problem = idProblem(id, taken(id));
  return (
    <Dialog
      open={source !== undefined}
      title={text.copyTitle(title)}
      onClose={cancel}
      beforeClose={() => !busy}
      footer={
        <>
          <Button onClick={cancel} disabled={busy}>
            {text.cancel}
          </Button>
          <Button
            variant="primary"
            disabled={busy || problem !== undefined}
            onClick={() => confirm(id)}
          >
            {text.duplicate}
          </Button>
        </>
      }
    >
      <form
        className="wl-copy"
        onSubmit={(event) => {
          event.preventDefault();
          if (!busy && problem === undefined) confirm(id);
        }}
      >
        <Text
          label={text.copyId}
          value={id}
          set={setId}
          hint={text.copyIdHint}
          error={id === "" ? undefined : problem}
          required
          focus
        />
        {subscribed && <p className="wl-copy__note">{text.copySubscribed}</p>}
      </form>
    </Dialog>
  );
}

const messages = defineMessages({
  en: {
    workflowsCrumb: "Workflows",
    compare: "Compare",
    schema: "Diagram",
    studioView: "Steps and jobs",
    studioSwitch: "New editor (beta)",
    sharedSettings: "Settings shared by every job",
    stepTitle: (name: string) => `Step ${name}`,
    unreadable: "Unable to read workflow definitions.",
    reading: "Reading the definitions…",
    uniqueNames: "Workflow identifiers must be unique.",
    unavailable: "This workflow is not available.",
    newWorkflow: "New workflow",
    changesDiscarded: "Changes discarded.",
    triggers: "Triggers",
    unsaved: "Unsaved changes",
    cancel: "Cancel",
    save: "Save to draft",
    draftSaved:
      "Draft saved on the server. Published definitions are unchanged.",
    saveFailed: "Unable to save the draft.",
    allWorkflows: "← Workflows",
    yaml: "Workflow YAML",
    nameColumn: "Name",
    descriptionColumn: "Description",
    actions: "Workflow actions",
    unnamedJob: "Unnamed job",
    unnamedStep: "Unnamed step",
    configuration: "Workflow configuration",
    jobs: "Jobs",
    prompts: "Prompts",
    display: "Display",
    form: "Form",
    yamlOfWorkflow: "YAML of the workflow",
    yamlOfStep: (step: string) => `YAML of step ${step}`,
    yamlOfJob: (job: string) => `YAML of job ${job}`,
    yamlOfPrompts: "YAML of the workflow's prompts",
    yamlOfTriggers: "YAML of the workflow's triggers",
    sourceInvalid:
      "YAML needs correction. Forms show the last valid document; saving is paused.",
    sourceError: (what: string, error: string) => `${what} YAML: ${error}`,
    content: "Workflow content",
    incomingHookTriggers: "Incoming hook triggers",
    incomingTriggers: "Incoming triggers",
    incomingTriggersIntro:
      "The workflow starts when one of these triggers fires on a request. Triggers are defined in the Endpoints tab.",
    endpointColumn: "Endpoint",
    triggerColumn: "Trigger",
    entryStepColumn: "Entry step",
    removeSubscription: "Remove",
    noIncomingTrigger: "No incoming trigger configured.",
    triggerEndpoint: (n: number) => `Trigger ${n} endpoint`,
    triggerTrigger: (n: number) => `Trigger ${n} trigger`,
    triggerStep: (n: number) => `Trigger ${n} entry step`,
    firstStep: "First step",
    removeTrigger: (n: number) => `Remove trigger ${n}`,
    addTrigger: "Add incoming trigger",
    noTriggers: "No triggers are configured yet — add one in Triggers.",
    directoryIntro: "Open a workflow to edit it, or start a new one.",
    search: "Search workflows",
    searchPlaceholder: "Search workflows…",
    open: (name: string) => `Open workflow ${name}`,
    noDescription: "No description.",
    noWorkflow: "No workflow is defined yet.",
    noMatch: "No workflow matches this search.",
    readOnlyIntro: (version?: number) =>
      `${
        version === undefined
          ? "Current published version"
          : `Version ${version}`
      }, read only. To change it, create a draft with New draft.`,
    readOnlyState: (version?: number) =>
      `${
        version === undefined
          ? "Current published version"
          : `Version ${version}`
      } · read only`,
    noEditPermission: "You do not have permission to edit this draft.",
    removedState: "Deleted in the draft · read only",
    notInVersion: (version?: number) =>
      `This workflow does not exist in ${
        version === undefined
          ? "the current published version"
          : `version ${version}`
      }.`,
    changeFailed: "Unable to change the draft.",
    openItem: "Open",
    cardActions: (name: string) => `Actions for workflow ${name}`,
    remove: "Delete",
    removeWorkflow: "Delete workflow",
    keepWorkflow: "Keep workflow",
    removeTitle: (name: string) => `Delete workflow ${name}?`,
    removeDescription: (name: string) =>
      `${name} is removed from the draft. The deletion applies at the next publication of the draft; until then the published version keeps running.`,
    removeNewDescription: (name: string) =>
      `${name} has never been published: it is removed from the draft.`,
    removed: (name: string) =>
      `${name} will be deleted at the next publication of the draft.`,
    removedNew: (name: string) => `${name} was removed from the draft.`,
    restore: "Restore",
    restoreNamed: (name: string) => `Restore workflow ${name}`,
    restored: (name: string) => `${name} restored from its published version.`,
    dismiss: "Dismiss this message",
    duplicate: "Duplicate",
    copyTitle: (name: string) => `Duplicate ${name}`,
    copyId: "Identifier of the copy",
    copyIdHint:
      "Lowercase letters, digits and hyphens, starting with a letter. The copy is added to the draft as a new workflow; nothing is published.",
    copySubscribed:
      "The copy keeps the trigger subscriptions: once published, it starts on the same events as the original.",
    copied: (id: string) =>
      `Copy ${id} added to the draft. It is published with the draft.`,
  },
  fr: {
    workflowsCrumb: "Workflows",
    compare: "Comparer",
    schema: "Schéma",
    studioView: "Étapes et jobs",
    studioSwitch: "Nouvel éditeur (bêta)",
    sharedSettings: "Réglages communs à tous les jobs",
    stepTitle: (name) => `Étape ${name}`,
    unreadable: "Impossible de lire les définitions des workflows.",
    reading: "Lecture des définitions…",
    uniqueNames: "Les identifiants de workflow doivent être uniques.",
    unavailable: "Ce workflow n'est pas disponible.",
    newWorkflow: "Nouveau workflow",
    changesDiscarded: "Modifications abandonnées.",
    triggers: "Déclencheurs",
    unsaved: "Modifications non enregistrées",
    cancel: "Annuler",
    save: "Enregistrer dans le brouillon",
    draftSaved:
      "Brouillon enregistré sur le serveur. Les définitions publiées sont inchangées.",
    saveFailed: "Impossible d'enregistrer le brouillon.",
    allWorkflows: "← Workflows",
    yaml: "YAML du workflow",
    nameColumn: "Nom",
    descriptionColumn: "Description",
    actions: "Actions du workflow",
    unnamedJob: "Job sans nom",
    unnamedStep: "Étape sans nom",
    configuration: "Configuration du workflow",
    jobs: "Jobs",
    prompts: "Prompts",
    display: "Affichage",
    form: "Formulaire",
    yamlOfWorkflow: "YAML du workflow",
    yamlOfStep: (step) => `YAML de l'étape ${step}`,
    yamlOfJob: (job) => `YAML du job ${job}`,
    yamlOfPrompts: "YAML des prompts du workflow",
    yamlOfTriggers: "YAML des déclencheurs du workflow",
    sourceInvalid:
      "Le YAML doit être corrigé. Les formulaires affichent le dernier document valide ; l'enregistrement est suspendu.",
    sourceError: (what, error) => `YAML (${what}) : ${error}`,
    content: "Contenu du workflow",
    incomingHookTriggers: "Déclencheurs de hooks entrants",
    incomingTriggers: "Déclencheurs entrants",
    incomingTriggersIntro:
      "Le workflow démarre quand l'un de ces déclencheurs réagit à une requête. Les déclencheurs se définissent dans l'onglet Endpoints.",
    endpointColumn: "Endpoint",
    triggerColumn: "Déclencheur",
    entryStepColumn: "Étape d'entrée",
    removeSubscription: "Retirer",
    noIncomingTrigger: "Aucun déclencheur entrant configuré.",
    triggerEndpoint: (n) => `Déclencheur ${n} : endpoint`,
    triggerTrigger: (n) => `Déclencheur ${n} : déclencheur`,
    triggerStep: (n) => `Déclencheur ${n} : étape d'entrée`,
    firstStep: "Première étape",
    removeTrigger: (n) => `Retirer le déclencheur ${n}`,
    addTrigger: "Ajouter un déclencheur entrant",
    noTriggers:
      "Aucun déclencheur n'est encore configuré — ajoutez-en un dans Déclencheurs.",
    directoryIntro:
      "Ouvrez un workflow pour le modifier, ou créez-en un nouveau.",
    search: "Rechercher des workflows",
    searchPlaceholder: "Rechercher des workflows…",
    open: (name) => `Ouvrir le workflow ${name}`,
    noDescription: "Aucune description.",
    noWorkflow: "Aucun workflow n'est encore défini.",
    noMatch: "Aucun workflow ne correspond à cette recherche.",
    readOnlyIntro: (version) =>
      `${
        version === undefined
          ? "Version publiée actuelle"
          : `Version ${version}`
      }, en lecture seule. Pour la modifier, créez un brouillon avec « Nouveau brouillon ».`,
    readOnlyState: (version) =>
      `${
        version === undefined
          ? "Version publiée actuelle"
          : `Version ${version}`
      } · lecture seule`,
    noEditPermission: "Vous ne pouvez pas modifier ce brouillon.",
    removedState: "Supprimé dans le brouillon · lecture seule",
    notInVersion: (version) =>
      `Ce workflow n'existe pas dans ${
        version === undefined
          ? "la version publiée actuelle"
          : `la version ${version}`
      }.`,
    changeFailed: "Impossible de modifier le brouillon.",
    openItem: "Ouvrir",
    cardActions: (name) => `Actions du workflow ${name}`,
    remove: "Supprimer",
    removeWorkflow: "Supprimer le workflow",
    keepWorkflow: "Conserver le workflow",
    removeTitle: (name) => `Supprimer le workflow ${name} ?`,
    removeDescription: (name) =>
      `${name} est retiré du brouillon. La suppression s'appliquera à la prochaine publication du brouillon ; d'ici là, la version publiée continue de fonctionner.`,
    removeNewDescription: (name) =>
      `${name} n'a jamais été publié : il est retiré du brouillon.`,
    removed: (name) =>
      `${name} sera supprimé à la prochaine publication du brouillon.`,
    removedNew: (name) => `${name} a été retiré du brouillon.`,
    restore: "Restaurer",
    restoreNamed: (name) => `Restaurer le workflow ${name}`,
    restored: (name) => `${name} a été restauré depuis sa version publiée.`,
    dismiss: "Masquer ce message",
    duplicate: "Dupliquer",
    copyTitle: (name) => `Dupliquer ${name}`,
    copyId: "Identifiant de la copie",
    copyIdHint:
      "Lettres minuscules, chiffres et tirets, en commençant par une lettre. La copie est ajoutée au brouillon comme nouveau workflow ; rien n'est publié.",
    copySubscribed:
      "La copie garde les abonnements aux déclencheurs : une fois publiée, elle démarrera sur les mêmes événements que l'original.",
    copied: (id) =>
      `Copie ${id} ajoutée au brouillon. Elle sera publiée avec le brouillon.`,
  },
});

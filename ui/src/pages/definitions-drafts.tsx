// Drafts beside the published versions: create one from a version, choose
// one to edit, and carry a draft's changes over the current version.
import { useEffect, useId, useRef, useState } from "react";
import type { ReactElement } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Button } from "../../../design-system/src/components/Button";
import { Dialog } from "../../../design-system/src/components/Dialog";
import { Picker } from "../../../design-system/src/components/Picker";
import type { PickerOption } from "../../../design-system/src/components/Picker";
import { createDraft, rebaseDraft, updateConflicts } from "../api/api";
import type {
  DefinitionsDraft,
  DefinitionsVersionSummary,
  DraftSummary,
  MergeResolution,
} from "../api/api";
import {
  draftChangedText,
  draftErrorMessage,
  errorMessage,
  refusedRevision,
} from "../api/errors";
import { conflictKey } from "./definitions-merge";
import type { PathPart } from "./definitions-merge";
import { rememberDraft } from "./definitions-sync";
import type { Choice, PendingConflict } from "./definitions-sync";
import { versionLabel } from "./definitions-versions";
import {
  currentLanguage,
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";

// The draft's name, or its creator's when it has none.
export function draftLabel(draft: DraftSummary): string {
  const text = messages[currentLanguage()];
  const creator = draft.createdBy ?? draft.author;
  return draft.name || (creator ? text.draftOf(creator) : text.unnamed);
}

// Shown under a draft's name in a selector: whether it is behind the current
// version.
export function draftDescription(
  draft: DraftSummary,
  current: DefinitionsVersionSummary | undefined,
): string | undefined {
  return current && draft.baseVersion !== current.version
    ? messages[currentLanguage()].behind
    : undefined;
}

// Create a draft, or, with `drafts`, choose one of them instead. `from` is
// the version a new draft starts from, the current one by default.
export function DraftDialog({
  open,
  from,
  drafts,
  versions,
  current,
  onClose,
  onOpen,
}: {
  open: boolean;
  from?: number;
  // The drafts to choose from instead of creating one; none for creation.
  drafts?: DraftSummary[];
  versions: DefinitionsVersionSummary[];
  current?: DefinitionsVersionSummary;
  onClose: () => void;
  onOpen: (draft: string) => void;
}): ReactElement {
  const text = useMessages(messages);
  const queryClient = useQueryClient();
  const nameId = useId();
  const startId = useId();
  const [choice, setChoice] = useState("new");
  const [name, setName] = useState("");
  // A version number, "empty" to start from nothing, or undefined for the
  // version current when the draft is created.
  const [start, setStart] = useState<number | "empty" | undefined>(from);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState("");
  const choosing = drafts !== undefined && drafts.length > 0;

  useEffect(() => {
    if (!open) return;
    setChoice(choosing ? drafts[0].id : "new");
    setName("");
    setStart(from ?? current?.version);
    setFailure("");
    // Each opening starts from the props of that moment.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);

  const listed = [...versions];
  if (typeof start === "number" && !listed.some((one) => one.version === start))
    listed.push({
      version: start,
      publishedAt: "",
      author: "",
      metadata: {},
    });
  listed.sort((a, b) => b.version - a.version);
  const options: PickerOption[] = [
    // Without the list of versions, the current one has no number to show.
    ...(current === undefined
      ? [{ value: "current", label: text.current }]
      : []),
    ...listed.map((one) => ({
      value: String(one.version),
      label: one.publishedAt
        ? versionLabel(one, one.version === current?.version)
        : `v${one.version}`,
    })),
    { value: "empty", label: text.empty },
  ];

  async function confirm(): Promise<void> {
    if (busy) return;
    if (choice !== "new") {
      onOpen(choice);
      onClose();
      return;
    }
    setBusy(true);
    setFailure("");
    try {
      const made = await createDraft({
        name: name.trim(),
        empty: start === "empty",
        from: typeof start === "number" ? start : undefined,
      });
      if (!made.ok) {
        setFailure(errorMessage(made.error));
        return;
      }
      rememberDraft(queryClient, made.value);
      onOpen(made.value.id);
      onClose();
    } finally {
      setBusy(false);
    }
  }

  const creating = choice === "new";
  return (
    <Dialog
      open={open}
      title={choosing ? text.editTitle : text.createTitle}
      description={choosing ? text.editDescription : text.createDescription}
      onClose={onClose}
      beforeClose={() => !busy}
      footer={
        <>
          <Button disabled={busy} onClick={onClose}>
            {text.cancel}
          </Button>
          <Button
            variant="primary"
            disabled={busy}
            onClick={() => void confirm()}
          >
            {busy ? text.creating : creating ? text.create : text.openDraft}
          </Button>
        </>
      }
    >
      <div className="draft-dialog">
        {choosing && (
          <fieldset className="draft-dialog__choices" disabled={busy}>
            <legend>{text.whichDraft}</legend>
            {drafts.map((draft) => (
              <label key={draft.id} className="draft-dialog__choice">
                <input
                  type="radio"
                  name={`${nameId}-choice`}
                  checked={choice === draft.id}
                  onChange={() => setChoice(draft.id)}
                />
                <span>
                  <strong>{draftLabel(draft)}</strong>
                  <span className="sub">
                    {draftDescription(draft, current)}
                  </span>
                </span>
              </label>
            ))}
            <label className="draft-dialog__choice">
              <input
                type="radio"
                name={`${nameId}-choice`}
                checked={creating}
                onChange={() => setChoice("new")}
              />
              <span>
                <strong>
                  {typeof start === "number"
                    ? text.newDraftFrom(start)
                    : text.newDraft}
                </strong>
              </span>
            </label>
          </fieldset>
        )}
        {creating && (
          <div className="draft-dialog__fields">
            <label htmlFor={nameId}>{text.name}</label>
            <input
              id={nameId}
              value={name}
              maxLength={100}
              placeholder={text.namePlaceholder}
              disabled={busy}
              onChange={(event) => setName(event.target.value)}
            />
            {!choosing && (
              <>
                <label htmlFor={startId}>{text.start}</label>
                <Picker
                  disabled={busy}
                  id={startId}
                  aria-label={text.start}
                  value={
                    start !== undefined
                      ? String(start)
                      : current
                        ? String(current.version)
                        : "current"
                  }
                  options={options}
                  onValueChange={(value) =>
                    setStart(
                      value === "current"
                        ? undefined
                        : value === "empty"
                          ? "empty"
                          : Number(value),
                    )
                  }
                />
              </>
            )}
          </div>
        )}
        {failure && (
          <p className="draft-bar__failure" role="alert">
            {failure}
          </p>
        )}
      </div>
    </Dialog>
  );
}

// The conflict path the server names, in the form the conflict panel reads:
// object keys and {step: name} for a step.
function pathParts(path: unknown[]): PathPart[] {
  return path.map((part) =>
    part !== null &&
    typeof part === "object" &&
    typeof (part as { step?: unknown }).step === "string"
      ? { step: (part as { step: string }).step }
      : String(part),
  );
}

// Carry the draft's changes over the current version. Conflicts open the
// conflict panel, whose choices are sent back to the server.
export function useDraftUpdate(
  draft: DefinitionsDraft | undefined,
  current: DefinitionsVersionSummary | undefined,
  me: string | undefined,
  done: (draft: DefinitionsDraft) => void,
) {
  const queryClient = useQueryClient();
  const [conflicts, setConflicts] = useState<PendingConflict[]>([]);
  const [panel, setPanel] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState("");
  // Keep the snapshot that produced the conflicts even if the draft refreshes.
  const reviewed = useRef(draft);
  // The server's path of each conflict, by conflict key.
  const serverPaths = useRef(new Map<string, unknown[]>());

  async function run(resolutions?: MergeResolution[]): Promise<void> {
    const snapshot = resolutions ? reviewed.current : draft;
    if (!snapshot || busy) return;
    setBusy(true);
    setFailure("");
    try {
      const answer = await rebaseDraft(snapshot, resolutions);
      if (answer.ok) {
        rememberDraft(queryClient, answer.value);
        setConflicts([]);
        setPanel(false);
        done(answer.value);
        return;
      }
      const found = updateConflicts(answer.error);
      if (found.length > 0) {
        reviewed.current = snapshot;
        serverPaths.current = new Map();
        setConflicts(
          found.map((one) => {
            const path = pathParts(one.path);
            serverPaths.current.set(conflictKey(path), one.path);
            return {
              path,
              base: one.base,
              mine: one.mine,
              theirs: one.theirs,
              ...(one.order ? { order: true as const } : {}),
              author: current ? `v${current.version}` : undefined,
              at: current?.publishedAt,
            };
          }),
        );
        setPanel(true);
        return;
      }
      setPanel(false);
      setConflicts([]);
      // The next attempt needs the current tags.
      await queryClient.invalidateQueries({ queryKey: ["draft", snapshot.id] });
      const change = refusedRevision(answer.error);
      setFailure(
        change
          ? `${draftChangedText(change, me)} ${messages[currentLanguage()].updateAgain}`
          : draftErrorMessage(answer.error, me),
      );
    } finally {
      setBusy(false);
    }
  }

  return {
    update: () => run(),
    busy,
    failure,
    // What the conflict panel reads and calls.
    editing: {
      conflicts,
      panel,
      closePanel: () => setPanel(false),
      resolve: async (choices: Record<string, Choice>): Promise<void> => {
        const resolutions: MergeResolution[] = [];
        for (const conflict of conflicts) {
          const key = conflictKey(conflict.path);
          const take = choices[key];
          if (take)
            resolutions.push({
              path: serverPaths.current.get(key) ?? conflict.path,
              take,
            });
        }
        await run(resolutions);
      },
      sides: (conflict: PendingConflict) => ({
        mine: conflict.mine,
        theirs: conflict.theirs,
      }),
      me,
    },
  };
}

const messages = defineMessages({
  en: {
    unnamed: "Unnamed draft",
    draftOf: (who: string) => `Draft of ${who}`,
    since: (version: number) => `since v${version}`,
    fromNothing: "from no published version",
    behind: "behind",
    createTitle: "New draft",
    createDescription:
      "Choose a published version to copy with its assets, or start empty.",
    editTitle: "Edit in a draft",
    editDescription:
      "Choose the draft to edit, or start a new one from the version shown.",
    whichDraft: "Draft",
    newDraft: "New draft",
    newDraftFrom: (version: number) => `New draft from v${version}`,
    name: "Name",
    namePlaceholder: "Optional, for example ordos-board timeouts",
    start: "Starting point",
    create: "Create the draft",
    creating: "Creating…",
    openDraft: "Open the draft",
    cancel: "Cancel",
    updateAgain: "Update again from the draft shown.",
    current: "Current published version",
    empty: "Empty (start from nothing)",
  },
  fr: {
    unnamed: "Brouillon sans nom",
    draftOf: (who) => `Brouillon de ${who}`,
    since: (version) => `depuis v${version}`,
    fromNothing: "sans version de départ",
    behind: "en retard",
    createTitle: "Nouveau brouillon",
    createDescription:
      "Copiez une version publiée avec ses assets, ou partez de zéro.",
    editTitle: "Modifier dans un brouillon",
    editDescription:
      "Choisissez le brouillon à modifier, ou partez d'un nouveau brouillon depuis la version affichée.",
    whichDraft: "Brouillon",
    newDraft: "Nouveau brouillon",
    newDraftFrom: (version) => `Nouveau brouillon depuis v${version}`,
    name: "Nom",
    namePlaceholder: "Facultatif, par exemple Délais ordos-board",
    start: "Point de départ",
    create: "Créer le brouillon",
    creating: "Création…",
    openDraft: "Ouvrir le brouillon",
    cancel: "Annuler",
    updateAgain: "Relancez la mise à jour depuis le brouillon affiché.",
    current: "Version publiée actuelle",
    empty: "Vide (partir de zéro)",
  },
});

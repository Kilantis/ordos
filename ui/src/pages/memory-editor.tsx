import { PageActions } from "../shell/actions";
import { Button } from "../../../design-system/src/components/Button";
import { useEffect, useId, useRef, useState } from "react";
import { useBlocker } from "@tanstack/react-router";
import type {
  MemoryEnvelope,
  MemoryPublication,
  Reference,
  Scope,
  MemoryWriteResponse,
} from "../api/contract";
import {
  memory as readMemory,
  putMemory,
  editableMemory,
  memoryEditorBytes,
  locationOf,
} from "../api/memories";
import type { MemoryLocation } from "../api/memories";
import { errorMessage } from "../api/errors";
import { Choice, Text } from "../parts/field";
import { Note } from "../parts/note";
import { EntryLink } from "../parts/markdown";
import {
  currentLanguage,
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";
import { stateLabel } from "./entry-card";

interface Base {
  memory: MemoryEnvelope;
  etag: string;
}
interface Comparison extends Base {
  content: string;
}

export function MemoryEditor({
  location,
  initial,
  onSaved,
  onCancel,
}: {
  location: MemoryLocation;
  initial?: Base;
  onSaved: (result: MemoryWriteResponse) => void;
  onCancel: () => void;
}) {
  const formID = useId();
  const text = useMessages(messages);
  const [base, setBase] = useState(initial);
  const [draft, setDraft] = useState<MemoryPublication>({
    content: "",
    title: initial?.memory.title ?? "",
    language: initial?.memory.language ?? "",
    mediaType: initial?.memory.mediaType || "text/markdown",
    refs: initial?.memory.refs,
  });
  const [key, setKey] = useState("");
  const [scope, setScope] = useState<Scope>({
    kind: location.scope ?? "project",
    type: location.elementType,
    id:
      location.scope === "element"
        ? location.elementId
        : location.scope === "workflow"
          ? location.workflowId
          : location.runId,
  });
  const [loading, setLoading] = useState(
    Boolean(initial && initial.memory.state !== "deleted"),
  );
  const [saving, setSaving] = useState(false);
  const [message, setMessage] = useState("");
  const [conflict, setConflict] = useState(false);
  const [comparison, setComparison] = useState<Comparison>();
  const [comparing, setComparing] = useState(false);
  const comparisonRequest = useRef<AbortController | undefined>(undefined);
  const initialRef = useRef(initial);
  const dirty = useRef(false);
  function discardChanges() {
    if (dirty.current && !window.confirm(text.discard)) return false;
    dirty.current = false;
    return true;
  }
  useBlocker({
    shouldBlockFn: () => !discardChanges(),
    enableBeforeUnload: () => dirty.current,
  });
  useEffect(() => {
    const original = initialRef.current;
    const controller = new AbortController();
    if (original && original.memory.state !== "deleted") {
      void editableMemory(
        locationOf(original.memory.scope),
        original.memory.key,
        original.memory.revision,
        controller.signal,
      ).then((answer) => {
        if (controller.signal.aborted) return;
        if (answer.ok) {
          setDraft((draft) => ({ ...draft, content: answer.value }));
          setLoading(false);
        } else
          setMessage(
            messages[currentLanguage()].reopen(errorMessage(answer.error)),
          );
      });
    }
    return () => {
      controller.abort();
      comparisonRequest.current?.abort();
    };
  }, []);

  async function save() {
    if (saving || loading || conflict) return;
    setSaving(true);
    setMessage("");
    try {
      const result = base
        ? await putMemory(
            locationOf(base.memory.scope),
            base.memory.key,
            base.etag,
            draft,
          )
        : await putMemory(locationOf(scope), key, undefined, draft);
      if (!result.ok) {
        setMessage(errorMessage(result.error));
        if (
          base &&
          (result.error.code === "REVISION_CONFLICT" ||
            result.error.code === "CONFLICT")
        )
          setConflict(true);
        return;
      }
      dirty.current = false;
      onSaved(result.value);
    } finally {
      setSaving(false);
    }
  }

  async function compare() {
    if (!base || comparing) return;
    setComparing(true);
    setMessage("");
    comparisonRequest.current?.abort();
    const controller = new AbortController();
    comparisonRequest.current = controller;
    try {
      const current = await readMemory(
        locationOf(base.memory.scope),
        base.memory.key,
      );
      if (controller.signal.aborted) return;
      if (!current.ok) {
        setMessage(errorMessage(current.error));
        return;
      }
      if (!current.etag) {
        setMessage(text.missingEtag);
        return;
      }
      const content =
        current.value.state === "deleted"
          ? { ok: true as const, value: "" }
          : await editableMemory(
              locationOf(current.value.scope),
              current.value.key,
              current.value.revision,
              controller.signal,
            );
      if (controller.signal.aborted) return;
      if (!content.ok) {
        setMessage(errorMessage(content.error));
        return;
      }
      setComparison({
        memory: current.value,
        etag: current.etag,
        content: content.value,
      });
    } finally {
      if (!controller.signal.aborted) setComparing(false);
    }
  }

  return (
    <section className="entry-editor" aria-label={text.editor}>
      <PageActions>
        <div className="entry-editor-actions">
          <Button
            variant="primary"
            type="submit"
            form={formID}
            disabled={
              saving || loading || !draft.content || (!base && !key) || conflict
            }
          >
            {text.save}
          </Button>
          <Button
            variant="outline"
            type="button"
            disabled={saving}
            onClick={() => {
              if (discardChanges()) onCancel();
            }}
          >
            {text.cancel}
          </Button>
        </div>
      </PageActions>
      <h2>{base ? text.edit : text.newMemory}</h2>
      {base && (
        <p className="entry-note">{text.baseRevision(base.memory.revision)}</p>
      )}
      {message && <Note error>{message}</Note>}
      {loading && !message && <Note>{text.loading}</Note>}
      <form
        id={formID}
        onChange={() => {
          dirty.current = true;
        }}
        onSubmit={(event) => {
          event.preventDefault();
          void save();
        }}
      >
        <fieldset disabled={saving || loading}>
          <div className="entry-editor__fields">
            {!base && (
              <>
                <Text
                  label={text.key}
                  value={key}
                  set={setKey}
                  hint={text.keyHint}
                />
                <Choice
                  label={text.scope}
                  value={scope.kind}
                  options={["project", "element", "run", "workflow"]}
                  optionLabel={text.scopeKind}
                  set={(kind) => {
                    dirty.current = true;
                    setScope({ kind: kind as Scope["kind"] });
                  }}
                />
                {scope.kind === "element" && (
                  <Text
                    label={text.elementType}
                    value={scope.type ?? ""}
                    set={(type) => setScope({ ...scope, type })}
                  />
                )}
                {scope.kind !== "project" && (
                  <Text
                    label={
                      scope.kind === "run"
                        ? text.runId
                        : scope.kind === "workflow"
                          ? text.workflowId
                          : text.elementId
                    }
                    value={scope.id ?? ""}
                    set={(id) => setScope({ ...scope, id })}
                  />
                )}
              </>
            )}
            <Text
              label={text.title}
              value={draft.title ?? ""}
              set={(title) => setDraft({ ...draft, title })}
            />
            <Text
              label={text.language}
              value={draft.language ?? ""}
              set={(language) => setDraft({ ...draft, language })}
              hint={text.languageHint}
            />
            <Choice
              label={text.format}
              value={draft.mediaType}
              options={["text/markdown", "text/plain"]}
              set={(mediaType) => {
                dirty.current = true;
                setDraft({ ...draft, mediaType });
              }}
            />
          </div>
          <label className="ds-field entry-editor__content">
            <span className="ds-field__label">{text.content}</span>
            <textarea
              aria-label={text.memoryContent}
              value={draft.content}
              onChange={(event) => {
                if (
                  event.target.value.length * 3 > memoryEditorBytes &&
                  new TextEncoder().encode(event.target.value).length >
                    memoryEditorBytes
                ) {
                  setMessage(text.tooLarge);
                  return;
                }
                setDraft({ ...draft, content: event.target.value });
              }}
            />
          </label>
          <ReferenceFields
            refs={draft.refs ?? []}
            change={(refs) => {
              dirty.current = true;
              setDraft({ ...draft, refs });
            }}
          />
        </fieldset>
      </form>
      {conflict && (
        <section
          className="entry-comparison"
          aria-label={text.conflict}
        >
          <Note>{text.draftPreserved}</Note>
          <Button
            variant="outline"
            type="submit"
            disabled={comparing}
            onClick={() => void compare()}
          >
            {text.compare}
          </Button>
          {comparison && (
            <>
              <h3>{text.currentRevision(comparison.memory.revision)}</h3>
              <p>
                {comparison.memory.title || comparison.memory.key} ·{" "}
                {stateLabel(comparison.memory.state)} ·{" "}
                {comparison.memory.language} ·{" "}
                {comparison.memory.mediaType}
              </p>
              <pre className="entry-text">{comparison.content}</pre>
              {!!comparison.memory.refs?.length && (
                <ul>
                  {comparison.memory.refs.map((ref, at) => (
                    <li key={at}>
                      <EntryLink href={ref.url}>
                        {[ref.type, ref.id].filter(Boolean).join("/") ||
                          ref.url}
                      </EntryLink>
                    </li>
                  ))}
                </ul>
              )}
              <Button
                variant="outline"
                type="submit"
                onClick={() => {
                  setBase(comparison);
                  setConflict(false);
                  setComparison(undefined);
                  setMessage("");
                }}
              >
                {text.useBase(comparison.memory.revision)}
              </Button>
            </>
          )}
        </section>
      )}
    </section>
  );
}

function ReferenceFields({
  refs,
  change,
}: {
  refs: Reference[];
  change: (refs: Reference[]) => void;
}) {
  const text = useMessages(messages);
  const update = (at: number, key: keyof Reference, value: string) =>
    change(
      refs.map((ref, index) =>
        index === at ? { ...ref, [key]: value || undefined } : ref,
      ),
    );
  return (
    <section aria-label={text.references}>
      <h3>{text.referencesTitle}</h3>
      {refs.map((ref, at) => (
        <div className="entry-refs" key={at}>
          <Text
            label={text.referenceType(at + 1)}
            value={ref.type ?? ""}
            set={(value) => update(at, "type", value)}
          />
          <Text
            label={text.referenceId(at + 1)}
            value={ref.id ?? ""}
            set={(value) => update(at, "id", value)}
          />
          <Text
            label={text.referenceUrl(at + 1)}
            value={ref.url ?? ""}
            set={(value) => update(at, "url", value)}
          />
          <Button
            variant="outline"
            type="button"
            onClick={() => change(refs.filter((_, index) => index !== at))}
          >
            {text.removeReference(at + 1)}
          </Button>
        </div>
      ))}
      <Button
        variant="outline"
        type="button"
        onClick={() => change([...refs, {}])}
      >
        {text.addReference}
      </Button>
    </section>
  );
}

const messages = defineMessages({
  en: {
    discard: "Discard unsaved memory changes?",
    reopen: (error: string) => `${error} Reopen the editor to retry.`,
    missingEtag: "The current memory did not include an ETag.",
    editor: "Memory editor",
    save: "Save memory",
    cancel: "Cancel",
    edit: "Edit memory",
    newMemory: "New memory",
    baseRevision: (revision: number) => `Base revision ${revision}`,
    loading: "Loading the complete revision…",
    key: "Memory key",
    keyHint: "Lowercase letters and digits separated by hyphens.",
    scope: "Memory scope",
    scopeKind: (kind: string) => kind,
    elementType: "Element type",
    runId: "Run ID",
    elementId: "Element ID",
    workflowId: "Workflow ID",
    title: "Title",
    language: "Language",
    languageHint: "Leave blank to use the ordos documentation language.",
    format: "Format",
    content: "Content",
    memoryContent: "Memory content",
    tooLarge:
      "The editor supports content up to 8 MiB. Use the CLI for larger memories.",
    conflict: "Resolve edit conflict",
    draftPreserved:
      "Your draft is preserved. Compare the current revision before choosing a new base.",
    compare: "Compare current revision",
    currentRevision: (revision: number) => `Current revision ${revision}`,
    useBase: (revision: number) => `Use revision ${revision} as edit base`,
    references: "Memory references",
    referencesTitle: "References",
    referenceType: (n: number) => `Reference ${n} type`,
    referenceId: (n: number) => `Reference ${n} ID`,
    referenceUrl: (n: number) => `Reference ${n} URL`,
    removeReference: (n: number) => `Remove reference ${n}`,
    addReference: "Add reference",
  },
  fr: {
    discard: "Abandonner les modifications non enregistrées de la mémoire ?",
    reopen: (error) => `${error} Rouvrez l'éditeur pour réessayer.`,
    missingEtag: "La mémoire actuelle ne comportait pas d'ETag.",
    editor: "Éditeur de mémoire",
    save: "Enregistrer la mémoire",
    cancel: "Annuler",
    edit: "Modifier la mémoire",
    newMemory: "Nouvelle mémoire",
    baseRevision: (revision) => `Révision de base ${revision}`,
    loading: "Chargement de la révision complète…",
    key: "Clé de la mémoire",
    keyHint: "Lettres minuscules et chiffres séparés par des tirets.",
    scope: "Portée de la mémoire",
    scopeKind: (kind) =>
      kind === "project"
        ? "projet"
        : kind === "element"
          ? "élément"
          : kind,
    elementType: "Type d'élément",
    runId: "ID du run",
    elementId: "ID de l'élément",
    workflowId: "ID du workflow",
    title: "Titre",
    language: "Langue",
    languageHint:
      "Laissez vide pour utiliser la langue de documentation d'ordos.",
    format: "Format",
    content: "Contenu",
    memoryContent: "Contenu de la mémoire",
    tooLarge:
      "L'éditeur accepte un contenu jusqu'à 8 Mio. Utilisez la CLI pour les mémoires plus volumineuses.",
    conflict: "Résoudre le conflit de modification",
    draftPreserved:
      "Votre brouillon est conservé. Comparez la révision actuelle avant de choisir une nouvelle base.",
    compare: "Comparer la révision actuelle",
    currentRevision: (revision) => `Révision actuelle ${revision}`,
    useBase: (revision) =>
      `Utiliser la révision ${revision} comme base de modification`,
    references: "Références de la mémoire",
    referencesTitle: "Références",
    referenceType: (n) => `Type de la référence ${n}`,
    referenceId: (n) => `ID de la référence ${n}`,
    referenceUrl: (n) => `URL de la référence ${n}`,
    removeReference: (n) => `Retirer la référence ${n}`,
    addReference: "Ajouter une référence",
  },
});

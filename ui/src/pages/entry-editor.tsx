import { useId, useRef, useState, type ReactElement } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useBlocker, useNavigate } from "@tanstack/react-router";
import { Button } from "../../../design-system/src/components/Button";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import type {
  TextEntryDetail,
  TextEntryDocument,
  TextEntryReference,
  TextEntrySource,
} from "../api/contract";
import {
  entryRoute,
  readEntry,
  readGlobal,
  writeEntry,
  type Collection,
  type EntryLocation,
} from "../api/entries";
import { errorMessage } from "../api/errors";
import { AsyncTextDiff } from "../parts/async-text-diff";
import { Choice, Text, TextArea } from "../parts/field";
import { Note } from "../parts/note";
import { PageActions } from "../shell/actions";
import { useAllowed } from "../shell/permissions";
import { useApiQuery } from "../shell/queries";
import { refreshEntries } from "./entries";
import "./entries.css";

export function NewEntry({
  location,
}: {
  location: EntryLocation;
}): ReactElement {
  const navigate = useNavigate();
  return (
    <EntryEditor
      key={location.element}
      location={location}
      onClose={(key) =>
        void navigate(
          key === undefined
            ? {
                to:
                  location.collection === "memory" ? "/memories" : "/knowledge",
                search: { element: location.element },
              }
            : entryRoute(location, key),
        )
      }
    />
  );
}

// Writes an entry. `onClose` receives the key when it was saved.
export function EntryEditor({
  location,
  initial,
  onClose,
}: {
  location: EntryLocation;
  initial?: TextEntryDetail;
  onClose: (saved?: string) => void;
}): ReactElement {
  const form = useId();
  const cache = useQueryClient();
  const text = useMessages(messages);
  const [key, setKey] = useState(initial?.key ?? "");
  const [draft, setDraft] = useState<TextEntryDocument>(() => ({
    summary: initial?.summary ?? "",
    content: initial?.content ?? "",
    language: initial?.language,
    mediaType: initial?.mediaType ?? "text/markdown",
    source:
      initial?.source ??
      (location.collection === "knowledge" ? { name: "", id: "" } : undefined),
    refs: initial?.refs,
  }));
  // The version the save replaces. A conflict moves it to the one compared.
  const [replaced, setReplaced] = useState(initial);
  const [conflict, setConflict] = useState<TextEntryDetail>();
  const [saving, setSaving] = useState(false);
  const [failure, setFailure] = useState("");
  const dirty = useRef(false);
  const canReadGlobal = useAllowed()("read-memories");
  const compareGlobal = replaced?.stale && canReadGlobal;
  const global = useApiQuery(
    ["entry", "global", key],
    () => readGlobal(key),
    () => false,
    !compareGlobal,
  );

  const change = (changed: Partial<TextEntryDocument>) => {
    dirty.current = true;
    setDraft((draft) => ({ ...draft, ...changed }));
  };
  const discard = () => !dirty.current || window.confirm(text.discard);
  useBlocker({
    shouldBlockFn: () => !discard(),
    enableBeforeUnload: () => dirty.current,
  });

  async function save(): Promise<void> {
    if (saving || conflict || !ready) return;
    setSaving(true);
    setFailure("");
    try {
      const answer = await writeEntry(location, key, draft, {
        etag: replaced?.etag,
        // What the writer compared with, so the entry is no longer stale.
        base: compareGlobal && global?.ok ? global.value.revision : undefined,
      });
      if (answer.ok) {
        dirty.current = false;
        await refreshEntries(cache);
        onClose(key);
        return;
      }
      setFailure(errorMessage(answer.error));
      if (replaced && answer.error.code === "REVISION_CONFLICT") {
        const current = await readEntry(location, key);
        if (current.ok) setConflict(current.value);
        else setFailure(errorMessage(current.error));
      }
    } finally {
      setSaving(false);
    }
  }

  const { source } = draft;
  const ready =
    (!compareGlobal || global !== undefined) &&
    key !== "" &&
    draft.summary !== "" &&
    draft.content !== "" &&
    (!source || (source.name !== "" && source.id !== ""));
  return (
    <section className="entry-editor" aria-label={text.editor}>
      <PageActions>
        <div className="entry-editor-actions">
          <Button
            variant="primary"
            type="submit"
            form={form}
            disabled={saving || !ready || conflict !== undefined}
          >
            {text.save}
          </Button>
          <Button
            variant="outline"
            type="button"
            disabled={saving}
            onClick={() => {
              if (!discard()) return;
              dirty.current = false;
              onClose();
            }}
          >
            {text.cancel}
          </Button>
        </div>
      </PageActions>
      <h2>{initial ? initial.key : text.create(location.collection)}</h2>
      {location.element && (
        <p className="entry-note">{text.forElement(location.element)}</p>
      )}
      {failure && <Note error>{failure}</Note>}
      {conflict && (
        <section className="entry-comparison" aria-label={text.conflict}>
          <Note>{text.conflictHint}</Note>
          <AsyncTextDiff before={conflict.content} after={draft.content} />
          <Button
            variant="outline"
            type="button"
            onClick={() => {
              setReplaced(conflict);
              setConflict(undefined);
              setFailure("");
            }}
          >
            {text.replace(conflict.revision)}
          </Button>
        </section>
      )}
      {compareGlobal && (
        <section className="entry-comparison" aria-label={text.global}>
          <Note>{text.globalHint}</Note>
          {!global ? (
            <Note>{text.loading}</Note>
          ) : global.ok ? (
            <AsyncTextDiff
              before={global.value.content}
              after={draft.content}
            />
          ) : (
            <Note error>{errorMessage(global.error)}</Note>
          )}
        </section>
      )}
      <form
        id={form}
        onSubmit={(event) => {
          event.preventDefault();
          void save();
        }}
      >
        <fieldset disabled={saving}>
          <div className="entry-editor__fields">
            {!initial && (
              <Text
                label={text.key}
                value={key}
                set={(key) => {
                  dirty.current = true;
                  setKey(key);
                }}
                hint={text.keyHint}
                required
              />
            )}
            <Text
              label={text.summary}
              value={draft.summary}
              set={(summary) => change({ summary })}
              hint={text.summaryHint}
              required
            />
            <Text
              label={text.language}
              value={draft.language ?? ""}
              set={(language) => change({ language: language || undefined })}
              hint={text.languageHint}
            />
            <Choice
              label={text.format}
              value={draft.mediaType ?? "text/markdown"}
              options={["text/markdown", "text/plain"]}
              optionLabel={(type) =>
                type === "text/plain" ? text.plain : "Markdown"
              }
              set={(type) =>
                change({
                  mediaType:
                    type === "text/plain" ? "text/plain" : "text/markdown",
                })
              }
            />
          </div>
          {source && (
            <SourceFields
              source={source}
              change={(source) => change({ source })}
            />
          )}
          <div className="entry-editor__content">
            <TextArea
              label={text.content}
              value={draft.content}
              set={(content) => change({ content })}
              rows={20}
            />
          </div>
          <ReferenceFields
            refs={draft.refs ?? []}
            change={(refs) => change({ refs })}
          />
        </fieldset>
      </form>
    </section>
  );
}

function SourceFields({
  source,
  change,
}: {
  source: TextEntrySource;
  change: (source: TextEntrySource) => void;
}): ReactElement {
  const text = useMessages(messages);
  return (
    <section aria-label={text.source}>
      <h3>{text.source}</h3>
      <div className="entry-refs">
        <Text
          label={text.sourceName}
          value={source.name}
          set={(name) => change({ ...source, name })}
          required
        />
        <Text
          label={text.sourceId}
          value={source.id}
          set={(id) => change({ ...source, id })}
          required
        />
        <Text
          label={text.sourceUrl}
          value={source.url ?? ""}
          set={(url) => change({ ...source, url: url || undefined })}
        />
        <Text
          label={text.sourceVersion}
          value={source.version ?? ""}
          set={(version) =>
            change({ ...source, version: version || undefined })
          }
        />
      </div>
    </section>
  );
}

function ReferenceFields({
  refs,
  change,
}: {
  refs: TextEntryReference[];
  change: (refs: TextEntryReference[]) => void;
}): ReactElement {
  const text = useMessages(messages);
  const update = (at: number, field: keyof TextEntryReference, value: string) =>
    change(
      refs.map((ref, index) =>
        index === at ? { ...ref, [field]: value || undefined } : ref,
      ),
    );
  return (
    <section aria-label={text.references}>
      <h3>{text.references}</h3>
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
    loading: "Loading…",
    discard: "Discard your unsaved changes?",
    editor: "Entry editor",
    save: "Save",
    cancel: "Cancel",
    create: (of: Collection): string =>
      of === "memory" ? "New memory" : "New knowledge entry",
    forElement: (element: string) =>
      `Only the runs of ${element} will see this version.`,
    conflict: "Edit conflict",
    conflictHint:
      "Someone changed this entry while you were editing. Review the differences below, then confirm that you want to replace the latest revision before saving.",
    replace: (revision: number) => `Replace revision ${revision}`,
    global: "Difference with global memory",
    globalHint:
      "Global memory has changed since this version was saved. Review the differences below. Saving marks this version as up to date with global memory.",
    key: "Key",
    keyHint:
      "Lowercase letters, digits and hyphens. Use / to group entries, as in guides/deployment.",
    summary: "Summary",
    summaryHint:
      "One sentence, which jobs read to decide whether to open the entry.",
    language: "Language",
    languageHint: "Leave blank for the project's documentation language.",
    format: "Format",
    plain: "Plain text",
    content: "Content",
    source: "Source",
    sourceName: "Source name",
    sourceId: "ID in the source",
    sourceUrl: "Source URL",
    sourceVersion: "Source version",
    references: "References",
    referenceType: (n: number) => `Reference ${n} type`,
    referenceId: (n: number) => `Reference ${n} ID`,
    referenceUrl: (n: number) => `Reference ${n} URL`,
    removeReference: (n: number) => `Remove reference ${n}`,
    addReference: "Add reference",
  },
  fr: {
    loading: "Chargement…",
    discard: "Abandonner vos modifications non enregistrées ?",
    editor: "Éditeur d'entrée",
    save: "Enregistrer",
    cancel: "Annuler",
    create: (of) =>
      of === "memory" ? "Nouvelle mémoire" : "Nouvelle connaissance",
    forElement: (element) =>
      `Seuls les runs de ${element} verront cette version.`,
    conflict: "Conflit de modification",
    conflictHint:
      "Quelqu'un a changé cette entrée pendant votre modification. Voici ce que votre version change dans la sienne ; modifiez-la ci-dessous, puis enregistrez.",
    replace: (revision) => `Remplacer la révision ${revision}`,
    global: "Différence avec la mémoire globale",
    globalHint:
      "La mémoire globale a changé depuis l'écriture de cette version. Voici ce que cette version y change. Enregistrer indique que vous en avez tenu compte.",
    key: "Clé",
    keyHint:
      "Minuscules, chiffres et tirets. Utilisez / pour regrouper les entrées, comme guides/deployment.",
    summary: "Résumé",
    summaryHint:
      "Une phrase, que les jobs lisent pour décider d'ouvrir ou non l'entrée.",
    language: "Langue",
    languageHint: "Laissez vide pour la langue de documentation du projet.",
    format: "Format",
    plain: "Texte brut",
    content: "Contenu",
    source: "Source",
    sourceName: "Nom de la source",
    sourceId: "ID dans la source",
    sourceUrl: "URL de la source",
    sourceVersion: "Version de la source",
    references: "Références",
    referenceType: (n) => `Type de la référence ${n}`,
    referenceId: (n) => `ID de la référence ${n}`,
    referenceUrl: (n) => `URL de la référence ${n}`,
    removeReference: (n) => `Retirer la référence ${n}`,
    addReference: "Ajouter une référence",
  },
});

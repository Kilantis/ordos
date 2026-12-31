import { Button } from "../../../design-system/src/components/Button";
import { useEffect, useId, useRef, useState } from "react";
import type { ReactElement } from "react";
import { documentSections } from "./document";
import type { DocumentSection } from "./document";
import {
  currentLocale,
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";
import "./prompts.css";

// `readOnly` keeps the text from changing; the sections, the expanded view
// and the preview stay available.
export function PromptEditor({
  body,
  set,
  label,
  compact = false,
  readOnly = false,
}: {
  body: string;
  // Names the text written; "Prompt document" by default.
  label?: string;
  compact?: boolean;
  readOnly?: boolean;
  set: (body: string) => void;
}): ReactElement {
  const text = useMessages(messages);
  const bodyId = useId();
  const [expanded, expand] = useState(false);
  const dialog = useRef<HTMLDialogElement>(null);
  const opener = useRef<HTMLButtonElement>(null);
  const wasExpanded = useRef(false);
  useEffect(() => {
    if (expanded) {
      dialog.current?.showModal();
      wasExpanded.current = true;
    } else if (wasExpanded.current) {
      opener.current?.focus();
      wasExpanded.current = false;
    }
  }, [expanded]);
  // Section offsets only apply to the text from which they were computed.
  const [selection, select] = useState<DocumentSection & { body: string }>();
  const selected = selection?.body === body ? selection : undefined;
  const [preview, showPreview] = useState(false);
  const sections = documentSections(body);
  const showSections =
    (!compact || expanded) && (sections.length > 1 || selected !== undefined);
  const section = !compact || expanded ? selected : undefined;
  const value = section ? body.slice(section.start, section.end) : body;
  const content = (
    <div
      className={
        compact && !expanded
          ? "prompt-editor prompt-editor--compact"
          : "prompt-editor"
      }
    >
      <div className="prompt-editor__toolbar">
        <span>
          {text.summary(
            body.length.toLocaleString(currentLocale()),
            sections.length,
          )}
        </span>
        <div className="prompt-actions">
          <Button
            ref={opener}
            type="button"
            onClick={() => {
              if (expanded && compact) select(undefined);
              expand(!expanded);
            }}
          >
            {expanded ? text.collapse : text.expand}
          </Button>
          <Button
            type="button"
            aria-pressed={preview}
            onClick={() => showPreview(!preview)}
          >
            {preview ? text.backToWriting : text.readPreview}
          </Button>
        </div>
      </div>
      <div
        className={`prompt-editor__layout${showSections ? " prompt-editor__layout--sections" : ""}`}
      >
        {showSections && (
          <nav className="prompt-outline" aria-label={text.sections}>
            <button
              type="button"
              aria-pressed={!section}
              onClick={() => select(undefined)}
            >
              {text.wholeDocument}
            </button>
            {sections.map((one, at) => (
              <button
                type="button"
                key={at}
                aria-pressed={selected?.start === one.start}
                onClick={() => select({ ...one, body })}
              >
                {one.title}
              </button>
            ))}
          </nav>
        )}
        {preview ? (
          <article className="prompt-preview" aria-label={text.preview}>
            {documentSections(value).map((one, at) => {
              const text = value.slice(one.start, one.end);
              const content = one.level
                ? text.slice(text.indexOf("\n") + 1)
                : text;
              return (
                <section key={at}>
                  {one.level > 0 && <h3>{one.title}</h3>}
                  <div>{one.level && !text.includes("\n") ? "" : content}</div>
                </section>
              );
            })}
          </article>
        ) : (
          <div className="prompt-writing">
            <label htmlFor={bodyId}>
              {section ? text.writing(section.title) : (label ?? text.document)}
            </label>
            <textarea
              id={bodyId}
              placeholder={text.placeholder}
              spellCheck={false}
              readOnly={readOnly}
              value={value}
              onChange={(event) => {
                const next = event.target.value;
                // Keep the next heading on its own line when editing an interior section.
                const replacement =
                  section && section.end < body.length && !next.endsWith("\n")
                    ? `${next}\n`
                    : next;
                if (!section) {
                  set(next);
                  return;
                }
                const updated =
                  body.slice(0, section.start) + replacement + body.slice(section.end);
                select({
                  ...section,
                  body: updated,
                  end: section.start + replacement.length,
                });
                set(updated);
              }}
            />
            {!compact && (
              <span className="fld__n">{text.markdown}</span>
            )}
          </div>
        )}
      </div>
    </div>
  );
  return expanded ? (
    <dialog
      className="prompt-dialog"
      ref={dialog}
      aria-label={text.expanded}
      onClose={() => {
        if (compact) select(undefined);
        expand(false);
      }}
    >
      {content}
    </dialog>
  ) : (
    content
  );
}

const messages = defineMessages({
  en: {
    summary: (characters: string, sections: number) =>
      `${characters} characters · ${sections} ${sections === 1 ? "section" : "sections"}`,
    collapse: "Close expanded editor",
    expand: "Expand editor",
    backToWriting: "Back to writing",
    readPreview: "Read preview",
    sections: "Prompt sections",
    wholeDocument: "Whole document",
    preview: "Prompt preview",
    writing: (title: string) => `Writing: ${title}`,
    document: "Prompt document",
    placeholder:
      "Describe the task, the context to read, constraints, and the expected result…",
    markdown: "Markdown supported. Instructions are passed as written.",
    expanded: "Expanded prompt editor",
  },
  fr: {
    summary: (characters, sections) =>
      `${characters} caractères · ${sections} ${sections <= 1 ? "section" : "sections"}`,
    collapse: "Fermer l'éditeur agrandi",
    expand: "Agrandir l'éditeur",
    backToWriting: "Revenir à l'écriture",
    readPreview: "Afficher l'aperçu",
    sections: "Sections du prompt",
    wholeDocument: "Document entier",
    preview: "Aperçu du prompt",
    writing: (title) => `Rédaction : ${title}`,
    document: "Document du prompt",
    placeholder:
      "Décrivez la tâche, le contexte à lire, les contraintes et le résultat attendu…",
    markdown:
      "Markdown pris en charge. Les instructions sont transmises telles quelles.",
    expanded: "Éditeur de prompt agrandi",
  },
});

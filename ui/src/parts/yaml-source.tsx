import { Button } from "../../../design-system/src/components/Button";
import { useEffect, useRef, useState } from "react";
import {
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";

export interface YamlBuffer {
  text: string;
  error: string;
}

export function YamlSourceEditor({
  filename,
  editable,
  initial,
  buffer,
  retain,
  dirty,
  apply,
}: {
  filename: string;
  editable: boolean;
  initial: YamlBuffer;
  buffer?: YamlBuffer;
  retain?: (buffer: YamlBuffer | undefined) => void;
  dirty?: (value: boolean) => void;
  apply: (text: string) => void;
}) {
  const labels = useMessages(messages);
  const [copied, setCopied] = useState(false);
  const [base, setBase] = useState(initial.text);
  const [text, setText] = useState(buffer?.text ?? initial.text);
  const [error, setError] = useState(buffer?.error ?? initial.error);
  const source = buffer?.text ?? initial.text;
  const previousSource = useRef(source);
  const applying = useRef(false);
  useEffect(() => {
    // Keep typed formatting until a form edit or cancellation replaces the source.
    if (previousSource.current !== source && !applying.current && !buffer) {
      setText(initial.text);
      setBase(initial.text);
      setError(initial.error);
    }
    previousSource.current = source;
    applying.current = false;
  });
  return (
    <section className="selection-source" aria-label={labels.editor}>
      <textarea
        aria-label={labels.yaml}
        spellCheck={false}
        value={text}
        readOnly={!editable}
        disabled={!!initial.error}
        onChange={(e) => {
          setText(e.target.value);
          setCopied(false);
          try {
            applying.current = true;
            apply(e.target.value);
            retain?.(undefined);
            setBase(e.target.value);
            setError("");
            dirty?.(false);
          } catch (reason) {
            const message =
              reason instanceof Error ? reason.message : labels.invalid;
            setError(message);
            dirty?.(true);
            retain?.({ text: e.target.value, error: message });
          }
        }}
      />
      <div className="source-actions">
        <Button
          variant="outline"
          type="button"
          disabled={!!initial.error}
          onClick={() => {
            if (!navigator.clipboard) {
              setError(labels.noClipboard);
              return;
            }
            void navigator.clipboard
              .writeText(text)
              .then(() => setCopied(true))
              .catch(() => setError(labels.noClipboard));
          }}
        >
          {copied ? labels.copied : labels.copy}
        </Button>
        {!initial.error && (
          <a
            className="ds-button ds-button--outline"
            download={filename}
            href={`data:text/yaml;charset=utf-8,${encodeURIComponent(text)}`}
          >
            {labels.download}
          </a>
        )}
        <Button
          variant="outline"
          type="button"
          disabled={text === base}
          onClick={() => {
            applying.current = true;
            setText(base);
            dirty?.(false);
            retain?.(undefined);
            setError("");
          }}
        >
          {labels.discard}
        </Button>
      </div>
      {error && <p role="alert">{error}</p>}
    </section>
  );
}

const messages = defineMessages({
  en: {
    editor: "Selection file editor",
    yaml: "Selection YAML",
    invalid: "Invalid document.",
    noClipboard: "Clipboard unavailable. Download the YAML instead.",
    copied: "Copied",
    copy: "Copy YAML",
    download: "Download YAML",
    discard: "Discard source edits",
  },
  fr: {
    editor: "Éditeur du fichier de sélection",
    yaml: "YAML de la sélection",
    invalid: "Document invalide.",
    noClipboard: "Presse-papiers indisponible. Téléchargez plutôt le YAML.",
    copied: "Copié",
    copy: "Copier le YAML",
    download: "Télécharger le YAML",
    discard: "Abandonner les modifications de la source",
  },
});

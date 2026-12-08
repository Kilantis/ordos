import { useEffect, useState } from "react";
import type { ReactElement } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Button } from "../../../design-system/src/components/Button";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import { errorMessage } from "../api/errors";
import {
  configurationFiles,
  syncConfiguration,
  type ConfigurationSubject,
  type ConfigurationSyncResult,
} from "../api/configuration";
import { Note } from "../parts/note";
import { useApiQuery } from "../shell/queries";
import type { ConfigurationEditState } from "./configuration-editor";
import { ConfigurationChanges } from "./configuration-changes";
import "./configuration-source.css";

// A configuration page as its file. When editable, saving applies the file to
// the whole page: an entry taken out is removed and a setting taken out
// returns to its default, after the changes are reviewed.
export function ConfigurationSource({
  subject,
  editable,
  applied,
  onEditStateChange,
}: {
  subject: ConfigurationSubject;
  editable: boolean;
  // Called once changes are applied, for the page to read its data again.
  applied?: () => void;
  onEditStateChange?: (state: ConfigurationEditState) => void;
}): ReactElement {
  const text = useMessages(messages);
  const cache = useQueryClient();
  const answer = useApiQuery(
    ["configuration-file", subject],
    () => configurationFiles([subject]),
    () => false,
  );
  const [file, stored] = answer?.ok
    ? (Object.entries(answer.value.files)[0] ?? ["", ""])
    : ["", ""];
  const [edited, setEdited] = useState<string>();
  const [planned, setPlanned] = useState<ConfigurationSyncResult>();
  const [reviewed, setReviewed] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState<{
    text: string;
    error: boolean;
  }>();
  const [copied, setCopied] = useState(false);
  const shown = edited ?? stored;
  useEffect(() => setCopied(false), [shown]);
  const dirty = editable && edited !== undefined && edited !== stored;
  useEffect(() => {
    onEditStateChange?.({ dirty, busy });
  }, [dirty, busy, onEditStateChange]);

  async function preview(): Promise<void> {
    setBusy(true);
    setMessage(undefined);
    const content = shown;
    try {
      const preview = await syncConfiguration({
        files: { [file]: content },
        replace: true,
        dryRun: true,
      });
      if (!preview.ok) {
        setMessage({ text: errorMessage(preview.error), error: true });
        return;
      }
      setReviewed(content);
      setPlanned(preview.value);
    } finally {
      setBusy(false);
    }
  }

  if (answer === undefined) return <Note>{text.reading}</Note>;
  if (!answer.ok) return <Note error>{errorMessage(answer.error)}</Note>;
  return (
    <section className="configuration-source" aria-label={file}>
      <textarea
        aria-label={text.content(file)}
        spellCheck={false}
        readOnly={!editable || busy || planned !== undefined}
        value={shown}
        onChange={(event) => {
          setEdited(event.target.value);
          setMessage(undefined);
        }}
      />
      <div className="configuration-source__actions">
        {editable && (
          <>
            <Button
              variant="primary"
              disabled={busy || edited === undefined || edited === stored}
              onClick={() => void preview()}
            >
              {text.review}
            </Button>
            <Button
              disabled={busy || edited === undefined}
              onClick={() => {
                setEdited(undefined);
                setMessage(undefined);
              }}
            >
              {text.cancel}
            </Button>
          </>
        )}
        <Button
          variant="outline"
          onClick={() => {
            if (!navigator.clipboard) {
              setMessage({ text: text.noClipboard, error: true });
              return;
            }
            void navigator.clipboard
              .writeText(shown)
              .then(() => setCopied(true))
              .catch(() => setMessage({ text: text.noClipboard, error: true }));
          }}
        >
          {copied ? text.copied : text.copy}
        </Button>
        <a
          className="ds-button ds-button--outline"
          download={file}
          href={`data:text/yaml;charset=utf-8,${encodeURIComponent(shown)}`}
        >
          {text.download}
        </a>
      </div>
      {!editable && (
        <p className="configuration-source__note">{text.readOnly(subject)}</p>
      )}
      {message && (
        <p
          className={message.error ? "draft-bar__failure" : "sub"}
          role={message.error ? "alert" : "status"}
        >
          {message.text}
        </p>
      )}
      <ConfigurationChanges
        planned={planned}
        close={() => setPlanned(undefined)}
        apply={async (ignore) => {
          setBusy(true);
          try {
            return await syncConfiguration({
              files: { [file]: reviewed! },
              replace: true,
              ignore,
              expectedRevision: planned!.revision,
            });
          } finally {
            setBusy(false);
          }
        }}
        applied={(result) => {
          setPlanned(undefined);
          if (result.applied) setEdited(undefined);
          setMessage({
            text: result.applied ? text.saved : text.notApplied,
            error: !result.applied,
          });
          void cache.invalidateQueries({
            queryKey: ["configuration-file"],
          });
          if (result.applied) applied?.();
        }}
      />
    </section>
  );
}

const messages = defineMessages({
  en: {
    reading: "Reading the configuration…",
    content: (file: string) => `Content of ${file}`,
    review: "Review the changes",
    cancel: "Cancel",
    copy: "Copy",
    copied: "Copied",
    download: "Download",
    noClipboard: "Clipboard unavailable. Download the file instead.",
    readOnly: (subject: string): string =>
      subject === "secrets" || subject === "registries"
        ? "Read only: values cannot be read back or written here. ordos config sync and Import read them from the environment or a .env file."
        : "Read only: changing this configuration requires its update permission.",
    saved: "Configuration applied.",
    notApplied: "Nothing was applied.",
  },
  fr: {
    reading: "Lecture de la configuration…",
    content: (file) => `Contenu de ${file}`,
    review: "Vérifier les changements",
    cancel: "Annuler",
    copy: "Copier",
    copied: "Copié",
    download: "Télécharger",
    noClipboard: "Presse-papiers indisponible. Téléchargez plutôt le fichier.",
    readOnly: (subject) =>
      subject === "secrets" || subject === "registries"
        ? "Lecture seule : les valeurs ne peuvent être ni relues ni saisies ici. ordos config sync et l'import les lisent dans l'environnement ou un fichier .env."
        : "Lecture seule : modifier cette configuration demande sa permission de mise à jour.",
    saved: "Configuration appliquée.",
    notApplied: "Rien n'a été appliqué.",
  },
});

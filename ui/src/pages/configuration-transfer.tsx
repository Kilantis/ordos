import { useId, useState } from "react";
import type { ReactElement } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Button } from "../../../design-system/src/components/Button";
import { Checkbox } from "../../../design-system/src/components/Checkbox";
import { Dialog } from "../../../design-system/src/components/Dialog";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import { errorMessage } from "../api/errors";
import {
  configurationExportUrl,
  applyConfiguration,
  type ConfigurationApply,
  type ConfigurationResult,
} from "../api/configuration";
import { ConfigurationChanges } from "./configuration-changes";
import { readText } from "./text-file";
import "./configuration-changes.css";

const archive = /\.(zip|tgz|tar\.gz)$/i;

// The project's whole configuration as files: exported as a ZIP archive, or
// imported from an archive or YAML files, with an optional .env file for the
// values of secrets and registry passwords.
export function ConfigurationTransfer(): ReactElement {
  const text = useMessages(messages);
  const cache = useQueryClient();
  const id = useId();
  const [selection, setSelection] = useState(0);
  const [open, setOpen] = useState(false);
  const [files, setFiles] = useState<File[]>([]);
  const [envFile, setEnvFile] = useState<File>();
  const [prune, setPrune] = useState(false);
  const [request, setRequest] = useState<ConfigurationApply>();
  const [planned, setPlanned] = useState<ConfigurationResult>();
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState<{
    text: string;
    error: boolean;
  }>();

  function reset(): void {
    setFiles([]);
    setEnvFile(undefined);
    setPrune(false);
    setRequest(undefined);
    setPlanned(undefined);
    setMessage(undefined);
  }

  function cancel(): void {
    reset();
    setOpen(false);
  }

  async function review(): Promise<void> {
    setBusy(true);
    setMessage(undefined);
    try {
      const archives = files.filter((file) => archive.test(file.name));
      if (archives.length > 1) {
        setMessage({ text: text.oneArchive, error: true });
        return;
      }
      const upload: ConfigurationApply = { files: {}, prune };
      for (const file of files)
        if (!archive.test(file.name)) {
          if (Object.hasOwn(upload.files!, file.name)) {
            setMessage({ text: text.duplicate(file.name), error: true });
            return;
          }
          upload.files![file.name] = await readText(file);
        }
      if (archives.length)
        upload.archive = base64(await archives[0].arrayBuffer());
      if (envFile) upload.envFile = await readText(envFile);
      const answer = await applyConfiguration({ ...upload, dryRun: true });
      if (!answer.ok) {
        setMessage({ text: errorMessage(answer.error), error: true });
        return;
      }
      setRequest(upload);
      setPlanned(answer.value);
    } catch (error) {
      setMessage({
        text: error instanceof Error ? error.message : String(error),
        error: true,
      });
    } finally {
      setBusy(false);
    }
  }

  return (
    <section className="card admin-card" aria-labelledby="configuration-title">
      <h2 id="configuration-title">{text.title}</h2>
      <p>{text.intro}</p>
      <div className="configuration-transfer__actions">
        <a
          className="ds-button ds-button--outline"
          href={configurationExportUrl()}
          download="configuration.zip"
        >
          {text.export}
        </a>
        <Button
          variant="outline"
          onClick={() => {
            reset();
            setSelection((key) => key + 1);
            setOpen(true);
          }}
        >
          {text.import}
        </Button>
      </div>
      {message && !open && (
        <p
          className={message.error ? "draft-bar__failure" : "sub"}
          role={message.error ? "alert" : "status"}
        >
          {message.text}
        </p>
      )}
      <Dialog
        key={selection}
        open={open && planned === undefined}
        title={text.importTitle}
        description={text.importDescription}
        onClose={cancel}
        beforeClose={() => !busy}
        footer={
          <>
            <Button disabled={busy} onClick={cancel}>
              {text.cancel}
            </Button>
            <Button
              variant="primary"
              disabled={busy || files.length === 0}
              onClick={() => void review()}
            >
              {busy ? text.reading : text.review}
            </Button>
          </>
        }
      >
        <div className="ds-field">
          <label className="ds-field__label" htmlFor={`${id}-files`}>
            {text.files}
          </label>
          <input
            id={`${id}-files`}
            type="file"
            disabled={busy}
            multiple
            accept=".zip,.tgz,.tar.gz,.yaml,.yml,.json"
            onChange={(event) => setFiles(Array.from(event.target.files ?? []))}
          />
        </div>
        <div className="ds-field">
          <label className="ds-field__label" htmlFor={`${id}-env`}>
            {text.env}
          </label>
          <input
            id={`${id}-env`}
            type="file"
            disabled={busy}
            aria-describedby={`${id}-env-hint`}
            onChange={(event) => setEnvFile(event.target.files?.[0])}
          />
          <span id={`${id}-env-hint`} className="ds-field__hint">
            {text.envHint}
          </span>
        </div>
        <Checkbox
          label={text.prune}
          disabled={busy}
          checked={prune}
          onChange={(event) => setPrune(event.target.checked)}
        />
        {open && message?.error && (
          <p className="draft-bar__failure" role="alert">
            {message.text}
          </p>
        )}
      </Dialog>
      <ConfigurationChanges
        planned={planned}
        close={() => {
          setRequest(undefined);
          setPlanned(undefined);
        }}
        apply={(ignore) =>
          applyConfiguration({
            ...request!,
            ignore,
            expectedRevision: planned!.revision,
          })
        }
        applied={(result) => {
          setPlanned(undefined);
          setOpen(false);
          setRequest(undefined);
          setFiles([]);
          setEnvFile(undefined);
          setMessage({
            text: result.applied ? text.imported : text.notApplied,
            error: !result.applied,
          });
          for (const key of [
            "parameters",
            "parameter",
            "secrets",
            "registries",
            "model-prices",
            "settings",
            "configuration-file",
          ])
            void cache.invalidateQueries({ queryKey: [key] });
        }}
      />
    </section>
  );
}

function base64(buffer: ArrayBuffer): string {
  const bytes = new Uint8Array(buffer);
  let binary = "";
  for (let at = 0; at < bytes.length; at += 0x8000)
    binary += String.fromCharCode(...bytes.subarray(at, at + 0x8000));
  return btoa(binary);
}

const messages = defineMessages({
  en: {
    title: "Configuration",
    intro:
      "Parameters, secret names, registries, model prices and execution, indexing, lifecycle and audit settings, as the files ordos apply reads.",
    export: "Export the configuration",
    import: "Import a configuration",
    importTitle: "Import a configuration",
    importDescription:
      "Choose YAML or JSON files, or a ZIP or tar.gz archive of a project folder. A setting that a settings file leaves out returns to its default. The changes are listed for review before anything is applied.",
    files: "Configuration files (ZIP, tar.gz, YAML or JSON)",
    env: ".env file (optional)",
    envHint:
      "NAME=value lines giving the values of secrets and registry passwords. Without them, an existing secret is kept.",
    prune:
      "Also delete the entries these files do not declare, among the types they hold",
    oneArchive: "Choose one archive at most.",
    duplicate: (name: string) =>
      `Two files are named ${name}. Choose an archive to preserve their paths.`,
    cancel: "Cancel",
    reading: "Reading…",
    review: "Review the changes",
    imported: "Configuration imported.",
    notApplied: "Nothing was applied.",
  },
  fr: {
    title: "Configuration",
    intro:
      "Paramètres, noms des secrets, registres, prix des modèles et réglages d'exécution, d'indexation, de cycle de vie et d'audit, sous forme des fichiers que lit ordos apply.",
    export: "Exporter la configuration",
    import: "Importer une configuration",
    importTitle: "Importer une configuration",
    importDescription:
      "Choisissez des fichiers YAML ou JSON, ou une archive ZIP ou tar.gz du dossier de projet. Un réglage absent d'un fichier de réglages revient à sa valeur par défaut. Les changements sont listés pour vérification avant toute application.",
    files: "Fichiers de configuration (ZIP, tar.gz, YAML ou JSON)",
    env: "Fichier .env (facultatif)",
    envHint:
      "Lignes NOM=valeur donnant les valeurs des secrets et des mots de passe des registres. Sans elles, un secret existant est conservé.",
    prune:
      "Supprimer aussi les éléments que ces fichiers ne déclarent pas, parmi les types qu'ils contiennent",
    oneArchive: "Choisissez au plus une archive.",
    duplicate: (name) =>
      `Deux fichiers portent le nom ${name}. Choisissez une archive pour conserver leurs chemins.`,
    cancel: "Annuler",
    reading: "Lecture…",
    review: "Vérifier les changements",
    imported: "Configuration importée.",
    notApplied: "Rien n'a été appliqué.",
  },
});

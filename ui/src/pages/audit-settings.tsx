import "./settings-sections.css";
import { useEffect, useState } from "react";
import type { ReactElement } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Button } from "../../../design-system/src/components/Button";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import { changeSettings, settings } from "../api/api";
import type { AuditClass } from "../api/audit";
import type { AuditSettings as Recorded } from "../api/contract";
import { errorMessage } from "../api/errors";
import { Checkbox } from "../parts/field";
import { ModeSwitch } from "../parts/mode-switch";
import { Note } from "../parts/note";
import { PageActions } from "../shell/actions";
import { useAllowed } from "../shell/permissions";
import { useApiQuery } from "../shell/queries";
import {
  useConfigurationEditor,
  type ConfigurationEditState,
} from "./configuration-editor";
import { ConfigurationSource } from "./configuration-source";

const classes: AuditClass[] = ["writes", "refusals", "reads"];

// What the audit records and where it writes it.
export function AuditSettings(): ReactElement {
  const can = useAllowed();
  const cache = useQueryClient();
  const text = useMessages(messages);
  const { yaml, showYaml, editStateChanged, guard } = useConfigurationEditor();
  const answer = useApiQuery(["settings"], settings, () => false);
  const editable = can("update-settings") === true;
  const changed = () => cache.invalidateQueries({ queryKey: ["settings"] });
  return (
    <div className="admin-layout admin-layout--one">
      {guard}
      <PageActions>
        <ModeSwitch yaml={yaml} show={showYaml} />
      </PageActions>
      {yaml && (
        <ConfigurationSource
          onEditStateChange={editStateChanged}
          subject="audit"
          editable={editable}
          applied={() => void changed()}
        />
      )}
      {!yaml && answer === undefined && <Note>{text.reading}</Note>}
      {!yaml && answer !== undefined && !answer.ok && (
        <Note error>{errorMessage(answer.error)}</Note>
      )}
      {!yaml && answer?.ok && (
        <Recording
          settings={answer.value.audit}
          editable={editable}
          onEditStateChange={editStateChanged}
          changed={changed}
        />
      )}
    </div>
  );
}

function Recording({
  settings,
  editable,
  onEditStateChange,
  changed,
}: {
  settings: Recorded;
  editable: boolean;
  onEditStateChange: (state: ConfigurationEditState) => void;
  changed: () => Promise<void>;
}): ReactElement {
  const text = useMessages(messages);
  const [draft, setDraft] = useState<Partial<Recorded>>({});
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState("");
  const recorded = draft.classes ?? settings.classes;
  const stdout = draft.stdout ?? settings.stdout;
  const classesChanged = classes.some(
    (one) => recorded.includes(one) !== settings.classes.includes(one),
  );
  const stdoutChanged = stdout !== settings.stdout;
  const dirty = classesChanged || stdoutChanged;
  useEffect(
    () => onEditStateChange({ dirty, busy }),
    [dirty, busy, onEditStateChange],
  );

  async function save(): Promise<void> {
    setBusy(true);
    setMessage("");
    try {
      const answer = await changeSettings({
        audit: {
          classes: classesChanged ? recorded : undefined,
          stdout: stdoutChanged ? stdout : undefined,
        },
      });
      if (!answer.ok) {
        setMessage(errorMessage(answer.error));
        return;
      }
      await changed();
      setDraft({});
      setMessage(text.updated);
    } finally {
      setBusy(false);
    }
  }

  return (
    <form
      className="card admin-card settings-form"
      aria-label={text.title}
      onSubmit={(event) => {
        event.preventDefault();
        if (dirty && !busy) void save();
      }}
    >
      <h2>{text.title}</h2>
      <p>{text.intro}</p>
      {message && <p role="status">{message}</p>}
      <fieldset className="settings-section">
        <legend>{text.requests}</legend>
        {classes.map((one) => (
          <Checkbox
            key={one}
            label={text[one]}
            hint={text[`${one}Hint`]}
            value={recorded.includes(one)}
            disabled={!editable || busy}
            set={(on) =>
              setDraft({
                ...draft,
                classes: classes.filter((other) =>
                  other === one ? on : recorded.includes(other),
                ),
              })
            }
          />
        ))}
      </fieldset>
      <fieldset className="settings-section">
        <legend>{text.output}</legend>
        <Checkbox
          label={text.stdout}
          hint={text.stdoutHint}
          value={stdout}
          disabled={!editable || busy}
          set={(on) => setDraft({ ...draft, stdout: on })}
        />
      </fieldset>
      {editable && (
        <Button variant="primary" type="submit" disabled={!dirty || busy}>
          {text.save}
        </Button>
      )}
    </form>
  );
}

const messages = defineMessages({
  en: {
    title: "Audit settings",
    intro:
      "The audit records who called ordos and with what result. A change applies to the requests that follow.",
    reading: "Reading the settings…",
    requests: "Recorded requests",
    writes: "Changes",
    writesHint: "Requests that change something, even when they fail.",
    refusals: "Refusals",
    refusalsHint:
      "Requests the caller had no permission for, and what jobs wrote to their context without the right to keep it.",
    reads: "Reads",
    readsHint: "Every page an operator opens adds several records.",
    output: "Output",
    stdout: "Write the records to the server's output",
    stdoutHint:
      "One line per record, after ORDOS-AUDIT, for a log collector. The records are also kept in ordos.",
    save: "Save audit settings",
    updated: "Audit settings updated.",
  },
  fr: {
    title: "Réglages de l'audit",
    intro:
      "L'audit enregistre qui a appelé ordos et avec quel résultat. Un changement s'applique aux requêtes qui suivent.",
    reading: "Lecture des réglages…",
    requests: "Requêtes enregistrées",
    writes: "Changements",
    writesHint: "Les requêtes qui changent quelque chose, même en échec.",
    refusals: "Refus",
    refusalsHint:
      "Les requêtes sans la permission nécessaire, et ce que les jobs ont écrit dans leur contexte sans avoir le droit de le conserver.",
    reads: "Lectures",
    readsHint:
      "Chaque page ouverte par un opérateur ajoute plusieurs enregistrements.",
    output: "Sortie",
    stdout: "Écrire les enregistrements sur la sortie du serveur",
    stdoutHint:
      "Une ligne par enregistrement, après ORDOS-AUDIT, pour un collecteur de logs. Les enregistrements sont aussi conservés dans ordos.",
    save: "Enregistrer les réglages de l'audit",
    updated: "Réglages de l'audit mis à jour.",
  },
});

import { useEffect, useState } from "react";
import type { ReactElement } from "react";
import { Button } from "../../../design-system/src/components/Button";
import { Checkbox } from "../../../design-system/src/components/Checkbox";
import { Dialog } from "../../../design-system/src/components/Dialog";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import type { ApiResult } from "../api/api";
import { errorMessage } from "../api/errors";
import type {
  ConfigurationChange,
  ConfigurationResult,
} from "../api/configuration";
import "./configuration-changes.css";

// The changes the documents would make, each to keep or leave out, then applied
// with the left-out ones ignored. Entries without a value are listed and left
// out, as are those that cannot be deleted because they are still used.
export function ConfigurationChanges({
  planned,
  apply,
  close,
  applied,
}: {
  planned: ConfigurationResult | undefined;
  // Applies the changes, the given subject/name entries left unchanged.
  apply: (ignored: string[]) => Promise<ApiResult<ConfigurationResult>>;
  close: () => void;
  applied: (result: ConfigurationResult) => void;
}): ReactElement {
  const text = useMessages(messages);
  const [excluded, setExcluded] = useState<Set<string>>(new Set());
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState("");
  useEffect(() => {
    setExcluded(new Set());
    setFailure("");
  }, [planned]);
  const changes = planned?.changes ?? [];
  const actionable = changes.filter(
    (change) => change.change !== "unchanged" && change.change !== "kept",
  );
  const missing = planned?.missing ?? [];
  const used = changes.filter((change) => change.usedBy?.length);
  const selectedChanges = actionable.filter(
    (change) => !excluded.has(changeKey(change)),
  );

  async function confirm(): Promise<void> {
    setBusy(true);
    setFailure("");
    try {
      const ignored = [
        ...actionable
          .filter((change) => excluded.has(changeKey(change)))
          .map(changeKey),
        ...used.map(changeKey),
        ...missing.map((entry) => `${entry.subject}/${entry.name}`),
      ];
      const answer = await apply(ignored);
      if (!answer.ok) {
        setFailure(errorMessage(answer.error));
        return;
      }
      applied(answer.value);
    } finally {
      setBusy(false);
    }
  }

  return (
    <Dialog
      open={planned !== undefined}
      title={text.title}
      description={
        actionable.length || missing.length
          ? text.description
          : text.nothingToChange
      }
      onClose={close}
      beforeClose={() => !busy}
      footer={
        <>
          <Button disabled={busy} onClick={close}>
            {text.cancel}
          </Button>
          <Button
            variant="primary"
            disabled={busy || selectedChanges.length === 0}
            onClick={() => void confirm()}
          >
            {busy ? text.applying : text.apply(selectedChanges.length)}
          </Button>
        </>
      }
    >
      {actionable.length > 0 && (
        <ul className="configuration-changes" aria-label={text.changes}>
          {actionable.map((change) => (
            <li key={changeKey(change)}>
              <Checkbox
                label={`${text.subject(change.subject)} · ${change.name}`}
                disabled={busy}
                checked={!excluded.has(changeKey(change))}
                onChange={(event) => {
                  const next = new Set(excluded);
                  if (event.target.checked) next.delete(changeKey(change));
                  else next.add(changeKey(change));
                  setExcluded(next);
                }}
              />
              <span
                className={`configuration-changes__change configuration-changes__change--${change.change}`}
              >
                {change.before !== undefined || change.after !== undefined
                  ? `${change.before ?? ""} → ${change.after ?? ""}`
                  : text.change(change.change)}
              </span>
            </li>
          ))}
        </ul>
      )}
      {missing.length > 0 && (
        <div className="configuration-changes__missing" role="alert">
          <p>{text.missing}</p>
          <ul>
            {missing.map((entry) => (
              <li key={`${entry.subject}/${entry.name}`}>
                {text.subject(entry.subject)} · <code>{entry.name}</code> :{" "}
                {entry.problem}
              </li>
            ))}
          </ul>
        </div>
      )}
      {used.length > 0 && (
        <div className="configuration-changes__used">
          <p>{text.used}</p>
          <ul>
            {used.map((change) => (
              <li key={changeKey(change)}>
                {text.subject(change.subject)} · <code>{change.name}</code> :{" "}
                {change.usedBy!.join(", ")}
              </li>
            ))}
          </ul>
        </div>
      )}
      <p className="configuration-changes__rest">
        {text.rest(
          changes.filter((change) => change.change === "unchanged").length,
          changes.filter((change) => change.change === "kept").length -
            used.length,
        )}
      </p>
      {failure && (
        <p className="draft-bar__failure" role="alert">
          {failure}
        </p>
      )}
    </Dialog>
  );
}

function changeKey(change: ConfigurationChange): string {
  return `${change.subject}/${change.name}`;
}

const messages = defineMessages({
  en: {
    title: "Changes to apply",
    description:
      "Uncheck a change to leave that entry or setting as it is. Changes apply to ordos as soon as you confirm.",
    nothingToChange: "ordos already has this configuration.",
    changes: "Changes",
    cancel: "Cancel",
    applying: "Applying…",
    apply: (count: number) =>
      count === 1 ? "Apply 1 change" : `Apply ${count} changes`,
    subject: (subject: string) =>
      ({
        parameters: "Parameter",
        secrets: "Secret",
        registries: "Registry",
        prices: "Model price",
        execution: "Execution",
        indexing: "Indexing",
        lifecycle: "Lifecycle",
        audit: "Audit",
      })[subject] ?? subject,
    change: (change: string) =>
      ({
        created: "created",
        updated: "updated",
        removed: "removed",
        sent: "sent again",
      })[change] ?? change,
    missing:
      "These entries need a value before they can be applied; they are left out:",
    used: "These entries are not deleted, because they are still used:",
    rest: (unchanged: number, kept: number) =>
      `${unchanged} unchanged, ${kept} kept without a new value.`,
  },
  fr: {
    title: "Changements à appliquer",
    description:
      "Décochez un changement pour laisser cet élément ou ce réglage tel quel. Les changements s'appliquent à ordos dès que vous confirmez.",
    nothingToChange: "ordos a déjà cette configuration.",
    changes: "Changements",
    cancel: "Annuler",
    applying: "Application…",
    apply: (count) =>
      count === 1 ? "Appliquer 1 changement" : `Appliquer ${count} changements`,
    subject: (subject) =>
      ({
        parameters: "Paramètre",
        secrets: "Secret",
        registries: "Registre",
        prices: "Prix de modèle",
        execution: "Exécution",
        indexing: "Indexation",
        lifecycle: "Cycle de vie",
        audit: "Audit",
      })[subject] ?? subject,
    change: (change) =>
      ({
        created: "créé",
        updated: "modifié",
        removed: "supprimé",
        sent: "renvoyé",
      })[change] ?? change,
    missing:
      "Ces éléments nécessitent une valeur avant leur application ; ils sont laissés de côté :",
    used: "Ces éléments ne sont pas supprimés, car ils sont encore utilisés :",
    rest: (unchanged, kept) =>
      `${unchanged} inchangés, ${kept} conservés sans nouvelle valeur.`,
  },
});

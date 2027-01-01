import "./settings-sections.css";
import "./lifecycle-settings.css";
import { useEffect, useState } from "react";
import type { ReactElement } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Button } from "../../../design-system/src/components/Button";
import { ConfirmDialog } from "../../../design-system/src/components/Dialog";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import { changeSettings, settings } from "../api/api";
import type {
  LifecycleLimits,
  LifecycleRule,
  LifecycleSettings as Lifecycle,
} from "../api/contract";
import { errorMessage } from "../api/errors";
import { previewLifecycle } from "../api/lifecycle";
import { Choice, Text } from "../parts/field";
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

type Kind = LifecycleRule["kind"];
type Condition = Exclude<keyof LifecycleRule, "kind">;

// The conditions the server accepts for each kind.
const conditions: Record<Kind, Condition[]> = {
  runs: ["runEndedFor", "elementOlderThan", "elementClosedFor"],
  trials: ["runEndedFor"],
  logs: ["runEndedFor", "elementOlderThan", "elementClosedFor"],
  conversations: [
    "entryUnchangedFor",
    "elementOlderThan",
    "elementClosedFor",
    "sizeOver",
  ],
  scratch: ["runEndedFor", "elementOlderThan", "elementClosedFor", "sizeOver"],
  unretained: ["runEndedFor", "elementOlderThan", "elementClosedFor"],
  context: ["elementOlderThan", "elementClosedFor"],
  memory: ["entryUnchangedFor", "sizeOver"],
  knowledge: ["entryUnchangedFor", "sizeOver"],
  files: ["entryUnchangedFor", "sizeOver"],
  audit: ["entryUnchangedFor"],
};
const kinds = Object.keys(conditions) as Kind[];

const wellFormed = (condition: Condition, value: string): boolean =>
  condition === "sizeOver"
    ? /^\d+(B|KiB|MiB|GiB|TiB)$/.test(value)
    : /^\d+[dhms]$/.test(value);

const given = (rule: LifecycleRule): Condition[] =>
  conditions[rule.kind].filter((one) => rule[one] !== undefined);

const complete = (rule: LifecycleRule): boolean =>
  given(rule).length > 0 &&
  given(rule).every((one) => wellFormed(one, rule[one] ?? ""));

const same = (a: LifecycleRule, b: LifecycleRule): boolean =>
  a.kind === b.kind && conditions[a.kind].every((one) => a[one] === b[one]);

// Automatic deletion rules and storage limits.
export function LifecycleSettings(): ReactElement {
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
          subject="lifecycle"
          editable={editable}
          applied={() => void changed()}
        />
      )}
      {!yaml && answer === undefined && <Note>{text.reading}</Note>}
      {!yaml && answer !== undefined && !answer.ok && (
        <Note error>{errorMessage(answer.error)}</Note>
      )}
      {!yaml && answer?.ok && (
        <Editor
          saved={answer.value.lifecycle}
          editable={editable}
          onEditStateChange={editStateChanged}
          changed={changed}
        />
      )}
    </div>
  );
}

// A rule on the page. Its key follows it when another rule is removed.
interface Row {
  key: number;
  rule: LifecycleRule;
}

const rowsOf = (rules: LifecycleRule[]): Row[] =>
  rules.map((rule, key) => ({ key, rule }));

type LimitField = "memory" | "knowledge" | "scratch" | "conversations";

const limitValue = (limits: LifecycleLimits, field: LimitField): number =>
  field === "scratch"
    ? limits.scratch.runGiB
    : field === "conversations"
      ? limits.conversations.conversationMiB
      : limits[field].entryKiB;

function Editor({
  saved,
  editable,
  onEditStateChange,
  changed,
}: {
  saved: Lifecycle;
  editable: boolean;
  onEditStateChange: (state: ConfigurationEditState) => void;
  changed: () => Promise<void>;
}): ReactElement {
  const text = useMessages(messages);
  const [edited, setEdited] = useState<Row[]>();
  const [open, setOpen] = useState<number>();
  const [limits, setLimits] = useState<Partial<Record<LimitField, string>>>({});
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState("");
  const [failure, setFailure] = useState("");
  // What the new rules match, to confirm before they delete it.
  const [confirming, setConfirming] = useState<string[]>();
  const rows = edited ?? rowsOf(saved.rules);
  const rules = rows.map((row) => row.rule);
  const added = rules.filter(
    (rule) => !saved.rules.some((one) => same(one, rule)),
  );
  const rulesChanged =
    rules.length !== saved.rules.length ||
    rules.some((rule, at) => !same(rule, saved.rules[at]!));
  const changedLimits = (Object.keys(limits) as LimitField[]).filter(
    (field) => limits[field] !== String(limitValue(saved.limits, field)),
  );
  const valid = rules.every(complete);
  const dirty = rulesChanged || changedLimits.length > 0;
  useEffect(
    () => onEditStateChange({ dirty, busy }),
    [dirty, busy, onEditStateChange],
  );
  // Counting matches is expensive. Wait until the rule editor closes.
  const preview = useApiQuery(
    ["lifecycle-preview", rules],
    () => previewLifecycle(rules),
    () => false,
    open !== undefined || !valid,
  );
  const counts =
    open === undefined && valid && preview?.ok ? preview.value.counts : [];

  function change(key: number, rule: LifecycleRule): void {
    setEdited(rows.map((row) => (row.key === key ? { key, rule } : row)));
  }

  function add(): void {
    const key = Math.max(-1, ...rows.map((row) => row.key)) + 1;
    setEdited([...rows, { key, rule: { kind: "runs", runEndedFor: "90d" } }]);
    setOpen(key);
  }

  async function run(action: () => Promise<void>): Promise<void> {
    setBusy(true);
    setMessage("");
    setFailure("");
    try {
      await action();
    } finally {
      setBusy(false);
    }
  }

  async function review(): Promise<void> {
    if (added.length > 0) {
      const answer = await previewLifecycle(added);
      if (!answer.ok) {
        setFailure(errorMessage(answer.error));
        return;
      }
      const matched = added.flatMap((rule, at) => {
        const count = answer.value.counts[at] ?? 0;
        return count > 0 ? [text.matched(text.kind(rule.kind), count)] : [];
      });
      if (matched.length > 0) {
        setConfirming(matched);
        return;
      }
    }
    await save();
  }

  async function save(): Promise<void> {
    setConfirming(undefined);
    const patch: {
      memory?: { entryKiB: number };
      knowledge?: { entryKiB: number };
      scratch?: { runGiB: number };
      conversations?: { conversationMiB: number };
    } = {};
    for (const field of changedLimits) {
      const number = Number(limits[field]);
      if (!Number.isSafeInteger(number) || number < 1) {
        setFailure(text.wholeNumbers);
        return;
      }
      if (field === "scratch") patch.scratch = { runGiB: number };
      else if (field === "conversations")
        patch.conversations = { conversationMiB: number };
      else patch[field] = { entryKiB: number };
    }
    const answer = await changeSettings({
      lifecycle: {
        rules: rulesChanged ? rules : undefined,
        limits: changedLimits.length > 0 ? patch : undefined,
      },
    });
    if (!answer.ok) {
      setFailure(errorMessage(answer.error));
      return;
    }
    await changed();
    setEdited(undefined);
    setOpen(undefined);
    setLimits({});
    setMessage(text.updated);
  }

  const limit = (field: LimitField) => (
    <Text
      label={text[field]}
      hint={text[`${field}Hint`]}
      value={limits[field] ?? String(limitValue(saved.limits, field))}
      set={(value) => setLimits({ ...limits, [field]: value })}
      inputMode="numeric"
    />
  );

  return (
    <form
      className="card admin-card settings-form"
      aria-label={text.title}
      onSubmit={(event) => {
        event.preventDefault();
        if (editable && dirty && valid && !busy) void run(review);
      }}
    >
      <h2>{text.title}</h2>
      <p>{text.intro}</p>
      {message && <p role="status">{message}</p>}
      <fieldset className="settings-section" disabled={!editable || busy}>
        <legend>{text.rules}</legend>
        {rows.length === 0 && <Note>{text.noRule}</Note>}
        <ul className="lifecycle-rules">
          {rows.map(({ key, rule }, at) => {
            const met = given(rule)
              .map((one) => text.met(one, rule[one] ?? "", rule.kind))
              .join(text.and);
            return (
              <li key={key} aria-label={text.kind(rule.kind)}>
                <div className="lifecycle-rules__summary">
                  <div>
                    <strong>{text.kind(rule.kind)}</strong>
                    <p>{met ? text.when(met) : text.incomplete}</p>
                  </div>
                  {counts[at] !== undefined && (
                    <span>{text.matches(counts[at])}</span>
                  )}
                  {editable && (
                    <div className="lifecycle-rules__actions">
                      <Button
                        aria-expanded={open === key}
                        onClick={() => setOpen(open === key ? undefined : key)}
                      >
                        {open === key ? text.close : text.edit}
                      </Button>
                      <Button
                        onClick={() => {
                          setEdited(rows.filter((row) => row.key !== key));
                          if (open === key) setOpen(undefined);
                        }}
                      >
                        {text.remove}
                      </Button>
                    </div>
                  )}
                </div>
                {open === key && (
                  <RuleFields rule={rule} set={(next) => change(key, next)} />
                )}
              </li>
            );
          })}
        </ul>
        {preview && !preview.ok && open === undefined && valid && (
          <Note error>{errorMessage(preview.error)}</Note>
        )}
        {editable && <Button onClick={add}>{text.add}</Button>}
      </fieldset>
      <fieldset className="settings-section" disabled={!editable || busy}>
        <legend>{text.limits}</legend>
        <div className="settings-fields">
          {limit("memory")}
          {limit("knowledge")}
          {limit("scratch")}
          {limit("conversations")}
        </div>
      </fieldset>
      {failure && <Note error>{failure}</Note>}
      {editable && (
        <Button
          variant="primary"
          type="submit"
          disabled={!dirty || !valid || busy}
        >
          {text.save}
        </Button>
      )}
      <ConfirmDialog
        open={confirming !== undefined}
        title={text.confirmTitle}
        description={
          <>
            <p>{text.confirmIntro}</p>
            <ul>
              {confirming?.map((line, at) => (
                <li key={at}>{line}</li>
              ))}
            </ul>
          </>
        }
        confirmLabel={text.confirm}
        tone="danger"
        busy={busy}
        onConfirm={() => void run(save)}
        onCancel={() => setConfirming(undefined)}
      />
    </form>
  );
}

function RuleFields({
  rule,
  set,
}: {
  rule: LifecycleRule;
  set: (rule: LifecycleRule) => void;
}): ReactElement {
  const text = useMessages(messages);
  return (
    <div className="lifecycle-rules__fields">
      <Choice
        label={text.what}
        hint={text.kindHint(rule.kind)}
        value={rule.kind}
        options={kinds}
        optionLabel={(kind) => text.kind(kind as Kind)}
        set={(kind) => {
          // Keep the conditions the other kind also accepts.
          const next: LifecycleRule = { kind: kind as Kind };
          for (const one of conditions[next.kind]) next[one] = rule[one];
          set(next);
        }}
      />
      {conditions[rule.kind].map((one) => (
        <Text
          key={one}
          label={text.condition(one, rule.kind)}
          hint={one === "sizeOver" ? text.sizeHint : text.ageHint}
          error={
            rule[one] !== undefined && !wellFormed(one, rule[one])
              ? one === "sizeOver"
                ? text.badSize
                : text.badAge
              : undefined
          }
          value={rule[one] ?? ""}
          set={(value) => set({ ...rule, [one]: value.trim() || undefined })}
        />
      ))}
      <p>{text.allConditions}</p>
    </div>
  );
}

const messages = defineMessages({
  en: {
    title: "Lifecycle",
    intro:
      "Every five minutes, ordos checks which items match these rules. Deletion is permanent.",
    reading: "Reading the settings…",
    rules: "Rules",
    noRule: "No automatic deletion rules.",
    add: "Add rule",
    edit: "Edit",
    close: "Done",
    remove: "Remove",
    incomplete: "Specify at least one condition.",
    matches: (count: number): string =>
      count === 0
        ? "Nothing to delete now"
        : `${count.toLocaleString("en")} to delete now`,
    matched: (kind: string, count: number): string =>
      `${kind}: ${count.toLocaleString("en")}`,
    what: "Delete",
    kind: (kind: Kind): string =>
      ({
        runs: "Runs",
        trials: "Trials",
        logs: "Logs",
        conversations: "Conversations",
        scratch: "Temporary files",
        unretained: "Unretained writes",
        context: "Element contexts",
        memory: "Global memories",
        knowledge: "Knowledge",
        files: "Global files",
        audit: "Audit records",
      })[kind],
    kindHint: (kind: Kind): string =>
      ({
        runs: "Deletes the run, its jobs, logs, activity, inputs, outputs and temporary files. Usage statistics no longer include this run.",
        trials: "Deletes the trial and all its data, including its context.",
        logs: "Deletes the job logs and keeps the run.",
        conversations: "Deletes completed conversations. Deleting a run leaves its conversations intact.",
        scratch: "Deletes all temporary files shared by jobs in the run.",
        unretained:
          "Deletes data that jobs lacked permission to save. The calls remain in the run's activity.",
        context:
          "Deletes the element's changes to memory and files, plus outputs from its completed runs. The runs remain available.",
        memory: "Deletes global memory entries. To delete entries specific to an element, use an element context rule.",
        knowledge: "Deletes knowledge entries and their files.",
        files: "Deletes global files. To delete files specific to an element, use an element context rule.",
        audit: "Deletes records of requests to ordos.",
      })[kind],
    condition: (condition: Condition, kind: Kind): string =>
      ({
        runEndedFor: "Time since the run ended",
        elementOlderThan: "Element older than",
        elementClosedFor: "Time since the element closed",
        entryUnchangedFor: kind === "audit" ? "Older than" : "Unchanged for",
        sizeOver: "Larger than",
      })[condition],
    met: (condition: Condition, value: string, kind: Kind): string =>
      ({
        runEndedFor:
          value === "0s"
            ? "the run has ended"
            : `the run ended over ${value} ago`,
        elementOlderThan: `the element is over ${value} old`,
        elementClosedFor:
          value === "0s"
            ? "the element is closed"
            : `the element was closed over ${value} ago`,
        entryUnchangedFor:
          kind === "audit"
            ? `they are over ${value} old`
            : `unchanged for ${value}`,
        sizeOver: `larger than ${value}`,
      })[condition],
    when: (met: string) => `When ${met}`,
    and: " and ",
    ageHint: "Such as 30d, 12h or 45m.",
    sizeHint: "Such as 500MiB or 5GiB.",
    badAge: "Enter a whole number followed by d, h, m or s.",
    badSize: "Enter a whole number followed by B, KiB, MiB, GiB or TiB.",
    allConditions:
      "The rule deletes what meets all the conditions given. Leave a field empty to ignore it.",
    limits: "Limits",
    memory: "Memory entry size (KiB)",
    memoryHint: "Short memories are easier for jobs to find and to read.",
    knowledge: "Size of a knowledge entry (KiB)",
    knowledgeHint: "Excludes attached files.",
    scratch: "Temporary files per run (GiB)",
    scratchHint: "ordos rejects files that would exceed this total.",
    conversations: "Size of a conversation (MiB)",
    conversationsHint: "ordos stops recording agent messages at this limit.",
    wholeNumbers: "Limits are whole numbers greater than zero.",
    save: "Save lifecycle",
    updated: "Lifecycle updated.",
    confirmTitle: "Delete what the rules match?",
    confirmIntro:
      "These counts can change before the next cleanup. The new or edited rules currently match the following items.",
    confirm: "Save and delete",
  },
  fr: {
    title: "Cycle de vie",
    intro:
      "Toutes les cinq minutes, ordos vérifie quels éléments correspondent à ces règles. Toute suppression est définitive.",
    reading: "Lecture des réglages…",
    rules: "Règles",
    noRule: "Aucune règle de suppression automatique.",
    add: "Ajouter une règle",
    edit: "Modifier",
    close: "Terminé",
    remove: "Retirer",
    incomplete: "Donnez au moins une condition.",
    matches: (count) =>
      count === 0
        ? "Rien à supprimer maintenant"
        : `${count.toLocaleString("fr")} à supprimer maintenant`,
    matched: (kind, count) => `${kind} : ${count.toLocaleString("fr")}`,
    what: "Supprimer",
    kind: (kind) =>
      ({
        runs: "Runs",
        trials: "Essais",
        logs: "Logs",
        conversations: "Conversations",
        scratch: "Fichiers temporaires",
        unretained: "Écritures non retenues",
        context: "Contextes des éléments",
        memory: "Mémoires globales",
        knowledge: "Connaissances",
        files: "Fichiers globaux",
        audit: "Enregistrements de l'audit",
      })[kind],
    kindHint: (kind) =>
      ({
        runs: "Le run avec ses jobs, ses logs, son activité, ses entrées, ses sorties et ses fichiers temporaires. Sa consommation quitte les statistiques.",
        trials:
          "L'essai avec tout ce qui lui appartient, son contexte compris.",
        logs: "Les logs des jobs du run. Le run reste.",
        conversations: "Celles qui sont terminées. Elles survivent à leur run.",
        scratch: "Tous les fichiers que les jobs du run ont partagés.",
        unretained:
          "Ce que les jobs du run ont envoyé sans avoir le droit de le garder. L'activité du run liste toujours les appels.",
        context:
          "Ce que l'élément a changé dans la mémoire et les fichiers, et les sorties de ses runs terminés. Les runs restent.",
        memory:
          "Celles que voient tous les éléments. Celles d'un élément partent avec son contexte.",
        knowledge: "Les entrées avec leurs fichiers.",
        files:
          "Les fichiers que voient tous les éléments. Ceux d'un élément partent avec son contexte.",
        audit: "Les enregistrements des requêtes à ordos.",
      })[kind],
    condition: (condition, kind) =>
      ({
        runEndedFor: "Run terminé depuis",
        elementOlderThan: "Élément plus ancien que",
        elementClosedFor: "Élément fermé depuis",
        entryUnchangedFor:
          kind === "audit" ? "Plus anciens que" : "Sans changement depuis",
        sizeOver: "Taille supérieure à",
      })[condition],
    met: (condition, value, kind) =>
      ({
        runEndedFor:
          value === "0s"
            ? "le run est terminé"
            : `le run est terminé depuis plus de ${value}`,
        elementOlderThan: `l'élément a plus de ${value}`,
        elementClosedFor:
          value === "0s"
            ? "l'élément est fermé"
            : `l'élément est fermé depuis plus de ${value}`,
        entryUnchangedFor:
          kind === "audit"
            ? `ils ont plus de ${value}`
            : `rien n'a changé depuis ${value}`,
        sizeOver: `la taille dépasse ${value}`,
      })[condition],
    when: (met) => `Quand ${met}`,
    and: " et ",
    ageHint: "Par exemple 30d (jours), 12h ou 45m.",
    sizeHint: "Par exemple 500MiB ou 5GiB.",
    badAge: "Écrivez un nombre entier suivi de d, h, m ou s.",
    badSize: "Écrivez un nombre entier suivi de B, KiB, MiB, GiB ou TiB.",
    allConditions:
      "La règle supprime ce qui remplit toutes les conditions données. Laissez un champ vide pour l'ignorer.",
    limits: "Limites",
    memory: "Taille d'une mémoire (Kio)",
    memoryHint:
      "Des mémoires courtes sont plus faciles à trouver et à lire pour les jobs.",
    knowledge: "Taille d'une connaissance (Kio)",
    knowledgeHint: "Sans ses fichiers.",
    scratch: "Fichiers temporaires d'un run (Gio)",
    scratchHint: "Au total. ordos refuse les fichiers au-delà.",
    conversations: "Taille d'une conversation (Mio)",
    conversationsHint: "ordos laisse de côté ce que dit un agent au-delà.",
    wholeNumbers: "Les limites sont des nombres entiers supérieurs à zéro.",
    save: "Enregistrer le cycle de vie",
    updated: "Cycle de vie mis à jour.",
    confirmTitle: "Supprimer ce que les règles sélectionnent ?",
    confirmIntro:
      "Les quantités peuvent changer avant le prochain nettoyage. Voici ce que les règles ajoutées ou modifiées sélectionnent actuellement.",
    confirm: "Enregistrer et supprimer",
  },
});

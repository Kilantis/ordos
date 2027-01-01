import "./definitions-conflicts.css";
import { useEffect, useState } from "react";
import type { ReactElement } from "react";
import { stringify } from "yaml";
import { Button } from "../../../design-system/src/components/Button";
import { Dialog } from "../../../design-system/src/components/Dialog";
import { formatMoment } from "../format";
import { conflictKey } from "./definitions-merge";
import type { Conflict } from "./definitions-merge";
import { conflictAuthor } from "./definitions-sync";
import type { Choice, DraftEditing, PendingConflict } from "./definitions-sync";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";

// What the panel reads and calls: the page's edits, or the update of a draft.
export type ConflictEditing = Pick<
  DraftEditing,
  "conflicts" | "panel" | "closePanel" | "resolve" | "sides" | "me"
>;

// The fields the local edits and someone else's changed differently: keep
// mine or take theirs for each, then save.
export function ConflictPanel({
  editing,
}: {
  editing: ConflictEditing;
}): ReactElement {
  const text = useMessages(messages);
  const [choices, setChoices] = useState<Record<string, Choice>>({});
  const [busy, setBusy] = useState(false);
  const { conflicts, panel } = editing;
  useEffect(() => {
    if (panel) setChoices({});
  }, [panel, conflicts]);
  const complete =
    conflicts.length > 0 &&
    conflicts.every((one) => choices[conflictKey(one.path)] !== undefined);
  const all = (choice: Choice) =>
    setChoices(
      Object.fromEntries(
        conflicts.map((one) => [conflictKey(one.path), choice]),
      ),
    );

  async function save(): Promise<void> {
    setBusy(true);
    try {
      await editing.resolve(choices);
    } finally {
      setBusy(false);
    }
  }

  return (
    <Dialog
      open={panel && conflicts.length > 0}
      title={text.title(conflicts.length)}
      description={text.description(conflictAuthor(conflicts, editing.me))}
      onClose={() => editing.closePanel()}
      beforeClose={() => !busy}
      footer={
        <>
          <Button disabled={busy} onClick={() => editing.closePanel()}>
            {text.later}
          </Button>
          <Button
            variant="primary"
            disabled={!complete || busy}
            onClick={() => void save()}
          >
            {busy ? text.saving : text.save}
          </Button>
        </>
      }
    >
      {conflicts.length > 1 && (
        <div className="draft-conflicts__all">
          <Button variant="quiet" disabled={busy} onClick={() => all("mine")}>
            {text.allMine}
          </Button>
          <Button variant="quiet" disabled={busy} onClick={() => all("theirs")}>
            {text.allTheirs}
          </Button>
        </div>
      )}
      <ol className="draft-conflicts">
        {conflicts.map((conflict) => {
          const key = conflictKey(conflict.path);
          const sides = editing.sides(conflict);
          return (
            <li key={key}>
              <fieldset className="draft-conflict" disabled={busy}>
                <legend>{pathText(conflict, text)}</legend>
                <div className="draft-conflict__sides">
                  <div>
                    <h3>{text.mine}</h3>
                    <ConflictValue conflict={conflict} value={sides.mine} />
                  </div>
                  <div>
                    <h3>{theirsHeading(conflict, editing.me, text)}</h3>
                    <ConflictValue conflict={conflict} value={sides.theirs} />
                  </div>
                </div>
                <div className="draft-conflict__choice">
                  {(["mine", "theirs"] as const).map((choice) => (
                    <label key={choice}>
                      <input
                        type="radio"
                        name={key}
                        checked={choices[key] === choice}
                        onChange={() =>
                          setChoices((current) => ({
                            ...current,
                            [key]: choice,
                          }))
                        }
                      />
                      {choice === "mine" ? text.keepMine : text.takeTheirs}
                    </label>
                  ))}
                </div>
              </fieldset>
            </li>
          );
        })}
      </ol>
    </Dialog>
  );
}

function theirsHeading(
  conflict: PendingConflict,
  me: string | undefined,
  text: (typeof messages)["en"],
): string {
  const who =
    conflict.author === undefined
      ? text.anotherEditor
      : conflict.author === me
        ? text.yourOtherTab
        : conflict.author;
  return text.theirs(who, conflict.at ? formatMoment(conflict.at) : "");
}

// A whole workflow, step, job, prompt or trigger, rather than one field.
function isEntity(path: Conflict["path"]): boolean {
  const last = path[path.length - 1];
  return (
    path.length === 2 ||
    typeof last !== "string" ||
    (path.length === 4 &&
      (path[2] === "jobs" || path[2] === "prompts" || path[2] === "triggers"))
  );
}

function ConflictValue({
  conflict,
  value,
}: {
  conflict: Conflict;
  value: unknown;
}): ReactElement {
  const text = useMessages(messages);
  if (conflict.order)
    return (
      <p className="draft-conflict__value">
        {Array.isArray(value) ? value.join(" → ") : ""}
      </p>
    );
  if (value === undefined || value === null)
    return (
      <p className="draft-conflict__value draft-conflict__value--absent">
        {isEntity(conflict.path) ? text.deleted : text.unset}
      </p>
    );
  if (value === "")
    return (
      <p className="draft-conflict__value draft-conflict__value--absent">
        {text.empty}
      </p>
    );
  if (typeof value !== "object")
    return <pre className="draft-conflict__value">{String(value)}</pre>;
  if (conflict.path[0] === "assets") {
    const { etag, mode } = value as { etag?: unknown; mode?: unknown };
    if (typeof etag === "string" && typeof mode === "number")
      return (
        <p className="draft-conflict__value draft-conflict__value--summary">
          {text.assetFile(etag.slice(0, 12), (mode & 0o111) !== 0)}
        </p>
      );
  }
  return (
    <>
      <p className="draft-conflict__value draft-conflict__value--summary">
        {summary(conflict.path, value, text)}
      </p>
      <details className="draft-conflict__yaml">
        <summary>{text.showYaml}</summary>
        <pre className="draft-conflict__value">
          {stringify(value).replace(/\n$/, "")}
        </pre>
      </details>
    </>
  );
}

// One line describing a whole workflow, step, job, endpoint or other object.
export function summary(
  path: Conflict["path"],
  value: object,
  text: (typeof messages)["en"],
): string {
  const last = path[path.length - 1];
  if (Array.isArray(value)) return text.items(value.length);
  const fields = value as Record<string, unknown>;
  if (path.length === 2 && path[0] === "workflows") {
    const steps = Array.isArray(fields.steps) ? fields.steps : [];
    return [
      text.steps(steps.length, names(steps.map((step) => nameOf(step)))),
      text.jobs(Object.keys(record(fields.jobs)).length),
    ].join(" · ");
  }
  if (path.length === 2 && path[0] === "triggers") {
    const triggers = Object.keys(record(fields.triggers));
    return text.triggers(triggers.length, names(triggers));
  }
  if (typeof last !== "string") {
    const jobs = Array.isArray(fields.jobs) ? fields.jobs : [];
    const transitions = Array.isArray(fields.transitions)
      ? fields.transitions.length
      : 0;
    return [
      text.stepJobs(jobs.length, names(jobs.map((job) => nameOf(job)))),
      typeof fields.timeout === "string" && text.timeout(fields.timeout),
      transitions > 0 && text.transitions(transitions),
    ]
      .filter(Boolean)
      .join(" · ");
  }
  if (path.length === 4 && path[0] === "workflows" && path[2] === "jobs") {
    const commands = Array.isArray(fields.commands) ? fields.commands : [];
    return [
      typeof fields.image === "string" && text.image(fields.image),
      text.commands(commands.length),
      typeof fields.timeout === "string" && text.timeout(fields.timeout),
    ]
      .filter(Boolean)
      .join(" · ");
  }
  return text.fields(Object.keys(fields).length, names(Object.keys(fields)));
}

function record(value: unknown): Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : {};
}

// A step or step job entry is a name, or an object carrying one.
function nameOf(entry: unknown): string {
  if (typeof entry === "string") return entry;
  const fields = record(entry);
  for (const key of ["name", "job"]) {
    if (typeof fields[key] === "string") return fields[key] as string;
  }
  return "?";
}

// Lists at most five names, then an ellipsis.
function names(all: string[]): string {
  return all.length > 5 ? `${all.slice(0, 5).join(", ")}, …` : all.join(", ");
}

// "workflow review › step analyse › timeout".
export function pathText(
  conflict: Conflict,
  text: (typeof messages)["en"],
): string {
  const path = conflict.path;
  if (path.length === 1 && path[0] === "context") return text.projectContext;
  const parts: string[] = [];
  for (let at = 0; at < path.length; at++) {
    const part = path[at];
    if (typeof part !== "string") {
      parts.push(text.step(part.step));
      continue;
    }
    if (at === 0) continue;
    if (at === 1) {
      parts.push(
        path[0] === "workflows"
          ? text.workflow(part)
          : path[0] === "assets"
            ? text.asset(part)
            : path[0] === "variables"
              ? text.variable(part)
              : path[0] === "experiments"
                ? text.experiment(part)
                : path[0] === "prompts"
                  ? text.projectPrompt(part)
                  : path[0] === "elements"
                    ? text.element(part)
                    : text.endpoint(part),
      );
      continue;
    }
    const next = path[at + 1];
    if (at === 2 && next !== undefined) {
      if (part === "steps") continue;
      if (typeof next === "string") {
        if (path[0] === "workflows" && part === "jobs") {
          parts.push(text.job(next));
          at++;
          continue;
        }
        if (path[0] === "workflows" && part === "prompts") {
          parts.push(text.prompt(next));
          at++;
          continue;
        }
        if (path[0] === "triggers" && part === "triggers") {
          parts.push(text.trigger(next));
          at++;
          continue;
        }
      }
    }
    parts.push(
      conflict.order && at === path.length - 1 ? text.stepOrder : part,
    );
  }
  return parts.join(" › ");
}

const messages = defineMessages({
  en: {
    title: (count: number) =>
      count === 1 ? "Resolve a conflict" : `Resolve ${count} conflicts`,
    description: (who: string) =>
      `Your edits and those of ${who} change the same fields differently. Choose the value to keep for each, then save.`,
    later: "Later",
    save: "Save to draft",
    saving: "Saving…",
    allMine: "Keep all mine",
    allTheirs: "Take all theirs",
    mine: "My value",
    theirs: (who: string, time: string) =>
      time ? `Their value · ${who}, ${time}` : `Their value · ${who}`,
    anotherEditor: "another editor",
    yourOtherTab: "your other tab",
    keepMine: "Keep mine",
    takeTheirs: "Take theirs",
    deleted: "Deleted",
    unset: "Not set",
    empty: "Empty",
    workflow: (id: string) => `workflow ${id}`,
    element: (id: string) => `element declaration ${id}`,
    endpoint: (id: string) => `endpoint ${id}`,
    asset: (key: string) => `asset ${key}`,
    assetFile: (etag: string, executable: boolean) =>
      `Content ${etag}… · ${executable ? "executable" : "not executable"}`,
    step: (name: string) => (name ? `step ${name}` : "unnamed step"),
    job: (name: string) => `job ${name}`,
    prompt: (name: string) => `prompt ${name}`,
    variable: (name: string) => `variable ${name}`,
    experiment: (name: string) => `experiment ${name}`,
    projectPrompt: (name: string) => `project prompt ${name}`,
    projectContext: "project context",
    trigger: (name: string) => `trigger ${name}`,
    stepOrder: "step order",
    showYaml: "Show YAML",
    items: (count: number) => (count === 1 ? "1 item" : `${count} items`),
    steps: (count: number, list: string) =>
      `${count === 1 ? "1 step" : `${count} steps`}${list ? `: ${list.replaceAll(", ", " → ")}` : ""}`,
    jobs: (count: number) => (count === 1 ? "1 job" : `${count} jobs`),
    triggers: (count: number, list: string) =>
      `${count === 1 ? "1 trigger" : `${count} triggers`}${list ? `: ${list}` : ""}`,
    stepJobs: (count: number, list: string) =>
      `${count === 1 ? "1 job" : `${count} jobs`}${list ? `: ${list}` : ""}`,
    timeout: (value: string) => `timeout ${value}`,
    transitions: (count: number) =>
      count === 1 ? "1 transition" : `${count} transitions`,
    image: (value: string) => `image ${value}`,
    commands: (count: number) =>
      count === 1 ? "1 command" : `${count} commands`,
    fields: (count: number, list: string) =>
      `${count === 1 ? "1 field" : `${count} fields`}${list ? `: ${list}` : ""}`,
  },
  fr: {
    title: (count) =>
      count === 1 ? "Résoudre un conflit" : `Résoudre ${count} conflits`,
    description: (who) =>
      `Vos modifications et celles de ${who} changent les mêmes champs différemment. Choisissez la valeur à garder pour chacun, puis enregistrez.`,
    later: "Plus tard",
    save: "Enregistrer dans le brouillon",
    saving: "Enregistrement…",
    allMine: "Garder toutes les miennes",
    allTheirs: "Prendre toutes les siennes",
    mine: "Ma valeur",
    theirs: (who, time) =>
      time ? `Sa valeur · ${who}, ${time}` : `Sa valeur · ${who}`,
    anotherEditor: "un autre éditeur",
    yourOtherTab: "votre autre onglet",
    keepMine: "Garder la mienne",
    takeTheirs: "Prendre la sienne",
    deleted: "Supprimé",
    unset: "Non défini",
    empty: "Vide",
    workflow: (id) => `workflow ${id}`,
    element: (id) => `déclaration d’élément ${id}`,
    endpoint: (id) => `endpoint ${id}`,
    asset: (key) => `asset ${key}`,
    assetFile: (etag, executable) =>
      `Contenu ${etag}… · ${executable ? "exécutable" : "non exécutable"}`,
    step: (name) => (name ? `étape ${name}` : "étape sans nom"),
    job: (name) => `job ${name}`,
    prompt: (name) => `prompt ${name}`,
    variable: (name) => `variable ${name}`,
    experiment: (name) => `expérience ${name}`,
    projectPrompt: (name) => `prompt du projet ${name}`,
    projectContext: "contexte du projet",
    trigger: (name) => `déclencheur ${name}`,
    stepOrder: "ordre des étapes",
    showYaml: "Voir le YAML",
    items: (count) => (count === 1 ? "1 élément" : `${count} éléments`),
    steps: (count, list) =>
      `${count === 1 ? "1 étape" : `${count} étapes`}${list ? ` : ${list.replaceAll(", ", " → ")}` : ""}`,
    jobs: (count) => (count === 1 ? "1 job" : `${count} jobs`),
    triggers: (count, list) =>
      `${count === 1 ? "1 déclencheur" : `${count} déclencheurs`}${list ? ` : ${list}` : ""}`,
    stepJobs: (count, list) =>
      `${count === 1 ? "1 job" : `${count} jobs`}${list ? ` : ${list}` : ""}`,
    timeout: (value) => `délai ${value}`,
    transitions: (count) =>
      count === 1 ? "1 transition" : `${count} transitions`,
    image: (value) => `image ${value}`,
    commands: (count) => (count === 1 ? "1 commande" : `${count} commandes`),
    fields: (count, list) =>
      `${count === 1 ? "1 champ" : `${count} champs`}${list ? ` : ${list}` : ""}`,
  },
});

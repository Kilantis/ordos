import "./settings-sections.css";
import { Button } from "../../../design-system/src/components/Button";
import { useQueryClient } from "@tanstack/react-query";
import type { FormEvent, ReactElement } from "react";
import { useEffect, useState } from "react";
import type {
  ApiError,
  ProjectStatus,
  Patch,
  SelftestReport,
  SelftestStage,
  Settings,
} from "../api/api";
import {
  changeSettings,
  resumeProject,
  selftest,
  settings,
  standby,
  startSelftest,
} from "../api/api";
import { errorMessage } from "../api/errors";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import { Checkbox } from "../parts/field";
import { Note } from "../parts/note";
import { useApiQuery } from "../shell/queries";
import { useAllowed } from "../shell/permissions";
import { PageActions } from "../shell/actions";
import { ModeSwitch } from "../parts/mode-switch";
import { ConfigurationSource } from "./configuration-source";
import {
  useConfigurationEditor,
  type ConfigurationEditState,
} from "./configuration-editor";

type Amount = "cpu" | "memory" | "disk";
type ComputeSetting =
  | `compute.defaults.${"requests" | "limits"}.${Amount}`
  | `compute.maximum.${Amount}`;

const fields: {
  name:
    | keyof Settings
    | `limits.${keyof Settings["limits"]}`
    | `technicalRetry.${keyof Settings["technicalRetry"]}`
    | ComputeSetting
    | "logs.stdout";
  group: FieldText;
  label: FieldText;
  hint: FieldText;
  // A quantity, like text, may be cleared.
  kind: "count" | "duration" | "text" | "quantity" | "flag";
}[] = [
  {
    group: "scheduling",
    name: "maxConcurrentJobs",
    label: "concurrentJobs",
    hint: "concurrentJobsHint",
    kind: "count",
  },
  {
    group: "scheduling",
    name: "priorityInterval",
    label: "priorityInterval",
    hint: "priorityIntervalHint",
    kind: "duration",
  },
  {
    group: "timeouts",
    name: "limits.creating",
    label: "creatingLimit",
    hint: "creatingLimitHint",
    kind: "duration",
  },
  {
    group: "timeouts",
    name: "limits.starting",
    label: "startingLimit",
    hint: "startingLimitHint",
    kind: "duration",
  },
  {
    group: "timeouts",
    name: "limits.job",
    label: "jobLimit",
    hint: "jobLimitHint",
    kind: "duration",
  },
  {
    group: "timeouts",
    name: "limits.maxJobDuration",
    label: "longestJob",
    hint: "longestJobHint",
    kind: "duration",
  },
  {
    group: "timeouts",
    name: "limits.run",
    label: "runLimit",
    hint: "runLimitHint",
    kind: "duration",
  },
  {
    group: "timeouts",
    name: "stopGracePeriod",
    label: "stopGracePeriod",
    hint: "stopGracePeriodHint",
    kind: "duration",
  },
  {
    group: "timeouts",
    name: "cleanupTimeout",
    label: "cleanupTimeout",
    hint: "cleanupTimeoutHint",
    kind: "duration",
  },
  {
    group: "technicalRetries",
    name: "technicalRetry.attempts",
    label: "technicalAttempts",
    hint: "technicalAttemptsHint",
    kind: "count",
  },
  {
    group: "technicalRetries",
    name: "technicalRetry.delay",
    label: "technicalRetryDelay",
    hint: "technicalRetryDelayHint",
    kind: "duration",
  },
  {
    group: "technicalRetries",
    name: "technicalRetry.maximumDelay",
    label: "technicalRetryDelayCap",
    hint: "technicalRetryDelayCapHint",
    kind: "duration",
  },
  {
    group: "technicalRetries",
    name: "maxRetryDelay",
    label: "networkRetryDelayCap",
    hint: "networkRetryDelayCapHint",
    kind: "duration",
  },
  {
    group: "storageAndLogs",
    name: "artifactMaxMiB",
    label: "artefactLimit",
    hint: "artefactLimitHint",
    kind: "count",
  },
  {
    group: "storageAndLogs",
    name: "fileLabelsKiB",
    label: "objectLabels",
    hint: "objectLabelsHint",
    kind: "count",
  },
  {
    group: "storageAndLogs",
    name: "logMaxRunMiB",
    label: "logKeptPerRun",
    hint: "logKeptPerRunHint",
    kind: "count",
  },
  {
    group: "storageAndLogs",
    name: "usageMaxAttemptMiB",
    label: "usageKeptPerAttempt",
    hint: "usageKeptPerAttemptHint",
    kind: "count",
  },
  {
    group: "storageAndLogs",
    name: "logFlushInterval",
    label: "logDeliveryInterval",
    hint: "logDeliveryIntervalHint",
    kind: "duration",
  },
  {
    group: "storageAndLogs",
    name: "logs.stdout",
    label: "logsToOutput",
    hint: "logsToOutputHint",
    kind: "flag",
  },
  // Each row pairs a default request with its limit; the maxima follow.
  ...(["cpu", "memory", "disk"] as const).flatMap((amount) =>
    (["requests", "limits"] as const).map((kind) => ({
      group: "jobCompute" as const,
      name: `compute.defaults.${kind}.${amount}` as const,
      label: `${amount}${kind === "requests" ? "Request" : "Limit"}` as const,
      hint: `${amount}Hint` as const,
      kind: "quantity" as const,
    })),
  ),
  ...(["cpu", "memory", "disk"] as const).map((amount) => ({
    group: "jobCompute" as const,
    name: `compute.maximum.${amount}` as const,
    label: `${amount}Maximum` as const,
    hint: "maximumHint" as const,
    kind: "quantity" as const,
  })),
  {
    group: "installationCheck",
    name: "selftestImage",
    label: "checkImage",
    hint: "checkImageHint",
    kind: "text",
  },
];

const groups = [...new Set(fields.map((field) => field.group))];

function settingValue(
  settings: Settings,
  name: (typeof fields)[number]["name"],
): string {
  if (name.startsWith("limits.")) {
    return String(
      settings.limits[name.slice("limits.".length) as keyof Settings["limits"]],
    );
  }
  if (name.startsWith("technicalRetry.")) {
    return String(
      settings.technicalRetry[
        name.slice("technicalRetry.".length) as keyof Settings["technicalRetry"]
      ] ?? "5m",
    );
  }
  if (name === "logs.stdout") return String(settings.logs.stdout);
  if (name.startsWith("compute.")) {
    let value: unknown = settings;
    for (const key of name.split("."))
      value = (value as Record<string, unknown> | undefined)?.[key];
    return typeof value === "string" ? value : "";
  }
  return String(settings[name as keyof Settings]);
}

function settingPatch(
  name: (typeof fields)[number]["name"],
  value: string,
  kind: string,
): Patch {
  const one = kind === "count" ? Number(value) : value;
  if (name === "logs.stdout") return { logs: { stdout: value === "true" } };
  if (name.startsWith("limits.")) {
    return { limits: { [name.slice("limits.".length)]: one } } as Patch;
  }
  if (name.startsWith("technicalRetry.")) {
    return {
      technicalRetry: { [name.slice("technicalRetry.".length)]: one },
    } as Patch;
  }
  if (name.startsWith("compute.")) {
    return name
      .split(".")
      .reduceRight<unknown>((inner, key) => ({ [key]: inner }), one) as Patch;
  }
  return { [name]: one } as Patch;
}

// Patches for two amounts of the same group must not replace each other.
function mergePatch(into: Patch, one: Patch): Patch {
  const merge = (a: unknown, b: unknown): unknown =>
    a && b && typeof a === "object" && typeof b === "object"
      ? Object.fromEntries(
          [...new Set([...Object.keys(a), ...Object.keys(b)])].map((key) => [
            key,
            merge(
              (a as Record<string, unknown>)[key],
              (b as Record<string, unknown>)[key],
            ),
          ]),
        )
      : (b ?? a);
  return merge(into, one) as Patch;
}

// Admission and the installation check are drawn on the overview; this section
// holds the settings themselves.
export function Execution(): ReactElement {
  const cache = useQueryClient();
  const can = useAllowed();
  const answer = useApiQuery(["settings"], settings, () => true);
  const text = useMessages(messages);
  const { yaml, showYaml, editStateChanged, guard } = useConfigurationEditor();
  return (
    <div className="admin-layout admin-layout--one">
      {guard}
      <PageActions>
        <ModeSwitch yaml={yaml} show={showYaml} />
      </PageActions>
      {yaml && (
        <ConfigurationSource
          onEditStateChange={editStateChanged}
          subject="execution"
          editable={can("update-settings") === true}
          applied={() => {
            void cache.invalidateQueries({ queryKey: ["settings"] });
            void cache.invalidateQueries({ queryKey: ["standing"] });
          }}
        />
      )}
      {!yaml && answer === undefined && <Note>{text.reading}</Note>}
      {!yaml && answer !== undefined && !answer.ok && (
        <Note error>{errorMessage(answer.error)}</Note>
      )}
      {!yaml && answer !== undefined && answer.ok && (
        <Policy
          editable={can("update-settings") === true}
          onEditStateChange={editStateChanged}
          settings={answer.value}
          changed={async () => {
            await cache.invalidateQueries({ queryKey: ["settings"] });
            await cache.invalidateQueries({ queryKey: ["standing"] });
          }}
        />
      )}
    </div>
  );
}

// Send only edited fields to avoid overwriting unrelated concurrent changes.
function Policy({
  editable,
  settings,
  changed,
  onEditStateChange,
}: {
  onEditStateChange: (state: ConfigurationEditState) => void;
  editable: boolean;
  settings: Settings;
  changed: () => Promise<void>;
}): ReactElement {
  const [draft, setDraft] = useState<Record<string, string>>({});
  const [sending, setSending] = useState(false);
  const [error, setError] = useState<ApiError | undefined>(undefined);
  const [message, setMessage] = useState("");
  const text = useMessages(messages);
  const fieldText = useMessages(fieldTexts);

  // Polling must not discard unsaved edits when another operator changes settings.

  const edited = fields.filter((field) => {
    const typed = draft[field.name];
    return typed !== undefined && typed !== settingValue(settings, field.name);
  });

  const dirty = edited.length > 0;
  function edit(name: (typeof fields)[number]["name"], value: string) {
    // Reverting a field releases it to subsequent server updates.
    setDraft((previous) => {
      const next = { ...previous };
      if (value === settingValue(settings, name)) delete next[name];
      else next[name] = value;
      return next;
    });
  }
  useEffect(
    () => onEditStateChange({ dirty, busy: sending }),
    [dirty, sending, onEditStateChange],
  );

  async function submit(event: FormEvent): Promise<void> {
    event.preventDefault();
    if (!editable || sending) return;
    setSending(true);
    setError(undefined);
    setMessage("");
    let patch: Patch = {};
    for (const field of edited)
      patch = mergePatch(
        patch,
        settingPatch(field.name, draft[field.name], field.kind),
      );
    const answer = await changeSettings(patch);
    setSending(false);
    if (!answer.ok) {
      setError(answer.error);
      return;
    }
    setDraft({});
    setMessage(text.updated);
    await changed();
  }

  return (
    <form
      className="card admin-card admin-wide settings-form"
      onSubmit={(event) => void submit(event)}
    >
      <div className="admin-card__heading">
        <div>
          <h2>{text.executionSettings}</h2>
          <p>{text.executionIntro}</p>
        </div>
        <span
          className={
            edited.length === 0 ? "pill pill--flat" : "pill pill--wait"
          }
        >
          {edited.length === 0 ? text.noChanges : text.changed(edited.length)}
        </span>
      </div>
      {error !== undefined && (
        <p className="admin-fault" role="alert">
          {errorMessage(error)}
        </p>
      )}
      {groups.map((group) => (
        <fieldset className="settings-section" key={group}>
          <legend>{fieldText[group]}</legend>
          <div className="admin-fields">
            {fields
              .filter((field) => field.group === group)
              .map((field) =>
                field.kind === "flag" ? (
                  <Checkbox
                    key={field.name}
                    label={fieldText[field.label]}
                    hint={fieldText[field.hint]}
                    disabled={!editable || sending}
                    value={
                      (draft[field.name] ??
                        settingValue(settings, field.name)) === "true"
                    }
                    set={(on) =>
                      edit(field.name, String(on))
                    }
                  />
                ) : (
                  <div className="fld" key={field.name}>
                    <label className="fld__k" htmlFor={`setting-${field.name}`}>
                      {fieldText[field.label]}
                    </label>
                    {editable ? (
                      <input
                        id={`setting-${field.name}`}
                        disabled={sending}
                        type={field.kind === "count" ? "number" : "text"}
                        min={field.kind === "count" ? "0" : undefined}
                        step={field.kind === "count" ? "1" : undefined}
                        // An empty check image selects the built-in default and an
                        // empty compute amount is unset, so these may be cleared.
                        required={
                          field.kind !== "text" && field.kind !== "quantity"
                        }
                        value={
                          draft[field.name] ?? settingValue(settings, field.name)
                        }
                        aria-describedby={`setting-${field.name}-hint`}
                        onChange={(event) =>
                          edit(field.name, event.target.value)
                        }
                      />
                    ) : (
                      <output id={`setting-${field.name}`}>
                        {settingValue(settings, field.name) || "—"}
                      </output>
                    )}
                    <span id={`setting-${field.name}-hint`} className="fld__n">
                      {fieldText[field.hint]}
                    </span>
                  </div>
                ),
              )}
          </div>
        </fieldset>
      ))}
      {editable && (
        <div className="admin-actions">
          <Button
            variant="primary"
            type="submit"
            disabled={sending || edited.length === 0}
          >
            {text.apply}
          </Button>
          <Button
            variant="outline"
            type="button"
            disabled={sending || edited.length === 0}
            onClick={() => {
              setDraft({});
              setError(undefined);
              setMessage("");
            }}
          >
            {text.discard}
          </Button>
        </div>
      )}
      <p className="admin-feedback" role="status">
        {message}
      </p>
    </form>
  );
}

export function Scheduling({
  status,
}: {
  status: ProjectStatus;
}): ReactElement {
  const can = useAllowed();
  const cache = useQueryClient();
  const [updating, setUpdating] = useState(false);
  const [error, setError] = useState<ApiError | undefined>(undefined);
  const text = useMessages(messages);

  async function toggleStandby(): Promise<void> {
    setUpdating(true);
    setError(undefined);
    const answer = await (status.paused ? resumeProject() : standby());
    if (!answer.ok) setError(answer.error);
    await cache.invalidateQueries({ queryKey: ["standing"] });
    await cache.invalidateQueries({ queryKey: ["doing"] });
    setUpdating(false);
  }

  return (
    <section className="card admin-card">
      <div className="admin-card__heading">
        <h2>{text.scheduling}</h2>
        <span className={status.paused ? "pill pill--wait" : "pill pill--run"}>
          <i aria-hidden="true" />
          {status.paused ? text.standby : text.running}
        </span>
      </div>
      <p>{text.standbyIntro}</p>
      {error !== undefined && (
        <p className="admin-fault" role="alert">
          {errorMessage(error)}
        </p>
      )}
      <Button
        variant="outline"
        type="button"
        disabled={
          updating || !can(status.paused ? "resume-project" : "stand-by")
        }
        onClick={() => void toggleStandby()}
      >
        {status.paused ? text.resume : text.putOnStandby}
      </Button>
    </section>
  );
}

const stagePills: Record<string, string> = {
  succeeded: "pill pill--done",
  failed: "pill pill--stop",
  pending: "pill pill--wait",
  skipped: "pill pill--flat",
};

export function InstallationCheck(): ReactElement {
  const cache = useQueryClient();
  const answer = useApiQuery(
    ["selftest"],
    selftest,
    (result) => result.ok && result.value.state === "running",
  );
  const [starting, setStarting] = useState(false);
  const [error, setError] = useState<ApiError | undefined>(undefined);
  const text = useMessages(messages);
  const states = useMessages(checkStates);
  const stageLabels: Record<string, string> = useMessages(stageNames);
  const report = answer !== undefined && answer.ok ? answer.value : undefined;
  const running = report?.state === "running";
  // An ordos project that has never been checked answers 404; that is not a fault.
  const missing =
    answer !== undefined && !answer.ok && answer.error.code === "NOT_FOUND";
  const fault =
    answer !== undefined && !answer.ok && !missing ? answer.error : undefined;

  async function start(): Promise<void> {
    setStarting(true);
    setError(undefined);
    const started = await startSelftest();
    setStarting(false);
    if (!started.ok) {
      setError(started.error);
      return;
    }
    cache.setQueryData(["selftest"], started);
    await cache.invalidateQueries({ queryKey: ["selftest"] });
  }

  return (
    <section className="card admin-card">
      <div className="admin-card__heading">
        <h2>{text.installationCheck}</h2>
        {report !== undefined && (
          <span className={checkPill(report.state)}>
            <i aria-hidden="true" />
            {states[report.state]}
          </span>
        )}
      </div>
      <p>{text.checkIntro}</p>
      {fault !== undefined && (
        <p className="admin-fault" role="alert">
          {errorMessage(fault)}
        </p>
      )}
      {error !== undefined && (
        <p className="admin-fault" role="alert">
          {errorMessage(error)}
        </p>
      )}
      <Button
        variant="outline"
        type="button"
        disabled={starting || running}
        onClick={() => void start()}
      >
        {running ? text.checkRunning : text.checkInstallation}
      </Button>
      {missing && <p className="admin-caption">{text.noCheck}</p>}
      {report !== undefined && (
        <>
          <ul className="check-stages">
            {report.stages.map((stage: SelftestStage) => (
              <li key={stage.name}>
                <span className="check-stages__k">
                  {stageLabels[stage.name] ?? stage.name}
                </span>
                <span className={stagePills[stage.state] ?? "pill pill--flat"}>
                  {states[stage.state]}
                </span>
                {stage.detail !== undefined && stage.detail !== "" && (
                  <span className="check-stages__n">{stage.detail}</span>
                )}
              </li>
            ))}
          </ul>
          <p className="admin-caption">
            {text.image(report.image)}
            {!report.removed &&
              report.state !== "running" &&
              text.cleanupIncomplete(report.removalDetail ?? text.seeServerLog)}
          </p>
        </>
      )}
    </section>
  );
}

function checkPill(state: SelftestReport["state"]): string {
  if (state === "passed") return "pill pill--done";
  if (state === "running") return "pill pill--run";
  return "pill pill--stop";
}

const messages = defineMessages({
  en: {
    reading: "Reading the settings.",
    updated: "Settings updated.",
    executionSettings: "Execution settings",
    executionIntro:
      "Changes apply immediately to scheduling. Running jobs retain their execution settings.",
    noChanges: "No changes",
    changed: (count: number) => `${count} changed`,
    apply: "Apply changes",
    discard: "Discard changes",
    scheduling: "Scheduling",
    standby: "standby",
    running: "running",
    standbyIntro:
      "Standby blocks new work. Active jobs finish, and queued jobs wait for resumption.",
    resume: "Resume ordos",
    putOnStandby: "Put ordos on standby",
    installationCheck: "Installation check",
    checkIntro:
      "Checks container startup, worker access, artefact transfers and logs. Runs even on standby, using reserved capacity. Temporary jobs are removed afterwards.",
    checkRunning: "Check running",
    checkInstallation: "Check the installation",
    noCheck: "No check has run yet.",
    image: (image: string) => `Image ${image}`,
    cleanupIncomplete: (detail: string) => `. Cleanup incomplete: ${detail}`,
    seeServerLog: "see the server log",
  },
  fr: {
    reading: "Lecture des paramètres.",
    updated: "Paramètres mis à jour.",
    executionSettings: "Paramètres d'exécution",
    executionIntro:
      "Les modifications s'appliquent immédiatement à la planification. Les jobs en cours conservent leurs paramètres d'exécution.",
    noChanges: "Aucune modification",
    changed: (count) => (count <= 1 ? `${count} modifié` : `${count} modifiés`),
    apply: "Appliquer les modifications",
    discard: "Abandonner les modifications",
    scheduling: "Planification",
    standby: "en veille",
    running: "en marche",
    standbyIntro:
      "La mise en veille bloque le nouveau travail. Les jobs actifs se terminent et les jobs en file d'attente attendent la reprise.",
    resume: "Reprendre ordos",
    putOnStandby: "Mettre ordos en veille",
    installationCheck: "Vérification de l'installation",
    checkIntro:
      "Vérifie le démarrage des conteneurs, l'accès des workers, les transferts d'artefacts et les logs. S'exécute même en veille, sur une capacité réservée. Les jobs temporaires sont ensuite supprimés.",
    checkRunning: "Vérification en cours",
    checkInstallation: "Vérifier l'installation",
    noCheck: "Aucune vérification n'a encore été exécutée.",
    image: (image) => `Image ${image}`,
    cleanupIncomplete: (detail) => `. Nettoyage incomplet : ${detail}`,
    seeServerLog: "voir les logs du serveur",
  },
});

type FieldText = keyof (typeof fieldTexts)["en"];

const fieldTexts = defineMessages({
  en: {
    scheduling: "Scheduling",
    timeouts: "Timeouts",
    technicalRetries: "Technical retries",
    storageAndLogs: "Storage and logs",
    jobCompute: "Job compute",
    installationCheck: "Installation check",
    concurrentJobs: "Concurrent jobs",
    concurrentJobsHint: "Maximum number of jobs that can run at once.",
    priorityInterval: "Priority interval",
    priorityIntervalHint:
      "Scheduling advantage per priority point. Zero disables priority weighting.",
    creatingLimit: "Container creation timeout",
    creatingLimitHint: "Maximum container creation time.",
    startingLimit: "Container startup timeout",
    startingLimitHint:
      "How long a container may take to run its first command.",
    jobLimit: "Job limit",
    jobLimitHint: "How long a job may run. Zero is no limit.",
    longestJob: "Longest job",
    longestJobHint:
      "Maximum job duration, including jobs with their own timeout. Zero disables this ceiling.",
    runLimit: "Run limit",
    runLimitHint: "How long a run may take. Zero is no limit.",
    stopGracePeriod: "Stop grace period",
    stopGracePeriodHint:
      "How long a container is given to stop before it is killed.",
    cleanupTimeout: "Cleanup timeout",
    cleanupTimeoutHint: "Maximum time for runtime cleanup operations.",
    technicalAttempts: "Technical attempts",
    technicalAttemptsHint:
      "Total attempts after a startup failure or a lost worker, including the first attempt. Set to 1 to disable retries. Jobs that report a result skip these retries.",
    technicalRetryDelay: "Technical retry delay",
    technicalRetryDelayHint:
      "Wait before the second attempt; later waits double.",
    technicalRetryDelayCap: "Technical retry delay cap",
    technicalRetryDelayCapHint:
      "Maximum wait between technical attempts. Zero disables waiting.",
    networkRetryDelayCap: "Network retry delay cap",
    networkRetryDelayCapHint: "Maximum delay between worker network retries.",
    artefactLimit: "Artefact limit (MiB)",
    artefactLimitHint: "The largest artefact a job may push.",
    objectLabels: "Object labels (KiB)",
    objectLabelsHint:
      "Total names and values one object may carry. Knowledge entry and memory metadata are bounded separately.",
    logKeptPerRun: "Log kept per run (MiB)",
    logKeptPerRunHint: "How much of a run's output is kept.",
    usageKeptPerAttempt: "Usage kept per attempt (MiB)",
    usageKeptPerAttemptHint: "Maximum usage report storage per attempt.",
    logDeliveryInterval: "Log delivery interval",
    logDeliveryIntervalHint: "How often a running command's output is sent.",
    logsToOutput: "Write the jobs' logs to the server's output",
    logsToOutputHint:
      "One line per log record, after ORDOS-LOG, for a log collector. The logs are also kept in ordos.",
    checkImage: "Check image",
    checkImageHint:
      "Image the installation check runs. Empty uses the built-in default. Include a shell, mktemp, mv, rm and curl or wget. BusyBox wget also needs sha256sum.",
    cpuRequest: "Default CPU request",
    cpuLimit: "Default CPU limit",
    memoryRequest: "Default memory request",
    memoryLimit: "Default memory limit",
    diskRequest: "Default disk request",
    diskLimit: "Default disk limit",
    cpuHint:
      "In cores, such as 500m or 2. Used when a workflow, step and job leave it unset.",
    memoryHint:
      "Such as 512Mi or 4Gi. Used when a workflow, step and job leave it unset.",
    diskHint:
      "Such as 10Gi. Used when a workflow, step and job leave it unset.",
    cpuMaximum: "Largest CPU amount",
    memoryMaximum: "Largest memory amount",
    diskMaximum: "Largest disk amount",
    maximumHint:
      "You cannot publish a larger request or limit. Leave blank for no maximum.",
  },
  fr: {
    scheduling: "Planification",
    timeouts: "Délais d'expiration",
    technicalRetries: "Nouvelles tentatives techniques",
    storageAndLogs: "Stockage et logs",
    jobCompute: "Calcul des jobs",
    installationCheck: "Vérification de l'installation",
    concurrentJobs: "Jobs simultanés",
    concurrentJobsHint: "Nombre maximal de jobs exécutés en même temps.",
    priorityInterval: "Intervalle de priorité",
    priorityIntervalHint:
      "Avance de planification par point de priorité. Zéro désactive la pondération par priorité.",
    creatingLimit: "Limite de création",
    creatingLimitHint: "Durée maximale de création d'un conteneur.",
    startingLimit: "Limite de démarrage",
    startingLimitHint:
      "Temps accordé à un conteneur pour exécuter sa première commande.",
    jobLimit: "Limite par job",
    jobLimitHint: "Durée maximale d'un job. Zéro signifie aucune limite.",
    longestJob: "Durée maximale des jobs",
    longestJobHint:
      "Durée maximale d'un job, y compris les jobs ayant leur propre délai d'expiration. Zéro désactive ce plafond.",
    runLimit: "Limite par run",
    runLimitHint: "Durée maximale d'un run. Zéro signifie aucune limite.",
    stopGracePeriod: "Délai de grâce à l'arrêt",
    stopGracePeriodHint:
      "Temps accordé à un conteneur pour s'arrêter avant son arrêt forcé.",
    cleanupTimeout: "Délai d'expiration du nettoyage",
    cleanupTimeoutHint:
      "Durée maximale des opérations de nettoyage du runtime.",
    technicalAttempts: "Tentatives techniques",
    technicalAttemptsHint:
      "Nombre total de tentatives après un échec au démarrage ou la perte d'un worker, première incluse. 1 désactive les nouvelles tentatives. Les résultats signalés ne sont jamais retentés.",
    technicalRetryDelay: "Délai de nouvelle tentative technique",
    technicalRetryDelayHint:
      "Attente avant la deuxième tentative ; les attentes suivantes doublent.",
    technicalRetryDelayCap: "Plafond du délai de nouvelle tentative technique",
    technicalRetryDelayCapHint:
      "Attente maximale entre les tentatives techniques. Zéro désactive l'attente.",
    networkRetryDelayCap: "Plafond du délai de nouvelle tentative réseau",
    networkRetryDelayCapHint:
      "Délai maximal entre les nouvelles tentatives réseau du worker.",
    artefactLimit: "Limite par artefact (Mio)",
    artefactLimitHint: "Le plus grand artefact qu'un job peut envoyer.",
    objectLabels: "Étiquettes d'objet (Kio)",
    objectLabelsHint:
      "Total des noms et valeurs qu'un objet peut porter. Les métadonnées des entrées de connaissance et des mémoires sont limitées séparément.",
    logKeptPerRun: "Logs conservés par run (Mio)",
    logKeptPerRunHint: "Quantité de sortie conservée pour un run.",
    usageKeptPerAttempt: "Consommation conservée par tentative (Mio)",
    usageKeptPerAttemptHint:
      "Stockage maximal des rapports de consommation par tentative.",
    logDeliveryInterval: "Intervalle d'envoi des logs",
    logDeliveryIntervalHint:
      "Fréquence d'envoi de la sortie d'une commande en cours.",
    logsToOutput: "Écrire les logs des jobs sur la sortie du serveur",
    logsToOutputHint:
      "Une ligne par enregistrement de log, après ORDOS-LOG, pour un collecteur de logs. Les logs sont aussi conservés dans ordos.",
    checkImage: "Image de vérification",
    checkImageHint:
      "Image exécutée par la vérification de l'installation. Si ce champ est vide, l'image intégrée par défaut est utilisée. Prévoyez un shell, mktemp, mv, rm et curl ou wget. Le wget de BusyBox nécessite aussi sha256sum.",
    cpuRequest: "Demande de CPU par défaut",
    cpuLimit: "Limite de CPU par défaut",
    memoryRequest: "Demande de mémoire par défaut",
    memoryLimit: "Limite de mémoire par défaut",
    diskRequest: "Demande de disque par défaut",
    diskLimit: "Limite de disque par défaut",
    cpuHint:
      "En cœurs, par exemple 500m ou 2. Utilisée quand le workflow, l'étape et le job ne la définissent pas.",
    memoryHint:
      "Par exemple 512Mi ou 4Gi. Utilisée quand le workflow, l'étape et le job ne la définissent pas.",
    diskHint:
      "Par exemple 10Gi. Utilisée quand le workflow, l'étape et le job ne la définissent pas.",
    cpuMaximum: "Quantité maximale de CPU",
    memoryMaximum: "Quantité maximale de mémoire",
    diskMaximum: "Quantité maximale de disque",
    maximumHint:
      "La publication refuse une demande ou une limite supérieure. Laissez vide pour ne pas fixer de limite.",
  },
});

const stageNames = defineMessages({
  en: {
    database: "Database",
    storage: "Object storage",
    runtime: "Container runtime",
    container: "Container start",
    worker: "Worker callback",
    "probe-job": "Check file read and upload",
    "verify-job": "Artefact read back",
    logs: "Log delivery",
    "log-archive": "Log archival",
  },
  fr: {
    database: "Base de données",
    storage: "Stockage objet",
    runtime: "Runtime de conteneurs",
    container: "Démarrage du conteneur",
    worker: "Rappel du worker",
    "probe-job": "Lecture et import du fichier de vérification",
    "verify-job": "Relecture de l'artefact",
    logs: "Envoi des logs",
    "log-archive": "Archivage des logs",
  },
});

const checkStates = defineMessages({
  en: {
    running: "running",
    passed: "passed",
    failed: "failed",
    interrupted: "interrupted",
    pending: "pending",
    succeeded: "succeeded",
    skipped: "skipped",
  },
  fr: {
    running: "en cours",
    passed: "réussie",
    failed: "en échec",
    interrupted: "interrompue",
    pending: "en attente",
    succeeded: "réussie",
    skipped: "ignorée",
  },
});

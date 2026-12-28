import { useId, useRef, useState } from "react";
import type { FormEvent, ReactElement } from "react";
import { flushSync } from "react-dom";
import { useNavigate } from "@tanstack/react-router";
import { useQueryClient } from "@tanstack/react-query";
import { Button } from "../../../design-system/src/components/Button";
import { Field } from "../../../design-system/src/components/Field";
import { IconButton } from "../../../design-system/src/components/IconButton";
import { Close, Plus } from "../../../design-system/src/components/icons";
import { Picker } from "../../../design-system/src/components/Picker";
import type { PickerOption } from "../../../design-system/src/components/Picker";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import { parseElement, runPage, startTrial } from "../api/api";
import type {
  ApiError,
  DefinitionsDraft,
  NewTrial,
  Run,
  WorkflowSpec,
} from "../api/api";
import { errorMessage } from "../api/errors";
import { formatElement, formatMoment } from "../format";
import { Checkbox, Choice, Text, TextArea } from "../parts/field";
import { confirmDiscard, Drawer } from "../parts/drawer";
import { Note } from "../parts/note";
import { stateName } from "../parts/pill";
import { useAllowed } from "../shell/permissions";
import { useApiQuery } from "../shell/queries";
import { inheritDefaults } from "../api/workflow-defaults";
import { commandText } from "./job";
import "./trial-dialog.css";

// The jobs a step runs, in the order they start.
function stepJobs(step: WorkflowSpec["steps"][number]): string[] {
  return [step.before, ...(step.jobs ?? []), step.after].filter(
    (name): name is string => !!name,
  );
}

// A part of a workflow a trial can run alone, as the picker names it.
const partValue = (step?: string, job?: string) =>
  JSON.stringify([step ?? null, job ?? null]);

function readPart(value: string): { step?: string; job?: string } {
  const [step, job] = JSON.parse(value) as (string | null)[];
  return { ...(step ? { step } : {}), ...(job ? { job } : {}) };
}

// The names of the variables a part of a workflow reads.
function readVariables(value: unknown, names: Set<string>): void {
  if (Array.isArray(value)) for (const one of value) readVariables(one, names);
  else if (value !== null && typeof value === "object")
    for (const [key, one] of Object.entries(value)) {
      if (key === "variable" && typeof one === "string") names.add(one);
      else readVariables(one, names);
    }
}

interface Mock {
  id: string;
  // The command it replaces: its job and place, from 1.
  at: string;
  script: string;
}

const commandAt = (job: string, command: number) =>
  JSON.stringify([job, command]);

// Start a trial of a draft: what to run, on which element, with which inputs.
export function TrialDialog({
  draft,
  workflow: initial,
  close,
}: {
  draft: DefinitionsDraft;
  workflow?: string;
  close: () => void;
}): ReactElement {
  const text = useMessages(messages);
  const can = useAllowed();
  const canRead = useAllowed(true)("read-run");
  const [created, setCreated] = useState<string>();
  const navigate = useNavigate();
  const cache = useQueryClient();
  const frame = useRef<HTMLDialogElement>(null);
  const partId = useId();
  const workflows = draft.definitions.workflows;
  const ids = Object.keys(workflows).sort();
  const [workflow, setWorkflow] = useState(
    initial && Object.hasOwn(workflows, initial) ? initial : (ids[0] ?? ""),
  );
  const [part, setPart] = useState(partValue());
  const [element, setElement] = useState("");
  const [copyContext, setCopyContext] = useState(false);
  const [source, setSource] = useState<"event" | "run">("event");
  const [name, setName] = useState("");
  const [content, setContent] = useState("");
  const [past, setPast] = useState("");
  const [visit, setVisit] = useState("");
  const [mocks, setMocks] = useState<Mock[]>([]);
  // The arm chosen by experiment, empty for the element's.
  const [arms, setArms] = useState<Record<string, string>>({});
  const [error, setError] = useState<ApiError>();
  const [sending, setSending] = useState(false);
  const canList = can("list-runs") === true;
  const pastRuns = useApiQuery(
    ["run-page", "past", workflow],
    () => runPage({ workflow, sort: "created", order: "desc" }, { limit: 50 }),
    () => false,
    source !== "run" || !canList || workflow === "",
  );

  const spec = workflows[workflow];
  const steps = spec?.steps ?? [];
  const alone = readPart(part);
  const parts: PickerOption[] = [
    { value: partValue(), label: text.whole },
    ...steps.map((step) => ({
      value: partValue(step.name),
      label: step.name,
      group: text.steps,
    })),
    ...steps.flatMap((step) =>
      stepJobs(step).map((job) => ({
        value: partValue(step.name, job),
        label: job,
        description: step.name,
        group: text.jobs,
      })),
    ),
  ];
  const jobs = new Set(
    alone.job
      ? [alone.job]
      : steps
          .filter((step) => !alone.step || step.name === alone.step)
          .flatMap(stepJobs),
  );
  const commands = [...jobs].flatMap((job) =>
    (spec?.jobs?.[job]?.commands ?? []).map((command, index) => ({
      value: commandAt(job, index + 1),
      label: `${index + 1}. ${commandText(command).split("\n")[0]}`,
      group: job,
    })),
  );
  // Match the jobs left after selection, inheritance and command mocks.
  const read = new Set<string>();
  const defaults = inheritDefaults(
    { context: draft.definitions.context },
    spec ?? {},
  );
  for (const step of steps) {
    if (alone.step && step.name !== alone.step) continue;
    const layer = inheritDefaults(defaults, step);
    for (const name of stepJobs(step)) {
      const job = spec?.jobs?.[name];
      if (!job || !jobs.has(name)) continue;
      const effective = inheritDefaults(layer, job);
      readVariables(Object.values(effective.env ?? {}), read);
      readVariables(Object.values(effective.files ?? {}), read);
      for (const variable of effective.access?.read?.variables ?? [])
        read.add(variable);
      job.commands?.forEach((command, index) => {
        if (
          command.agent === undefined ||
          mocks.some((mock) => mock.at === commandAt(name, index + 1))
        )
          return;
        readVariables([effective.context, command.prompt], read);
      });
    }
  }
  const experiments = [
    ...new Set(
      Object.entries(draft.definitions.variables ?? {}).flatMap(
        ([name, variable]) =>
          typeof variable === "object" && read.has(name)
            ? [variable.experiment]
            : [],
      ),
    ),
  ].sort();
  const chosenArms = Object.fromEntries(
    experiments.flatMap((name) =>
      Object.hasOwn(arms, name) && arms[name] ? [[name, arms[name]]] : [],
    ),
  );
  const replaceable = commands.filter(
    (command) => !mocks.some((mock) => mock.at === command.value),
  );
  // Mocks of commands the trial no longer runs are not sent.
  const shownMocks = mocks.filter((mock) =>
    commands.some((command) => command.value === mock.at),
  );
  const runs = pastRuns?.ok ? pastRuns.value.runs : [];
  // Each visit of the chosen run to the step tried.
  const visits =
    runs
      .find((run) => run.id === past)
      ?.pipeline?.find((step) => step.name === alone.step)?.entries ?? [];
  const dirty =
    element + name + content + past !== "" ||
    copyContext ||
    mocks.length > 0 ||
    Object.keys(chosenArms).length > 0;
  const complete =
    spec !== undefined &&
    (source === "run"
      ? past.trim() !== ""
      : element.trim() !== "" && (content === "" || name.trim() !== "")) &&
    shownMocks.every((mock) => mock.script.trim() !== "");

  function request(): NewTrial {
    return {
      draft: draft.id,
      etag: draft.etag,
      workflow,
      ...alone,
      ...(element.trim() ? { element: parseElement(element.trim()) } : {}),
      ...(copyContext ? { copyContext } : {}),
      ...(Object.keys(chosenArms).length > 0 ? { arms: chosenArms } : {}),
      ...(source === "run"
        ? {
            replay: {
              run: past.trim(),
              ...(visits.includes(Number(visit))
                ? { stepEntry: Number(visit) }
                : {}),
            },
          }
        : name.trim()
          ? { events: [{ name: name.trim(), content }] }
          : {}),
      ...(shownMocks.length > 0
        ? {
            mocks: shownMocks.map((mock) => {
              const [job, command] = JSON.parse(mock.at) as [string, number];
              return { job, command, run: mock.script };
            }),
          }
        : {}),
    };
  }

  async function submit(event: FormEvent): Promise<void> {
    event.preventDefault();
    if (!complete || sending || created) return;
    setError(undefined);
    setSending(true);
    const started = await startTrial(request());
    if (!started.ok) {
      setSending(false);
      setError(started.error);
      return;
    }
    await cache.invalidateQueries({ queryKey: ["run-page"] });
    if (!canRead) {
      setCreated(started.value.id);
      setSending(false);
      return;
    }
    flushSync(close);
    await navigate({
      to: "/runs/$run",
      params: { run: started.value.id },
      search: { from: `/trials?draft=${encodeURIComponent(draft.id)}` },
    });
  }

  function changeMock(id: string, change: Partial<Mock>): void {
    setMocks((all) =>
      all.map((mock) => (mock.id === id ? { ...mock, ...change } : mock)),
    );
  }

  if (created) {
    return (
      <Drawer frame={frame} busy={false} onClose={close} title={text.title}>
        <div className="drawer__b">
          <p role="status">{text.created(created)}</p>
          <Button onClick={close}>{text.close}</Button>
        </div>
      </Drawer>
    );
  }

  return (
    <Drawer
      frame={frame}
      busy={sending}
      dirty={dirty}
      onClose={close}
      title={text.title}
    >
      <form className="drawer__b" onSubmit={(event) => void submit(event)}>
        <fieldset disabled={sending}>
          <Note>{text.intro}</Note>
          <Choice
            label={text.workflow}
            value={workflow}
            options={ids}
            optionLabel={(id) =>
              workflows[id].name ? `${workflows[id].name} (${id})` : id
            }
            set={(id) => {
              setWorkflow(id);
              setPart(partValue());
              setPast("");
              setVisit("");
              setMocks([]);
            }}
          />
          <Field id={partId} label={text.part}>
            {(control) => (
              <Picker
                {...control}
                value={part}
                options={parts}
                onValueChange={(value) => {
                  setPart(value);
                  setVisit("");
                }}
              />
            )}
          </Field>
          <Choice
            label={text.inputs}
            value={source}
            options={["event", "run"]}
            optionLabel={(value) =>
              value === "run" ? text.fromRun : text.fromEvent
            }
            set={(value) => setSource(value as "event" | "run")}
          />
          {source === "event" ? (
            <>
              <Text
                label={text.event}
                value={name}
                set={setName}
                placeholder="opened"
                hint={text.eventHint}
              />
              <TextArea
                label={text.eventBody}
                value={content}
                set={setContent}
                rows={4}
                placeholder={text.eventBodyPlaceholder}
              />
            </>
          ) : (
            <>
              {canList ? (
                <>
                  <Choice
                    label={text.pastRun}
                    value={past}
                    options={runs.map((run) => run.id)}
                    optionLabel={(id) =>
                      runLabel(runs.find((run) => run.id === id))
                    }
                    set={(id) => {
                      setPast(id);
                      setVisit("");
                    }}
                    hint={
                      pastRuns?.ok && runs.length === 0
                        ? text.noPastRun
                        : text.pastRunHint
                    }
                  />
                  {pastRuns !== undefined && !pastRuns.ok && (
                    <Note error>{errorMessage(pastRuns.error)}</Note>
                  )}
                </>
              ) : (
                <Text
                  label={text.pastRunId}
                  value={past}
                  set={setPast}
                  hint={text.pastRunHint}
                />
              )}
              {visits.length > 1 && (
                <Choice
                  label={text.visit}
                  value={visit}
                  options={["", ...visits.map(String)]}
                  optionLabel={(entry) =>
                    entry === ""
                      ? text.lastVisit
                      : text.visitNumber(visits.indexOf(Number(entry)) + 1)
                  }
                  set={setVisit}
                  hint={text.visitHint}
                />
              )}
            </>
          )}
          <Text
            label={text.element}
            value={element}
            set={setElement}
            placeholder="change/1841"
            hint={source === "run" ? text.elementOfRun : text.elementHint}
          />
          <Checkbox
            label={text.copyContext}
            hint={text.copyContextHint}
            value={copyContext}
            set={setCopyContext}
          />
          {experiments.map((name) => (
            <Choice
              key={name}
              label={text.armOf(name)}
              value={Object.hasOwn(arms, name) ? arms[name] : ""}
              options={[
                "",
                ...Object.keys(
                  draft.definitions.experiments?.[name] ?? {},
                ).sort(),
              ]}
              optionLabel={(arm) => (arm === "" ? text.elementArm : arm)}
              set={(arm) => setArms({ ...arms, [name]: arm })}
            />
          ))}
          <section className="trial-mocks" aria-label={text.mocks}>
            <h3>{text.mocks}</h3>
            <p>{text.mocksHint}</p>
            {shownMocks.map((mock) => (
              <MockFields
                key={mock.id}
                mock={mock}
                options={commands.filter(
                  (command) =>
                    command.value === mock.at || replaceable.includes(command),
                )}
                change={(next) => changeMock(mock.id, next)}
                remove={() =>
                  setMocks((all) => all.filter((one) => one.id !== mock.id))
                }
              />
            ))}
            <Button
              type="button"
              variant="quiet"
              disabled={replaceable.length === 0}
              onClick={() =>
                setMocks((all) => [
                  ...all,
                  {
                    id: crypto.randomUUID(),
                    at: replaceable[0].value,
                    script: "",
                  },
                ])
              }
            >
              <Plus size={16} /> {text.addMock}
            </Button>
          </section>

          {error !== undefined && (
            <p className="note note--error" role="alert">
              {error.code === "CONFLICT"
                ? `${errorMessage(error)} ${text.reload}`
                : errorMessage(error)}
            </p>
          )}

          <div className="admin-actions">
            <Button
              variant="primary"
              type="submit"
              disabled={sending || !complete}
            >
              {sending ? text.starting : text.start}
            </Button>
            <Button
              type="button"
              onClick={() => {
                if (confirmDiscard(dirty)) frame.current?.close();
              }}
            >
              {text.cancel}
            </Button>
          </div>
        </fieldset>
      </form>
    </Drawer>
  );
}

function runLabel(run?: Run): string {
  if (!run) return "";
  return [
    formatElement(run.element),
    stateName(run.state),
    formatMoment(run.createdAt),
  ].join(" · ");
}

function MockFields({
  mock,
  options,
  change,
  remove,
}: {
  mock: Mock;
  options: PickerOption[];
  change: (next: Partial<Mock>) => void;
  remove: () => void;
}): ReactElement {
  const text = useMessages(messages);
  const id = useId();
  return (
    <div className="trial-mock">
      <div className="trial-mock__command">
        <Field id={id} label={text.command}>
          {(control) => (
            <Picker
              {...control}
              value={mock.at}
              options={options}
              onValueChange={(at) => change({ at })}
            />
          )}
        </Field>
        <IconButton label={text.removeMock} onClick={remove}>
          <Close />
        </IconButton>
      </div>
      <TextArea
        label={text.script}
        value={mock.script}
        set={(script) => change({ script })}
        rows={3}
        placeholder={'echo "done"'}
      />
    </div>
  );
}

const messages = defineMessages({
  en: {
    title: "Try the draft",
    created: (id: string) => `Trial ${id} started.`,
    close: "Close",
    intro:
      "The trial keeps its memory, files and entries in its own context, and changes neither knowledge nor cache. What its jobs do through the standard API or outside ordos is real.",
    workflow: "Workflow",
    part: "What to run",
    whole: "The whole workflow",
    steps: "One step",
    jobs: "One job",
    inputs: "Inputs",
    fromEvent: "An event",
    fromRun: "Those of a past run",
    event: "Event",
    eventHint: "Optional event name.",
    eventBody: "Event body",
    eventBodyPlaceholder: "JSON or YAML",
    pastRun: "Past run",
    pastRunId: "ID of the past run",
    pastRunHint:
      "Its events and, for a step or a job, what the previous steps had produced.",
    noPastRun: "This workflow has no run yet.",
    visit: "Visit to the step",
    visitHint: "The run entered this step several times.",
    lastVisit: "The last one",
    visitNumber: (number: number) => `Visit ${number}`,
    element: "Element",
    elementHint:
      "The jobs are told they work on it. Type and ID separated by a slash, for example change/1841.",
    elementOfRun: "Leave empty for the element of the past run.",
    copyContext: "Start with the element's memory and files",
    copyContextHint:
      "Copies them as they are now. Without it, the trial starts with an empty context.",
    armOf: (experiment: string) => `Arm of ${experiment}`,
    elementArm: "The element's, or a draw",
    mocks: "Replaced commands",
    mocksHint: "Run a script instead of a command, to avoid its effects.",
    addMock: "Replace a command",
    removeMock: "Keep the command",
    command: "Command",
    script: "Script to run instead",
    reload: "Reload the draft, then try again.",
    starting: "Starting…",
    start: "Start the trial",
    cancel: "Cancel",
  },
  fr: {
    title: "Essayer le brouillon",
    created: (id) => `Essai ${id} lancé.`,
    close: "Fermer",
    intro:
      "L'essai garde sa mémoire, ses fichiers et ses entrées dans son propre contexte, et ne change ni les connaissances ni le cache. Ce que ses jobs font par l'API standard ou hors d'ordos est réel.",
    workflow: "Workflow",
    part: "Ce qu'il exécute",
    whole: "Tout le workflow",
    steps: "Une étape",
    jobs: "Un job",
    inputs: "Entrées",
    fromEvent: "Un événement",
    fromRun: "Celles d'un run passé",
    event: "Événement",
    eventHint: "Nom de l'événement, facultatif.",
    eventBody: "Corps de l'événement",
    eventBodyPlaceholder: "JSON ou YAML",
    pastRun: "Run passé",
    pastRunId: "ID du run passé",
    pastRunHint:
      "Ses événements et, pour une étape ou un job, ce que les étapes précédentes avaient produit.",
    noPastRun: "Ce workflow n'a pas encore de run.",
    visit: "Passage dans l'étape",
    visitHint: "Le run est entré plusieurs fois dans cette étape.",
    lastVisit: "Le dernier",
    visitNumber: (number) => `Passage ${number}`,
    element: "Élément",
    elementHint:
      "Les jobs reçoivent cet élément. Type et ID séparés par une barre oblique, par exemple change/1841.",
    elementOfRun: "Laissez vide pour l'élément du run passé.",
    copyContext: "Partir de la mémoire et des fichiers de l'élément",
    copyContextHint:
      "Les copie tels qu'ils sont maintenant. Sinon, l'essai part d'un contexte vide.",
    armOf: (experiment) => `Bras de ${experiment}`,
    elementArm: "Celui de l'élément, ou un tirage",
    mocks: "Commandes remplacées",
    mocksHint:
      "Exécuter un script à la place d'une commande, pour éviter ses effets.",
    addMock: "Remplacer une commande",
    removeMock: "Garder la commande",
    command: "Commande",
    script: "Script à exécuter à la place",
    reload: "Rechargez le brouillon, puis recommencez.",
    starting: "Démarrage…",
    start: "Lancer l'essai",
    cancel: "Annuler",
  },
});

import type { FileValue, WorkflowValue } from "../api/workflow-defaults";
import { piecesOf, promptValue, type NamedPrompt } from "../prompts/pieces";
import type { JobDefaults } from "../api/workflow-defaults";
import { declaredDefaults } from "../api/workflow-defaults";
import { declaredAssignment } from "../api/assignments";
import { declaredCompute } from "../api/compute";
import type { JobInstruction } from "./workflow-draft";
import { blank, emptyJob, ordoswCommands, orderedJobs } from "./workflow-draft";
import type {
  Assignment,
  Definitions,
  EndpointDeclaration,
  WorkflowJob,
  WorkflowSpec as Spec,
  WorkflowStep,
  WorkflowTransition,
} from "../api/api";
import type {
  WorkflowDraft,
  JobDraft,
  JobDefaultsDraft,
  StepDraft,
  TransitionDraft,
} from "./workflow-draft";
import { savedName } from "./definition-names";
import {
  currentLanguage,
  defineMessages,
} from "../../../design-system/src/i18n";

// Convert between the editor model and the generated API types.
export type JobSpec = WorkflowJob;
export type TransitionSpec = WorkflowTransition;
export type StepSpec = WorkflowStep;
export type WorkflowSpec = Spec;
export type EndpointSpec = EndpointDeclaration;
export type DefinitionsDocument = Definitions;

export function isTriggerDefinitions(
  value: unknown,
): value is Record<string, EndpointSpec> {
  const object = (
    objectValue: unknown,
  ): objectValue is Record<string, unknown> =>
    !!objectValue &&
    typeof objectValue === "object" &&
    !Array.isArray(objectValue);
  const onlyKeys = (objectValue: Record<string, unknown>, keys: string[]) =>
    Object.keys(objectValue).every((key) => keys.includes(key));
  const optionalStrings = (
    objectValue: Record<string, unknown>,
    keys: string[],
  ) =>
    keys.every(
      (key) =>
        objectValue[key] === undefined ||
        typeof objectValue[key] === "string",
    );
  const entriesEndpoint = (endpoint: Record<string, unknown>): boolean =>
    endpoint.source === "entries" &&
    onlyKeys(endpoint, ["name", "source", "path", "proof", "triggers"]) &&
    optionalStrings(endpoint, ["name"]) &&
    (endpoint.path === undefined || endpoint.path === "") &&
    (endpoint.proof === undefined ||
      (object(endpoint.proof) &&
        onlyKeys(endpoint.proof, ["type"]) &&
        (endpoint.proof.type === undefined ||
          endpoint.proof.type === ""))) &&
    object(endpoint.triggers) &&
    Object.values(endpoint.triggers).every(
      (trigger) =>
        object(trigger) &&
        onlyKeys(trigger, [
          "description",
          "elementType",
          "section",
          "entry",
          "on",
          "when",
          "identifier",
        ]) &&
        optionalStrings(trigger, [
          "description",
          "elementType",
          "section",
          "entry",
          "on",
          "when",
        ]) &&
        (trigger.identifier === undefined || trigger.identifier === ""),
    );
  return (
    object(value) &&
    Object.values(value).every(
      (endpoint) =>
        object(endpoint) &&
        (entriesEndpoint(endpoint) ||
          (onlyKeys(endpoint, ["name", "path", "proof", "triggers"]) &&
            optionalStrings(endpoint, ["name"]) &&
            typeof endpoint.path === "string" &&
            object(endpoint.proof) &&
            onlyKeys(endpoint.proof, [
              "type",
              "header",
              "secret",
              "prefix",
              "roles",
            ]) &&
            ["none", "token", "hmac", "identity"].includes(
              String(endpoint.proof.type),
            ) &&
            optionalStrings(endpoint.proof, [
              "header",
              "secret",
              "prefix",
            ]) &&
            (endpoint.proof.roles === undefined ||
              (Array.isArray(endpoint.proof.roles) &&
                endpoint.proof.roles.every(
                  (role: unknown) => typeof role === "string",
                ))) &&
            object(endpoint.triggers) &&
            Object.values(endpoint.triggers).every(
              (trigger) =>
                object(trigger) &&
                onlyKeys(trigger, [
                  "description",
                  "when",
                  "identifier",
                  "event",
                  "body",
                  "dedupKey",
                ]) &&
                typeof trigger.when === "string" &&
                typeof trigger.identifier === "string" &&
                optionalStrings(trigger, [
                  "description",
                  "event",
                  "body",
                  "dedupKey",
                ]),
            ))),
    )
  );
}

const optional = (
  key: string,
  value: string | undefined,
): Record<string, string> => (value ? { [key]: value } : {});
// Repeated roles stay: the server says which one to remove.
const declaredRoles = (
  roles: Assignment[] | undefined,
): { roles?: Assignment[] } =>
  roles?.length ? { roles: roles.map(declaredAssignment) } : {};
function integer(value: string | undefined, fallback: number): number {
  if (!value) return fallback;
  if (!/^-?\d+$/.test(value) || !Number.isSafeInteger(Number(value)))
    throw new Error(messages[currentLanguage()].wholeNumber(value));
  return Number(value);
}
// The command and its prompt travel together in JSON and YAML.
export function jobSpec(job: JobDraft): JobSpec {
  const commands = job.sequence.map((item) => ({
    [item.type === "cmd" ? "run" : item.type]: item.command,
    ...(item.prompt !== undefined
      ? { prompt: promptValue(item.prompt) }
      : {}),
    ...(item.input !== undefined ? { input: item.input } : {}),
    ...(item.tokens && item.input === "acp" ? { tokens: true } : {}),
  }));
  const mapping = <Value extends WorkflowValue | FileValue>(
    pairs: { key: string; value: Value }[],
  ) => {
    const result: Record<string, Value> = {};
    for (const pair of pairs) {
      if (Object.hasOwn(result, pair.key))
        throw new Error(messages[currentLanguage()].duplicate(pair.key));
      Object.defineProperty(result, pair.key, {
        value: pair.value,
        enumerable: true,
        writable: true,
        configurable: true,
      });
    }
    return result;
  };
  const compute = declaredCompute(job.compute);
  return {
    ...optional("description", job.description),
    ...optional("image", job.image),
    ...optional("workdir", job.workdir),
    ...(job.runnerTags !== undefined
      ? { runnerTags: job.runnerTags.filter((tag) => tag !== "") }
      : {}),
    ...(compute ? { compute } : {}),
    commands,
    ...optional("timeout", job.timeout),
    ...(Object.keys(job.access).length
      ? { access: structuredClone(job.access) }
      : {}),
    ...declaredRoles(job.roles),
    ...(job.env.length ? { env: mapping(job.env) } : {}),
    ...(job.files.length ? { files: mapping(job.files) } : {}),
    ...(job.context?.length ? { context: promptValue(job.context) } : {}),
    ...(job.inheritContext !== undefined
      ? { inheritContext: job.inheritContext }
      : {}),
  };
}
export function transitionSpec(
  t: TransitionDraft,
  allowIncomplete = false,
): TransitionSpec {
  if (!allowIncomplete && !t.on.trim())
    throw new Error(messages[currentLanguage()].namedAction);
  return {
    on: t.on,
    ...(t.to.type === "end"
      ? { end: true }
      : t.to.type === "workflow"
        ? { workflow: t.to.value, ...optional("step", t.destinationStep) }
        : { step: t.to.value }),
    ...(t.to.type === "workflow" ? optional("emits", t.emits) : {}),
    ...(t.to.type === "workflow" && t.continue ? { continue: true } : {}),
    ...(t.to.type !== "end" && t.loopLimit !== ""
      ? { loopLimit: integer(t.loopLimit, 0) }
      : {}),
  };
}
export function stepSpec(
  draft: WorkflowDraft,
  at: number,
  allowIncomplete = false,
): StepSpec {
  const step = draft.steps[at];
  return {
    ...defaultsSpec(step.defaults),
    name: step.name,
    ...optional("description", step.description),
    ...optional("timeout", step.timeout),
    ...(step.before
      ? {
          before: step.before.name,
        }
      : {}),
    jobs: step.jobs.map((job) => job.name),
    ...(step.after
      ? {
          after: step.after.name,
        }
      : {}),
    ...(draft.transitions.some((t) => t.from === step.name)
      ? {
          transitions: draft.transitions
            .filter((t) => t.from === step.name)
            .map((t) => transitionSpec(t, allowIncomplete)),
        }
      : {}),
  };
}
export function workflowSpec(
  draft: WorkflowDraft,
  allowIncomplete = false,
): WorkflowSpec {
  const name = savedName(draft.name);
  return {
    ...(name ? { name } : {}),
    ...optional("description", draft.description),
    ...(draft.maxConcurrentRuns
      ? { maxConcurrentRuns: integer(draft.maxConcurrentRuns, 0) }
      : {}),
    ...(draft.maxConcurrentGroupRuns
      ? { maxConcurrentGroupRuns: integer(draft.maxConcurrentGroupRuns, 0) }
      : {}),
    ...optional("concurrencyGroup", draft.concurrencyGroup),
    ...(draft.aggregate ? { aggregate: true } : {}),
    ...(draft.reopens !== undefined ? { reopens: draft.reopens } : {}),
    ...(draft.priority ? { priority: integer(draft.priority, 0) } : {}),
    ...optional("timeout", draft.timeout),
    ...defaultsSpec(draft.defaults),
    ...declaredRoles(draft.roles),
    ...(draft.prompts ? { prompts: structuredClone(draft.prompts) } : {}),
    steps: draft.steps.map((_, at) => stepSpec(draft, at, allowIncomplete)),
    jobs: workflowJobs(draft),
    ...(draft.triggers.length
      ? { triggers: structuredClone(draft.triggers) }
      : {}),
  };
}
export function workflowJobs(
  draft: WorkflowDraft,
): Record<string, JobSpec> {
  const jobs: Record<string, JobSpec> = Object.fromEntries(
    Object.entries(draft.jobDefinitions ?? {}).map(([name, job]) => [
      name,
      jobSpec(job),
    ]),
  );
  const referenced = new Map<string, JobSpec>();
  for (const step of draft.steps) {
    for (const { job } of orderedJobs(step)) {
      if (job.missing) continue;
      const spec = jobSpec(job);
      if (
        referenced.has(job.name) &&
        JSON.stringify(referenced.get(job.name)) !== JSON.stringify(spec)
      )
        throw new Error(messages[currentLanguage()].conflicting(job.name));
      referenced.set(job.name, spec);
      Object.defineProperty(jobs, job.name, {
        value: spec,
        enumerable: true,
        configurable: true,
        writable: true,
      });
    }
  }
  return jobs;
}

// Preserve local command IDs when reading an edited definition.
export function fromJob(
  spec: JobSpec,
  previous?: JobDraft,
  name = previous?.name ?? "",
): JobDraft {
  const commands = spec.commands ?? [];
  const previousCommands = previous?.sequence ?? [];
  const sequence: JobInstruction[] = commands.map((command, at) => {
    const kinds = commandKinds.filter(
      (kind) =>
        command[kind] !== undefined &&
        !(kind === "input" && command.agent !== undefined),
    );
    if (kinds.length !== 1)
      throw new Error(messages[currentLanguage()].commandKind);
    const kind = kinds[0];
    const before = previousCommands[at];
    return {
      id: before?.id ?? crypto.randomUUID(),
      type: kind === "run" ? "cmd" : kind,
      command: command[kind] ?? "",
      ...(command.prompt !== undefined || command.agent !== undefined
        ? {
            prompt:
              command.prompt === undefined
                ? [{ text: "" }]
                : piecesOf(command.prompt),
          }
        : {}),
      ...(kind === "agent" && command.input !== undefined
        ? { input: command.input as JobInstruction["input"] }
        : {}),
      ...(command.tokens ? { tokens: true } : {}),
    };
  });
  return {
    ...emptyJob(name),
    description: spec.description ?? "",
    sequence,
    image: spec.image ?? "",
    workdir: spec.workdir ?? "",
    runnerTags: spec.runnerTags?.slice(),
    compute: declaredCompute(spec.compute),
    timeout: spec.timeout ?? "",
    access: structuredClone(spec.access ?? {}),
    roles: spec.roles?.length ? structuredClone(spec.roles) : undefined,
    env: Object.entries(spec.env ?? {}).map(([key, value]) => ({
      key,
      value,
    })),
    files: Object.entries(spec.files ?? {}).map(([key, value]) => ({
      key,
      value,
    })),
    context: spec.context !== undefined ? piecesOf(spec.context) : undefined,
    inheritContext: spec.inheritContext,
  };
}
export function fromStep(
  spec: StepSpec,
  at: number,
  previous?: WorkflowDraft,
  jobs = previous ? workflowJobs(previous) : {},
): StepDraft {
  const old = previous?.steps[at];
  const resolve = (name: string): JobDraft => {
    if (!Object.hasOwn(jobs, name))
      return { ...emptyJob(name), missing: true };
    const before =
      old && orderedJobs(old).find(({ job }) => job.name === name)?.job;
    return fromJob(jobs[name], before, name);
  };
  return {
    defaults: fromDefaults(spec),
    name: spec.name ?? "",
    description: spec.description ?? "",
    timeout: spec.timeout ?? "",
    ...(spec.before !== undefined ? { before: resolve(spec.before) } : {}),
    jobs: (spec.jobs ?? []).map(resolve),
    ...(spec.after !== undefined ? { after: resolve(spec.after) } : {}),
  };
}
export function fromTransitions(spec: StepSpec): TransitionDraft[] {
  return (spec.transitions ?? []).map((t) => ({
    from: spec.name,
    on: t.on,
    to: t.end
      ? { type: "end", value: "" }
      : t.workflow
        ? { type: "workflow", value: t.workflow }
        : { type: "step", value: t.step ?? "" },
    destinationStep: t.workflow ? t.step : undefined,
    continue: t.continue,
    emits: t.emits ?? "",
    loopLimit: t.loopLimit === undefined ? "" : String(t.loopLimit),
  }));
}
export function fromWorkflow(
  spec: WorkflowSpec,
  previous = blank(),
): WorkflowDraft {
  return {
    ...previous,
    name: spec.name ?? "",
    description: spec.description ?? "",
    defaults: fromDefaults(spec),
    roles: spec.roles?.length ? structuredClone(spec.roles) : undefined,
    prompts: spec.prompts ? structuredClone(spec.prompts) : undefined,
    jobDefinitions: Object.fromEntries(
      Object.entries(spec.jobs ?? {}).map(([name, job]) => [
        name,
        fromJob(job, previous.jobDefinitions?.[name], name),
      ]),
    ),
    maxConcurrentRuns:
      spec.maxConcurrentRuns === undefined
        ? ""
        : String(spec.maxConcurrentRuns),
    maxConcurrentGroupRuns:
      spec.maxConcurrentGroupRuns === undefined
        ? ""
        : String(spec.maxConcurrentGroupRuns),
    concurrencyGroup: spec.concurrencyGroup ?? "",
    aggregate: spec.aggregate ?? false,
    reopens: spec.reopens,
    priority: spec.priority === undefined ? "" : String(spec.priority),
    timeout: spec.timeout ?? "",
    steps: spec.steps.map((step, at) => {
      const named = previous.steps.findIndex(
        (old) => old.name === step.name,
      );
      return fromStep(
        step,
        named >= 0 ? named : at,
        previous,
        spec.jobs ?? {},
      );
    }),
    transitions: spec.steps.flatMap(fromTransitions),
    triggers: spec.triggers ? structuredClone(spec.triggers) : [],
  };
}

// Check transport shape without rejecting incomplete drafts. Unknown keys must never disappear.
type Shape = string | { [key: string]: Shape } | [Shape];
const commandKinds = ["run", "agent", ...ordoswCommands] as const;
const sharedGrants = {
  cache: "boolean",
  entries: "boolean",
  files: "boolean",
  scratch: "boolean",
  memory: "boolean",
  knowledge: ["string"],
} satisfies Shape;
const accessShape: Shape = {
  read: {
    ...sharedGrants,
    input: "boolean",
    secrets: ["string"],
    variables: ["string"],
    parameters: ["string"],
  },
  write: { ...sharedGrants, output: "boolean", element: "boolean" },
};
const rolesShape: Shape = [
  {
    role: "string",
    condition: { prefix: "string", elementType: "string" },
  },
];
const amountsShape: Shape = {
  cpu: "string",
  memory: "string",
  disk: "string",
};
const computeShape: Shape = {
  requests: amountsShape,
  limits: amountsShape,
};
const defaultsShape: Shape = {
  image: "string",
  workdir: "string",
  runnerTags: ["string"],
  compute: computeShape,
  access: accessShape,
  env: { "*": "value" },
  files: { "*": "file" },
  context: "prompt",
  inheritContext: "boolean",
};
const commandShape: Shape = {
  ...Object.fromEntries(commandKinds.map((kind) => [kind, "string"])),
  prompt: "prompt",
  tokens: "boolean",
};
const jobShape: Shape = {
  ...defaultsShape,
  description: "string",
  image: "string",
  runnerTags: ["string"],
  commands: [commandShape],
  timeout: "string",
  access: accessShape,
  roles: rolesShape,
  env: { "*": "value" },
  files: { "*": "file" },
};
const transitionShape: Shape = {
  end: "boolean",
  continue: "boolean",
  on: "string",
  workflow: "string",
  step: "string",
  emits: "string",
  loopLimit: "number",
};
const stepShape: Shape = {
  ...defaultsShape,
  name: "string",
  description: "string",
  timeout: "string",
  jobs: ["string"],
  after: "string",
  before: "string",
  transitions: [transitionShape],
};
const triggerShape: Shape = {
  endpoint: "string",
  trigger: "string",
  step: "string",
};
const workflowShape: Shape = {
  name: "string",
  description: "string",
  ...defaultsShape,
  roles: rolesShape,
  triggers: [triggerShape],
  prompts: "map",
  maxConcurrentRuns: "number",
  maxConcurrentGroupRuns: "number",
  concurrencyGroup: "string",
  aggregate: "boolean",
  reopens: "boolean",
  priority: "number",
  timeout: "string",
  steps: [stepShape],
  jobs: { "*": jobShape },
};
// Whether the value is a reference by one of the keys, such as {secret: name}.
function named(value: unknown, keys: string[]): boolean {
  if (!value || typeof value !== "object" || Array.isArray(value))
    return false;
  const entries = Object.entries(value);
  return (
    entries.length === 1 &&
    keys.includes(entries[0][0]) &&
    typeof entries[0][1] === "string"
  );
}
// A prompt piece is text, {prompt: name} or {prompt: {variable: name}}.
export function promptPiece(value: unknown): value is string | NamedPrompt {
  return (
    typeof value === "string" ||
    named(value, ["prompt"]) ||
    (typeof value === "object" &&
      value !== null &&
      "prompt" in value &&
      Object.keys(value).length === 1 &&
      named(value.prompt, ["variable"]))
  );
}
function shape(value: unknown, schema: Shape, path: string): void {
  if (schema === "prompt" || (schema === "file" && Array.isArray(value))) {
    if (
      Array.isArray(value) ? value.every(promptPiece) : promptPiece(value)
    )
      return;
    throw new Error(messages[currentLanguage()].prompt(path));
  }
  if (schema === "file") {
    if (
      promptPiece(value) ||
      named(value, ["secret", "variable", "parameter", "resource"])
    )
      return;
    throw new Error(messages[currentLanguage()].file(path));
  }
  if (schema === "value") {
    if (
      typeof value === "string" ||
      named(value, ["secret", "variable", "parameter"])
    )
      return;
    throw new Error(messages[currentLanguage()].value(path));
  }
  if (Array.isArray(schema)) {
    if (!Array.isArray(value))
      throw new Error(messages[currentLanguage()].list(path));
    value.forEach((v, at) => shape(v, schema[0], `${path}[${at}]`));
    return;
  }
  if (typeof schema === "string" && schema !== "map") {
    if (typeof value !== schema)
      throw new Error(messages[currentLanguage()].type(path, schema));
    return;
  }
  if (!value || typeof value !== "object" || Array.isArray(value))
    throw new Error(messages[currentLanguage()].object(path));
  if (schema === transitionShape) {
    const t = value as TransitionSpec;
    if (
      t.end &&
      (t.step || t.workflow || t.continue || t.emits || t.loopLimit)
    )
      throw new Error(messages[currentLanguage()].end(path));
    if (!t.workflow && (t.continue || t.emits))
      throw new Error(messages[currentLanguage()].handover(path));
  }
  if (schema === commandShape) {
    const command = value as NonNullable<WorkflowJob["commands"]>[number];
    if (command.tokens && (command.agent === undefined || command.input !== "acp"))
      throw new Error(messages[currentLanguage()].tokens);
  }
  for (const [key, v] of Object.entries(value)) {
    if (schema === "map") shape(v, "string", `${path}.${key}`);
    else {
      if (Object.hasOwn(schema, "*")) {
        shape(v, (schema as Record<string, Shape>)["*"], `${path}.${key}`);
        continue;
      }
      if (!Object.hasOwn(schema, key))
        throw new Error(
          messages[currentLanguage()].unknownField(`${path}.${key}`),
        );
      shape(v, (schema as Record<string, Shape>)[key], `${path}.${key}`);
    }
  }
}
export function checkShape(
  value: unknown,
  kind: "workflow" | "step" | "job",
): void {
  shape(
    value,
    kind === "workflow"
      ? workflowShape
      : kind === "step"
        ? stepShape
        : jobShape,
    kind,
  );
  if (kind === "workflow" && !Array.isArray((value as WorkflowSpec).steps))
    throw new Error(messages[currentLanguage()].list("workflow.steps"));
}

export function defaultsSpec(value?: JobDefaultsDraft): JobDefaults {
  return value
    ? declaredDefaults(jobSpec({ ...emptyJob(""), ...value }))
    : {};
}

export function fromDefaults(spec: JobDefaults): JobDefaultsDraft {
  const {
    image,
    workdir,
    runnerTags,
    compute,
    env,
    files,
    access,
    context,
    inheritContext,
  } = fromJob(declaredDefaults(spec));
  return {
    image,
    workdir,
    runnerTags,
    compute,
    env,
    files,
    access,
    ...(context !== undefined ? { context } : {}),
    ...(inheritContext !== undefined ? { inheritContext } : {}),
  };
}

const messages = defineMessages({
  en: {
    wholeNumber: (value: string) =>
      `Expected a whole number, received ${value}.`,
    duplicate: (key: string) => `Duplicate destination ${key}.`,
    namedAction: "Transitions require a named action.",
    conflicting: (job: string) => `Job ${job} has conflicting definitions.`,
    tokens: "Token reporting requires an agent with ACP input.",
    handover: (path: string) => `${path}: continue and emits require a destination workflow.`,
    commandKind: "Each command requires exactly one command kind.",
    value: (path: string) =>
      `${path} must be a string, {secret: name}, {variable: name} or {parameter: name}.`,
    file: (path: string) =>
      `${path} must be text, {secret: name}, {variable: name}, {parameter: name}, {resource: path}, {prompt: name} or {prompt: {variable: name}}.`,
    prompt: (path: string) =>
      `${path} must be text, {prompt: name}, {prompt: {variable: name}} or a list of these.`,
    list: (path: string) => `${path} must be a list.`,
    type: (path: string, type: string) => `${path} must be ${type}.`,
    object: (path: string) => `${path} must be an object.`,
    end: (path: string) =>
      `${path}: end cannot be combined with step, workflow, continue, emits or a loop limit.`,
    unknownField: (field: string) => `Unknown field ${field}.`,
  },
  fr: {
    wholeNumber: (value) => `Nombre entier attendu, reçu : ${value}.`,
    duplicate: (key) => `Destination ${key} en double.`,
    namedAction: "Les transitions nécessitent une action nommée.",
    conflicting: (job) =>
      `Le job ${job} a des définitions contradictoires.`,
    tokens: "Le suivi des tokens nécessite un agent avec une entrée ACP.",
    handover: (path) => `${path} : continue et emits nécessitent un workflow de destination.`,
    commandKind:
      "Chaque commande nécessite exactement un type de commande.",
    value: (path) =>
      `${path} doit être une chaîne, {secret: name}, {variable: name} ou {parameter: name}.`,
    file: (path) =>
      `${path} doit être un texte, {secret: name}, {variable: name}, {parameter: name}, {resource: path}, {prompt: name} ou {prompt: {variable: name}}.`,
    prompt: (path) =>
      `${path} doit être un texte, {prompt: name}, {prompt: {variable: name}} ou une liste de ces éléments.`,
    list: (path) => `${path} doit être une liste.`,
    type: (path, type) => `${path} doit être de type ${type}.`,
    object: (path) => `${path} doit être un objet.`,
    end: (path) =>
      `${path} : end ne peut pas être combiné avec step, workflow, continue, emits ou une limite de boucle.`,
    unknownField: (field) => `Champ inconnu ${field}.`,
  },
});

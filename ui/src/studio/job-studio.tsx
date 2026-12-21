// One job in the studio: what it does as blocks, the access those blocks
// need, and the container settings it receives with where each comes from.
import { useContext } from "react";
import type { ReactElement } from "react";
import { Button } from "../../../design-system/src/components/Button";
import { Disclosure } from "../../../design-system/src/components/Disclosure";
import {
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";
import { inheritDefaults } from "../api/workflow-defaults";
import type { FileValue, WorkflowValue } from "../api/workflow-defaults";
import { ComputeEditor } from "../pages/compute";
import { JobAccessEditor } from "../pages/job-access";
import { RunnerTags } from "../pages/runner-tags";
import { defaultsSpec } from "../pages/workflow-contract";
import { Pairs } from "../pages/workflow-pairs";
import { orderedJobs, updateJob } from "../pages/workflow-draft";
import type { JobDraft, Part, WorkflowDraft } from "../pages/workflow-draft";
import { Text } from "../parts/field";
import { ReadOnlyContext } from "../parts/read-only";
import { OriginTag } from "../prompts/origin";
import {
  usePromptOrigins,
  useProjectContext,
  useWorkflowPrompts,
} from "../prompts/project";
import { BlockList } from "./block-list";
import type { ResultSetting } from "./block-forms";
import { grantNeed, missingAccess } from "./model/access-hints";
import type { Need } from "./model/access-hints";
import { blocksOf, sequenceOf } from "./model/blocks";
import { effectiveJob, listResources } from "./model/effective";
import type { Layer, ListResource, Sourced } from "./model/effective";
import { isProducer, producerOf } from "./model/outcomes";

export function JobStudio({
  draft,
  at,
  job,
  write,
  notify,
  renamed,
}: {
  draft: WorkflowDraft;
  // The step the job was opened from, if any.
  at?: number;
  job: JobDraft;
  write: (next: WorkflowDraft) => void;
  notify: (message: string) => void;
  renamed: (name: string) => void;
}): ReactElement {
  const text = useMessages(messages);
  const readOnly = useContext(ReadOnlyContext);
  const prompts = useWorkflowPrompts(draft.prompts);
  const origins = usePromptOrigins(draft.prompts);
  const projectContext = useProjectContext();
  const step = at === undefined ? undefined : draft.steps[at];
  const producer = !!step && isProducer(step, job.name);
  const effective = effectiveJob(draft, at, job);
  const missing = missingAccess(draft, at, job, producer);

  function change(patch: Partial<JobDraft>): void {
    try {
      write(updateJob(draft, job, patch));
      if (patch.name !== undefined && patch.name !== job.name)
        renamed(patch.name);
    } catch (error) {
      notify(error instanceof Error ? error.message : text.failed);
    }
  }
  function fix(need: Need): void {
    change({ access: grantNeed(draft, at, job, need).access });
  }

  const leads = (transition: WorkflowDraft["transitions"][number]): string =>
    transition.to.type === "end"
      ? text.endOfRun
      : transition.to.type === "workflow"
        ? text.workflow(transition.to.value)
        : transition.to.value === step?.name
          ? text.sameStep(transition.to.value)
          : text.step(transition.to.value);
  const next = at === undefined ? undefined : draft.steps[at + 1]?.name;
  const result: ResultSetting = {
    known: draft.transitions
      .filter((transition) => step && transition.from === step.name && transition.on)
      .map((transition) => ({ action: transition.on, leads: leads(transition) })),
    otherwise: next ? text.goesOn(next) : text.runEnds,
  };

  const warnings: Record<string, string[]> = {};
  for (const need of missing) {
    const line =
      need.kind === "producer"
        ? text.notProducer(step ? producerOf(step)?.name : undefined)
        : text.missing(resourceText(text, need.resource), scopeText(text, need.scope));
    (warnings[need.command] ??= []).push(line);
  }

  const inherited = inheritDefaults(
    defaultsSpec(draft.defaults),
    defaultsSpec(step?.defaults),
  );
  const uses = draft.steps.flatMap((one) =>
    orderedJobs(one)
      .filter(({ job: used }) => used.name === job.name)
      .map(({ part }) => ({
        step: one.name,
        part,
        // The only job of its step, which needs no place.
        alone: orderedJobs(one).length === 1,
      })),
  );

  return (
    <div className="studio-job">
      <section className="studio-section" aria-label={text.identity}>
        <fieldset className="studio-fields" disabled={readOnly}>
          <Text
            label={text.name}
            hint={text.nameHint}
            width="medium"
            value={job.name}
            set={(name) => change({ name })}
          />
        </fieldset>
        <p className="studio-meta">
          {uses.length === 0
            ? text.unused
            : text.usedIn(
                uses
                  .map((use) =>
                    use.alone ? use.step : `${use.step} · ${partText(text, use.part)}`,
                  )
                  .join(", "),
              )}
        </p>
        {step && (
          <p className={producer ? "studio-callout studio-callout--result" : "studio-meta"}>
            {producer
              ? text.givesResult(step.name)
              : producerOf(step)
                ? text.resultBy(step.name, producerOf(step)!.name)
                : text.noResultJob(step.name)}
          </p>
        )}
      </section>

      <section className="studio-section" aria-labelledby="studio-does">
        <h3 id="studio-does">{text.does}</h3>
        <BlockList
          blocks={blocksOf(job.sequence)}
          set={(blocks) => change({ sequence: sequenceOf(blocks) })}
          result={result}
          warnings={warnings}
          agent={{
            job,
            prompts,
            origins,
            setContext: (patch) => change(patch),
            layers: {
              project: projectContext,
              workflow: {
                pieces: draft.defaults?.context ?? [],
                keep: draft.defaults?.inheritContext !== false,
              },
              ...(step
                ? {
                    step: {
                      name: step.name,
                      pieces: step.defaults?.context ?? [],
                      keep: step.defaults?.inheritContext !== false,
                    },
                  }
                : {}),
            },
          }}
        />
      </section>

      <section className="studio-section" aria-labelledby="studio-access">
        <h3 id="studio-access">{text.access}</h3>
        {missing.some((need) => need.kind === "scope") && (
          <div className="studio-alert" role="alert">
            <p>{text.missingTitle}</p>
            <ul>
              {missing.map((need, index) =>
                need.kind === "scope" ? (
                  <li key={index}>
                    <span>
                      {text.missing(
                        resourceText(text, need.resource),
                        scopeText(text, need.scope),
                      )}
                    </span>
                    {!readOnly && (
                      <Button variant="outline" onClick={() => fix(need)}>
                        {text.grant}
                      </Button>
                    )}
                  </li>
                ) : null,
              )}
            </ul>
          </div>
        )}
        <dl className="studio-effective">
          {listResources
            .filter(
              (resource) =>
                effective.lists[resource].value.length > 0 ||
                effective.lists[resource].from !== "default",
            )
            .map((resource) => (
              <Row
                key={resource}
                label={resourceText(text, resource)}
                value={effective.lists[resource].value.map((scope) => scopeText(text, scope)).join(", ") || text.none}
                from={effective.lists[resource].from}
                step={step?.name}
              />
            ))}
          {(Object.entries(effective.flags) as [string, Sourced<boolean>][])
            .filter(([, flag]) => flag.value)
            .map(([flag, value]) => (
              <Row
                key={flag}
                label={text.flag(flag)}
                value={text.yes}
                from={value.from}
                step={step?.name}
              />
            ))}
        </dl>
        <Disclosure title={text.editAccess}>
          <fieldset className="studio-fields" disabled={readOnly}>
            <JobAccessEditor
              access={job.access}
              inherited={inherited.access}
              canOutput={producer}
              change={(access) => change({ access })}
            />
          </fieldset>
        </Disclosure>
      </section>

      <section className="studio-section" aria-labelledby="studio-container">
        <h3 id="studio-container">{text.container}</h3>
        <dl className="studio-effective">
          <Row
            label={text.image}
            value={effective.image?.value ?? text.noImage}
            from={effective.image?.from}
            step={step?.name}
            problem={!effective.image}
          />
          {effective.workdir && (
            <Row
              label={text.workdir}
              value={effective.workdir.value}
              from={effective.workdir.from}
              step={step?.name}
            />
          )}
          {Object.entries(effective.env).map(([name, entry]) => (
            <Row
              key={`env:${name}`}
              label={name}
              value={valueText(text, entry.value)}
              from={entry.from}
              step={step?.name}
            />
          ))}
          {Object.entries(effective.files).map(([path, entry]) => (
            <Row
              key={`file:${path}`}
              label={path}
              value={valueText(text, entry.value)}
              from={entry.from}
              step={step?.name}
            />
          ))}
        </dl>
        <fieldset className="studio-fields" disabled={readOnly}>
          <Text
            label={text.ownImage}
            width="long"
            value={job.image}
            placeholder={inherited.image ?? text.imageRequired}
            hint={text.ownImageHint}
            set={(image) => change({ image })}
          />
        </fieldset>
        <Disclosure title={text.ownEnvironment}>
          <fieldset className="studio-fields" disabled={readOnly}>
            <div className="wl-transfer-columns">
              <Pairs
                label={text.environment}
                value={job.env}
                set={(env) => change({ env })}
                keyed={text.environmentName}
              />
              <Pairs
                label={text.files}
                value={job.files}
                set={(files) => change({ files })}
                keyed={text.filePath}
                prompts={prompts}
                origins={origins}
                multiline
              />
            </div>
          </fieldset>
        </Disclosure>
        <Disclosure title={text.execution}>
          <fieldset className="studio-fields" disabled={readOnly}>
            <Text
              label={text.workdir}
              width="long"
              value={job.workdir}
              placeholder={inherited.workdir ?? text.imageWorkdir}
              set={(workdir) => change({ workdir })}
            />
            <Text
              label={text.timeout}
              hint={text.timeoutHint}
              width="short"
              value={job.timeout}
              set={(timeout) => change({ timeout })}
            />
            <RunnerTags
              value={job.runnerTags}
              inherited={inherited.runnerTags}
              change={(runnerTags) => change({ runnerTags })}
            />
            <ComputeEditor
              value={job.compute}
              inherited={inherited.compute}
              change={(compute) => change({ compute })}
            />
          </fieldset>
        </Disclosure>
      </section>
    </div>
  );
}

function Row({
  label,
  value,
  from,
  step,
  problem = false,
}: {
  label: string;
  value: string;
  from?: Layer;
  step?: string;
  problem?: boolean;
}): ReactElement {
  const text = useMessages(messages);
  return (
    <div className="studio-effective__row" data-problem={problem || undefined}>
      <dt>{label}</dt>
      <dd>
        <span>{value}</span>
        {from === undefined ? null : from === "default" ? (
          <span className="studio-default">{text.byDefault}</span>
        ) : (
          <OriginTag origin={from} name={from === "step" ? step : undefined} />
        )}
      </dd>
    </div>
  );
}

type Texts = (typeof messages)["en"];

function partText(text: Texts, part: Part): string {
  return part === "before" ? text.before : part === "after" ? text.after : text.parallel;
}

function resourceText(text: Texts, resource: ListResource): string {
  return text.resource(resource);
}

function scopeText(text: Texts, scope: string): string {
  return text.scope(scope);
}

function valueText(text: Texts, value: WorkflowValue | FileValue): string {
  if (typeof value === "string")
    return value.length > 60 ? `${value.slice(0, 57)}…` : value;
  if (Array.isArray(value)) return text.prompts(value.length);
  if ("secret" in value) return text.secret(value.secret);
  if ("variable" in value) return text.variable(value.variable);
  return text.prompt(value.prompt);
}

const messages = defineMessages({
  en: {
    identity: "Job",
    name: "Name",
    nameHint: "Letters, digits and hyphens, beginning with a letter.",
    unused: "No step uses this job.",
    usedIn: (uses: string) => `Used in ${uses}.`,
    before: "before",
    parallel: "in parallel",
    after: "after",
    givesResult: (step: string) =>
      `This job gives the result of step ${step}: it may finish with a result, which chooses what follows, and publish output.`,
    resultBy: (step: string, job: string) =>
      `Job ${job} gives the result of step ${step}.`,
    noResultJob: (step: string) =>
      `Step ${step} runs several jobs in parallel without an after job: no job can give its result.`,
    does: "What the job does",
    access: "What the job may read and write",
    missingTitle: "The blocks of this job need access it does not have:",
    missing: (resource: string, scope: string) => `${resource}: ${scope}`,
    grant: "Allow",
    notProducer: (job?: string) =>
      job
        ? `Only job ${job}, which gives the step's result, can do this.`
        : "Only the job that gives the step's result can do this; this step has none.",
    editAccess: "Change the access in detail",
    none: "nothing",
    yes: "yes",
    byDefault: "ordos default",
    resource: (resource: ListResource): string =>
      ({
      "read.objects": "Read files",
      "read.memory": "Read memory",
      "read.knowledge": "Read knowledge",
      "read.secrets": "Read secrets",
      "read.variables": "Read variables",
      "write.objects": "Write files",
      "write.memory": "Write memory",
      "write.knowledge": "Write knowledge",
    })[resource],
    flag: (flag: string): string =>
      ({
      "read.cache": "Read the cache",
      "read.entries": "Read the element's entries",
      "write.cache": "Write the cache",
      "write.entries": "Write the element's entries",
      "write.element": "Change the element",
    } as Record<string, string>)[flag] ?? flag,
    scope: (scope: string): string =>
      ({
      project: "project",
      element: "element",
      run: "run",
      input: "input",
      assets: "assets",
      workflow: "workflow",
      output: "output",
    } as Record<string, string>)[scope] ?? scope,
    container: "Container and environment",
    image: "Image",
    noImage: "None: give one here or in the step or workflow settings",
    workdir: "Working directory",
    ownImage: "Image of this job",
    ownImageHint: "Empty uses the image of the step or the workflow.",
    imageRequired: "Required unless inherited",
    ownEnvironment: "Variables and files of this job",
    environment: "Environment",
    environmentName: "Environment name",
    files: "Files",
    filePath: "File path",
    execution: "Execution",
    imageWorkdir: "The image's working directory",
    timeout: "Time limit",
    timeoutHint: "For example 30m; empty uses the project default.",
    prompts: (count: number) => `${count} prompt pieces`,
    secret: (name: string) => `secret ${name}`,
    variable: (name: string) => `variable ${name}`,
    prompt: (name: string) => `prompt ${name}`,
    endOfRun: "the end of the run",
    workflow: (id: string) => `workflow ${id}`,
    step: (name: string) => `step ${name}`,
    sameStep: (name: string) => `step ${name} again`,
    goesOn: (name: string) => `the run goes on to the next step, ${name}`,
    runEnds: "the run ends",
    failed: "Unable to change the job.",
  },
  fr: {
    identity: "Job",
    name: "Nom",
    nameHint: "Lettres, chiffres et tirets, en commençant par une lettre.",
    unused: "Aucune étape n'utilise ce job.",
    usedIn: (uses) => `Utilisé dans ${uses}.`,
    before: "avant",
    parallel: "en parallèle",
    after: "après",
    givesResult: (step) =>
      `Ce job donne le résultat de l'étape ${step} : il peut se terminer avec un résultat, qui choisit la suite, et publier une sortie.`,
    resultBy: (step, job) =>
      `Le job ${job} donne le résultat de l'étape ${step}.`,
    noResultJob: (step) =>
      `L'étape ${step} exécute plusieurs jobs en parallèle sans job après : aucun job ne peut donner son résultat.`,
    does: "Ce que fait le job",
    access: "Ce que le job peut lire et écrire",
    missingTitle:
      "Les blocs de ce job ont besoin d'accès qu'il n'a pas :",
    missing: (resource, scope) => `${resource} : ${scope}`,
    grant: "Autoriser",
    notProducer: (job) =>
      job
        ? `Seul le job ${job}, qui donne le résultat de l'étape, peut faire cela.`
        : "Seul le job qui donne le résultat de l'étape peut faire cela ; cette étape n'en a pas.",
    editAccess: "Modifier les accès en détail",
    none: "rien",
    yes: "oui",
    byDefault: "défaut ordos",
    resource: (resource) =>
      ({
      "read.objects": "Lire des fichiers",
      "read.memory": "Lire la mémoire",
      "read.knowledge": "Lire la connaissance",
      "read.secrets": "Lire des secrets",
      "read.variables": "Lire des variables",
      "write.objects": "Écrire des fichiers",
      "write.memory": "Écrire la mémoire",
      "write.knowledge": "Écrire la connaissance",
    })[resource],
    flag: (flag) =>
      ({
      "read.cache": "Lire le cache",
      "read.entries": "Lire les entrées de l'élément",
      "write.cache": "Écrire le cache",
      "write.entries": "Écrire les entrées de l'élément",
      "write.element": "Modifier l'élément",
    } as Record<string, string>)[flag] ?? flag,
    scope: (scope) =>
      ({
      project: "projet",
      element: "élément",
      run: "run",
      input: "entrée",
      assets: "assets",
      workflow: "workflow",
      output: "sortie",
    } as Record<string, string>)[scope] ?? scope,
    container: "Conteneur et environnement",
    image: "Image",
    noImage:
      "Aucune : indiquez-en une ici ou dans les réglages de l'étape ou du workflow",
    workdir: "Répertoire de travail",
    ownImage: "Image de ce job",
    ownImageHint: "Vide : l'image de l'étape ou du workflow.",
    imageRequired: "Obligatoire sauf si héritée",
    ownEnvironment: "Variables et fichiers de ce job",
    environment: "Environnement",
    environmentName: "Nom de variable d'environnement",
    files: "Fichiers",
    filePath: "Chemin du fichier",
    execution: "Exécution",
    imageWorkdir: "Le répertoire de travail de l'image",
    timeout: "Durée maximale",
    timeoutHint: "Par exemple 30m ; vide : la valeur par défaut du projet.",
    prompts: (count) => `${count} morceaux de prompt`,
    secret: (name) => `secret ${name}`,
    variable: (name) => `variable ${name}`,
    prompt: (name) => `prompt ${name}`,
    endOfRun: "la fin du run",
    workflow: (id) => `le workflow ${id}`,
    step: (name) => `l'étape ${name}`,
    sameStep: (name) => `l'étape ${name} à nouveau`,
    goesOn: (name) => `le run passe à l'étape suivante, ${name}`,
    runEnds: "le run se termine",
    failed: "Impossible de modifier le job.",
  },
});

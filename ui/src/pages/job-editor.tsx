import { WorkflowSection } from "./workflow-section";
import { useContext, useState } from "react";
import { Text } from "../parts/field";
import { DescriptionField } from "./description-field";
import { ReadOnlyContext } from "../parts/read-only";
import { RunnerTags } from "./runner-tags";
import { ComputeEditor } from "./compute";
import { JobPrompt } from "../prompts/job-prompt";
import { Pairs } from "./workflow-pairs";
import { JobAccessEditor } from "./job-access";
import { JobRoles } from "./job-roles";
import type { Assignment } from "../api/api";
import type { JobDefaults } from "../api/workflow-defaults";
import type { JobDraft } from "./workflow-draft";
import type { ContextLayers } from "../prompts/agent-context";
import type { Origin } from "../prompts/origin";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";

export function JobEditor({
  job,
  write,
  inherited = {},
  workflowRoles,
  layers,
  prompts = {},
  origins = {},
}: {
  inherited?: JobDefaults;
  // The roles every job of the workflow has.
  workflowRoles?: Assignment[];
  // The context the job inherits, layer by layer.
  layers?: ContextLayers;
  // The prompts the workflow reads, by name, and where each comes from.
  prompts?: Record<string, string>;
  origins?: Record<string, Origin>;
  job: JobDraft;
  write: (what: Partial<JobDraft>) => void;
}) {
  const text = useMessages(messages);
  const readOnly = useContext(ReadOnlyContext);
  const [section, setSection] = useState("instructions");
  return (
    <>
      <div className="wl-editor-tabs" role="group" aria-label={text.settings}>
        {[
          ["instructions", text.instructions],
          ["access", text.access],
          ["roles", text.roles],
          ["runtime", text.runtime],
          ["environment", text.environment],
        ].map(([id, label]) => (
          <button
            key={id}
            aria-pressed={section === id}
            onClick={() => setSection(id)}
          >
            {label}
          </button>
        ))}
      </div>
      <WorkflowSection
        key={section}
        title={
          {
            instructions: text.instructions,
            access: text.access,
            roles: text.roles,
            runtime: text.runtime,
            environment: text.environment,
          }[section]!
        }
      >
        {section === "instructions" && (
          <div className="wl-fields">
            <Text
              label={text.jobName}
              width="medium"
              value={job.name}
              set={(name) => write({ name })}
            />
            <DescriptionField
              value={job.description}
              set={
                readOnly ? undefined : (description) => write({ description })
              }
            />
            <Text
              label={text.image}
              width="long"
              placeholder={inherited.image ?? text.imageRequired}
              hint={text.imageHint}
              value={job.image}
              set={(image) => write({ image })}
            />
          </div>
        )}
        {section === "access" && (
          <JobAccessEditor
            access={job.access}
            inherited={inherited.access}
            change={(access) => write({ access })}
          />
        )}
        {section === "roles" && (
          <JobRoles
            job={job.name}
            roles={job.roles}
            inherited={workflowRoles}
            change={(roles) => write({ roles })}
          />
        )}
        {section === "runtime" && (
          <>
            <RunnerTags
              value={job.runnerTags}
              inherited={inherited.runnerTags}
              change={(runnerTags) => write({ runnerTags })}
            />
            <ComputeEditor
              value={job.compute}
              inherited={inherited.compute}
              change={(compute) => write({ compute })}
            />
            <div className="wl-fields">
              <Text
                label={text.workdir}
                width="long"
                placeholder={inherited.workdir ?? text.imageWorkdir}
                value={job.workdir}
                set={(workdir) => write({ workdir })}
                hint={text.workdirHint}
              />
              <Text
                label={text.timeout}
                width="short"
                value={job.timeout}
                set={(limit) => write({ timeout: limit })}
                hint={text.timeoutHint}
              />
            </div>
          </>
        )}
        {section === "environment" && (
          <div className="wl-transfer-columns">
            <Pairs
              label={text.environmentLabel}
              value={job.env}
              set={(env) => write({ env })}
              keyed={text.environmentName}
            />
            <Pairs
              label={text.files}
              value={job.files}
              set={(files) => write({ files })}
              keyed={text.filePath}
              prompts={prompts}
              origins={origins}
              fileDestinations
            />
          </div>
        )}
      </WorkflowSection>
      {section === "instructions" && (
        // Outside the section's fields, so that a read-only job's commands
        // can still be chosen and read.
        <JobPrompt
          job={job}
          write={write}
          prompts={prompts}
          origins={origins}
          layers={layers}
        />
      )}
    </>
  );
}

const messages = defineMessages({
  en: {
    settings: "Job settings",
    instructions: "Commands & instructions",
    access: "Resource access",
    roles: "Roles",
    runtime: "Execution",
    environment: "Environment & files",
    jobName: "Job name",
    image: "Container image",
    imageRequired: "Required unless inherited",
    imageHint: "Empty uses the step or workflow image.",
    workdir: "Working directory",
    imageWorkdir: "The image's working directory",
    workdirHint:
      "Absolute path, also used as HOME; it must be writable by the job's user. Empty uses the step or workflow directory, else the image's.",
    timeout: "Job timeout",
    timeoutHint: "For example 30m; empty uses the project default.",
    environmentLabel: "Environment",
    environmentName: "Environment name",
    files: "Files",
    filePath: "File path",
  },
  fr: {
    settings: "Paramètres du job",
    instructions: "Commandes et instructions",
    access: "Accès aux ressources",
    roles: "Rôles",
    runtime: "Exécution",
    environment: "Environnement et fichiers",
    jobName: "Nom du job",
    image: "Image de conteneur",
    imageRequired: "Obligatoire sauf si héritée",
    imageHint:
      "Si ce champ est vide, l'image de l'étape ou du workflow est utilisée.",
    workdir: "Répertoire de travail",
    imageWorkdir: "Le répertoire de travail de l'image",
    workdirHint:
      "Chemin absolu, aussi utilisé comme HOME ; l'utilisateur du job doit pouvoir y écrire. Si ce champ est vide, le répertoire de l'étape ou du workflow est utilisé, sinon celui de l'image.",
    timeout: "Délai d'expiration du job",
    timeoutHint:
      "Par exemple 30m. Laissez vide pour utiliser la valeur par défaut d'ordos.",
    environmentLabel: "Environnement",
    environmentName: "Nom de variable d'environnement",
    files: "Fichiers",
    filePath: "Chemin du fichier",
  },
});

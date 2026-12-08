import { RunnerTags } from "./runner-tags";
import { ComputeEditor } from "./compute";
import type { ComputeResources } from "../api/compute";
import { Text } from "../parts/field";
import { Pairs } from "./workflow-pairs";
import { JobAccessEditor } from "./job-access";
import {
  emptyJob,
  type JobDefaultsDraft,
  type JobAccess,
} from "./workflow-draft";
import { ContextField } from "../prompts/prompt-pieces";
import type { PromptPiece } from "../prompts/pieces";
import type { Origin } from "../prompts/origin";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";

export function DefaultsEditor({
  value,
  inherited,
  inheritedTags,
  inheritedCompute,
  inheritedContext,
  prompts = {},
  origins,
  canOutput,
  change,
  expanded = false,
}: {
  expanded?: boolean;
  value?: JobDefaultsDraft;
  canOutput: boolean;
  inherited?: JobAccess;
  inheritedTags?: string[];
  inheritedCompute?: ComputeResources;
  // The context received before, for a step; the workflow's own is edited
  // with its prompts.
  inheritedContext?: PromptPiece[];
  // The prompts the workflow reads, by name, and where each comes from.
  prompts?: Record<string, string>;
  origins?: Record<string, Origin>;
  change: (value: JobDefaultsDraft) => void;
}) {
  const text = useMessages(messages);
  const Container = expanded ? "section" : "details";
  const defaults = value ?? emptyJob("");
  const write = (patch: Partial<JobDefaultsDraft>) =>
    change({ ...defaults, ...patch });
  return (
    <Container className="wl-settings">
      {!expanded && <summary>{text.sharedSettings}</summary>}
      <p>{text.intro}</p>
      <Text
        label={text.image}
        width="long"
        value={defaults.image}
        set={(image) => write({ image })}
        hint={text.imageHint}
      />
      <Text
        label={text.workdir}
        width="long"
        value={defaults.workdir}
        set={(workdir) => write({ workdir })}
        hint={text.workdirHint}
      />
      <RunnerTags
        inherited={inheritedTags}
        value={defaults.runnerTags}
        change={(runnerTags) => write({ runnerTags })}
      />
      <ComputeEditor
        value={defaults.compute}
        inherited={inheritedCompute}
        change={(compute) => write({ compute })}
      />
      {inheritedContext && (
        <ContextField
          inherited={inheritedContext}
          value={defaults.context}
          inheritContext={defaults.inheritContext}
          prompts={prompts}
          origins={origins}
          change={write}
        />
      )}
      <Pairs
        label={text.environment}
        value={defaults.env}
        set={(env) => write({ env })}
        keyed={text.environmentName}
      />
      <Pairs
        label={text.files}
        value={defaults.files}
        set={(files) => write({ files })}
        keyed={text.filePath}
        prompts={prompts}
        origins={origins}
        multiline
      />
      <JobAccessEditor
        access={defaults.access}
        inherited={inherited}
        canOutput={canOutput}
        change={(access) => write({ access })}
      />
    </Container>
  );
}

const messages = defineMessages({
  en: {
    sharedSettings: "Shared job settings",
    intro:
      "Jobs inherit these values. A more specific image or destination replaces the inherited value; each permission list replaces the inherited list.",
    image: "Default container image",
    imageHint: "Empty keeps any inherited image.",
    workdir: "Default working directory",
    workdirHint:
      "Absolute path, also used as HOME; it must be writable by the job's user. Empty keeps any inherited directory, else the image's.",
    environment: "Environment",
    environmentName: "Environment name",
    files: "Files",
    filePath: "File path",
  },
  fr: {
    sharedSettings: "Paramètres communs des jobs",
    intro:
      "Les jobs héritent de ces valeurs. Une image ou une destination plus spécifique remplace la valeur héritée ; chaque liste de permissions remplace la liste héritée.",
    image: "Image de conteneur par défaut",
    imageHint: "Laissez vide pour conserver l'image héritée, le cas échéant.",
    workdir: "Répertoire de travail par défaut",
    workdirHint:
      "Chemin absolu, aussi utilisé comme HOME ; l'utilisateur du job doit pouvoir y écrire. Si ce champ est vide, le répertoire hérité est conservé, sinon celui de l'image est utilisé.",
    environment: "Environnement",
    environmentName: "Nom de variable d'environnement",
    files: "Fichiers",
    filePath: "Chemin du fichier",
  },
});

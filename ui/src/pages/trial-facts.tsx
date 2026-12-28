import type { ReactElement } from "react";
import { Link } from "@tanstack/react-router";
import { Notice } from "../../../design-system/src/components/states";
import {
  currentLanguage,
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";
import { listDrafts } from "../api/api";
import type { Run, RunTrial } from "../api/api";
import { formatElement } from "../format";
import { useAllowed } from "../shell/permissions";
import { useApiQuery } from "../shell/queries";
import { draftLabel } from "./definitions-drafts";

// What a trial runs of its workflow, empty for all of it.
export function trialPart(trial: RunTrial): string {
  const text = messages[currentLanguage()];
  return [
    trial.step && text.step(trial.step),
    trial.job && text.job(trial.job),
  ]
    .filter(Boolean)
    .join(" · ");
}

// What sets a trial apart from a run: its draft, its inputs, and where its
// jobs keep their memory, files and entries.
export function TrialFacts({
  run,
  trial,
}: {
  run: Run;
  trial: RunTrial;
}): ReactElement {
  const text = useMessages(messages);
  const can = useAllowed();
  const drafts = useApiQuery(
    ["drafts"],
    listDrafts,
    () => false,
    !can("list-definitions-drafts"),
  );
  const draft = drafts?.ok
    ? drafts.value.find((one) => one.id === trial.draft)
    : undefined;
  const own = formatElement(trial.element);
  return (
    <section className="run-trial" aria-label={text.trial}>
      <Notice tone="info">{text.notice}</Notice>
      <dl className="run-facts">
        <div>
          <dt>{text.draft}</dt>
          <dd>
            {draft && can("read-definitions-draft") ? (
              <Link
                to="/workflows"
                search={{ workflow: run.workflow.id, draft: draft.id }}
              >
                {draftLabel(draft)}
              </Link>
            ) : draft || !drafts?.ok ? (
              trial.draft
            ) : (
              text.deleted
            )}
            {" · "}
            {text.revision(trial.draftRevision)}
          </dd>
        </div>
        <div>
          <dt>{text.runs}</dt>
          <dd>{trialPart(trial) || text.whole}</dd>
        </div>
        <div>
          <dt>{text.launchedBy}</dt>
          <dd>{trial.launchedBy}</dd>
        </div>
        {trial.replay && (
          <div>
            <dt>{text.inputs}</dt>
            <dd>
              {can("read-run") ? (
                <Link to="/runs/$run" params={{ run: trial.replay.run }}>
                  {trial.replay.run}
                </Link>
              ) : (
                trial.replay.run
              )}
              {trial.replay.stepEntry
                ? ` · ${text.visit(trial.replay.stepEntry)}`
                : ""}
            </dd>
          </div>
        )}
        <div>
          <dt>{text.context}</dt>
          <dd>
            {can("read-element") ? (
              <Link
                to="/elements/$type/$id"
                params={{ type: trial.element.type, id: trial.element.id }}
              >
                {text.ownContext}
              </Link>
            ) : (
              own
            )}
            {trial.copyContext && ` · ${text.copied(formatElement(run.element))}`}
          </dd>
        </div>
        <div>
          <dt>{text.roles}</dt>
          <dd>{trial.ownRoles ? text.draftRoles : text.publishedRoles}</dd>
        </div>
      </dl>
    </section>
  );
}

const messages = defineMessages({
  en: {
    trial: "Trial",
    notice:
      "This run tries a draft. Its memory, files and entries stay in its own context, and it changes neither knowledge nor cache. What its jobs do through the standard API or outside ordos is real.",
    draft: "Draft",
    deleted: "Deleted draft",
    revision: (revision: number) => `revision ${revision}`,
    runs: "Runs",
    whole: "The whole workflow",
    step: (name: string) => `step ${name}`,
    job: (name: string) => `job ${name}`,
    launchedBy: "Started by",
    inputs: "Inputs of",
    visit: (entry: number) => `step entry ${entry}`,
    context: "Context",
    ownContext: "Context of the trial",
    copied: (element: string) => `copied from ${element}`,
    roles: "Roles",
    draftRoles: "Those of the draft",
    publishedRoles: "Those of the published workflow",
  },
  fr: {
    trial: "Essai",
    notice:
      "Ce run essaie un brouillon. Sa mémoire, ses fichiers et ses entrées restent dans son propre contexte, et il ne change ni les connaissances ni le cache. Ce que ses jobs font par l'API standard ou hors d'ordos est réel.",
    draft: "Brouillon",
    deleted: "Brouillon supprimé",
    revision: (revision) => `révision ${revision}`,
    runs: "Exécute",
    whole: "Tout le workflow",
    step: (name) => `étape ${name}`,
    job: (name) => `job ${name}`,
    launchedBy: "Lancé par",
    inputs: "Entrées de",
    visit: (entry) => `passage ${entry}`,
    context: "Contexte",
    ownContext: "Contexte de l'essai",
    copied: (element) => `copié de ${element}`,
    roles: "Rôles",
    draftRoles: "Ceux du brouillon",
    publishedRoles: "Ceux du workflow publié",
  },
});

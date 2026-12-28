import { useContext, type ReactElement } from "react";
import type { Assignment } from "../api/api";
import { ReadOnlyContext } from "../parts/read-only";
import { AssignmentList, RoleAssignments } from "../parts/role-assignments";
import { useAllowed } from "../shell/permissions";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import "./job-roles.css";

// The roles a job, or every job of a workflow, has on the standard API.
export function JobRoles({
  job,
  roles = [],
  inherited = [],
  change,
}: {
  // Omitted for the roles of every job of the workflow.
  job?: string;
  roles?: Assignment[];
  // The roles of the workflow, which the job has too.
  inherited?: Assignment[];
  change: (roles: Assignment[]) => void;
}): ReactElement {
  const text = useMessages(messages);
  const readOnly = useContext(ReadOnlyContext);
  const canChoose = useAllowed()("list-roles") === true;
  return (
    <section className="job-roles" aria-label={text.title}>
      <h4>{text.title}</h4>
      <p>{job === undefined ? text.everyJob : text.oneJob}</p>
      {inherited.length > 0 && (
        <>
          <h5>{text.fromWorkflow}</h5>
          <AssignmentList roles={inherited} />
        </>
      )}
      {!readOnly && canChoose ? (
        <RoleAssignments
          of={job === undefined ? text.allJobs : job || text.thisJob}
          roles={roles}
          set={change}
        />
      ) : (
        <>
          {inherited.length > 0 && <h5>{text.own}</h5>}
          {roles.length > 0 ? (
            <AssignmentList roles={roles} />
          ) : (
            <p>{text.none}</p>
          )}
          {!readOnly && <p>{text.cannotChoose}</p>}
        </>
      )}
    </section>
  );
}

const messages = defineMessages({
  en: {
    title: "Roles on the ordos API",
    oneJob:
      "With roles, the job can also call the ordos API with the ordos command. Publishing the definitions assigns them.",
    everyJob:
      "Every job of the workflow has these roles, in addition to its own. With roles, a job can also call the ordos API with the ordos command. Publishing the definitions assigns them.",
    fromWorkflow: "From the workflow",
    own: "Of the job",
    allJobs: "every job",
    thisJob: "this job",
    none: "No role.",
    cannotChoose:
      "You cannot list the roles, so they can only be changed in YAML here.",
  },
  fr: {
    title: "Rôles sur l'API ordos",
    oneJob:
      "Avec des rôles, le job peut aussi appeler l'API ordos avec la commande ordos. Publier les définitions les attribue.",
    everyJob:
      "Chaque job du workflow a ces rôles, en plus des siens. Avec des rôles, un job peut aussi appeler l'API ordos avec la commande ordos. Publier les définitions les attribue.",
    fromWorkflow: "Du workflow",
    own: "Du job",
    allJobs: "chaque job",
    thisJob: "ce job",
    none: "Aucun rôle.",
    cannotChoose:
      "Vous ne pouvez pas lister les rôles : ils ne se modifient ici qu'en YAML.",
  },
});

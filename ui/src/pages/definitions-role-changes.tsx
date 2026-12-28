import type { ReactElement } from "react";
import { Notice } from "../../../design-system/src/components/states";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import type { RoleChange } from "../api/api";
import { assignmentKey, assignmentLabel } from "../api/assignments";

// The roles a publication gives to workflows and jobs or withdraws from them,
// and why the reader may not make a change.
export function RoleChanges({
  changes,
}: {
  changes: RoleChange[];
}): ReactElement | null {
  const text = useMessages(messages);
  if (changes.length === 0) return null;
  return (
    <section className="dc-kind" aria-label={text.title}>
      <h3>{text.title}</h3>
      <p>{text.when}</p>
      {changes.map(({ principal, workflow, job, add, remove, refused }) => (
        <div key={principal} className="dc-assets">
          <h4>
            {job === undefined ? text.everyJob(workflow) : `${workflow} · ${job}`}
          </h4>
          <ul>
            {add.map((one) => (
              <li key={`+${assignmentKey(one)}`}>
                {text.added(assignmentLabel(one))}
              </li>
            ))}
            {remove.map((one) => (
              <li key={`-${assignmentKey(one)}`}>
                {text.removed(assignmentLabel(one))}
              </li>
            ))}
          </ul>
          {refused !== undefined && (
            <Notice tone="warning">{text.refused(refused)}</Notice>
          )}
        </div>
      ))}
    </section>
  );
}

const messages = defineMessages({
  en: {
    title: "Roles of the jobs",
    when: "These changes also apply to runs already started.",
    everyJob: (workflow: string) => `${workflow} · every job`,
    added: (role: string) => `Gains ${role}`,
    removed: (role: string) => `Loses ${role}`,
    refused: (reason: string) =>
      `You cannot make this change, so you cannot publish the draft: ${reason}`,
  },
  fr: {
    title: "Rôles des jobs",
    when: "Ces changements s'appliquent aussi aux runs déjà lancés.",
    everyJob: (workflow) => `${workflow} · chaque job`,
    added: (role) => `Reçoit ${role}`,
    removed: (role) => `Perd ${role}`,
    refused: (reason) =>
      `Vous ne pouvez pas faire ce changement, ni donc publier le brouillon : ${reason}`,
  },
});

import type { ReactElement } from "react";
import { useId } from "react";
import { Close } from "../../../design-system/src/components/icons";
import { IconButton } from "../../../design-system/src/components/IconButton";
import { defineMessages, useMessages } from "../../../design-system/src/i18n";
import { roles as fetchRoles } from "../api/api";
import type { Assignment, Condition } from "../api/api";
import { assignmentKey, assignmentLabel } from "../api/assignments";
import { errorMessage } from "../api/errors";
import { useApiQuery } from "../shell/queries";
import { Text } from "./field";
import { Note } from "./note";
import "./role-assignments.css";

export function AssignmentList({ roles }: { roles: Assignment[] }): ReactElement {
  return (
    <ul className="ds-role-list">
      {roles.map((one) => (
        <li key={assignmentKey(one)}>{assignmentLabel(one)}</li>
      ))}
    </ul>
  );
}

// Edits the roles of a principal, each with its limits. A role that can be
// limited may be added several times, once per limit.
export function RoleAssignments({
  of,
  roles: assigned,
  set,
}: {
  of: string;
  roles: Assignment[];
  set: (roles: Assignment[]) => void;
}): ReactElement {
  const text = useMessages(messages);
  const id = useId();
  const answer = useApiQuery(["roles"], fetchRoles, () => false);
  const catalog = answer?.ok
    ? [...answer.value].sort((a, b) => a.name.localeCompare(b.name))
    : [];
  const limitsOf = (role: string) =>
    catalog.find((entry) => entry.name === role)?.conditions ?? [];
  const available = catalog.filter(
    (entry) =>
      entry.conditions.length > 0 ||
      !assigned.some((one) => one.role === entry.name),
  );
  const limit = (index: number, change: Condition) =>
    set(
      assigned.map((one, at) =>
        at === index
          ? { ...one, condition: { ...one.condition, ...change } }
          : one,
      ),
    );
  return (
    <fieldset className="ds-role-select">
      <legend>{text.rolesFor(of)}</legend>
      {answer !== undefined && !answer.ok && (
        <Note error>{errorMessage(answer.error)}</Note>
      )}
      <ul className="ds-role-list">
        {assigned.map((one, index) => {
          const limits = limitsOf(one.role);
          const prefix =
            limits.includes("prefix") || one.condition?.prefix !== undefined;
          const elementType =
            limits.includes("elementType") ||
            one.condition?.elementType !== undefined;
          return (
            <li
              key={index}
              className={
                prefix || elementType ? "role-row role-row--limited" : "role-row"
              }
            >
              <div className="role-row__head">
                <span>{one.role}</span>
                <IconButton
                  label={text.removeRole(assignmentLabel(one))}
                  onClick={() => set(assigned.filter((_, at) => at !== index))}
                >
                  <Close />
                </IconButton>
              </div>
              {(prefix || elementType) && (
                <div className="role-row__limits">
                  {prefix && (
                    <Text
                      label={text.prefix}
                      placeholder={text.everyKey}
                      value={one.condition?.prefix ?? ""}
                      set={(value) => limit(index, { prefix: value })}
                    />
                  )}
                  {elementType && (
                    <Text
                      label={text.elementType}
                      placeholder={text.everyType}
                      value={one.condition?.elementType ?? ""}
                      set={(value) => limit(index, { elementType: value })}
                    />
                  )}
                </div>
              )}
            </li>
          );
        })}
      </ul>
      <label htmlFor={id}>{assigned.length ? text.addAnother : text.add}</label>
      <select
        id={id}
        value=""
        disabled={!available.length}
        aria-describedby={`${id}-n`}
        onChange={(event) => {
          if (event.target.value)
            set([...assigned, { role: event.target.value }]);
        }}
      >
        <option value="">{text.choose}</option>
        {available.map((entry) => (
          <option key={entry.name} value={entry.name}>
            {entry.name}
          </option>
        ))}
      </select>
      <p className="role-assignments__n" id={`${id}-n`}>
        {text.limitHint}
      </p>
    </fieldset>
  );
}

const messages = defineMessages({
  en: {
    rolesFor: (of: string) => `Roles for ${of}`,
    removeRole: (role: string) => `Remove role ${role}`,
    prefix: "Keys starting with",
    everyKey: "every key",
    elementType: "Element type",
    everyType: "every type",
    addAnother: "Add another role",
    add: "Add role",
    choose: "Choose a role",
    limitHint:
      "Without a limit, a role applies everywhere. With one, it only covers the memory, knowledge, files and definitions within that limit, such as docs/ or workflows/team/. Give a role several times to set several limits.",
  },
  fr: {
    rolesFor: (of) => `Rôles de ${of}`,
    removeRole: (role) => `Retirer le rôle ${role}`,
    prefix: "Clés commençant par",
    everyKey: "toutes les clés",
    elementType: "Type d'élément",
    everyType: "tous les types",
    addAnother: "Ajouter un autre rôle",
    add: "Ajouter un rôle",
    choose: "Choisir un rôle",
    limitHint:
      "Sans limite, un rôle s'applique partout. Avec une limite, il ne couvre que la mémoire, les connaissances, les fichiers et les définitions concernés, par exemple docs/ ou workflows/equipe/. Attribuez un rôle plusieurs fois pour poser plusieurs limites.",
  },
});

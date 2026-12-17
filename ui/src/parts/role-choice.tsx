import { RoleSelect } from "../../../design-system/src/components/RoleSelect";
import type { ReactElement } from "react";
import { errorMessage } from "../api/errors";
import { useRoleCatalog } from "../shell/permissions";
import { Note } from "./note";
import {
  defineMessages,
  useMessages,
} from "../../../design-system/src/i18n";

function byName(a: { name: string }, b: { name: string }): number {
  return a.name.localeCompare(b.name);
}

export function RoleChoice({
  of,
  roles: checked,
  set,
}: {
  of: string;
  roles: string[];
  set: (roles: string[]) => void;
}): ReactElement {
  const text = useMessages(messages);
  const { allowed, answer } = useRoleCatalog();
  if (!allowed) {
    return (
      <label className="fld">
        {text.roleNames(of)}
        <textarea
          defaultValue={checked.join("\n")}
          onChange={(event) =>
            set(
              event.target.value
                .split("\n")
                .map((name) => name.trim())
                .filter(Boolean),
            )
          }
        />
      </label>
    );
  }
  const catalog = answer?.ok ? [...answer.value].sort(byName) : [];
  return (
    <fieldset className="iam-group">
      {answer !== undefined && !answer.ok && (
        <Note error>{errorMessage(answer.error)}</Note>
      )}
      <RoleSelect
        label={text.rolesFor(of)}
        values={checked}
        options={catalog.map((entry) => ({
          value: entry.name,
          label: entry.name,
        }))}
        onChange={set}
      />
    </fieldset>
  );
}

const messages = defineMessages({
  en: {
    roleNames: (of: string) => `Roles for ${of} (one name per line)`,
    rolesFor: (of: string) => `Roles for ${of}`,
  },
  fr: {
    roleNames: (of) => `Rôles de ${of} (un nom par ligne)`,
    rolesFor: (of) => `Rôles de ${of}`,
  },
});

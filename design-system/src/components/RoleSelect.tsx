import { useId } from "react";
import { defineMessages, useMessages } from "../i18n";
import { IconButton } from "./IconButton";
import { Close } from "./icons";

export function RoleSelect({
  label,
  values,
  options,
  disabled,
  onChange,
}: {
  label?: string;
  values: string[];
  options: { value: string; label: string }[];
  disabled?: boolean;
  onChange: (values: string[]) => void;
}) {
  const text = useMessages(messages);
  const id = useId();
  const available = options.filter((option) => !values.includes(option.value));
  return (
    <fieldset className="ds-role-select" disabled={disabled}>
      <legend>{label ?? text.roles}</legend>
      <ul className="ds-role-list">
        {values.map((value) => (
          <li key={value}>
            <span>
              {options.find((option) => option.value === value)?.label || value}
            </span>
            <IconButton
              label={text.removeRole(value)}
              onClick={() => onChange(values.filter((role) => role !== value))}
            >
              <Close />
            </IconButton>
          </li>
        ))}
      </ul>
      <label htmlFor={id}>
        {values.length ? text.addAnother : text.add}
      </label>
      <select
        id={id}
        value=""
        disabled={disabled || !available.length}
        onChange={(event) => {
          if (event.target.value) onChange([...values, event.target.value]);
        }}
      >
        <option value="">
          {available.length
            ? text.choose
            : values.length
              ? text.noOther
              : text.none}
        </option>
        {available.map((option) => (
          <option key={option.value} value={option.value}>
            {option.label}
          </option>
        ))}
      </select>
    </fieldset>
  );
}

const messages = defineMessages({
  en: {
    roles: "Roles",
    removeRole: (role: string) => `Remove role ${role}`,
    addAnother: "Add another role",
    add: "Add role",
    choose: "Choose a role",
    noOther: "No other roles",
    none: "No roles available",
  },
  fr: {
    roles: "Rôles",
    removeRole: (role) => `Retirer le rôle ${role}`,
    addAnother: "Ajouter un autre rôle",
    add: "Ajouter un rôle",
    choose: "Choisir un rôle",
    noOther: "Aucun autre rôle",
    none: "Aucun rôle disponible",
  },
});

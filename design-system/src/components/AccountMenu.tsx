import type { ReactElement, ReactNode } from "react";
import { defineMessages, useMessages } from "../i18n";
import { Avatar } from "./Avatar";
import { Menu, type MenuItem } from "./Menu";

export interface AccountMenuProps {
  /** Name or address shown as the accessible name of the trigger. */
  name: string;
  /** Sign out, profile, and whatever else the application implements. */
  items: MenuItem[];
  label?: string;
  children?: ReactNode;
}

export function AccountMenu({
  name,
  items,
  label,
}: AccountMenuProps): ReactElement {
  const text = useMessages(messages);
  const accountLabel = text.named(label ?? text.label, name);
  return (
    <Menu
      items={items}
      header={
        <div className="ds-account-identity">
          <Avatar name={name} />
          <strong>{name}</strong>
        </div>
      }
      label={accountLabel}
      renderTrigger={(props) => (
        <button
          className="ds-account-trigger"
          aria-label={accountLabel}
          title={name}
          {...props}
        >
          <Avatar name={name} size="sm" />
        </button>
      )}
    />
  );
}

const messages = defineMessages({
  en: {
    label: "Account",
    named: (label: string, name: string) => `${label}: ${name}`,
  },
  fr: {
    label: "Compte",
    named: (label, name) => `${label} : ${name}`,
  },
});

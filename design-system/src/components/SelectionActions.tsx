import type { ReactElement, ReactNode } from "react";
import { defineMessages, useMessages } from "../i18n";
import { IconButton } from "./IconButton";
import { Close } from "./icons";

const messages = defineMessages({
  en: {
    clear: "Clear selection",
    count: (count: number) => `${count} selected`,
  },
  fr: {
    clear: "Effacer la sélection",
    count: (count) => `${count} sélectionné${count > 1 ? "s" : ""}`,
  },
});

export interface SelectionActionsProps {
  /** Number of rows selected on the page that is displayed. */
  count: number;
  onClear: () => void;
  /** Only the actions the application actually implements, on explicit ids. */
  children?: ReactNode;
  clearLabel?: string;
  /** Receives the count, e.g. `(n) => `${n} selected``. */
  countLabel?: (count: number) => string;
}

export function SelectionActions({
  count,
  onClear,
  children,
  clearLabel,
  countLabel,
}: SelectionActionsProps): ReactElement {
  const text = useMessages(messages);
  const selectedLabel = (countLabel ?? text.count)(count);
  return (
    <div
      className="ds-selection-actions"
      role="group"
      aria-label={selectedLabel}
    >
      <IconButton label={clearLabel ?? text.clear} onClick={onClear}>
        <Close />
      </IconButton>
      <span className="ds-selection-actions__count">{selectedLabel}</span>
      <div className="ds-selection-actions__items">{children}</div>
    </div>
  );
}

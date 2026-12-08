import type { ReactElement } from "react";
import "./definition-label.css";

// A definition's identifier, shown discreetly beside its name.
export function DefinitionId({ id }: { id: string }): ReactElement {
  return <code className="definition-id">{id}</code>;
}

// A value that cannot change, shown as text with its label in a form.
export function FixedValue({
  label,
  value,
  hint,
}: {
  label: string;
  value: string;
  hint?: string;
}): ReactElement {
  return (
    <div className="ds-field fixed-value">
      <span className="ds-field__label">{label}</span>
      <code className="fixed-value__value">{value}</code>
      {hint !== undefined && <span className="ds-field__hint">{hint}</span>}
    </div>
  );
}

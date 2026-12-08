import { useContext, type ReactNode } from "react";
import { ReadOnlyContext } from "../parts/read-only";
export function WorkflowSection({
  title,
  children,
  collapsible = false,
}: {
  collapsible?: boolean;
  title: string;
  children: ReactNode;
}) {
  const readOnly = useContext(ReadOnlyContext);
  const fields = (
    <fieldset className="wl-section-fields" disabled={readOnly}>
      {children}
    </fieldset>
  );
  return collapsible ? (
    <details className="wl-advanced">
      <summary>{title}</summary>
      {fields}
    </details>
  ) : (
    fields
  );
}

import { ReactElement, cloneElement, useId } from "react";

// Field labels one input or select. The label is a sibling, not a wrapper, so
// the control's accessible name is exactly the label.
export function Field({ label, wide, children }: { label: string; wide?: boolean; children: ReactElement<{ id?: string }> }) {
  const id = useId();
  return (
    <div className={wide ? "field wide" : "field"}>
      <label htmlFor={id}>{label}</label>
      {cloneElement(children, { id })}
    </div>
  );
}

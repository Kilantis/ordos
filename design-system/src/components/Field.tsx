import type { ReactElement, ReactNode } from "react";

/** What a control needs in order to be wired to its label, help and error. */
export interface FieldControl {
  id: string;
  "aria-describedby": string | undefined;
  "aria-invalid": boolean | undefined;
  required: boolean | undefined;
}

/** How wide a field's control is: short for numbers and durations, medium
 * for names and choices, long for paths and expressions. Without a width the
 * control fills its container. */
export type FieldWidth = "short" | "medium" | "long";

export interface FieldProps {
  id: string;
  label: string;
  hint?: string;
  error?: string;
  required?: boolean;
  width?: FieldWidth;
  /** Receives the ids and validity the control must carry. */
  children: (control: FieldControl) => ReactNode;
}

export function Field({
  id,
  label,
  hint,
  error,
  required,
  width,
  children,
}: FieldProps): ReactElement {
  const hintId = hint === undefined ? undefined : `${id}-hint`;
  const errorId = error === undefined ? undefined : `${id}-error`;
  const describedBy = [hintId, errorId].filter(Boolean).join(" ") || undefined;

  return (
    <div className={width ? `ds-field ds-field--${width}` : "ds-field"}>
      <label className="ds-field__label" htmlFor={id}>
        {label}
        {required === true && (
          <span className="ds-field__required" aria-hidden="true">
            *
          </span>
        )}
      </label>
      {children({
        id,
        "aria-describedby": describedBy,
        "aria-invalid": error === undefined ? undefined : true,
        required,
      })}
      {hint !== undefined && (
        <span className="ds-field__hint" id={hintId}>
          {hint}
        </span>
      )}
      {error !== undefined && (
        <span className="ds-field__error" id={errorId}>
          {error}
        </span>
      )}
    </div>
  );
}

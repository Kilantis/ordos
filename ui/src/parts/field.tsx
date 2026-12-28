import { Checkbox as SharedCheckbox } from "../../../design-system/src/components/Checkbox";
import { Picker } from "../../../design-system/src/components/Picker";
import { Field } from "../../../design-system/src/components/Field";
import type { FieldWidth } from "../../../design-system/src/components/Field";
import { useId } from "react";
import type { ReactElement } from "react";

// Keep field labels separate from hints linked through aria-describedby.

interface FieldProps {
  label: string;

  hint?: string;
  // The control's width; without it the control fills its container.
  width?: FieldWidth;
}

export function Text({
  label,
  value,
  set,
  hint,
  error,
  required,
  placeholder,
  focus = false,
  inputMode,
  width,
}: FieldProps & {
  value: string;
  set: (value: string) => void;
  // Shown under the field, which is then marked invalid.
  error?: string;
  required?: boolean;
  placeholder?: string;
  focus?: boolean;
  inputMode?: "numeric" | "decimal" | "text";
}): ReactElement {
  const id = useId();
  return (
    <Field
      id={id}
      label={label}
      hint={hint}
      error={error}
      required={required}
      width={width}
    >
      {(control) => (
        <input
          {...control}
          value={value}
          placeholder={placeholder}
          spellCheck={false}
          inputMode={inputMode}
          autoFocus={focus}
          onChange={(event) => set(event.target.value)}
        />
      )}
    </Field>
  );
}

export function Choice({
  label,
  value,
  options,
  optionLabel,
  set,
  hint,
  width,
}: FieldProps & {
  value: string;
  options: string[];

  optionLabel?: (value: string) => string;
  set: (value: string) => void;
}): ReactElement {
  const id = useId();
  return (
    <Field id={id} label={label} hint={hint} width={width}>
      {(control) => (
        <Picker
          {...control}
          value={value}
          options={options.map((option) => ({
            value: option,
            label: optionLabel?.(option) ?? option,
          }))}
          onValueChange={set}
        />
      )}
    </Field>
  );
}

export function TextArea({
  label,
  value,
  set,
  hint,
  placeholder,
  rows = 7,
  width,
  error,
  required,
  maxLength,
}: FieldProps & {
  value: string;
  set: (value: string) => void;
  placeholder?: string;
  rows?: number;
  // Shown under the field, which is then marked invalid.
  error?: string;
  required?: boolean;
  maxLength?: number;
}): ReactElement {
  const id = useId();
  return (
    <Field
      id={id}
      label={label}
      hint={hint}
      error={error}
      required={required}
      width={width}
    >
      {(control) => (
        <textarea
          {...control}
          value={value}
          placeholder={placeholder}
          spellCheck={false}
          rows={rows}
          maxLength={maxLength}
          onChange={(event) => set(event.target.value)}
        />
      )}
    </Field>
  );
}

export function Checkbox({
  label,
  hint,
  value,
  set,
  disabled,
}: {
  label: string;

  hint?: string;
  value: boolean;
  disabled?: boolean;
  set: (value: boolean) => void;
}): ReactElement {
  const id = useId();
  return (
    <div className="tick">
      <SharedCheckbox
        id={id}
        label={label}
        checked={value}
        disabled={disabled}
        aria-describedby={hint === undefined ? undefined : `${id}-n`}
        onChange={(event) => set(event.target.checked)}
      />
      {hint !== undefined && <small id={`${id}-n`}>{hint}</small>}
    </div>
  );
}

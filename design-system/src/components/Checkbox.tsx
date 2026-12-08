import {
  useEffect,
  useRef,
  type InputHTMLAttributes,
  type ReactElement,
  type ReactNode,
} from "react";

export type CheckboxProps = Omit<
  InputHTMLAttributes<HTMLInputElement>,
  "type" | "checked"
> & {
  checked: boolean;
  /** Partial selection: some but not all rows of the page are selected. */
  indeterminate?: boolean;
} & (
  | { label: ReactNode; hideLabel?: false }
  | { label: string; hideLabel: true }
  | { label: ReactNode; hideLabel: true; "aria-label": string }
);

export function Checkbox({
  label,
  checked,
  indeterminate = false,
  hideLabel = false,
  className,
  ...rest
}: CheckboxProps): ReactElement {
  const input = useRef<HTMLInputElement>(null);

  useEffect(() => {
    if (input.current !== null) input.current.indeterminate = indeterminate;
  }, [indeterminate]);

  return (
    <label
      className={["ds-checkbox", hideLabel && "ds-checkbox--icon", className]
        .filter(Boolean)
        .join(" ")}
    >
      <input
        ref={input}
        type="checkbox"
        checked={checked}
        aria-label={hideLabel && typeof label === "string" ? label : undefined}
        {...rest}
      />
      {!hideLabel && <span className="ds-checkbox__label">{label}</span>}
    </label>
  );
}

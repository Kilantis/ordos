import type { InputHTMLAttributes, ReactElement } from "react";

export interface NumberWithUnitProps extends Omit<
  InputHTMLAttributes<HTMLInputElement>,
  "type" | "value" | "onChange"
> {
  id: string;
  value: string;
  onValueChange: (value: string) => void;
  /** Stays visible inside the field; it is not a placeholder. */
  unit: string;
}

export function NumberWithUnit({
  id,
  value,
  onValueChange,
  unit,
  className,
  "aria-describedby": describedBy,
  ...rest
}: NumberWithUnitProps): ReactElement {
  const unitId = `${id}-unit`;
  return (
    <div className={["ds-number", className].filter(Boolean).join(" ")}>
      <input
        id={id}
        type="text"
        inputMode="numeric"
        autoComplete="off"
        value={value}
        aria-describedby={[unitId, describedBy].filter(Boolean).join(" ")}
        onChange={(event) => onValueChange(event.target.value)}
        {...rest}
      />
      <span className="ds-number__unit" id={unitId}>
        {unit}
      </span>
    </div>
  );
}

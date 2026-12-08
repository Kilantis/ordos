import type { ButtonHTMLAttributes, ReactElement, ReactNode } from "react";

export interface IconButtonProps extends Omit<
  ButtonHTMLAttributes<HTMLButtonElement>,
  "children"
> {
  /** Accessible name; also used as the pointer tooltip. */
  label: string;
  children: ReactNode;
  tone?: "default" | "danger";
}

export function IconButton({
  label,
  tone = "default",
  className,
  children,
  type = "button",
  ...rest
}: IconButtonProps): ReactElement {
  return (
    <button
      type={type}
      aria-label={label}
      title={label}
      className={[
        "ds-icon-button",
        tone === "danger" && "ds-icon-button--danger",
        className,
      ]
        .filter(Boolean)
        .join(" ")}
      {...rest}
    >
      {children}
    </button>
  );
}

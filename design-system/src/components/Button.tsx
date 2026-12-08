import type { ButtonHTMLAttributes, ReactElement, ReactNode, Ref } from "react";

/** `quiet` for page creation actions, `primary` for the main form submission,
 *  `danger` for an action that stops or destroys something, `outline` for the
 *  ordinary case. */
export type ButtonVariant = "quiet" | "outline" | "primary" | "danger";

export interface ButtonProps extends ButtonHTMLAttributes<HTMLButtonElement> {
  ref?: Ref<HTMLButtonElement>;
  variant?: ButtonVariant;
  icon?: ReactNode;
}

export function Button({
  variant = "outline",
  icon,
  className,
  children,
  type = "button",
  ...rest
}: ButtonProps): ReactElement {
  return (
    <button
      type={type}
      className={["ds-button", `ds-button--${variant}`, className]
        .filter(Boolean)
        .join(" ")}
      {...rest}
    >
      {icon !== undefined && <span className="ds-button__icon">{icon}</span>}
      {children}
    </button>
  );
}

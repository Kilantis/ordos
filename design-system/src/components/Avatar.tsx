import type { ReactElement } from "react";

export interface AvatarProps {
  /** Name or address the initial is taken from. */
  name: string;
  size?: "sm" | "md" | "lg";
}

export function Avatar({ name, size = "md" }: AvatarProps): ReactElement {
  return (
    <span className={`ds-avatar ds-avatar--${size}`} aria-hidden="true">
      {name.trim().charAt(0).toUpperCase()}
    </span>
  );
}

import type { ReactElement } from "react";
import "./note.css";

export function Note({
  error = false,
  children,
}: {
  error?: boolean;
  children: string;
}): ReactElement {
  return (
    <p
      className={error ? "note note--error" : "note"}
      role={error ? "alert" : undefined}
    >
      {children}
    </p>
  );
}

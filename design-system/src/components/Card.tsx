import type { ReactElement, ReactNode } from "react";

export interface CardProps {
  title?: ReactNode;
  actions?: ReactNode;
  /** Remove the inner padding for edge-to-edge tables. */
  flush?: boolean;
  children: ReactNode;
  className?: string;
}

export function Card({
  title,
  actions,
  flush = false,
  children,
  className,
}: CardProps): ReactElement {
  return (
    <section className={["ds-card", className].filter(Boolean).join(" ")}>
      {(title !== undefined || actions !== undefined) && (
        <header className="ds-card__head">
          {title !== undefined && <h2 className="ds-card__title">{title}</h2>}
          {actions}
        </header>
      )}
      <div
        className={
          flush ? "ds-card__body ds-card__body--flush" : "ds-card__body"
        }
      >
        {children}
      </div>
    </section>
  );
}

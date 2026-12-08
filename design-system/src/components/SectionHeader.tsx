import type { ReactElement, ReactNode } from "react";

export interface SectionHeaderProps {
  title: ReactNode;
  description?: ReactNode;
  actions?: ReactNode;
  /** Heading level to keep the page outline correct. */
  level?: 2 | 3;
}

export function SectionHeader({
  title,
  description,
  actions,
  level = 2,
}: SectionHeaderProps): ReactElement {
  const Heading = level === 2 ? "h2" : "h3";
  return (
    <div className="ds-section-header">
      <div>
        <Heading className="ds-section-header__title">{title}</Heading>
        {description !== undefined && (
          <p className="ds-section-header__description">{description}</p>
        )}
      </div>
      {actions !== undefined && (
        <div className="ds-section-header__actions">{actions}</div>
      )}
    </div>
  );
}

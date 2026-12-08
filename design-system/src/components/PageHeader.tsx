import type { ReactElement, ReactNode } from "react";

export interface PageHeaderProps {
  title: ReactNode;
  /** Back control on a full page; a panel has a close control instead. */
  back?: ReactNode;
  /** Previous/next between objects, when the application already knows them. */
  navigation?: ReactNode;
  /** The same action group the preview uses. */
  actions?: ReactNode;
  status?: ReactNode;
  /** Identifier, environment, dates: the line under the title. */
  meta?: ReactNode;
}

export function PageHeader({
  title,
  back,
  navigation,
  actions,
  status,
  meta,
}: PageHeaderProps): ReactElement {
  return (
    <header className="ds-page-header">
      {(back !== undefined || navigation !== undefined) && (
        <div className="ds-page-header__top">
          {back}
          {navigation !== undefined && (
            <div className="ds-page-header__navigation">{navigation}</div>
          )}
        </div>
      )}
      <div className="ds-page-header__identity">
        <h1>{title}</h1>
        {status}
        {actions !== undefined && (
          <div className="ds-page-header__actions">{actions}</div>
        )}
      </div>
      {meta !== undefined && <div className="ds-page-header__meta">{meta}</div>}
    </header>
  );
}

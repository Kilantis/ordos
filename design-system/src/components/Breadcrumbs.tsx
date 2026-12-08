import type { ReactElement, ReactNode } from "react";
import { defineMessages, useMessages } from "../i18n";
import { ChevronRight } from "./icons";

export interface BreadcrumbItem {
  key: string;
  label: ReactNode;
  href?: string;
  onClick?: () => void;
  icon?: ReactNode;
  /** The label is itself a control, such as a picker, shown as it is. */
  control?: boolean;
}

export interface BreadcrumbLinkProps {
  href?: string;
  onClick?: () => void;
  className: string;
  children: ReactNode;
}

export interface BreadcrumbsProps {
  /** Supplied by the application; the library never infers a trail. The last
   *  item is the page that is open. */
  items: BreadcrumbItem[];
  /** Render each link with the application's router component. */
  renderLink?: (item: BreadcrumbItem, props: BreadcrumbLinkProps) => ReactNode;
  label?: string;
}

export function Breadcrumbs({
  items,
  renderLink,
  label,
}: BreadcrumbsProps): ReactElement {
  const text = useMessages(messages);
  return (
    <nav className="ds-breadcrumbs" aria-label={label ?? text.breadcrumb}>
      <ol>
        {items.map((item, index) => {
          const last = index === items.length - 1;
          const props: BreadcrumbLinkProps = {
            href: item.href,
            onClick: item.onClick,
            className: "ds-breadcrumbs__link",
            children: (
              <>
                {item.icon !== undefined && (
                  <span className="ds-breadcrumbs__icon" aria-hidden="true">
                    {item.icon}
                  </span>
                )}
                <span className="ds-breadcrumbs__label">{item.label}</span>
              </>
            ),
          };
          return (
            <li key={item.key}>
              {index > 0 && (
                <span className="ds-breadcrumbs__separator" aria-hidden="true">
                  <ChevronRight size={14} />
                </span>
              )}
              {item.control ? (
                <span className="ds-breadcrumbs__control">{item.label}</span>
              ) : last ? (
                <span className="ds-breadcrumbs__current" aria-current="page">
                  {props.children}
                </span>
              ) : renderLink !== undefined ? (
                renderLink(item, props)
              ) : (
                <a
                  href={item.href}
                  onClick={item.onClick}
                  className={props.className}
                >
                  {props.children}
                </a>
              )}
            </li>
          );
        })}
      </ol>
    </nav>
  );
}

const messages = defineMessages({
  en: {
    breadcrumb: "Breadcrumb",
  },
  fr: {
    breadcrumb: "Fil d'Ariane",
  },
});

import type { ReactElement, ReactNode } from "react";

export interface PropertyItem {
  label: string;
  value: ReactNode;
}

export interface PropertiesProps {
  items: PropertyItem[];
  /** Two columns on wide screens, one below. */
  columns?: 1 | 2;
}

export function Properties({
  items,
  columns = 1,
}: PropertiesProps): ReactElement {
  return (
    <dl className="ds-properties" data-columns={columns}>
      {items.map((item) => (
        <div key={item.label} className="ds-properties__item">
          <dt>{item.label}</dt>
          <dd>{item.value}</dd>
        </div>
      ))}
    </dl>
  );
}

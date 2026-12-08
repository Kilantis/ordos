import { Card as SharedCard } from "../../../design-system/src/components/Card";
import type { ReactNode, ReactElement } from "react";

export interface CardProps {
  label?: string;

  aside?: ReactNode;
  // Disable padding for edge-to-edge tables and lists.
  inset?: boolean;
  children: ReactNode;
}

export function Card({
  label,
  aside,
  inset = true,
  children,
}: CardProps): ReactElement {
  return (
    <SharedCard title={label} actions={aside} flush={!inset} className="card">
      {children}
    </SharedCard>
  );
}

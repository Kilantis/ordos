import type { ReactElement, ReactNode } from "react";
import { defineMessages, useMessages } from "../i18n";
import { Button } from "./Button";
import { Empty, Failure, Info, Success, Waiting } from "./icons";

export interface EmptyStateProps {
  title: string;
  /** Say whether the collection is empty or the query matched nothing. */
  description?: ReactNode;
  action?: ReactNode;
  icon?: ReactNode;
}

export function EmptyState({
  title,
  description,
  action,
  icon,
}: EmptyStateProps): ReactElement {
  return (
    <div className="ds-state">
      <span className="ds-state__icon" aria-hidden="true">
        {icon ?? <Empty size={24} />}
      </span>
      <p className="ds-state__title">{title}</p>
      {description !== undefined && (
        <p className="ds-state__description">{description}</p>
      )}
      {action}
    </div>
  );
}

export interface LoadingStateProps {
  /** Distinguish the first load from a refresh of data already on screen. */
  label?: string;
  /** A refresh keeps the previous data visible and only marks the region busy. */
  variant?: "initial" | "refresh";
}

export function LoadingState({
  label,
  variant = "initial",
}: LoadingStateProps): ReactElement {
  const text = useMessages(messages);
  return (
    <div
      className={`ds-state ds-state--loading ds-state--${variant}`}
      role="status"
      aria-live="polite"
    >
      <span className="ds-spinner" aria-hidden="true" />
      <p className="ds-state__title">{label ?? text.loading}</p>
    </div>
  );
}

export interface ErrorStateProps {
  title: string;
  /** Explain the failure; a missing permission is not the same as an error. */
  description?: ReactNode;
  onRetry?: () => void;
  retryLabel?: string;
}

export function ErrorState({
  title,
  description,
  onRetry,
  retryLabel,
}: ErrorStateProps): ReactElement {
  const text = useMessages(messages);
  return (
    <div className="ds-state ds-state--error" role="alert">
      <span className="ds-state__icon" aria-hidden="true">
        <Failure size={24} />
      </span>
      <p className="ds-state__title">{title}</p>
      {description !== undefined && (
        <p className="ds-state__description">{description}</p>
      )}
      {onRetry !== undefined && (
        <Button onClick={onRetry}>{retryLabel ?? text.retry}</Button>
      )}
    </div>
  );
}

export type NoticeTone = "info" | "success" | "warning" | "error";

export interface NoticeProps {
  tone?: NoticeTone;
  title?: ReactNode;
  children: ReactNode;
  actions?: ReactNode;
}

const noticeIcons: Record<NoticeTone, ReactElement> = {
  info: <Info />,
  success: <Success />,
  warning: <Waiting />,
  error: <Failure />,
};

export function Notice({
  tone = "info",
  title,
  children,
  actions,
}: NoticeProps): ReactElement {
  return (
    <div
      className={`ds-notice ds-notice--${tone}`}
      role={tone === "error" ? "alert" : "status"}
    >
      <span className="ds-notice__icon" aria-hidden="true">
        {noticeIcons[tone]}
      </span>
      <div className="ds-notice__body">
        {title !== undefined && (
          <strong className="ds-notice__title">{title}</strong>
        )}
        <div>{children}</div>
      </div>
      {actions !== undefined && (
        <div className="ds-notice__actions">{actions}</div>
      )}
    </div>
  );
}

const messages = defineMessages({
  en: {
    loading: "Loading…",
    retry: "Try again",
  },
  fr: {
    loading: "Chargement…",
    retry: "Réessayer",
  },
});

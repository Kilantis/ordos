import { useId, type ReactElement, type ReactNode } from "react";
import { defineMessages, useMessages } from "../i18n";
import { Button } from "./Button";
import { IconButton } from "./IconButton";
import { Close } from "./icons";
import { useModalDialog, type CloseReason } from "./dialog-element";

export type { CloseReason };

export interface DialogProps {
  open: boolean;
  title: string;
  onClose: (reason: CloseReason) => void;
  /** Return false to keep the dialog open, e.g. to ask about unsaved changes. */
  beforeClose?: (reason: CloseReason) => boolean | Promise<boolean>;
  description?: ReactNode;
  footer?: ReactNode;
  children?: ReactNode;
  closeLabel?: string;
}

export function Dialog({
  open,
  title,
  onClose,
  beforeClose,
  description,
  footer,
  children,
  closeLabel,
}: DialogProps): ReactElement {
  const text = useMessages(messages);
  const dialog = useModalDialog({ open, onClose, beforeClose });
  const titleId = useId();

  return (
    <dialog
      ref={dialog.ref}
      className="ds-dialog"
      aria-labelledby={titleId}
      onClick={dialog.onBackdropClick}
    >
      <div className="ds-dialog__panel">
        <header className="ds-dialog__head">
          <h2 id={titleId}>{title}</h2>
          <IconButton
            label={closeLabel ?? text.close}
            onClick={() => dialog.requestClose("button")}
          >
            <Close />
          </IconButton>
        </header>
        <div className="ds-dialog__body">
          {description !== undefined && (
            <p className="ds-dialog__description">{description}</p>
          )}
          {children}
        </div>
        {footer !== undefined && (
          <footer className="ds-dialog__foot">{footer}</footer>
        )}
      </div>
    </dialog>
  );
}

export interface ConfirmDialogProps {
  open: boolean;
  title: string;
  /** Name the consequence: "Yes" alone is not an answer. */
  description: ReactNode;
  confirmLabel: string;
  cancelLabel?: string;
  tone?: "default" | "danger";
  busy?: boolean;
  onConfirm: () => void;
  onCancel: () => void;
}

export function ConfirmDialog({
  open,
  title,
  description,
  confirmLabel,
  cancelLabel,
  tone = "default",
  busy = false,
  onConfirm,
  onCancel,
}: ConfirmDialogProps): ReactElement {
  const text = useMessages(messages);
  return (
    <Dialog
      open={open}
      title={title}
      description={description}
      onClose={onCancel}
      beforeClose={() => !busy}
      footer={
        <>
          <Button onClick={onCancel} disabled={busy}>
            {cancelLabel ?? text.cancel}
          </Button>
          <Button
            variant={tone === "danger" ? "danger" : "primary"}
            onClick={onConfirm}
            disabled={busy}
          >
            {confirmLabel}
          </Button>
        </>
      }
    />
  );
}

const messages = defineMessages({
  en: {
    close: "Close",
    cancel: "Cancel",
  },
  fr: {
    close: "Fermer",
    cancel: "Annuler",
  },
});

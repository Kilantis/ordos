import {
  useImperativeHandle,
  useId,
  useState,
  type ReactElement,
  type ReactNode,
  type Ref,
} from "react";
import { defineMessages, useMessages } from "../i18n";
import { IconButton } from "./IconButton";
import { ChevronLeft, Close, Expand } from "./icons";
import { useModalDialog, type CloseReason } from "./dialog-element";
import { useMediaQuery } from "./popover-hooks";

export interface FormPanelLabels {
  close: string;
  back: string;
  unsavedChanges: string;
}

export interface FormPanelProps {
  open: boolean;
  title: string;
  /** Called once a close path is allowed to proceed. */
  onClose: (reason: CloseReason) => void;
  /** Guard for every close path: Escape, backdrop, and the close/back button.
   *  Return false, or resolve false, to keep the panel open. Route blockers
   *  belong in the application's router adapter, not here. */
  beforeClose?: (reason: CloseReason) => boolean | Promise<boolean>;
  /** Shows the unsaved-changes marker. Use `beforeClose` to ask the question. */
  dirty?: boolean;
  /** A save is in flight: the panel reports it and the close control waits. */
  busy?: boolean;
  footer?: ReactNode;
  children: ReactNode;
  /** The <dialog> element itself, for an application adapter that needs it. */
  dialogRef?: Ref<HTMLDialogElement>;
  labels?: Partial<FormPanelLabels>;
}

const messages = defineMessages({
  en: {
    close: "Close",
    back: "Back",
    unsavedChanges: "Unsaved changes",
    collapse: "Collapse panel",
    expand: "Expand panel",
  },
  fr: {
    close: "Fermer",
    back: "Retour",
    unsavedChanges: "Modifications non enregistrées",
    collapse: "Réduire le panneau",
    expand: "Agrandir le panneau",
  },
});

export function FormPanel({
  open,
  title,
  onClose,
  beforeClose,
  dirty = false,
  busy = false,
  footer,
  children,
  dialogRef,
  labels,
}: FormPanelProps): ReactElement {
  const [expanded, setExpanded] = useState(false);
  const text = { ...useMessages(messages), ...labels };
  const dialog = useModalDialog({
    open,
    onClose,
    beforeClose: (reason) => !busy && (beforeClose?.(reason) ?? true),
  });
  const mobile = useMediaQuery("(max-width: 640px)");

  useImperativeHandle(dialogRef, () => dialog.ref.current!, [dialog.ref, open]);

  const titleId = useId();

  return (
    <dialog
      ref={dialog.ref}
      className="ds-form-panel"
      aria-labelledby={titleId}
      aria-busy={busy || undefined}
      data-expanded={expanded || undefined}
      data-dirty={dirty || undefined}
      onClick={dialog.onBackdropClick}
    >
      <div className="ds-form-panel__frame">
        <header className="ds-form-panel__head">
          <h2 id={titleId}>{title}</h2>
          {!mobile && (
            <IconButton
              label={expanded ? text.collapse : text.expand}
              aria-pressed={expanded}
              onClick={() => setExpanded(!expanded)}
            >
              <Expand />
            </IconButton>
          )}
          <IconButton
            label={mobile ? text.back : text.close}
            disabled={busy}
            onClick={() => dialog.requestClose("button")}
          >
            {mobile ? <ChevronLeft /> : <Close />}
          </IconButton>
          {dirty && (
            <span className="ds-form-panel__dirty">{text.unsavedChanges}</span>
          )}
        </header>
        <div className="ds-form-panel__body">{children}</div>
        {footer !== undefined && (
          <footer className="ds-form-panel__foot">{footer}</footer>
        )}
      </div>
    </dialog>
  );
}

import {
  useCallback,
  useEffect,
  useRef,
  type MouseEvent as ReactMouseEvent,
  type RefObject,
} from "react";

/** Why a dialog is being closed. Every path goes through the same guard. */
export type CloseReason = "escape" | "backdrop" | "button";

export interface ModalDialog {
  ref: RefObject<HTMLDialogElement | null>;
  /** Run the guard, then close if it allows it. */
  requestClose: (reason: CloseReason) => void;
  /** Close when the press landed on the backdrop rather than the panel. */
  onBackdropClick: (event: ReactMouseEvent<HTMLDialogElement>) => void;
}

interface Options {
  open: boolean;
  onClose: (reason: CloseReason) => void;
  /** Return false to keep the dialog open, e.g. unsaved changes. */
  beforeClose?: (reason: CloseReason) => boolean | Promise<boolean>;
}

/** Drives a native <dialog>: modality, Escape and backdrop presses all route
 *  through one guarded close path, and the browser restores focus to whatever
 *  was focused before it opened. */
export function useModalDialog({
  open,
  onClose,
  beforeClose,
}: Options): ModalDialog {
  const ref = useRef<HTMLDialogElement | null>(null);
  const closing = useRef(false);
  // Changes each time an open dialog closes, so an asynchronous guard that
  // settles after its dialog closed is ignored.
  const session = useRef(0);

  const onCloseRef = useRef(onClose);
  onCloseRef.current = onClose;

  useEffect(() => {
    const element = ref.current;
    if (element === null || !open) return;
    const previous =
      document.activeElement instanceof HTMLElement
        ? document.activeElement
        : null;
    const closed = () => {
      if (!element.open) onCloseRef.current("button");
    };
    element.addEventListener("close", closed);
    if (!element.open) {
      if (typeof element.showModal === "function") element.showModal();
      else element.setAttribute("open", "");
    }
    const field = element.querySelector<HTMLElement>(
      '[autofocus]:not(:disabled), input:not(:disabled):not([type="hidden"]), select:not(:disabled), textarea:not(:disabled), [role="combobox"]:not(:disabled)',
    );
    field?.focus();
    return () => {
      session.current += 1;
      closing.current = false;
      element.removeEventListener("close", closed);
      if (element.open) {
        if (typeof element.close === "function") element.close();
        else element.removeAttribute("open");
      }
      if (previous?.isConnected) previous.focus();
    };
  }, [open]);

  const requestClose = useCallback(
    (reason: CloseReason) => {
      if (closing.current) return;
      const allowed = beforeClose?.(reason) ?? true;
      if (typeof allowed === "boolean") {
        if (allowed) onClose(reason);
        return;
      }
      closing.current = true;
      const requestSession = session.current;
      void allowed.then(
        (ok) => {
          if (requestSession !== session.current) return;
          closing.current = false;
          if (ok && ref.current?.open) onClose(reason);
        },
        () => {
          if (requestSession !== session.current) return;
          closing.current = false;
        },
      );
    },
    [beforeClose, onClose],
  );

  useEffect(() => {
    const element = ref.current;
    if (element === null) return;
    function onCancel(event: Event): void {
      // Escape: never let the browser close the dialog behind the guard's back.
      event.preventDefault();
      requestClose("escape");
    }
    element.addEventListener("cancel", onCancel);
    return () => element.removeEventListener("cancel", onCancel);
  }, [requestClose]);

  const onBackdropClick = useCallback(
    (event: ReactMouseEvent<HTMLDialogElement>) => {
      if (event.target === ref.current) requestClose("backdrop");
    },
    [requestClose],
  );

  return { ref, requestClose, onBackdropClick };
}

import {
  useCallback,
  useEffect,
  useRef,
  useState,
  type KeyboardEvent as ReactKeyboardEvent,
  type MouseEvent as ReactMouseEvent,
  type ReactElement,
  type ReactNode,
} from "react";
import { createPortal } from "react-dom";
import {
  focusableWithin,
  useOutsideClose,
  usePopoverPosition,
  type PopoverAlign,
} from "./popover-hooks";

export interface PopoverTriggerProps {
  ref: (node: HTMLButtonElement | null) => void;
  onClick: (event: ReactMouseEvent<HTMLButtonElement>) => void;
  onKeyDown: (event: ReactKeyboardEvent<HTMLButtonElement>) => void;
  "aria-haspopup": "dialog";
  "aria-expanded": boolean;
  type: "button";
}

export interface PopoverProps {
  /** Accessible name of the popover. Label the trigger in renderTrigger. */
  label: string;
  renderTrigger: (props: PopoverTriggerProps) => ReactNode;
  align?: PopoverAlign;
  children: ReactNode | ((close: () => void) => ReactNode);
  className?: string;
  /** Class of the open surface, for contents wider than the default. */
  surfaceClassName?: string;
}

export function Popover({
  label,
  renderTrigger,
  align = "end",
  children,
  className,
  surfaceClassName,
}: PopoverProps): ReactElement {
  const [open, setOpen] = useState(false);
  const trigger = useRef<HTMLButtonElement | null>(null);
  const surface = useRef<HTMLDivElement | null>(null);
  const focusFirst = useRef(false);

  const position = usePopoverPosition(trigger, surface, open, {
    offset: 4,
    align,
  });

  const close = useCallback((restoreFocus: boolean) => {
    setOpen(false);
    if (restoreFocus) trigger.current?.focus();
  }, []);

  useOutsideClose([trigger, surface], open, () => close(false));

  const visible = open && position !== undefined;
  useEffect(() => {
    if (!visible || surface.current === null) return;
    if (focusFirst.current) {
      focusFirst.current = false;
      const first = focusableWithin(surface.current)[0];
      (first ?? surface.current).focus();
    }
  }, [visible]);

  const triggerProps: PopoverTriggerProps = {
    ref: (node) => {
      trigger.current = node;
    },
    onClick: () => {
      setOpen((wasOpen) => !wasOpen);
    },
    onKeyDown: (event) => {
      if (
        event.key === "Enter" ||
        event.key === " " ||
        event.key === "ArrowDown"
      ) {
        event.preventDefault();
        focusFirst.current = true;
        setOpen(true);
      } else if (event.key === "Escape" && open) {
        close(true);
      }
    },
    "aria-haspopup": "dialog",
    "aria-expanded": open,
    type: "button",
  };

  return (
    <span className={["ds-popover", className].filter(Boolean).join(" ")}>
      {renderTrigger(triggerProps)}
      {open &&
        createPortal(
          <div
            ref={surface}
            role="dialog"
            aria-label={label}
            tabIndex={-1}
            className={["ds-popover__surface", surfaceClassName]
              .filter(Boolean)
              .join(" ")}
            onKeyDown={(event) => {
              if (event.key === "Escape") {
                event.preventDefault();
                event.stopPropagation();
                close(true);
              }
            }}
            style={{
              top: position?.top ?? 0,
              left: position?.left ?? 0,
              maxHeight: position?.maxHeight,
              visibility: position === undefined ? "hidden" : undefined,
            }}
          >
            {typeof children === "function"
              ? children(() => close(true))
              : children}
          </div>,
          trigger.current?.closest("dialog") ?? document.body,
        )}
    </span>
  );
}

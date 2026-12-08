import {
  useContext,
  useEffect,
  useRef,
  useState,
  type KeyboardEvent as ReactKeyboardEvent,
  type PointerEvent as ReactPointerEvent,
  type ReactElement,
  type ReactNode,
  type RefObject,
} from "react";
import { createPortal } from "react-dom";
import { defineMessages, useMessages } from "../i18n";
import { PreviewSlotContext } from "./PreviewSlot";
import { IconButton } from "./IconButton";
import { ChevronUp, ChevronDown, Close, Expand } from "./icons";

export interface PreviewLabels {
  close: string;
  previous: string;
  next: string;
  openFullPage: string;
  resize: string;
}

const messages = defineMessages({
  en: {
    close: "Close preview",
    previous: "Previous",
    next: "Next",
    openFullPage: "Open full page",
    resize: "Resize preview",
  },
  fr: {
    close: "Fermer l'aperçu",
    previous: "Précédent",
    next: "Suivant",
    openFullPage: "Ouvrir en pleine page",
    resize: "Redimensionner l'aperçu",
  },
});

export interface PreviewProps {
  title: ReactNode;
  onClose: () => void;
  /** Only pass these when the application already knows the neighbours; do not
   *  fetch the whole collection to offer them. */
  onPrevious?: () => void;
  onNext?: () => void;
  /** The application's own link or button to the full page. */
  fullPage?: ReactNode;
  /** Used when `fullPage` is not supplied, so the control still works. */
  onOpenFullPage?: () => void;
  /** The same action group the full page uses. */
  actions?: ReactNode;
  defaultWidth?: number;
  minWidth?: number;
  maxWidth?: number;
  onWidthChange?: (width: number) => void;
  children: ReactNode;
  labels?: Partial<PreviewLabels>;
}

const STEP = 16;

export function Preview({
  title,
  onClose,
  onPrevious,
  onNext,
  fullPage,
  onOpenFullPage,
  actions,
  defaultWidth = 280,
  minWidth = 240,
  maxWidth = 720,
  onWidthChange,
  children,
  labels,
}: PreviewProps): ReactElement {
  const slot = useContext(PreviewSlotContext);
  const text = { ...useMessages(messages), ...labels };
  const [requestedWidth, setWidth] = useState(defaultWidth);
  const width = Math.min(maxWidth, Math.max(minWidth, requestedWidth));
  const panel = useRef<HTMLElement | null>(null);
  const drag = useRef<{ pointerId: number; start: number; width: number } | null>(null);

  function resize(next: number): void {
    const clamped = Math.min(maxWidth, Math.max(minWidth, Math.round(next)));
    setWidth(clamped);
    onWidthChange?.(clamped);
  }

  function onPointerDown(event: ReactPointerEvent<HTMLDivElement>): void {
    if (event.button !== 0) return;
    event.preventDefault();
    event.currentTarget.focus();
    event.currentTarget.setPointerCapture(event.pointerId);
    drag.current = { pointerId: event.pointerId, start: event.clientX, width };
  }

  function onKeyDown(event: ReactKeyboardEvent<HTMLDivElement>): void {
    if (event.key === "ArrowLeft") {
      event.preventDefault();
      resize(width + STEP);
    } else if (event.key === "ArrowRight") {
      event.preventDefault();
      resize(width - STEP);
    } else if (event.key === "Home") {
      event.preventDefault();
      resize(maxWidth);
    } else if (event.key === "End") {
      event.preventDefault();
      resize(minWidth);
    }
  }

  const content = (
    <aside
      ref={panel}
      className="ds-preview"
      style={{ width }}
      aria-label={typeof title === "string" ? title : undefined}
    >
      <div
        role="separator"
        aria-orientation="vertical"
        aria-label={text.resize}
        aria-valuenow={width}
        aria-valuemin={minWidth}
        aria-valuemax={maxWidth}
        tabIndex={0}
        className="ds-preview__divider"
        onPointerDown={onPointerDown}
        onPointerMove={(event) => {
          const current = drag.current;
          if (current?.pointerId === event.pointerId) {
            resize(current.width + current.start - event.clientX);
          }
        }}
        onPointerUp={() => { drag.current = null; }}
        onPointerCancel={() => { drag.current = null; }}
        onLostPointerCapture={() => { drag.current = null; }}
        onKeyDown={onKeyDown}
      />
      <header className="ds-preview__head">
        {fullPage ??
          (onOpenFullPage !== undefined && (
            <IconButton label={text.openFullPage} onClick={onOpenFullPage}>
              <Expand />
            </IconButton>
          ))}
        <div className="ds-preview__navigation">
          {actions}
          {(onPrevious !== undefined || onNext !== undefined) && (
            <>
              <IconButton
                label={text.previous}
                onClick={onPrevious}
                disabled={onPrevious === undefined}
              >
                <ChevronUp />
              </IconButton>
              <IconButton
                label={text.next}
                onClick={onNext}
                disabled={onNext === undefined}
              >
                <ChevronDown />
              </IconButton>
            </>
          )}
          <IconButton label={text.close} onClick={onClose}>
            <Close />
          </IconButton>
        </div>
      </header>
      <div className="ds-preview__body">
        <h2 className="ds-preview__title">{title}</h2>
        {children}
      </div>
    </aside>
  );
  // Wait for the shell mount to avoid briefly placing the panel in the list.
  if (slot) return slot.mount ? createPortal(content, slot.mount) : <></>;
  return content;
}

export interface PreviewLayoutProps {
  children: ReactNode;
  ref?: RefObject<HTMLDivElement | null>;
  className?: string;
}

export function PreviewLayout({
  children,
  ref,
  className,
}: PreviewLayoutProps): ReactElement {
  return (
    <div
      ref={ref}
      className={["ds-preview-layout", className].filter(Boolean).join(" ")}
    >
      {children}
    </div>
  );
}

export interface PreviewFitOptions {
  minListWidth?: number;
  minPanelWidth?: number;
}

export function usePreviewFits({
  minListWidth = 360,
  minPanelWidth = 340,
}: PreviewFitOptions = {}): {
  ref: RefObject<HTMLDivElement | null>;
  fits: boolean;
  width: number;
} {
  const slot = useContext(PreviewSlotContext);
  const body = slot?.body;
  const ref = useRef<HTMLDivElement | null>(null);
  const [width, setWidth] = useState(0);
  useEffect(() => {
    const element = body ?? ref.current;
    if (!element) return;
    const measure = () => setWidth(element.clientWidth);
    measure();
    const observer =
      typeof ResizeObserver === "undefined"
        ? undefined
        : new ResizeObserver(measure);
    observer?.observe(element);
    window.addEventListener("resize", measure);
    return () => {
      observer?.disconnect();
      window.removeEventListener("resize", measure);
    };
  }, [body]);
  return { ref, width, fits: width >= minListWidth + minPanelWidth };
}

import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useState,
  type RefObject,
} from "react";

// Positioning and focus plumbing shared by Menu, Picker and DisplayMenu.
// Surfaces are rendered in a portal with fixed coordinates so a table or a
// scrolling panel cannot clip them.

export type PopoverAlign = "start" | "end";

export interface PopoverOptions {
  /** Gap between the anchor and the surface, in pixels. */
  offset?: number;
  /** Which edge of the anchor the surface lines up with when there is room. */
  align?: PopoverAlign;
  /** Give the surface the anchor's width (pickers) instead of its content width. */
  matchWidth?: boolean;
}

export interface PopoverPosition {
  top: number;
  left: number;
  width?: number;
  minWidth: number;
  maxHeight: number;
  placement: "below" | "above";
}

const VIEWPORT_MARGIN = 8;
// A surface keeps room for a few items even when neither side of its anchor
// has it, for example while the anchor is scrolled near an edge. It may then
// extend past the viewport.
const MIN_SURFACE_HEIGHT = 120;

export function usePopoverPosition(
  anchor: RefObject<HTMLElement | null>,
  surface: RefObject<HTMLElement | null>,
  open: boolean,
  { offset = 2, align = "end", matchWidth = false }: PopoverOptions = {},
): PopoverPosition | undefined {
  const [position, setPosition] = useState<PopoverPosition>();

  const measure = useCallback(() => {
    const anchorBox = anchor.current?.getBoundingClientRect();
    if (anchorBox === undefined) return;

    const surfaceBox = surface.current?.getBoundingClientRect();
    const surfaceWidth = matchWidth
      ? anchorBox.width
      : (surfaceBox?.width ?? 0);
    // Compare the whole content with the room on each side, not the box that
    // max-height already constrains: once the viewport grows or the anchor
    // moves, that box can fit the smaller side while the content needs the
    // larger one.
    const element = surface.current;
    const surfaceHeight = Math.max(
      surfaceBox?.height ?? 0,
      element
        ? element.scrollHeight + element.offsetHeight - element.clientHeight
        : 0,
    );

    const below =
      window.innerHeight - anchorBox.bottom - offset - VIEWPORT_MARGIN;
    const above = anchorBox.top - offset - VIEWPORT_MARGIN;
    const placement =
      surfaceHeight > below && above > below ? "above" : "below";

    const left =
      align === "end" ? anchorBox.right - surfaceWidth : anchorBox.left;

    const maxHeight = Math.max(
      MIN_SURFACE_HEIGHT,
      placement === "below" ? below : above,
    );
    const next: PopoverPosition = {
      top:
        placement === "below"
          ? anchorBox.bottom + offset
          : anchorBox.top - offset - Math.min(surfaceHeight, maxHeight),
      left: Math.max(
        VIEWPORT_MARGIN,
        Math.min(left, window.innerWidth - surfaceWidth - VIEWPORT_MARGIN),
      ),
      width: matchWidth ? anchorBox.width : undefined,
      minWidth: anchorBox.width,
      maxHeight,
      placement,
    };
    // An unchanged position keeps its object, so observers do not rerender.
    setPosition((current) =>
      current !== undefined &&
      Object.keys(next).every(
        (key) =>
          current[key as keyof PopoverPosition] ===
          next[key as keyof PopoverPosition],
      )
        ? current
        : next,
    );
  }, [align, anchor, matchWidth, offset, surface]);

  useLayoutEffect(() => {
    if (!open) {
      setPosition(undefined);
      return;
    }
    measure();
  }, [measure, open]);

  useEffect(() => {
    if (!open) return;
    const update = (): void => measure();
    const observer =
      typeof ResizeObserver === "undefined"
        ? undefined
        : new ResizeObserver(update);
    if (anchor.current) observer?.observe(anchor.current);
    if (surface.current) observer?.observe(surface.current);
    window.addEventListener("resize", update);
    window.addEventListener("scroll", update, true);
    return () => {
      observer?.disconnect();
      window.removeEventListener("resize", update);
      window.removeEventListener("scroll", update, true);
    };
  }, [measure, open]);

  return position;
}

/** Close on a pointer press outside every given element. */
export function useOutsideClose(
  elements: RefObject<HTMLElement | null>[],
  open: boolean,
  close: () => void,
): void {
  useEffect(() => {
    if (!open) return;
    function handle(event: PointerEvent): void {
      const target = event.target as Node | null;
      if (target === null) return;
      if (
        elements.some((element) => element.current?.contains(target) === true)
      )
        return;
      close();
    }
    // Capture so a click that also opens something else still closes this one.
    document.addEventListener("pointerdown", handle, true);
    return () => document.removeEventListener("pointerdown", handle, true);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, close, ...elements]);
}

const FOCUSABLE =
  'a[href],button:not(:disabled),input:not(:disabled),select:not(:disabled),textarea:not(:disabled),[tabindex]:not([tabindex="-1"])';

export function focusableWithin(container: HTMLElement): HTMLElement[] {
  return Array.from(container.querySelectorAll<HTMLElement>(FOCUSABLE)).filter(
    (element) =>
      element.closest("[hidden]") === null &&
      element.getAttribute("aria-hidden") !== "true",
  );
}

/** Keep Tab inside `container` while `active`, and restore focus on exit. */
export function useFocusTrap(
  container: RefObject<HTMLElement | null>,
  active: boolean,
): void {
  useEffect(() => {
    if (!active) return;
    const previous = document.activeElement as HTMLElement | null;
    const element = container.current;
    if (element !== null) {
      const first = focusableWithin(element)[0];
      (first ?? element).focus();
    }

    function handle(event: KeyboardEvent): void {
      if (event.key !== "Tab" || element === null) return;
      const focusable = focusableWithin(element);
      if (focusable.length === 0) {
        event.preventDefault();
        return;
      }
      const first = focusable[0];
      const last = focusable[focusable.length - 1];
      if (event.shiftKey && document.activeElement === first) {
        event.preventDefault();
        last.focus();
      } else if (!event.shiftKey && document.activeElement === last) {
        event.preventDefault();
        first.focus();
      }
    }

    document.addEventListener("keydown", handle);
    return () => {
      document.removeEventListener("keydown", handle);
      previous?.focus();
    };
  }, [active, container]);
}

/** True while the viewport is narrow enough to use the mobile layout. */
export function useMediaQuery(query: string): boolean {
  const [matches, setMatches] = useState(() =>
    typeof window === "undefined" ? false : window.matchMedia(query).matches,
  );
  useEffect(() => {
    const media = window.matchMedia(query);
    const update = (): void => setMatches(media.matches);
    update();
    media.addEventListener("change", update);
    return () => media.removeEventListener("change", update);
  }, [query]);
  return matches;
}

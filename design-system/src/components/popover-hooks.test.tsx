import { useRef } from "react";
import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { usePopoverPosition } from "./popover-hooks";

function Positioned() {
  const anchor = useRef<HTMLButtonElement>(null);
  const surface = useRef<HTMLDivElement>(null);
  const position = usePopoverPosition(anchor, surface, true);
  return <>
    <button ref={anchor}>Anchor</button>
    <div ref={surface} data-testid="surface" style={position && {
      top: position.top, left: position.left, maxHeight: position.maxHeight,
    }} />
  </>;
}

afterEach(() => { vi.restoreAllMocks(); vi.unstubAllGlobals(); });

function geometry(height: () => number) {
  vi.stubGlobal("innerHeight", 400);
  vi.stubGlobal("innerWidth", 600);
  vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
    return this.tagName === "BUTTON"
      ? { top: 300, bottom: 330, left: 450, right: 550, width: 100, height: 30 } as DOMRect
      : { width: 200, height: height() } as DOMRect;
  });
  vi.spyOn(HTMLElement.prototype, "scrollHeight", "get").mockImplementation(function (this: HTMLElement) {
    return this.tagName === "BUTTON" ? 30 : height();
  });
}

it("keeps a tall menu above its anchor within the viewport", () => {
  geometry(() => 500);
  render(<Positioned />);
  const surface = screen.getByTestId("surface");
  expect(surface.style.top).toBe("8px");
  expect(surface.style.maxHeight).toBe("290px");
  fireEvent(window, new Event("resize"));
  expect(surface.style.top).toBe("8px");
});

it("repositions when open menu content grows and disconnects its observer", () => {
  let height = 40;
  geometry(() => height);
  let resized!: ResizeObserverCallback;
  const observe = vi.fn();
  const disconnect = vi.fn();
  vi.stubGlobal("ResizeObserver", class {
    constructor(callback: ResizeObserverCallback) { resized = callback; }
    observe = observe;
    disconnect = disconnect;
  });
  const { unmount } = render(<Positioned />);
  expect(screen.getByTestId("surface").style.top).toBe("332px");
  expect(observe).toHaveBeenCalledWith(screen.getByTestId("surface"));
  height = 200;
  act(() => resized([], {} as ResizeObserver));
  expect(screen.getByTestId("surface").style.top).toBe("98px");
  unmount();
  expect(disconnect).toHaveBeenCalledOnce();
});

// A layout whose surface box, like a browser's, is limited by its max-height
// while its scroll height keeps the whole content.
function layout(view: { innerHeight: number; anchorTop: number }, content: number) {
  vi.stubGlobal("innerHeight", view.innerHeight);
  vi.stubGlobal("innerWidth", 600);
  vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
    if (this.tagName === "BUTTON") {
      return { top: view.anchorTop, bottom: view.anchorTop + 20, left: 450, right: 550, width: 100, height: 20 } as DOMRect;
    }
    const limit = Number.parseFloat(this.style.maxHeight);
    return { width: 200, height: Number.isNaN(limit) ? content : Math.min(content, limit) } as DOMRect;
  });
  vi.spyOn(HTMLElement.prototype, "scrollHeight", "get").mockImplementation(function (this: HTMLElement) {
    return this.tagName === "BUTTON" ? 20 : content;
  });
}

it("keeps room for a few items when neither side of the anchor has it", () => {
  layout({ innerHeight: 200, anchorTop: 100 }, 500);
  render(<Positioned />);
  expect(screen.getByTestId("surface").style.maxHeight).toBe("120px");
});

it("places a constrained menu by its whole content after the viewport grows", () => {
  const view = { innerHeight: 600, anchorTop: 400 };
  layout(view, 1000);
  render(<Positioned />);
  const surface = screen.getByTestId("surface");
  expect(surface.style.maxHeight).toBe("390px");
  view.innerHeight = 920;
  view.anchorTop = 500;
  fireEvent(window, new Event("resize"));
  // 390px fit below now, but the 1000px menu still has more room above.
  expect(surface.style.maxHeight).toBe("490px");
  expect(surface.style.top).toBe("8px");
});

it("keeps the same position object when a measurement changes nothing", () => {
  layout({ innerHeight: 600, anchorTop: 100 }, 200);
  const seen = new Set<object>();
  function Recorded() {
    const anchor = useRef<HTMLButtonElement>(null);
    const surface = useRef<HTMLDivElement>(null);
    const position = usePopoverPosition(anchor, surface, true);
    if (position !== undefined) seen.add(position);
    return <>
      <button ref={anchor}>Anchor</button>
      <div ref={surface} />
    </>;
  }
  render(<Recorded />);
  fireEvent(window, new Event("resize"));
  fireEvent(window, new Event("resize"));
  expect(seen.size).toBe(1);
});

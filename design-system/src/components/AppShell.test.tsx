import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { AppShell } from "./AppShell";
import { NavItem, NavSection, Navigation } from "./Navigation";

function useViewport(mobile: boolean): void {
  window.matchMedia = ((query: string) =>
    ({
      matches: mobile && query.includes("max-width: 640px"),
      media: query,
      addEventListener: () => undefined,
      removeEventListener: () => undefined,
      dispatchEvent: () => false,
    }) as unknown as MediaQueryList) as typeof window.matchMedia;
}

function shell(): React.ReactElement {
  return (
    <AppShell
      version="ordos 0.3.0"
      navigation={
        <Navigation>
          <NavSection label="Dashboard" defaultOpen>
            <NavItem label="Runs" href="#runs" selected />
          </NavSection>
        </Navigation>
      }
    >
      page
    </AppShell>
  );
}

afterEach(() => {
  vi.restoreAllMocks();
  useViewport(false);
});

describe("AppShell", () => {
  it("shows a sidebar on desktop and no navigation button", () => {
    useViewport(false);
    render(shell());

    expect(
      screen.getByRole("complementary", { name: "Navigation" }),
    ).toBeTruthy();
    expect(
      screen.queryByRole("button", { name: "Open navigation" }),
    ).toBeNull();
    expect(screen.getByText("ordos 0.3.0")).toBeTruthy();
  });

  it("collapses the sidebar to the rail and back", () => {
    useViewport(false);
    const { container } = render(shell());

    fireEvent.click(
      screen.getByRole("button", { name: "Collapse navigation" }),
    );
    expect(
      container.querySelector(".ds-app")?.getAttribute("data-collapsed"),
    ).toBe("true");

    fireEvent.click(screen.getByRole("button", { name: "Expand navigation" }));
    expect(
      container.querySelector(".ds-app")?.getAttribute("data-collapsed"),
    ).toBeNull();
  });

  it("opens an off-canvas menu on mobile and restores focus when it closes", () => {
    useViewport(true);
    render(shell());

    const open = screen.getByRole("button", { name: "Open navigation" });
    open.focus();
    fireEvent.click(open);

    const drawer = screen.getByRole("dialog", { name: "Navigation" });
    expect(drawer).toBeTruthy();
    expect(drawer.contains(document.activeElement)).toBe(true);

    fireEvent.keyDown(document, { key: "Escape" });
    expect(screen.queryByRole("dialog", { name: "Navigation" })).toBeNull();
    expect(document.activeElement).toBe(open);
  });

  it("closes the mobile menu after a navigation", () => {
    useViewport(true);
    render(shell());

    fireEvent.click(screen.getByRole("button", { name: "Open navigation" }));
    fireEvent.click(screen.getByRole("link", { name: "Runs" }));

    expect(screen.queryByRole("dialog", { name: "Navigation" })).toBeNull();
  });

  it("renders the action bar container before the page supplies actions", () => {
    useViewport(false);
    const { container, rerender } = render(shell());
    expect(container.querySelector(".ds-app__actions")).toBeTruthy();

    rerender(
      <AppShell actions={<button type="button">New run</button>}>
        page
      </AppShell>,
    );
    expect(container.querySelector(".ds-app__actions")?.textContent).toBe(
      "New run",
    );
  });
});

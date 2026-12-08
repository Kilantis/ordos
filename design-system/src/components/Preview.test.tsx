import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { Preview, PreviewLayout, usePreviewFits } from "./Preview";
import { AppShell } from "./AppShell";

describe("Preview", () => {
  it("ends pointer resizing when the browser cancels the gesture", () => {
    const changed = vi.fn();
    render(<Preview title="Preview" onClose={() => {}} onWidthChange={changed}>Content</Preview>);
    const divider = screen.getByRole("separator");
    fireEvent.pointerDown(divider, { button: 0, pointerId: 1, clientX: 300 });
    fireEvent.pointerMove(divider, { pointerId: 1, clientX: 280 });
    expect(changed).toHaveBeenLastCalledWith(300);
    changed.mockClear();
    fireEvent.pointerCancel(divider, { pointerId: 1 });
    fireEvent.pointerMove(divider, { pointerId: 1, clientX: 260 });
    expect(changed).not.toHaveBeenCalled();
  });
  it("resizes from the keyboard and reports its width", () => {
    const onWidthChange = vi.fn();
    render(
      <Preview
        title="Build atlas"
        onClose={() => undefined}
        defaultWidth={400}
        onWidthChange={onWidthChange}
      >
        content
      </Preview>,
    );

    const divider = screen.getByRole("separator", { name: "Resize preview" });
    expect(divider.getAttribute("aria-valuenow")).toBe("400");

    fireEvent.keyDown(divider, { key: "ArrowLeft" });
    expect(onWidthChange).toHaveBeenLastCalledWith(416);

    fireEvent.keyDown(divider, { key: "End" });
    expect(onWidthChange).toHaveBeenLastCalledWith(240);

    fireEvent.keyDown(divider, { key: "Home" });
    expect(onWidthChange).toHaveBeenLastCalledWith(720);
  });

  it("offers previous and next only when the caller knows them", () => {
    const { rerender } = render(
      <Preview title="Build atlas" onClose={() => undefined}>
        content
      </Preview>,
    );
    expect(screen.queryByRole("button", { name: "Next" })).toBeNull();

    rerender(
      <Preview
        title="Build atlas"
        onClose={() => undefined}
        onNext={() => undefined}
      >
        content
      </Preview>,
    );
    expect(screen.getByRole("button", { name: "Next" })).toBeTruthy();
  });

  it("mounts beside page actions and measures the whole shell body", () => {
    let bodyWidth = 1000;
    const width = vi
      .spyOn(HTMLElement.prototype, "clientWidth", "get")
      .mockImplementation(function (this: HTMLElement) {
        return this.classList.contains("ds-app__body")
          ? bodyWidth
          : 420;
      });
    function Collection() {
      const fit = usePreviewFits();
      return (
        <PreviewLayout ref={fit.ref}>
          <div data-testid="fit">
            {fit.width}:{String(fit.fits)}
          </div>
          <Preview title="Selected run" onClose={() => undefined}>
            Details
          </Preview>
        </PreviewLayout>
      );
    }
    try {
      const { unmount } = render(
        <AppShell actions={<button>New run</button>} version="test">
          <Collection />
        </AppShell>,
      );
      const preview = screen.getByRole("complementary", {
        name: "Selected run",
      });
      expect(preview.parentElement?.className).toBe("ds-app__preview-slot");
      expect(screen.getByRole("main").contains(preview)).toBe(false);
      expect(
        screen
          .getByRole("button", { name: "New run" })
          .closest(".ds-app__page"),
      ).not.toBeNull();
      expect(screen.getByTestId("fit").textContent).toBe("1000:true");
      bodyWidth = 699;
      fireEvent(window, new Event("resize"));
      expect(screen.getByTestId("fit").textContent).toBe("699:false");
      bodyWidth = 700;
      fireEvent(window, new Event("resize"));
      expect(screen.getByTestId("fit").textContent).toBe("700:true");
      unmount();
      expect(document.querySelector(".ds-preview")).toBeNull();
    } finally {
      width.mockRestore();
    }
  });
});

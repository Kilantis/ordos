import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { Pagination, usePageCursor } from "./pagination";

afterEach(cleanup);
function Example({ filter, next }: { filter: string; next?: string }) {
  const position = usePageCursor(filter);
  return (
    <>
      <output>{position.cursor ?? "first"}</output>
      <Pagination position={position} next={next} />
    </>
  );
}
test("navigation uses server cursors and resets when filters change", () => {
  const view = render(<Example filter="all" next="opaque-a" />);
  expect(
    screen
      .getByRole("button", { name: "Previous page" })
      .hasAttribute("disabled"),
  ).toBe(true);
  fireEvent.click(screen.getByRole("button", { name: "Next page" }));
  expect(screen.getByRole("status").textContent).toBe("opaque-a");
  view.rerender(<Example filter="all" next="opaque-b" />);
  fireEvent.click(screen.getByRole("button", { name: "Next page" }));
  expect(screen.getByRole("status").textContent).toBe("opaque-b");
  fireEvent.click(screen.getByRole("button", { name: "Previous page" }));
  expect(screen.getByRole("status").textContent).toBe("opaque-a");
  view.rerender(<Example filter="failed" />);
  expect(screen.getByRole("status").textContent).toBe("first");
  view.rerender(<Example filter="all" />);
  expect(screen.getByRole("status").textContent).toBe("first");
});

test("changing the page size resets to page 1", () => {
  const view = render(<Example filter="all" next="opaque-a" />);
  fireEvent.click(screen.getByRole("button", { name: "Next page" }));
  expect(screen.getByRole("status").textContent).toBe("opaque-a");
  fireEvent.change(screen.getByRole("combobox"), { target: { value: "100" } });
  expect(screen.getByRole("status").textContent).toBe("first");
  expect((screen.getByRole("combobox") as HTMLSelectElement).value).toBe("100");
  view.rerender(<Example filter="all" next="opaque-a" />);
});

test("a single page of results still offers the page-size choice, with Next disabled", () => {
  const view = render(<Example filter="all" />);
  expect(
    screen.getByRole("button", { name: "Next page" }).hasAttribute("disabled"),
    "nothing to page to yet",
  ).toBe(true);
  view.rerender(<Example filter="all" next="opaque-a" />);
  expect(screen.getByRole("navigation", { name: "Pagination" })).toBeDefined();
  fireEvent.click(screen.getByRole("button", { name: "Next page" }));
  view.rerender(<Example filter="all" />);
  expect(
    screen.getByRole("button", { name: "Next page" }).hasAttribute("disabled"),
  ).toBe(true);
  fireEvent.click(screen.getByRole("button", { name: "Previous page" }));
  expect(screen.getByRole("status").textContent).toBe("first");
});

test("a list with a persistence key restores its cursor on return", () => {
  function Persistent() {
    const position = usePageCursor("running", 50, "run-return-test");
    return (
      <>
        <output>{position.cursor ?? "first"}</output>
        <Pagination position={position} next="server-cursor" />
      </>
    );
  }
  const first = render(<Persistent />);
  fireEvent.click(screen.getByRole("button", { name: "Next page" }));
  first.unmount();
  render(<Persistent />);
  expect(screen.getByRole("status").textContent).toBe("server-cursor");
});

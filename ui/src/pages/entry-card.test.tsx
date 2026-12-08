import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { EntryCard } from "./entry-card";

afterEach(cleanup);

test("clicking the action menu background does not open the entry", () => {
  const open = vi.fn();
  render(
    <EntryCard
      titleLink={<a href="#entry">Entry title</a>}
      meta={["Entry details"]}
      onOpen={open}
      actions={[{ key: "exclude", label: "Exclude", onSelect: vi.fn() }]}
    />,
  );
  fireEvent.click(screen.getByRole("button", { name: "Actions" }));
  fireEvent.click(screen.getByRole("menu"));
  expect(open).not.toHaveBeenCalled();
  fireEvent.click(screen.getByText("Entry details"));
  expect(open).toHaveBeenCalledOnce();
});

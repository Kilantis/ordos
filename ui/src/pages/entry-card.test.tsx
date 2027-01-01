import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { EntryCard, previewText } from "./entry-card";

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

test("a preview reads as one line of prose", () => {
  expect(
    previewText(
      "---\ntitle: Routing\n---\n# Routing\n\n- Use the [proxy](https://example.test/proxy) and `curl`.\n1. **Never** a direct route.",
    ),
  ).toBe("Routing Use the proxy and curl. Never a direct route.");
});

test("a long preview stops on a word and says it continues", () => {
  expect(previewText("one two three four", 12)).toBe("one two…");
});

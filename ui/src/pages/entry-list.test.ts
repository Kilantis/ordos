import { expect, test } from "vitest";
import {
  applyEntryTags,
  entryFields,
  entryTags,
  messages,
  readEntryListSearch,
} from "./entry-list";

test("a list URL keeps the filters its collection has", () => {
  const search = {
    q: "proxy",
    mode: "hybrid",
    state: "excluded",
    source: "wiki",
    element: "ticket/A-1",
    view: "elements",
    elementState: "unknown",
    orderBy: "updated",
  };
  expect(readEntryListSearch("memory", search)).toEqual({
    q: "proxy",
    state: "excluded",
    element: "ticket/A-1",
    view: "elements",
    orderBy: "updated",
  });
  expect(readEntryListSearch("knowledge", search)).toEqual({
    q: "proxy",
    state: "excluded",
    source: "wiki",
    orderBy: "updated",
  });
  expect(readEntryListSearch("memory", { element: "ticket" }).element).toBe(
    undefined,
  );
});

test("the search mode is the field of its tag, and the last tag of a field wins", () => {
  const search = {
    element: "ticket/A-1",
    q: "proxy",
    mode: "text",
    state: "active",
  } as const;
  expect(entryTags(search)).toEqual([
    { field: "text", value: "proxy" },
    { field: "state", value: "active" },
  ]);
  expect(
    applyEntryTags(search, [
      ...entryTags(search),
      { field: "hybrid", value: "firewall" },
      { field: "state", value: "hidden" },
    ]),
  ).toEqual({
    element: "ticket/A-1",
    q: "firewall",
    state: "hidden",
  });
});

test("only an element's changes can be deletions of a global memory", () => {
  const states = (element?: string) =>
    entryFields({ collection: "memory", element }, messages.en)
      .find((field) => field.key === "state")
      ?.options?.map((option) => option.value);
  expect(states()).toEqual(["active", "excluded", "deleted"]);
  expect(states("ticket/A-1")).toContain("hidden");
});

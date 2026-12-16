import { expect, test } from "vitest";
import {
  applyKnowledgeTags,
  knowledgeTags,
  previewText,
  scopeLabel,
} from "./knowledge";

test("a preview reads as one line of prose", () => {
  expect(
    previewText("# Routing\n\nRoute **outbound** calls through the proxy.\n"),
  ).toBe("Routing Route outbound calls through the proxy.");
  expect(previewText("---\ntitle: Routing\n---\nThe rule.\n")).toBe(
    "The rule.",
  );
  expect(previewText("- first\n- second\n")).toBe("first second");
  expect(
    previewText(
      "See [the guide](https://example.com) and ![diagram](https://example.com/image.png).",
    ),
  ).toBe("See the guide and diagram.");
  expect(previewText("keep_the_identifier")).toBe("keep_the_identifier");
});

test("a long preview stops on a word and says it continues", () => {
  const preview = previewText("sentence ".repeat(200));
  expect(preview.endsWith("…")).toBe(true);
  expect(preview.length).toBeLessThanOrEqual(801);
  expect(preview).not.toContain("sente…");
});

test("entry scopes distinguish project and element", () => {
  expect(scopeLabel({ kind: "project" })).toBe("Project");
  expect(scopeLabel({ kind: "element", type: "intent", id: "42" })).toBe(
    "intent 42",
  );
});

test("search prefixes replace the previous mode and preserve location filters", () => {
  const filters = {
    scope: "element" as const,
    elementType: "intent",
    elementId: "42",
    q: "proxy",
    mode: "hybrid" as const,
  };
  const next = applyKnowledgeTags(filters, [
    ...knowledgeTags(filters),
    { field: "text", value: "timeout" },
    { field: "language", value: "en" },
  ]);
  expect(next).toMatchObject({
    scope: "element",
    elementType: "intent",
    elementId: "42",
    q: "timeout",
    mode: "text",
    language: "en",
  });
  expect(knowledgeTags(next)).toEqual([
    { field: "text", value: "timeout" },
    { field: "language", value: "en" },
  ]);
  expect(applyKnowledgeTags(next, [])).toMatchObject({
    q: undefined,
    mode: undefined,
    language: undefined,
    elementId: "42",
  });
});

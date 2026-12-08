import { expect, test } from "vitest";
import {
  checkMetadata,
  readVersionParam,
  versionChoice,
  versionLabel,
} from "./definitions-versions";

test("the address names a draft, a version number or the current published version", () => {
  expect(readVersionParam("published")).toBe("published");
  expect(readVersionParam(12)).toBe(12);
  expect(readVersionParam("12")).toBe(12);
  for (const value of [0, -1, 1.5, "0", "v12", "", undefined, null])
    expect(readVersionParam(value), String(value)).toBeUndefined();
  expect(versionChoice(undefined)).toBe("current");
  expect(versionChoice("published")).toBe("current");
  expect(versionChoice(7)).toBe(7);
  expect(versionChoice({ draft: "d1" })).toBe("draft");
});

test("version labels are short and mark the current version", () => {
  const version = {
    version: 12,
    publishedAt: new Date().toISOString(),
    author: "operator",
    metadata: {},
  };
  expect(versionLabel(version, false)).toBe("v12");
  expect(versionLabel(version, true)).toBe("v12 · current");
});

test("metadata follows the server's rules and ignores empty rows", () => {
  const checked = checkMetadata([
    { key: "ticket", value: "FAC-12" },
    { key: " git.commit ", value: "4f2a9c1" },
    { key: "", value: "" },
    { key: "9-release_train", value: "é".repeat(256) },
  ]);
  expect(checked.metadata).toEqual({
    ticket: "FAC-12",
    "git.commit": "4f2a9c1",
    "9-release_train": "é".repeat(256),
  });
  expect(checked.problems.every((found) => !found.key && !found.value)).toBe(
    true,
  );
  expect(checked.tooMany).toBe(false);
});

test("metadata problems are reported on the row and field concerned", () => {
  const { problems, metadata } = checkMetadata([
    { key: "Ticket", value: "FAC-12" },
    { key: ".hidden", value: "x" },
    { key: "a".repeat(65), value: "x" },
    { key: "ticket", value: "" },
    { key: "", value: "orphan" },
    { key: "ticket", value: "again" },
    { key: "note", value: "é".repeat(257) },
    { key: "line", value: "two\nlines" },
    { key: "tab", value: "a\tb" },
    { key: "c1", value: "next\u0085line" },
  ]);
  expect(problems).toEqual([
    { key: "keyFormat" },
    { key: "keyFormat" },
    { key: "keyFormat" },
    { value: "valueRequired" },
    { key: "keyRequired" },
    { key: "keyRepeated" },
    { value: "valueTooLong" },
    { value: "valueControl" },
    { value: "valueControl" },
    { value: "valueControl" },
  ]);
  expect(Object.keys(metadata)).not.toContain("Ticket");
});

test("more than 32 entries are refused", () => {
  const rows = Array.from({ length: 33 }, (_, at) => ({
    key: `key-${at}`,
    value: "x",
  }));
  expect(checkMetadata(rows).tooMany).toBe(true);
  expect(checkMetadata(rows.slice(0, 32)).tooMany).toBe(false);
});

import { expect, test } from "vitest";
import { lineDiff, maxDiffEdits } from "./text-diff";

test("identical text is all context", () => {
  const lines = lineDiff("a\nb\nc", "a\nb\nc");
  expect(lines).toEqual([
    { type: "context", text: "a" },
    { type: "context", text: "b" },
    { type: "context", text: "c" },
  ]);
});

test("a changed line reports a matching remove and add, keeping context around it", () => {
  const lines = lineDiff("one\ntwo\nthree", "one\nTWO\nthree");
  expect(lines).toEqual([
    { type: "context", text: "one" },
    { type: "remove", text: "two" },
    { type: "add", text: "TWO" },
    { type: "context", text: "three" },
  ]);
});

test("an empty before is a full addition", () => {
  const lines = lineDiff("", "one\ntwo");
  expect(lines).toEqual([
    { type: "add", text: "one" },
    { type: "add", text: "two" },
  ]);
});

test("an empty after is a full removal", () => {
  const lines = lineDiff("one\ntwo", "");
  expect(lines).toEqual([
    { type: "remove", text: "one" },
    { type: "remove", text: "two" },
  ]);
});

test("lines beyond the cap are refused rather than diffed", () => {
  const big = Array.from(
    { length: maxDiffEdits + 1 },
    (_, i) => `line ${i}`,
  ).join("\n");
  expect(lineDiff(big, "short")).toBeUndefined();
  expect(lineDiff("short", big)).toBeUndefined();
});

test("a small change in a long text is diffed", () => {
  const long = (changed: string) =>
    Array.from({ length: 2 * maxDiffEdits }, (_, i) =>
      i === maxDiffEdits ? changed : `line ${i}`,
    ).join("\n");
  const lines = lineDiff(long("before"), long("after"));
  expect(lines).toHaveLength(2 * maxDiffEdits + 1);
  expect(lines?.filter((line) => line.type !== "context")).toEqual([
    { type: "remove", text: "before" },
    { type: "add", text: "after" },
  ]);
  expect(lines?.[maxDiffEdits - 1]).toEqual({
    type: "context",
    text: `line ${maxDiffEdits - 1}`,
  });
  expect(lines?.at(-1)).toEqual({
    type: "context",
    text: `line ${2 * maxDiffEdits - 1}`,
  });
});

test("appending lines keeps the original lines as context", () => {
  const lines = lineDiff("a\nb", "a\nb\nc\nd");
  expect(lines).toEqual([
    { type: "context", text: "a" },
    { type: "context", text: "b" },
    { type: "add", text: "c" },
    { type: "add", text: "d" },
  ]);
});

test("changes scattered through a long text are each found", () => {
  const before = Array.from({ length: 4200 }, (_, i) => `line ${i}`);
  const after = before.map((line, i) =>
    i % 180 === 7 ? `${line} changed` : line,
  );
  const lines = lineDiff(before.join("\n"), after.join("\n"));
  const changes = lines?.filter((line) => line.type !== "context") ?? [];
  expect(changes).toHaveLength(2 * 24);
  expect(
    lines?.filter((line) => line.type !== "add").map((line) => line.text),
  ).toEqual(before);
  expect(
    lines?.filter((line) => line.type !== "remove").map((line) => line.text),
  ).toEqual(after);
});

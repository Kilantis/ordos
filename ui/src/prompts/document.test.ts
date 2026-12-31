import { expect, test } from "vitest";
import { documentSections } from "./document";

test("the outline preserves sections and ignores headings in fenced examples", () => {
  const body =
    "Introduction\n# Mission\nDo this.\n```sh\n# shell comment\n```\n# Output\nA report.\n";
  const sections = documentSections(body);
  expect(sections.map((one) => one.title)).toEqual([
    "Introduction",
    "Mission",
    "Output",
  ]);
  expect(sections.map((one) => body.slice(one.start, one.end)).join("")).toBe(
    body,
  );
});


test("fence-like code with trailing text does not end a code block", () => {
  const body = "# Task\n~~~text\n~~~ still code\n# Not a section\n~~~\n# Output\nDone.";
  const sections = documentSections(body);
  expect(sections.map((section) => section.title)).toEqual(["Task", "Output"]);
  expect(sections.map((section) => body.slice(section.start, section.end)).join("")).toBe(body);
});

test("Windows line endings keep the original section offsets", () => {
  const body = "# Task\r\n~~~\r\n# Sample\r\n~~~\r\n# Result\r\nOK";
  const sections = documentSections(body);
  expect(sections.map(({ title }) => title)).toEqual(["Task", "Result"]);
  expect(body.slice(sections[1].start)).toBe("# Result\r\nOK");
});

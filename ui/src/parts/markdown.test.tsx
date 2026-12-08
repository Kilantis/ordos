import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { EntryLink, EntryMarkdown } from "./markdown";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

test("entry Markdown renders structure without active HTML or image requests", () => {
  const fetch = vi.fn();
  vi.stubGlobal("fetch", fetch);
  const view = render(
    <EntryMarkdown>
      {
        "# Network\n\n<script>alert(1)</script>\n\n![Diagram](https://example.test/image.png)\n\n[Bad](javascript:alert)\n\n```html\n<img onerror=alert(1)>\n```"
      }
    </EntryMarkdown>,
  );
  expect(screen.getByRole("heading", { name: "Network" })).toBeTruthy();
  expect(view.container.querySelector("script,img,iframe")).toBeNull();
  expect(view.container.querySelector("code")?.textContent).toContain(
    "<img onerror=alert(1)>",
  );
  expect(
    screen.getByRole("link", { name: "Diagram" }).getAttribute("href"),
  ).toBe("https://example.test/image.png");
  expect(screen.getByText("Bad").tagName).toBe("SPAN");
  expect(fetch).not.toHaveBeenCalled();
});

test("untrusted provenance only links absolute HTTP addresses", () => {
  render(
    <>
      <EntryLink href="data:text/html,hello">Data</EntryLink>
      <EntryLink href="/api/v1/auth/session">Relative</EntryLink>
      <EntryLink href="https://example.test/doc">Source</EntryLink>
    </>,
  );
  expect(screen.queryAllByRole("link")).toHaveLength(1);
  expect(screen.getByRole("link", { name: "Source" }).getAttribute("rel")).toBe(
    "noreferrer noopener",
  );
});

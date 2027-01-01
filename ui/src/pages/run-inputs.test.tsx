import { afterEach, expect, test, vi } from "vitest";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { withRouter } from "../testing/router";
import { RunInputs, RunOutputs, RunScratch } from "./run-inputs";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});
HTMLDialogElement.prototype.showModal ??= function () {
  this.open = true;
};

const at = "2026-01-01T00:00:00Z";

function draw(element: React.ReactElement, items: object[], nextPageToken?: string) {
  const fetch = vi.fn(async (url: string) =>
    /\/files\//.test(url)
      ? new Response("the report")
      : Response.json({ items, nextPageToken }),
  );
  vi.stubGlobal("fetch", fetch);
  render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      {withRouter(element)}
    </QueryClientProvider>,
  );
  return fetch;
}

test("an input shows where it comes from, its content and its files", async () => {
  const fetch = draw(<RunInputs run="r" active={false} />, [
    {
      id: "0",
      name: "comment.added",
      at,
      origin: { kind: "hook" },
      data: { author: "Ada" },
      files: [
        { id: "f", key: "payload", etag: "p", kind: "file", size: 10, mode: 420, revision: 1, updatedAt: at },
      ],
    },
  ]);
  const item = await screen.findByRole("article", { name: "comment.added" });
  within(item).getByText("hook");
  fireEvent.click(within(item).getByRole("button", { name: "Content" }));
  within(item).getByText(/"author": "Ada"/);
  fireEvent.click(within(item).getByRole("button", { name: "payload" }));
  await screen.findByText("the report");
  expect(fetch.mock.calls.at(-1)?.[0]).toContain("/runs/r/input/0/files/");
});

test("an output names its job, and says when no step reads it", async () => {
  const output = {
    at,
    origin: { kind: "output", step: "check", job: "review", jobRun: "job-1" },
    files: [],
  };
  draw(<RunOutputs run="r" active={false} />, [
    { ...output, id: "1", name: "findings", state: "available" },
    { ...output, id: "2", name: "draft", state: "unretained", data: "text" },
    { ...output, id: "3", name: "old", state: "removed", removed: true },
  ]);
  const kept = await screen.findByRole("article", { name: "findings" });
  expect(
    within(kept).getByRole("link", { name: "check / review" }).getAttribute("href"),
  ).toBe("/runs/r/attempts/job-1");
  expect(within(kept).queryByText("Available")).toBeNull();
  within(screen.getByRole("article", { name: "draft" })).getByText(
    "Not retained",
  );
  within(screen.getByRole("article", { name: "old" })).getByText("Deleted");
});

test("an input says that the lifecycle deleted its content", async () => {
  draw(<RunInputs run="r" active={false} />, [
    { id: "1", name: "plan", at, origin: { kind: "output" }, files: [], removed: true },
  ]);
  const item = await screen.findByRole("article", { name: "plan" });
  within(item).getByText("Deleted");
});

test("the temporary files of a run are listed while it keeps them", async () => {
  const fetch = draw(<RunScratch run="r" active={false} />, [
    { id: "f", key: "state.json", etag: "p", kind: "file", size: 10, mode: 420, revision: 1, updatedAt: at },
  ]);
  const section = await screen.findByRole("region", {
    name: "Temporary files",
  });
  await within(section).findByRole("button", { name: "state.json" });
  expect(fetch.mock.calls[0][0]).toContain("/runs/r/scratch?");

  cleanup();
  const none = draw(<RunScratch run="r" active={false} />, []);
  await vi.waitFor(() => expect(none).toHaveBeenCalled());
  await vi.waitFor(() =>
    expect(screen.queryByText("Temporary files")).toBeNull(),
  );
});

test("a run without outputs says so", async () => {
  draw(<RunOutputs run="r" active={false} />, []);
  await screen.findByText("No job added an output.");
});

test("an operator can open older scratch files beyond the first page", async () => {
  const file = { id: "f", key: "recent", etag: "p", kind: "file", size: 10, mode: 420, revision: 1, updatedAt: at };
  const fetch = draw(<RunScratch run="r" active={false} />, [file], "older");
  const next = await screen.findByRole("button", { name: "Next page" });
  fetch.mockResolvedValueOnce(Response.json({ items: [{ ...file, key: "earlier" }] }));
  fireEvent.click(next);
  await screen.findByRole("button", { name: "earlier" });
  expect(fetch.mock.calls.at(-1)?.[0]).toContain("pageToken=older");
});

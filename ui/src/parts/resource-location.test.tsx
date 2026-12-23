import { afterEach, expect, test, vi } from "vitest";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { ResourceLocation } from "./resource-location";
import type { ObjectLocation } from "../api/objects";
vi.mock("@tanstack/react-router", () => ({
  Link: ({
    to,
    search,
    children,
  }: {
    to: string;
    search: Record<string, string>;
    children: React.ReactNode;
  }) => (
    <a
      href={
        to +
        "?" +
        new URLSearchParams(
          Object.entries(search).filter(([, v]) => v !== undefined),
        )
      }
    >
      {children}
    </a>
  ),
}));
const access = vi.hoisted(() => ({ denied: [] as string[] }));
vi.mock("../shell/permissions", () => ({
  useAllowed:
    () =>
    (...operations: string[]) =>
      operations.every((one) => !access.denied.includes(one)),
}));
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  access.denied = [];
});
function page(
  value: ObjectLocation,
  resource: "objects" | "memories" = "objects",
) {
  const onChange = vi.fn();
  render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      <ResourceLocation resource={resource} value={value} onChange={onChange} />
    </QueryClientProvider>,
  );
  return onChange;
}
test("owner picker follows element cursors and preserves direct identities absent from runs", async () => {
  const fetch = vi.fn((url: string) =>
    Promise.resolve(
      Response.json(
        url.includes("/definitions/workflows")
          ? { items: [] }
          : url.includes("cursor=second")
            ? { items: [{ type: "issue", id: "later", runs: 2 }] }
            : {
                items: [{ type: "issue", id: "first", runs: 1 }],
                next: "second",
              },
      ),
    ),
  );
  vi.stubGlobal("fetch", fetch);
  const change = page({ scope: "element" });
  await screen.findByRole("button", { name: /issue\/first/ });
  fireEvent.click(screen.getByRole("button", { name: "Next page" }));
  fireEvent.click(await screen.findByRole("button", { name: /issue\/later/ }));
  expect(change).toHaveBeenLastCalledWith({
    scope: "element",
    elementType: "issue",
    elementId: "later",
  });
  fireEvent.click(screen.getByText("Enter an ID"));
  fireEvent.change(screen.getByLabelText("Element type"), {
    target: { value: "repository" },
  });
  fireEvent.change(screen.getByLabelText("Element ID"), {
    target: { value: "without/runs" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Open location" }));
  expect(change).toHaveBeenLastCalledWith({
    scope: "element",
    elementType: "repository",
    elementId: "without/runs",
  });
  fireEvent.change(screen.getByLabelText("Find an element"), {
    target: { value: "new" },
  });
  await waitFor(() =>
    expect(fetch.mock.calls.at(-1)?.[0]).toContain("search=new"),
  );
  expect(fetch.mock.calls.at(-1)?.[0]).not.toContain("cursor=");
});
test("cross-scope browsing clears the selected identity", () => {
  const change = page(
    { scope: "element", elementType: "issue", elementId: "123" },
    "memories",
  );
  fireEvent.click(screen.getByRole("combobox", { name: "Scope" }));
  fireEvent.click(screen.getByRole("option", { name: "All scopes" }));
  expect(change).toHaveBeenCalledWith({ scope: undefined });
});
test("run owner browsing follows run pagination and preserves a direct identity", async () => {
  const fetch = vi.fn((url: string) =>
    Promise.resolve(
      Response.json(
        url.includes("cursor=second")
          ? { runs: [{ id: "r2", workflow: "review", state: "succeeded" }] }
          : {
              runs: [{ id: "r1", workflow: "review", state: "running" }],
              next: "second",
            },
      ),
    ),
  );
  vi.stubGlobal("fetch", fetch);
  const change = page({ scope: "run" });
  await screen.findByRole("button", { name: /r1/ });
  fireEvent.click(screen.getByRole("button", { name: "Next page" }));
  fireEvent.click(await screen.findByRole("button", { name: /r2/ }));
  expect(change).toHaveBeenCalledWith({ scope: "run", runId: "r2" });
  cleanup();
  const direct = page({ scope: "run" });
  fireEvent.click(screen.getByText("Enter an ID"));
  fireEvent.change(screen.getByLabelText("Run ID"), {
    target: { value: "run-9" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Open location" }));
  expect(direct).toHaveBeenCalledWith({ scope: "run", runId: "run-9" });
});
test("element owners are browsed with the element listing, without the run listing", async () => {
  access.denied = ["list-runs"];
  vi.stubGlobal(
    "fetch",
    vi.fn((url: string) =>
      Promise.resolve(
        Response.json(
          url.includes("/definitions/workflows")
            ? { items: [] }
            : { items: [{ type: "issue", id: "first", runs: 1 }] },
        ),
      ),
    ),
  );
  page({ scope: "element" });
  await screen.findByRole("button", { name: /issue\/first/ });
  cleanup();
  access.denied = ["query-elements"];
  page({ scope: "element" });
  expect(screen.queryByRole("button", { name: /issue\/first/ })).toBeNull();
  expect(screen.getByText(/Browsing is unavailable/)).toBeTruthy();
});

test("run and workflow scopes are offered for objects only", () => {
  page({ scope: "project" }, "memories");
  fireEvent.click(screen.getByRole("combobox", { name: "Scope" }));
  expect(
    screen.getAllByRole("option").map((option) => option.textContent),
  ).toEqual(["All scopes", "Project", "Element"]);
  cleanup();
  page({ scope: "project" });
  fireEvent.click(screen.getByRole("combobox", { name: "Scope" }));
  expect(
    screen.getAllByRole("option").map((option) => option.textContent),
  ).toEqual(["Project", "Assets", "Element", "Run", "Workflow"]);
});

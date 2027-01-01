import { afterEach, beforeEach, expect, test, vi } from "vitest";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { ReactElement } from "react";
import type { AuditRecord } from "../api/audit";
import { withRouter } from "../testing/router";
import { clearPagePositions } from "../parts/pagination";
import { Audit, readAuditSelection } from "./audit";
import { AuditSettings } from "./audit-settings";

const navigate = vi.hoisted(() => vi.fn());
vi.mock("@tanstack/react-router", async (original) => ({
  ...(await original<typeof import("@tanstack/react-router")>()),
  useNavigate: () => navigate,
}));

beforeEach(clearPagePositions);
afterEach(() => {
  cleanup();
  navigate.mockReset();
  vi.unstubAllGlobals();
});

function record(change: Partial<AuditRecord>): AuditRecord {
  return {
    id: 1,
    at: "2026-12-01T10:00:00Z",
    class: "writes",
    principal: "ana",
    proof: "session",
    operation: "put-secret",
    method: "PUT",
    path: "/secrets/token",
    status: 204,
    ...change,
  };
}

function draw(page: ReactElement, permissions: string[]) {
  const calls: { method: string; url: URL; body?: unknown }[] = [];
  let recorded = { classes: ["writes", "refusals"], stdout: false };
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string, options?: RequestInit) => {
      const url = new URL(path, "http://localhost");
      if (url.pathname.endsWith("/auth/me"))
        return Response.json({ permissions });
      const body = options?.body
        ? JSON.parse(options.body as string)
        : undefined;
      calls.push({ method: options?.method ?? "GET", url, body });
      if (url.pathname.endsWith("/audit"))
        return Response.json({
          items: [
            record({}),
            record({
              id: 2,
              class: "refusals",
              principal: "wf:review:check",
              proof: "job-token",
              operation: "write-job-memory",
              path: "/memory/notes",
              status: 200,
              runId: "run-7",
              jobRunId: "job-9",
            }),
            record({
              id: 3,
              operation: "start-run",
              method: "POST",
              path: "/runs",
              objects: ["/runs/run-8"],
              status: 409,
            }),
          ],
          nextPageToken: "next",
        });
      if (url.pathname.endsWith("/settings")) {
        if (options?.method === "PATCH")
          recorded = { ...recorded, ...body.audit };
        return Response.json({ audit: recorded });
      }
      throw new Error(`Unexpected request ${url.pathname}`);
    }),
  );
  const cache = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  render(
    withRouter(
      <QueryClientProvider client={cache}>{page}</QueryClientProvider>,
    ),
  );
  return calls;
}

test("the audit shows who made each request, what it changed and its result", async () => {
  draw(<Audit selection={{}} />, ["audit.list", "runs.get"]);
  await screen.findByText("PUT /secrets/token");
  const [saved, unretained, failed] = screen.getAllByRole("row").slice(1);
  expect(within(saved).getByText("Change")).toBeDefined();
  expect(within(unretained).getByText("Not retained")).toBeDefined();
  expect(
    (await within(unretained).findByRole("link")).getAttribute("href"),
  ).toBe("/runs/run-7");
  expect(within(failed).getByText("Failed")).toBeDefined();
  expect(within(failed).getByText("/runs/run-8")).toBeDefined();

  fireEvent.click(within(unretained).getByRole("button"));
  expect(navigate).toHaveBeenCalledWith({
    to: "/audit",
    search: { principal: "wf:review:check" },
  });
});

test("the filters of the address select whole local days", async () => {
  const calls = draw(
    <Audit
      selection={{ class: "writes", from: "2026-12-01", to: "2026-12-02" }}
    />,
    ["audit.list"],
  );
  await screen.findByText("PUT /secrets/token");
  const query = calls[0].url.searchParams;
  expect(query.get("class")).toBe("writes");
  expect(query.get("from")).toBe(new Date(2026, 11, 1).toISOString());
  expect(query.get("to")).toBe(new Date(2026, 11, 3).toISOString());
  expect(query.get("pageSize")).toBe("50");

  fireEvent.click(screen.getByRole("button", { name: /next/i }));
  await waitFor(() => expect(calls).toHaveLength(2));
  expect(calls[1].url.searchParams.get("pageToken")).toBe("next");
});

test("an address with an unknown class or day selects everything", () => {
  const selection = readAuditSelection({
    class: "everything",
    from: "2026-02-31",
    run: 12,
  });
  expect(selection.class).toBeUndefined();
  expect(selection.from).toBeUndefined();
  expect(selection.run).toBe("12");
});

test("saving the audit settings sends only what changed", async () => {
  const calls = draw(<AuditSettings />, ["settings.get", "settings.update"]);
  const save = (await screen.findByRole("button", {
    name: "Save audit settings",
  })) as HTMLButtonElement;
  expect(save.disabled).toBe(true);
  fireEvent.click(screen.getByRole("checkbox", { name: "Reads" }));
  fireEvent.click(save);
  await screen.findByText("Audit settings updated.");
  expect(calls.find((call) => call.method === "PATCH")?.body).toEqual({
    audit: { classes: ["writes", "refusals", "reads"] },
  });
});

test("a reader of the settings cannot change the audit", async () => {
  draw(<AuditSettings />, ["settings.get"]);
  const reads = (await screen.findByRole("checkbox", {
    name: "Reads",
  })) as HTMLInputElement;
  expect(reads.disabled).toBe(true);
  expect(
    screen.queryByRole("button", { name: "Save audit settings" }),
  ).toBeNull();
});

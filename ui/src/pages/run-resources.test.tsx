import { afterEach, expect, test, vi } from "vitest";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { Call } from "../api/run-activity";
import { withRouter } from "../testing/router";
import { CallDetails, VersionDiff } from "./run-call";
import { RunResources } from "./run-resources";

const permissionState = vi.hoisted(() => ({ grants: [] as string[] }));
vi.mock("../shell/permissions", async () => {
  const { operationPermissions, trialPermissions } =
    await import("../api/contract");
  return {
    useAllowed:
      (trial = false) =>
      (...operations: (keyof typeof operationPermissions)[]) =>
        operations.every((one) => {
          const permission =
            (trial && trialPermissions[one]) || operationPermissions[one];
          return (
            permission === null || permissionState.grants.includes(permission)
          );
        }),
  };
});
HTMLDialogElement.prototype.showModal ??= function () {
  this.open = true;
};
HTMLDialogElement.prototype.close ??= function () {
  this.open = false;
};
vi.mock("../parts/async-text-diff", async () => {
  const { lineDiff } = await import("../parts/text-diff");
  const { TextDiffView } = await import("../parts/text-diff-view");
  return {
    AsyncTextDiff: ({ before, after }: { before: string; after: string }) => (
      <TextDiffView lines={lineDiff(before, after) ?? []} />
    ),
  };
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

function draw(
  element: React.ReactElement,
  grants = ["runs.activity.get", "runs.get"],
) {
  permissionState.grants = grants;
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  render(
    <QueryClientProvider client={client}>
      {withRouter(element)}
    </QueryClientProvider>,
  );
}

const activity = "/api/v1/runs/r/activity";

// Answer by path, and return the requests received.
function serve(routes: Record<string, (url: URL) => Response | object>) {
  const asked: URL[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: string) => {
      const url = new URL(input, "http://localhost");
      asked.push(url);
      const answer = routes[url.pathname]?.(url);
      if (answer instanceof Response) return answer;
      return Response.json(
        answer ?? { errorCode: "NOT_FOUND", message: "not found" },
        { status: answer ? 200 : 404 },
      );
    }),
  );
  return asked;
}

const call: Call = {
  id: 5,
  jobRunId: "job-1",
  api: "context",
  resource: "memory",
  element: "ticket/a-1",
  key: "note",
  operation: "write",
  outcome: "retained",
  at: "2026-01-01T00:00:00Z",
  before: { item: "global-1", revision: 7 },
  version: { item: "own-1", revision: 1 },
};
const written: Call = {
  ...call,
  resource: "files",
  key: "notes.txt",
  before: { item: "file-1", revision: 1 },
  version: { item: "file-1", revision: 2 },
};
const entry = (id: string, content: string, summary = "Note") => ({
  [`${activity}/entries/${id}`]: () => ({ summary, content, revision: 1 }),
});
const file = (revision: number, content: string | Uint8Array, size?: number) => {
  const path = `${activity}/files/file-1/revisions/${revision}`;
  return {
    [`${path}/labels`]: () => ({
      id: "file-1",
      key: "notes.txt",
      etag: String(revision),
      kind: "file",
      mode: 0o644,
      revision,
      size: size ?? content.length,
      updatedAt: call.at,
    }),
    [path]: () => new Response(content as BodyInit),
  };
};

const line = async (text: string) =>
  (await screen.findByText(text)).closest(".text-diff__line")?.className;

function details(shown: Call): void {
  draw(<CallDetails run="r" call={shown} jobLabel="build" close={() => {}} />);
}

test("activity shows inline data even when the job cannot publish it", async () => {
  details({
    ...call,
    resource: "output",
    outcome: "unretained",
    submitted: '{"count":3}',
    before: undefined,
    version: undefined,
  });
  await screen.findByText('{"count":3}');
});

test("trial activity uses trials.get", async () => {
  const asked = serve({ [activity]: () => ({ items: [] }) });
  draw(<RunResources run="r" trial active={false} />, ["trials.get"]);
  await vi.waitFor(() =>
    expect(asked.some((url) => url.pathname === activity)).toBe(true),
  );
});

test("the activity is filtered by resource and by outcome", async () => {
  const asked = serve({ [activity]: () => ({ items: [] }) });
  draw(<RunResources run="r" active={false} />);
  for (const [filter, value] of [
    ["Resource", "Temporary files"],
    ["Outcome", "not retained"],
  ] as const) {
    fireEvent.click(await screen.findByRole("button", { name: "Choose filter" }));
    fireEvent.click(screen.getByRole("option", { name: filter }));
    fireEvent.click(screen.getByRole("option", { name: value }));
  }
  await vi.waitFor(() => {
    const last = asked.filter((url) => url.pathname === activity).at(-1);
    expect(Object.fromEntries(last!.searchParams)).toEqual({
      grouped: "true",
      resource: "scratch",
      outcome: "unretained",
      pageSize: "50",
    });
  });
});

test("a command is one row, which opens its calls", async () => {
  const group = { id: "transfer", operation: "sync", root: "notes/" } as const;
  const asked = serve({
    [activity]: (url) => ({
      items: [
        url.searchParams.has("groupId")
          ? { ...written, group }
          : { ...written, group: { ...group, count: 12 } },
      ],
    }),
  });
  draw(<RunResources run="r" active={false} />);
  fireEvent.click(await screen.findByRole("button", { name: "sync notes/" }));
  await screen.findByRole("button", { name: "notes.txt" });
  const inside = asked.at(-1)!.searchParams;
  expect(inside.get("groupId")).toBe("transfer");
  expect(inside.has("grouped")).toBe(false);
  fireEvent.click(screen.getByRole("button", { name: "Back to activity" }));
  await screen.findByText(/12 calls/);
});

test("a call that is not retained says so, and still shows what it wrote", async () => {
  serve(entry("own-1/revisions/1", "attempted"));
  details({ ...call, outcome: "unretained", before: undefined });
  await screen.findByText("attempted");
  expect(screen.getByText(/Only the activity log contains this write/)).toBeDefined();
});

test("an unretained write whose content was deleted says so", async () => {
  details({
    ...call,
    outcome: "unretained",
    before: undefined,
    version: undefined,
    contentRemoved: true,
  });
  await screen.findByText("A lifecycle rule deleted the submitted content.");
  expect(screen.queryByText(/Only the activity log contains this write/)).toBeNull();
});

test("a call without content says why", async () => {
  const bare = { ...call, before: undefined, version: undefined };
  details({ ...bare, operation: "list", key: "guides/" });
  await screen.findByText(/listed keys/);
  cleanup();
  details({ ...bare, resource: "output", key: "report" });
  await screen.findByText(/overview shows/);
  cleanup();
  details({ ...bare, operation: "list", resource: "input", outcome: "refused" });
  await screen.findByText(/No content was recorded/);
});

test("a deletion shows what it removed", async () => {
  serve(entry("global-1/revisions/7", "removed text"));
  details({ ...call, operation: "delete", version: undefined });
  await screen.findByText("removed text");
  expect(
    screen.getByText("Content just before this deletion."),
  ).toBeDefined();
  fireEvent.click(screen.getByRole("button", { name: "View diff" }));
  expect(await line("removed text")).toContain("remove");
});

test("content that is no longer kept is announced without an error", async () => {
  serve({});
  details(written);
  await screen.findByText("This version's content is no longer available.");
  expect(screen.queryByRole("alert")).toBeNull();
});

test("version history distinguishes global and element revisions of the same key", async () => {
  serve({
    [activity]: () => ({ items: [call] }),
    ...entry("own-1/revisions/1", "new text"),
    ...entry("global-1/revisions/7", "old text"),
  });
  details(call);
  await screen.findByText("new text");
  fireEvent.click(
    screen.getByRole("button", { name: "Version history in this run" }),
  );
  const [global, own] = await screen.findAllByRole("listitem");
  expect(global?.textContent).toContain("Revision 7 · Memory · Global");
  expect(own?.textContent).toContain("Revision 1 · Memory · ticket/a-1");
  fireEvent.click(within(global!).getByRole("button", { name: "View" }));
  await screen.findByText("old text");
  fireEvent.click(within(own!).getByRole("button", { name: "Compare" }));
  expect(await line("new text")).toContain("remove");
  expect(await line("old text")).toContain("add");
});

test("a comparison shows changed lines and a changed description", async () => {
  serve({
    ...entry("global-1/revisions/7", "old text"),
    ...entry("own-1/revisions/1", "new text", "Better note"),
  });
  draw(<VersionDiff run="r" call={call} versions={call} />);
  expect(await line("old text")).toContain("remove");
  expect(await line("new text")).toContain("add");
  fireEvent.click(
    screen.getByRole("button", { name: "Changes to the description" }),
  );
  await screen.findByText(/Better note/);
});

test.each([
  ["long", file(2, "", 200_000), /too long to compare/],
  ["binary", file(2, new Uint8Array([0, 2])), /not text/],
])("a %s file is compared by its size", async (_, after, reason) => {
  serve({ ...file(1, "old"), ...after });
  draw(<VersionDiff run="r" call={written} versions={written} />);
  await screen.findByText(reason);
});

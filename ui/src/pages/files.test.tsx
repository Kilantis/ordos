import { afterEach, expect, test, vi } from "vitest";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { Files, readFilesSearch, type FilesSearch } from "./files";

const navigate = vi.hoisted(() => vi.fn());
vi.mock("@tanstack/react-router", () => ({
  useNavigate: () => navigate,
  useBlocker: () => undefined,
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
      href={`${to}?${new URLSearchParams(
        Object.entries(search).filter(([, value]) => value !== undefined),
      )}`}
    >
      {children}
    </a>
  ),
}));

HTMLDialogElement.prototype.showModal = function () {
  this.open = true;
};
HTMLDialogElement.prototype.close = function () {
  this.open = false;
  this.dispatchEvent(new Event("close"));
};

afterEach(() => {
  cleanup();
  navigate.mockReset();
  vi.unstubAllGlobals();
});

const notes = {
  id: "file-1",
  revision: 1,
  key: "notes",
  etag: "one",
  kind: "file",
  size: 5,
  mode: 420,
  updatedAt: "2026-09-14T00:00:00Z",
};
const reader = ["files.list", "files.get"];
const changed = { message: "changed", errorCode: "REVISION_CONFLICT" };

function page(
  permissions: string[],
  {
    items = [notes],
    prefixes = [],
    search = {},
  }: { items?: object[]; prefixes?: string[]; search?: FilesSearch } = {},
) {
  const fetch = vi.fn(async (url: string, init?: RequestInit) => {
    const { pathname } = new URL(url, "http://localhost");
    if (pathname.endsWith("/auth/me"))
      return Response.json({ id: "viewer", roles: [], permissions });
    if (init?.method && init.method !== "GET")
      return Response.json(changed, { status: 412 });
    if (pathname.endsWith("/contexts"))
      return Response.json({
        items: [
          {
            elementType: "ticket",
            elementId: "a-1",
            memories: 2,
            files: 3,
            hidden: 1,
            stale: 0,
            updatedAt: notes.updatedAt,
          },
        ],
      });
    if (/\/files\/[^/]+$/.test(pathname))
      return new Response("<script>never execute</script>", {
        headers: { ETag: '"global"' },
      });
    return Response.json({ items, prefixes });
  });
  vi.stubGlobal("fetch", fetch);
  render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      <Files search={search} />
    </QueryClientProvider>,
  );
  return {
    sent: (method: string) =>
      fetch.mock.calls
        .filter(([, init]) => init?.method === method)
        .map(([url, init]) => ({
          url: new URL(url, "http://localhost"),
          headers: new Headers(init?.headers),
          body: init?.body,
        })),
    listed: () =>
      fetch.mock.calls.some(([url]) => /\/files(\?|$)/.test(url)),
  };
}

async function actionsOn(key: string): Promise<(string | null)[]> {
  fireEvent.click(
    await screen.findByRole("button", { name: `Actions for ${key}` }),
  );
  return screen.getAllByRole("menuitem").map((item) => item.textContent);
}

async function choose(key: string, action: string): Promise<void> {
  await actionsOn(key);
  fireEvent.click(screen.getByRole("menuitem", { name: action }));
}

function attach(form: HTMLElement, content = "changed"): void {
  fireEvent.change(
    within(form).getByLabelText("Choose file", { exact: true }),
    { target: { files: [new File([content], "notes")] } },
  );
}

test("a file and a folder of the same name stay apart, and a preview is plain text", async () => {
  page(reader, { prefixes: ["notes/"] });
  fireEvent.click(await screen.findByRole("button", { name: "notes" }));
  expect(
    screen.getByRole("link", { name: "notes/" }).getAttribute("href"),
  ).toBe("/files?prefix=notes%2F");
  const preview = await screen.findByRole("region", { name: "Preview notes" });
  await within(preview).findByText("<script>never execute</script>");
  expect(preview.querySelector("script")).toBeNull();
});

test("read-only access allows downloads only", async () => {
  page(reader);
  expect(await actionsOn("notes")).toEqual(["Download"]);
  expect(screen.queryByRole("button", { name: "Upload file" })).toBeNull();
});

test("the browser skips the file request without list permission", async () => {
  const { listed } = page([]);
  await screen.findByText("You do not have permission to list these files.");
  expect(listed()).toBe(false);
});

test("a deletion names the version shown and explains a conflict", async () => {
  const { sent } = page([...reader, "files.delete"]);
  await choose("notes", "Delete");
  const form = screen.getByRole("form", { name: "Delete notes" });
  fireEvent.click(within(form).getByRole("button", { name: "Delete" }));
  await within(form).findByText(/The file changed/);
  expect(sent("DELETE").map(({ headers }) => headers.get("If-Match"))).toEqual([
    '"one"',
  ]);
  fireEvent.click(screen.getByRole("button", { name: "Refresh" }));
  expect(screen.queryByRole("form", { name: "Delete notes" })).toBeNull();
});

test("a new file does not replace one that exists", async () => {
  const { sent } = page([...reader, "files.update"], {
    search: { prefix: "reports/" },
  });
  fireEvent.click(await screen.findByRole("button", { name: "Upload file" }));
  const form = screen.getByRole("form", { name: "Upload file" });
  const upload = within(form).getByRole<HTMLButtonElement>("button", {
    name: "Upload",
  });
  expect(upload.disabled).toBe(true);
  attach(form);
  expect(within(form).getByLabelText<HTMLInputElement>("Key").value).toBe(
    "reports/notes",
  );
  fireEvent.click(upload);
  await within(form).findByText(/A file with this key already exists/);
  expect(sent("PUT")[0]?.headers.get("If-None-Match")).toBe("*");
});

test("a rename needs both grants and names the version shown", async () => {
  page([...reader, "files.update"]);
  expect(await actionsOn("notes")).toEqual(["Download", "Replace", "Describe"]);
  cleanup();
  const { sent } = page([...reader, "files.update", "files.delete"]);
  await choose("notes", "Rename");
  const form = screen.getByRole("form", { name: "Rename notes" });
  fireEvent.change(within(form).getByLabelText("New key"), {
    target: { value: "plan" },
  });
  fireEvent.submit(form);
  await within(form).findByText(/That key is taken/);
  const [rename] = sent("POST");
  expect(rename?.url.pathname).toMatch(/:rename$/);
  expect(rename?.headers.get("If-Match")).toBe('"one"');
  expect(JSON.parse(String(rename?.body))).toEqual({ key: "plan" });
});

test("a description is shown, changed and removed", async () => {
  const labels = { description: "the daily report", owner: "docs" };
  const { sent } = page([...reader, "files.update"], {
    items: [{ ...notes, labels }],
  });
  await screen.findByText("the daily report");
  await choose("notes", "Describe");
  const form = screen.getByRole("form", { name: "Describe notes" });
  for (const description of ["the weekly report", ""]) {
    fireEvent.change(within(form).getByLabelText("Description"), {
      target: { value: description },
    });
    fireEvent.submit(form);
    await within(form).findByText(/The file changed/);
  }
  const changes = sent("PATCH");
  expect(changes[0]?.url.pathname).toMatch(/\/labels$/);
  expect(changes.map(({ body }) => JSON.parse(String(body)))).toEqual([
    { labels: { description: "the weekly report" } },
    { remove: ["description"] },
  ]);
});

test("an element's file says it is behind, and an upload can take the global one into account", async () => {
  const editor = ["contexts.list", "contexts.get", "contexts.update"];
  const { sent } = page([...editor, "files.get"], {
    search: { element: "ticket/a-1" },
    items: [
      { ...notes, element: "ticket/a-1", stale: true },
      { ...notes, key: "old", element: "ticket/a-1", kind: "hidden", size: 0 },
    ],
  });
  await screen.findByText("The global file has changed since this version was saved");
  await choose("notes", "Replace");
  const form = screen.getByRole("form", { name: "Replace notes" });
  attach(form);
  fireEvent.click(
    within(form).getByLabelText(
      "This content takes the current global file into account",
    ),
  );
  fireEvent.submit(form);
  await within(form).findByText(/The file changed/);
  const [put] = sent("PUT");
  expect(put?.url.pathname).toContain("/contexts/ticket/a-1/files/");
  expect(put?.url.searchParams.get("base")).toBe("global");
  expect(put?.headers.get("If-Match")).toBe('"one"');
});

test("a file an element deleted only offers to return to the global one", async () => {
  page(["contexts.list", "contexts.get", "contexts.update", "contexts.delete"], {
    search: { element: "ticket/a-1" },
    items: [{ ...notes, element: "ticket/a-1", kind: "hidden", size: 0 }],
  });
  await screen.findByText("Deleted for the element");
  expect(screen.queryByRole("button", { name: "notes" })).toBeNull();
  expect(await actionsOn("notes")).toEqual(["Return to the global file"]);
});

test("each element links to its file changes", async () => {
  page(["contexts.list"], { search: { view: "elements" } });
  const link = await screen.findByRole("link", { name: "ticket/a-1" });
  expect(link.getAttribute("href")).toBe("/files?element=ticket%2Fa-1");
  fireEvent.click(screen.getByRole("tab", { name: "Global" }));
  await waitFor(() =>
    expect(navigate).toHaveBeenCalledWith({ to: "/files", search: {} }),
  );
});

test("the address keeps what the page understands", () => {
  expect(
    readFilesSearch({
      element: "ticket/a-1",
      prefix: "reports/",
      orderBy: "name",
      order: "desc",
      elementState: "lost",
      scope: "project",
    }),
  ).toEqual({ element: "ticket/a-1", prefix: "reports/", order: "desc" });
});

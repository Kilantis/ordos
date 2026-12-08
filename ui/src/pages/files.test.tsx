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
import { Files } from "./files";
import type { FileLocation } from "./files";

// Choose an action in the menu of an object's row.
async function chooseAction(key: string, action: string): Promise<void> {
  fireEvent.click(
    await screen.findByRole("button", { name: `Actions for ${key}` }),
  );
  fireEvent.click(screen.getByRole("menuitem", { name: action }));
}

vi.mock("@tanstack/react-router", () => ({
  useNavigate: () => vi.fn(),
  useBlocker: () => undefined,
  Link: ({
    to,
    search,
    children,
  }: {
    to: string;
    search: Record<string, string>;
    children: React.ReactNode;
  }) => <a href={to + "?" + new URLSearchParams(search)}>{children}</a>,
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
  vi.unstubAllGlobals();
});
const object = {
  id: "object-toto",
  namespace: "project",
  revision: 1,
  key: "toto",
  etag: "one",
  kind: "file",
  size: 5,
  mode: 420,
  updatedAt: "2026-09-14T00:00:00Z",
};
function page(
  permissions: string[],
  items = [object],
  prefixes: string[] = [],
  location: FileLocation = { scope: "project" },
) {
  const fetch = vi
    .fn()
    .mockImplementation((url: string, init?: RequestInit) => {
      if (url.includes("/auth/me"))
        return Promise.resolve(
          Response.json({ id: "viewer", roles: [], permissions }),
        );
      if (url.endsWith("/objects:search"))
        return Promise.resolve(Response.json({ items, next: "" }));
      if (
        init?.method === "DELETE" ||
        init?.method === "PUT" ||
        init?.method === "POST"
      )
        return Promise.resolve(new Response("", { status: 412 }));
      if (/\/objects\/[^/?]+/.test(url))
        return Promise.resolve(new Response("<script>never execute</script>"));
      return Promise.resolve(Response.json({ items, prefixes, next: "" }));
    });
  vi.stubGlobal("fetch", fetch);
  render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      <Files location={location} />
    </QueryClientProvider>,
  );
  return fetch;
}

test("objects and equal-name prefixes remain distinct and preview is plain text", async () => {
  page(["project.objects.list"], [object], ["toto/"]);
  fireEvent.click(await screen.findByRole("button", { name: "toto" }));
  expect(screen.getByRole("link", { name: "toto/" })).toBeDefined();
  const preview = await screen.findByRole("region", { name: "Preview toto" });
  await within(preview).findByText("<script>never execute</script>");
  expect(preview.querySelector("script")).toBeNull();
  expect(screen.queryByRole("button", { name: "Upload file" })).toBeNull();
  expect(screen.queryByRole("button", { name: "Delete toto" })).toBeNull();
});

test("delete uses the observed object and keeps the conflict visible", async () => {
  const fetch = page(["project.objects.list", "project.objects.delete"]);
  await chooseAction("toto", "Delete");
  fireEvent.click(screen.getByRole("button", { name: "Delete object" }));
  await screen.findByText(/The object changed/);
  const deletes = fetch.mock.calls.filter(
    ([, init]) => init?.method === "DELETE",
  );
  expect(deletes).toHaveLength(1);
  expect(deletes[0][1].headers["If-Match"]).toBe('"one"');
  expect(screen.getByRole("button", { name: "toto" })).toBeDefined();
  fireEvent.click(screen.getByRole("button", { name: "Refresh" }));
  expect(screen.queryByRole("region", { name: "Delete toto" })).toBeNull();
});

test("empty and denied states do not offer unauthorized writes", async () => {
  page(["project.objects.list"], []);
  await screen.findByText("No files in Project at the root.");
  cleanup();
  const fetch = page([]);
  await screen.findByText("You do not have permission to read objects.");
  await waitFor(() =>
    expect(fetch.mock.calls.some(([url]) => url.includes("/objects"))).toBe(
      false,
    ),
  );
});

test.each([false, true])(
  "upload conflict explains whether the key already exists (replace=%s)",
  async (replace) => {
    const fetch = page(["project.objects.list", "project.objects.update"]);
    if (replace) await chooseAction("toto", "Replace");
    else
      fireEvent.click(
        await screen.findByRole("button", { name: "Upload file" }),
      );
    const picker = within(screen.getByRole("dialog")).getByLabelText(
      "Choose file",
      { exact: true },
    );
    fireEvent.change(picker, {
      target: { files: [new File(["changed"], "toto")] },
    });
    fireEvent.submit(picker.closest("form")!);
    await screen.findByText(
      replace ? /The object changed/ : /An object with this key already exists/,
    );
    const puts = fetch.mock.calls.filter(([, init]) => init?.method === "PUT");
    expect(puts).toHaveLength(1);
    expect(puts[0][1].headers[replace ? "If-Match" : "If-None-Match"]).toBe(
      replace ? '"one"' : "*",
    );
  },
);

test("upload without a selected file is disabled and explains an attempted submit", async () => {
  const fetch = page(["project.objects.list", "project.objects.update"]);
  fireEvent.click(await screen.findByRole("button", { name: "Upload file" }));
  const dialog = within(screen.getByRole("dialog"));
  expect(
    (dialog.getByRole("button", { name: /^Upload$/ }) as HTMLButtonElement)
      .disabled,
  ).toBe(true);
  fireEvent.submit(
    dialog.getByLabelText("Choose file", { exact: true }).closest("form")!,
  );
  await dialog.findByText("Choose a file to upload.");
  expect(fetch.mock.calls.some(([, init]) => init?.method === "PUT")).toBe(
    false,
  );
});

test("rename needs the delete grant, sends the observed version and keeps the conflict visible", async () => {
  page(["project.objects.list", "project.objects.rename"]);
  await screen.findByRole("button", { name: "toto" });
  fireEvent.click(screen.getByRole("button", { name: "Actions for toto" }));
  expect(screen.queryByRole("menuitem", { name: "Rename" })).toBeNull();
  cleanup();
  const fetch = page([
    "project.objects.list",
    "project.objects.rename",
    "project.objects.delete",
  ]);
  await chooseAction("toto", "Rename");
  const form = screen.getByRole("form", { name: "Rename toto" });
  fireEvent.change(within(form).getByLabelText("New object key"), {
    target: { value: "titi" },
  });
  fireEvent.submit(form);
  await screen.findByText(/That key is taken/);
  const renames = fetch.mock.calls.filter(
    ([, init]) => init?.method === "POST",
  );
  expect(renames).toHaveLength(1);
  expect(renames[0][0]).toMatch(/:rename$/);
  expect(renames[0][1].headers["If-Match"]).toBe('"one"');
  expect(JSON.parse(renames[0][1].body)).toEqual({ key: "titi" });
});

test("ordering by size lists keys without folders and says so", async () => {
  const fetch = page(["project.objects.list"], [object], [], {
    scope: "project",
    sort: "size",
    order: "desc",
  });
  await screen.findByRole("button", { name: "toto" });
  await screen.findByText(/without\s+folders/);
  const listing = fetch.mock.calls
    .map(([url]) => String(url))
    .find((url) => url.includes("/project/objects?"))!;
  expect(listing).toContain("sort=size");
  expect(listing).toContain("order=desc");
  expect(listing).not.toContain("delimiter");
});

test("a description is shown, filtered by prefix and edited through the label route", async () => {
  const described = {
    ...object,
    metadata: { description: "the daily report" },
  };
  const fetch = page(["project.objects.list"], [described], [], {
    scope: "project",
    description: "the dai",
  });
  await screen.findByRole("button", { name: "toto" });
  await screen.findByText("the daily report");
  const listing = fetch.mock.calls
    .map(([url]) => String(url))
    .find((url) => url.includes("/project/objects?"))!;
  expect(listing).toContain("includeMetadata=true");
  expect(listing).toContain("metaPrefix=description%3Dthe+dai");
  // Labelling is its own grant, so the action is absent without it.
  fireEvent.click(screen.getByRole("button", { name: "Actions for toto" }));
  expect(screen.queryByRole("menuitem", { name: "Describe" })).toBeNull();
  cleanup();

  const labelling = page(
    ["project.objects.list", "project.objects.metadata.update"],
    [described],
  );
  await chooseAction("toto", "Describe");
  const form = screen.getByRole("form", { name: "Describe toto" });
  fireEvent.change(within(form).getByLabelText("Description"), {
    target: { value: "the weekly report" },
  });
  fireEvent.submit(form);
  await waitFor(() =>
    expect(
      labelling.mock.calls.some(([, init]) => init?.method === "PATCH"),
    ).toBe(true),
  );
  const patch = labelling.mock.calls.find(
    ([, init]) => init?.method === "PATCH",
  )!;
  expect(String(patch[0])).toMatch(/\/metadata$/);
  expect(patch[1].headers["If-Match"]).toBe('"one"');
  expect(JSON.parse(patch[1].body)).toEqual({
    metadata: { description: "the weekly report" },
    remove: [],
  });
});

test("global object search uses its own grant and keeps equal keys in different scopes", async () => {
  const fetch = page(
    ["objects.search", "objects.get"],
    [object, { ...object, id: "second", namespace: "assets" }],
    [],
    { q: "toto" },
  );
  const results = await screen.findByRole("region", {
    name: "Object search results",
  });
  expect(within(results).getAllByText("toto")).toHaveLength(2);
  expect(within(results).getByText("assets")).toBeTruthy();
  const downloads = within(results).getAllByRole("link", { name: "Download" });
  expect(downloads.map((link) => link.getAttribute("href"))).toEqual([
    "/api/v1/objects/object-toto",
    "/api/v1/objects/second",
  ]);
  const request = fetch.mock.calls.find(([url]) =>
    String(url).endsWith("/objects:search"),
  );
  expect(JSON.parse(request?.[1].body)).toEqual({ q: "toto", limit: 50 });
  expect(
    fetch.mock.calls.some(([url]) =>
      String(url).includes("/project/objects"),
    ),
  ).toBe(false);
  expect(screen.getByText("All scopes")).toBeTruthy();
});

test("search permission alone lists objects without offering downloads", async () => {
  page(["objects.search"], [object], [], { q: "toto" });
  const results = await screen.findByRole("region", {
    name: "Object search results",
  });
  expect(within(results).getByText("toto")).toBeTruthy();
  expect(within(results).queryByRole("link", { name: "Download" })).toBeNull();
});

test("object search preserves the selected workflow", async () => {
  const fetch = page(["objects.search"], [object], [], {
    q: "report", scope: "workflow", workflowId: "release",
  });
  await screen.findByRole("region", { name: "Object search results" });
  const request = fetch.mock.calls.find(([url]) => String(url).endsWith("/objects:search"));
  expect(JSON.parse(request?.[1].body)).toMatchObject({
    q: "report", scope: "workflow", workflowId: "release",
  });
});

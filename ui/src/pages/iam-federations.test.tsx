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
import { withRouter } from "../testing/router";
import { IAMFederations } from "./iam-federations";

if (HTMLDialogElement.prototype.showModal === undefined) {
  HTMLDialogElement.prototype.showModal = function opens(
    this: HTMLDialogElement,
  ): void {
    this.open = true;
  };
  HTMLDialogElement.prototype.close = function closes(
    this: HTMLDialogElement,
  ): void {
    this.open = false;
    this.dispatchEvent(new Event("close"));
  };
}

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

interface Call {
  method: string;
  path: string;
  search: string;
  body?: string;
  version: string | null;
}

const rolesFixture = [{ name: "operator", builtin: true, permissions: [] }];

function server(routes: Record<string, unknown> = {}): Call[] {
  const calls: Call[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: string, options?: RequestInit) => {
      const url = new URL(input, "http://localhost");
      const method = options?.method ?? "GET";
      calls.push({
        method,
        path: url.pathname,
        search: url.search,
        body: typeof options?.body === "string" ? options.body : undefined,
        version: new Headers(options?.headers).get("If-Match"),
      });
      const answer =
        routes[`${method} ${url.pathname}`] ??
        (method === "GET" && url.pathname === "/api/v1/iam/roles"
          ? rolesFixture
          : url.pathname === "/api/v1/auth/me"
            ? { permissions: ["federations.create", "federations.update", "federations.delete"] }
            : undefined);
      return new Response(JSON.stringify(answer ?? []));
    }),
  );
  return calls;
}

function draw(): QueryClient {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  render(
    <QueryClientProvider client={client}>
      {withRouter(<IAMFederations />)}
    </QueryClientProvider>,
  );
  return client;
}

const oneFederation = {
  id: "github-actions",
  name: "GitHub Actions",
  issuer: "https://token.actions.githubusercontent.com",
  audiences: ["https://ordos.example.com"],
  attributes: [{ name: "repo", value: "{{repository}}" }],
  subject: { value: " {{repository}}:{{ref}} " },
  enabled: true,
  created: "2026-01-01T00:00:00Z",
  updated: "2026-01-01T00:00:00Z",
  etag: '"one"',
};

test("a federation is created from the drawer", async () => {
  const calls = server({
    "POST /api/v1/federations": oneFederation,
  });
  const client = draw();
  await screen.findByRole("table", { name: "Configured federations" });
  fireEvent.click(await screen.findByRole("button", { name: "Add federation" }));

  const drawer = within(
    await screen.findByRole("dialog", { name: "Add federation" }),
  );
  fireEvent.change(drawer.getByLabelText("Identifier"), {
    target: { value: "github-actions" },
  });
  fireEvent.change(drawer.getByLabelText("Issuer"), {
    target: { value: "https://token.actions.githubusercontent.com" },
  });
  fireEvent.change(drawer.getByLabelText("Identity template"), {
    target: { value: " {{repository}}:{{ref}} " },
  });
  fireEvent.click(drawer.getByRole("button", { name: "Add attribute" }));
  fireEvent.change(drawer.getByLabelText("Name"), {
    target: { value: "repo" },
  });
  fireEvent.change(drawer.getByLabelText("Value template"), {
    target: { value: "{{repository}}" },
  });
  fireEvent.click(drawer.getByRole("button", { name: "Create federation" }));

  await waitFor(() =>
    expect(
      screen
        .getAllByRole("status")
        .map((one) => one.textContent)
        .join(" "),
    ).toContain("Federation github-actions created"),
  );
  const written = calls.find(
    (call) => call.method === "POST" && call.path === "/api/v1/federations",
  );
  expect(written?.body).toBeDefined();
  const body = JSON.parse(written!.body!);
  expect(body.id).toBe("github-actions");
  expect(body.issuer).toBe("https://token.actions.githubusercontent.com");
  expect(body.subject).toEqual({ value: " {{repository}}:{{ref}} " });
  expect(body.attributes).toEqual([{ name: "repo", value: "{{repository}}" }]);
  client.clear();
});

test("a name filter narrows the federation list and resets the page", async () => {
  const other = { ...oneFederation, id: "okta", name: "Okta" };
  const fetch = vi.fn(async (path: string) => {
    const url = new URL(path, "http://localhost");
    if (url.pathname === "/api/v1/iam/roles")
      return new Response(JSON.stringify(rolesFixture));
    if (url.pathname !== "/api/v1/federations") return new Response("[]");
    const name = url.searchParams.get("name");
    const all = [oneFederation, other];
    const matched = name
      ? all.filter((one) => one.name.toLowerCase().includes(name.toLowerCase()))
      : all;
    return new Response(JSON.stringify(matched));
  });
  vi.stubGlobal("fetch", fetch);
  const client = draw();
  await screen.findByText("GitHub Actions");
  fireEvent.change(screen.getByRole("searchbox", { name: "Search" }), {
    target: { value: "okta" },
  });
  fireEvent.keyDown(screen.getByRole("searchbox", { name: "Search" }), { key: "Enter" });

  await screen.findByText("Okta");
  expect(screen.queryByText("GitHub Actions")).toBeNull();
  expect(fetch.mock.calls.map(([url]) => url)).toContain(
    "/api/v1/federations?limit=50&name=okta",
  );
  client.clear();
});

test("an https issuer is required before the drawer submits", async () => {
  server();
  const client = draw();
  await screen.findByRole("table", { name: "Configured federations" });
  fireEvent.click(await screen.findByRole("button", { name: "Add federation" }));
  const drawer = within(
    await screen.findByRole("dialog", { name: "Add federation" }),
  );
  fireEvent.change(drawer.getByLabelText("Identifier"), {
    target: { value: "x" },
  });
  fireEvent.change(drawer.getByLabelText("Issuer"), {
    target: { value: "http://not-secure.example" },
  });
  fireEvent.click(drawer.getByRole("button", { name: "Create federation" }));
  expect(await drawer.findByRole("alert")).toBeDefined();
  client.clear();
});

test("federations open as details before editing", async () => {
  server({ "GET /api/v1/federations": [oneFederation] });
  const client = draw();
  fireEvent.click(
    await screen.findByRole("button", { name: "Open github-actions" }),
  );
  const drawer = within(
    await screen.findByRole("dialog", { name: "Federation GitHub Actions" }),
  );
  expect(drawer.queryByRole("textbox")).toBeNull();
  expect(drawer.getByText(oneFederation.issuer)).toBeTruthy();
  fireEvent.click(drawer.getByRole("button", { name: "Edit federation" }));
  expect((drawer.getByLabelText("Issuer") as HTMLInputElement).value).toBe(
    oneFederation.issuer,
  );
  client.clear();
});

test("a federation reader can inspect details without mutation controls", async () => {
  server({
    "GET /api/v1/auth/me": { permissions: ["federations.list"] },
    "GET /api/v1/federations": [oneFederation],
  });
  const client = draw();
  fireEvent.click(await screen.findByRole("button", { name: "Open github-actions" }));
  expect(await screen.findByText(oneFederation.issuer, { selector: "dd" })).toBeDefined();
  expect(screen.queryByRole("button", { name: "Add federation" })).toBeNull();
  expect(screen.queryByRole("button", { name: "Edit federation" })).toBeNull();
  expect(screen.queryByRole("button", { name: "Delete federation" })).toBeNull();
  client.clear();
});

test("federation edits retain the opened version across a background refresh", async () => {
  const routes = {
    "GET /api/v1/federations": [oneFederation],
    "PUT /api/v1/federations/github-actions": oneFederation,
  };
  const calls = server(routes);
  const client = draw();
  fireEvent.click(await screen.findByRole("button", { name: "Open github-actions" }));
  fireEvent.click(await screen.findByRole("button", { name: "Edit federation" }));
  fireEvent.change(screen.getByLabelText("Name"), { target: { value: "" } });
  fireEvent.click(screen.getByRole("button", { name: "Save federation" }));
  expect(calls.some((call) => call.method === "PUT")).toBe(false);
  fireEvent.change(screen.getByLabelText("Name"), { target: { value: "repo" } });
  routes["GET /api/v1/federations"] = [
    { ...oneFederation, etag: '"two"', enabled: false },
  ];
  await client.invalidateQueries({ queryKey: ["federations"] });
  await screen.findByText("Disabled");
  fireEvent.click(screen.getByRole("button", { name: "Save federation" }));
  await waitFor(() => expect(calls.find((call) => call.method === "PUT")?.version).toBe(oneFederation.etag));
  client.clear();
});

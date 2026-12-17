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
import { Assignments } from "./iam-assignments";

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

test("a federation identifier is shown when its display name is unavailable", async () => {
  server({
    "GET /api/v1/auth/me": { permissions: ["iam.bindings.list"] },
    "GET /api/v1/iam/bindings": [{
      principal: "fed:constructor:subject:org/project:main",
      kind: "federation",
      roles: ["viewer"],
    }],
  });
  const client = draw();
  expect(await screen.findByText("constructor (subject=org/project:main)")).toBeTruthy();
  client.clear();
});

interface Call {
  method: string;
  path: string;
  body?: string;
  headers: Headers;
}

const rolesFixture = [
  { name: "operator", builtin: true, permissions: [] },
  { name: "viewer", builtin: true, permissions: [] },
];

function server(routes: Record<string, unknown> = {}): Call[] {
  const calls: Call[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: string, options?: RequestInit) => {
      const url = new URL(input, "http://localhost");
      const method = options?.method ?? "GET";
      calls.push({
        method,
        headers: new Headers(options?.headers),
        path: url.pathname,
        body: typeof options?.body === "string" ? options.body : undefined,
      });
      const answer =
        routes[`${method} ${url.pathname}`] ??
        (method === "GET" && url.pathname === "/api/v1/iam/roles"
          ? rolesFixture
          : url.pathname === "/api/v1/auth/me"
            ? { permissions: ["iam.roles.list", "iam.bindings.principals.update", "iam.bindings.principals.delete"] }
            : undefined);
      return new Response(
        JSON.stringify(
          method === "GET" && url.pathname === "/api/v1/iam/bindings"
            ? { items: answer ?? [] }
            : (answer ?? []),
        ),
      );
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
      {withRouter(<Assignments />)}
    </QueryClientProvider>,
  );
  return client;
}

test("roles on an existing binding are edited through /iam/bindings", async () => {
  const calls = server({
    "GET /api/v1/iam/bindings": [
      {
        etag: '"ana-v1"',
        principal: "ana",
        kind: "user",
        roles: ["viewer"],
        updated: "2026-01-01T00:00:00Z",
      },
    ],
  });
  const client = draw();
  await screen.findByText("ana");
  fireEvent.click(screen.getByRole("button", { name: "Edit roles of ana" }));

  const drawer = within(
    await screen.findByRole("dialog", { name: "Edit access" }),
  );
  const save = drawer.getByRole("button", { name: "Save roles" });
  expect((save as HTMLButtonElement).disabled, "before anything changed").toBe(
    true,
  );

  await drawer.findByRole("option", { name: "operator" });
  fireEvent.change(drawer.getByRole("combobox", { name: "Add another role" }), {
    target: { value: "operator" },
  });
  fireEvent.click(save);
  await waitFor(() =>
    expect(screen.getAllByRole("status")[0].textContent).toContain(
      "Roles of ana saved",
    ),
  );
  const written = calls.find(
    (call) =>
      call.method === "PUT" &&
      call.path === "/api/v1/iam/bindings/principals/ana",
  );
  expect(written?.body, "the roles ordos was given").toBe(
    JSON.stringify({ roles: ["viewer", "operator"] }),
  );
  expect(written?.headers.get("If-Match")).toBe('"ana-v1"');
  client.clear();
});

test("assignment editors can enter role names without listing roles", async () => {
  const calls = server({
    "GET /api/v1/auth/me": { permissions: ["iam.bindings.principals.update"] },
    "GET /api/v1/iam/bindings": [
      { principal: "ana", kind: "user", roles: ["viewer"], etag: '"ana-v1"' },
    ],
  });
  const client = draw();
  fireEvent.click(await screen.findByRole("button", { name: "Edit roles of ana" }));
  fireEvent.change(await screen.findByLabelText(/one name per line/), {
    target: { value: "viewer\nrelease manager" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Save roles" }));
  await waitFor(() =>
    expect(calls.find((call) => call.method === "PUT")?.body).toBe(
      JSON.stringify({ roles: ["viewer", "release manager"] }),
    ),
  );
  expect(calls.some((call) => call.path === "/api/v1/iam/roles")).toBe(false);
  client.clear();
});

test("a role assignment is added for an existing account", async () => {
  const calls = server({
    "GET /api/v1/federations": [
      {
        id: "github-actions",
        name: "GitHub Actions",
        issuer: "https://token.actions.githubusercontent.com",
        audiences: [],
        attributes: [],
        subject: { value: "{{sub}}" },
        enabled: true,
        created: "2026-01-01T00:00:00Z",
        updated: "2026-01-01T00:00:00Z",
      },
    ],
    "PUT /api/v1/iam/bindings/principals/builder": {
      id: "new-binding",
      principal: "builder",
      kind: "user",
      roles: ["viewer"],
      updated: "2026-01-01T00:00:00Z",
    },
  });
  const client = draw();
  await screen.findByRole("table", { name: "Role assignments" });
  fireEvent.click(await screen.findByRole("button", { name: "Add role assignment" }));

  const drawer = within(
    await screen.findByRole("dialog", { name: "Add role assignment" }),
  );
  fireEvent.change(drawer.getByLabelText("User identifier"), {
    target: { value: "builder" },
  });
  await drawer.findByRole("option", { name: "viewer" });
  fireEvent.change(drawer.getByRole("combobox", { name: "Add role" }), {
    target: { value: "viewer" },
  });
  fireEvent.click(drawer.getByRole("button", { name: "Add role assignment" }));

  await waitFor(() =>
    expect(
      calls.some(
        (call) =>
          call.method === "PUT" &&
          call.path.startsWith("/api/v1/iam/bindings/principals/"),
      ),
    ).toBe(true),
  );
  const written = calls.find(
    (call) =>
      call.method === "PUT" &&
      call.path.startsWith("/api/v1/iam/bindings/principals/"),
  );
  expect(JSON.parse(written!.body!)).toEqual({
    roles: ["viewer"],
  });
  expect(written?.headers.get("If-None-Match")).toBe("*");
  client.clear();
});

test("a federated role assignment binds one declared attribute to one value", async () => {
  const calls = server({
    "GET /api/v1/federations": [
      {
        id: "github-actions",
        name: "GitHub Actions",
        issuer: "https://token.actions.githubusercontent.com",
        audiences: [],
        attributes: [{ name: "repo", value: "{{repository}}" }],
        subject: { value: "{{repository}}:{{ref}}" },
        enabled: true,
        created: "2026-01-01T00:00:00Z",
        updated: "2026-01-01T00:00:00Z",
      },
    ],
  });
  const client = draw();
  await screen.findByRole("table", { name: "Role assignments" });
  fireEvent.click(await screen.findByRole("button", { name: "Add role assignment" }));

  const drawer = within(
    await screen.findByRole("dialog", { name: "Add role assignment" }),
  );
  fireEvent.change(drawer.getByLabelText("Kind"), {
    target: { value: "federation" },
  });
  fireEvent.change(await drawer.findByLabelText("Federation"), {
    target: { value: "github-actions" },
  });

  const choices = within(await drawer.findByLabelText("Attribute"))
    .getAllByRole("option")
    .map((one) => (one as HTMLOptionElement).value);
  expect(choices, "the identity and every declared attribute").toEqual([
    "",
    "subject",
    "repo",
  ]);
  fireEvent.change(drawer.getByLabelText("Attribute"), {
    target: { value: "repo" },
  });
  fireEvent.change(drawer.getByLabelText("Value"), {
    target: { value: " org/name:main@host% " },
  });
  fireEvent.click(drawer.getByRole("button", { name: "Add role assignment" }));

  await waitFor(() =>
    expect(
      calls.some(
        (call) =>
          call.method === "PUT" &&
          call.path.startsWith("/api/v1/iam/bindings/principals/"),
      ),
    ).toBe(true),
  );
  const written = calls.find(
    (call) =>
      call.method === "PUT" &&
      call.path.startsWith("/api/v1/iam/bindings/principals/"),
  );
  expect(decodeURIComponent(written!.path.split("/principals/")[1])).toBe(
    "fed:github-actions:repo: org/name:main@host% ",
  );
  client.clear();
});

test("the role assignment filters narrow the list by principal and role, and reset the page", async () => {
  const all = [
    {
      id: "a-user-binding",
      principal: "ana",
      kind: "user",
      roles: ["viewer"],
      updated: "2026-01-01T00:00:00Z",
    },
    {
      id: "a-builder-binding",
      principal: "sa:builder",
      kind: "service",
      roles: ["operator"],
      updated: "2026-01-01T00:00:00Z",
    },
  ];
  const fetch = vi.fn(async (path: string) => {
    const url = new URL(path, "http://localhost");
    if (url.pathname === "/api/v1/auth/me")
      return new Response(JSON.stringify({ permissions: ["iam.bindings.list"] }));
    if (url.pathname !== "/api/v1/iam/bindings") return new Response("[]");
    const principal = url.searchParams.get("principal");
    const role = url.searchParams.get("role");
    const matched = all.filter(
      (one) =>
        (!principal || one.principal.includes(principal)) &&
        (!role || one.roles.includes(role)),
    );
    return new Response(JSON.stringify({ items: matched }));
  });
  vi.stubGlobal("fetch", fetch);
  const client = draw();
  await screen.findByText("ana");
  fireEvent.change(screen.getByRole("combobox", { name: "Filter" }), {
    target: { value: "role:operator" },
  });
  fireEvent.submit(
    screen.getByLabelText("Filter", { exact: true }).closest("form")!,
  );

  await screen.findByText("builder");
  expect(screen.queryByText("ana")).toBeNull();
  expect(fetch.mock.calls.map(([url]) => url)).toContain(
    "/api/v1/iam/bindings?role=operator&limit=50",
  );
  client.clear();
});

test("a binding reader sees roles without mutation controls", async () => {
  const calls = server({
    "GET /api/v1/auth/me": { permissions: ["iam.bindings.list"] },
    "GET /api/v1/iam/bindings": [{ principal: "ana", kind: "user", roles: ["viewer"] }],
  });
  const client = draw();
  await screen.findByText("ana");
  expect(screen.queryByRole("button", { name: "Add role assignment" })).toBeNull();
  expect(screen.queryByRole("button", { name: "Edit roles of ana" })).toBeNull();
  expect(screen.queryByRole("button", { name: "Actions for ana" })).toBeNull();

  // The kind column is hidden on narrow screens; details keep it available.
  fireEvent.click(screen.getByText("ana"));
  const details = within(
    await screen.findByRole("dialog", { name: "Role assignment" }),
  );
  expect(details.getByText("User")).toBeTruthy();
  expect(details.getByText("viewer")).toBeTruthy();
  expect(details.queryByRole("button", { name: "Save roles" })).toBeNull();
  expect(details.queryByRole("combobox")).toBeNull();
  expect(calls.some((call) => call.path === "/api/v1/iam/roles")).toBe(false);
  client.clear();
});

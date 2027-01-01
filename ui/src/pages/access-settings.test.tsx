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
import type { ReactElement } from "react";
import type { CredentialsSection, IamSection } from "./access-settings";
import { Credentials, IAM } from "./access-settings";
import { withRouter } from "../testing/router";

// jsdom does not implement the modal dialog the drawer opens.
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
  body?: string;
  headers: Headers;
}

// Unspecified routes return an empty collection. Role editors use the builtin catalog.
const builtinRolesFixture = [
  { name: "operator", builtin: true, permissions: [] },
  { name: "user", builtin: true, permissions: [] },
  { name: "viewer", builtin: true, permissions: [] },
];

const fixturePermissions = [
  "secrets.update",
  "secrets.delete",
  "registries.update",
  "registries.delete",
  "iam.serviceAccounts.get",
  "iam.serviceAccounts.sessions.list",
  "iam.users.sessions.list",
  "iam.roles.list",
  "iam.roles.get",
  "iam.roles.update",
  "iam.roles.delete",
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
        path: url.pathname,
        headers: new Headers(options?.headers),
        body: typeof options?.body === "string" ? options.body : undefined,
      });
      const listed = (routes["GET /api/v1/iam/roles"] ??
        builtinRolesFixture) as { name: string }[];
      const answer =
        routes[`${method} ${url.pathname}`] ??
        (method === "GET" && url.pathname === "/api/v1/auth/me"
          ? { roles: [], permissions: fixturePermissions }
          : method === "GET" && url.pathname === "/api/v1/iam/roles"
            ? builtinRolesFixture
            : method === "GET" && url.pathname.startsWith("/api/v1/iam/roles/")
              ? listed.find(
                  (role) =>
                    role.name ===
                    decodeURIComponent(url.pathname.split("/").pop()!),
                )
              : undefined);
      return new Response(JSON.stringify(answer ?? []), {
        headers: { ETag: '"first"' },
      });
    }),
  );
  return calls;
}

function draw(page: ReactElement): QueryClient {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  render(
    <QueryClientProvider client={client}>
      {withRouter(page)}
    </QueryClientProvider>,
  );
  return client;
}

function identity(section: IamSection): QueryClient {
  return draw(<IAM section={section} />);
}

function credentials(section: CredentialsSection): QueryClient {
  return draw(<Credentials section={section} />);
}

test("account navigation requests the next server page instead of truncating the list", async () => {
  const accounts = Array.from({ length: 51 }, (_, i) => ({
    id: `user-${String(i).padStart(3, "0")}`,
    roles: [{ role: "viewer" }],
  }));
  const fetch = vi.fn(async (path: string) => {
    const url = new URL(path, "http://localhost");
    if (url.pathname !== "/api/v1/iam/users") return new Response("[]");
    const after = url.searchParams.get("after");
    const start = after
      ? accounts.findIndex((item) => item.id === after) + 1
      : 0;
    return new Response(
      JSON.stringify(
        accounts.slice(start, start + Number(url.searchParams.get("limit"))),
      ),
    );
  });
  vi.stubGlobal("fetch", fetch);
  const client = identity("users");
  await screen.findByText("user-049");
  expect(screen.queryByText("user-050")).toBeNull();
  const pages = within(screen.getByRole("navigation", { name: "Users pages" }));
  fireEvent.click(pages.getByRole("button", { name: "Next page" }));
  await screen.findByText("user-050");
  expect(screen.queryByText("user-000")).toBeNull();
  expect(fetch.mock.calls.map(([url]) => url)).toContain(
    "/api/v1/iam/users?limit=50&after=user-049",
  );
  fireEvent.click(pages.getByRole("button", { name: "Previous page" }));
  await waitFor(() => expect(screen.getByText("user-000")).toBeDefined());
  client.clear();
});

test("a name filter narrows the account list and resets the page", async () => {
  const fetch = vi.fn(async (path: string) => {
    const url = new URL(path, "http://localhost");
    if (url.pathname !== "/api/v1/iam/users") return new Response("[]");
    const name = url.searchParams.get("name");
    const all = [
      { id: "ana", roles: [{ role: "viewer" }] },
      { id: "builder", roles: [{ role: "user" }] },
    ];
    const matched = name
      ? all.filter((one) => one.id.toLowerCase().includes(name.toLowerCase()))
      : all;
    return new Response(JSON.stringify(matched));
  });
  vi.stubGlobal("fetch", fetch);
  const client = identity("users");
  await screen.findByText("ana");
  fireEvent.change(screen.getByRole("searchbox", { name: "Search" }), {
    target: { value: "build" },
  });
  fireEvent.keyDown(screen.getByRole("searchbox", { name: "Search" }), {
    key: "Enter",
  });

  await screen.findByText("builder");
  expect(screen.queryByText("ana")).toBeNull();
  expect(fetch.mock.calls.map(([url]) => url)).toContain(
    "/api/v1/iam/users?limit=50&name=build",
  );
  client.clear();
});

test("people and service accounts are read from their own collections", async () => {
  const calls = server({
    "GET /api/v1/iam/users": [{ id: "ana", roles: [{ role: "operator" }] }],
    "GET /api/v1/iam/serviceAccounts": [
      { id: "builder", roles: [{ role: "user" }] },
    ],
  });
  const client = identity("services");
  await screen.findByText("builder");
  expect(screen.queryByText("ana"), "a person on the services page").toBeNull();
  expect(calls.some((call) => call.path === "/api/v1/iam/users")).toBe(false);
  client.clear();
});

test("an open service account shows its sessions and its keys", async () => {
  const publicId = "0123456789abcdef0123456789abcdef";
  server({
    "GET /.well-known/openid-configuration": {
      issuer: "https://project.example",
    },
    "GET /api/v1/iam/serviceAccounts": [
      { id: "builder", publicId, roles: [{ role: "user" }] },
    ],
    "GET /api/v1/iam/serviceAccounts/builder/sessions": [
      {
        id: "s1",
        created: "2026-01-01T10:00:00Z",
        expires: "2026-01-01T22:00:00Z",
      },
    ],
    "GET /api/v1/iam/serviceAccounts/builder/keys": [
      { id: "main", publicKey: "ed25519-public" },
    ],
  });
  const client = identity("services");
  fireEvent.keyDown(
    await screen.findByRole("button", { name: "Actions for builder" }),
    { key: "Enter" },
  );
  fireEvent.click(
    await screen.findByRole("menuitem", { name: "Edit builder" }),
  );

  await screen.findByText("main");
  expect(screen.getByText(publicId)).toBeTruthy();
  expect(
    await screen.findByText(
      `https://project.example/api/v1/iam/serviceAccounts/${publicId}/jwks.json`,
    ),
  ).toBeTruthy();
  expect(screen.queryByText(/serviceAccounts\/builder\/jwks/)).toBeNull();
  expect(screen.queryByLabelText("New password")).toBeNull();
  expect(
    within(screen.getByRole("list", { name: "Keys of builder" })).getByText(
      "main",
    ),
  ).toBeDefined();
  expect(
    screen.getByRole("list", { name: "Sessions of builder" }),
  ).toBeDefined();
  client.clear();
});

test("an open person has sessions but no service keys", async () => {
  server({
    "GET /api/v1/iam/users": [{ id: "ana", roles: [{ role: "operator" }] }],
  });
  const client = identity("users");
  fireEvent.keyDown(
    await screen.findByRole("button", { name: "Actions for ana" }),
    { key: "Enter" },
  );
  fireEvent.click(await screen.findByRole("menuitem", { name: "Edit ana" }));
  await screen.findByRole("list", { name: "Sessions of ana" });
  expect(screen.queryByRole("list", { name: "Keys of ana" })).toBeNull();
  client.clear();
});

const rolesFixture = [
  {
    name: "operator",
    builtin: true,
    permissions: ["runs.stop", "secrets.update"],
  },
  { name: "user", builtin: true, permissions: ["secrets.use"] },
  { name: "viewer", builtin: true, permissions: ["runs.jobs.logs.get"] },
];
const permissionsFixture = [
  {
    name: "runs.stop",
    resource: "runs",
    verb: "stop",
    description: "Stop a run.",
  },
  {
    name: "secrets.update",
    resource: "secrets",
    verb: "write",
    description: "Write secret values.",
  },
  {
    name: "secrets.use",
    resource: "secrets",
    verb: "use",
    description: "Name a secret.",
  },
  {
    name: "runs.jobs.logs.get",
    resource: "runs.jobs.logs",
    verb: "get",
    description: "Read command output.",
  },
];

test("a new role lists the available permissions", async () => {
  server({
    "GET /api/v1/iam/roles": rolesFixture,
    "GET /api/v1/iam/permissions": permissionsFixture,
  });
  const client = identity("roles");
  fireEvent.click(await screen.findByRole("button", { name: "Add role" }));
  const listed = await screen.findByRole("dialog", { name: "Add a role" });
  const rows = within(listed).getAllByRole("checkbox").length;
  expect(rows, "one row per permission the server defines").toBe(
    permissionsFixture.length,
  );
  for (const permission of permissionsFixture) {
    expect(
      screen.getByText(permission.name),
      `the permission ${permission.name}`,
    ).toBeDefined();
  }
  client.clear();
});

test("roles display the complete server catalog without unsupported query controls", async () => {
  const manyRoles = Array.from({ length: 25 }, (_, i) => ({
    name: `role-${String(i).padStart(2, "0")}`,
    builtin: false,
    permissions: [],
  }));
  const calls = server({
    "GET /api/v1/iam/roles": manyRoles,
    "GET /api/v1/iam/permissions": [],
  });
  const client = identity("roles");
  await screen.findByRole("button", { name: "Open role role-24" });
  for (const role of manyRoles) {
    expect(
      screen.getByRole("button", { name: `Open role ${role.name}` }),
    ).toBeDefined();
  }
  expect(screen.queryByRole("navigation", { name: "Role pages" })).toBeNull();
  expect(screen.queryByRole("combobox", { name: "Filter" })).toBeNull();
  expect(
    calls.filter(
      (call) => call.method === "GET" && call.path === "/api/v1/iam/roles",
    ),
  ).toHaveLength(1);
  client.clear();
});

test("builtin role permissions are read-only and searchable", async () => {
  server({
    "GET /api/v1/iam/roles": rolesFixture,
    "GET /api/v1/iam/permissions": permissionsFixture,
  });
  const client = identity("roles");
  fireEvent.click(
    await screen.findByRole("button", { name: "Open role user" }),
  );
  const drawer = within(
    await screen.findByRole("dialog", { name: "Role user" }),
  );
  expect(drawer.getByText("secrets.use")).toBeTruthy();
  expect(drawer.queryByText("runs.stop")).toBeNull();
  expect(drawer.queryByRole("checkbox")).toBeNull();
  expect(drawer.queryByRole("button", { name: "Edit role" })).toBeNull();
  fireEvent.change(drawer.getByLabelText("Find a permission"), {
    target: { value: "secrets.use" },
  });
  expect(drawer.getByText("secrets.use")).toBeTruthy();
  expect(drawer.queryByRole("button", { name: "Save role" })).toBeNull();
  client.clear();
});

test("a custom role is created with a chosen set of permissions", async () => {
  const calls = server({
    "GET /api/v1/iam/roles": rolesFixture,
    "GET /api/v1/iam/permissions": permissionsFixture,
    "PUT /api/v1/iam/roles/release-approver": {
      name: "release-approver",
      builtin: false,
      permissions: ["runs.stop"],
    },
  });
  const client = identity("roles");
  await screen.findByRole("button", { name: "Open role operator" });
  fireEvent.click(screen.getByRole("button", { name: "Add role" }));

  const drawer = within(
    await screen.findByRole("dialog", { name: "Add a role" }),
  );
  fireEvent.change(drawer.getByLabelText("Name"), {
    target: { value: "release-approver" },
  });
  fireEvent.click(drawer.getByRole("checkbox", { name: /runs\.stop/ }));
  fireEvent.click(drawer.getByRole("button", { name: "Create role" }));

  await waitFor(() =>
    expect(
      screen
        .getAllByRole("status")
        .map((one) => one.textContent)
        .join(" "),
    ).toContain("Role release-approver created"),
  );
  const written = calls.find(
    (call) =>
      call.method === "PUT" &&
      call.path === "/api/v1/iam/roles/release-approver",
  );
  expect(written?.headers.get("If-None-Match")).toBe("*");
  expect(written?.body).toBe(JSON.stringify({ permissions: ["runs.stop"] }));
  client.clear();
});

test("builtin roles offer no edit or delete control", async () => {
  server({
    "GET /api/v1/iam/roles": rolesFixture,
    "GET /api/v1/iam/permissions": permissionsFixture,
  });
  const client = identity("roles");
  await screen.findByRole("button", { name: "Open role operator" });
  expect(screen.queryByRole("button", { name: "Edit permissions" })).toBeNull();
  expect(screen.queryByRole("button", { name: /^Delete role/ })).toBeNull();
  client.clear();
});

test("role names are listed without opening them when roles may not be read", async () => {
  const calls = server({
    "GET /api/v1/auth/me": { roles: [], permissions: ["iam.roles.list"] },
    "GET /api/v1/iam/roles": rolesFixture.map(({ name, builtin }) => ({
      name,
      builtin,
    })),
    "GET /api/v1/iam/permissions": permissionsFixture,
  });
  const client = identity("roles");
  await screen.findByText("operator");
  expect(
    screen.queryByRole("button", { name: "Open role operator" }),
  ).toBeNull();
  expect(screen.queryByRole("button", { name: "Add role" })).toBeNull();
  expect(
    screen.queryByRole("button", { name: "Actions for operator" }),
  ).toBeNull();
  expect(calls.some((call) => call.path.startsWith("/api/v1/iam/roles/"))).toBe(
    false,
  );
  client.clear();
});

test("an opened role reads its permissions from the role itself", async () => {
  const calls = server({
    "GET /api/v1/iam/roles": rolesFixture.map(({ name, builtin }) => ({
      name,
      builtin,
    })),
    "GET /api/v1/iam/roles/user": rolesFixture.find(
      (role) => role.name === "user",
    ),
    "GET /api/v1/iam/permissions": permissionsFixture,
  });
  const client = identity("roles");
  fireEvent.click(
    await screen.findByRole("button", { name: "Open role user" }),
  );
  const drawer = within(
    await screen.findByRole("dialog", { name: "Role user" }),
  );
  expect(drawer.getByText("secrets.use")).toBeTruthy();
  expect(calls.some((call) => call.path === "/api/v1/iam/roles/user")).toBe(
    true,
  );
  client.clear();
});

test("a secret is removed only when the confirmation is answered", async () => {
  const calls = server({
    "GET /api/v1/secrets": [
      { key: "token", updatedAt: "2026-01-01T10:00:00Z", etag: '"one"' },
    ],
  });
  const client = credentials("secrets");
  await screen.findByRole("button", { name: "Actions for token" });
  const confirm = vi.spyOn(window, "confirm").mockReturnValue(false);

  fireEvent.click(
    await screen.findByRole("button", { name: "Actions for token" }),
  );
  fireEvent.click(screen.getByRole("menuitem", { name: "Remove token" }));
  expect(confirm).toHaveBeenCalled();
  expect(
    calls.some((call) => call.method === "DELETE"),
    "whether it was deleted after the confirmation was refused",
  ).toBe(false);

  confirm.mockReturnValue(true);
  fireEvent.click(
    await screen.findByRole("button", { name: "Actions for token" }),
  );
  fireEvent.click(screen.getByRole("menuitem", { name: "Remove token" }));
  await waitFor(() =>
    expect(
      calls.some(
        (call) =>
          call.method === "DELETE" && call.path === "/api/v1/secrets/token",
      ),
    ).toBe(true),
  );
  confirm.mockRestore();
  client.clear();
});

test("secrets and registries are separate pages", async () => {
  server({
    "GET /api/v1/secrets": [
      { key: "token", updatedAt: "2026-01-01T10:00:00Z", etag: '"one"' },
    ],
    "GET /api/v1/registries": [
      {
        host: "registry.example",
        username: "builder",
        updatedAt: "2026-01-01T10:00:00Z",
        etag: '"one"',
      },
    ],
  });

  let client = credentials("secrets");
  await screen.findByRole("region", { name: "Secrets" });
  expect(
    screen.queryByRole("table", { name: "Configured registries" }),
  ).toBeNull();
  client.clear();
  cleanup();

  client = credentials("registries");
  const listed = await screen.findByRole("region", { name: "Registries" });
  expect(await within(listed).findByText("builder")).toBeDefined();
  client.clear();
});

test("a secret is added from the drawer, with the value stored exactly as typed", async () => {
  const calls = server({
    "GET /api/v1/secrets": [
      { key: "token", updatedAt: "2026-01-01T10:00:00Z", etag: '"one"' },
    ],
  });
  const client = credentials("secrets");
  await screen.findByRole("region", { name: "Secrets" });
  expect(
    screen.queryByLabelText("Value"),
    "the value field before the drawer is opened",
  ).toBeNull();

  fireEvent.click(await screen.findByRole("button", { name: "Add secret" }));
  const drawer = screen.getByRole("dialog", { name: "Add a secret" });
  fireEvent.change(within(drawer).getByLabelText("Name"), {
    target: { value: "google-credentials" },
  });
  // A JSON credential or a PEM key is pasted whole; the line breaks are part
  // of the secret.
  const pasted = '{\n  "type": "service_account",\n  "key": "line"\n}';
  fireEvent.change(within(drawer).getByLabelText("Value"), {
    target: { value: pasted },
  });
  fireEvent.click(within(drawer).getByRole("button", { name: "Save secret" }));

  await waitFor(() =>
    expect(screen.getByRole("status").textContent).toContain(
      "Secret google-credentials saved",
    ),
  );
  const written = calls.find(
    (call) =>
      call.method === "PUT" &&
      call.path === "/api/v1/secrets/google-credentials",
  );
  expect(written, "the write ordos received").toBeDefined();
  expect(
    JSON.parse(written?.body ?? "{}").value,
    "the value as ordos receives it",
  ).toBe(pasted);
  client.clear();
});

test("replacing a secret keeps its name and never shows the old value", async () => {
  const calls = server({
    "GET /api/v1/secrets": [
      { key: "token", updatedAt: "2026-01-01T10:00:00Z", etag: '"one"' },
    ],
  });
  const client = credentials("secrets");
  await screen.findByRole("region", { name: "Secrets" });
  fireEvent.click(
    await screen.findByRole("button", { name: "Actions for token" }),
  );
  fireEvent.click(screen.getByRole("menuitem", { name: "Edit token" }));

  const drawer = screen.getByRole("dialog", { name: "Replace token" });
  expect(
    within(drawer).queryByLabelText("Name"),
    "the name as something that could be edited",
  ).toBeNull();
  expect(within(drawer).getByText("token"), "the fixed name").toBeDefined();
  const value = within(drawer).getByLabelText(
    "New value",
  ) as HTMLTextAreaElement;
  expect(value.value, "what the drawer starts with").toBe("");
  expect(
    calls.some(
      (call) => call.path === "/api/v1/secrets/token" && call.method === "GET",
    ),
    "whether the existing value was fetched",
  ).toBe(false);

  fireEvent.change(value, { target: { value: "a-replacement" } });
  fireEvent.click(
    within(drawer).getByRole("button", { name: "Replace value" }),
  );
  await waitFor(() =>
    expect(screen.getByRole("status").textContent).toContain(
      "Secret token replaced",
    ),
  );
  expect(
    calls.some(
      (call) => call.method === "PUT" && call.path === "/api/v1/secrets/token",
    ),
    "the key the replacement was written under",
  ).toBe(true);
  expect(document.body.textContent).not.toContain("a-replacement");
  client.clear();
});

test("a registry is edited with its host fixed and a password that must be typed again", async () => {
  const calls = server({
    "GET /api/v1/registries": [
      {
        host: "registry.example",
        username: "builder",
        updatedAt: "2026-01-01T10:00:00Z",
        etag: '"one"',
      },
    ],
  });
  const client = credentials("registries");
  await screen.findByRole("region", { name: "Registries" });
  fireEvent.click(
    await screen.findByRole("button", { name: "Actions for registry.example" }),
  );
  fireEvent.click(
    screen.getByRole("menuitem", { name: "Edit registry.example" }),
  );

  const drawer = screen.getByRole("dialog", { name: "Edit registry.example" });
  expect(within(drawer).queryByLabelText("Host")).toBeNull();
  const account = within(drawer).getByLabelText("Account") as HTMLInputElement;
  expect(account.value, "the account ordos already holds").toBe("builder");
  const password = within(drawer).getByLabelText(
    "New registry password",
  ) as HTMLTextAreaElement;
  expect(password.value, "a password is never read back").toBe("");
  expect(password.required, "so it has to be typed again").toBe(true);

  fireEvent.change(account, { target: { value: "another-builder" } });
  fireEvent.change(password, { target: { value: "a-new-token" } });
  fireEvent.click(
    within(drawer).getByRole("button", { name: "Save registry" }),
  );

  await waitFor(() =>
    expect(screen.getByRole("status").textContent).toContain(
      "Registry registry.example replaced",
    ),
  );
  const written = calls.find(
    (call) =>
      call.method === "PUT" &&
      call.path === "/api/v1/registries/registry.example",
  );
  expect(JSON.parse(written?.body ?? "{}"), "what ordos receives").toEqual({
    username: "another-builder",
    password: "a-new-token",
  });
  client.clear();
});

test("a refused save leaves the drawer open with what was typed", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, options?: RequestInit) => {
      if (url.endsWith("/auth/me"))
        return Response.json({ permissions: ["secrets.update"] });
      if ((options?.method ?? "GET") === "GET") return new Response("[]");
      return new Response(
        JSON.stringify({
          errorCode: "INVALID_ARGUMENT",
          message: "invalid secret name",
          details: [
            {
              type: "field_violations",
              violations: [
                { field: "key", description: "the name is not allowed" },
              ],
            },
          ],
        }),
        { status: 400 },
      );
    }),
  );
  const client = credentials("secrets");
  await screen.findByRole("region", { name: "Secrets" });
  fireEvent.click(await screen.findByRole("button", { name: "Add secret" }));
  const drawer = screen.getByRole("dialog", { name: "Add a secret" });
  fireEvent.change(within(drawer).getByLabelText("Name"), {
    target: { value: "Bad Name" },
  });
  fireEvent.change(within(drawer).getByLabelText("Value"), {
    target: { value: "kept-while-the-name-is-fixed" },
  });
  fireEvent.click(within(drawer).getByRole("button", { name: "Save secret" }));

  const refusal = await within(drawer).findByRole("alert");
  expect(refusal.textContent, "what ordos refused").toContain(
    "the name is not allowed",
  );
  expect(
    (within(drawer).getByLabelText("Value") as HTMLTextAreaElement).value,
    "the value the operator typed",
  ).toBe("kept-while-the-name-is-fixed");
  expect(
    (within(drawer).getByLabelText("Name") as HTMLInputElement).value,
  ).toBe("Bad Name");
  client.clear();
});

test("escape closes the drawer and returns focus, but not while a save is in flight", async () => {
  let answer: ((response: Response) => void) | undefined;
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, options?: RequestInit) => {
      if (url.endsWith("/auth/me"))
        return Response.json({ permissions: ["secrets.update"] });
      if ((options?.method ?? "GET") === "GET") return new Response("[]");
      return new Promise<Response>((resolve) => {
        answer = resolve;
      });
    }),
  );
  const client = credentials("secrets");
  await screen.findByRole("region", { name: "Secrets" });
  const opener = await screen.findByRole("button", { name: "Add secret" });
  opener.focus();
  fireEvent.click(opener);

  let drawer = screen.getByRole("dialog", { name: "Add a secret" });
  fireEvent.change(within(drawer).getByLabelText("Name"), {
    target: { value: "held" },
  });
  fireEvent.change(within(drawer).getByLabelText("Value"), {
    target: { value: "held-value" },
  });
  fireEvent.click(within(drawer).getByRole("button", { name: "Save secret" }));

  // The browser raises cancel for Escape; a save in flight must refuse it.
  const duringSave = new Event("cancel", { cancelable: true });
  drawer.dispatchEvent(duringSave);
  expect(duringSave.defaultPrevented, "escape while saving").toBe(true);
  expect(
    within(drawer)
      .getByRole("button", { name: "Close" })
      .hasAttribute("disabled"),
    "the close button while saving",
  ).toBe(true);

  answer?.(new Response(null, { status: 204 }));
  await waitFor(() =>
    expect(screen.queryByRole("dialog", { name: "Add a secret" })).toBeNull(),
  );

  // Opened again, escape closes it and focus goes back to what opened it. The
  // drawer always handles its own close (so busy and dirty are honored), so
  // it prevents the browser's default and closes itself instead.
  fireEvent.click(opener);
  drawer = screen.getByRole("dialog", { name: "Add a secret" });
  const idle = new Event("cancel", { cancelable: true });
  drawer.dispatchEvent(idle);
  expect(idle.defaultPrevented, "escape when nothing is in flight").toBe(true);
  await waitFor(() =>
    expect(screen.queryByRole("dialog", { name: "Add a secret" })).toBeNull(),
  );
  expect(document.activeElement, "where focus returns").toBe(opener);
  client.clear();
});

test("a user row opens a preview and its name opens the full account page", async () => {
  const width = vi
    .spyOn(HTMLElement.prototype, "clientWidth", "get")
    .mockReturnValue(1000);
  try {
    server({
      "GET /api/v1/iam/users": [{ id: "ana", roles: [{ role: "viewer" }] }],
    });
    const client = identity("users");
    const name = await screen.findByRole("button", {
      name: "ana",
    });
    fireEvent.click(name.closest("tr")!);
    expect(screen.getByRole("button", { name: "Open full page" })).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Close preview" }));
    fireEvent.click(name);
    expect(screen.getByRole("region", { name: "Account ana" })).toBeTruthy();
    expect(screen.queryByRole("table")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: /Back to users/ }));
    expect(screen.getByRole("table")).toBeTruthy();
    client.clear();
  } finally {
    width.mockRestore();
  }
});

test("saved account details clear the dirty state without resetting the password", async () => {
  const calls = server({
    "GET /api/v1/auth/me": {
      permissions: ["iam.users.update", "iam.users.resetPassword"],
    },
    "GET /api/v1/iam/users": [
      { id: "ana", name: "Ana", enabled: true, roles: [] },
    ],
  });
  const client = identity("users");
  fireEvent.keyDown(
    await screen.findByRole("button", { name: "Actions for ana" }),
    { key: "Enter" },
  );
  fireEvent.click(await screen.findByRole("menuitem", { name: "Edit ana" }));
  fireEvent.change(await screen.findByLabelText("Name", { exact: true }), {
    target: { value: "Ana Smith" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Save account" }));
  await waitFor(() =>
    expect(
      (
        screen.getByRole("button", {
          name: "Save account",
        }) as HTMLButtonElement
      ).disabled,
    ).toBe(true),
  );
  expect(calls.find((call) => call.method === "PATCH")?.body).toBe(
    JSON.stringify({ name: "Ana Smith" }),
  );
  expect(calls.some((call) => call.path.endsWith(":resetPassword"))).toBe(
    false,
  );
  client.clear();
});

test("a role reader can inspect a custom role without editing it", async () => {
  server({
    "GET /api/v1/auth/me": {
      roles: [],
      permissions: ["iam.roles.list", "iam.roles.get"],
    },
    "GET /api/v1/iam/roles": [{ name: "ops", builtin: false }],
    "GET /api/v1/iam/roles/ops": {
      name: "ops",
      builtin: false,
      permissions: ["runs.stop"],
    },
    "GET /api/v1/iam/permissions": permissionsFixture,
  });
  const client = identity("roles");
  fireEvent.click(await screen.findByRole("button", { name: "Open role ops" }));
  const detail = within(
    await screen.findByRole("dialog", { name: "Role ops" }),
  );
  expect(detail.getByText("runs.stop")).toBeTruthy();
  expect(detail.queryByRole("button", { name: "Edit role" })).toBeNull();
  client.clear();
});

test("the role editor uses the permissions fetched after opening", async () => {
  const role = {
    name: "ops",
    builtin: false,
    permissions: ["runs.stop"],
    etag: '"first"',
  };
  const calls = server({
    "GET /api/v1/iam/roles": [{ name: role.name, builtin: false }],
    "GET /api/v1/iam/roles/ops": role,
    "GET /api/v1/iam/permissions": permissionsFixture,
  });
  const client = identity("roles");
  client.setQueryData(["roles", "ops"], {
    ok: true,
    value: { ...role, permissions: ["secrets.use"] },
  });
  fireEvent.click(await screen.findByRole("button", { name: "Open role ops" }));
  await screen.findByText("runs.stop");
  fireEvent.click(screen.getByRole("button", { name: "Edit role" }));
  expect(screen.getByRole("checkbox", { name: /runs\.stop/ })).toHaveProperty(
    "checked",
    true,
  );
  expect(screen.getByRole("checkbox", { name: /secrets\.use/ })).toHaveProperty(
    "checked",
    false,
  );
  client.setQueryData(["roles", "ops"], {
    ok: true,
    value: { ...role, permissions: [], etag: '"second"' },
  });
  fireEvent.click(screen.getByRole("checkbox", { name: /secrets\.use/ }));
  fireEvent.click(screen.getByRole("button", { name: "Save role" }));
  await waitFor(() =>
    expect(calls.find((c) => c.method === "PUT")?.headers.get("If-Match")).toBe(
      '"first"',
    ),
  );
  client.clear();
});

test("a failed role read can be retried without leaving the page", async () => {
  server({
    "GET /api/v1/iam/roles": rolesFixture,
    "GET /api/v1/iam/permissions": permissionsFixture,
  });
  const client = identity("roles");
  const open = await screen.findByRole("button", { name: "Open role user" });
  vi.mocked(fetch).mockRejectedValueOnce(new Error("offline"));
  fireEvent.click(open);
  fireEvent.click(await screen.findByRole("button", { name: "Retry" }));
  await screen.findByRole("dialog", { name: "Role user" });
  client.clear();
});

test("editing a name does not request sessions or keys without read permission", async () => {
  const calls = server({
    "GET /api/v1/auth/me": {
      roles: [],
      permissions: ["iam.serviceAccounts.list", "iam.serviceAccounts.update"],
    },
    "GET /api/v1/iam/serviceAccounts": [
      { id: "builder", name: "Builder", enabled: true, roles: [] },
    ],
  });
  const client = identity("services");
  fireEvent.click(
    await screen.findByRole("button", { name: "Actions for builder" }),
  );
  fireEvent.click(
    await screen.findByRole("menuitem", { name: "Edit builder" }),
  );
  await screen.findByLabelText("Name");
  expect(calls.some((call) => /\/(sessions|keys)$/.test(call.path))).toBe(
    false,
  );
  expect(screen.queryByText("Manage roles in IAM")).toBeNull();
  expect(screen.queryByText("Generate a key")).toBeNull();
  client.clear();
});

test("list-only access does not offer account or credential mutations", async () => {
  server({
    "GET /api/v1/auth/me": {
      permissions: ["iam.users.list", "secrets.list", "registries.list"],
    },
    "GET /api/v1/iam/users": [{ id: "ana", roles: [] }],
    "GET /api/v1/secrets": [
      { key: "token", updatedAt: "2026-01-01T10:00:00Z", etag: '"one"' },
    ],
    "GET /api/v1/registries": [
      {
        host: "example.org",
        username: "ci",
        updatedAt: "2026-01-01T10:00:00Z",
        etag: '"one"',
      },
    ],
  });
  const accounts = identity("users");
  fireEvent.click(
    await screen.findByRole("button", { name: "Actions for ana" }),
  );
  expect(screen.queryByRole("menuitem", { name: /Edit|Remove/ })).toBeNull();
  expect(screen.queryByRole("button", { name: "Add user" })).toBeNull();
  accounts.clear();
  cleanup();
  for (const [section, name] of [
    ["secrets", "token"],
    ["registries", "example.org"],
  ] as const) {
    const client = credentials(section);
    fireEvent.click(await screen.findByRole("button", { name }));
    expect(
      screen.queryByRole("button", { name: /^Add |^Actions for |^Edit$/ }),
    ).toBeNull();
    client.clear();
    cleanup();
  }
});

test.each(["reset password", "disable account", "remove key"])(
  "%s refreshes the account's active sessions",
  async (action) => {
    const service = action === "remove key";
    const kind = service ? "serviceAccounts" : "users";
    const sessions = [{
      id: "session",
      created: "2026-01-01T10:00:00Z",
      expires: "2026-01-01T22:00:00Z",
    }];
    server({
      "GET /api/v1/auth/me": {
        permissions: [
          ...fixturePermissions,
          "iam.users.update",
          "iam.users.resetPassword",
          "iam.serviceAccounts.keys.delete",
        ],
      },
      [`GET /api/v1/iam/${kind}`]: [
        { id: "ana", name: "Ana", enabled: true, roles: [] },
      ],
      [`GET /api/v1/iam/${kind}/ana/sessions`]: sessions,
      "GET /api/v1/iam/serviceAccounts/ana/keys": [{ id: "main" }],
    });
    const client = identity(service ? "services" : "users");
    const confirm = vi.spyOn(window, "confirm").mockReturnValue(true);
    try {
      fireEvent.click(await screen.findByRole("button", { name: "Actions for ana" }));
      fireEvent.click(await screen.findByRole("menuitem", { name: "Edit ana" }));
      await screen.findByText(/^ends /);
      sessions.length = 0;
      if (service) {
        fireEvent.click(await screen.findByRole("button", { name: "Remove key main" }));
      } else if (action === "disable account") {
        fireEvent.click(screen.getByLabelText("Enabled"));
        fireEvent.click(screen.getByRole("button", { name: "Save account" }));
      } else {
        fireEvent.change(screen.getByLabelText("New password"), {
          target: { value: "new-password" },
        });
        fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
      }
      await screen.findByText("No active sessions.");
    } finally {
      confirm.mockRestore();
      client.clear();
    }
  },
);

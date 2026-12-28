import { afterEach, expect, test, vi } from "vitest";
import {
  cleanup,
  fireEvent,
  render,
  renderHook,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { operationPermissions } from "../api/contract";
import { Navigation } from "./navigation";
import { PageAccess } from "./page-access";
import { pageAllowed, useAllowed } from "./permissions";
import type { RouteAccess } from "./permissions";

const routing = vi.hoisted(() => ({
  pathname: "/",
  search: {} as Record<string, unknown>,
  matches: [] as { staticData: RouteAccess }[],
}));
vi.mock("@tanstack/react-router", () => ({
  Link: ({ to, children, ...props }: { to: string; children?: ReactNode }) => (
    <a href={to} {...props}>
      {children}
    </a>
  ),
  useLocation: () => routing,
  useMatches: () => routing.matches,
  useRouter: () => ({
    routesByPath: {
      "/runs": { options: { staticData: { access: "list-runs" } } },
      "/iam/users": { options: { staticData: { access: "list-users" } } },
      "/credentials": {
        options: {
          staticData: {
            access: (search: Record<string, unknown>) =>
              search.section === "registries"
                ? "list-registries"
                : "list-secrets",
          },
        },
      },
    },
  }),
}));

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  routing.pathname = "/";
  routing.search = {};
  routing.matches = [];
});

function signedIn(permissions: string[]) {
  vi.stubGlobal(
    "fetch",
    vi.fn((url: string) =>
      Promise.resolve(
        url.endsWith("/auth/me")
          ? Response.json({ id: "ana", permissions })
          : Response.json([]),
      ),
    ),
  );
}

function wrapper({ children }: { children: ReactNode }) {
  return (
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      {children}
    </QueryClientProvider>
  );
}

test("operations are allowed from the permissions the contract declares for them", async () => {
  signedIn(["runs.list"]);
  const { result } = renderHook(() => useAllowed(), { wrapper });
  expect(result.current("list-runs")).toBeUndefined();
  await waitFor(() => expect(result.current("list-runs")).toBe(true));
  expect(operationPermissions["list-runs"]).toBe("runs.list");
  expect(result.current("start-run")).toBe(false);
  expect(result.current("list-runs", "start-run")).toBe(false);
  expect(operationPermissions["current-identity"]).toBeNull();
  expect(result.current("current-identity")).toBe(true);
});

test("a trial answers to its own permissions", async () => {
  signedIn(["trials.get"]);
  const { result } = renderHook(
    () => ({ can: useAllowed(), canOnTrial: useAllowed(true) }),
    { wrapper },
  );
  await waitFor(() =>
    expect(result.current.canOnTrial("read-run")).toBe(true),
  );
  const { can, canOnTrial } = result.current;
  expect(can("read-run")).toBe(false);
  expect(canOnTrial("stop-run")).toBe(false);
  expect(canOnTrial("list-runs")).toBe(false);
  const runPage = { runOrTrial: "read-run" as const };
  expect(pageAllowed(can, runPage, {}, canOnTrial)).toBe(true);
  expect(pageAllowed(can, "read-run", {}, canOnTrial)).toBe(false);
});

test("a page access is one operation, one of several, or chosen by its search", async () => {
  signedIn(["contexts.list"]);
  const { result } = renderHook(() => useAllowed(), { wrapper });
  const memories = {
    anyOf: ["list-memories", "list-context-memories"] as const,
  };
  const byElement = (search: Record<string, unknown>) =>
    search.element
      ? ("list-context-memories" as const)
      : ("list-memories" as const);
  expect(pageAllowed(result.current, { anyOf: [...memories.anyOf] }, {})).toBe(
    undefined,
  );
  await waitFor(() =>
    expect(
      pageAllowed(result.current, { anyOf: [...memories.anyOf] }, {}),
    ).toBe(true),
  );
  expect(pageAllowed(result.current, "list-memories", {})).toBe(false);
  expect(pageAllowed(result.current, byElement, { element: "ticket/1" })).toBe(true);
  expect(pageAllowed(result.current, byElement, {})).toBe(false);
  expect(pageAllowed(result.current, undefined, {})).toBe(true);
});

test("navigation offers only the pages whose route may open", async () => {
  signedIn(["runs.list", "registries.list"]);
  render(<Navigation path="/" />, { wrapper });
  const navigation = await screen.findByRole("navigation", {
    name: "ordos navigation",
  });
  await within(navigation).findByRole("link", { name: "Runs" });
  expect(
    within(navigation).getByRole("link", { name: "Overview" }),
  ).toBeTruthy();
  fireEvent.click(within(navigation).getByRole("button", { name: "IAM" }));
  fireEvent.click(within(navigation).getByRole("button", { name: "Project" }));
  expect(
    within(navigation).getByRole("link", { name: "Identity federations" }),
  ).toBeTruthy();
  expect(within(navigation).queryByRole("link", { name: "Users" })).toBeNull();
  expect(
    within(navigation).getByRole("link", { name: "Registries" }),
  ).toBeTruthy();
  expect(
    within(navigation).queryByRole("link", { name: "Secrets" }),
  ).toBeNull();
});

test("a page opened by its address without its access shows a refusal", async () => {
  signedIn(["runs.list"]);
  routing.matches = [
    { staticData: {} },
    { staticData: { access: "list-users" } },
  ];
  render(
    <PageAccess>
      <p>user list</p>
    </PageAccess>,
    { wrapper },
  );
  expect((await screen.findByRole("alert")).textContent).toBe(
    "You do not have permission to view this page.",
  );
  expect(screen.queryByText("user list")).toBeNull();
});

test("a page opens when its access is allowed or when it declares none", async () => {
  signedIn(["registries.list"]);
  routing.search = { section: "registries" };
  routing.matches = [
    {
      staticData: {
        access: (search) =>
          search.section === "registries" ? "list-registries" : "list-secrets",
      },
    },
  ];
  render(
    <PageAccess>
      <p>registries</p>
    </PageAccess>,
    { wrapper },
  );
  await screen.findByText("registries");
  cleanup();
  routing.matches = [{ staticData: {} }];
  render(
    <PageAccess>
      <p>overview</p>
    </PageAccess>,
    { wrapper },
  );
  expect(screen.getByText("overview")).toBeTruthy();
});

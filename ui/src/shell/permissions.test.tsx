import { afterEach, expect, test, vi } from "vitest";
import {
  cleanup,
  render,
  renderHook,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { operationPermissions } from "../api/contract";
import { DestinationGuard, Navigation, destinations } from "./navigation";
import { useAllowed } from "./permissions";

const location = vi.hoisted(() => ({ pathname: "/", search: {} }));
vi.mock("@tanstack/react-router", () => ({
  Link: ({ to, children, ...props }: { to: string; children?: ReactNode }) => (
    <a href={to} {...props}>
      {children}
    </a>
  ),
  useLocation: () => location,
}));

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  location.pathname = "/";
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

test("every destination names an operation of the contract", () => {
  for (const destination of destinations)
    if (destination.operation)
      expect(operationPermissions).toHaveProperty(destination.operation);
});

test("navigation offers only the pages whose operation the caller may call", async () => {
  signedIn(["runs.list"]);
  render(<Navigation path="/" />, { wrapper });
  const navigation = await screen.findByRole("navigation", {
    name: "ordos navigation",
  });
  await within(navigation).findByRole("link", { name: "Runs" });
  expect(
    within(navigation).getByRole("link", { name: "Overview" }),
  ).toBeTruthy();
  expect(
    within(navigation).queryByRole("link", { name: "Statistics" }),
  ).toBeNull();
  expect(within(navigation).queryByRole("link", { name: "Users" })).toBeNull();
  expect(
    within(navigation).queryByRole("link", { name: "Variables" }),
  ).toBeNull();
});

test("a page opened by its address without its operation shows a refusal", async () => {
  signedIn(["runs.list"]);
  location.pathname = "/iam/users";
  render(
    <DestinationGuard>
      <p>user list</p>
    </DestinationGuard>,
    { wrapper },
  );
  expect((await screen.findByRole("alert")).textContent).toBe(
    "You do not have permission to view this page.",
  );
  expect(screen.queryByText("user list")).toBeNull();
});

test("a page whose operation is allowed, or below a destination, is shown", async () => {
  signedIn(["iam.users.list"]);
  location.pathname = "/iam/users";
  render(
    <DestinationGuard>
      <p>user list</p>
    </DestinationGuard>,
    { wrapper },
  );
  await screen.findByText("user list");
  cleanup();
  signedIn([]);
  location.pathname = "/runs/run-1";
  render(
    <DestinationGuard>
      <p>one run</p>
    </DestinationGuard>,
    { wrapper },
  );
  expect(screen.getByText("one run")).toBeTruthy();
});

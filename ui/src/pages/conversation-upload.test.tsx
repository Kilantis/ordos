import { afterEach, expect, test, vi } from "vitest";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  Outlet,
  RouterProvider,
} from "@tanstack/react-router";
import { PageHeaderProvider } from "../shell/actions";
import { Conversations } from "./conversations";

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

test("an uploaded conversation opens without a warning about unsaved changes", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: string, options?: RequestInit) => {
      const url = new URL(input, "http://localhost");
      if (url.pathname.endsWith("/auth/me"))
        return Response.json({
          permissions: [
            "conversations.list",
            "conversations.get",
            "conversations.create",
          ],
        });
      return options?.method === "POST"
        ? Response.json({ id: "c2" }, { status: 201 })
        : Response.json({ items: [] });
    }),
  );
  const confirm = vi.fn(() => false);
  vi.stubGlobal("confirm", confirm);
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  const root = createRootRoute({
    component: () => (
      <QueryClientProvider client={client}>
        <PageHeaderProvider>
          <Outlet />
        </PageHeaderProvider>
      </QueryClientProvider>
    ),
  });
  const router = createRouter({
    routeTree: root.addChildren([
      createRoute({
        getParentRoute: () => root,
        path: "/conversations",
        component: () => <Conversations selection={{}} />,
      }),
      createRoute({
        getParentRoute: () => root,
        path: "/conversations/$conversation",
        component: () => <p>opened</p>,
      }),
    ]),
    history: createMemoryHistory({ initialEntries: ["/conversations"] }),
  });
  render(<RouterProvider router={router as never} />);
  fireEvent.click(
    await screen.findByRole("button", { name: "Upload a conversation" }),
  );
  const form = within(await screen.findByRole("dialog"));
  const type = (label: RegExp, value: string) =>
    fireEvent.change(form.getByLabelText(label), { target: { value } });
  type(/^Title/, "By hand");
  type(/^Element type/, "ticket");
  type(/^(Element ID|Element identifier|Identifier)/, "T-1");
  fireEvent.change(form.getByLabelText(/^Choose /), {
    target: { files: [new File(['{"role":"agent","text":"x"}'], "c.json")] },
  });
  fireEvent.click(form.getByRole("button", { name: "Upload" }));
  expect(await screen.findByText("opened")).toBeTruthy();
  expect(router.state.location.pathname).toBe("/conversations/c2");
  expect(confirm).not.toHaveBeenCalled();
});

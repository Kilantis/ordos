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
  Link,
  Outlet,
  RouterProvider,
} from "@tanstack/react-router";
import { ConfigurationSource } from "./configuration-source";
import { useConfigurationEditor } from "./configuration-editor";
import { ModeSwitch } from "../parts/mode-switch";

HTMLDialogElement.prototype.showModal = function () {
  this.open = true;
};
HTMLDialogElement.prototype.close = function () {
  this.open = false;
  this.dispatchEvent(new Event("close"));
};
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

function Editor() {
  const { yaml, showYaml, editStateChanged, guard } = useConfigurationEditor();
  return (
    <>
      {guard}
      <Link to="/variables">Other page</Link>
      <ModeSwitch yaml={yaml} show={showYaml} />
      {yaml ? (
        <ConfigurationSource
          subject="variables"
          editable
          onEditStateChange={editStateChanged}
        />
      ) : (
        <p>Form contents</p>
      )}
    </>
  );
}

function setup() {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () =>
      Response.json({
        files: {
          "variables.yaml": "type: variables\nvariables: {region: eu}\n",
        },
      }),
    ),
  );
  const root = createRootRoute({ component: Outlet });
  const index = createRoute({
    getParentRoute: () => root,
    path: "/",
    component: Editor,
  });
  const other = createRoute({
    getParentRoute: () => root,
    path: "/variables",
    component: () => <p>Destination</p>,
  });
  const router = createRouter({
    routeTree: root.addChildren([index, other]),
    history: createMemoryHistory({ initialEntries: ["/"] }),
  });
  render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  return router;
}

test("staying on a mode change preserves YAML; discarding switches", async () => {
  setup();
  fireEvent.click(await screen.findByRole("button", { name: "YAML" }));
  const source = await screen.findByLabelText("Content of variables.yaml");
  fireEvent.change(source, { target: { value: "unfinished YAML" } });
  fireEvent.click(screen.getByRole("button", { name: "Form" }));
  const asked = within(
    await screen.findByRole("dialog", { name: "Unsaved changes" }),
  );
  fireEvent.click(asked.getByRole("button", { name: "Stay here" }));
  expect(screen.queryByRole("dialog", { name: "Unsaved changes" })).toBeNull();
  expect((source as HTMLTextAreaElement).value).toBe("unfinished YAML");
  fireEvent.click(screen.getByRole("button", { name: "Form" }));
  fireEvent.click(
    within(
      await screen.findByRole("dialog", { name: "Unsaved changes" }),
    ).getByRole("button", { name: "Discard" }),
  );
  await screen.findByText("Form contents");
  fireEvent.click(screen.getByRole("button", { name: "YAML" }));
  expect(
    (
      (await screen.findByLabelText(
        "Content of variables.yaml",
      )) as HTMLTextAreaElement
    ).value,
  ).toContain("region: eu");
});

test("staying on navigation preserves edits; discarding leaves the page", async () => {
  const router = setup();
  fireEvent.click(await screen.findByRole("button", { name: "YAML" }));
  const source = await screen.findByLabelText("Content of variables.yaml");
  fireEvent.change(source, { target: { value: "unfinished YAML" } });
  fireEvent.click(screen.getByRole("link", { name: "Other page" }));
  fireEvent.click(
    within(
      await screen.findByRole("dialog", { name: "Unsaved changes" }),
    ).getByRole("button", { name: "Stay here" }),
  );
  expect(router.state.location.pathname).toBe("/");
  expect((source as HTMLTextAreaElement).value).toBe("unfinished YAML");
  fireEvent.click(screen.getByRole("link", { name: "Other page" }));
  fireEvent.click(
    within(
      await screen.findByRole("dialog", { name: "Unsaved changes" }),
    ).getByRole("button", { name: "Discard" }),
  );
  await screen.findByText("Destination");
});

import { afterEach, expect, test, vi } from "vitest";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { withRouter } from "../testing/router";
import { Parameters } from "./parameters";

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

function setup(writable = true) {
  const stored = {
    name: "ordos-board-ca",
    value: "line one\nline two\n",
    updatedAt: "2026-09-15T00:00:00Z",
    etag: '"one"',
  };
  const saved: string[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, options?: RequestInit) => {
      const path = new URL(url, "http://localhost").pathname;
      if (path.endsWith("/auth/me"))
        return Response.json({
          permissions: writable
            ? ["parameters.get", "parameters.update", "parameters.delete"]
            : ["parameters.get"],
        });
      if (path.endsWith("/parameters"))
        return Response.json([
          { name: stored.name, updatedAt: stored.updatedAt, etag: stored.etag },
        ]);
      if (path.endsWith("/parameters/ordos-board-ca") && options?.method === "PUT") {
        stored.value = JSON.parse(options.body as string).value;
        saved.push(stored.value);
        return new Response(null, { status: 204 });
      }
      if (path.endsWith("/parameters/ordos-board-ca")) return Response.json(stored);
      throw new Error(`Unexpected request ${path}`);
    }),
  );
  const cache = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  render(
    withRouter(
      <QueryClientProvider client={cache}>
        <Parameters />
      </QueryClientProvider>,
    ),
  );
  return { stored, saved };
}

test("an administrator reads and edits the exact multiline value", async () => {
  const { saved } = setup();
  fireEvent.click(await screen.findByRole("button", { name: "Open ordos-board-ca" }));
  fireEvent.click(await screen.findByRole("button", { name: "Edit" }));
  const value = await screen.findByLabelText("Value");
  await waitFor(() =>
    expect((value as HTMLTextAreaElement).value).toBe("line one\nline two\n"),
  );
  fireEvent.change(value, { target: { value: "  updated\nvalue\n" } });
  fireEvent.click(screen.getByRole("button", { name: "Save parameter" }));
  await screen.findByText("Parameter ordos-board-ca saved.");
  expect(saved).toEqual(["  updated\nvalue\n"]);
  fireEvent.click(screen.getByRole("button", { name: "Open ordos-board-ca" }));
  await waitFor(() =>
    expect(screen.getByLabelText("Value").textContent).toBe(
      "  updated\nvalue\n",
    ),
  );
});

test("a reader can inspect the value without edit controls", async () => {
  setup(false);
  fireEvent.click(await screen.findByRole("button", { name: "Open ordos-board-ca" }));
  const value = await screen.findByLabelText("Value");
  await waitFor(() => expect(value.textContent).toBe("line one\nline two\n"));
  expect(screen.queryByRole("button", { name: "Edit" })).toBeNull();
  expect(screen.queryByRole("button", { name: "Save parameter" })).toBeNull();
  expect(screen.queryByRole("button", { name: "Add parameter" })).toBeNull();
  expect(screen.queryByRole("button", { name: "Delete ordos-board-ca" })).toBeNull();
});

test("the list sends the granted prefix separately from the name filter", async () => {
  setup(false);
  const input = await screen.findByRole("combobox", { name: "Filter" });
  for (const value of ["prefix:Ordos-", "board"]) {
    fireEvent.change(input, { target: { value } });
    fireEvent.submit(input.closest("form")!);
  }
  await waitFor(() => {
    const urls = vi.mocked(fetch).mock.calls.map(([url]) => new URL(String(url), "http://localhost"));
    expect(urls.some(({ searchParams }) =>
      searchParams.get("prefix") === "Ordos-" && searchParams.get("name") === "board",
    )).toBe(true);
  });
});

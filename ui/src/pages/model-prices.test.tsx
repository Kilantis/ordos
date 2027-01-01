import { afterEach, expect, test, vi } from "vitest";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { ModelPrices } from "./model-prices";

vi.mock("@tanstack/react-router", () => ({
  useBlocker: () => ({ status: "idle" }),
}));
HTMLDialogElement.prototype.showModal = function () {
  this.open = true;
};
HTMLDialogElement.prototype.close = function () {
  this.open = false;
};
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

function page(write = true) {
  const fetch = vi.fn(async (url: string, init?: RequestInit) => {
    if (url.includes("/auth/me"))
      return Response.json({
        id: "operator",
        roles: [],
        permissions: [
          "models.list",
          ...(write ? ["models.update", "models.delete"] : []),
        ],
      });
    if (init?.method === "PUT")
      return Response.json(JSON.parse(String(init.body)));
    if (init?.method === "DELETE") return new Response(null, { status: 204 });
    return Response.json({
      items: [
        {
          model: "provider/model",
          etag: "original",
          currency: "USD",
          prices: { input: "0.000001", output: "12.340000", cache: "0" },
        },
      ],
    });
  });
  vi.stubGlobal("fetch", fetch);
  render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      <ModelPrices />
    </QueryClientProvider>,
  );
  return fetch;
}

test("readers see exact prices without write actions", async () => {
  page(false);
  await screen.findByText("provider/model");
  expect(screen.getByText("0.000001")).toBeDefined();
  expect(screen.queryByRole("button", { name: "Add model price" })).toBeNull();
  expect(
    screen.queryByRole("button", { name: "Actions for provider/model" }),
  ).toBeNull();
});

test("editing preserves decimal strings and unrelated categories", async () => {
  const fetch = page();
  fireEvent.click(
    await screen.findByRole("button", { name: "Actions for provider/model" }),
  );
  fireEvent.click(screen.getByRole("menuitem", { name: "Edit" }));
  fireEvent.change(screen.getByLabelText("Rate 1"), {
    target: { value: "0.000002" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Save model price" }));
  await waitFor(() =>
    expect(fetch.mock.calls.some(([, init]) => init?.method === "PUT")).toBe(
      true,
    ),
  );
  const call = fetch.mock.calls.find(([, init]) => init?.method === "PUT")!;
  expect(new Headers(call[1]?.headers).get("If-Match")).toBe('"original"');
  expect(JSON.parse(String(call[1]?.body))).toEqual({
    model: "provider/model",
    currency: "USD",
    prices: { input: "0.000002", output: "12.340000", cache: "0" },
  });
});

test("duplicate categories prevent replacing the price map", async () => {
  const fetch = page();
  fireEvent.click(
    await screen.findByRole("button", { name: "Actions for provider/model" }),
  );
  fireEvent.click(screen.getByRole("menuitem", { name: "Edit" }));
  fireEvent.change(screen.getByLabelText("Category 2"), {
    target: { value: "input" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Save model price" }));
  expect(await screen.findByRole("alert")).toHaveProperty(
    "textContent",
    "Each category must have a unique name.",
  );
  expect(fetch.mock.calls.some(([, init]) => init?.method === "PUT")).toBe(
    false,
  );
});

test("standard token categories are offered without pricing blank entries as free", async () => {
  const fetch = page();
  fireEvent.click(
    await screen.findByRole("button", { name: "Actions for provider/model" }),
  );
  fireEvent.click(screen.getByRole("menuitem", { name: "Edit" }));
  expect((screen.getByLabelText("Category 3") as HTMLInputElement).value).toBe(
    "cached-input",
  );
  expect((screen.getByLabelText("Rate 3") as HTMLInputElement).value).toBe("");
  fireEvent.click(screen.getByLabelText("Currency"));
  fireEvent.click(screen.getByRole("option", { name: "EUR" }));
  fireEvent.change(screen.getByLabelText("Rate 3"), { target: { value: "0" } });
  fireEvent.click(screen.getByRole("button", { name: "Add category" }));
  fireEvent.click(screen.getByRole("button", { name: "Save model price" }));
  await waitFor(() =>
    expect(fetch.mock.calls.some(([, init]) => init?.method === "PUT")).toBe(
      true,
    ),
  );
  const call = fetch.mock.calls.find(([, init]) => init?.method === "PUT")!;
  expect(new Headers(call[1]?.headers).get("If-Match")).toBe('"original"');
  expect(JSON.parse(String(call[1]?.body))).toEqual({
    model: "provider/model",
    currency: "EUR",
    prices: {
      input: "0.000001",
      output: "12.340000",
      "cached-input": "0",
      cache: "0",
    },
  });
});

test("creation is conditional without requiring permission to read individual models", async () => {
  const fetch = page();
  fireEvent.click(
    await screen.findByRole("button", { name: "Add model price" }),
  );
  fireEvent.change(screen.getByLabelText("Model"), {
    target: { value: "new" },
  });
  fireEvent.change(screen.getByLabelText("Rate 1"), { target: { value: "1" } });
  fireEvent.click(screen.getByRole("button", { name: "Save model price" }));
  await waitFor(() => {
    const call = fetch.mock.calls.find(([, init]) => init?.method === "PUT");
    expect(new Headers(call?.[1]?.headers).get("If-None-Match")).toBe("*");
  });
});

test("deletion requires the tariff shown in the confirmation", async () => {
  const fetch = page();
  fireEvent.click(
    await screen.findByRole("button", { name: "Actions for provider/model" }),
  );
  fireEvent.click(screen.getByRole("menuitem", { name: "Delete" }));
  fireEvent.click(screen.getByRole("button", { name: "Delete model price" }));
  await waitFor(() => {
    const call = fetch.mock.calls.find(([, init]) => init?.method === "DELETE");
    expect(new Headers(call?.[1]?.headers).get("If-Match")).toBe('"original"');
  });
});

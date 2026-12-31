import { QueryClientProvider } from "@tanstack/react-query";
import {
  createMemoryHistory,
  createRouter,
  RouterProvider,
} from "@tanstack/react-router";
import { cleanup, render } from "@testing-library/react";
import { onTestFinished, vi } from "vitest";
import { router } from "../router";
import { queryClient } from "../shell/queries";

// Render the application with its router and query cache; integration requests use a real server.

// jsdom needs these dialog methods; browser tests exercise native modal behavior.
if (
  typeof HTMLDialogElement !== "undefined" &&
  HTMLDialogElement.prototype.showModal === undefined
) {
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

export function renderPage(at: string) {
  onTestFinished(() => {
    cleanup();
    vi.unstubAllGlobals();
    queryClient.clear();
    document.title = "";
  });
  // Reset the previous page title before rendering the next test.
  document.title = "";

  // jsdom does not implement media queries or window scrolling.
  vi.stubGlobal("matchMedia", (query: string) => ({
    matches: false,
    media: query,
    addEventListener: () => {},
    removeEventListener: () => {},
  }));
  vi.stubGlobal("scrollTo", () => {});

  // Give each test an independent navigation history.
  const testRouter = createRouter({
    ...router.options,
    history: createMemoryHistory({ initialEntries: [at] }),
  });
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={testRouter} />
    </QueryClientProvider>,
  );
  return testRouter;
}

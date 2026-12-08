import { afterEach, expect, test, vi } from "vitest";
import { act, cleanup, render, screen } from "@testing-library/react";
import { AsyncTextDiff } from "./async-text-diff";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

test("changing versions cancels the previous comparison", () => {
  const workers: FakeWorker[] = [];
  class FakeWorker {
    onmessage?: (event: { data: unknown }) => void;
    postMessage = vi.fn();
    terminate = vi.fn();
    constructor() {
      workers.push(this);
    }
  }
  vi.stubGlobal("Worker", FakeWorker);
  const view = render(<AsyncTextDiff before="old" after="new" />);
  expect(workers[0].postMessage).toHaveBeenCalledWith({
    before: "old",
    after: "new",
  });
  act(() => workers[0].onmessage?.({ data: [{ type: "add", text: "new" }] }));
  expect(screen.getByText("new")).toBeTruthy();
  view.rerender(<AsyncTextDiff before="old" after="latest" />);
  expect(workers[0].terminate).toHaveBeenCalled();
  expect(screen.queryByText("new")).toBeNull();
  expect(workers[1].postMessage).toHaveBeenCalledWith({
    before: "old",
    after: "latest",
  });
  view.unmount();
  expect(workers[1].terminate).toHaveBeenCalled();
});

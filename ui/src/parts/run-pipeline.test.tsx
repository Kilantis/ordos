import { act, cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { useRunClock } from "./run-pipeline";
import { isRunTerminal } from "../api/run-summary";
import { elapsedSeconds } from "../format";
import type { Run } from "../api/api";

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

test("running and paused run durations advance locally and terminal runs stop ticking", () => {
  vi.useFakeTimers();
  vi.setSystemTime(new Date("2026-09-19T00:00:10Z"));
  const run: Run = {
    id: "one",
    workflow: { id: "build", revision: 1 },
    priority: 0,
    element: { type: "change", id: "1" },
    state: "running",
    createdAt: "2026-09-19T00:00:00Z",
    startedAt: "2026-09-19T00:00:00Z",
  };
  function Duration({ value }: { value: Run }) {
    useRunClock(!isRunTerminal(value));
    return <span>{elapsedSeconds(value.startedAt, value.endedAt)}</span>;
  }
  const view = render(<Duration value={run} />);
  expect(screen.getByText("10")).toBeDefined();
  act(() => vi.advanceTimersByTime(1000));
  expect(screen.getByText("11")).toBeDefined();
  view.rerender(<Duration value={{ ...run, state: "paused" }} />);
  act(() => vi.advanceTimersByTime(1000));
  expect(screen.getByText("12")).toBeDefined();
  view.rerender(
    <Duration
      value={{ ...run, state: "succeeded", endedAt: "2026-09-19T00:00:12Z" }}
    />,
  );
  expect(vi.getTimerCount()).toBe(0);
  act(() => vi.advanceTimersByTime(5000));
  expect(screen.getByText("12")).toBeDefined();
});

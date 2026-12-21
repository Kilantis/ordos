import { fireEvent, render, screen } from "@testing-library/react";
import { expect, onTestFinished, test, vi } from "vitest";
import { AboutDialog } from "./about";

test("the bug report includes the displayed UI revision and UTC build time", async () => {
  const writeText = vi.fn().mockResolvedValue(undefined);
  vi.stubGlobal("navigator", { clipboard: { writeText } });
  onTestFinished(() => {
    vi.unstubAllGlobals();
  });
  const close = vi.fn();
  render(
    <AboutDialog
      title="About ordos"
      version="abc1234-dirty"
      builtAt="2026-01-02T03:04:05.000Z"
      close={close}
    />,
  );
  expect(screen.getByText("abc1234-dirty")).toBeTruthy();
  expect(screen.getByText("2026-01-02 03:04:05.000 UTC")).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "Copy build information" }));
  expect(await screen.findByText("Build information copied.")).toBeTruthy();
  expect(writeText).toHaveBeenCalledWith(
    "ordos UI abc1234-dirty\nBuilt at 2026-01-02T03:04:05.000Z",
  );
  fireEvent.click(screen.getByRole("button", { name: "Close" }));
  expect(close).toHaveBeenCalled();
});

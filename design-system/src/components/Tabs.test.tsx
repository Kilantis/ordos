import { render, screen } from "@testing-library/react";
import { expect, test } from "vitest";
import { Tabs, tabId } from "../index";

test("separate tab sets associate panels with their own active tab", () => {
  render(<>
    <Tabs label="First" tabs={[{ key: "details", label: "First details" }]} active="details" onChange={() => {}}>First panel</Tabs>
    <Tabs label="Second" tabs={[{ key: "details", label: "Second details" }]} active="details" onChange={() => {}}>Second panel</Tabs>
  </>);
  const tabs = screen.getAllByRole("tab");
  expect(new Set(tabs.map(tab => tab.id)).size).toBe(2);
  for (const tab of tabs) {
    const panel = document.getElementById(tab.getAttribute("aria-controls")!);
    expect(panel?.getAttribute("aria-labelledby")).toBe(tab.id);
  }
});

test("tabs can label a panel rendered by the caller", () => {
  render(<>
    <Tabs id="run-views" panelId="run-content" label="Run views" tabs={[{ key: "overview", label: "Overview" }]} active="overview" onChange={() => {}} />
    <div id="run-content" role="tabpanel" aria-labelledby={tabId("run-views", "overview")}>Run content</div>
  </>);
  const tab = screen.getByRole("tab", { name: "Overview" });
  const panel = screen.getByRole("tabpanel", { name: "Overview" });
  expect(tab.getAttribute("aria-controls")).toBe(panel.id);
  expect(panel.getAttribute("aria-labelledby")).toBe(tab.id);
});

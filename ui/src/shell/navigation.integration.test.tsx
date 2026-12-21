import { expect, onTestFinished, test } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { setLanguage } from "../../../design-system/src/i18n";
import { renderPage } from "../testing/render";

test("section navigation keeps its hierarchy and compact sections open their links", async () => {
  renderPage("/");
  const navigation = await screen.findByRole("navigation", {
    name: "ordos navigation",
  });
  for (const name of [
    "Dashboard",
    "Workflows",
    "Content",
    "IAM",
    "Project",
    "Configuration",
  ]) {
    expect(within(navigation).getByRole("heading", { name })).toBeTruthy();
  }
  // Destinations are offered once the session's permissions are read.
  await within(navigation).findByRole("link", { name: "Overview" });
  const dashboard = within(navigation).getByRole("button", {
    name: "Dashboard",
  });
  expect(dashboard.getAttribute("aria-expanded")).toBe("true");
  fireEvent.click(dashboard);
  expect(
    within(navigation).queryByRole("link", { name: "Overview" }),
  ).toBeNull();
  fireEvent.click(
    within(navigation).getByRole("button", { name: "Content" }),
  );
  expect(within(navigation).getByRole("link", { name: "Memories" })).toBeTruthy();
  fireEvent.click(dashboard);
  expect(
    within(navigation).getByRole("link", { name: "Overview" }),
  ).toBeTruthy();
  expect(within(navigation).getByRole("link", { name: "Memories" })).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "Collapse navigation" }));
  expect(within(navigation).queryAllByRole("link")).toHaveLength(0);
  fireEvent.click(
    within(navigation).getByRole("button", { name: "Content" }),
  );
  const section = screen.getByRole("group", { name: "Content" });
  fireEvent.click(within(section).getByRole("link", { name: "Memories" }));
  await screen.findByRole("link", { name: "New memory" });
  expect(screen.queryByRole("group", { name: "Content" })).toBeNull();
  fireEvent.click(
    within(navigation).getByRole("button", { name: "Configuration" }),
  );
  fireEvent.keyDown(
    within(navigation).getByRole("button", { name: "Configuration" }),
    { key: "Escape" },
  );
  expect(screen.queryByRole("group", { name: "Configuration" })).toBeNull();
  await waitFor(() =>
    expect(document.activeElement).toBe(
      within(navigation).getByRole("button", { name: "Configuration" }),
    ),
  );
  fireEvent.click(screen.getByRole("button", { name: "Expand navigation" }));
  expect(
    within(navigation)
      .getByRole("button", { name: "Content" })
      .getAttribute("aria-expanded"),
  ).toBe("true");
  expect(
    within(navigation)
      .getByRole("link", { name: "Memories" })
      .getAttribute("aria-current"),
  ).toBe("page");
});

test("the language menu translates the interface", async () => {
  onTestFinished(() => setLanguage("en"));
  renderPage("/");
  await within(
    await screen.findByRole("navigation", { name: "ordos navigation" }),
  ).findByRole("link", { name: "Overview" });
  fireEvent.click(screen.getByRole("button", { name: "Language: English" }));
  fireEvent.click(screen.getByRole("menuitemradio", { name: "Français" }));
  const navigation = screen.getByRole("navigation", {
    name: "Navigation d'ordos",
  });
  expect(
    within(navigation).getByRole("link", { name: "Synthèse" }),
  ).toBeTruthy();
  expect(document.documentElement.lang).toBe("fr");
  fireEvent.click(screen.getByRole("button", { name: "Langue : Français" }));
  fireEvent.click(screen.getByRole("menuitemradio", { name: "English" }));
  expect(within(navigation).getByRole("link", { name: "Overview" })).toBeTruthy();
});

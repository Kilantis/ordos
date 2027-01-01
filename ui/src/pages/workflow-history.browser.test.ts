import { mkdir } from "node:fs/promises";
import { chromium } from "playwright-core";
import { expect, test } from "vitest";
import { draftId, signIn } from "../../tools/browser";

test("versions, their changes and read-only job navigation work on narrow and wide screens", async () => {
  const origin = process.env.ORDOS_SERVED_ORIGIN!;
  const browser = await chromium.launch({
    executablePath: process.env.ORDOS_CHROMIUM,
    args: ["--no-sandbox"],
  });
  const page = await browser.newPage({
    viewport: { width: 1440, height: 950 },
  });
  try {
    await signIn(page, origin);
    // A draft, so that the selector lists it apart from the published versions.
    await draftId(page);
    await mkdir("../tmp/browser-screens", { recursive: true });
    for (const width of [1440, 390]) {
      await page.setViewportSize({ width, height: 950 });
      await page.goto(`${origin}/statistics`);
      await page.getByText("Average cost per run", { exact: true }).waitFor();
      await page.screenshot({
        path: `../tmp/browser-screens/statistics-${width}.png`,
      });
      await page.goto(`${origin}/workflows?workflow=review`);
      await page.getByRole("tab", { name: "Diagram", exact: true }).waitFor();
      expect(
        await page.getByRole("button", { name: "Save to draft" }).count(),
        "the current version opens read-only",
      ).toBe(0);
      const selector = page
        .getByRole("navigation", { name: "Breadcrumb" })
        .getByRole("button", { name: /^Definitions shown/ });
      await selector.click();
      const menu = page.getByRole("dialog", { name: "Drafts and versions" });
      await menu.getByRole("button", { name: /^Draft/ }).waitFor();
      const current = menu.getByRole("button", { name: /^v\d+, current/ });
      await current.waitFor();
      await page.screenshot({
        path: `../tmp/browser-screens/versions-${width}.png`,
      });
      await current.click();
      expect(await selector.textContent()).toMatch(/^v\d+$/);
      if (width < 640) {
        // On a phone, comparing is in the section's menu.
        await page.getByRole("button", { name: "More actions" }).click();
        await page.getByRole("menuitem", { name: "Compare" }).click();
      } else
        await page
          .getByRole("button", { name: "Compare", exact: true })
          .click();
      await page.getByRole("combobox", { name: "Compared with" }).waitFor();
      await page.screenshot({
        path: `../tmp/browser-screens/changes-${width}.png`,
      });
      expect(
        await page.evaluate(() => document.documentElement.scrollWidth),
      ).toBeLessThanOrEqual(width);
      await page.getByRole("button", { name: "Back", exact: true }).click();
      // The current version, read-only: its job shows the fields of a draft's
      // job, disabled, without the buttons that change them.
      await page
        .getByRole("region", { name: "Steps" })
        .getByRole("button", { name: /^style/ })
        .first()
        .click();
      await page
        .getByRole("button", { name: "Environment & files", exact: true })
        .click();
      await page.getByText("Environment", { exact: true }).waitFor();
      expect(
        await page.getByRole("button", { name: "+ environment" }).count(),
      ).toBe(0);
      await page
        .getByRole("button", { name: "Resource access", exact: true })
        .click();
      expect(
        await page
          .getByRole("combobox", { name: "Files read mode", exact: true })
          .isDisabled(),
      ).toBe(true);
      expect(
        await page.getByRole("button", { name: "Add secret" }).count(),
      ).toBe(0);
      await page.screenshot({
        path: `../tmp/browser-screens/access-${width}.png`,
      });
      expect(
        await page.evaluate(() => document.documentElement.scrollWidth),
      ).toBeLessThanOrEqual(width);
    }
  } finally {
    await browser.close();
  }
}, 90000);

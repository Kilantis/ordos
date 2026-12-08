import { draftId, signIn } from "../../tools/browser";
import { expect, test } from "vitest";
import { chromium } from "playwright-core";
import { mkdirSync } from "node:fs";
import { join } from "node:path";

test("objects uploads, previews and deletes an object across viewport sizes", async () => {
  const origin = process.env.ORDOS_SERVED_ORIGIN!;
  const browser = await chromium.launch({
    executablePath: process.env.ORDOS_CHROMIUM,
    args: ["--no-sandbox"],
  });
  const page = await browser.newPage();
  page.setDefaultTimeout(10000);
  const errors: string[] = [];
  page.on("pageerror", (error) => errors.push(error.message));
  try {
    await signIn(page, origin);
    await page.goto(`${origin}/files?scope=project`);
    await page
      .getByRole("button", { name: "Upload file", exact: true })
      .click();
    await page
      .getByRole("dialog")
      .getByLabel("Choose file", { exact: true })
      .setInputFiles({
        name: "browser-check.txt",
        mimeType: "text/plain",
        buffer: Buffer.from("Objects browser proof"),
      });
    await page.getByRole("button", { name: "Upload", exact: true }).click();
    await page
      .getByRole("button", { name: "browser-check.txt", exact: true })
      .click();
    await page.getByText("Objects browser proof", { exact: true }).waitFor();
    for (const width of [1440, 768, 390]) {
      await page.setViewportSize({ width, height: 1000 });
      expect(
        await page.evaluate(() => document.documentElement.scrollWidth),
      ).toBeLessThanOrEqual(width);
      if (process.env.ORDOS_SCREENSHOT_DIR) {
        mkdirSync(process.env.ORDOS_SCREENSHOT_DIR, { recursive: true });
        await page.screenshot({
          path: join(process.env.ORDOS_SCREENSHOT_DIR, `objects-${width}.png`),
          fullPage: true,
        });
      }
    }
    await page
      .getByRole("dialog", { name: "Preview browser-check.txt", exact: true })
      .getByRole("button", { name: "Back", exact: true })
      .click();
    await page
      .getByRole("button", { name: "Actions for browser-check.txt", exact: true })
      .click();
    await page.getByRole("menuitem", { name: "Delete", exact: true }).click();
    await page
      .getByRole("button", { name: "Delete object", exact: true })
      .click();
    await page
      .getByRole("button", { name: "browser-check.txt", exact: true })
      .waitFor({ state: "detached" });
    await page.setViewportSize({ width: 1440, height: 1000 });
    // The access checkboxes appear in a draft; a published version reads only.
    await page.goto(
      `${origin}/workflows?workflow=review&draft=${await draftId(page)}`,
    );
    await page
      .getByRole("region", { name: "Steps" })
      .getByRole("button", { name: /^read/ })
      .click();
    await page
      .getByRole("button", { name: "Resource access", exact: true })
      .click();
    expect(
      await page
        .getByLabel("Objects write output", { exact: true })
        .isChecked(),
    ).toBe(true);
    if (process.env.ORDOS_SCREENSHOT_DIR) {
      await page.screenshot({
        path: join(process.env.ORDOS_SCREENSHOT_DIR, "resource-access-1440.png"),
        fullPage: true,
      });
    }
    expect(errors).toEqual([]);
  } finally {
    await browser.close();
  }
}, 60000);

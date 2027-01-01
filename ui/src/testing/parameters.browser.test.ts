import { signIn } from "../../tools/browser";
import { expect, test } from "vitest";
import { chromium } from "playwright-core";
import { mkdirSync } from "node:fs";
import { join } from "node:path";

test("the embedded interface creates, reads, edits and deletes a multiline parameter", async () => {
  const browser = await chromium.launch({
    executablePath: process.env.ORDOS_CHROMIUM,
    args: ["--no-sandbox"],
  });
  try {
    const page = await browser.newPage({
      viewport: { width: 1280, height: 900 },
    });
    page.setDefaultTimeout(10_000);
    const origin = process.env.ORDOS_SERVED_ORIGIN!;
    await signIn(page, origin);
    await page.goto(`${origin}/parameters`);
    await page
      .getByRole("button", { name: "Add parameter", exact: true })
      .click();
    const dialog = page.getByRole("dialog");
    await dialog.getByLabel("Name", { exact: true }).fill("browser-parameter");
    await dialog
      .getByLabel("Value", { exact: true })
      .fill("host ssh-ed25519 public-key\nsecond host\n");
    await dialog.getByRole("button", { name: "Save parameter" }).click();
    await page
      .getByText("Parameter browser-parameter saved.", { exact: true })
      .waitFor();
    await page.reload();
    await page
      .locator(".credential-preview")
      .filter({ hasText: "host ssh-ed25519 public-key" })
      .waitFor();
    await page.getByRole("button", { name: "Open browser-parameter" }).click();
    expect(
      await dialog.getByLabel("Value", { exact: true }).textContent(),
    ).toBe("host ssh-ed25519 public-key\nsecond host\n");
    await dialog.getByRole("button", { name: "Edit", exact: true }).click();
    await dialog
      .getByLabel("Value", { exact: true })
      .fill("  modified\nsecond line\n");
    await dialog.getByRole("button", { name: "Save parameter" }).click();
    await page
      .getByText("Parameter browser-parameter saved.", { exact: true })
      .waitFor();
    await page.reload();
    await page.getByRole("button", { name: "Open browser-parameter" }).click();
    await dialog.getByLabel("Value", { exact: true }).waitFor();
    expect(
      await dialog.getByLabel("Value", { exact: true }).textContent(),
    ).toBe("  modified\nsecond line\n");
    if (process.env.ORDOS_BROWSER_SCREENSHOTS) {
      mkdirSync(process.env.ORDOS_BROWSER_SCREENSHOTS, { recursive: true });
      await page.screenshot({
        path: join(process.env.ORDOS_BROWSER_SCREENSHOTS, "parameters.png"),
        fullPage: true,
      });
    }
    await dialog.getByRole("button", { name: "Close", exact: true }).click();
    page.on("dialog", (question) => question.accept());
    await page
      .getByRole("button", {
        name: "Actions for browser-parameter",
        exact: true,
      })
      .click();
    await page.getByRole("menuitem", { name: "Delete", exact: true }).click();
    await page
      .getByText("Parameter browser-parameter deleted.", { exact: true })
      .waitFor();
  } finally {
    await browser.close();
  }
}, 60000);

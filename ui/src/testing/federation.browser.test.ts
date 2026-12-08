import { signIn } from "../../tools/browser";
import { expect, test } from "vitest";
import { chromium } from "playwright-core";
import { mkdirSync } from "node:fs";
import { join } from "node:path";

test("a federation can be created with identity and attribute templates", async () => {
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
    await page.goto(`${origin}/iam/federations`);
    await page
      .getByRole("button", { name: "Add federation", exact: true })
      .click();
    const dialog = page.getByRole("dialog");
    await dialog
      .getByLabel("Identifier", { exact: true })
      .fill("browser-check");
    await dialog
      .getByLabel("Issuer", { exact: true })
      .fill("https://identity.example.com");
    await dialog
      .getByLabel("Audiences", { exact: true })
      .fill("https://ordos.example.com");
    await dialog
      .getByLabel("Identity template", { exact: true })
      .fill("{{repository}}:{{ref}}");
    await dialog
      .getByRole("button", { name: "Add attribute", exact: true })
      .click();
    await dialog.locator("#attr-name-0").fill("target");
    await dialog
      .getByLabel("Value template", { exact: true })
      .fill("{{repository}}_{{ref}}");
    await dialog
      .getByRole("button", { name: "Create federation", exact: true })
      .click();
    await page
      .getByText("Federation browser-check created.", { exact: true })
      .waitFor();
    await page.reload();
    await page
      .getByRole("button", { name: "Open browser-check", exact: true })
      .click();
    expect(await dialog.getByRole("textbox").count()).toBe(0);
    await dialog
      .getByRole("button", { name: "Edit federation", exact: true })
      .click();
    expect(await dialog.getByLabel("Identity template").inputValue()).toBe(
      "{{repository}}:{{ref}}",
    );
    expect(await dialog.getByLabel("Value template").inputValue()).toBe(
      "{{repository}}_{{ref}}",
    );
    if (process.env.ORDOS_BROWSER_SCREENSHOTS) {
      mkdirSync(process.env.ORDOS_BROWSER_SCREENSHOTS, { recursive: true });
      await dialog.getByLabel("Identity template").scrollIntoViewIfNeeded();
      await page.screenshot({
        path: join(
          process.env.ORDOS_BROWSER_SCREENSHOTS,
          "federation-mapping.png",
        ),
        fullPage: true,
      });
    }
    page.on("dialog", (question) => question.accept());
    await dialog
      .getByRole("button", { name: "Delete federation", exact: true })
      .click();
    await page
      .getByText("No federation configured.", { exact: true })
      .waitFor();
  } finally {
    await browser.close();
  }
}, 60000);

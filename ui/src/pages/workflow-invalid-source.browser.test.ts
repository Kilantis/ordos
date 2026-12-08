import { draftId, signIn } from "../../tools/browser";
import { test } from "vitest";
import { chromium } from "playwright-core";
import assert from "node:assert/strict";

test("invalid source disables structural mutations while preserving navigation and mobile actions", async () => {
  const origin = process.env.ORDOS_SERVED_ORIGIN!;
  const browser = await chromium.launch({
    executablePath: process.env.ORDOS_CHROMIUM,
    args: ["--no-sandbox"],
  });
  try {
    const page = await browser.newPage({
      viewport: { width: 360, height: 1000 },
    });
    page.setDefaultTimeout(10000);

    await signIn(page, origin);
    // A workflow opens editable in a draft.
    await page.goto(
      `${origin}/workflows?workflow=review&draft=${await draftId(page)}`,
    );
    await page.getByRole("button", { name: "YAML", exact: true }).click();
    const valid = await page.getByLabel("Selection YAML").inputValue();
    await page.getByLabel("Selection YAML").fill("steps: [broken");
    // YAML replaces the views; the form brings the diagram back, read only
    // while the source is invalid.
    await page.getByRole("button", { name: "Form", exact: true }).click();
    const steps = page.getByRole("region", { name: "Steps" });
    assert.equal(
      await steps.getByRole("button", { name: "Add a step" }).count(),
      0,
      "adding a step is withheld while the source is invalid",
    );
    for (const width of [320, 360, 390, 1440]) {
      await page.setViewportSize({ width, height: 1000 });
      assert(
        (await page.evaluate(() => document.documentElement.scrollWidth)) <=
          width,
      );
      const save = await page
        .getByRole("button", { name: "Save to draft", exact: true })
        .boundingBox();
      const more = await page
        .getByRole("button", { name: "More actions", exact: true })
        .boundingBox();
      assert(save && more);
      assert(save.x + save.width <= width && more.x + more.width <= width);
    }
    await page.setViewportSize({ width: 360, height: 1000 });
    await steps
      .getByRole("button", { name: "Read step triage", exact: true })
      .click();
    assert.equal(
      await page.getByRole("button", { name: "Delete the step" }).count(),
      0,
      "a step cannot change while the source is invalid",
    );
    await page.getByRole("button", { name: "Back", exact: true }).click();
    await page.getByRole("button", { name: "YAML", exact: true }).click();
    assert.equal(
      await page.getByLabel("Selection YAML").inputValue(),
      "steps: [broken",
    );
    await page.getByLabel("Selection YAML").fill(valid);
    await page.getByRole("button", { name: "Form", exact: true }).click();
    await steps
      .getByRole("button", { name: "Change step triage", exact: true })
      .click();
    const panel = page.getByRole("region", { name: "Step triage" });
    await panel.getByRole("combobox", { name: "Add a job…" }).click();
    await page.getByRole("option", { name: "New job", exact: true }).click();
    await page.getByRole("button", { name: "Back", exact: true }).click();
    await steps.getByRole("button", { name: /^job-/ }).waitFor();
  } finally {
    await browser.close();
  }
}, 60000);

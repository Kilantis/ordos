import { draftId, signIn } from "../../tools/browser";
import { expect, test } from "vitest";
import { chromium } from "playwright-core";

test("the diagram, its step panel and the YAML save form edits and retain invalid YAML across views", async () => {
  const origin = process.env.ORDOS_SERVED_ORIGIN!;
  const browser = await chromium.launch({
    executablePath: process.env.ORDOS_CHROMIUM,
    args: ["--no-sandbox"],
  });
  const page = await browser.newPage({
    viewport: { width: 1440, height: 1000 },
  });
  page.setDefaultTimeout(15000);
  try {
    await signIn(page, origin);
    const draft = await draftId(page);
    await page.goto(`${origin}/workflows?workflow=new&draft=${draft}`);
    const name = `sections-${Date.now()}`;
    await page
      .getByRole("textbox", { name: "Identifier", exact: true })
      .fill(name);
    const steps = page.getByRole("region", { name: "Steps" });
    await steps
      .getByRole("button", { name: "Change step Unnamed step", exact: true })
      .click();
    await page
      .getByRole("complementary", { name: "Step Unnamed step" })
      .getByRole("textbox", { name: "Name", exact: true })
      .fill("build");
    await steps.getByRole("button", { name: /^Unnamed job/ }).click();
    await page.getByLabel("Job name", { exact: true }).fill("compile");
    await page
      .getByLabel("Container image", { exact: true })
      .fill("alpine:3.21");
    await page
      .getByRole("button", { name: "Add command", exact: true })
      .click();
    await page.getByLabel("Command 1", { exact: true }).fill("echo hello");
    await page
      .getByRole("button", { name: "Save to draft", exact: true })
      .click();
    await page.waitForURL((url) => url.searchParams.get("workflow") === name);
    await page.reload();
    // In a draft, a saved workflow reopens editable.
    await steps.getByRole("button", { name: /^compile/ }).click();
    expect(
      await page.getByLabel("Command 1", { exact: true }).inputValue(),
    ).toBe("echo hello");
    // YAML replaces the views; invalid YAML is kept and blocks saving.
    await page.getByRole("button", { name: "YAML", exact: true }).click();
    const valid = await page.getByLabel("Selection YAML").inputValue();
    await page.getByLabel("Selection YAML").fill("steps: [broken");
    await page.getByRole("button", { name: "Form", exact: true }).click();
    expect(
      await page
        .getByRole("button", { name: "Save to draft", exact: true })
        .isDisabled(),
    ).toBe(true);
    await page.getByRole("button", { name: "YAML", exact: true }).click();
    expect(await page.getByLabel("Selection YAML").inputValue()).toBe(
      "steps: [broken",
    );
    await page.getByLabel("Selection YAML").fill(valid);
    await page.getByRole("button", { name: "Form", exact: true }).click();
    await page.getByRole("tab", { name: "Triggers", exact: true }).click();
    expect(
      await page.getByText("No incoming trigger configured.").isVisible(),
    ).toBe(true);
    await page.getByRole("tab", { name: "Diagram", exact: true }).click();
    for (const width of [390, 1440]) {
      await page.setViewportSize({ width, height: 1000 });
      expect(
        await page.evaluate(() => document.documentElement.scrollWidth),
      ).toBeLessThanOrEqual(width);
      const yaml = await page
        .getByRole("button", { name: "YAML", exact: true })
        .boundingBox();
      expect(yaml).not.toBeNull();
      expect(yaml!.x + yaml!.width).toBeLessThanOrEqual(width);
    }
  } finally {
    await browser.close();
  }
}, 60000);

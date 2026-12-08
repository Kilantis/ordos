import { draftId, signIn } from "../../tools/browser";
import { expect, test } from "vitest";
import { chromium } from "playwright-core";

test("agent instructions use the available width with either navigation state", async () => {
  const origin = process.env.ORDOS_SERVED_ORIGIN!;
  const browser = await chromium.launch({
    executablePath: process.env.ORDOS_CHROMIUM,
    args: ["--no-sandbox"],
  });
  const page = await browser.newPage();
  page.setDefaultTimeout(10000);
  try {
    await signIn(page, origin);
    // A workflow opens editable in a draft.
    await page.goto(
      `${origin}/workflows?workflow=review&draft=${await draftId(page)}`,
    );
    await page
      .getByRole("region", { name: "Steps" })
      .getByRole("button", { name: /^style/ })
      .click();
    await page.getByRole("button", { name: /AI agent/ }).click();
    const body = page.getByRole("textbox", {
      name: "Prompt document",
      exact: true,
    });
    await body.fill(
      "# Task\nReview the change.\n# Result\nReport concrete findings.",
    );
    for (const width of [1440, 1024, 768, 390]) {
      await page.setViewportSize({ width, height: 1000 });
      await page.waitForFunction(
        (mobile) =>
          document.querySelector(".ds-app")?.hasAttribute("data-mobile") ===
          mobile,
        width <= 640,
      );
      const states =
        width > 640 ? ["Collapse navigation", "Expand navigation"] : ["mobile"];
      for (const state of states) {
        const toggle = page.getByRole("button", { name: state, exact: true });
        if (state !== "mobile") await toggle.click();
        const size = await body.evaluate((node) => ({
          width: node.getBoundingClientRect().width,
          parent: node.closest(".prompt-editor")!.getBoundingClientRect().width,
        }));
        expect(size.width, `${width}px, ${state}`).toBeGreaterThan(
          size.parent * 0.8,
        );
        expect(await page.locator(".prompt-outline").count()).toBe(0);
        expect(
          await page.evaluate(() => document.documentElement.scrollWidth),
        ).toBeLessThanOrEqual(width);
      }
    }
    await page
      .getByRole("button", { name: "Expand editor", exact: true })
      .click();
    await page.getByRole("button", { name: "Result", exact: true }).click();
    await page
      .getByRole("textbox", { name: "Writing: Result", exact: true })
      .fill("# Result\nOnly verified findings.\n");
    await page
      .getByRole("button", { name: "Close expanded editor", exact: true })
      .click();
    expect(await body.inputValue()).toBe(
      "# Task\nReview the change.\n# Result\nOnly verified findings.\n",
    );
  } finally {
    await browser.close();
  }
}, 60000);

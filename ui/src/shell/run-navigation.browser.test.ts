import { signIn } from "../../tools/browser";
import { expect, test } from "vitest";
import { chromium, type Page } from "playwright-core";

test("run navigation preserves its collection across attempts, reloads and browser back", async () => {
  const origin = process.env.ORDOS_SERVED_ORIGIN!;
  const browser = await chromium.launch({
    executablePath: process.env.ORDOS_CHROMIUM,
    args: ["--no-sandbox"],
  });
  try {
    const page = await browser.newPage();
    await signIn(page, origin);
    await releaseFailed(page);
    for (const width of [390, 1440]) {
      await page.setViewportSize({ width, height: 900 });
      await page.goto(`${origin}/`);
      const recent = page
        .locator("section")
        .filter({ has: page.getByRole("heading", { name: "Recent runs" }) });
      await recent.getByRole("button", { name: /^Failed/ }).click();
      await recent.getByRole("link", { name: "tag/v2-4-0" }).click();
      await page.getByRole("link", { name: "← Back to overview" }).waitFor();
      const runPath = new URL(page.url()).pathname;
      await page.getByRole("tab", { name: "Resources", exact: true }).click();
      await page.reload();
      expect(
        await page
          .getByRole("tab", { name: "Resources", exact: true })
          .getAttribute("aria-selected"),
      ).toBe("true");
      await page.getByRole("tab", { name: "Overview", exact: true }).click();

      const sequence = page.getByRole("navigation", {
        name: "Execution sequence",
      });
      await sequence.getByRole("button", { name: /build/ }).click();
      await sequence.getByRole("link").first().click();
      await page.getByRole("link", { name: "Run", exact: true }).waitFor();
      await page.reload();
      const trail = page.getByRole("navigation", { name: "Breadcrumb" });
      expect(
        await trail
          .getByRole("link", {
            name: "Overview",
            exact: true,
            includeHidden: true,
          })
          .getAttribute("href"),
      ).toBe("/?period=7d");
      await page.getByRole("link", { name: "Run", exact: true }).click();
      await page.getByRole("link", { name: "← Back to overview" }).click();
      await page.waitForURL(`${origin}/?period=7d`);
      await page.goBack();
      await page.getByRole("link", { name: "← Back to overview" }).waitFor();

      await page.goto(`${origin}/runs?workflow=release`);
      await page
        .getByRole("row")
        .filter({ hasText: "tag/v2-4-0" })
        .getByRole("link", { name: "View", exact: true })
        .click();
      await page.getByRole("link", { name: "← Back to runs" }).waitFor();
      await page.reload();
      await trail.getByRole("link", { name: "Runs", exact: true }).click();
      await page
        .getByRole("button", { name: "Remove filter Workflow:release" })
        .waitFor();
      if (width === 1440) {
        await page.setViewportSize({ width, height: 500 });
        await page.goto(`${origin}/runs`);
        await page
          .getByRole("row")
          .filter({
            has: page.getByRole("link", { name: "View", exact: true }),
          })
          .first()
          .locator(".run-element")
          .click();
        const panel = page.getByRole("complementary", {
          name: "Run preview",
          exact: true,
        });
        await panel.waitFor();
        const divider = panel.getByRole("separator");
        const initial = Number(await divider.getAttribute("aria-valuenow"));
        await divider.focus();
        await divider.press("ArrowLeft");
        expect(Number(await divider.getAttribute("aria-valuenow"))).toBe(
          initial + 16,
        );
        const measure = () =>
          page.evaluate(() => ({
            left: document.querySelector("tbody tr")!.getBoundingClientRect()
              .top,
            right: document
              .querySelector(".ds-preview__body")!
              .getBoundingClientRect().top,
          }));
        const body = page.locator(".ds-app__body");
        const overflow = await body.evaluate((element) => {
          element.scrollTop = 0;
          return element.scrollHeight - element.clientHeight;
        });
        expect(
          overflow,
          "the short desktop viewport requires scrolling",
        ).toBeGreaterThan(0);
        const before = await measure();
        const scrolled = await body.evaluate((element) => {
          element.scrollTop = 100;
          return element.scrollTop;
        });
        expect(scrolled).toBeGreaterThan(0);
        const after = await measure();
        expect(before.left - after.left).toBeGreaterThan(0);
        expect(before.left - after.left).toBeCloseTo(
          before.right - after.right,
          0,
        );
      }
      await page.goto(origin + runPath);
      expect(
        await page
          .getByRole("link", { name: "← Back to runs" })
          .getAttribute("href"),
      ).toBe("/runs");
    }
  } finally {
    await browser.close();
  }
}, 180000);

// The seed starts the release run without waiting for it: wait until its
// worker crash has failed it, so the overview lists it among failed runs.
async function releaseFailed(page: Page): Promise<void> {
  let seen = "";
  for (const deadline = Date.now() + 120000; Date.now() < deadline;) {
    const states = await page.evaluate(async () => {
      const answer = await fetch(
        "/api/v1/runs?workflow=release&element=tag&id=v2-4-0&limit=5",
      );
      if (!answer.ok) return [`HTTP ${answer.status}`];
      const list = (await answer.json()) as { runs: { state: string }[] };
      return list.runs.map((run) => run.state);
    });
    if (states.includes("failed")) return;
    seen = states.join(", ") || "no run";
    await page.waitForTimeout(1000);
  }
  throw new Error(`the release run of tag/v2-4-0 did not fail: ${seen}`);
}

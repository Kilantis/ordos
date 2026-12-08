import { afterAll, beforeAll, expect, test } from "vitest";
import { chromium } from "playwright-core";
import type { Browser } from "playwright-core";
import { signIn } from "../../tools/browser";

const origin = process.env.ORDOS_SERVED_ORIGIN!;
let browser: Browser;

beforeAll(async () => {
  browser = await chromium.launch({
    executablePath: process.env.ORDOS_CHROMIUM,
    args: ["--no-sandbox"],
  });
});

afterAll(async () => {
  await browser?.close();
});

test.each(["en", "fr"])(
  "dashboard fits narrow and wide screens in both themes (%s)",
  async (language) => {
    const page = await browser.newPage();
    try {
      await signIn(page, origin);
      await page.evaluate(
        (value) => localStorage.setItem("ordos-language", value),
        language,
      );
      for (const theme of ["light", "dark"]) {
        await page.evaluate(
          (value) => localStorage.setItem("ordos-theme", value),
          theme,
        );
        for (const width of [320, 390, 1024, 1440]) {
          await page.setViewportSize({ width, height: 900 });
          await page.goto(origin);
          await page.locator(".trend__plot").waitFor();
          expect(await page.locator("html").getAttribute("data-theme")).toBe(
            theme,
          );
          expect(
            await page.evaluate(
              () => document.documentElement.scrollWidth - innerWidth,
            ),
            `${width}px, ${theme}`,
          ).toBeLessThanOrEqual(1);
          const metrics = page.locator(".dashboard .metric");
          for (const metric of await metrics.all()) {
            expect(
              await metric.evaluate(
                (element) => element.scrollWidth - element.clientWidth,
              ),
              `metric at ${width}px, ${theme}`,
            ).toBeLessThanOrEqual(1);
          }
          if (width === 320) {
            await page.goto(
              `${origin}/?period=custom&from=2025-01-02&to=2025-01-04`,
            );
            await page.locator(".trend__plot").waitFor();
            expect(
              await page.evaluate(
                () => document.documentElement.scrollWidth - innerWidth,
              ),
              "custom period on mobile",
            ).toBeLessThanOrEqual(1);
          }
          if (process.env.ORDOS_SCREENSHOT_DIR) {
            await page.screenshot({
              path: `${process.env.ORDOS_SCREENSHOT_DIR}/dashboard-${width}-${theme}-${language}.png`,
              fullPage: true,
            });
          }
        }
      }
    } finally {
      await page.context().close();
    }
  },
  60000,
);

test("custom cost details keep the displayed interval through a reload", async () => {
  const page = await browser.newPage();
  try {
    await signIn(page, origin);
    await page.goto(
      `${origin}/?period=custom&from=2025-01-02&to=2025-01-04&workflow=review`,
    );
    const link = page.getByRole("link", { name: "View cost details" });
    await link.waitFor();
    const destination = new URL((await link.getAttribute("href"))!, origin);
    const request = page.waitForRequest(
      (request) =>
        new URL(request.url()).pathname === "/api/v1/statistics/usage",
    );
    await link.click();
    const query = new URL((await request).url()).searchParams;
    for (const key of ["from", "to", "workflow"])
      expect(query.get(key)).toBe(destination.searchParams.get(key));
    await page.reload();
    await page.getByRole("combobox", { name: "Time window" }).waitFor();
    expect(
      await page.getByRole("combobox", { name: "Time window" }).textContent(),
    ).toContain("Custom period");
    for (const key of ["from", "to", "workflow"])
      expect(new URL(page.url()).searchParams.get(key)).toBe(
        destination.searchParams.get(key),
      );
  } finally {
    await page.context().close();
  }
});

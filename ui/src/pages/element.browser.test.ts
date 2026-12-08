import { afterAll, beforeAll, expect, test } from "vitest";
import { chromium, type Browser, type Page } from "playwright-core";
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

// Entries are written through the API; the page only approves or refuses them.
async function entryRequest(
  page: Page,
  method: "PUT" | "DELETE",
  body?: object,
): Promise<void> {
  const status = await page.evaluate(
    async ({ method, body }) => {
      const me = await (await fetch("/api/v1/auth/me")).json();
      const answer = await fetch(
        "/api/v1/elements/tag/v2-4-0/entries/browser-acceptance",
        {
          method,
          headers: {
            "Content-Type": "application/json",
            "X-CSRF-Token": me.csrf,
          },
          body: body === undefined ? undefined : JSON.stringify(body),
        },
      );
      return answer.status;
    },
    { method, body },
  );
  if (status >= 300) throw new Error(`Entry ${method} failed: ${status}`);
}

test("an entry written through the API is approved from its page", async () => {
  const page = await browser.newPage();
  try {
    await signIn(page, origin);
    await entryRequest(page, "PUT", {
      title: "Review browser acceptance",
      state: "open",
      who: "person",
    });
    await page.goto(`${origin}/elements/tag/v2-4-0`);
    const entry = page
      .locator(".elt__entry")
      .filter({ hasText: "Review browser acceptance" });
    await entry
      .getByRole("button", { name: "Approve", exact: true })
      .click();
    await entry.locator(".elt__icon--done").waitFor();
    expect(
      await page.getByRole("button", { name: /add an entry/i }).count(),
    ).toBe(0);
    await entryRequest(page, "DELETE");
    await page.reload();
    // The tracking list renders once the entries have loaded.
    await page.locator(".elt").waitFor();
    expect(await entry.count()).toBe(0);
  } finally {
    await page.close();
  }
});

test("element overview, runs and statistics fit mobile and desktop in both themes", async () => {
  const page = await browser.newPage();
  try {
    await signIn(page, origin);
    for (const theme of ["light", "dark"]) {
      await page.evaluate(
        (theme) => localStorage.setItem("ordos-theme", theme),
        theme,
      );
      for (const width of [320, 390, 1024, 1440]) {
        await page.setViewportSize({ width, height: 900 });
        for (const tab of ["overview", "runs", "statistics"]) {
          await page.goto(`${origin}/elements/tag/v2-4-0?tab=${tab}`);
          await page.locator(".elp__hero").waitFor();
          await page
            .locator(
              tab === "overview"
                ? ".elp__figures"
                : tab === "runs"
                  ? ".elr__journey"
                  : ".elstats",
            )
            .waitFor();
          expect(
            await page.evaluate(
              () => document.documentElement.scrollWidth - innerWidth,
            ),
            `${tab}, ${width}px, ${theme}`,
          ).toBeLessThanOrEqual(1);
        }
      }
    }
  } finally {
    await page.close();
  }
}, 60000);

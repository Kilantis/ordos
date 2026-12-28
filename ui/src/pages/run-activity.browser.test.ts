import { signIn } from "../../tools/browser";
import { expect, test } from "vitest";
import { chromium } from "playwright-core";
import { mkdirSync } from "node:fs";
import { join } from "node:path";

test("run activity filters and retained versions work at desktop and mobile widths", async () => {
  const origin = process.env.ORDOS_SERVED_ORIGIN!;
  const browser = await chromium.launch({
    executablePath: process.env.ORDOS_CHROMIUM,
    args: ["--no-sandbox"],
  });
  const page = await browser.newPage();
  page.setDefaultTimeout(10000);
  const errors: string[] = [];
  const requests: URL[] = [];
  let workerCount = 0;
  page.on("pageerror", (error) => errors.push(error.message));
  page.on("worker", () => workerCount++);
  try {
    await signIn(page, origin);
    await page.goto(`${origin}/runs?workflow=release`);
    await page
      .getByRole("row")
      .filter({ hasText: "tag/v2-4-0" })
      .getByRole("link", { name: "View", exact: true })
      .click();
    await page.waitForURL(/\/runs\/[^/?]+/);
    const runPath = new URL(page.url()).pathname;
    const run = runPath.split("/").at(-1)!;
    const jobs = await page.evaluate(
      async (run) =>
        (await (await fetch(`/api/v1/runs/${run}/jobs`)).json()).jobs,
      run,
    );
    const job = jobs[0];
    expect(job).toBeTruthy();
    // Only activity data is mocked: navigation, auth, layout and workers use the served application.
    await page.route(`**/api/v1/runs/${run}/activity**`, async (route) => {
      const url = new URL(route.request().url());
      requests.push(url);
      const base = `/api/v1/runs/${run}/activity`;
      const path = url.pathname.slice(base.length);
      const file = {
        id: "file-1",
        revision: 2,
        key: "notes/readme.txt",
        kind: "file",
        mode: 420,
        size: 8,
        etag: "new-tag",
        updatedAt: "2026-09-20T12:00:00Z",
        labels: { owner: "docs" },
      };
      if (path.startsWith("/files/")) {
        const before = path.endsWith("/1") || path.endsWith("/1/labels");
        if (path.endsWith("/labels"))
          return route.fulfill({
            json: { ...file, etag: before ? "old-tag" : "new-tag" },
          });
        return route.fulfill({
          contentType: "application/octet-stream",
          body: before ? "old text" : "new text",
        });
      }
      if (path.startsWith("/entries/"))
        return route.fulfill({
          json: {
            summary: "Project note",
            revision: path.endsWith("/1") ? 1 : 2,
            content: path.endsWith("/1") ? "old note" : "new note",
          },
        });
      const memory = url.searchParams.get("resource") === "memory";
      const item = {
        api: "context",
        resource: memory ? "memory" : "files",
        id: 1,
        jobRunId: job.id,
        key: memory ? "project-note" : file.key,
        operation: "write",
        outcome: "retained",
        at: file.updatedAt,
        version: { item: memory ? "note-1" : file.id, revision: 2 },
        before: { item: memory ? "note-1" : file.id, revision: 1 },
        ...(memory
          ? {}
          : {
              group: {
                id: "transfer-1",
                operation: "sync",
                root: "notes/",
                count: 1,
              },
            }),
      };
      return route.fulfill({ json: { items: [item] } });
    });
    for (const width of [1440, 390]) {
      await page.setViewportSize({ width, height: 1000 });
      await page.goto(origin + runPath);
      await page.getByRole("tab", { name: "Resources", exact: true }).click();
      const sequence = page.getByRole("navigation", {
        name: "Execution sequence",
      });
      await Promise.all([
        page.waitForResponse(
          (response) =>
            response.url().includes("/activity?") &&
            new URL(response.url()).searchParams.has("stepEntry"),
        ),
        sequence.locator(".execution-diagram__heading").first().click(),
      ]);
      await Promise.all([
        page.waitForResponse(
          (response) =>
            response.url().includes("/activity?") &&
            new URL(response.url()).searchParams.has("jobRunId"),
        ),
        sequence.locator(".execution-diagram__jobs button").first().click(),
      ]);
      await page
        .getByRole("button", { name: "Entire run", exact: true })
        .click();
      await page
        .getByRole("button", { name: "sync notes/", exact: true })
        .click();
      await page
        .getByRole("button", { name: "notes/readme.txt", exact: true })
        .click();
      const panel = page.getByRole("dialog");
      await panel.getByText("new text", { exact: true }).waitFor();
      await panel
        .getByRole("button", { name: "View diff", exact: true })
        .click();
      await panel
        .locator(".text-diff__line--remove")
        .getByText("old text")
        .waitFor();
      if (process.env.ORDOS_SCREENSHOT_DIR) {
        mkdirSync(process.env.ORDOS_SCREENSHOT_DIR, { recursive: true });
        await page.screenshot({
          path: join(
            process.env.ORDOS_SCREENSHOT_DIR,
            `activity-diff-${width}.png`,
          ),
          fullPage: true,
        });
      }
      await panel
        .getByRole("button", {
          name: "Version history in this run",
          exact: true,
        })
        .click();
      await panel
        .getByRole("button", { name: "View", exact: true })
        .first()
        .click();
      await panel.getByText("old text", { exact: true }).waitFor();
      expect(
        await page.evaluate(() => document.documentElement.scrollWidth),
      ).toBeLessThanOrEqual(width);
      if (process.env.ORDOS_SCREENSHOT_DIR) {
        mkdirSync(process.env.ORDOS_SCREENSHOT_DIR, { recursive: true });
        await page.screenshot({
          path: join(
            process.env.ORDOS_SCREENSHOT_DIR,
            `activity-version-${width}.png`,
          ),
          fullPage: true,
        });
      }
      await panel
        .getByRole("button", {
          name: width === 390 ? "Back" : "Close",
          exact: true,
        })
        .click();
      await page
        .getByRole("button", { name: "Back to activity", exact: true })
        .click();
      if (process.env.ORDOS_SCREENSHOT_DIR)
        await page.screenshot({
          path: join(
            process.env.ORDOS_SCREENSHOT_DIR,
            `activity-run-${width}.png`,
          ),
          fullPage: true,
        });
      await page
        .getByRole("button", { name: "Choose filter", exact: true })
        .click();
      await page.getByRole("option", { name: "Resource", exact: true }).click();
      await page.getByRole("option", { name: "Memory", exact: true }).click();
      await page
        .getByRole("button", { name: "project-note", exact: true })
        .click();
      await panel.getByText("new note", { exact: true }).waitFor();
      await panel
        .getByRole("button", { name: "View diff", exact: true })
        .click();
      await panel.getByText("old note", { exact: true }).waitFor();
      await panel
        .getByRole("button", {
          name: width === 390 ? "Back" : "Close",
          exact: true,
        })
        .click();
    }
    expect(workerCount).toBeGreaterThan(0);
    expect(
      requests.some((url) => url.searchParams.get("grouped") === "true"),
    ).toBe(true);
    expect(
      requests
        .filter((url) => url.searchParams.has("groupId"))
        .every((url) => !url.searchParams.has("grouped")),
    ).toBe(true);
    expect(
      requests.some((url) => url.searchParams.get("groupId") === "transfer-1"),
    ).toBe(true);
    expect(
      requests.some(
        (url) =>
          url.searchParams.get("resource") === "files" &&
          url.searchParams.get("key") === "notes/readme.txt",
      ),
    ).toBe(true);
    expect(errors).toEqual([]);
  } finally {
    await browser.close();
  }
}, 60000);

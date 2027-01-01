import { signIn } from "../../tools/browser";
import {
  afterAll,
  afterEach,
  beforeAll,
  beforeEach,
  expect,
  test,
} from "vitest";
import { chromium } from "playwright-core";
import type { Browser, Page } from "playwright-core";
import {
  mkdirSync,
  mkdtempSync,
  readFileSync,
  rmSync,
  writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

// Exercise the embedded interface and real browser cookie behavior.

const served = process.env.ORDOS_SERVED_ORIGIN ?? "http://127.0.0.1:18098";

// Use an installed Chromium; playwright-core does not download it.
const engine = process.env.ORDOS_CHROMIUM;

let browser: Browser;
let page: Page;

beforeAll(async () => {
  browser = await chromium.launch({
    executablePath: engine,
    args: ["--no-sandbox"],
  });
}, 60000);

afterAll(async () => {
  await browser?.close();
});

beforeEach(async () => {
  page = await browser.newPage({ viewport: { width: 1280, height: 800 } });
  page.setDefaultTimeout(10000);
  await signIn(page, served);
}, 30000);

afterEach(async () => {
  await page?.context().close();
});

test("ordos serves the interface, and a person signs in and reads a run", async () => {
  // The session is the project's own cookie, set on its own origin.
  await page.waitForURL(`${served}/`);
  const cookies = await page.context().cookies();
  expect(
    cookies.map((one) => one.name),
    "the cookie ordos set",
  ).toContain("__Host-ordos-session");

  await page.getByRole("heading", { name: "Recent runs" }).waitFor();
  await page
    .getByRole("navigation", { name: "ordos navigation" })
    .getByRole("link", { name: "Runs" })
    .click();
  await page.waitForURL(new RegExp(`^${served}/runs`));
  const listed = page
    .getByRole("main")
    .getByRole("table", { name: "Runs" })
    .getByRole("link");
  await listed.first().waitFor();
  expect(await listed.count(), "the runs ordos holds").toBeGreaterThan(0);

  // A run that has started shows its execution sequence.
  const runs = page.getByRole("main").getByRole("table", { name: "Runs" });
  await runs
    .getByRole("row")
    .filter({ hasText: /running|succeeded|failed/ })
    .getByRole("link")
    .first()
    .click();
  await page.waitForURL(new RegExp(`${served}/runs/.+`));
  await page
    .getByRole("navigation", { name: "Execution sequence", exact: true })
    .waitFor();

  // Only an unfinished run offers to stop. Running seed runs finish within
  // seconds, so check one whose state holds: paused or queued.
  await page.goBack();
  await runs
    .getByRole("row")
    .filter({ hasText: /paused|queued/ })
    .getByRole("link")
    .first()
    .click();
  await page.waitForURL(new RegExp(`${served}/runs/.+`));
  await page.getByRole("button", { name: "Stop this run" }).waitFor();
  expect(
    await page.getByRole("button", { name: "Stop this run" }).count(),
    "what an unfinished run's own page offers",
  ).toBe(1);
}, 60000);

test("a direct request for a client route returns the application HTML", async () => {
  const answer = await page.request.get(`${served}/statistics`);
  expect(answer.status()).toBe(200);
  expect(await answer.text()).toContain('<div id="root">');
});

test("narrow call details explain when no workflow was triggered", async () => {
  await page.setViewportSize({ width: 390, height: 850 });
  await page.goto(`${served}/received`);
  await page.getByRole("button", { name: /forge.*No run/ }).first().click();
  await page.getByText("No workflows triggered.", { exact: true }).waitFor();
});

test("files upload and download through the browser", async () => {
  const directory = mkdtempSync(join(tmpdir(), "ordos-browser-file-"));
  try {
    const key = `browser-upload-${Date.now()}.txt`;
    const file = join(directory, key);
    writeFileSync(file, "Browser upload preserves café and 🎉.");

    await page.goto(`${served}/files`);
    await page
      .getByRole("button", { name: "Upload file", exact: true })
      .click();
    const upload = page.getByRole("form", { name: "Upload file" });
    await upload.getByLabel("Choose file", { exact: true }).setInputFiles(file);
    await upload.getByRole("button", { name: "Upload", exact: true }).click();
    await page.getByRole("row", { name: new RegExp(key) }).waitFor();
    await page.reload();
    const downloaded = page.waitForEvent("download");
    await page
      .getByRole("button", { name: `Actions for ${key}`, exact: true })
      .click();
    await page.getByRole("menuitem", { name: "Download", exact: true }).click();
    const download = await downloaded;
    const path = await download.path();
    expect(path).not.toBeNull();
    expect(readFileSync(path!)).toEqual(readFileSync(file));
    await page
      .getByRole("button", { name: `Actions for ${key}`, exact: true })
      .click();
    await page.getByRole("menuitem", { name: "Delete", exact: true }).click();
    await page
      .getByRole("dialog")
      .getByRole("button", { name: "Delete", exact: true })
      .click();
    await expect
      .poll(() => page.getByRole("button", { name: key }).count())
      .toBe(0);
  } finally {
    rmSync(directory, { recursive: true, force: true });
  }
}, 60000);

test("pages fit narrow and wide viewports in both themes", async () => {
  for (const theme of ["light", "dark"]) {
    await page.evaluate(
      (value) => localStorage.setItem("ordos-theme", value),
      theme,
    );
    for (const width of [320, 390, 1440]) {
      await page.setViewportSize({ width, height: 900 });
      for (const path of [
        "/",
        "/runs",
        "/workflows?workflow=review",
        "/files",
        "/statistics",
        "/administration",
      ]) {
        await page.goto(served + path);
        await page.getByRole("main").waitFor();
        await page.waitForLoadState("networkidle");
        expect(await page.locator("html").getAttribute("data-theme")).toBe(
          theme,
        );
        const overflow = await page.evaluate(
          () => document.documentElement.scrollWidth - innerWidth,
        );
        expect(overflow, `${path}, ${width}px, ${theme}`).toBeLessThanOrEqual(
          1,
        );
        if (width < 640) {
          await page
            .getByRole("button", { name: "Open navigation", exact: true })
            .click();
          await page
            .getByRole("dialog", { name: "Navigation", exact: true })
            .waitFor();
        } else {
          await page
            .getByRole("button", {
              name: /Collapse navigation|Expand navigation/,
            })
            .click();
        }
        expect(
          await page.evaluate(
            () => document.documentElement.scrollWidth - innerWidth,
          ),
          `${path}, ${width}px, ${theme}, toggled navigation`,
        ).toBeLessThanOrEqual(1);
        if (width < 640) {
          await page
            .getByRole("button", { name: "Close navigation", exact: true })
            .click();
          await page
            .getByRole("dialog", { name: "Navigation", exact: true })
            .waitFor({ state: "detached" });
        }
        const screenshots = process.env.ORDOS_SCREENSHOT_DIR;
        if (screenshots && path.startsWith("/workflows")) {
          mkdirSync(screenshots, { recursive: true });
          await page.screenshot({
            path: join(screenshots, `workflows-${width}-${theme}.png`),
            fullPage: true,
          });
        }
      }
    }
  }
}, 120000);

test("memories can be edited, searched and excluded in the native interface", async () => {
  const stamp = Date.now();
  const key = `browser-network-${stamp}`;
  await page.goto(`${served}/memories/new`);
  await page.getByRole("textbox", { name: "Key" }).fill(key);
  await page
    .getByRole("textbox", { name: "Summary" })
    .fill("Which traffic the firewall lets out");
  await page
    .getByRole("textbox", { name: "Content" })
    .fill(
      "# Network policy\n\nThe firewall blocks external traffic unless the destination is permitted.",
    );
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await page.waitForURL(/\/memories\/(?!new$)[^/]+$/);
  const memoryURL = page.url();
  await page
    .getByRole("heading", { name: key, exact: true })
    .first()
    .waitFor();
  await page.getByRole("button", { name: "Edit", exact: true }).click();
  const editor = page.getByRole("textbox", { name: "Content" });
  await editor.fill(
    "# Network policy\n\nThe firewall blocks external traffic unless the destination is permitted. Use the outbound proxy.",
  );
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await editor.waitFor({ state: "detached" });
  await page.goto(`${served}/memories?q=external%20traffic`);
  // First use loads the bundled model; an explicit retry follows any startup refusal.
  await page.waitForFunction(
    async () => {
      const answer = await fetch("/api/v1/searchIndex");
      if (!answer.ok) return false;
      const status = await answer.json();
      return (
        status.engine.ready &&
        !status.counts.some(
          (item: { state: string }) => item.state === "pending",
        )
      );
    },
    undefined,
    { timeout: 60000, polling: 500 },
  );
  await page.reload();
  await page
    .getByRole("region", { name: "Memories" })
    .getByRole("link", { name: key, exact: true })
    .click();
  await page.getByRole("region", { name: "Content" }).waitFor();
  await page.goto(memoryURL);
  await page
    .getByRole("button", { name: "Entry actions", exact: true })
    .click();
  await page.getByRole("menuitem", { name: "Exclude", exact: true }).click();
  await page
    .getByRole("status")
    .filter({ hasText: `${key} is hidden from job contexts` })
    .waitFor();
  await page
    .getByRole("button", { name: "Entry actions", exact: true })
    .click();
  await page.getByRole("menuitem", { name: "Include", exact: true }).waitFor();
  await page.keyboard.press("Escape");
  await page.goto(`${served}/memories?state=excluded`);
  await page.getByRole("link", { name: key, exact: true }).waitFor();
  for (const width of [390, 1280]) {
    await page.setViewportSize({ width, height: 850 });
    expect(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= window.innerWidth,
      ),
    ).toBe(true);
  }
  const captures = process.env.ORDOS_BROWSER_SCREENSHOTS;
  if (captures) {
    mkdirSync(captures, { recursive: true });
    await page.screenshot({
      path: join(captures, "memories.png"),
      fullPage: true,
    });
  }
}, 120000);

test("a revoked browser session redirects to sign-in", async () => {
  await page.goto(`${served}/runs`);
  await page
    .getByRole("main")
    .getByRole("table", { name: "Runs" })
    .getByRole("link")
    .first()
    .waitFor();

  const revoked = await page.evaluate(async () => {
    const me = await fetch("/api/v1/auth/me", { credentials: "include" });
    const identity = (await me.json()) as { csrf: string; session: string };
    const answer = await fetch(`/api/v1/auth/sessions/${identity.session}`, {
      method: "DELETE",
      credentials: "include",
      headers: { "X-CSRF-Token": identity.csrf },
    });
    return answer.ok;
  });
  expect(revoked, "the browser's session was revoked").toBe(true);

  await page.reload();
  await page.waitForURL(`${served}/sign-in`);
  await page.getByRole("button", { name: "Sign in" }).waitFor();
}, 60000);

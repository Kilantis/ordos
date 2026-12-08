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

test("an address the interface routes is answered with the document", async () => {
  const answer = await page.request.get(`${served}/statistics`);
  expect(
    answer.status(),
    "what ordos answers for a page of the interface",
  ).toBe(200);
  expect(
    (await answer.text()).includes('<div id="root">'),
    "whether it is the document the interface is drawn into",
  ).toBe(true);
});

test("assets upload and download through the browser", async () => {
  const directory = mkdtempSync(join(tmpdir(), "ordos-browser-asset-"));
  try {
    const assetKey = `browser-upload-${Date.now()}.txt`;
    const file = join(directory, assetKey);
    writeFileSync(file, "Browser upload preserves café and 🎉.");

    await page.goto(`${served}/files?scope=assets`);
    await page
      .getByRole("button", { name: "Upload file", exact: true })
      .click();
    const upload = page.getByRole("form", { name: "Upload file" });
    await upload.getByLabel("Choose file", { exact: true }).setInputFiles(file);
    await upload.getByRole("button", { name: "Upload", exact: true }).click();
    await page.getByRole("row", { name: new RegExp(assetKey) }).waitFor();
    await page.reload();
    const downloaded = page.waitForEvent("download");
    await page
      .getByRole("button", { name: `Actions for ${assetKey}`, exact: true })
      .click();
    await page.getByRole("menuitem", { name: "Download", exact: true }).click();
    const download = await downloaded;
    const path = await download.path();
    expect(path).not.toBeNull();
    expect(readFileSync(path!)).toEqual(readFileSync(file));
    await page
      .getByRole("button", { name: `Actions for ${assetKey}`, exact: true })
      .click();
    await page.getByRole("menuitem", { name: "Delete", exact: true }).click();
    await page
      .getByRole("dialog")
      .getByRole("button", { name: "Delete object", exact: true })
      .click();
    await expect
      .poll(() => page.getByRole("button", { name: assetKey }).count())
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
        "/files?scope=assets",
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
  const title = `Network policy ${stamp}`;
  await page.goto(`${served}/memories/new`);
  await page.getByLabel("Memory key").fill(`browser-network-${stamp}`);
  await page.getByLabel("Title", { exact: true }).fill(title);
  await page
    .getByRole("textbox", { name: "Memory content" })
    .fill(
      "# Network policy\n\nThe firewall blocks external traffic unless the destination is permitted.",
    );
  await page.getByRole("button", { name: "Save memory" }).click();
  await page.waitForURL(/\/memories\/(?!new$)[^/]+$/);
  const memoryURL = page.url();
  await page
    .getByRole("heading", { name: title, exact: true })
    .first()
    .waitFor();
  await page.getByRole("button", { name: "Edit memory" }).click();
  const editor = page.getByRole("textbox", { name: "Memory content" });
  await page.waitForFunction(() => {
    const field = document.querySelector<HTMLTextAreaElement>(
      'textarea[aria-label="Memory content"]',
    );
    return Boolean(field?.value.includes("firewall"));
  });
  await editor.fill(
    "# Network policy\n\nThe firewall blocks external traffic unless the destination is permitted. Use the outbound proxy.",
  );
  await page.getByRole("button", { name: "Save memory" }).click();
  await editor.waitFor({ state: "detached" });
  await page.goto(`${served}/memories?q=external%20traffic&mode=hybrid`);
  // First use loads the bundled model; an explicit retry follows any startup refusal.
  await page.waitForFunction(
    async () => {
      const answer = await fetch("/api/v1/indexes/memories");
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
    .getByRole("region", { name: "Search results" })
    .getByRole("link", { name: title, exact: true })
    .waitFor();
  await page.getByRole("link", { name: "Read revision" }).first().click();
  await page.getByRole("region", { name: "Memory content" }).waitFor();
  await page.goto(memoryURL);
  await page
    .getByRole("button", { name: "Memory actions", exact: true })
    .click();
  await page.getByRole("menuitem", { name: "Exclude", exact: true }).click();
  await page
    .getByRole("status")
    .filter({ hasText: "Memory updated." })
    .waitFor();
  await page
    .getByRole("button", { name: "Memory actions", exact: true })
    .click();
  await page.getByRole("menuitem", { name: "Include", exact: true }).waitFor();
  await page.keyboard.press("Escape");
  await page.goto(`${served}/memories?state=excluded`);
  await page.getByRole("link", { name: title, exact: true }).waitFor();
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

test("a browser whose session has ended is sent to the way in", async () => {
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

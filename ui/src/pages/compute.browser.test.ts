import { draftId, signIn } from "../../tools/browser";
import { expect, test } from "vitest";
import { chromium, type Page } from "playwright-core";
import { join } from "node:path";

// Poll a same-origin API read with the signed-in session.
async function readUntil<T>(
  page: Page,
  path: string,
  pick: (body: unknown) => T,
  want: T,
): Promise<T> {
  let got: T | undefined;
  for (let attempt = 0; attempt < 50; attempt++) {
    const body = await page.evaluate(
      async (url) => (await fetch(url)).json(),
      path,
    );
    got = pick(body);
    if (got === want) return got;
    await page.waitForTimeout(200);
  }
  return got as T;
}

test("compute amounts are edited on a job and in the project settings", async () => {
  const origin = process.env.ORDOS_SERVED_ORIGIN!;
  const browser = await chromium.launch({
    executablePath: process.env.ORDOS_CHROMIUM,
    args: ["--no-sandbox"],
  });
  const page = await browser.newPage({
    viewport: { width: 1440, height: 1000 },
  });
  page.setDefaultTimeout(10000);
  try {
    await signIn(page, origin);

    await page.goto(`${origin}/administration?section=execution`);
    await page.getByLabel("Largest memory amount", { exact: true }).fill("8Gi");
    await page
      .getByRole("button", { name: "Apply changes", exact: true })
      .click();
    await page.getByText("Settings updated.").waitFor();
    if (process.env.ORDOS_SCREENSHOT_DIR)
      await page.screenshot({
        path: join(process.env.ORDOS_SCREENSHOT_DIR, "compute-settings-1440.png"),
        fullPage: true,
      });
    expect(
      await readUntil(
        page,
        "/api/v1/settings",
        (body) =>
          (body as { compute: { maximum: { memory?: string } } }).compute
            .maximum.memory,
        "8Gi",
      ),
    ).toBe("8Gi");

    const draft = await draftId(page);
    await page.goto(`${origin}/workflows?workflow=review&draft=${draft}`);
    await page
      .getByRole("region", { name: "Steps" })
      .getByRole("button", { name: /^read/ })
      .click();
    await page.getByRole("button", { name: "Execution", exact: true }).click();
    await page.getByLabel("Memory limit", { exact: true }).fill("2Gi");
    await page.getByLabel("CPU request", { exact: true }).fill("250m");
    await page.getByLabel("Working directory", { exact: true }).fill("/tmp");
    if (process.env.ORDOS_SCREENSHOT_DIR)
      await page.screenshot({
        path: join(process.env.ORDOS_SCREENSHOT_DIR, "compute-job-1440.png"),
        fullPage: true,
      });
    await page.getByRole("button", { name: "YAML", exact: true }).click();
    const source = await page.getByLabel("Selection YAML").inputValue();
    expect(source).toMatch(
      /compute:\n\s+requests:\n\s+cpu: 250m\n\s+limits:\n\s+memory: 2Gi/,
    );
    await page
      .getByRole("button", { name: "Save to draft", exact: true })
      .click();
    expect(
      await readUntil(
        page,
        `/api/v1/definitions/drafts/${draft}`,
        (body) =>
          JSON.stringify(
            (
              body as {
                definitions: {
                  workflows: Record<
                    string,
                    { jobs: Record<string, { compute?: unknown }> }
                  >;
                };
              }
            ).definitions.workflows.review.jobs.read.compute,
          ),
        '{"requests":{"cpu":"250m"},"limits":{"memory":"2Gi"}}',
      ),
    ).toBe('{"requests":{"cpu":"250m"},"limits":{"memory":"2Gi"}}');
    expect(
      await readUntil(
        page,
        `/api/v1/definitions/drafts/${draft}`,
        (body) =>
          (
            body as {
              definitions: {
                workflows: Record<
                  string,
                  { jobs: Record<string, { workdir?: string }> }
                >;
              };
            }
          ).definitions.workflows.review.jobs.read.workdir,
        "/tmp",
      ),
    ).toBe("/tmp");
  } finally {
    await page
      .goto(`${origin}/administration?section=execution`)
      .catch(() => {});
    await page
      .getByLabel("Largest memory amount", { exact: true })
      .fill("")
      .catch(() => {});
    await page
      .getByRole("button", { name: "Apply changes", exact: true })
      .click()
      .catch(() => {});
    await browser.close();
  }
});

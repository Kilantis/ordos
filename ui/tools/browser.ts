import type { Page } from "playwright-core";

export async function signIn(page: Page, origin: string): Promise<void> {
  // The test server has no OIDC provider. Seed its local session via the API.
  for (let attempt = 0; attempt < 3; attempt++) {
    const login = await page.request.post(origin + "/api/v1/auth/login", {
      headers: { Origin: origin },
      data: { id: process.env.ORDOS_SERVED_OPERATOR, password: process.env.ORDOS_SERVED_PASSWORD },
    });
    if (login.status() !== 429 || attempt === 2) {
      if (!login.ok())
        throw new Error(`Browser sign-in failed: ${login.status()}`);
      await page.goto(`${origin}/`);
      return;
    }
    // The suite shares a server and its per-source login allowance.
    const seconds = Number(login.headers()["retry-after"] ?? "5");
    await new Promise((resolve) => setTimeout(resolve, seconds * 1000));
  }
}

// The most recently saved draft's ID, created from the current version when
// there is none: an address with `draft=<id>` opens the definitions editable.
export async function draftId(page: Page): Promise<string> {
  return page.evaluate(async () => {
    const list = await (await fetch("/api/v1/definitions/drafts")).json();
    // The server orders drafts by save time; RFC3339 strings with different
    // fractional precision cannot be sorted lexicographically.
    const items = (list.items ?? []) as { id: string }[];
    if (items[0]) return items[0].id;
    const me = await (await fetch("/api/v1/auth/me")).json();
    const created = await fetch("/api/v1/definitions/drafts", {
      method: "POST",
      headers: { "Content-Type": "application/json", "X-CSRF-Token": me.csrf },
      body: "{}",
    });
    if (!created.ok)
      throw new Error(`Draft creation failed: ${created.status}`);
    return (await created.json()).id as string;
  });
}

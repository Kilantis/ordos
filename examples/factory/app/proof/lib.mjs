// Proof recorder: runs scenarios in Chromium and writes an ordos-board proof.
//
// A scenario is a module in scenarios/ whose default export is
//   { id, title, intents: ["ROOMS-3"], criteria?: [...], run: async (p) => {...} }
// and `p` offers:
//   p.step(title, async (page) => {...})  a UI step: actions, then one screenshot
//                                         when the page looks different from the
//                                         previous screenshot, and the API calls
//                                         the page made, each as an api step.
//   p.check(title, async (page) => {...}) an assertion (use expect from here);
//                                         a failure fails the step and scenario.
//   p.api(title, method, path, body, login) a direct API call, recorded, made
//                                         with login's session (signed in
//                                         through the API on first use), or
//                                         without a session when login is "".
//   p.as(login)                           the default login of p.api calls.
//   p.login(page, login, password?)       signs in through the login form, in
//                                         a step: the browser keeps the session.
// The API sessions are apart from the browser's: p.as does not sign the page in.
// Every demonstration user's password is DEMO_PASSWORD.
// workday(n) is the date n working days after today, for a bookable day.
// Every scenario starts from the demonstration data (POST /api/demo/reset).
import { chromium, request } from "playwright";
import { createHash } from "node:crypto";
import { mkdir, writeFile } from "node:fs/promises";
import { join } from "node:path";

export { expect } from "playwright/test";

export const DEMO_PASSWORD = "demo12345678";

// workday is the date n working days (Monday to Friday) after today, in the
// local time zone, YYYY-MM-DD: the server's Workday when both run on one host.
export function workday(n = 1) {
  const now = new Date();
  const d = new Date(Date.UTC(now.getFullYear(), now.getMonth(), now.getDate(), 12));
  for (let i = 0; i < n;) {
    d.setUTCDate(d.getUTCDate() + 1);
    if (d.getUTCDay() !== 0 && d.getUTCDay() !== 6) i++;
  }
  return d.toISOString().slice(0, 10);
}

// shortDate writes a date the way the interface shows it in lists: Thu 3 Dec.
export const shortDate = (date) =>
  new Date(`${date}T12:00:00`).toLocaleDateString("en-GB", { weekday: "short", day: "numeric", month: "short" });

const VIEWPORT = { width: 1440, height: 900 };

function parse(text) {
  if (!text) return undefined;
  try { return JSON.parse(text); } catch { return text.length > 2000 ? text.slice(0, 2000) + "…" : text; }
}

// masked hides the password of a recorded sign-in.
const masked = (body) => body?.password !== undefined ? { ...body, password: "••••••••" } : body;

export async function runScenario(browser, scenario, { baseURL, mediaDir, mediaPrefix }) {
  const context = await browser.newContext({ baseURL, viewport: VIEWPORT });
  const page = await context.newPage();
  const steps = [];
  let lastHash = "";
  let shots = 0;
  let pending = [];
  let defaultLogin = "";
  let failed = false;
  const sessions = new Map(); // login → APIRequestContext with its session cookie

  // Requests in flight, so a step waits for those its action started.
  let inflight = 0;
  let lastActivity = Date.now();
  const isApi = (request) => {
    const url = new URL(request.url());
    return url.pathname.startsWith("/api/") && url.pathname !== "/api/demo/reset";
  };
  page.on("request", (request) => { inflight += 1; lastActivity = Date.now(); });
  const done = () => { inflight = Math.max(0, inflight - 1); lastActivity = Date.now(); };
  page.on("requestfailed", done);
  page.on("requestfinished", async (request) => {
    done();
    const url = new URL(request.url());
    if (!isApi(request)) return;
    pending.push((async () => {
      const response = await request.response();
      return {
        at: Date.now(),
        method: request.method(),
        path: url.pathname,
        query: Object.fromEntries(url.searchParams),
        body: masked(parse(request.postData())),
        status: response?.status(),
        response: parse(await response?.text().catch(() => "")),
      };
    })());
  });

  const apiStep = (call) => ({
    type: "api",
    title: `${call.method} ${call.path}${Object.keys(call.query).length ? "?" + new URLSearchParams(call.query) : ""} → ${call.status}`,
    status: "passed",
    data: {
      request: { method: call.method, url: call.path, query: call.query, ...(call.body !== undefined ? { body: call.body } : {}) },
      response: { status: call.status, ...(call.response !== undefined ? { body: call.response } : {}) },
    },
  });

  async function screenshot() {
    const bytes = await page.screenshot();
    const hash = createHash("sha256").update(bytes).digest("hex");
    if (hash === lastHash) return undefined;
    lastHash = hash;
    shots += 1;
    const name = `${scenario.id}-${String(shots).padStart(2, "0")}.png`;
    await writeFile(join(mediaDir, name), bytes);
    return `${mediaPrefix}${name}`;
  }

  // settle waits until no request has been in flight for 250 ms (at most 10 s),
  // then for the browser to paint.
  async function settle() {
    const deadline = Date.now() + 10_000;
    await page.waitForTimeout(100);
    while (Date.now() < deadline && (inflight > 0 || Date.now() - lastActivity < 250)) {
      await page.waitForTimeout(50);
    }
    await page.evaluate(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)))).catch(() => {});
  }

  async function flush() {
    await settle();
    const calls = (await Promise.all(pending)).sort((a, b) => a.at - b.at);
    pending = [];
    return calls;
  }

  // send makes one API call with login's session and records it.
  async function send(title, method, path, body, login) {
    const response = await (await session(login)).fetch(path, {
      method, headers: { "Content-Type": "application/json" },
      ...(body !== undefined ? { data: JSON.stringify(body) } : {}),
    });
    const url = new URL(path, baseURL);
    const call = { method, path: url.pathname, query: Object.fromEntries(url.searchParams), body: masked(body), status: response.status(), response: parse(await response.text()) };
    const step = apiStep(call);
    step.title = `${title}: ${step.title}`;
    steps.push(step);
    return { status: response.status(), body: call.response };
  }

  // session is login's API context, signed in on first use.
  async function session(login) {
    if (sessions.has(login)) return sessions.get(login);
    const context = await request.newContext({ baseURL });
    sessions.set(login, context);
    if (login) {
      const r = await send(`Sign in to the API as ${login}`, "POST", "/api/login", { login, password: DEMO_PASSWORD }, login);
      if (r.status !== 200) throw new Error(`sign-in of ${login} refused: ${r.status}`);
    }
    return context;
  }

  const p = {
    page,
    as(login) { defaultLogin = login; },
    async login(page, login, password = DEMO_PASSWORD) {
      await page.getByLabel("Login").fill(login);
      await page.getByLabel("Password").fill(password);
      await page.getByRole("button", { name: "Sign in" }).click();
    },
    async step(title, action) {
      let error;
      try { await action(page); } catch (e) { error = e; }
      const calls = await flush();
      const shot = await screenshot();
      const step = {
        type: "ui", title, status: error ? "failed" : "passed",
        data: { url: new URL(page.url()).pathname, action: title, ...(error ? { observed: String(error.message).split("\n")[0] } : {}), ...(shot ? { screenshot: shot } : {}) },
      };
      steps.push(step, ...calls.map(apiStep));
      if (error) { failed = true; throw error; }
    },
    async check(title, assertion) {
      let error;
      try { await assertion(page); } catch (e) { error = e; }
      const shot = error ? await screenshot() : undefined;
      steps.push({
        type: "ui", title, status: error ? "failed" : "passed",
        data: { url: new URL(page.url()).pathname, action: "Check", observed: error ? String(error.message).split("\n")[0] : title, ...(shot ? { screenshot: shot } : {}) },
      });
      if (error) { failed = true; throw error; }
    },
    api(title, method, path, body, login = defaultLogin) {
      return send(title, method, path, body, login);
    },
  };

  let status = "passed";
  try {
    const reset = await context.request.post("/api/demo/reset");
    if (!reset.ok()) throw new Error(`Demo reset failed: HTTP ${reset.status()}`);
    await scenario.run(p);
  } catch (e) {
    status = "failed";
    if (!failed) steps.push({
      type: "ui", title: "Unexpected error", status: "failed",
      data: { url: page.url(), action: "Run scenario", observed: String(e.message ?? e).split("\n")[0] },
    });
  }
  await context.close();
  for (const c of sessions.values()) await c.dispose();
  return {
    id: scenario.id, title: scenario.title, status,
    ...(scenario.criteria ? { criteria: scenario.criteria } : {}),
    test: `proof/scenarios/${scenario.file}`,
    steps,
  };
}

export async function launch() {
  return chromium.launch();
}

export async function ensureDir(dir) {
  await mkdir(dir, { recursive: true });
}

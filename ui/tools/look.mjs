// Capture screenshots under tmp/look using the local development server.
import { execFileSync } from "node:child_process";
import { mkdirSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { createServer } from "vite";
import { chromium } from "playwright-core";

const tools = dirname(fileURLToPath(import.meta.url));
const here = join(tools, "../..");

const browser = process.env.ORDOS_CHROMIUM;

const args = process.argv.slice(2);
let width = 1440;
const at = args.indexOf("--width");
if (at >= 0) {
  width = Number(args[at + 1]);
  args.splice(at, 2);
}
const pages =
  args.length > 0
    ? args
    : [
        "/",
        "/runs",
        "/elements",
        "/workflows",
        "/statistics",
        "/administration",
      ];

const output = execFileSync("bash", [join(tools, "project.sh"), "start"], {
  encoding: "utf8",
}).trim();
const connection =
  /running (\S+) origin=(\S+) operator=(\S+) password=(\S+)/.exec(output);
if (connection === null)
  throw new Error("Unable to read the test server address");
const [, server, origin, operator, password] = connection;

process.env.ORDOS_SERVER = server;
process.env.ORDOS_ORIGIN = origin;
const vite = await createServer({
  root: join(here, "ui"),
  server: { host: "127.0.0.1", port: 0 },
});
let engine;
try {
  await vite.listen();
  const socket = vite.httpServer?.address();
  if (!socket || typeof socket === "string") throw new Error("No Vite listener");
  const address = `http://127.0.0.1:${socket.port}`;

  const out = join(here, "tmp/look");
  mkdirSync(out, { recursive: true });

  engine = await chromium.launch({
    executablePath: browser,
    args: ["--no-sandbox"],
  });
  const context = await engine.newContext({
    viewport: { width, height: 900 },
    deviceScaleFactor: 2,
  });
  const page = await context.newPage();

  await page.goto(`${address}/sign-in`);
  await page.getByLabel("Username", { exact: true }).fill(operator);
  await page.getByLabel("Password", { exact: true }).fill(password);
  await page.getByRole("button", { name: "Sign in" }).click();
  await page.waitForURL(`${address}/`);

  for (const path of pages) {
    await page.goto(address + path);
    await page.waitForLoadState("networkidle");
    const name =
      path === "/"
        ? "dashboard"
        : path.replace(/^\//, "").replace(/[/?=&]/g, "-");
    const file = join(out, `${name}-${width}.png`);
    await page.screenshot({ path: file, fullPage: true });
    console.log(file);
  }
} finally {
  try {
    await engine?.close();
  } finally {
    await vite.close();
  }
}

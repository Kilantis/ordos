// Capture screenshots under tmp/look using the local development server.
import { execFileSync, spawn } from "node:child_process";
import { mkdirSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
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

const vite = spawn("npx", ["vite", "--port", "5199", "--strictPort"], {
  cwd: join(here, "ui"),
  stdio: "ignore",
  env: { ...process.env, ORDOS_SERVER: server, ORDOS_ORIGIN: origin },
});
process.on("exit", () => vite.kill());

const address = "http://127.0.0.1:5199";
for (let tries = 0; tries < 60; tries += 1) {
  try {
    await fetch(address);
    break;
  } catch {
    await new Promise((waited) => setTimeout(waited, 500));
  }
}

const out = join(here, "tmp/look");
mkdirSync(out, { recursive: true });

const engine = await chromium.launch({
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

await engine.close();
vite.kill();

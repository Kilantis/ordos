// Run proof scenarios against a running Rooms server and write proof.json.
// Usage: node proof/run.mjs --base http://localhost:8080 --out proof/out
//        [--intent ROOMS-3 --title "..."] [--all]
// With --intent, only the scenarios naming that intent run. Exit status 1
// when a scenario fails, 2 when no scenario matches.
import { readdir } from "node:fs/promises";
import { join, dirname } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import { writeFile } from "node:fs/promises";
import { ensureDir, launch, runScenario } from "./lib.mjs";

const args = process.argv.slice(2);
const opt = (name, fallback) => { const i = args.indexOf(`--${name}`); return i >= 0 ? args[i + 1] : fallback; };
const baseURL = opt("base", "http://localhost:8080");
const out = opt("out", "proof/out");
const intent = opt("intent", "");
const title = opt("title", intent ? `Proof of ${intent}` : "Rooms proof");
const here = dirname(fileURLToPath(import.meta.url));

const files = (await readdir(join(here, "scenarios"))).filter((f) => f.endsWith(".mjs")).sort();
const scenarios = [];
for (const file of files) {
  const s = (await import(pathToFileURL(join(here, "scenarios", file)))).default;
  if (!intent || args.includes("--all") || (s.intents ?? []).includes(intent)) scenarios.push({ ...s, file });
}
if (scenarios.length === 0) {
  console.error(`no scenario names ${intent}`);
  process.exit(2);
}

await ensureDir(join(out, "media"));
const browser = await launch();
const results = [];
for (const s of scenarios) {
  const r = await runScenario(browser, s, { baseURL, mediaDir: join(out, "media"), mediaPrefix: "media/" });
  console.log(`${r.status === "passed" ? "✓" : "✗"} ${s.id}: ${s.title}`);
  results.push(r);
}
await browser.close();

const failed = results.filter((r) => r.status !== "passed");
const proof = {
  id: intent || "ROOMS",
  title,
  summary: `${results.length - failed.length} of ${results.length} scenario(s) passed.`,
  sections: [{ type: "scenarios", title: "Scenarios", surface: "ui", scenarios: results }],
};
await writeFile(join(out, "proof.json"), JSON.stringify(proof, null, 2));
console.log(`wrote ${join(out, "proof.json")}`);
process.exit(failed.length ? 1 : 0);

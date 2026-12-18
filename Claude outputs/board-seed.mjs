// Create a few test intents in an EXISTING ordos-board installation, from the
// examples in ordos-board/docs/formats (intent.example.json, proof.example.json).
//
// What it creates, every title starting with "[seed]":
//   1. the intent example as is, moved to the last state, with the proof example
//      filed on it and a comment;
//   2. a variant with an open question, in the second state, with a comment;
//   3. a title-only intent, left in the first state;
//   4. an intent that depends on 1, in the second state;
//   5. an intent closed right after its creation.
// States are read from GET /process, so this works with any configured process.
//
// Usage:
//   BOARD_URL=https://127.0.0.1:8443 BOARD_PASSWORD=... \
//   NODE_EXTRA_CA_CERTS=/path/to/ordos-board/data/tls/ca.pem \
//   node board-seed.mjs          # create the intents (refuses if [seed] intents are open)
//   node board-seed.mjs clean    # close every open [seed] intent (intents cannot be deleted)
//
// Environment:
//   BOARD_URL          server address used by this script (default https://127.0.0.1:8443)
//   BOARD_ORIGIN       public origin, the server's api-url (default: BOARD_URL)
//   BOARD_USER         account (default admin)
//   BOARD_PASSWORD     its password (required)
//   BOARD_FORMATS      folder holding the examples (default ../ordos-board/docs/formats
//                      next to this script)
//   BOARD_SEED_MOVE=no leave every intent in the first state (moves can fire webhooks,
//                      for example towards ordos)
//   BOARD_SEED_FORCE=yes create them even if [seed] intents are already open

import { readFile } from "node:fs/promises";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const address = (process.env.BOARD_URL ?? "https://127.0.0.1:8443").replace(/\/+$/, "");
const origin = (process.env.BOARD_ORIGIN ?? address).replace(/\/+$/, "");
const account = process.env.BOARD_USER ?? "admin";
const password = process.env.BOARD_PASSWORD;
const formats = resolve(process.env.BOARD_FORMATS ?? join(here, "..", "ordos-board", "docs", "formats"));
const mode = process.argv[2] ?? "seed";
const TAG = "[seed]";

if (!password) {
  console.error("BOARD_PASSWORD is required (see the header of this file).");
  process.exit(2);
}
if (mode !== "seed" && mode !== "clean") {
  console.error("usage: node board-seed.mjs [seed|clean]");
  process.exit(2);
}

let cookie = "";
let csrf = "";

async function call(method, path, body, headers = {}) {
  const sent = { Origin: origin, Accept: "application/json", ...headers };
  if (cookie !== "") sent.Cookie = cookie;
  if (csrf !== "") sent["X-CSRF-Token"] = csrf;
  if (body !== undefined) sent["Content-Type"] = "application/json";
  const answer = await fetch(address + "/api/v1" + path, {
    method,
    headers: sent,
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  for (const set of answer.headers.getSetCookie()) {
    const pair = set.split(";")[0];
    if (pair.includes("=")) cookie = pair;
  }
  const text = await answer.text();
  if (!answer.ok) throw new Error(`${method} ${path}: ${answer.status} ${text}`);
  return text === "" ? undefined : JSON.parse(text);
}

const readJSON = async (name) => JSON.parse(await readFile(join(formats, name), "utf8"));

async function openSeedIntents() {
  const found = [];
  let cursor;
  do {
    const query = new URLSearchParams({ search: TAG, closed: "false", limit: "200" });
    if (cursor) query.set("cursor", cursor);
    const page = await call("GET", `/intents?${query}`);
    found.push(...(page.items ?? []).filter((intent) => intent.title?.startsWith(TAG)));
    cursor = page.next;
  } while (cursor);
  return found;
}

const session = await call("POST", "/auth/login", { account, password });
csrf = session?.csrf ?? "";

if (mode === "clean") {
  const open = await openSeedIntents();
  for (const intent of open) await call("POST", `/intents/${encodeURIComponent(intent.id)}:close`);
  console.log(`closed ${open.length} ${TAG} intents`);
  process.exit(0);
}

const already = await openSeedIntents();
if (already.length > 0 && process.env.BOARD_SEED_FORCE !== "yes") {
  console.error(
    `${already.length} open ${TAG} intents already exist (${already.map((i) => i.id).join(", ")}).\n` +
      "Run `node board-seed.mjs clean` first, or set BOARD_SEED_FORCE=yes.",
  );
  process.exit(1);
}

const intentExample = await readJSON("intent.example.json");
const proofExample = await readJSON("proof.example.json");

const process_ = await call("GET", "/process");
const states = (process_.states ?? []).filter((state) => !state.outside).map((state) => state.key);
if (states.length === 0) throw new Error("the configured process has no state to use");
const state = (index) => states[Math.min(index, states.length - 1)];
const move = process.env.BOARD_SEED_MOVE !== "no";

async function create(document) {
  const { id, ...withoutId } = document; // the server assigns the identifier
  return call("POST", "/intents", withoutId);
}

async function moveTo(intent, target) {
  if (!move || intent.state === target) return;
  await call("POST", `/intents/${encodeURIComponent(intent.id)}:transition`, { state: target });
}

const comment = (intent, text) =>
  call("POST", `/intents/${encodeURIComponent(intent.id)}/comments`, { text });

// 1. The example as is, with its proof.
const proven = await create({ ...intentExample, title: `${TAG} ${intentExample.title}` });
await call(
  "PUT",
  `/intents/${encodeURIComponent(proven.id)}/proof`,
  { ...proofExample, id: proven.id, title: `${TAG} ${proofExample.title}` },
);
await comment(proven, "The proof covers both acceptance criteria. Seed data, not a real review.");
await moveTo(proven, state(states.length - 1));

// 2. A variant that still has a question open.
const questioned = await create({
  ...intentExample,
  title: `${TAG} Rename an item`,
  want: "Let an operator rename an item without losing its history.",
  document: [
    ...intentExample.document.filter((section) => section.type !== "architecture"),
    {
      type: "question",
      title: "Keep the previous names?",
      body: "Should the details page list the previous names, or only the current one?",
      open: true,
    },
  ],
});
await comment(questioned, "Only the current one for now; the history can come later.");
await moveTo(questioned, state(1));

// 3. A title is enough to start an intent.
await create({ title: `${TAG} Export items as CSV` });

// 4. Depends on intent 1.
const dependent = await create({
  title: `${TAG} Delete an item`,
  want: "Let an operator delete an item created by mistake.",
  document: [
    {
      type: "criteria",
      title: "Acceptance criteria",
      items: ["A deleted item no longer appears in the list.", "Deleting an unknown item returns 404."],
    },
  ],
});
await call("PATCH", `/intents/${encodeURIComponent(dependent.id)}`, { dependencies: [proven.id] });
await moveTo(dependent, state(1));

// 5. Closed.
const closed = await create({ title: `${TAG} Import items from a spreadsheet` });
await call("POST", `/intents/${encodeURIComponent(closed.id)}:close`);

console.log(
  `created 5 ${TAG} intents: ${[proven, questioned, dependent, closed].map((i) => i.id).join(", ")} and one title-only intent`,
);
console.log(move ? `states used: ${[...new Set([state(0), state(1), state(states.length - 1)])].join(", ")}` : "all left in the first state");

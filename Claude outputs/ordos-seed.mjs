// Fill an EXISTING ordos installation with test data.
//
// Adapted from ordos/ui/tools/seed.mjs (commit f998899). The original starts its
// own disposable server and replaces every definition; this version:
//   - connects to the server given in the environment;
//   - prefixes everything it creates with "seed" so it never collides with your data;
//   - merges its workflows and trigger into the current definitions instead of
//     replacing them, and leaves your other drafts alone;
//   - creates model tariffs only when missing and does not touch project settings
//     unless ORDOS_SEED_SETTINGS=yes.
//
// Usage:
//   ORDOS_URL=https://127.0.0.1:8444 ORDOS_PASSWORD=... \
//   NODE_EXTRA_CA_CERTS=/path/to/ordos/data/tls/ca.pem \
//   node ordos-seed.mjs            # load the data
//   node ordos-seed.mjs clean      # remove the seed workflows, trigger, assets and secret
//
// Environment:
//   ORDOS_URL            server address used by this script (default https://127.0.0.1:8444)
//   ORDOS_ORIGIN         public origin, the server's api-url (default: ORDOS_URL)
//   ORDOS_USER           administrator account (default admin)
//   ORDOS_PASSWORD       its password (required)
//   ORDOS_SEED_IMAGE     job image (default busybox:latest)
//   ORDOS_SEED_WAIT=no   do not wait for runs to finish
//   ORDOS_SEED_SETTINGS=yes  also set technicalRetry to 2 attempts / 1s (project-wide)

const address = (process.env.ORDOS_URL ?? "https://127.0.0.1:8444").replace(/\/+$/, "");
const origin = (process.env.ORDOS_ORIGIN ?? address).replace(/\/+$/, "");
const operator = process.env.ORDOS_USER ?? "admin";
const password = process.env.ORDOS_PASSWORD;
const image = process.env.ORDOS_SEED_IMAGE ?? "busybox:latest";
const mode = process.argv[2] ?? "seed";

if (!password) {
  console.error("ORDOS_PASSWORD is required (see the header of this file).");
  process.exit(2);
}
if (mode !== "seed" && mode !== "clean") {
  console.error("usage: node ordos-seed.mjs [seed|clean]");
  process.exit(2);
}

// Every name created here starts with this prefix.
const P = "seed";

let cookie = "";
let csrf = "";

async function call(method, path, body, { allow = [] } = {}) {
  const headers = { Origin: origin, Accept: "application/json" };
  if (cookie !== "") headers.Cookie = cookie;
  if (csrf !== "") headers["X-CSRF-Token"] = csrf;
  if (body !== undefined) headers["Content-Type"] = "application/json";
  const answer = await fetch(address + "/api/v1" + path, {
    method,
    headers,
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  for (const set of answer.headers.getSetCookie()) {
    const pair = set.split(";")[0];
    if (pair.includes("=")) cookie = pair;
  }
  const text = await answer.text();
  if (allow.includes(answer.status)) return { status: answer.status };
  if (!answer.ok) throw new Error(`${method} ${path}: ${answer.status} ${text}`);
  return text === "" ? undefined : JSON.parse(text);
}

const b64 = (text) => Buffer.from(text, "utf8").toString("base64url");

async function publishAsset(key, text) {
  const url = `${address}/api/v1/assets/objects/${b64(key)}?allowMissing=true&force=true`;
  const answer = await fetch(url, {
    method: "PUT",
    headers: {
      Origin: origin,
      Cookie: cookie,
      "X-CSRF-Token": csrf,
      "Content-Type": "application/octet-stream",
    },
    body: text,
  });
  if (!answer.ok)
    throw new Error(`PUT /assets/objects/${key}: ${answer.status} ${await answer.text()}`);
}

const job = (commands, more = {}) => ({
  image,
  commands: commands.map((command) =>
    typeof command === "string" ? { run: command } : command,
  ),
  ...more,
});

const W = { review: `${P}-review`, release: `${P}-release`, ingest: `${P}-ingest` };
const ENDPOINT = `${P}-forge`;
const HOOK = `/api/v1/hooks/${ENDPOINT}`;
const SECRET = `${P}-model-key`;
const ACCOUNT = `${P}-reporter`;
const ASSETS = [`${P}/house-rules/REVIEW.md`, `${P}/house-rules/CHECKLIST.md`];

const workflows = {
  [W.review]: {
    concurrencyGroup: W.review,
    triggers: [{ endpoint: ENDPOINT, trigger: "opened" }],
    steps: [
      { name: "triage", jobs: ["read"], transitions: [{ on: "analyse", step: "analyse" }] },
      { name: "analyse", jobs: ["style", "tests"] },
      { name: "report", jobs: ["write"] },
    ],
    jobs: {
      read: job(
        [
          `ordosw objects get assets/${ASSETS[0]} ./REVIEW.md && cat REVIEW.md`,
          {
            agent: "cat",
            input: "stdin",
            prompt: "# What to look at\n\nRead the change before saying anything about it.\n",
          },
          {
            agent: "printf '%s\\n' {{prompt}}",
            input: "env",
            prompt: "# What to write\n\nOne paragraph, no more.\n",
          },
          '"$HOME"/.bin/ordosw output action analyse',
        ],
        { access: { write: { objects: ["output"] } } },
      ),
      style: job([
        'echo "no style to speak of"',
        '"$HOME"/.bin/ordosw tokens --model claude-opus-5 --input 24000 --output 3100 --cached-input 18000 --count cache-write=2400',
      ]),
      tests: job(
        [
          'echo "the tests are green"',
          'test -n "$MODEL_KEY"',
          '"$HOME"/.bin/ordosw tokens --model claude-haiku-4-5 --input 9000 --output 900',
        ],
        { env: { MODEL_KEY: { secret: SECRET } } },
      ),
      write: job(['echo "written up"']),
    },
  },
  [W.release]: {
    triggers: [{ endpoint: ENDPOINT, trigger: "tagged" }],
    steps: [
      { name: "build", jobs: ["compile"] },
      { name: "publish", jobs: ["push"] },
    ],
    jobs: {
      compile: job(['echo "built"']),
      // A worker crash exercises technical retries; this run ends failed on purpose.
      push: job(['echo "pushing"', 'kill -ABRT "$(pidof ordosw)"']),
    },
  },
  [W.ingest]: {
    image,
    env: { LEVEL: "workflow", PROJECT: "test" },
    prompts: { feed: "Read the feed using the shared instructions." },
    steps: [{ name: "read", env: { LEVEL: "step" }, jobs: ["fetch"] }],
    jobs: {
      fetch: job(
        [
          'echo "read the feed"',
          'test "$LEVEL" = step && test "$PROJECT" = test && test "$LOCAL" = job',
          { agent: "cat", input: "stdin", prompt: { prompt: "feed" } },
        ],
        { image: "", env: { LOCAL: "job" } },
      ),
    },
  },
};

const endpoints = {
  [ENDPOINT]: {
    path: HOOK,
    proof: { type: "none" },
    triggers: {
      opened: {
        when: 'body.action == "opened"',
        identifier: `"${P}-change/" + body.number`,
        event: "opened",
      },
      tagged: {
        when: 'body.action == "tagged"',
        identifier: `"${P}-tag/" + body.tag`,
        event: "tagged",
      },
    },
  },
};

// Open a draft from the current version, let `change` edit its definitions,
// then validate and publish it. Other drafts are not touched.
async function changeDefinitions(name, change) {
  const created = await call("POST", "/definitions/drafts", { name });
  const draft = await call("GET", `/definitions/drafts/${created.id}`);
  const definitions = draft.definitions ?? {};
  definitions.workflows ??= {};
  definitions.triggers ??= {};
  change(definitions);
  try {
    const saved = await call("PUT", `/definitions/drafts/${created.id}`, {
      etag: draft.etag,
      definitions,
    });
    await call("POST", `/definitions/drafts/${created.id}:validate`);
    await call(
      "POST",
      `/definitions/drafts/${created.id}:publish?etag=${encodeURIComponent(saved.etag)}`,
    );
  } catch (error) {
    await call("DELETE", `/definitions/drafts/${created.id}`, undefined, { allow: [404] });
    throw error;
  }
}

async function deliverHook(body) {
  const answer = await fetch(address + HOOK, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
  if (!answer.ok) throw new Error(`POST ${HOOK}: ${answer.status} ${await answer.text()}`);
}

const startRun = (workflow, type, id, event) =>
  call("POST", "/runs", {
    workflow,
    element: { type, id },
    ...(event === undefined ? {} : { event: { name: event.name, content: event.content } }),
  });

async function waitForRun(run, timeoutMs = 180000) {
  if (process.env.ORDOS_SEED_WAIT === "no") return undefined;
  const deadline = Date.now() + timeoutMs;
  for (;;) {
    const state = await call("GET", `/runs/${run}`);
    if (state.state !== "queued" && state.state !== "running") return state;
    if (Date.now() > deadline) throw new Error(`run ${run} was still ${state.state}`);
    await new Promise((waited) => setTimeout(waited, 1000));
  }
}

const login = await call("POST", "/auth/login", { id: operator, password });
csrf = login?.csrf ?? "";

if (mode === "clean") {
  for (const workflow of Object.values(W))
    await call("POST", `/workflows/${workflow}:stop`, undefined, { allow: [404] });
  await changeDefinitions(`${P}: remove`, (definitions) => {
    for (const workflow of Object.values(W)) delete definitions.workflows[workflow];
    delete definitions.triggers[ENDPOINT];
  });
  for (const key of ASSETS)
    await call("DELETE", `/assets/objects/${b64(key)}`, undefined, { allow: [404] });
  await call("DELETE", `/secrets/${SECRET}`, undefined, { allow: [404, 409] });
  await call("DELETE", `/iam/serviceAccounts/${ACCOUNT}`, undefined, { allow: [404] });
  console.log("removed the seed workflows, trigger, assets, secret and service account");
  console.log("runs and elements already recorded stay in the history; model tariffs are kept");
  process.exit(0);
}

await publishAsset(ASSETS[0], "# House rules\n\nRead the change before saying anything about it.\n");
await publishAsset(ASSETS[1], "- tests\n- style\n- documentation\n");

await call("PUT", `/secrets/${SECRET}?allowMissing=true`, { value: "not-a-real-key" });

const account = await call("POST", `/iam/serviceAccounts/${ACCOUNT}`, {}, { allow: [409] });
if (account?.status !== 409)
  await call("POST", `/iam/serviceAccounts/${ACCOUNT}/keys`, { mode: "generate" });

const tariffs = {
  "claude-opus-5": {
    input: "15.000000",
    output: "75.000000",
    "cached-input": "1.500000",
    "cache-write": "18.750000",
  },
  "claude-haiku-4-5": { input: "1.000000", output: "5.000000" },
};
const known = new Set(
  ((await call("GET", "/models"))?.items ?? []).map((item) => item.model ?? item.name),
);
for (const [model, prices] of Object.entries(tariffs)) {
  if (known.has(model)) continue; // never overwrite your own tariffs
  await call("PUT", `/models/${b64(model)}?allowMissing=true`, { model, currency: "USD", prices });
}

if (process.env.ORDOS_SEED_SETTINGS === "yes")
  await call("PATCH", "/settings", {
    technicalRetry: { attempts: 2, delay: "1s", maximumDelay: "1s" },
  });

await changeDefinitions(`${P}: add test workflows`, (definitions) => {
  Object.assign(definitions.workflows, workflows);
  Object.assign(definitions.triggers, endpoints);
});
// A previous run of this script may have left seed-ingest paused.
await call("POST", `/workflows/${W.ingest}:resume`, undefined, { allow: [400, 404, 409] });

const done = [
  await startRun(W.review, `${P}-change`, "1841", { name: "opened", content: '{"action":"opened"}' }),
  await startRun(W.release, `${P}-tag`, "v2-4-0"),
  await startRun(W.ingest, `${P}-feed`, "nightly"),
  await startRun(W.review, `${P}-change`, "1842"),
];
for (const run of done) {
  const end = await waitForRun(run.id);
  if (end) console.log(`  run ${run.id}: ${end.state}`);
}

// A paused workflow keeps its new run queued.
await call("POST", `/workflows/${W.ingest}:pause`);
await startRun(W.ingest, `${P}-feed`, "hourly");

const paused = await startRun(W.review, `${P}-change`, "1843");
for (let tries = 0; ; tries += 1) {
  try {
    await call("POST", `/runs/${paused.id}:pause`);
    break;
  } catch (error) {
    if (tries >= 10) throw error;
    await new Promise((waited) => setTimeout(waited, 300));
  }
}

// One request that starts a run, one that matches no trigger.
await deliverHook({ action: "opened", number: "2077" });
await deliverHook({ action: "closed", number: "2078" });

console.log(`seeded ${done.length + 2} runs and 2 hook requests on ${Object.keys(workflows).length} workflows (${Object.values(W).join(", ")})`);
console.log(`${W.ingest} is left paused with one queued run: POST /api/v1/workflows/${W.ingest}:resume to release it`);

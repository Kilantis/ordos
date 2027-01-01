// Populate a disposable server with workflows, assets, usage and runs in several states.
import { execFileSync } from "node:child_process";
import { fileURLToPath } from "node:url";
import { dirname, join } from "node:path";

const tools = dirname(fileURLToPath(import.meta.url));
const output = execFileSync("bash", [join(tools, "project.sh"), "start"], {
  encoding: "utf8",
}).trim();
const connection =
  /running (\S+) origin=(\S+) operator=(\S+) password=(\S+)/.exec(output);
if (connection === null)
  throw new Error("Unable to read the test server address");
const [, address, origin, operator, password] = connection;

const image = "busybox:latest";

let cookie = "";
let csrf = "";

async function request(method, path, body) {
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
  const read = text === "" ? undefined : JSON.parse(text);
  if (!answer.ok) {
    throw new Error(`${method} ${path}: ${answer.status} ${text}`);
  }
  return read;
}

const job = (description, commands, more = {}) => ({
  description,
  image,
  commands: commands.map((command) =>
    typeof command === "string" ? { run: command } : command,
  ),
  ...more,
});

async function writeFile(key, text) {
  const encoded = Buffer.from(key, "utf8").toString("base64url");
  const url = `${address}/api/v1/files/${encoded}`;
  const answer = await fetch(url, {
    method: "PUT",
    headers: {
      Origin: origin,
      Cookie: cookie,
      "X-CSRF-Token": csrf,
      "Content-Type": "application/octet-stream",
      "If-None-Match": "*",
    },
    body: text,
  });
  // A server seeded before already has the file.
  if (!answer.ok && answer.status !== 412)
    throw new Error(
      `PUT /files/${key}: ${answer.status} ${await answer.text()}`,
    );
}

const workflows = {
  review: {
    description: "Reads a change, analyses it and writes a report.",
    concurrencyGroup: "review",
    triggers: [{ endpoint: "forge", trigger: "opened" }],
    steps: [
      {
        name: "triage",
        description: "Decides whether the change needs an analysis.",
        jobs: ["read"],
        transitions: [{ on: "analyse", step: "analyse" }],
      },
      {
        name: "analyse",
        description: "Checks the style and the tests.",
        jobs: ["style", "tests"],
      },
      {
        name: "report",
        description: "Writes up the findings.",
        jobs: ["write"],
      },
    ],
    jobs: {
      read: job("Reads the change and the house rules.", [
        "ordosw files get house-rules/REVIEW.md ./REVIEW.md && cat REVIEW.md",
        {
          agent: "cat",
          input: "stdin",
          prompt:
            "# What to look at\n\nRead the change before saying anything about it.\n",
        },
        {
          agent: "printf '%s\\n' {{prompt}}",
          input: "env",
          prompt: "# What to write\n\nOne paragraph, no more.\n",
        },
        '"$HOME"/.bin/ordosw output action analyse',
      ], { access: { write: { output: true } } }),
      style: job("Looks for style problems.", [
        'echo "no style to speak of"',
        "ordosw output add findings --data-json '{\"style\": \"ok\"}'",
        '"$HOME"/.bin/ordosw tokens --model claude-opus-5 --input 24000 --output 3100 --cached-input 18000 --count cache-write=2400',
      ]),
      tests: job(
        "Runs the tests.",
        [
          'echo "the tests are green"',
          'test -n "$MODEL_KEY"',
          '"$HOME"/.bin/ordosw tokens --model claude-haiku-4-5 --input 9000 --output 900',
        ],
        { env: { MODEL_KEY: { secret: "model-key" } } },
      ),
      write: job("Writes the report.", ['echo "written up"']),
    },
  },
  release: {
    description: "Builds a tagged version and publishes it.",
    triggers: [{ endpoint: "forge", trigger: "tagged" }],
    steps: [
      {
        name: "build",
        description: "Builds the version.",
        jobs: ["compile"],
      },
      {
        name: "publish",
        description: "Publishes the version.",
        jobs: ["push"],
      },
    ],
    jobs: {
      compile: job("Compiles the sources.", ['echo "built"']),
      // A worker crash exercises technical retries; a command exit does not.
      push: job("Pushes the result.", [
        'echo "pushing"',
        'kill -ABRT "$(pidof ordosw)"',
      ], { access: { read: { knowledge: [] }, write: { entries: true } } }),
    },
  },
  ingest: {
    description: "Reads the feed.",
    image: "busybox:latest",
    env: { LEVEL: "workflow", PROJECT: "test" },
    prompts: { feed: "Read the feed using the shared instructions." },
    steps: [
      {
        name: "read",
        description: "Reads the feed once.",
        env: { LEVEL: "step" },
        jobs: ["fetch"],
      },
    ],
    jobs: { fetch: job("Reads the feed with the shared instructions.", [
      'echo "read the feed"',
      'test "$LEVEL" = step && test "$PROJECT" = test && test "$LOCAL" = job',
      { agent: "cat", input: "stdin", prompt: { prompt: "feed" } },
    ], { image: "", env: { LOCAL: "job" } }) },
  },
};

const endpoints = {
  forge: {
    path: "/api/v1/hooks/forge",
    proof: { type: "none" },
    triggers: {
      opened: {
        when: 'body.action == "opened"',
        identifier: '"change/" + body.number',
        event: "opened",
      },
      tagged: {
        when: 'body.action == "tagged"',
        identifier: '"tag/" + body.tag',
        event: "tagged",
      },
    },
  },
};

async function publishDefinitions() {
  const { items } = await request("GET", "/definitions/drafts");
  for (const current of items)
    await request("DELETE", `/definitions/drafts/${current.id}`);
  const draft = await request("POST", "/definitions/drafts");
  const saved = await request("PUT", `/definitions/drafts/${draft.id}`, {
    etag: draft.etag,
    definitions: { workflows, triggers: endpoints },
  });
  await request("POST", `/definitions/drafts/${draft.id}:validate`);
  await request("POST", `/definitions/drafts/${draft.id}:publish?etag=${encodeURIComponent(saved.etag)}`);
}

async function deliverHook(path, body) {
  const answer = await fetch(address + path, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
  if (!answer.ok) {
    throw new Error(`POST ${path}: ${answer.status} ${await answer.text()}`);
  }
}

const startRun = (workflow, type, id, event) =>
  request("POST", "/runs", {
    workflow,
    element: { type, id },
    ...(event === undefined
      ? {}
      : { event: { name: event.name, content: event.content } }),
  });

async function waitForRun(run, timeoutMs = 180000) {
  if (process.env.ORDOS_SEED_WAIT === "no") return undefined;
  const deadline = Date.now() + timeoutMs;
  for (;;) {
    const runState = await request("GET", `/runs/${run}`);
    if (runState.state !== "queued" && runState.state !== "running")
      return runState;
    if (Date.now() > deadline)
      throw new Error(`run ${run} was still ${runState.state}`);
    await new Promise((waited) => setTimeout(waited, 1000));
  }
}

await request("POST", "/auth/login", { id: operator, password }).then(
  (login) => {
    csrf = login.csrf ?? "";
  },
);

await writeFile(
  "house-rules/REVIEW.md",
  "# House rules\n\nRead the change before saying anything about it.\n",
);
await writeFile(
  "house-rules/CHECKLIST.md",
  "- tests\n- style\n- documentation\n",
);

await request("PUT", "/secrets/model-key?allowMissing=true", {
  value: "not-a-real-key",
});
await request("POST", "/iam/serviceAccounts/reporter", {});
await request("POST", "/iam/serviceAccounts/reporter/keys", {mode: "generate"});

for (const [model, prices] of Object.entries({
  "claude-opus-5": {
    input: "15.000000",
    output: "75.000000",
    "cached-input": "1.500000",
    "cache-write": "18.750000",
  },
  "claude-haiku-4-5": { input: "1.000000", output: "5.000000" },
})) {
  // A model name is opaque, so the path carries its base64url encoding, and
  // creating a tariff needs allowMissing.
  const encoded = Buffer.from(model, "utf8").toString("base64url");
  await request("PUT", `/models/${encoded}?allowMissing=true`, {
    model,
    currency: "USD",
    prices,
  });
}

await request('PATCH', '/settings', { technicalRetry: { attempts: 2, delay: '1s', maximumDelay: '1s' } });
await publishDefinitions();

const done = [
  await startRun("review", "change", "1841", {
    name: "opened",
    content: '{"action":"opened"}',
  }),
  await startRun("release", "tag", "v2-4-0"),
  await startRun("ingest", "feed", "nightly"),
  await startRun("review", "change", "1842"),
];
for (const run of done) await waitForRun(run.id);

await request("POST", "/workflows/ingest:pause");
await startRun("ingest", "feed", "hourly");

const paused = await startRun("review", "change", "1843");
for (let tries = 0; ; tries += 1) {
  try {
    await request("POST", `/runs/${paused.id}:pause`);
    break;
  } catch (error) {
    if (tries >= 10) throw error;
    await new Promise((waited) => setTimeout(waited, 300));
  }
}

await deliverHook("/api/v1/hooks/forge", { action: "opened", number: "2077" });
await deliverHook("/api/v1/hooks/forge", { action: "closed", number: "2078" });

console.log(
  `seeded ${done.length + 2} runs, ${Object.keys(workflows).length} workflows`,
);

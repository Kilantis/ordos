import { renamePrompt } from "./workflow-draft";
import { workflowUses } from "../prompts/usages";
import { expect, test } from "vitest";
import {
  blank,
  emptyJob,
  updateJob,
  removeUnreferencedJobs,
} from "./workflow-draft";
import {
  checkShape,
  fromWorkflow,
  workflowSpec,
  transitionSpec,
  fromTransitions,
} from "./workflow-contract";
import type { WorkflowSpec } from "./workflow-contract";

function example() {
  const d = blank();
  d.workflow = "build";
  d.steps = [
    {
      name: "compile",
      timeout: "45m",
      jobs: [
        {
          ...emptyJob("build"),
          image: "golang",
          sequence: [{ type: "cmd", id: "build", command: "go build ./..." }],
          timeout: "30m",
          env: [
            { key: "GOFLAGS", value: "-mod=readonly" },
            { key: "TOKEN", value: { secret: "registry" } },
          ],
          files: [
            { key: "~/.ssh/key", value: { secret: "git-key" } },
            { key: "~/.gitconfig", value: "[user]\n  name = Demo\n" },
          ],
          access: {
            read: { files: false },
            write: { scratch: true, memory: true },
          },
        },
      ],
    },
  ];
  return d;
}
test("workflow conversion preserves the complete job contract", () => {
  const d = example();
  d.priority = "5";
  d.aggregate = true;
  const definition = workflowSpec(d);
  expect(definition.priority).toBe(5);
  expect(definition.aggregate).toBe(true);
  expect(definition.steps[0]).toEqual({
    name: "compile",
    timeout: "45m",
    jobs: ["build"],
  });
  expect(definition.jobs.build).toEqual({
    image: "golang",
    commands: [{ run: "go build ./..." }],
    timeout: "30m",
    env: { GOFLAGS: "-mod=readonly", TOKEN: { secret: "registry" } },
    files: {
      "~/.ssh/key": { secret: "git-key" },
      "~/.gitconfig": "[user]\n  name = Demo\n",
    },
    access: {
      read: { files: false },
      write: { scratch: true, memory: true },
    },
  });
});
test("transitions live in the source step and support workflow plus destination step", () => {
  const d = example();
  d.transitions = [
    {
      from: "compile",
      on: "ready",
      to: { type: "workflow", value: "release" },
      destinationStep: "publish",
      continue: true,
      emits: "built",
      loopLimit: "0",
    },
  ];
  const definition = workflowSpec(d);
  expect(definition).not.toHaveProperty("transitions");
  expect(definition.steps[0].transitions).toEqual([
    {
      on: "ready",
      continue: true,
      workflow: "release",
      step: "publish",
      emits: "built",
      loopLimit: 0,
    },
  ]);
});
test("after preserves multiline shell commands literally", () => {
  const d = example();
  d.steps[0].after = {
    ...emptyJob("collect"),
    image: "alpine",
    sequence: [
      {
        type: "cmd",
        id: "collect",
        command: "echo 'hello'\nprintf '%s' '$HOME'\n\n",
      },
    ],
    access: { write: { knowledge: [] } },
  };
  const spec = workflowSpec(d);
  expect(spec.jobs.collect.access?.write?.knowledge).toEqual([]);
  expect(workflowSpec(fromWorkflow(spec, d))).toEqual(spec);
  expect(spec.jobs.collect.commands).toEqual(
    d.steps[0].after!.sequence.map((item) => ({
      run: item.command,
    })),
  );
});
test("reading and exporting a complete definition preserves all supported fields", () => {
  const d = example();
  const spec = workflowSpec(d);
  expect(workflowSpec(fromWorkflow(spec, d))).toEqual(spec);
});
test("invalid numeric settings and duplicate environment variables cannot silently change on export", () => {
  const d = example();
  d.priority = "oops";
  expect(() => workflowSpec(d)).toThrow("whole number");
  d.priority = "";
  d.steps[0].jobs[0].env = [
    { key: "X", value: "1" },
    { key: "X", value: "2" },
  ];
  expect(() => workflowSpec(d)).toThrow("Duplicate destination");
});

test("concurrency limits and knowledge prefixes survive import and export", () => {
  const d = example();
  d.maxConcurrentRuns = "2";
  d.maxConcurrentGroupRuns = "4";
  d.steps[0].jobs[0].access = { read: { knowledge: ["rules/", "guides/"] } };
  const spec = workflowSpec(d);
  expect(spec.maxConcurrentRuns).toBe(2);
  expect(spec.maxConcurrentGroupRuns).toBe(4);
  expect(spec.jobs.build.access?.read?.knowledge).toEqual([
    "rules/",
    "guides/",
  ]);
  expect(workflowSpec(fromWorkflow(spec, d))).toEqual(spec);
});
test("an unnamed transition cannot be exported as an executable definition", () => {
  const d = example();
  d.transitions = [
    {
      from: "compile",
      on: "",
      to: { type: "step", value: "compile" },
      emits: "",
      loopLimit: "",
    },
  ];
  expect(() => workflowSpec(d)).toThrow("named action");
});

test("access defaults and explicit refusals survive JSON import and export", () => {
  for (const access of [
    {},
    { read: { knowledge: [], memory: false }, write: { files: false } },
  ]) {
    const draft = blank();
    draft.steps[0].jobs[0].access = access;
    const spec = workflowSpec(draft);
    const restored = fromWorkflow(JSON.parse(JSON.stringify(spec)));
    expect(restored.steps[0].jobs[0].access).toEqual(access);
    expect(workflowSpec(restored)).toEqual(spec);
  }
});

test("reused jobs are defined once and keep unused definitions", () => {
  const original = workflowSpec(example());
  original.steps.push({ name: "repeat", jobs: ["build"], after: "collect" });
  original.jobs.collect = {
    image: "alpine",
    commands: [{ run: "echo done" }],
  };
  original.jobs.unused = {
    image: "alpine",
    commands: [{ agent: "claude -p", input: "env", prompt: "Review." }],
  };
  const draft = fromWorkflow(original);
  const restored = workflowSpec(draft);
  expect(restored.steps.map((step) => step.jobs)).toEqual([
    ["build"],
    ["build"],
  ]);
  expect(Object.keys(restored.jobs).sort()).toEqual([
    "build",
    "collect",
    "unused",
  ]);
  expect(restored.jobs.unused.commands).toEqual(original.jobs.unused.commands);
});

test("renaming and editing a shared job updates every reference", () => {
  const spec = workflowSpec(example());
  spec.steps.push({ name: "repeat", jobs: ["build"] });
  const draft = fromWorkflow(spec);
  const renamed = updateJob(draft, draft.steps[0].jobs[0], {
    name: "compile",
    image: "golang:latest",
  });
  const saved = workflowSpec(renamed);
  expect(saved.steps.map((step) => step.jobs)).toEqual([
    ["compile"],
    ["compile"],
  ]);
  expect(saved.jobs.build).toBeUndefined();
  expect(saved.jobs.compile.image).toBe("golang:latest");
  expect(() =>
    updateJob(renamed, renamed.steps[0].jobs[0], { name: "compile" }),
  ).not.toThrow();
});

test("missing draft references remain unresolved until the job is edited", () => {
  const draft = fromWorkflow({
    steps: [{ name: "build", jobs: ["missing"] }],
    jobs: {},
  });
  expect(workflowSpec(draft).jobs).toEqual({});
  const edited = updateJob(draft, draft.steps[0].jobs[0], { image: "alpine" });
  expect(workflowSpec(edited).jobs.missing.image).toBe("alpine");
});

test("removing a last use deletes its job but preserves other references and unused declarations", () => {
  const spec = workflowSpec(example());
  spec.jobs.setup = { image: "alpine" };
  spec.jobs.finish = { image: "alpine" };
  spec.jobs.unused = { image: "alpine" };
  spec.steps[0].before = "setup";
  spec.steps[0].after = "finish";
  spec.steps.push({ name: "repeat", jobs: ["build"] });
  const draft = fromWorkflow(spec);
  const withoutExtras = removeUnreferencedJobs(draft, {
    ...draft,
    steps: [
      { ...draft.steps[0], before: undefined, after: undefined },
      draft.steps[1],
    ],
  });
  expect(Object.keys(workflowSpec(withoutExtras).jobs).sort()).toEqual([
    "build",
    "unused",
  ]);
  const withoutFirst = removeUnreferencedJobs(withoutExtras, {
    ...withoutExtras,
    steps: withoutExtras.steps.slice(1),
  });
  expect(Object.keys(workflowSpec(withoutFirst).jobs).sort()).toEqual([
    "build",
    "unused",
  ]);
  const withoutLast = removeUnreferencedJobs(withoutFirst, {
    ...withoutFirst,
    steps: [{ ...withoutFirst.steps[0], jobs: [] }],
  });
  expect(Object.keys(workflowSpec(withoutLast).jobs)).toEqual(["unused"]);
  expect(() =>
    updateJob(draft, draft.steps[0].jobs[0], { name: "unused" }),
  ).toThrow("already exists");
});

test("command shortcuts and agent input modes survive editor round trips", () => {
  const spec = workflowSpec(example());
  spec.jobs.build.commands = [
    { files: "get sources/ sources --recursive" },
    { scratch: "put notes.md notes.md" },
    { resources: "get rules.md rules.md" },
    { input: "list > inputs.json" },
    { output: "action ready --element intent --id 42 --body result.json" },
    { knowledge: "search architecture" },
    { memory: "list" },
    { secret: "file gitlab-token token --mode 0400" },
    { variable: "get ordos-board-ca --out ca.pem" },
    { agent: "claude -p", input: "env", prompt: "Review the code." },
  ];
  spec.jobs.build.access = {
    read: { secrets: ["gitlab-token"], memory: false },
    write: { output: true, scratch: true },
  };
  expect(workflowSpec(fromWorkflow(spec))).toEqual(spec);
});

test("renaming a prompt updates every job use and unused declarations", () => {
  const draft = fromWorkflow({
    prompts: { review: "Instructions" },
    context: [{ prompt: "review" }, "Answer in French."],
    files: { "AGENTS.md": { prompt: "review" } },
    steps: [
      { name: "one", before: "inspect", jobs: ["inspect"], after: "inspect" },
      { name: "two", jobs: ["inspect"], context: { prompt: "review" } },
    ],
    jobs: {
      inspect: {
        commands: [
          {
            agent: "cat",
            input: "stdin",
            prompt: [{ prompt: "review" }, "Then report."],
          },
        ],
      },
      unused: {
        commands: [
          { agent: "cat", input: "stdin", prompt: { prompt: "review" } },
        ],
      },
    },
  });
  const next = renamePrompt(draft, "review", "security");
  const spec = workflowSpec(next);
  expect(workflowUses(next, "security")).toHaveLength(5);
  expect(workflowUses(next, "review")).toEqual([]);
  expect(spec.prompts).toEqual({ security: "Instructions" });
  expect(spec.context).toEqual([{ prompt: "security" }, "Answer in French."]);
  expect(spec.files).toEqual({ "AGENTS.md": { prompt: "security" } });
  expect(spec.steps[1].context).toEqual({ prompt: "security" });
  expect(spec.jobs.inspect.commands?.[0].prompt).toEqual([
    { prompt: "security" },
    "Then report.",
  ]);
  expect(spec.jobs.unused.commands?.[0].prompt).toEqual({ prompt: "security" });
  expect(draft.prompts).toEqual({ review: "Instructions" });
});

test("variable and parameter references survive editing at every inheritance level", () => {
  const d = example();
  const shared = {
    ...emptyJob(""),
    env: [{ key: "URL", value: { variable: "api-url" } }],
  };
  d.defaults = shared;
  d.steps[0].defaults = {
    ...shared,
    env: [{ key: "URL", value: { parameter: "test-url" } }],
  };
  d.steps[0].jobs[0].files = [
    { key: "~/.ssh/known_hosts", value: { parameter: "known-hosts" } },
  ];
  d.steps[0].jobs[0].access.read = { variables: [], parameters: ["api-url"] };
  const spec = workflowSpec(d);
  expect(spec.env).toEqual({ URL: { variable: "api-url" } });
  expect(spec.steps[0].env).toEqual({ URL: { parameter: "test-url" } });
  expect(spec.jobs.build.files).toEqual({
    "~/.ssh/known_hosts": { parameter: "known-hosts" },
  });
  expect(workflowSpec(fromWorkflow(spec, d))).toEqual(spec);
});

test("runner tags retain overrides and explicit empty lists at every level", () => {
  const spec = workflowSpec(example());
  spec.runnerTags = ["linux", "claude"];
  spec.steps[0].runnerTags = ["codex"];
  spec.jobs.build.runnerTags = [];
  expect(workflowSpec(fromWorkflow(spec))).toEqual(spec);
  const inherited = structuredClone(spec);
  delete inherited.jobs.build.runnerTags;
  expect(
    workflowSpec(fromWorkflow(inherited)).jobs.build.runnerTags,
  ).toBeUndefined();
});

test("working directories round trip at every level", () => {
  const spec = workflowSpec(example());
  spec.workdir = "/work";
  spec.steps[0].workdir = "/step";
  spec.jobs.build.workdir = "/tmp";
  expect(workflowSpec(fromWorkflow(spec))).toEqual(spec);
  const inherited = structuredClone(spec);
  delete inherited.jobs.build.workdir;
  expect(
    workflowSpec(fromWorkflow(inherited)).jobs.build.workdir,
  ).toBeUndefined();
});

test("compute amounts round trip at every level", () => {
  const spec = workflowSpec(example());
  spec.compute = { limits: { cpu: "2", memory: "4Gi" } };
  spec.steps[0].compute = { requests: { memory: "1Gi" } };
  spec.jobs.build.compute = { limits: { disk: "20Gi" } };
  expect(workflowSpec(fromWorkflow(spec))).toEqual(spec);
  const inherited = structuredClone(spec);
  delete inherited.jobs.build.compute;
  expect(
    workflowSpec(fromWorkflow(inherited)).jobs.build.compute,
  ).toBeUndefined();
});

test("end transitions round trip without destination options", () => {
  const transition = { on: "skip", end: true };
  const [draft] = fromTransitions({ name: "check", transitions: [transition] });
  expect(draft.to).toEqual({ type: "end", value: "" });
  expect(transitionSpec(draft)).toEqual(transition);
  expect(
    transitionSpec({
      ...draft,
      destinationStep: "old",
      continue: true,
      emits: "old",
      loopLimit: "3",
    }),
  ).toEqual(transition);
});

test("an asset root stored with an earlier workflow is left out of the draft", () => {
  const spec = { ...workflowSpec(example()), assets: "intent-delivery/v2" };
  expect("assets" in workflowSpec(fromWorkflow(spec, example()))).toBe(false);
});

test("the name round trips apart from the ID, saved without surrounding spaces", () => {
  const draft = { ...example(), name: "  Construction  " };
  const spec = workflowSpec(draft);
  expect(spec.name).toBe("Construction");
  expect(fromWorkflow(spec, { ...blank(), workflow: "build" })).toMatchObject({
    workflow: "build",
    name: "Construction",
  });
  expect("name" in workflowSpec({ ...draft, name: " " })).toBe(false);
  expect(fromWorkflow(workflowSpec(example())).name).toBe("");
});

test("roles of a workflow and of a job survive the editor", () => {
  const spec: WorkflowSpec = {
    roles: [{ role: "viewer" }],
    steps: [{ name: "build", jobs: ["import"] }],
    jobs: {
      import: {
        commands: [],
        roles: [{ role: "user", condition: { prefix: "docs/" } }],
      },
    },
  };
  checkShape(spec, "workflow");
  const draft = fromWorkflow(spec);
  expect(workflowSpec(draft)).toEqual(spec);
  // A limit left empty in the form is not declared.
  draft.roles = [{ role: "viewer", condition: { prefix: "" } }];
  expect(workflowSpec(draft).roles).toEqual([{ role: "viewer" }]);
  expect(() =>
    checkShape({ ...spec, roles: [{ name: "viewer" }] }, "workflow"),
  ).toThrow("Unknown field workflow.roles[0].name.");
});

test("descriptions and resource files survive the editor", () => {
  const spec: WorkflowSpec = {
    description: "Reviews a change.",
    steps: [
      { name: "read", description: "Reads the change.", jobs: ["read"] },
    ],
    jobs: {
      read: {
        description: "Reads the change with the shared kit.",
        commands: [],
        files: { "kit/": { resource: "review/" }, "all/": { resource: "/" } },
      },
    },
  };
  checkShape(spec, "workflow");
  expect(workflowSpec(fromWorkflow(spec))).toEqual(spec);
  const files = (value: unknown) => () =>
    checkShape({ commands: [], files: { kit: value } }, "job");
  expect(files({ resource: 1 })).toThrow(
    "job.files.kit must be text, {secret: name}, {variable: name}, {parameter: name}, {resource: path}, {prompt: name} or {prompt: {variable: name}}.",
  );
  expect(files({ resource: "a", secret: "b" })).toThrow("job.files.kit");
  expect(() =>
    checkShape({ commands: [], env: { KIT: { resource: "a" } } }, "job"),
  ).toThrow("job.env.KIT must be a string");
  expect(files({ parameter: "ca" })).not.toThrow();
});

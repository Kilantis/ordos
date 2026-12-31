import type { PromptPiece } from "../prompts/pieces";
import { expect, test } from "vitest";
import { stringify } from "yaml";
import { blank, emptyJob } from "./workflow-draft";
import { applySource, selectionValue, selectionYAML } from "./selection-source";
import { fromWorkflow, type JobSpec, type StepSpec } from "./workflow-contract";

// The text of an agent's instructions written in one piece.
const promptBody = (pieces?: PromptPiece[]) =>
  pieces?.map((piece) => ("text" in piece ? piece.text : "")).join("");

function sample() {
  const d = blank();
  d.workflow = "test";
  d.steps = [
    {
      name: "first",
      timeout: "",
      jobs: [
        {
          ...emptyJob("agent"),
          image: "alpine",
          sequence: [
            { type: "cmd", id: "one", command: "git diff > changes" },
            {
              type: "agent",
              id: "two",
              command: "cat",
              input: "stdin",
              prompt: [{ text: "# Task\nKeep this text" }],
            },
          ],
        },
        emptyJob("peer"),
      ],
    },
    { name: "second", timeout: "", jobs: [emptyJob("other")] },
  ];
  return d;
}

test("editing one job's access preserves siblings and its instructions", () => {
  const d = sample(),
    selected = { what: "job", at: 0, job: 0 } as const;
  const job = selectionValue(d, selected) as JobSpec;
  job.access = { read: { files: false }, write: { knowledge: ["guides/"] } };
  const next = applySource(d, selected, stringify(job));
  expect(promptBody(next.steps[0].jobs[0].sequence?.[1].prompt)).toBe(
    "# Task\nKeep this text",
  );
  expect(next.steps[0].jobs[0].access).toEqual(job.access);
  expect(next.steps[0].jobs[1]).toBe(d.steps[0].jobs[1]);
  expect(next.steps[1]).toBe(d.steps[1]);
});

test("editing step source updates its transitions", () => {
  const d = sample();
  const selected = { what: "step", at: 0 } as const;
  const step = selectionValue(d, selected) as StepSpec;
  step.name = "renamed";
  step.transitions = [{ on: "again", step: "second", loopLimit: 3 }];
  const next = applySource(d, selected, stringify(step));
  expect(next.transitions[0].from).toBe("renamed");
  expect(next.steps[1]).toBe(d.steps[1]);
});

test("invalid YAML, unknown fields and wrong types are rejected without mutating the draft", () => {
  const d = sample(),
    before = JSON.stringify(d),
    selected = { what: "job", at: 0, job: 0 } as const;
  for (const text of [
    "name: [",
    "name: one\nname: two",
    "name: one\ncommmands: []",
    "commands: hello",
    "secretFiles: []",
    "variables: { env: { URL: url } }",
    "env: { X: { secret: key, variable: config } }",
    "files: { config: null }",
    "secrets: { TOKEN: token }",
    "access: { files: { read: true } }",
    "access: { read: { memory: [] } }",
    "access: { write: { input: true } }",
    "commands: [{ run: echo, files: list }]",
  ]) {
    expect(() => applySource(d, selected, text)).toThrow();
    expect(JSON.stringify(d)).toBe(before);
  }
});

test("the instructions stand in the file, against the command they are given to", () => {
  const d = sample();
  const selected = { what: "job", at: 0, job: 0 } as const;
  const source = selectionValue(d, selected) as JobSpec;

  expect(source.commands).toStrictEqual([
    { run: "git diff > changes" },
    {
      agent: "cat",
      input: "stdin",
      prompt: "# Task\nKeep this text",
    },
  ]);
  source.commands![1].prompt = "# Task\nRewritten in the file";
  const next = applySource(d, selected, stringify(source));
  expect(promptBody(next.steps[0].jobs[0].sequence?.[1].prompt)).toBe(
    "# Task\nRewritten in the file",
  );
});

test("long instructions come back exactly as they were written", () => {
  const d = sample();
  const body = "Instructions\n".repeat(2000);
  d.steps[0].jobs[0].sequence![1].prompt = [{ text: body }];
  const selected = { what: "job", at: 0, job: 0 } as const;
  const source = selectionValue(d, selected) as JobSpec;
  source.timeout = "1h";
  const next = applySource(d, selected, stringify(source));
  expect(promptBody(next.steps[0].jobs[0].sequence?.[1].prompt)).toBe(body);
  expect(next.steps[0].jobs[0].timeout).toBe("1h");
});

test("removing the instructions makes the command an ordinary one", () => {
  const d = sample();
  const selected = { what: "job", at: 0, job: 0 } as const;
  const source = selectionValue(d, selected) as JobSpec;
  source.commands![1] = { run: "cat" };
  const next = applySource(d, selected, stringify(source));
  expect(next.steps[0].jobs[0].sequence?.[1].prompt).toBeUndefined();
});

test("reordering jobs in a step keeps each one's instructions with it", () => {
  const d = sample(),
    selected = { what: "step", at: 0 } as const;
  const step = selectionValue(d, selected) as StepSpec;
  step.jobs!.reverse();
  const next = applySource(d, selected, stringify(step));
  expect(next.steps[0].jobs[1].name).toBe("agent");
  expect(promptBody(next.steps[0].jobs[1].sequence?.[1].prompt)).toBe(
    "# Task\nKeep this text",
  );
});

test("a command whose instructions are not written yet can still be read as a file", () => {
  const d = sample();
  d.steps[0].jobs[0].sequence![1].prompt = [{ text: "" }];
  const selected = { what: "job", at: 0, job: 0 } as const;
  const source = selectionValue(d, selected) as JobSpec;
  source.image = "updated-image";
  const changed = applySource(d, selected, stringify(source));
  expect(changed.steps[0].jobs[0].image).toBe("updated-image");
  expect(promptBody(changed.steps[0].jobs[0].sequence?.[1].prompt)).toBe("");
});

test("before jobs survive whole-workflow YAML and can be edited independently", () => {
  const draft = blank();
  draft.steps[0].before = {
    ...emptyJob("before"),
    sequence: [{ type: "cmd", id: "before", command: "echo prepare" }],
  };
  const selection = { what: "before", at: 0 } as const;
  const job = selectionValue(draft, selection) as JobSpec;
  expect(job.commands).toEqual([{ run: "echo prepare" }]);
  const changed = applySource(
    draft,
    selection,
    JSON.stringify({
      ...job,
      commands: [{ run: "echo changed" }],
    }),
  );
  expect(selectionValue(changed, selection)).toMatchObject({
    commands: [{ run: "echo changed" }],
  });
  const whole = selectionValue(changed, { what: "workflow" });
  expect(
    applySource(changed, { what: "workflow" }, JSON.stringify(whole)).steps[0]
      .before?.name,
  ).toBe("before");
});

test("inserting and reordering commands in YAML keeps prompts attached", () => {
  const draft = sample();
  const selected = { what: "job", at: 0, job: 0 } as const;
  const source = selectionValue(draft, selected) as JobSpec;
  source.commands!.unshift({ run: "before" });
  source.commands!.reverse();
  const next = applySource(draft, selected, stringify(source));
  expect(next.steps[0].jobs[0].sequence[0]).toMatchObject({
    type: "agent",
    command: "cat",
    input: "stdin",
    prompt: [{ text: "# Task\nKeep this text" }],
  });
});

test("prompt content is preserved for server validation, including incomplete drafts", () => {
  const draft = sample();
  const selected = { what: "job", at: 0, job: 0 } as const;
  for (const body of ["", "text\0text"]) {
    draft.steps[0].jobs[0].sequence[1].prompt = [{ text: body }];
    draft.steps[0].jobs[0].sequence[1].command = "cat {{prompt}}";
    const source = selectionValue(draft, selected) as JobSpec;
    const next = applySource(draft, selected, stringify(source));
    expect(selectionValue(next, selected)).toEqual(source);
  }
});

test("workflow files keep job declarations beside the step sequence", () => {
  const draft = sample();
  const selected = { what: "workflow" } as const;
  const file = selectionValue(draft, selected) as {
    workflow: { jobs?: unknown; steps?: unknown };
    steps: StepSpec[];
    jobs: Record<string, JobSpec>;
  };
  expect(file.workflow.jobs).toBeUndefined();
  expect(file.workflow.steps).toBeUndefined();
  expect(file.steps.map((step) => step.name)).toEqual(["first", "second"]);
  expect(file.jobs.agent.commands?.[0]).toEqual({ run: "git diff > changes" });
  expect(
    selectionValue(applySource(draft, selected, stringify(file)), selected),
  ).toEqual(file);
  expect(() =>
    applySource(
      draft,
      selected,
      stringify({
        ...file,
        workflow: { ...file.workflow, jobs: file.jobs },
      }),
    ),
  ).toThrow("Declare steps, jobs and prompts beside workflow");
});

test("YAML displays job references and knowledge prefixes on compact lines", () => {
  const draft = sample();
  draft.steps[0].jobs[0].access = {
    read: { knowledge: ["guides/", "rules/"], memory: false },
    write: { files: true, output: true },
  };
  const yaml = selectionYAML(draft, { what: "workflow" });
  expect(yaml).toContain("jobs: [ agent, peer ]");
  expect(yaml).toContain("knowledge: [ guides/, rules/ ]");
  expect(yaml).toContain("memory: false");
  expect(
    selectionValue(applySource(draft, { what: "workflow" }, yaml), {
      what: "workflow",
    }),
  ).toEqual(selectionValue(draft, { what: "workflow" }));
});

test("shared settings and named prompts remain declarations when editing a job", () => {
  const selected = { what: "workflow" } as const;
  const doc = {
    type: "workflow",
    id: "review",
    workflow: {
      image: "base",
      env: { URL: "https://ordos-board" },
      access: { read: { memory: true } },
    },
    steps: [
      {
        name: "first",
        image: "first",
        access: { read: { memory: false } },
        jobs: ["inspect"],
      },
      { name: "second", image: "second", jobs: ["inspect"] },
    ],
    jobs: {
      inspect: {
        commands: [
          { agent: "cat", input: "stdin", prompt: { prompt: "review" } },
        ],
      },
    },
    prompts: { review: "Read the change" },
  };
  const draft = applySource(blank(), selected, stringify(doc));
  const changed = applySource(
    draft,
    { what: "job", at: 0, job: 0 },
    stringify({ ...doc.jobs.inspect, env: { JOB: "yes" } }),
  );
  const saved = selectionValue(changed, selected) as typeof doc;
  expect(saved.workflow.image).toBe("base");
  expect(saved.steps[0].access?.read.memory).toBe(false);
  expect(saved.steps[1].image).toBe("second");
  expect(saved.jobs.inspect.commands[0]).toEqual(doc.jobs.inspect.commands[0]);
  expect(saved.prompts).toEqual(doc.prompts);
  expect(changed.steps[1].jobs[0].env).toEqual([{ key: "JOB", value: "yes" }]);
  expect(selectionYAML(changed, selected)).toContain("prompt: review");
  expect(() =>
    applySource(
      draft,
      selected,
      stringify({
        ...doc,
        workflow: { ...doc.workflow, prompts: doc.prompts },
      }),
    ),
  ).toThrow("document root");
});

test("workflow imports reject nested or malformed steps without changing the draft", () => {
  const draft = sample();
  const selected = { what: "workflow" } as const;
  const before = JSON.stringify(draft);
  for (const steps of [null, {}, "first", false]) {
    expect(() =>
      applySource(
        draft,
        selected,
        stringify({
          type: "workflow",
          id: "test",
          workflow: {},
          steps,
          jobs: {},
        }),
      ),
    ).toThrow();
  }
  expect(() =>
    applySource(
      draft,
      selected,
      stringify({
        type: "workflow",
        id: "test",
        workflow: { steps: [] },
        steps: [],
        jobs: {},
      }),
    ),
  ).toThrow("document root");
  expect(JSON.stringify(draft)).toBe(before);
});

test("incomplete workflow documents can omit steps and jobs", () => {
  const selected = { what: "workflow" } as const;
  const draft = applySource(
    blank(),
    selected,
    "type: workflow\nid: unfinished\nworkflow: {}\n",
  );
  expect(selectionValue(draft, selected)).toMatchObject({
    type: "workflow",
    id: "unfinished",
    workflow: {},
    steps: [],
    jobs: {},
  });
  expect(() =>
    applySource(
      draft,
      selected,
      "type: workflow\nid: unfinished\nworkflow: {}\nsteps: null\n",
    ),
  ).toThrow("steps must be a list.");
});

test("flat transitions keep their options and occupy one YAML line each", () => {
  const draft = sample();
  const selected = { what: "step", at: 0 } as const;
  const step = selectionValue(draft, selected) as StepSpec;
  step.transitions = [
    { on: "again", step: "first", loopLimit: 2 },
    { on: "ship", workflow: "release", emits: "built", continue: true },
    { on: "resume", workflow: "release", step: "publish" },
  ];
  const changed = applySource(draft, selected, stringify(step));
  const output = selectionYAML(changed, selected);
  expect(
    output.split("\n").filter((line) => line.includes("- { on:")),
  ).toHaveLength(3);
  expect((selectionValue(changed, selected) as StepSpec).transitions).toEqual(
    step.transitions,
  );
  expect(() =>
    applySource(
      draft,
      selected,
      stringify({
        ...step,
        transitions: [{ on: "again", to: { step: "first" } }],
      }),
    ),
  ).toThrow("Unknown field step.transitions[0].to");
});

test("environment and files survive YAML editing with multiline and empty literals", () => {
  const draft = sample();
  const selection = { what: "job", at: 0, job: 0 } as const;
  const spec = selectionValue(draft, selection) as JobSpec;
  spec.env = {
    LOG_LEVEL: "debug",
    URL: { variable: "" },
    TOKEN: { secret: "" },
  };
  spec.files = {
    "~/.gitconfig": "[user]\n  name = Demo\n",
    empty: "",
    "~/.ssh/key": { secret: "git-key" },
  };
  const edited = applySource(draft, selection, stringify(spec));
  expect(selectionValue(edited, selection)).toEqual(spec);
  expect(
    selectionValue(
      applySource(edited, selection, selectionYAML(edited, selection)),
      selection,
    ),
  ).toEqual(spec);
});

test("end rejects conflicting YAML options without losing the source destination", () => {
  const draft = sample();
  const selected = { what: "step", at: 0 } as const;
  const before = JSON.stringify(draft);
  const step = selectionValue(draft, selected) as StepSpec;
  for (const conflict of [
    { step: "second" },
    { workflow: "other" },
    { continue: true },
    { emits: "event" },
    { loopLimit: 2 },
  ]) {
    step.transitions = [{ on: "skip", end: true, ...conflict }];
    expect(() => applySource(draft, selected, stringify(step))).toThrow(
      /end cannot/,
    );
    expect(JSON.stringify(draft)).toBe(before);
  }
  step.transitions = [{ on: "skip", end: true }];
  const next = applySource(draft, selected, stringify(step));
  expect(next.transitions[0].to.type).toBe("end");
});

test("section YAML merges only its fields into the current document", () => {
  const d = sample();
  const section = {
    what: "workflow" as const,
    path: "workflow",
    fields: ["timeout", "priority"],
  };
  expect(selectionValue(d, section)).toEqual({});
  const next = applySource(d, section, "timeout: 45m\npriority: 3\n");
  expect(next.timeout).toBe("45m");
  expect(next.priority).toBe("3");
  expect(promptBody(next.steps[0].jobs[0].sequence[1].prompt)).toBe(
    "# Task\nKeep this text",
  );
  expect(() => applySource(next, section, "steps: []")).toThrow(
    "Unknown field steps in this section",
  );
  expect(applySource(next, section, "{}").timeout).toBe("");
});

test("job section YAML preserves sibling sections and rejects invalid types", () => {
  const d = sample();
  const section = {
    what: "job" as const,
    at: 0,
    job: 0,
    fields: ["timeout", "runnerTags"],
  };
  const next = applySource(d, section, "timeout: 15m\nrunnerTags: [linux]\n");
  expect(next.steps[0].jobs[0].image).toBe("alpine");
  expect(next.steps[0].jobs[0].sequence).toEqual(d.steps[0].jobs[0].sequence);
  expect(next.steps[0].jobs[0].runnerTags).toEqual(["linux"]);
  expect(() => applySource(next, section, "timeout: [broken]")).toThrow();
});

test("transition section YAML changes routes without replacing jobs or settings", () => {
  const d = sample();
  d.steps[0].timeout = "12m";
  const next = applySource(
    d,
    { what: "step", at: 0, fields: ["transitions"] },
    "transitions:\n  - on: again\n    step: second\n    loopLimit: 2\n",
  );
  expect(next.transitions[0].from).toBe("first");
  expect(next.transitions[0].to).toEqual({ type: "step", value: "second" });
  expect(next.steps[0].timeout).toBe("12m");
  expect(next.steps[0].jobs).toEqual(d.steps[0].jobs);
});

test("full section YAML changes steps or jobs without replacing the other sections", () => {
  const d = sample();
  const selected = {
    what: "workflow",
    fields: ["jobs"],
    label: "Jobs",
  } as const;
  const jobs = selectionValue(d, {
    ...selected,
    fields: [...selected.fields],
  }) as { jobs: Record<string, JobSpec> };
  jobs.jobs.agent.image = "busybox";
  const next = applySource(
    d,
    { ...selected, fields: [...selected.fields] },
    stringify(jobs),
  );
  expect(next.workflow).toBe(d.workflow);
  expect(next.steps.map((step) => step.name)).toEqual(["first", "second"]);
  expect(next.steps[0].jobs[0].image).toBe("busybox");
  expect(promptBody(next.steps[0].jobs[0].sequence[1].prompt)).toBe(
    "# Task\nKeep this text",
  );
});

test("renaming a step updates its incoming trigger subscriptions", () => {
  const draft = sample();
  draft.triggers = [{ endpoint: "forge", trigger: "push", step: "first" }];
  const selected = { what: "step", at: 0 } as const;
  const step = selectionValue(draft, selected) as StepSpec;
  step.name = "renamed";
  const next = applySource(draft, selected, stringify(step));
  expect(next.triggers).toEqual([
    { endpoint: "forge", trigger: "push", step: "renamed" },
  ]);
});

test("naming a new step leaves default trigger entries unchanged", () => {
  const draft = sample();
  draft.steps[0].name = "";
  draft.triggers = [
    { endpoint: "forge", trigger: "push", step: "" },
    { endpoint: "forge", trigger: "merge" },
  ];
  const selected = { what: "step", at: 0 } as const;
  const step = selectionValue(draft, selected) as StepSpec;
  step.name = "build";
  const next = applySource(draft, selected, stringify(step));
  expect(next.triggers).toEqual(draft.triggers);
});

test("a workflow has no asset root in its YAML", () => {
  const draft = sample();
  const text = selectionYAML(draft, { what: "workflow" });
  expect(text).not.toContain("assets:");
  expect(() =>
    applySource(
      draft,
      { what: "workflow" },
      text.replace("workflow: {}", "workflow:\n  assets: intent-delivery/v2"),
    ),
  ).toThrow("Unknown field workflow.assets");
});

test("whole-workflow YAML editing keeps and changes trigger subscriptions", () => {
  const draft = sample();
  draft.triggers = [{ endpoint: "intent", trigger: "opened", step: "build" }];
  const text = selectionYAML(draft, { what: "workflow" });
  const changed = applySource(
    draft,
    { what: "workflow" },
    text.replace("trigger: opened", "trigger: updated"),
  );
  expect(changed.triggers).toEqual([
    { endpoint: "intent", trigger: "updated", step: "build" },
  ]);
});

test("job YAML preserves literal file names and rejects duplicate destinations", () => {
  const selected = { what: "job", at: 0, job: 0 } as const;
  const draft = applySource(sample(), selected, 'files: { 01: first, "1": second }');
  expect(selectionValue(draft, selected)).toMatchObject({
    files: { "01": "first", "1": "second" },
  });
  expect(() => applySource(sample(), selected, 'files: { 1: first, "1": second }')).toThrow();
});

test("ACP token reporting survives editing a job in YAML", () => {
  const selected = { what: "job", at: 0, job: 0 } as const;
  const command = { agent: "review", input: "acp", prompt: "Read.", tokens: true };
  const draft = applySource(sample(), selected, stringify({ commands: [command] }));
  expect(selectionValue(draft, selected)).toMatchObject({ commands: [command] });
  expect(() => applySource(sample(), selected, "commands: [{ run: test, tokens: true }]")).toThrow();
});

test("a draft whose command reports tokens without ACP can still be opened", () => {
  const spec = {
    steps: [{ name: "plan", jobs: ["write"] }],
    jobs: { write: { commands: [{ agent: "x", input: "prompt", tokens: true }] } },
  } as never;
  expect(() => fromWorkflow(spec)).not.toThrow();
});

test.each(["continue: true", "emits: push"])("local transitions cannot silently drop %s", (option) => {
  expect(() => applySource(sample(), { what: "step", at: 0 },
    `name: first\ntransitions: [{on: go, step: second, ${option}}]`)).toThrow();
});

test("removing job roles and context in YAML revokes the old settings", () => {
  const selected = { what: "job", at: 0, job: 0 } as const;
  const draft = applySource(sample(), selected, "roles: [{role: admin}]\ncontext: instructions\ninheritContext: false");
  const changed = applySource(draft, selected, "commands: []");
  expect(selectionValue(changed, selected)).toEqual({ commands: [] });
});

test("retyping the last reference in step YAML keeps the job declaration", () => {
  const selected = { what: "step", at: 0 } as const;
  const draft = sample();
  const original = selectionValue(draft, selected);
  const partial = applySource(draft, selected, "name: first\njobs: [agen, peer]");
  const restored = applySource(partial, selected, stringify(original));
  expect(selectionValue(restored, { what: "workflow" })).toEqual(
    selectionValue(draft, { what: "workflow" }),
  );
});

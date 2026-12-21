import { readdirSync, readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { describe, expect, test } from "vitest";
import { parseAllDocuments } from "yaml";
import type { JobInstruction } from "../../pages/workflow-draft";
import {
  actionsInText,
  actionsOf,
  blockOf,
  blocksOf,
  emptyBlock,
  sequenceOf,
  writeBlock,
} from "./blocks";
import type { Block } from "./blocks";
import { line, words } from "./shell-words";

const command = (
  type: JobInstruction["type"],
  text: string,
): JobInstruction => ({ id: "c", type, command: text });

describe("shell words", () => {
  test.each([
    ["get project/a.md ./a.md", ["get", "project/a.md", "./a.md"]],
    ["action approved --body-json '{\"ok\":true}'", ["action", "approved", "--body-json", '{"ok":true}']],
    ["put 'my file' run/x", ["put", "my file", "run/x"]],
    ["put 'it'\\''s' run/x", ["put", "it's", "run/x"]],
    ["''", [""]],
  ])("reads %s", (text, expected) => {
    expect(words(text)).toEqual(expected);
    expect(line(expected)).toBe(text);
  });
  test.each([
    'get "$DIR" ./x',
    "get a  b",
    "get a ",
    "get $HOME/x ./x",
    "manifest > a.json",
    "get a\nb",
    "get 'open",
  ])("leaves %j unread", (text) => {
    expect(words(text)).toBeUndefined();
  });
});

describe("blocks", () => {
  test.each<[JobInstruction["type"], string, Block]>([
    [
      "objects",
      "get element/sources/ ./src --recursive",
      {
        kind: "fetch",
        sources: ["element/sources/"],
        destination: "./src",
        recursive: true,
        ignoreMissing: false,
        extract: false,
      },
    ],
    [
      "objects",
      "get project/a.yaml run/b.json ./inputs/ --ignore-missing",
      {
        kind: "fetch",
        sources: ["project/a.yaml", "run/b.json"],
        destination: "./inputs/",
        recursive: false,
        ignoreMissing: true,
        extract: false,
      },
    ],
    [
      "objects",
      "get workflow/assets/ /work/kit -r",
      {
        kind: "fetch",
        sources: ["workflow/assets/"],
        destination: "/work/kit",
        recursive: true,
        short: true,
        ignoreMissing: false,
        extract: false,
      },
    ],
    [
      "objects",
      "put ./report.json run/report.json",
      { kind: "store", source: "./report.json", key: "run/report.json", recursive: false },
    ],
    [
      "output",
      "put ./proofs proofs/ --recursive",
      { kind: "publish", source: "./proofs", name: "proofs/", recursive: true },
    ],
    [
      "output",
      "action ready --element intent --id 42 --body result.json",
      {
        kind: "result",
        action: "ready",
        elementType: "intent",
        elementId: "42",
        body: { from: "file", file: "result.json" },
      },
    ],
    [
      "output",
      "action approved --body-json '{\"summary\":\"Review complete\"}'",
      {
        kind: "result",
        action: "approved",
        elementType: "",
        elementId: "",
        body: { from: "text", text: '{"summary":"Review complete"}' },
      },
    ],
    ["input", "manifest > events.json", { kind: "input", file: "events.json" }],
    ["input", "manifest", { kind: "input", file: "" }],
    [
      "secret",
      "file gitlab-token token --mode 0400",
      { kind: "secret", name: "gitlab-token", path: "token", mode: "0400" },
    ],
    [
      "variable",
      "get ordos-board-ca --out ./ca.pem",
      { kind: "variable", name: "ordos-board-ca", path: "./ca.pem" },
    ],
  ])("reads %s %s", (type, text, block) => {
    expect(blockOf(command(type, text))).toEqual(block);
    expect(writeBlock(block, "c")).toEqual(command(type, text));
  });

  test.each<[JobInstruction["type"], string]>([
    // Flags in another order, aliases and shell syntax stay as written.
    ["objects", "get --recursive a ./a"],
    ["objects", "get a ./a -r --recursive"],
    ["objects", "get a"],
    ["objects", 'get "$SOURCE" ./a'],
    ["objects", "list project/"],
    ["output", "action ready --body a --body-json b"],
    ["output", "action $ACTION"],
    ["input", "list INPUT/"],
    ["input", "manifest | jq ."],
    ["memory", "search 'previous review' --mode hybrid"],
    ["knowledge", "get --scope project --key handbook"],
    ["variable", "get name"],
  ])("keeps %s %s as an advanced command", (type, text) => {
    const block = blockOf(command(type, text));
    expect(block).toEqual({ kind: "advanced", type, command: text });
    expect(writeBlock(block, "c")).toEqual(command(type, text));
  });

  test("keeps agents and shell commands", () => {
    const agent: JobInstruction = {
      id: "a",
      type: "agent",
      command: "claude -p",
      input: "env",
      prompt: [{ prompt: "review" }, { text: "Be brief." }],
    };
    const shell = command("cmd", "make test | tee log");
    expect(sequenceOf(blocksOf([agent, shell]))).toEqual([agent, shell]);
  });

  test("writes new blocks as commands", () => {
    expect(
      writeBlock(
        {
          ...(emptyBlock("result") as Extract<Block, { kind: "result" }>),
          action: "rework",
          body: { from: "text", text: "needs tests" },
        },
        "c",
      ),
    ).toEqual(command("output", "action rework --body-json 'needs tests'"));
    expect(writeBlock(emptyBlock("input"), "n").command).toBe(
      "manifest > events.json",
    );
  });
});

describe("emitted actions", () => {
  test("reads the actions a text emits", () => {
    expect(
      actionsInText(
        [
          "if [ -z \"$SHA\" ]; then",
          "  ordosw output action stopped",
          "fi",
          "Call `ordosw output action approved` or ordosw output action 'rework'.",
          "ordosw output action \"$NEXT\"",
        ].join("\n"),
      ),
    ).toEqual(["stopped", "approved", "rework"]);
  });

  test("separates declared and detected actions", () => {
    expect(actionsOf(command("output", "action ready"))).toEqual({
      declared: ["ready"],
      detected: [],
    });
    expect(actionsOf(command("output", "action ready -x"))).toEqual({
      declared: [],
      detected: ["ready"],
    });
    expect(
      actionsOf(
        {
          id: "a",
          type: "agent",
          command: "agent",
          prompt: [{ prompt: "decide" }],
          input: "stdin",
        },
        { decide: "Finish with ordosw output action skip when nothing changed." },
      ),
    ).toEqual({ declared: [], detected: ["skip"] });
  });
});

// Every command of the example definitions reads as blocks and writes back
// unchanged.
function examples(directory: string): string[] {
  return readdirSync(directory, { withFileTypes: true }).flatMap((entry) => {
    const path = join(directory, entry.name);
    if (entry.isDirectory())
      return entry.name === "node_modules" ? [] : examples(path);
    return entry.name.endsWith(".yaml") ? [readFileSync(path, "utf8")] : [];
  });
}

function commandsIn(value: unknown, found: Record<string, unknown>[]): void {
  if (Array.isArray(value)) value.forEach((item) => commandsIn(item, found));
  else if (value && typeof value === "object") {
    const record = value as Record<string, unknown>;
    if (Array.isArray(record.commands))
      for (const item of record.commands)
        if (item && typeof item === "object")
          found.push(item as Record<string, unknown>);
    Object.values(record).forEach((item) => commandsIn(item, found));
  }
}

test("reads and writes back every command of the examples", () => {
  const found: Record<string, unknown>[] = [];
  for (const source of examples(
    join(dirname(fileURLToPath(import.meta.url)), "../../../../examples"),
  ))
    for (const document of parseAllDocuments(source))
      if (!("errors" in document && document.errors.length))
        commandsIn(document.toJS(), found);
  expect(found.length).toBeGreaterThan(20);
  const kinds = ["run", "agent", "objects", "input", "output", "knowledge", "memory", "secret", "variable"] as const;
  for (const item of found) {
    const kind = kinds.find(
      (one) => item[one] !== undefined && !(one === "input" && item.agent !== undefined),
    );
    if (!kind || typeof item[kind] !== "string") continue;
    const instruction: JobInstruction = {
      id: "x",
      type: kind === "run" ? "cmd" : kind,
      command: item[kind] as string,
      ...(kind === "agent"
        ? {
            prompt: [{ text: String(item.prompt ?? "") }],
            input: item.input as "stdin" | "env",
          }
        : {}),
    };
    expect(writeBlock(blockOf(instruction), "x")).toEqual(instruction);
  }
});

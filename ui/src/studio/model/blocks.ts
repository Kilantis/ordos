// The commands of a job as blocks a person fills in: each block reads one
// command of the definition and writes it back. A command the studio cannot
// read exactly stays an advanced block holding its text, so that reading and
// writing a job never changes its definition.
import type { PromptPiece } from "../../prompts/pieces";
import type { JobInstruction } from "../../pages/workflow-draft";
import { line, words } from "./shell-words";

export type Block =
  // An AI agent: its launch command, its instructions and how it receives them.
  | {
      kind: "agent";
      command: string;
      prompt: PromptPiece[];
      input: "stdin" | "env";
    }
  // Shell text, run as written.
  | { kind: "shell"; script: string }
  // ordosw objects get SOURCE… DESTINATION
  | {
      kind: "fetch";
      sources: string[];
      destination: string;
      recursive: boolean;
      // -r was written for --recursive.
      short?: boolean;
      ignoreMissing: boolean;
      extract: boolean;
    }
  // ordosw objects put SOURCE KEY
  | {
      kind: "store";
      source: string;
      key: string;
      recursive: boolean;
      short?: boolean;
    }
  // ordosw output put SOURCE NAME
  | {
      kind: "publish";
      source: string;
      name: string;
      recursive: boolean;
      short?: boolean;
    }
  // ordosw output action NAME: the step's result.
  | {
      kind: "result";
      action: string;
      elementType: string;
      elementId: string;
      body: { from: "none" } | { from: "file"; file: string } | {
        from: "text";
        text: string;
      };
    }
  // ordosw input manifest > FILE
  | { kind: "input"; file: string }
  // ordosw secret file NAME PATH [--mode MODE]
  | { kind: "secret"; name: string; path: string; mode: string }
  // ordosw variable get NAME --out PATH
  | { kind: "variable"; name: string; path: string }
  // Any other command, kept as written.
  | {
      kind: "advanced";
      type: JobInstruction["type"];
      command: string;
    };

export type BlockKind = Block["kind"];

// A block and the command it was read from, whose ID it keeps.
export interface JobBlock {
  id: string;
  block: Block;
}

// The block a command reads as.
export function blockOf(command: JobInstruction): Block {
  if (command.type === "agent")
    return {
      kind: "agent",
      command: command.command,
      prompt: command.prompt ?? [{ text: "" }],
      input: command.input ?? "stdin",
    };
  if (command.type === "cmd") return { kind: "shell", script: command.command };
  const read = readShortcut(command.type, command.command);
  if (
    read &&
    command.prompt === undefined &&
    command.input === undefined &&
    sameCommand(writeBlock(read, command.id), command)
  )
    return read;
  return { kind: "advanced", type: command.type, command: command.command };
}

export function blocksOf(sequence: JobInstruction[]): JobBlock[] {
  return sequence.map((command) => ({
    id: command.id,
    block: blockOf(command),
  }));
}

export function sequenceOf(blocks: JobBlock[]): JobInstruction[] {
  return blocks.map(({ id, block }) => writeBlock(block, id));
}

// The command a block writes.
export function writeBlock(block: Block, id: string): JobInstruction {
  switch (block.kind) {
    case "agent":
      return {
        id,
        type: "agent",
        command: block.command,
        prompt: block.prompt,
        input: block.input,
      };
    case "shell":
      return { id, type: "cmd", command: block.script };
    case "fetch":
      return {
        id,
        type: "objects",
        command: line([
          "get",
          ...block.sources,
          block.destination,
          ...recursive(block),
          ...(block.ignoreMissing ? ["--ignore-missing"] : []),
          ...(block.extract ? ["--extract"] : []),
        ]),
      };
    case "store":
      return {
        id,
        type: "objects",
        command: line([
          "put",
          block.source,
          block.key,
          ...recursive(block),
        ]),
      };
    case "publish":
      return {
        id,
        type: "output",
        command: line([
          "put",
          block.source,
          block.name,
          ...recursive(block),
        ]),
      };
    case "result":
      return {
        id,
        type: "output",
        command: line([
          "action",
          block.action,
          ...(block.elementType ? ["--element", block.elementType] : []),
          ...(block.elementId ? ["--id", block.elementId] : []),
          ...(block.body.from === "file" ? ["--body", block.body.file] : []),
          ...(block.body.from === "text"
            ? ["--body-json", block.body.text]
            : []),
        ]),
      };
    case "input":
      return {
        id,
        type: "input",
        command: block.file ? `manifest > ${line([block.file])}` : "manifest",
      };
    case "secret":
      return {
        id,
        type: "secret",
        command: line([
          "file",
          block.name,
          block.path,
          ...(block.mode ? ["--mode", block.mode] : []),
        ]),
      };
    case "variable":
      return {
        id,
        type: "variable",
        command: line(["get", block.name, "--out", block.path]),
      };
    case "advanced":
      return { id, type: block.type, command: block.command };
  }
}

function recursive(block: { recursive: boolean; short?: boolean }): string[] {
  return block.recursive ? [block.short ? "-r" : "--recursive"] : [];
}

// A new block of a kind, with its fields empty.
export function emptyBlock(kind: BlockKind): Block {
  switch (kind) {
    case "agent":
      return { kind, command: "", prompt: [{ text: "" }], input: "stdin" };
    case "shell":
      return { kind, script: "" };
    case "fetch":
      return {
        kind,
        sources: [""],
        destination: "",
        recursive: false,
        ignoreMissing: false,
        extract: false,
      };
    case "store":
      return { kind, source: "", key: "", recursive: false };
    case "publish":
      return { kind, source: "", name: "", recursive: false };
    case "result":
      return {
        kind,
        action: "",
        elementType: "",
        elementId: "",
        body: { from: "none" },
      };
    case "input":
      return { kind, file: "events.json" };
    case "secret":
      return { kind, name: "", path: "", mode: "" };
    case "variable":
      return { kind, name: "", path: "" };
    case "advanced":
      return { kind, type: "cmd", command: "" };
  }
}

function sameCommand(a: JobInstruction, b: JobInstruction): boolean {
  return a.type === b.type && a.command === b.command;
}

// Read the arguments of a shortcut; undefined when they do not match one of
// the blocks. The caller checks that writing the block back gives the same
// text.
function readShortcut(
  type: JobInstruction["type"],
  command: string,
): Block | undefined {
  if (type === "input") {
    const manifest = /^manifest(?: > (.+))?$/.exec(command);
    if (!manifest) return undefined;
    if (manifest[1] === undefined) return { kind: "input", file: "" };
    const file = words(manifest[1]);
    return file?.length === 1 ? { kind: "input", file: file[0] } : undefined;
  }
  const list = words(command);
  if (!list || list.length === 0) return undefined;
  const [verb, ...rest] = list;
  const flags = new Set<string>();
  const values = new Map<string, string>();
  const positional: string[] = [];
  const valued = new Set(["--element", "--id", "--body", "--body-json", "--mode", "--out"]);
  for (let at = 0; at < rest.length; at++) {
    const word = rest[at];
    if (valued.has(word)) {
      if (at + 1 >= rest.length || values.has(word)) return undefined;
      values.set(word, rest[++at]);
    } else if (word.startsWith("-")) flags.add(word);
    else positional.push(word);
  }
  const only = (...allowed: string[]) =>
    [...flags].every((flag) => allowed.includes(flag)) &&
    [...values.keys()].every((flag) => allowed.includes(flag));
  if (type === "objects" && verb === "get") {
    if (positional.length < 2) return undefined;
    if (!only("--recursive", "-r", "--ignore-missing", "--extract"))
      return undefined;
    return {
      kind: "fetch",
      sources: positional.slice(0, -1),
      destination: positional[positional.length - 1],
      ...recursiveFlag(flags),
      ignoreMissing: flags.has("--ignore-missing"),
      extract: flags.has("--extract"),
    };
  }
  if ((type === "objects" || type === "output") && verb === "put") {
    if (positional.length !== 2 || !only("--recursive", "-r")) return undefined;
    return type === "objects"
      ? {
          kind: "store",
          source: positional[0],
          key: positional[1],
          ...recursiveFlag(flags),
        }
      : {
          kind: "publish",
          source: positional[0],
          name: positional[1],
          ...recursiveFlag(flags),
        };
  }
  if (type === "output" && verb === "action") {
    if (positional.length !== 1) return undefined;
    if (!only("--element", "--id", "--body", "--body-json")) return undefined;
    if (values.has("--body") && values.has("--body-json")) return undefined;
    const file = values.get("--body"),
      text = values.get("--body-json");
    return {
      kind: "result",
      action: positional[0],
      elementType: values.get("--element") ?? "",
      elementId: values.get("--id") ?? "",
      body:
        file !== undefined
          ? { from: "file", file }
          : text !== undefined
            ? { from: "text", text }
            : { from: "none" },
    };
  }
  if (type === "secret" && verb === "file") {
    if (positional.length !== 2 || !only("--mode")) return undefined;
    return {
      kind: "secret",
      name: positional[0],
      path: positional[1],
      mode: values.get("--mode") ?? "",
    };
  }
  if (type === "variable" && verb === "get") {
    if (positional.length !== 1 || !values.has("--out") || !only("--out"))
      return undefined;
    return { kind: "variable", name: positional[0], path: values.get("--out")! };
  }
  return undefined;
}

function recursiveFlag(flags: Set<string>): {
  recursive: boolean;
  short?: boolean;
} {
  if (flags.has("-r")) return { recursive: true, short: true };
  return { recursive: flags.has("--recursive") };
}

// Actions a command's text emits through `ordosw output action NAME`, as far
// as they can be read: a name written in a variable is not found.
const emitted =
  /(?:^|[^A-Za-z0-9_-])ordosw\s+output\s+action\s+(['"]?)([A-Za-z][A-Za-z0-9-]*)\1(?![A-Za-z0-9_$-])/g;

export function actionsInText(text: string): string[] {
  return [...new Set([...text.matchAll(emitted)].map((match) => match[2]))];
}

// The actions a command emits: those a result block declares, and those its
// text or prompt mentions.
export function actionsOf(
  command: JobInstruction,
  prompts: Record<string, string> = {},
): {
  declared: string[];
  detected: string[];
} {
  const block = blockOf(command);
  if (block.kind === "result")
    return { declared: block.action ? [block.action] : [], detected: [] };
  if (block.kind === "advanced" && block.type === "output") {
    const action = /^action\s+(['"]?)([A-Za-z][A-Za-z0-9-]*)\1/.exec(
      block.command,
    );
    return { declared: [], detected: action ? [action[2]] : [] };
  }
  const texts =
    block.kind === "shell"
      ? [block.script]
      : block.kind === "agent"
        ? [
            block.command,
            ...block.prompt.flatMap((piece) =>
              "text" in piece
                ? [piece.text]
                : Object.hasOwn(prompts, piece.prompt)
                  ? [prompts[piece.prompt]]
                  : [],
            ),
          ]
        : [];
  return { declared: [], detected: texts.flatMap(actionsInText) };
}

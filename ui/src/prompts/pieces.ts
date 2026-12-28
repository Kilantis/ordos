import type { Command } from "../api/api";

// Agent instructions as the API writes them: text, {prompt: name},
// {prompt: {variable: name}} or a list of these, joined in order by a blank
// line.
export type PromptValue = NonNullable<Command["prompt"]>;

// One piece of agent instructions: text, the name of a prompt of the workflow
// or of the project, or the name of a variable whose value is that of a prompt.
export type PromptPiece =
  { text: string } | { prompt: string } | { variable: string };

export type NamedPrompt = Exclude<PromptValue, string | unknown[]>;

export function pieceOf(value: string | NamedPrompt): PromptPiece {
  if (typeof value === "string") return { text: value };
  return typeof value.prompt === "string"
    ? { prompt: value.prompt }
    : { variable: value.prompt.variable };
}

export function pieceValue(piece: PromptPiece): string | NamedPrompt {
  if ("text" in piece) return piece.text;
  return "prompt" in piece
    ? { prompt: piece.prompt }
    : { prompt: { variable: piece.variable } };
}

// What a piece that is not text reads: its prompt, or the variable choosing it.
export function pieceName(
  piece: Exclude<PromptPiece, { text: string }>,
): string {
  return "prompt" in piece ? piece.prompt : `variable ${piece.variable}`;
}

export function piecesOf(value: PromptValue | undefined): PromptPiece[] {
  if (value === undefined) return [];
  const list = Array.isArray(value) ? value : [value];
  return list.map(pieceOf);
}

// The API form of pieces: one piece alone, anything else as a list.
export function promptValue(pieces: PromptPiece[]): PromptValue {
  const list = pieces.map(pieceValue);
  return list.length === 1 ? list[0] : list;
}

// The names the pieces read.
export function pieceNames(pieces: PromptPiece[] | undefined): string[] {
  return (pieces ?? []).flatMap((piece) =>
    "prompt" in piece ? [piece.prompt] : [],
  );
}

// The variables that choose a prompt of the pieces.
export function pieceVariables(pieces: PromptPiece[] | undefined): string[] {
  return (pieces ?? []).flatMap((piece) =>
    "variable" in piece ? [piece.variable] : [],
  );
}

export function renamePieces(
  pieces: PromptPiece[] | undefined,
  name: string,
  next: string,
): PromptPiece[] | undefined {
  return pieces?.map((piece) =>
    "prompt" in piece && piece.prompt === name ? { prompt: next } : piece,
  );
}

// The text a command runs, as the server joins the pieces: each but the
// last ends with one blank line. A name stands for a prompt not resolved.
export function promptText(value: PromptValue | undefined): string {
  const texts = piecesOf(value).map((piece) =>
    "text" in piece
      ? piece.text
      : "prompt" in piece
        ? `{prompt: ${piece.prompt}}`
        : `{prompt: {variable: ${piece.variable}}}`,
  );
  return texts
    .map((text, at) =>
      at < texts.length - 1 ? `${text.replace(/\n+$/, "")}\n\n` : text,
    )
    .join("");
}

// The context a layer receives: its own after the inherited one, unless it
// declares inheritContext false.
export function inheritContext(
  inherited: PromptPiece[] | undefined,
  layer: { context?: PromptPiece[]; inheritContext?: boolean } | undefined,
): PromptPiece[] {
  if (layer?.inheritContext === false) return [...(layer.context ?? [])];
  return [...(inherited ?? []), ...(layer?.context ?? [])];
}

// A prompt name starts with a letter, followed by letters, digits or
// hyphens, and may end with an extension such as .md.
export const promptName = /^[A-Za-z][A-Za-z0-9-]*(\.[A-Za-z0-9]+)?$/;

// The file a prompt is written to in a definitions folder.
export function promptFile(name: string): string {
  return /\.[^./]+$/.test(name) ? name : `${name}.md`;
}

import type { Command } from "../api/api";

// Agent instructions as the API writes them: text, {prompt: name} or a list
// of these, joined in order by a blank line.
export type PromptValue = NonNullable<Command["prompt"]>;

// One piece of agent instructions: text, or the name of a prompt of the
// workflow or of the project.
export type PromptPiece = { text: string } | { prompt: string };

export function piecesOf(value: PromptValue | undefined): PromptPiece[] {
  if (value === undefined) return [];
  const list = Array.isArray(value) ? value : [value];
  return list.map((piece) =>
    typeof piece === "string" ? { text: piece } : { prompt: piece.prompt },
  );
}

// The API form of pieces: one text as text, one name as {prompt: name},
// anything else as a list.
export function promptValue(pieces: PromptPiece[]): PromptValue {
  const list = pieces.map((piece) =>
    "text" in piece ? piece.text : { prompt: piece.prompt },
  );
  return list.length === 1 ? list[0] : list;
}

// The names the pieces read.
export function pieceNames(pieces: PromptPiece[] | undefined): string[] {
  return (pieces ?? []).flatMap((piece) =>
    "prompt" in piece ? [piece.prompt] : [],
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
    "text" in piece ? piece.text : `{prompt: ${piece.prompt}}`,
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

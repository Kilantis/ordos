import type { ConversationMessage } from "./contract";

// The longest text a message may hold, in UTF-8 bytes.
export const maxTextBytes = 128 * 1024;

/**
 * Reads the messages of a file, as `ordos conversations upload` does. A .json,
 * .jsonl or .ndjson file holds messages: a list, an object with `messages`, or
 * one message per line. Any other text is said by the agent. The server checks
 * the fields of the messages. Throws when the JSON is malformed.
 */
export function readMessages(
  name: string,
  content: string,
): ConversationMessage[] {
  if (!/\.(json|jsonl|ndjson)$/i.test(name))
    return cutText(content).map((text) => ({ role: "agent", text }));
  let values: unknown[];
  try {
    values = [JSON.parse(content)];
  } catch {
    values = content
      .split("\n")
      .filter((line) => line.trim() !== "")
      .map((line) => JSON.parse(line) as unknown);
  }
  return values.flatMap((value) => {
    if (Array.isArray(value)) return value as ConversationMessage[];
    const whole = value as { messages?: ConversationMessage[] } | null;
    return whole?.messages ?? [value as ConversationMessage];
  });
}

// Cuts a text into as few parts as its size allows, between two characters.
function cutText(text: string): string[] {
  const bytes = new TextEncoder().encode(text);
  const decoder = new TextDecoder();
  const parts: string[] = [];
  for (let start = 0; start < bytes.length;) {
    let end = Math.min(start + maxTextBytes, bytes.length);
    // The bytes 10xxxxxx continue a character.
    while (end < bytes.length && (bytes[end]! & 0xc0) === 0x80) end--;
    parts.push(decoder.decode(bytes.subarray(start, end)));
    start = end;
  }
  return parts;
}

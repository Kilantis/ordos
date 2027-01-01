import type { ConversationMessage } from "./contract";

// The longest text a message may hold, in UTF-8 bytes.
export const maxTextBytes = 128 * 1024;

/**
 * Match `ordos conversations upload`. JSON files accept a message, an array,
 * an object with a `messages` field or one message per line. Other files
 * become agent messages. The server validates the message fields.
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

// Split at UTF-8 character boundaries.
function cutText(text: string): string[] {
  const bytes = new TextEncoder().encode(text);
  const decoder = new TextDecoder("utf-8", { ignoreBOM: true });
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

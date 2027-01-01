import { expect, test } from "vitest";
import { maxTextBytes, readMessages } from "./conversation-file";

const done = { role: "agent", text: "Done." };

test("JSON files hold messages in a list, an object or lines", () => {
  const line = JSON.stringify(done);
  expect(readMessages("a.json", `[${line},${line}]`)).toEqual([done, done]);
  expect(readMessages("a.JSON", `{"messages":[${line}]}`)).toEqual([done]);
  expect(readMessages("a.jsonl", `${line}\n${line}\n\n`)).toEqual([
    done,
    done,
  ]);
  expect(readMessages("a.ndjson", line)).toEqual([done]);
  expect(() => readMessages("a.json", "{")).toThrow();
});

test("a long text becomes several messages, cut between characters", () => {
  expect(readMessages("notes.md", "Done.")).toEqual([done]);
  expect(readMessages("notes.md", "")).toEqual([]);
  const text = "a".repeat(maxTextBytes - 1) + "é".repeat(3);
  const texts = readMessages("notes", text).map((message) => message.text);
  expect(texts).toEqual(["a".repeat(maxTextBytes - 1), "ééé"]);
});

test("splitting plain text preserves a byte order mark inside the text", () => {
  const text = "a".repeat(maxTextBytes) + "\ufeffend";
  const parts = readMessages("chat.txt", text);
  expect(parts[1]?.text).toBe("\ufeffend");
});

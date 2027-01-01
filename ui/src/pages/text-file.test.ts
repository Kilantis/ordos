import { expect, test } from "vitest";
import { readText } from "./text-file";

test("a file that is not UTF-8 is refused by name", async () => {
  expect(await readText(new File(["é"], "notes.md"))).toBe("é");
  await expect(
    readText(new File([new Uint8Array([255])], "secrets.yaml")),
  ).rejects.toThrow("secrets.yaml is not UTF-8 text.");
});

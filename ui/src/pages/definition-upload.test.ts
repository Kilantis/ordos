import { expect, test } from "vitest";
import { readDefinitions } from "./definition-upload";

function file(name: string, text: string): File {
  return { name, size: text.length, text: async () => text } as File;
}
const trigger = (id: string) =>
  JSON.stringify({
    type: "trigger",
    id,
    definition: {
      path: "/api/v1/hooks/" + id,
      proof: { type: "none" },
      triggers: {},
    },
  });
test("imports multiple definition files without publishing or resolving incomplete references", async () => {
  const incoming = await readDefinitions([
    file(
      "build.yaml",
      "type: workflow\nid: build\nworkflow: {}\nsteps: []\njobs: {}\n",
    ),
    file("one.json", trigger("one")),
    file("two.json", trigger("two")),
  ]);
  expect(Object.keys(incoming.workflows)).toEqual(["build"]);
  expect(Object.keys(incoming.triggers)).toEqual(["one", "two"]);
});
test("rejects the whole import on a malformed or duplicate document", async () => {
  await expect(
    readDefinitions([
      file("one.json", trigger("one")),
      file("again.json", trigger("one")),
    ]),
  ).rejects.toThrow("again.json: Duplicate");
  await expect(
    readDefinitions([file("broken.yaml", "type: trigger\nid: [")]),
  ).rejects.toThrow("broken.yaml:");
});
test("triggers upload does not accept workflows", async () => {
  await expect(
    readDefinitions(
      [file("workflow.yaml", "type: workflow\nid: build\nworkflow: {}")],
      true,
    ),
  ).rejects.toThrow("Expected type: trigger");
});

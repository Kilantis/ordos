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
  ).rejects.toThrow("again.json: one is defined twice.");
  await expect(
    readDefinitions([file("broken.yaml", "type: trigger\nid: [")]),
  ).rejects.toThrow("broken.yaml:");
});
test("one file declares several objects of any type", async () => {
  const incoming = await readDefinitions([
    file(
      "project.yaml",
      "type: workflow\nid: build\nworkflow: {}\n---\ntype: variables\nvariables: {channel: '#builds'}\n---\ntype: project\nprompts: {tone: Be brief.}\ncontext: Answer in French.\n",
    ),
    file("one.json", trigger("one")),
  ]);
  expect(Object.keys(incoming.workflows)).toEqual(["build"]);
  expect(Object.keys(incoming.triggers)).toEqual(["one"]);
  expect(incoming.variables).toEqual({ channel: "#builds" });
  expect(incoming.prompts).toEqual({ tone: "Be brief." });
  expect(incoming.context).toBe("Answer in French.");
});
test("refuses documents that declare no definition", async () => {
  await expect(
    readDefinitions([file("secrets.yaml", "type: secrets\nsecrets: [a]\n")]),
  ).rejects.toThrow("secrets.yaml: Document 1: expected type: workflow");
});

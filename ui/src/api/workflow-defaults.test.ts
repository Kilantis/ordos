import { expect, test } from "vitest";
import { inheritDefaults } from "./workflow-defaults";

test("child entries replace inherited sources by destination", () => {
  const base = {
    env: {
      URL: "literal",
      TOKEN: { secret: "token" },
      MODE: { variable: "mode" },
    },
    files: {
      "config.txt": { secret: "private-config" },
      "ca.pem": { variable: "ca" },
      empty: { secret: "empty" },
    },
    access: { read: { secrets: ["extra"], variables: ["region"] } },
  };
  const child = {
    env: {
      TOKEN: "",
      MODE: { secret: "private-mode" },
      URL: { parameter: "url" },
    },
    files: {
      "ca.pem": { secret: "private-ca" },
      "config.txt": { variable: "config" },
      empty: "",
    },
    access: { read: { secrets: [] } },
  };
  const merged = inheritDefaults(base, child);
  expect(merged.env).toEqual(child.env);
  expect(merged.files).toEqual(child.files);
  expect(merged.access?.read).toEqual({ secrets: [], variables: ["region"] });
  expect(base.env.URL).toBe("literal");
  expect(base.files.empty).toEqual({ secret: "empty" });
});

test("runner tag lists inherit, replace or clear without mutating parents", () => {
  const base = { runnerTags: ["linux", "claude"] };
  const inherited = inheritDefaults(base, {});
  expect(inherited.runnerTags).toEqual(base.runnerTags);
  inherited.runnerTags!.push("extra");
  expect(base.runnerTags).toEqual(["linux", "claude"]);
  expect(inheritDefaults(base, { runnerTags: ["codex"] }).runnerTags).toEqual([
    "codex",
  ]);
  expect(inheritDefaults(base, { runnerTags: [] }).runnerTags).toEqual([]);
});

test("compute amounts inherit one by one", () => {
  const resolved = inheritDefaults(
    { compute: { limits: { cpu: "2", memory: "4Gi" } } },
    { compute: { limits: { memory: "8Gi" }, requests: { cpu: "500m" } } },
  );
  expect(resolved.compute).toEqual({
    requests: { cpu: "500m" },
    limits: { cpu: "2", memory: "8Gi" },
  });
});

test("the closest working directory wins", () => {
  expect(inheritDefaults({ workdir: "/work" }, {}).workdir).toBe("/work");
  expect(
    inheritDefaults({ workdir: "/work" }, { workdir: "/tmp" }).workdir,
  ).toBe("/tmp");
  expect(inheritDefaults({}, {}).workdir).toBeUndefined();
});

test("plain grants accumulate across layers even when the child declares false", () => {
  const grants = {
    cache: true, entries: true, element: true, files: true,
    memory: true, scratch: true, output: true, knowledge: ["docs/"],
  };
  const base = { access: {
    read: { cache: true, entries: true, memory: true, knowledge: ["docs/"] },
    write: grants,
  } };
  const child = { access: {
    read: { cache: false, entries: false, memory: false, knowledge: [] },
    write: {
      cache: false, entries: false, element: false, files: false,
      memory: false, scratch: false, output: false, knowledge: [],
    },
  } };
  expect(inheritDefaults(base, child).access).toEqual({
    read: { cache: true, entries: true, memory: false, knowledge: [] },
    write: { ...grants, knowledge: [] },
  });
  expect(child.access.write.memory).toBe(false);
  expect(base.access.read.knowledge).toEqual(["docs/"]);
});

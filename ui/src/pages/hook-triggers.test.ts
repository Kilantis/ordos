import { expect, test } from "vitest";
import { changeProofType } from "./hook-triggers";
import { isTriggerDefinitions } from "./workflow-contract";

test("changing verification mode removes fields unavailable in that mode", () => {
  const proof = {
    type: "hmac" as const,
    header: "X-Signature",
    secret: "webhook",
    prefix: "sha256=",
  };
  expect(changeProofType(proof, "none")).toEqual({ type: "none" });
  expect(changeProofType(proof, "token")).toEqual({
    type: "token",
    header: "X-Signature",
    secret: "webhook",
  });
  expect(changeProofType(proof, "hmac")).toEqual(proof);
});

test("triggers are named, not workflow-scoped, and expressions must be strings", () => {
  const hook = {
    path: "/hooks/build",
    proof: { type: "none" },
    triggers: {
      opened: {
        when: "true",
        identifier: "body.id",
        body: "body.data",
        dedupKey: "body.id",
      },
    },
  };
  expect(isTriggerDefinitions({ build: hook })).toBe(true);
  expect(
    isTriggerDefinitions({
      build: {
        ...hook,
        triggers: { opened: { ...hook.triggers.opened, body: {} } },
      },
    }),
  ).toBe(false);
  expect(
    isTriggerDefinitions({
      build: {
        ...hook,
        triggers: {
          opened: { ...hook.triggers.opened, workflow: "build" },
        },
      },
    }),
  ).toBe(false);
});

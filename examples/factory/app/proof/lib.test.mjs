import assert from "node:assert/strict";
import test from "node:test";
import { runScenario } from "./lib.mjs";

for (const resetOK of [true, false]) {
  test(resetOK ? "unexpected errors produce a complete failed UI step" : "a refused reset fails before running the scenario", async () => {
    let ran = false;
    let closed = false;
    const page = { on() {}, url: () => "about:blank" };
    const context = {
      newPage: async () => page,
      request: { post: async () => ({ ok: () => resetOK, status: () => resetOK ? 204 : 500 }) },
      close: async () => { closed = true; },
    };
    const result = await runScenario({ newContext: async () => context }, {
      id: "failure", title: "Failure", file: "failure.mjs",
      run: async () => { ran = true; throw new Error("scenario failed before navigation"); },
    }, { baseURL: "http://localhost:8080", mediaDir: "unused", mediaPrefix: "media/" });
    assert.equal(result.status, "failed");
    assert.equal(ran, resetOK);
    assert.equal(closed, true);
    const step = result.steps.at(-1);
    assert.equal(step.status, "failed");
    assert.ok(step.data.url);
    assert.ok(step.data.action);
    assert.match(step.data.observed, resetOK ? /scenario failed/ : /reset.*500/i);
  });
}

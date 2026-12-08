import { expect, test } from "vitest";
import { execution, run } from "../api/api";
import { findRunId, findAttemptIds } from "../testing/live";

test("a Docker job executes inherited image and environment with a named prompt", async () => {
  const id = await findRunId("feed", "nightly");
  const state = await run(id);
  expect(state.ok).toBe(true);
  if (!state.ok) return;
  expect(state.value.state).toBe("succeeded");
  const [attempt] = await findAttemptIds(id, "fetch");
  const result = await execution(id, attempt);
  expect(result.ok).toBe(true);
  if (!result.ok) return;
  expect(result.value.image).toBe("busybox:latest");
  expect(result.value.commands?.[2]).toMatchObject({
    agent: "cat",
    input: "stdin",
    prompt: "Read the feed using the shared instructions.",
  });
});

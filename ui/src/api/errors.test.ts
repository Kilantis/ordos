import { expect, test } from "vitest";
import { formatWhen } from "../format";
import { draftErrorMessage, errorMessage, refusedRevision } from "./errors";

test.each(["constructor", "__proto__", "toString", "NEW_ERROR"])(
  "unknown API code %s does not expose diagnostics",
  (code) => {
    expect(errorMessage({ code, message: "private diagnostic" })).toBe(
      "The request failed.",
    );
  },
);

test("missing resources need no formatting arguments", () => {
  expect(errorMessage({ code: "NOT_FOUND", message: "run not found" })).toBe(
    "The requested item was not found.",
  );
  expect(
    errorMessage({
      code: "NOT_FOUND",
      message: "run not found",
      args: { job: "old-argument" },
    }),
  ).toBe("The requested item was not found.");
});

test("validation retains full paths and all field violation groups", () => {
  expect(
    errorMessage({
      code: "INVALID_ARGUMENT",
      message: "invalid definition",
      details: [
        { type: "retry_info", retryAfterSeconds: 3 },
        {
          type: "field_violations",
          violations: [
            { field: "steps.build.jobs[0].image", description: "required" },
          ],
        },
        {
          type: "field_violations",
          violations: [
            {
              field: "steps.build.jobs[1].image",
              description: "unknown image",
            },
            { field: "", description: "invalid document" },
          ],
        },
      ],
    }),
  ).toBe(
    "Some request fields are invalid. steps.build.jobs[0].image: required; steps.build.jobs[1].image: unknown image; invalid document",
  );
});

test("authorization and client failures have distinct messages without raw diagnostics", () => {
  expect(
    errorMessage({
      code: "INSUFFICIENT_PERMISSION",
      message: "private diagnostic",
    }),
  ).toBe("Your account does not have permission for this operation.");
  expect(
    errorMessage({
      code: "INSUFFICIENT_PERMISSION",
      message: "private diagnostic",
      details: [
        {
          type: "permission_limits",
          limits: [
            { prefix: "docs/" },
            { prefix: "plans/", elementType: "intent" },
          ],
        },
      ],
    }),
  ).toBe(
    "Your roles allow this operation only on keys starting with docs/ or keys starting with plans/ and elements of type intent.",
  );
  expect(
    errorMessage({ code: "CLIENT_ERROR", message: "private diagnostic" }),
  ).toBe("The interface could not load this data.");
});

test("a refused draft write names who changed the draft and when", () => {
  const savedAt = "2026-10-14T09:31:00.123Z";
  const refusal = {
    code: "CONFLICT",
    message: "draft changed to revision 8 saved by paul",
    args: { revision: "8", author: "paul", savedAt },
  };
  expect(refusedRevision(refusal)).toEqual({
    revision: 8,
    author: "paul",
    savedAt,
  });
  expect(draftErrorMessage(refusal)).toBe(
    `paul changed the draft ${formatWhen(savedAt)} (revision 8). Your edits are kept on this page.`,
  );
  expect(draftErrorMessage(refusal, "paul"), "the caller's other tab").toBe(
    `You changed the draft in another tab ${formatWhen(savedAt)} (revision 8). Your edits are kept on this page.`,
  );
});

test("a refused draft write without an author still names the revision", () => {
  const refusal = { code: "CONFLICT", message: "", args: { revision: "3" } };
  expect(draftErrorMessage(refusal)).toBe(
    "The draft changed (revision 3). Your edits are kept on this page.",
  );
  expect(
    refusedRevision({ code: "NOT_FOUND", message: "" }),
    "only a changed draft has a revision",
  ).toBeUndefined();
});

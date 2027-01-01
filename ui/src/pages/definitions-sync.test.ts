import { QueryClient } from "@tanstack/react-query";
import { expect, test, vi } from "vitest";
import type {
  Definitions,
  DefinitionsDraft,
  DefinitionsVersionSummary,
} from "../api/api";
import { formatMoment, formatWhen } from "../format";
import {
  describeChange,
  mergedText,
  refreshDraft,
  rememberDraft,
  samePoint,
  updatedText,
} from "./definitions-sync";

const published: Definitions = {
  workflows: {
    review: { steps: [], jobs: {} },
    release: { steps: [], jobs: {} },
  },
  triggers: {},
};
const savedAt = "2026-10-14T09:31:00Z";

function draft(
  revision: number,
  definitions: Definitions,
  author = "paul",
  id = "draft-1",
): DefinitionsDraft {
  return {
    id,
    baseVersion: 0,
    revision,
    etag: String(revision),
    author,
    savedAt,
    definitions,
  };
}

function version(number: number, author = "paul"): DefinitionsVersionSummary {
  return { version: number, author, publishedAt: savedAt, metadata: {} };
}

const changed = (edit: (definitions: Definitions) => void) => {
  const copy = structuredClone(published);
  edit(copy);
  return copy;
};

test("a revision saved by someone else names the definitions it changed", () => {
  const next = changed((d) => {
    d.workflows.review.timeout = "1m";
    d.triggers.forge = {
      path: "/forge",
      proof: { type: "none" },
      triggers: {},
    };
  });
  const event = describeChange(
    {
      draft: draft(2, published),
      definitions: published,
      version: version(4),
    },
    { draft: draft(3, next), definitions: next, version: version(4) },
  );
  expect(event).toEqual({
    kind: "saved",
    author: "paul",
    at: savedAt,
    names: ["review", "forge"],
  });
  expect(updatedText(event!)).toBe(
    `paul changed review and forge ${formatWhen(savedAt)}.`,
  );
  expect(updatedText(event!, "paul"), "the reader's other tab").toBe(
    `You changed review and forge in another tab ${formatWhen(savedAt)}.`,
  );
  expect(mergedText(event!)).toBe(
    `Merged with changes by paul (${formatMoment(savedAt)}).`,
  );
});

test("a revision with the same contents is no change to report", () => {
  expect(
    describeChange(
      { draft: draft(2, published), definitions: published },
      { draft: draft(3, published), definitions: published },
    ),
  ).toBeUndefined();
});

test("a missing draft with a newer version is reported as published", () => {
  const event = describeChange(
    {
      draft: draft(2, published),
      definitions: published,
      version: version(4),
    },
    { definitions: published, version: version(5, "marie") },
  );
  expect(event).toEqual({
    kind: "published",
    author: "marie",
    at: savedAt,
    version: 5,
  });
  expect(updatedText(event!)).toBe(
    `marie published v5 ${formatWhen(savedAt)}.`,
  );
});

test("a missing draft with no newer version is reported as discarded", () => {
  expect(
    describeChange(
      {
        draft: draft(2, published),
        definitions: published,
        version: version(4),
      },
      { definitions: published, version: version(4) },
    ),
  ).toEqual({ kind: "discarded" });
  expect(
    describeChange(
      { draft: draft(2, published), definitions: published },
      { definitions: published },
    ),
    "without versions, either may have happened",
  ).toEqual({ kind: "gone" });
});

test("a new draft copied from a newer publication reports the publication", () => {
  const next = changed((d) => (d.workflows.release.timeout = "2h"));
  expect(
    describeChange(
      { definitions: published, version: version(4) },
      {
        draft: draft(1, next, "operator"),
        definitions: next,
        version: version(5),
      },
    ),
  ).toMatchObject({ kind: "published", version: 5, author: "paul" });
});

test("revisions compare by draft and etag", () => {
  expect(
    samePoint(
      {
        draft: draft(2, published, "paul", "draft-1"),
        definitions: published,
      },
      {
        draft: draft(2, published, "paul", "draft-2"),
        definitions: published,
      },
    ),
    "another draft at the same revision number",
  ).toBe(false);
  expect(
    samePoint(
      { definitions: published },
      { definitions: structuredClone(published) },
    ),
  ).toBe(true);
});

test("long lists of names are shortened", () => {
  expect(
    updatedText({
      kind: "saved",
      author: "paul",
      names: ["a", "b", "c", "d", "e"],
    }),
  ).toBe("paul changed a, b, and 3 others.");
});

test("project changes name variables, prompts and context", () => {
  const next: Definitions = {
    ...published,
    variables: { branch: "main" },
    prompts: { rules: "Be brief" },
    context: { prompt: "rules" },
  };
  expect(
    describeChange(
      { draft: draft(2, published), definitions: published },
      { draft: draft(3, next), definitions: next },
    ),
  ).toMatchObject({
    names: ["variable branch", "prompt rules", "project context"],
  });
});

test("a delayed refresh cannot replace a newer saved draft", async () => {
  const cache = new QueryClient();
  let respond!: (response: Response) => void;
  vi.stubGlobal(
    "fetch",
    vi.fn(
      () =>
        new Promise<Response>((resolve) => {
          respond = resolve;
        }),
    ),
  );
  try {
    const refresh = refreshDraft(cache, "draft-1");
    const latest = draft(4, published);
    rememberDraft(cache, latest);
    respond(Response.json(draft(3, published)));
    await refresh;
    expect(cache.getQueryData(["draft", "draft-1"])).toEqual({
      ok: true,
      value: latest,
    });
  } finally {
    cache.clear();
    vi.unstubAllGlobals();
  }
});

test("element declaration changes produce a draft update notice", () => {
  const next = { ...published, elements: { issue: {} } };
  expect(
    describeChange(
      { draft: draft(1, published), definitions: published },
      { draft: draft(2, next), definitions: next },
    ),
  ).toMatchObject({ kind: "saved", names: ["element declaration issue"] });
});

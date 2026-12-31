import { afterEach, expect, test, vi } from "vitest";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { importDefinitionFiles } from "./definition-upload";
import { ArchiveImport } from "./archive-import";

HTMLDialogElement.prototype.showModal = function () {
  this.open = true;
};
HTMLDialogElement.prototype.close = function () {
  this.open = false;
  this.dispatchEvent(new Event("close"));
};
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const draft = {
  id: "draft-1",
  baseVersion: 0,
  revision: 4,
  etag: "4",
  definitions: { workflows: {}, triggers: {} },
};
const summary = {
  id: "draft-1",
  revision: 5,
  etag: "5",
  changes: [
    { path: "workflows/build", change: "created" },
    { path: "workflows/old", change: "unchanged" },
    { path: "triggers/source", change: "updated" },
    { path: "experiments/depth", change: "created" },
    { path: "context", change: "updated" },
    { path: "resources/demo/v1/skills/SKILL.md", change: "created" },
    { path: "resources/demo/v1/schema.yaml", change: "created" },
  ],
};

// setup imports into the draft shown, then answers the import with the
// given response.
function setup(answer: () => Response) {
  const imports: { url: URL; body: unknown }[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, options?: RequestInit) => {
      const target = new URL(url, "http://localhost");
      if (target.pathname === "/api/v1/definitions/drafts/draft-1")
        return Response.json(draft);
      if (target.pathname === "/api/v1/definitions/drafts/draft-1:import") {
        imports.push({ url: target, body: options?.body });
        return answer();
      }
      throw new Error(
        `Unexpected request ${options?.method} ${target.pathname}`,
      );
    }),
  );
  const imported = vi.fn();
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ArchiveImport draft={draft} onImported={imported} />
    </QueryClientProvider>,
  );
  return { imports, imported };
}

function choose(file: File) {
  fireEvent.change(
    screen.getByLabelText(
      "Project pack (.zip or .tar.gz) or definition files (.yaml, .json)",
    ),
    {
      target: { files: [file] },
    },
  );
}

test("imports the archive into the draft shown and lists every change", async () => {
  const { imports, imported } = setup(() => Response.json(summary));
  const archive = new File(["PK\x03\x04"], "project.zip", {
    type: "application/zip",
  });
  choose(archive);
  const dialog = await screen.findByRole("dialog", {
    name: "Archive imported",
  });
  expect(imports).toHaveLength(1);
  expect(imports[0].url.searchParams.get("etag")).toBe("4");
  expect(imports[0].url.searchParams.has("prune")).toBe(false);
  expect(imports[0].body).toBe(archive);
  expect(
    within(dialog)
      .getAllByRole("listitem")
      .map((item) => item.textContent),
  ).toEqual([
    "Workflows created: build",
    "Workflows unchanged: old",
    "Endpoints updated: source",
    "Experiments created: depth",
    "Project context updated",
    "Assets created: demo/v1/skills/SKILL.md, demo/v1/schema.yaml",
  ]);
  expect(imported).toHaveBeenCalledOnce();
  const closing = within(dialog).getAllByRole("button", { name: "Close" });
  fireEvent.click(closing[closing.length - 1]);
  expect(screen.queryByRole("dialog")).toBeNull();
});

test("shows each problem the server found and keeps the page unchanged", async () => {
  const { imported } = setup(() =>
    Response.json(
      {
        errorCode: "INVALID_ARGUMENT",
        message: "the archive holds invalid definitions",
        details: [
          {
            type: "field_violations",
            violations: [
              {
                field: "",
                description:
                  "build/b.yaml: workflow.image is also declared in build/a.yaml",
              },
              {
                field: "",
                description:
                  "x.yaml: a definition file must state type and id",
              },
            ],
          },
        ],
      },
      { status: 400 },
    ),
  );
  choose(new File(["PK\x03\x04"], "project.zip"));
  const dialog = await screen.findByRole("dialog", {
    name: "Import failed",
  });
  expect(
    within(dialog).getByText("Some request fields are invalid."),
  ).toBeTruthy();
  expect(
    within(dialog)
      .getAllByRole("listitem")
      .map((item) => item.textContent),
  ).toEqual([
    "build/b.yaml: workflow.image is also declared in build/a.yaml",
    "x.yaml: a definition file must state type and id",
  ]);
  expect(imported).not.toHaveBeenCalled();
});

test("reports an invalid asset", async () => {
  setup(() =>
    Response.json(
      {
        errorCode: "INTERNAL",
        message: "failed to access objects; see server logs",
        details: [
          {
            type: "field_violations",
            violations: [
              {
                field: "assets",
                description:
                  "invalid asset path demo/b.md",
              },
            ],
          },
        ],
      },
      { status: 500 },
    ),
  );
  choose(new File(["PK\x03\x04"], "project.zip"));
  const dialog = await screen.findByRole("dialog", {
    name: "Import failed",
  });
  expect(within(dialog).getByRole("listitem").textContent).toBe(
    "assets: invalid asset path demo/b.md",
  );
});

test("refuses an archive over the size limit without uploading it", async () => {
  const { imports } = setup(() => Response.json(summary));
  const archive = new File(["PK"], "huge.zip");
  Object.defineProperty(archive, "size", { value: 1024 * 1024 * 1024 + 1 });
  choose(archive);
  await screen.findByRole("dialog", { name: "Import failed" });
  expect(
    screen.getByText("The archive exceeds the 1 GiB import limit."),
  ).toBeTruthy();
  expect(imports).toHaveLength(0);
});

test("importing a definition file preserves project settings", async () => {
  const definitions = {
    workflows: {},
    triggers: {},
    variables: { channel: "stable" },
    prompts: { rules: "Keep these instructions" },
    context: { prompt: "rules" },
  };
  let written: unknown;
  vi.stubGlobal(
    "fetch",
    vi.fn(async (_url: string, options?: RequestInit) => {
      if (options?.method === "PUT") {
        written = JSON.parse(String(options.body));
        return Response.json({ ...draft, definitions });
      }
      return Response.json({ ...draft, definitions });
    }),
  );
  const file = new File([], "endpoint.yaml");
  Object.defineProperty(file, "arrayBuffer", {
    value: async () =>
      new TextEncoder().encode("type: trigger\nid: source\ndefinition:\n  path: /api/v1/hooks/source\n  proof: {type: none}\n  triggers: {}\n").buffer,
  });
  await importDefinitionFiles([file], draft.id, new QueryClient());
  expect(written).toMatchObject({
    definitions: {
      ...definitions,
      triggers: {
        source: {
          path: "/api/v1/hooks/source",
          proof: { type: "none" },
          triggers: {},
        },
      },
    },
  });
});

test("says that the draft changed since the page loaded", async () => {
  const { imports, imported } = setup(() =>
    Response.json(
      { errorCode: "CONFLICT", message: "the draft changed" },
      { status: 409 },
    ),
  );
  choose(new File(["PK"], "project.zip"));
  const dialog = await screen.findByRole("dialog", { name: "Import failed" });
  expect(within(dialog).getByText(/The draft changed\./)).toBeTruthy();
  expect(imports[0].url.searchParams.get("etag")).toBe("4");
  expect(imported).not.toHaveBeenCalled();
});

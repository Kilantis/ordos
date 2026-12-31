import { afterEach, expect, test, vi } from "vitest";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { Definitions, DefinitionsDraft } from "../api/api";
import { formatWhen } from "../format";
import { Breadcrumbs } from "../shell/breadcrumbs";
import { PageHeaderProvider } from "../shell/actions";
import { DefinitionsBar } from "./definitions-bar";
import { DefinitionsEditorScope } from "./definitions-actions";
import { withRouter } from "../testing/router";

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

const published: Definitions = { workflows: {}, triggers: {} };
const draft = {
  id: "draft-1",
  name: "Release",
  baseVersion: 0,
  revision: 2,
  etag: "2",
  definitions: {
    workflows: {
      build: { steps: [{ name: "compile", jobs: ["run"] }], jobs: {} },
    },
    triggers: {},
  },
};

// The server answers the publication with the given response, and reads of
// the draft with `current`, the page's draft by default. The view carries no
// version list, as without permission to list versions.
function setup(
  refusal: () => Response,
  setVersion: (version: unknown) => void = () => {},
  current: () => DefinitionsDraft = () => draft,
  // The answer to the draft's validation; without one, the page may not ask.
  validation?: () => Response | Promise<Response>,
) {
  const publications: { url: URL; body: unknown }[] = [];
  const reads: string[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, options?: RequestInit) => {
      const target = new URL(url, "http://localhost");
      if (target.pathname === "/api/v1/auth/me")
        return Response.json({
          id: "operator",
          csrf: "token",
          permissions: [
            "definitions.drafts.publish",
            "definitions.drafts.get",
            "definitions.get",
            "trials.create",
            ...(validation ? ["definitions.drafts.update"] : []),
          ],
        });
      if (target.pathname === "/api/v1/definitions/drafts/draft-1") {
        const served = current();
        reads.push(served.etag);
        return Response.json(served);
      }
      if (
        validation &&
        target.pathname === "/api/v1/definitions/drafts/draft-1:validate"
      )
        return validation();
      if (target.pathname === "/api/v1/definitions")
        return Response.json(published);
      if (
        target.pathname === "/api/v1/definitions/drafts/draft-1:publish"
      ) {
        publications.push({
          url: target,
          body:
            options?.body === undefined
              ? undefined
              : JSON.parse(String(options.body)),
        });
        return refusal();
      }
      throw new Error(
        `Unexpected request ${options?.method} ${target.pathname}`,
      );
    }),
  );
  render(
    withRouter(
      <QueryClientProvider client={new QueryClient()}>
        <PageHeaderProvider>
          <DefinitionsEditorScope>
            <Breadcrumbs />
            <DefinitionsBar
              view={{
                loaded: true,
                draft,
                published,
                choice: "draft",
                shown: draft.definitions,
                readOnly: false,
                redirect: false,
              }}
              setVersion={setVersion}
              changes={false}
              setChanges={() => {}}
              unsaved={false}
              reset={() => {}}
            />
          </DefinitionsEditorScope>
        </PageHeaderProvider>
      </QueryClientProvider>,
    ),
  );
  return Object.assign(publications, { reads });
}

// The button once the permissions it waits for are read.
async function enabledButton(name: string): Promise<HTMLButtonElement> {
  const button = (await screen.findByRole("button", {
    name,
  })) as HTMLButtonElement;
  await waitFor(() => expect(button.disabled).toBe(false));
  return button;
}

test("a refused publication shows the server's reason and keeps the dialog", async () => {
  const publications = setup(() =>
    Response.json(
      {
        errorCode: "INVALID_ARGUMENT",
        message: "invalid metadata",
        details: [
          {
            type: "field_violations",
            violations: [
              {
                field: "metadata.ticket",
                code: "INVALID_ARGUMENT",
                description:
                  "want a value of 1 to 512 bytes, got 600 bytes",
              },
            ],
          },
        ],
      },
      { status: 400 },
    ),
  );
  fireEvent.click(await enabledButton("Publish draft"));
  const dialog = await screen.findByRole("dialog", {
    name: "Publish the draft?",
  });
  fireEvent.click(
    within(dialog).getByRole("button", { name: "Add metadata" }),
  );
  fireEvent.change(within(dialog).getByLabelText("Metadata 1 key"), {
    target: { value: "ticket" },
  });
  fireEvent.change(within(dialog).getByLabelText("Metadata 1 value"), {
    target: { value: "FAC-12" },
  });
  fireEvent.click(
    within(dialog).getByRole("button", { name: "Publish draft" }),
  );

  expect(
    (await within(dialog).findByRole("alert")).textContent,
    "the server's field violation is shown as received",
  ).toBe(
    "Some request fields are invalid. metadata.ticket: want a value of 1 to 512 bytes, got 600 bytes",
  );
  expect(publications).toHaveLength(1);
  expect(publications[0].url.searchParams.get("etag")).toBe("2");
  expect(publications[0].body).toEqual({ metadata: { ticket: "FAC-12" } });
  expect(dialog.hasAttribute("open"), "the dialog stays open").toBe(true);
});

const unused = () => Response.json({}, { status: 500 });

test("a late validation cannot replace a newer publication preview", async () => {
  let finish!: (response: Response) => void;
  const first = new Promise<Response>((resolve) => {
    finish = resolve;
  });
  const validate = vi.fn()
    .mockReturnValueOnce(first)
    .mockReturnValueOnce(Response.json({ affected: [], roleChanges: [] }));
  setup(unused, undefined, undefined, validate);
  const open = await enabledButton("Publish draft");
  fireEvent.click(open);
  await waitFor(() => expect(validate).toHaveBeenCalledOnce());
  fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Cancel" }));
  fireEvent.click(open);
  const dialog = within(await screen.findByRole("dialog"));
  await dialog.findByRole("button", { name: "Publish draft" });
  await act(async () => finish(Response.json({}, { status: 500 })));
  expect(dialog.getByRole("button", { name: "Publish draft" })).toBeTruthy();
});

test("publication lists the roles jobs gain and lose", async () => {
  setup(unused, undefined, undefined, () =>
    Response.json({
      affected: [],
      roleChanges: [
        {
          principal: "wf:build",
          workflow: "build",
          add: [],
          remove: [{ role: "viewer" }],
        },
        {
          principal: "wf:build:run",
          workflow: "build",
          job: "run",
          add: [{ role: "user", condition: { prefix: "docs/" } }],
          remove: [],
        },
      ],
    }),
  );
  fireEvent.click(await enabledButton("Publish draft"));
  const roles = within(
    await screen.findByRole("region", { name: "Roles of the jobs" }),
  );
  expect(
    roles.getAllByRole("heading", { level: 4 }).map((one) => one.textContent),
  ).toEqual(["build · every job", "build · run"]);
  expect(
    roles.getAllByRole("listitem").map((one) => one.textContent),
  ).toEqual(["Loses viewer", "Gains user (keys starting with docs/)"]);
  const publish = within(screen.getByRole("dialog")).getByRole("button", {
    name: "Publish draft",
  });
  expect((publish as HTMLButtonElement).disabled).toBe(false);
});

test("publication lists the affected paths and stops at a refused one", async () => {
  setup(unused, undefined, undefined, () =>
    Response.json({
      affected: [
        { path: "workflows/team/build/" },
        { path: "prompts/house-rules", refused: true },
      ],
      roleChanges: [],
    }),
  );
  fireEvent.click(await enabledButton("Publish draft"));
  const paths = within(
    await screen.findByRole("region", { name: "Affected paths" }),
  );
  expect(
    paths.getAllByRole("listitem").map((one) => one.textContent),
  ).toEqual(["workflows/team/build/", "prompts/house-rules"]);
  expect(
    paths.getByText(
      "Your roles do not cover prompts/house-rules, so you cannot publish the draft.",
    ),
  ).toBeTruthy();
  const publish = within(screen.getByRole("dialog")).getByRole("button", {
    name: "Publish draft",
  });
  expect((publish as HTMLButtonElement).disabled).toBe(true);
});

test("a role change the publisher may not make prevents the publication", async () => {
  setup(unused, undefined, undefined, () =>
    Response.json({
      affected: [],
      roleChanges: [
        {
          principal: "wf:build:run",
          workflow: "build",
          job: "run",
          add: [{ role: "admin" }],
          remove: [],
          refused: "missing permission iam.bindings.update",
        },
      ],
    }),
  );
  fireEvent.click(await enabledButton("Publish draft"));
  expect(
    await screen.findByText(
      "You cannot make this change, so you cannot publish the draft: missing permission iam.bindings.update",
    ),
  ).toBeTruthy();
  const publish = within(screen.getByRole("dialog")).getByRole("button", {
    name: "Publish draft",
  });
  expect((publish as HTMLButtonElement).disabled).toBe(true);
});

test("a draft that cannot be published says why before publication", async () => {
  setup(unused, undefined, undefined, () =>
    Response.json(
      {
        errorCode: "INVALID_ARGUMENT",
        message: "invalid definitions",
        details: [
          {
            type: "field_violations",
            violations: [
              {
                field: "workflows.build.jobs.run.image",
                code: "INVALID_ARGUMENT",
                description: "want an image, got nothing",
              },
            ],
          },
        ],
      },
      { status: 400 },
    ),
  );
  fireEvent.click(await enabledButton("Publish draft"));
  expect((await screen.findByRole("alert")).textContent).toBe(
    "Some request fields are invalid. workflows.build.jobs.run.image: want an image, got nothing",
  );
  expect(
    within(screen.getByRole("dialog")).queryByRole("button", {
      name: "Publish draft",
    }),
  ).toBeNull();
});

test("metadata that breaks the rules is not sent", async () => {
  const publications = setup(() => new Response(null, { status: 204 }));
  fireEvent.click(await enabledButton("Publish draft"));
  const dialog = await screen.findByRole("dialog", {
    name: "Publish the draft?",
  });
  fireEvent.click(
    within(dialog).getByRole("button", { name: "Add metadata" }),
  );
  fireEvent.change(within(dialog).getByLabelText("Metadata 1 key"), {
    target: { value: "Release Train" },
  });
  fireEvent.change(within(dialog).getByLabelText("Metadata 1 value"), {
    target: { value: "2026.10" },
  });
  fireEvent.click(
    within(dialog).getByRole("button", { name: "Publish draft" }),
  );

  expect(within(dialog).getByRole("alert").textContent).toBe(
    "Correct the metadata before publishing.",
  );
  const key = within(dialog).getByLabelText("Metadata 1 key");
  expect(key.getAttribute("aria-invalid")).toBe("true");
  expect(
    document.getElementById(key.getAttribute("aria-describedby") ?? "")
      ?.textContent,
  ).toMatch(/^Key 1: Use 1 to 64 characters among a–z, 0–9/);
  expect(document.activeElement, "the first invalid field has focus").toBe(
    key,
  );
  expect(publications).toHaveLength(0);
});

test("without the version list, the trail's selector offers the drafts and the current published version", async () => {
  const chosen: unknown[] = [];
  setup(
    () => new Response(null, { status: 204 }),
    (version) => chosen.push(version),
  );
  const trail = await screen.findByRole("navigation", {
    name: "Breadcrumb",
  });
  const selector = await within(trail).findByRole("button", {
    name: "Definitions shown: Release",
  });
  fireEvent.click(selector);
  const menu = await screen.findByRole("dialog", {
    name: "Drafts and versions",
  });
  expect(
    within(menu)
      .getAllByRole("button")
      .map((item) => item.textContent),
  ).toEqual([
    "Releasefrom no version",
    "Current version",
    "Details of all drafts and versions…",
  ]);
  fireEvent.click(
    within(menu).getByRole("button", { name: "Current version" }),
  );
  expect(chosen, "the current version, read-only beside the draft").toEqual(
    [undefined],
  );
});

test("the confirmation lists the draft read when it opens and says who changed it since", async () => {
  const savedAt = new Date().toISOString();
  const changed: DefinitionsDraft = {
    ...draft,
    assetsETag: "reviewed-assets",
    revision: 3,
    etag: "3",
    author: "paul",
    savedAt,
    definitions: {
      ...draft.definitions,
      workflows: {
        ...draft.definitions.workflows,
        notify: { steps: [{ name: "send", jobs: ["mail"] }], jobs: {} },
      },
    },
  };
  const publications = setup(
    () => new Response(null, { status: 204 }),
    () => {},
    () => changed,
  );
  fireEvent.click(await enabledButton("Publish draft"));
  const dialog = await screen.findByRole("dialog", {
    name: "Publish the draft?",
  });
  expect(
    (await within(dialog).findByText(/since you last loaded it/))
      .textContent,
  ).toBe(
    `Changed by paul ${formatWhen(savedAt)} since you last loaded it.`,
  );
  expect(
    within(dialog).getByRole("list", { name: "Workflows added" })
      .textContent,
    "exactly what will be published",
  ).toBe("buildnotify");
  fireEvent.change(within(dialog).getByLabelText(/Version name/), {
    target: { value: " Cypress 15 " },
  });
  fireEvent.click(
    within(dialog).getByRole("button", { name: "Publish draft" }),
  );
  await waitFor(() => expect(publications).toHaveLength(1));
  expect(
    publications[0].url.searchParams.get("etag"),
    "the revision listed is the one published",
  ).toBe("3");
  expect(publications[0].body, "the short name, trimmed").toEqual({
    name: "Cypress 15",
    assetsETag: "reviewed-assets",
  });
});

test("a publication refused because the draft changed says who and when, then reads it again", async () => {
  const savedAt = new Date().toISOString();
  const publications = setup(() =>
    Response.json(
      {
        errorCode: "CONFLICT",
        message: "draft changed",
        args: { revision: "4", author: "paul", savedAt },
      },
      { status: 409 },
    ),
  );
  fireEvent.click(await enabledButton("Publish draft"));
  const dialog = await screen.findByRole("dialog", {
    name: "Publish the draft?",
  });
  await within(dialog).findByRole("list", { name: "Workflows added" });
  expect(
    within(dialog).queryByText(/since you last loaded it/),
    "nothing changed before the confirmation opened",
  ).toBeNull();
  fireEvent.click(
    within(dialog).getByRole("button", { name: "Publish draft" }),
  );
  const refusal = await within(dialog).findByRole("alert");
  expect(refusal.textContent).toContain(
    `Changed by paul ${formatWhen(savedAt)} since you last loaded it.`,
  );
  expect(
    (
      within(dialog).getByRole("button", {
        name: "Publish draft",
      }) as HTMLButtonElement
    ).disabled,
    "publication waits for the reload",
  ).toBe(true);
  const before = publications.reads.length;
  fireEvent.click(within(refusal).getByRole("button", { name: "Reload" }));
  await waitFor(() => expect(publications.reads.length).toBe(before + 1));
  await waitFor(() =>
    expect(within(dialog).queryByRole("alert")).toBeNull(),
  );
});

test("publication confirmation includes variables, project prompts and context", async () => {
  setup(
    () => new Response(null, { status: 204 }),
    () => {},
    () => ({
      ...draft,
      definitions: {
        workflows: {},
        triggers: {},
        variables: { channel: "builds" },
        prompts: { rules: "Be brief." },
        context: [{ prompt: "rules" }],
      },
    }),
  );
  fireEvent.click(await enabledButton("Publish draft"));
  const dialog = within(
    await screen.findByRole("dialog", { name: "Publish the draft?" }),
  );
  expect(await dialog.findByText("channel")).toBeTruthy();
  expect(dialog.getByText("rules")).toBeTruthy();
  expect(dialog.getByText("The project context changed.")).toBeTruthy();
});

test("a draft created without version-list permission starts from the current publication", async () => {
  const bodies: unknown[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, options?: RequestInit) => {
      if (url.endsWith("/auth/me"))
        return Response.json({
          id: "operator",
          permissions: ["definitions.drafts.create"],
        });
      if (
        url.endsWith("/definitions/drafts") &&
        options?.method === "POST"
      ) {
        bodies.push(JSON.parse(String(options.body)));
        return Response.json(draft);
      }
      throw new Error(`Unexpected request ${url}`);
    }),
  );
  render(
    withRouter(
      <QueryClientProvider client={new QueryClient()}>
        <PageHeaderProvider>
          <DefinitionsBar
            view={{
              loaded: true,
              published,
              choice: "current",
              shown: published,
              readOnly: true,
              redirect: false,
            }}
            setVersion={() => {}}
            changes={false}
            setChanges={() => {}}
            unsaved={false}
            reset={() => {}}
          />
        </PageHeaderProvider>
      </QueryClientProvider>,
    ),
  );
  fireEvent.click(await enabledButton("New"));
  fireEvent.click(
    await screen.findByRole("button", { name: "Create the draft" }),
  );
  await waitFor(() => expect(bodies).toHaveLength(1));
  expect(bodies[0]).toEqual({});
});

test("a draft is tried from its toolbar", async () => {
  setup(() => Response.json({}));
  fireEvent.click(await enabledButton("Try"));
  const dialog = within(
    await screen.findByRole("dialog", { name: "Try the draft" }),
  );
  expect(dialog.getByRole("combobox", { name: "Workflow" }).textContent).toBe(
    "build",
  );
});

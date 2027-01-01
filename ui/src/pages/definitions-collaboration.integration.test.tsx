// Two editors on the same draft: the interface, signed in as the operator,
// and paul, another operator who works through the API.
import {
  discardDrafts,
  getDefinitionsDraft,
  openDraft,
  renderInDraft,
} from "../testing/drafts";
import { fetch as nodeFetch } from "undici";
import { afterEach, beforeAll, expect, test } from "vitest";
import {
  act,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import {
  createBinding,
  createDraft,
  definitions,
  publishDraft,
  saveDraft,
  writeAccount,
} from "../api/api";
import type { Definitions, DefinitionsDraft } from "../api/api";
import { draftAssets, importFile } from "../api/files";
import { formatMoment, formatWhen } from "../format";
import { address } from "../testing/live";
import { sameDefinition } from "./definitions-draft";

const origin = process.env.ORDOS_INTERFACE_ORIGIN ?? address;
const paulPassword = "paul-collaboration-password";

// An API client with its own session.
class Editor {
  private cookie = "";
  private csrf = "";

  async request<T>(
    method: string,
    path: string,
    body?: unknown,
  ): Promise<T> {
    const headers: Record<string, string> = {
      Origin: origin,
      Accept: "application/json",
    };
    if (this.cookie) headers.Cookie = this.cookie;
    if (this.csrf && method !== "GET") headers["X-CSRF-Token"] = this.csrf;
    if (body !== undefined) headers["Content-Type"] = "application/json";
    const answer = await nodeFetch(`${address}/api/v1${path}`, {
      method,
      headers,
      body: body === undefined ? undefined : JSON.stringify(body),
    });
    for (const set of answer.headers.getSetCookie()) {
      const pair = set.split(";")[0];
      if (pair.startsWith("__Host-")) this.cookie = pair;
    }
    const text = await answer.text();
    if (!answer.ok)
      throw new Error(`${method} ${path}: ${answer.status} ${text}`);
    return (text === "" ? undefined : JSON.parse(text)) as T;
  }

  async signIn(id: string, password: string): Promise<void> {
    const session = await this.request<{ csrf?: string }>(
      "POST",
      "/auth/login",
      { id, password },
    );
    this.csrf = session.csrf ?? "";
  }

  // The most recently saved draft, the one the interface edits; a new one
  // from the current version when there is none.
  async draft(): Promise<DefinitionsDraft> {
    const { items } = await this.request<{ items: DefinitionsDraft[] }>(
      "GET",
      "/definitions/drafts",
    );
    // The server orders drafts chronologically, including fractional seconds.
    const latest = items[0];
    return latest
      ? this.request<DefinitionsDraft>(
          "GET",
          `/definitions/drafts/${latest.id}`,
        )
      : this.request<DefinitionsDraft>("POST", "/definitions/drafts");
  }

  // Save the draft changed by edit, creating it when there is none.
  async save(
    edit: (definitions: Definitions) => void,
  ): Promise<DefinitionsDraft> {
    const draft = await this.draft();
    const contents = structuredClone(draft.definitions);
    edit(contents);
    return this.request<DefinitionsDraft>(
      "PUT",
      `/definitions/drafts/${draft.id}`,
      { definitions: contents, etag: draft.etag },
    );
  }

  async publish(): Promise<void> {
    const draft = await this.draft();
    await this.request(
      "POST",
      `/definitions/drafts/${draft.id}:publish?etag=${encodeURIComponent(draft.etag)}`,
      { assetsETag: draft.assetsETag },
    );
  }

  async discard(): Promise<void> {
    const draft = await this.draft();
    await this.request("DELETE", `/definitions/drafts/${draft.id}?etag=${draft.etag}`);
  }

  // Report what Paul has open in this tab.
  async signal(tab: string, open: string): Promise<void> {
    const draft = await this.draft();
    await this.request("PUT", `/definitions/drafts/${draft.id}/presence`, {
      tab,
      open,
    });
  }
}

const paul = new Editor();

beforeAll(async () => {
  // A second operator: created once per server, then reused.
  const account = await writeAccount("users", "paul", { password: paulPassword }, true);
  expect(account.ok).toBe(true);
  const binding = await createBinding("paul", [{ role: "operator" }]);
  expect(binding.ok).toBe(true);
  await paul.signIn("paul", paulPassword);
});

afterEach(discardDrafts);

async function published(): Promise<Definitions> {
  const answer = await definitions();
  if (!answer.ok) throw new Error(answer.error.message);
  return answer.value;
}

async function serverDraft(): Promise<DefinitionsDraft> {
  const answer = await getDefinitionsDraft();
  if (!answer.ok || !answer.value) throw new Error("no draft");
  return answer.value;
}

// Save a draft as the operator, through the API.
async function draftWith(edit: (definitions: Definitions) => void) {
  const opened = await openDraft();
  if (!opened.ok) throw new Error(opened.error.message);
  const contents = structuredClone(opened.value.definitions);
  edit(contents);
  const saved = await saveDraft(
    opened.value.id,
    contents,
    opened.value.etag,
  );
  if (!saved.ok) throw new Error(saved.error.message);
  return saved.value;
}

// Publish the original definitions again when a test changed them.
async function republish(original: Definitions) {
  if (sameDefinition(await published(), original)) return;
  const draft = await draftWith((contents) => {
    contents.workflows = structuredClone(original.workflows);
    contents.triggers = structuredClone(original.triggers);
  });
  const done = await publishDraft(draft);
  if (!done.ok) throw new Error(done.error.message);
}

// The tab comes back into view: the page reads the draft again.
async function lookAgain() {
  await act(async () => {
    document.dispatchEvent(new Event("visibilitychange"));
  });
}

// The Definitions section's actions and notices.
function bar() {
  return within(document.body);
}

function field(name: string): HTMLInputElement {
  return screen.getByRole("textbox", { name }) as HTMLInputElement;
}

async function editReview() {
  await renderInDraft("/workflows?workflow=review");
  return (await screen.findByRole("textbox", {
    name: "Time",
  })) as HTMLInputElement;
}

function statusWith(text: string | RegExp) {
  return screen.findByText(text, {
    selector: '[role="status"], [role="status"] *',
  });
}

test("a save merges the changes another editor saved meanwhile", async () => {
  const time = await editReview();
  fireEvent.change(time, { target: { value: "44m" } });
  const theirs = await paul.save((contents) => {
    contents.workflows.review.priority = 7;
  });
  fireEvent.click(screen.getByRole("button", { name: "Save to draft" }));
  await statusWith(
    `Merged with changes by paul (${formatMoment(theirs.savedAt!)}). Draft saved on the server. Published definitions are unchanged.`,
  );
  const draft = await serverDraft();
  expect(draft.definitions.workflows.review.timeout).toBe("44m0s");
  expect(draft.definitions.workflows.review.priority).toBe(7);
  expect(draft.revision, "saved over paul's revision").toBe(
    theirs.revision + 1,
  );
  expect(field("Priority").value, "the form shows paul's change").toBe("7");
  expect(screen.queryByText("Unsaved changes")).toBeNull();
});

test("choosing Keep mine saves the local timeout after a conflict", async () => {
  const time = await editReview();
  fireEvent.change(time, { target: { value: "45m" } });
  const theirs = await paul.save((contents) => {
    contents.workflows.review.timeout = "50m";
  });
  fireEvent.click(screen.getByRole("button", { name: "Save to draft" }));
  const panel = within(
    await screen.findByRole("dialog", { name: "Resolve a conflict" }),
  );
  const conflict = within(
    panel.getByRole("group", { name: "workflow review › timeout" }),
  );
  expect(conflict.getByText("45m")).toBeDefined();
  expect(conflict.getByText("50m0s")).toBeDefined();
  expect(
    conflict.getByText(
      `Their value · paul, ${formatMoment(theirs.savedAt!)}`,
    ),
  ).toBeDefined();
  expect(
    (
      panel.getByRole("button", {
        name: "Save to draft",
      }) as HTMLButtonElement
    ).disabled,
    "each conflict needs a choice",
  ).toBe(true);
  fireEvent.click(conflict.getByRole("radio", { name: "Keep mine" }));
  fireEvent.click(panel.getByRole("button", { name: "Save to draft" }));
  await statusWith(/^Draft saved on the server/);
  expect((await serverDraft()).definitions.workflows.review.timeout).toBe(
    "45m0s",
  );
  expect(field("Time").value, "the form shows what is stored").toBe(
    "45m0s",
  );
  expect(
    screen.queryByRole("dialog", { name: "Resolve a conflict" }),
  ).toBeNull();
});

test("choosing Take theirs saves the remote timeout and keeps other local edits", async () => {
  const time = await editReview();
  fireEvent.change(time, { target: { value: "46m" } });
  fireEvent.change(field("Priority"), { target: { value: "2" } });
  await paul.save((contents) => {
    contents.workflows.review.timeout = "51m";
  });
  fireEvent.click(screen.getByRole("button", { name: "Save to draft" }));
  const panel = within(
    await screen.findByRole("dialog", { name: "Resolve a conflict" }),
  );
  fireEvent.click(panel.getByRole("radio", { name: "Take theirs" }));
  fireEvent.click(panel.getByRole("button", { name: "Save to draft" }));
  await statusWith(/^Draft saved on the server/);
  const draft = await serverDraft();
  expect(draft.definitions.workflows.review.timeout).toBe("51m0s");
  expect(
    draft.definitions.workflows.review.priority,
    "my other change stays",
  ).toBe(2);
  expect(field("Time").value).toBe("51m0s");
});

test("local edits stay on the page when another editor publishes the draft", async () => {
  const original = await published();
  try {
    await draftWith((contents) => {
      contents.workflows.release.timeout = "2h0m0s";
    });
    const time = await editReview();
    fireEvent.change(time, { target: { value: "47m" } });
    await paul.save((contents) => {
      contents.workflows.ingest.priority = 4;
    });
    await paul.publish();
    fireEvent.click(screen.getByRole("button", { name: "Save to draft" }));
    await screen.findByText(
      "This draft no longer exists: copy your edits before leaving.",
    );
    const after = await published();
    expect(
      after.workflows.release.timeout,
      "paul published the draft",
    ).toBe("2h0m0s");
    expect(after.workflows.ingest.priority).toBe(4);
    expect(
      after.workflows.review.timeout,
      "my edit was neither saved nor published",
    ).toBe(original.workflows.review.timeout);
    expect(field("Time").value, "my edit stays on the page").toBe("47m");
  } finally {
    await republish(original);
  }
});

test("local edits stay on the page when another editor deletes the draft", async () => {
  await draftWith((contents) => {
    contents.workflows.release.timeout = "3h0m0s";
  });
  const time = await editReview();
  fireEvent.change(time, { target: { value: "48m" } });
  await paul.discard();
  fireEvent.click(screen.getByRole("button", { name: "Save to draft" }));
  await screen.findByText(
    "This draft no longer exists: copy your edits before leaving.",
  );
  const remaining = await getDefinitionsDraft();
  expect(
    remaining.ok && remaining.value,
    "saving does not create a replacement draft",
  ).toBe(undefined);
  expect(field("Time").value, "my edit stays on the page").toBe("48m");
});

async function deleteDraft() {
  fireEvent.click(await screen.findByRole("button", { name: "More actions" }));
  fireEvent.click(
    await screen.findByRole("menuitem", { name: "Delete the draft" }),
  );
  const dialog = await screen.findByRole("dialog", { name: /^Delete the draft/ });
  fireEvent.click(
    within(dialog).getByRole("button", { name: "Delete the draft" }),
  );
}

test("a draft can be deleted after uploading a file to it", async () => {
  await renderInDraft("/definition-assets");
  fireEvent.change(await screen.findByLabelText("Files…"), {
    target: { files: [new File(["content"], "notes.md")] },
  });
  await screen.findByText("1 file uploaded.");
  await deleteDraft();
  await screen.findByText("Draft deleted. Published versions are unchanged.");
});

test("a draft can be updated to the current version after uploading a file to it", async () => {
  const mine = await createDraft();
  const theirs = await createDraft();
  if (!mine.ok || !theirs.ok) throw new Error("no draft");
  const contents = structuredClone(theirs.value.definitions);
  contents.workflows.review.priority = 9;
  const saved = await saveDraft(theirs.value.id, contents, theirs.value.etag);
  if (!saved.ok) throw new Error(saved.error.message);
  expect((await publishDraft(saved.value)).ok).toBe(true);
  // Publishing deleted their draft: the page opens the other one.
  expect(await renderInDraft("/definition-assets")).toBe(mine.value.id);
  fireEvent.change(await screen.findByLabelText("Files…"), {
    target: { files: [new File(["content"], "notes.md")] },
  });
  await screen.findByText("1 file uploaded.");
  fireEvent.click(
    await screen.findByRole("button", { name: /^Update from v/ }),
  );
  await waitFor(async () =>
    expect((await serverDraft()).definitions.workflows.review.priority).toBe(9),
  );
});

test("a file another editor uploads keeps the draft once; deleting again works", async () => {
  const id = await renderInDraft("/definition-assets");
  await screen.findByLabelText("Files…");
  const uploaded = await importFile(
    draftAssets(id),
    "theirs.md",
    new File(["content"], "theirs.md"),
  );
  expect(uploaded.ok).toBe(true);
  await deleteDraft();
  await screen.findAllByText(/The draft changed/);
  expect((await serverDraft()).id).toBe(id);
  await deleteDraft();
  await screen.findByText("Draft deleted. Published versions are unchanged.");
});

test("without local edits, the page shows what another editor saved and says so", async () => {
  await renderInDraft("/workflows");
  const card = await screen.findByRole("button", {
    name: "Open workflow review",
  });
  expect(card.textContent).not.toContain("Reviewed by paul");
  const theirs = await paul.save((contents) => {
    contents.workflows.review.description = "Reviewed by paul";
  });
  await lookAgain();
  await statusWith(`paul changed review ${formatWhen(theirs.savedAt!)}.`);
  await waitFor(() =>
    expect(
      screen.getByRole("button", { name: "Open workflow review" })
        .textContent,
    ).toContain("Reviewed by paul"),
  );
  expect(
    within(
      screen.getByRole("button", { name: "Open workflow review" }),
    ).getByText("Modified"),
  ).toBeDefined();
});

test("local edits merge in the background; a conflict shows in the bar", async () => {
  const time = await editReview();
  fireEvent.change(time, { target: { value: "52m" } });
  const first = await paul.save((contents) => {
    contents.workflows.review.priority = 5;
  });
  await lookAgain();
  await statusWith(
    `Merged with changes by paul (${formatMoment(first.savedAt!)}).`,
  );
  expect(field("Priority").value).toBe("5");
  expect(field("Time").value, "my edit stays").toBe("52m");
  expect(screen.getByText("Unsaved changes")).toBeDefined();

  await paul.save((contents) => {
    contents.workflows.review.timeout = "53m";
  });
  await lookAgain();
  const resolve = await bar().findByRole("button", { name: "Resolve" });
  expect(
    bar().getByText(
      /Your edits and those of paul .* change the same field differently\./,
    ),
  ).toBeDefined();
  expect(field("Time").value, "a conflict keeps my value").toBe("52m");
  fireEvent.click(resolve);
  const panel = within(
    await screen.findByRole("dialog", { name: "Resolve a conflict" }),
  );
  expect(panel.getByText("53m0s")).toBeDefined();
  fireEvent.click(panel.getByRole("radio", { name: "Keep mine" }));
  fireEvent.click(panel.getByRole("button", { name: "Save to draft" }));
  await statusWith(/^Draft saved on the server/);
  const draft = await serverDraft();
  expect(draft.definitions.workflows.review.timeout).toBe("52m0s");
  expect(draft.definitions.workflows.review.priority).toBe(5);
});

test("an update waits while a field has the focus", async () => {
  const time = await editReview();
  const shown = time.value;
  act(() => time.focus());
  await paul.save((contents) => {
    contents.workflows.review.timeout = "54m";
  });
  await lookAgain();
  await new Promise((resolve) => setTimeout(resolve, 300));
  expect(time.value, "nothing changes under the cursor").toBe(shown);
  act(() => time.blur());
  await waitFor(() => expect(field("Time").value).toBe("54m0s"));
});

test("the other editors working on the draft show in the bar, on the card and on the workflow", async () => {
  const opened = await openDraft();
  if (!opened.ok) throw new Error(opened.error.message);
  await paul.signal("paul-tab-1", "workflow:review");
  await paul.signal("paul-tab-2", "triggers");
  await renderInDraft("/workflows");
  const card = await screen.findByRole("button", {
    name: "Open workflow review",
  });
  await waitFor(() =>
    expect(
      within(card).getByText("paul is also editing this workflow"),
    ).toBeDefined(),
  );
  expect(
    within(
      screen.getByRole("button", { name: "Open workflow release" }),
    ).queryByText(/also editing/),
  ).toBeNull();
  expect(
    bar().getByRole("img", {
      name: "Also on the draft: paul (review, Triggers)",
    }),
  ).toBeDefined();
  fireEvent.click(card);
  await screen.findByRole("tab", { name: "Diagram" });
  expect(
    within(document.querySelector<HTMLElement>(".wl-head")!).getByText(
      "paul is also editing this workflow",
    ),
  ).toBeDefined();
});

test("the publication confirmation says who changed the draft since, and a later change is refused with its author", async () => {
  const original = await published();
  try {
    await draftWith((contents) => {
      contents.workflows.review.timeout = "55m";
    });
    await renderInDraft("/workflows");
    await screen.findByRole("button", { name: "Open workflow review" });
    const theirs = await paul.save((contents) => {
      contents.workflows.release.timeout = "4h0m0s";
    });
    fireEvent.click(bar().getByRole("button", { name: "Publish draft" }));
    const dialog = within(
      await screen.findByRole("dialog", { name: "Publish the draft?" }),
    );
    await dialog.findByText(
      `Changed by paul ${formatWhen(theirs.savedAt!)} since you last loaded it.`,
    );
    expect(
      dialog.getByRole("list", { name: "Workflows modified" }).textContent,
      "the list is what will be published",
    ).toBe("releasereview");

    const later = await paul.save((contents) => {
      contents.workflows.ingest.timeout = "5m0s";
    });
    fireEvent.click(dialog.getByRole("button", { name: "Publish draft" }));
    const refusal = await dialog.findByRole("alert");
    expect(refusal.textContent).toContain(
      `Changed by paul ${formatWhen(later.savedAt!)} since you last loaded it.`,
    );
    expect(
      (await published()).workflows.review.timeout,
      "nothing published",
    ).toBe(original.workflows.review.timeout);
    fireEvent.click(
      within(refusal).getByRole("button", { name: "Reload" }),
    );
    await waitFor(() =>
      expect(
        dialog.getByRole("list", { name: "Workflows modified" })
          .textContent,
      ).toBe("ingestreleasereview"),
    );
    fireEvent.click(dialog.getByRole("button", { name: "Publish draft" }));
    await screen.findByText("Draft published.");
    expect((await published()).workflows.ingest.timeout).toBe("5m0s");
  } finally {
    await republish(original);
  }
});

test("a deletion merges with other changes, and is refused with their author when the workflow changed", async () => {
  await renderInDraft("/workflows");
  await screen.findByRole("button", { name: "Open workflow release" });
  await paul.save((contents) => {
    contents.workflows.ingest.priority = 3;
  });
  const remove = async (id: string) => {
    fireEvent.click(
      screen.getByRole("button", { name: `Actions for workflow ${id}` }),
    );
    fireEvent.click(
      await screen.findByRole("menuitem", { name: "Delete" }),
    );
    const confirmation = await screen.findByRole("dialog", {
      name: `Delete workflow ${id}?`,
    });
    fireEvent.click(
      within(confirmation).getByRole("button", { name: "Delete" }),
    );
  };
  await remove("release");
  await screen.findByText(
    /^Merged with changes by paul \(.+\)\. release will be deleted at the next publication of the draft\.$/,
  );
  let draft = await serverDraft();
  expect(draft.definitions.workflows.release).toBeUndefined();
  expect(draft.definitions.workflows.ingest.priority).toBe(3);

  const theirs = await paul.save((contents) => {
    contents.workflows.review.priority = 4;
  });
  await remove("review");
  expect((await screen.findByRole("alert")).textContent).toBe(
    `paul changed review ${formatWhen(theirs.savedAt!)}. Nothing was changed: the page now shows that version.`,
  );
  draft = await serverDraft();
  expect(
    draft.definitions.workflows.review.priority,
    "their change stays",
  ).toBe(4);
});

test("the Triggers page merges its edits with another editor's", async () => {
  await draftWith((contents) => {
    contents.variables = { channel: "stable" };
    contents.prompts = { rules: "Keep the project instructions" };
    contents.context = { prompt: "rules" };
  });
  await renderInDraft("/hook-triggers");
  fireEvent.click(await screen.findByRole("button", { name: /^forge / }));
  fireEvent.change(screen.getByLabelText("Path"), {
    target: { value: "/api/v1/hooks/forge-mine" },
  });
  const theirs = await paul.save((contents) => {
    contents.triggers.forge.triggers.opened.event = "opened-by-paul";
  });
  fireEvent.click(screen.getByRole("button", { name: "Save to draft" }));
  await statusWith(
    `Merged with changes by paul (${formatMoment(theirs.savedAt!)}). Draft saved.`,
  );
  const draft = await serverDraft();
  expect(draft.definitions.variables).toEqual({ channel: "stable" });
  expect(draft.definitions.prompts).toEqual({
    rules: "Keep the project instructions",
  });
  expect(draft.definitions.context).toEqual({ prompt: "rules" });
  expect(draft.definitions.triggers.forge.path).toBe(
    "/api/v1/hooks/forge-mine",
  );
  expect(draft.definitions.triggers.forge.triggers.opened.event).toBe(
    "opened-by-paul",
  );
  expect(
    (screen.getAllByLabelText("Event name")[0] as HTMLInputElement).value,
    "the form shows their change",
  ).toBe("opened-by-paul");
});

test("variable edits preserve another editor's changes after a refresh", async () => {
  await draftWith((contents) => {
    contents.variables = { branch: "main", region: "eu" };
  });
  await renderInDraft("/definition-variables");
  const input = await screen.findByRole("textbox", {
    name: "Value of variable 1",
  });
  fireEvent.change(input, { target: { value: "release" } });
  await paul.save((contents) => {
    contents.variables!.region = "us";
  });
  await lookAgain();
  fireEvent.click(screen.getByRole("button", { name: "Save to draft" }));
  await waitFor(async () => {
    expect((await serverDraft()).definitions.variables).toEqual({
      branch: "release",
      region: "us",
    });
  });
});

test("experiment edits preserve the other arms another editor changed", async () => {
  await draftWith((contents) => {
    contents.experiments = { depth: { long: 20, short: 80 } };
    contents.variables = {
      model: {
        experiment: "depth",
        arms: { long: "large", short: "small" },
      },
    };
  });
  await renderInDraft("/definition-variables");
  fireEvent.change(
    await screen.findByRole("textbox", { name: "Weight of arm long of depth" }),
    { target: { value: "50" } },
  );
  await paul.save((contents) => {
    contents.experiments!.depth.short = 50;
    contents.variables!.model = {
      experiment: "depth",
      arms: { long: "larger", short: "small" },
    };
  });
  await lookAgain();
  fireEvent.click(screen.getByRole("button", { name: "Save to draft" }));
  await waitFor(async () => {
    const { definitions: saved } = await serverDraft();
    expect(saved.experiments).toEqual({ depth: { long: 50, short: 50 } });
    expect(saved.variables).toEqual({
      model: {
        experiment: "depth",
        arms: { long: "larger", short: "small" },
      },
    });
  });
});

test("choosing Keep mine saves the local value of a conflicting variable", async () => {
  await draftWith((contents) => {
    contents.variables = { branch: "main" };
  });
  await renderInDraft("/definition-variables");
  const input = await screen.findByRole("textbox", {
    name: "Value of variable 1",
  });
  fireEvent.change(input, { target: { value: "release" } });
  const theirs = await paul.save((contents) => {
    contents.variables!.branch = "hotfix";
  });
  await lookAgain();
  fireEvent.click(screen.getByRole("button", { name: "Save to draft" }));
  const panel = within(
    await screen.findByRole("dialog", { name: "Resolve a conflict" }),
  );
  const conflict = within(
    panel.getByRole("group", { name: "variable branch" }),
  );
  expect(conflict.getByText("release")).toBeDefined();
  expect(conflict.getByText("hotfix")).toBeDefined();
  expect(
    conflict.getByText(`Their value · paul, ${formatMoment(theirs.savedAt!)}`),
  ).toBeDefined();
  expect((await serverDraft()).definitions.variables).toEqual({
    branch: "hotfix",
  });
  fireEvent.click(conflict.getByRole("radio", { name: "Keep mine" }));
  fireEvent.click(panel.getByRole("button", { name: "Save to draft" }));
  await waitFor(async () => {
    expect((await serverDraft()).definitions.variables).toEqual({
      branch: "release",
    });
  });
  expect(
    screen.queryByRole("dialog", { name: "Resolve a conflict" }),
  ).toBeNull();
});

test("project prompt edits preserve concurrent context changes", async () => {
  await draftWith((contents) => {
    contents.prompts = { rules: "Original rules" };
    contents.context = { prompt: "rules" };
  });
  await renderInDraft("/definition-prompts");
  fireEvent.click(await screen.findByRole("button", { name: "YAML" }));
  const input = await screen.findByRole("textbox", {
    name: "YAML of the project prompts",
  });
  fireEvent.change(input, {
    target: {
      value:
        "type: project\nprompts:\n  rules: New rules\ncontext: {prompt: rules}\n",
    },
  });
  await paul.save((contents) => {
    contents.context = "Other context";
  });
  await lookAgain();
  fireEvent.click(screen.getByRole("button", { name: "Save to draft" }));
  await waitFor(async () => {
    const definitions = (await serverDraft()).definitions;
    expect(definitions.prompts).toEqual({ rules: "New rules" });
    expect(definitions.context).toBe("Other context");
  });
});

test("refreshing a deletion dialog never authorizes deleting a newer workflow", async () => {
  const id = await renderInDraft("/workflows");
  fireEvent.click(await screen.findByRole("button", { name: "Actions for workflow release" }));
  fireEvent.click(await screen.findByRole("menuitem", { name: "Delete" }));
  const dialog = await screen.findByRole("dialog", { name: "Delete workflow release?" });
  const changed = await paul.save((contents) => {
    contents.workflows.release.priority = 12;
  });
  const { queryClient } = await import("../shell/queries");
  await act(async () => {
    queryClient.setQueryData(["draft", id], { ok: true, value: changed });
    await new Promise((resolve) => setTimeout(resolve, 0));
  });
  fireEvent.click(within(dialog).getByRole("button", { name: "Delete" }));
  await waitFor(() => expect(dialog.hasAttribute("open")).toBe(false));
  expect((await serverDraft()).definitions.workflows.release?.priority).toBe(12);
});

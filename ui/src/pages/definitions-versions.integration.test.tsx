import {
  discardDrafts,
  getDefinitionsDraft,
  openDraft,
  renderInDraft,
} from "../testing/drafts";
import {
  definitions,
  definitionsVersion,
  definitionsVersions,
  publishDraft,
  run as readRun,
  saveDraft,
} from "../api/api";
import type { Definitions } from "../api/api";
import { afterEach, expect, test } from "vitest";
import {
  cleanup,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { renderPage } from "../testing/render";
import { findRunId } from "../testing/live";
import { sameDefinition } from "./definitions-draft";

afterEach(discardDrafts);

async function published(): Promise<Definitions> {
  const answer = await definitions();
  if (!answer.ok) throw new Error(answer.error.message);
  return answer.value;
}

async function latest(): Promise<number> {
  const page = await definitionsVersions({ limit: 1 });
  if (!page.ok) throw new Error(page.error.message);
  return page.value.items[0].version;
}

// Save a draft built from the current one.
async function draftWith(edit: (definitions: Definitions) => void) {
  const opened = await openDraft();
  if (!opened.ok) throw new Error(opened.error.message);
  const content = structuredClone(opened.value.definitions);
  edit(content);
  const saved = await saveDraft(opened.value.id, content, opened.value.etag);
  if (!saved.ok) throw new Error(saved.error.message);
  return saved.value;
}

// Publish the draft changed by edit and return the new version number.
async function publishWith(
  edit: (definitions: Definitions) => void,
  metadata: Record<string, string> = {},
): Promise<number> {
  const saved = await draftWith(edit);
  const done = await publishDraft(saved.id, saved.etag, metadata);
  if (!done.ok) throw new Error(done.error.message);
  return latest();
}

// Publish the original definitions again when a test changed them.
async function republish(original: Definitions) {
  if (sameDefinition(await published(), original)) return;
  await publishWith((content) => {
    content.workflows = structuredClone(original.workflows);
    content.triggers = structuredClone(original.triggers);
  });
}

// The selector of drafts and versions, in the trail.
async function selector(): Promise<HTMLElement> {
  return within(
    await screen.findByRole("navigation", { name: "Breadcrumb" }),
  ).findByRole("button", { name: /^Definitions shown/ });
}

function shownVersion(): string {
  return within(screen.getByRole("navigation", { name: "Breadcrumb" }))
    .getByRole("button", { name: /^Definitions shown/ })
    .textContent!;
}

// A version's entry, whose label starts with its number.
const versionEntry = (version: number) => new RegExp(`^v${version},`);

function lines(type: "add" | "remove"): string[] {
  return [...document.querySelectorAll(`.dc-line--${type} .dc-text`)].map(
    (line) => line.textContent!.trim(),
  );
}

test("a published version opens read-only, and Info shows its author, date and metadata", async () => {
  const original = await published();
  try {
    const earlier = await publishWith(
      (content) => {
        content.workflows.review.timeout = "31m0s";
      },
      { ticket: "UI-31", "git.commit": "abc123" },
    );
    const current = await publishWith((content) => {
      content.workflows.review.timeout = "32m0s";
    });
    await draftWith((content) => {
      content.workflows.review.timeout = "33m0s";
    });
    renderPage("/workflows");
    await screen.findByRole("button", { name: "Open workflow review" });
    fireEvent.click(await selector());
    const menu = within(
      await screen.findByRole("dialog", { name: "Drafts and versions" }),
    );
    const [first] = menu.getAllByRole("button");
    expect(first.textContent, "the drafts come first, by name").toMatch(
      /^Draft of operator/,
    );
    await waitFor(() =>
      expect(
        menu.getAllByRole("button", { name: /^v\d+,/ })[0].getAttribute(
          "aria-label",
        ),
      ).toMatch(new RegExp(`^v${current}, current, `)),
    );
    fireEvent.click(menu.getByRole("button", { name: versionEntry(earlier) }));

    await waitFor(() => expect(shownVersion()).toBe(`v${earlier}`));
    expect(screen.queryByRole("button", { name: "New workflow" })).toBeNull();
    expect(
      screen.queryByRole("button", { name: "Actions for workflow review" }),
    ).toBeNull();
    expect(
      screen.queryByRole("button", { name: "Publish draft" }),
      "a published version has nothing to publish",
    ).toBeNull();
    expect(
      screen.getAllByRole("button", { name: "Edit in a draft" }).length,
    ).toBeGreaterThan(0);

    fireEvent.click(
      await screen.findByRole("button", { name: "Open workflow review" }),
    );
    const time = (await screen.findByRole("textbox", {
      name: "Time",
    })) as HTMLInputElement;
    expect(time.value).toBe("31m0s");
    expect(time.closest("fieldset")?.disabled).toBe(true);
    expect(screen.queryByRole("button", { name: "Save to draft" })).toBeNull();

    fireEvent.click(
      within(screen.getByRole("navigation", { name: "Breadcrumb" })).getByRole(
        "button",
        { name: "Workflows" },
      ),
    );
    fireEvent.click(await screen.findByRole("link", { name: "Info" }));
    const info = within(
      await screen.findByRole("region", {
        name: "Info about the definitions shown",
      }),
    );
    await info.findByText(`v${earlier}`);
    expect(info.getByText("operator")).toBeDefined();
    expect(info.getByText("UI-31")).toBeDefined();
    expect(info.getByText("abc123")).toBeDefined();
  } finally {
    await republish(original);
  }
});

test("the comparison shows the YAML lines between the sides chosen, kept in the address", async () => {
  const original = await published();
  try {
    const added = await publishWith((content) => {
      content.workflows["versioned-scratch"] = structuredClone(
        content.workflows.release,
      );
      delete content.workflows["versioned-scratch"].triggers;
    });
    const removed = await publishWith((content) => {
      delete content.workflows["versioned-scratch"];
      content.workflows.review.timeout = "34m0s";
    });
    await draftWith((content) => {
      content.workflows.review.timeout = "35m0s";
    });

    await renderInDraft("/workflows?workflow=review");
    await screen.findByRole("tab", { name: "Diagram" });
    fireEvent.click(screen.getByRole("button", { name: "Compare" }));
    const against = await screen.findByRole("combobox", {
      name: "Compared with",
    });
    expect(
      screen.getByRole("combobox", { name: "Definitions compared" })
        .textContent,
      "a draft is compared with the version it started from",
    ).toBe("Draft of operator");
    await waitFor(() =>
      expect(against.textContent).toBe(`v${removed} · current`),
    );
    await waitFor(() => expect(lines("remove")).toEqual(["timeout: 34m0s"]));
    expect(lines("add")).toEqual(["timeout: 35m0s"]);
    expect(
      screen.getAllByRole("button", { name: /^Show \d+ unchanged lines$/ })
        .length,
      "the long unchanged part of the workflow is folded",
    ).toBeGreaterThan(0);
    cleanup();

    renderPage(`/workflows?changes=true&compare=v${removed}&against=v${added}`);
    const workflows = within(
      await screen.findByRole("region", { name: "Workflows" }),
    );
    const deleted = workflows.getByRole("button", {
      name: /^versioned-scratch/,
    });
    expect(within(deleted).getByText("Deleted")).toBeDefined();
    expect(
      within(workflows.getByRole("button", { name: /^review/ })).getByText(
        "Modified",
      ),
    ).toBeDefined();
    expect(lines("add")).toEqual(["timeout: 34m0s"]);
    expect(lines("remove")).toContain("id: versioned-scratch");
    cleanup();

    renderPage(`/workflows?version=${added}&changes=true`);
    expect(
      within(
        await screen.findByRole("button", { name: /^versioned-scratch/ }),
      ).getByText("New"),
      "a version is compared with the one before it",
    ).toBeDefined();
    expect(lines("remove"), "an added workflow only adds lines").toEqual([]);
    expect(lines("add")).toContain("id: versioned-scratch");

    fireEvent.click(screen.getByRole("button", { name: "Back" }));
    expect(
      await screen.findByRole("button", { name: "Open workflow review" }),
      "back on the list, in the version chosen",
    ).toBeDefined();
    expect(shownVersion()).toBe(`v${added}`);
  } finally {
    await republish(original);
  }
});

test("the first version adds every definition", async () => {
  renderPage("/workflows?version=1&changes=true");
  const against = await screen.findByRole("combobox", {
    name: "Compared with",
  });
  expect(against.textContent).toBe("Nothing: every definition is added");
  await waitFor(() => expect(lines("add")).toContain("id: review"));
  expect(lines("remove")).toEqual([]);
});

test("a draft can start from an earlier version, and publishing it as it is brings that version back", async () => {
  const original = await published();
  try {
    const earlier = await publishWith((content) => {
      content.workflows.review.timeout = "36m0s";
    });
    await publishWith((content) => {
      content.workflows.review.timeout = "37m0s";
    });
    renderPage(`/workflows?workflow=review&version=${earlier}`);
    const create = await screen.findByRole("button", { name: "New" });
    await waitFor(() => expect(create).toHaveProperty("disabled", false));
    fireEvent.click(create);
    const dialog = within(
      await screen.findByRole("dialog", { name: "New draft" }),
    );
    expect(
      dialog.getByRole("combobox", { name: "Starting point" }).textContent,
      "the version shown is the starting point",
    ).toBe(`v${earlier}`);
    fireEvent.change(dialog.getByRole("textbox", { name: "Name" }), {
      target: { value: "Rollback" },
    });
    fireEvent.click(dialog.getByRole("button", { name: "Create the draft" }));
    await waitFor(() => expect(shownVersion()).toBe("Rollback"));
    const time = (await screen.findByRole("textbox", {
      name: "Time",
    })) as HTMLInputElement;
    expect(time.value).toBe("36m0s");
    expect(time.closest("fieldset")?.disabled).toBe(false);
    expect((await published()).workflows.review.timeout).toBe("37m0s");

    fireEvent.click(screen.getByRole("button", { name: "Publish draft" }));
    const confirmation = within(
      await screen.findByRole("dialog", { name: "Publish the draft?" }),
    );
    const publish = (await confirmation.findByRole("button", {
      name: "Publish draft",
    })) as HTMLButtonElement;
    expect(publish.disabled, "a draft behind asks for a choice").toBe(true);
    fireEvent.click(
      confirmation.getByRole("checkbox", { name: /^Publish as it is/ }),
    );
    fireEvent.click(publish);
    await screen.findByText("Draft published.");
    expect((await published()).workflows.review.timeout).toBe("36m0s");
  } finally {
    await republish(original);
  }
});

test("publication metadata is checked before sending and recorded with the version", async () => {
  const original = await published();
  const before = await latest();
  try {
    await draftWith((content) => {
      content.workflows.review.timeout = "42m0s";
    });
    await renderInDraft("/workflows");
    fireEvent.click(
      await screen.findByRole("button", { name: "Publish draft" }),
    );
    const dialog = within(
      await screen.findByRole("dialog", { name: "Publish the draft?" }),
    );
    fireEvent.click(
      await dialog.findByRole("button", { name: "Add metadata" }),
    );
    fireEvent.click(dialog.getByRole("button", { name: "Add metadata" }));
    fireEvent.change(dialog.getByLabelText("Metadata 1 key"), {
      target: { value: "Ticket ID" },
    });
    fireEvent.change(dialog.getByLabelText("Metadata 1 value"), {
      target: { value: "FAC-9" },
    });
    fireEvent.change(dialog.getByLabelText("Metadata 2 key"), {
      target: { value: "reason" },
    });
    fireEvent.click(dialog.getByRole("button", { name: "Publish draft" }));
    expect(dialog.getByRole("alert").textContent).toBe(
      "Correct the metadata before publishing.",
    );
    expect(dialog.getByText(/^Key 1: Use 1 to 64 characters/)).toBeDefined();
    expect(dialog.getByText("Value 2: Enter a value.")).toBeDefined();
    expect(await latest(), "nothing was published").toBe(before);
    expect((await getDefinitionsDraft()).ok).toBe(true);

    fireEvent.change(dialog.getByLabelText("Metadata 1 key"), {
      target: { value: "ticket" },
    });
    fireEvent.change(dialog.getByLabelText("Metadata 2 value"), {
      target: { value: "Longer review window" },
    });
    expect(
      dialog.queryByRole("alert"),
      "corrected fields clear their messages",
    ).toBeNull();
    fireEvent.click(dialog.getByRole("button", { name: "Publish draft" }));
    await screen.findByText("Draft published.");

    const version = await latest();
    expect(version).toBe(before + 1);
    const recorded = await definitionsVersion(version);
    expect(recorded.ok && recorded.value.metadata).toEqual({
      ticket: "FAC-9",
      reason: "Longer review window",
    });
    expect(recorded.ok && recorded.value.workflows.review.timeout).toBe(
      "42m0s",
    );
    fireEvent.click(screen.getByRole("link", { name: "Info" }));
    expect(await screen.findByText("FAC-9")).toBeDefined();
    expect(screen.getByText("Longer review window")).toBeDefined();
  } finally {
    await republish(original);
  }
});

test("a run links to the definitions version its workflow came from", async () => {
  const id = await findRunId("change", "1841");
  const answer = await readRun(id);
  if (!answer.ok) throw new Error(answer.error.message);
  const version = answer.value.definitionsVersion;
  expect(version, "runs record their definitions version").toBeDefined();
  renderPage(`/runs/${id}`);
  const link = await screen.findByRole("link", { name: `Version ${version}` });
  expect(link.getAttribute("href")).toBe(
    `/workflows?workflow=${answer.value.workflow.id}&version=${version}`,
  );
  fireEvent.click(link);
  await screen.findByRole("tab", { name: "Diagram" });
  await waitFor(() =>
    expect(shownVersion()).toMatch(new RegExp(`^v${version}`)),
  );
  expect(
    screen.getByRole("heading", { level: 2, name: answer.value.workflow.id }),
  ).toBeDefined();
});

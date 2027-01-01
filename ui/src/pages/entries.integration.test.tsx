import { expect, test, vi } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import {
  changeSettings,
  createBinding,
  settings,
  signIn,
  signOut,
  writeAccount,
} from "../api/api";
import {
  entryRoute,
  readEntry,
  writeEntry,
  type EntryLocation,
} from "../api/entries";
import { operator, password } from "../testing/live";
import { renderPage } from "../testing/render";

vi.mock("../parts/async-text-diff", async () => {
  const { lineDiff } = await import("../parts/text-diff");
  const { TextDiffView } = await import("../parts/text-diff-view");
  return {
    AsyncTextDiff: ({ before, after }: { before: string; after: string }) => (
      <TextDiffView lines={lineDiff(before, after) ?? []} />
    ),
  };
});

const global: EntryLocation = { collection: "memory" };

async function write(
  location: EntryLocation,
  key: string,
  content: string,
  etag?: string,
) {
  const answer = await writeEntry(
    location,
    key,
    { summary: `Summary of ${key}`, content },
    { etag },
  );
  if (!answer.ok) throw new Error(answer.error.message);
  return answer.value;
}

function path({ element, ...location }: EntryLocation, key: string): string {
  const { to, params } = entryRoute(location, key);
  return `${to.replace("$key", params.key)}${element ? `?element=${encodeURIComponent(element)}` : ""}`;
}

const field = (name: string) =>
  screen.findByRole("textbox", { name }) as Promise<HTMLTextAreaElement>;
const click = (role: string, name: string) =>
  fireEvent.click(screen.getByRole(role, { name }));
const backToList = () =>
  fireEvent.click(screen.getByText("Memories", { selector: "a.ds-button" }));

test("a memory is written, found by its words, excluded and deleted", async () => {
  renderPage("/memories");
  fireEvent.click(await screen.findByRole("link", { name: "New memory" }));
  fireEvent.change(await field("Key"), {
    target: { value: "network/outbound" },
  });
  fireEvent.change(await field("Summary"), {
    target: { value: "How jobs reach the internet" },
  });
  fireEvent.change(await field("Content"), {
    target: { value: "# Outbound\n\nEverything goes through the turnstile." },
  });
  click("button", "Save");
  await screen.findByRole("heading", { name: "Outbound" });

  backToList();
  const filter = await screen.findByRole("combobox", { name: "Filter" });
  fireEvent.change(filter, { target: { value: "turnstile" } });
  fireEvent.submit(filter.closest("form")!);
  const list = await screen.findByRole("region", { name: "Memories" });
  await within(list).findByText(/goes through the turnstile/);
  fireEvent.click(within(list).getByRole("link", { name: "network/outbound" }));

  fireEvent.click(await screen.findByRole("button", { name: "Entry actions" }));
  click("menuitem", "Exclude");
  await screen.findByText(
    "network/outbound is hidden from job contexts and searches.",
  );
  click("button", "History");
  await screen.findByText(/excluded · /);

  const confirm = vi.spyOn(window, "confirm").mockReturnValue(true);
  try {
    click("button", "Entry actions");
    click("menuitem", "Delete");
    await screen.findByRole("region", { name: "Memories" });
  } finally {
    confirm.mockRestore();
  }
  expect((await readEntry(global, "network/outbound")).ok).toBe(false);
});

test("an edit over another person's version shows the difference before it replaces it", async () => {
  const first = await write(global, "editing/conflict", "The first rule.");
  renderPage(path(global, "editing/conflict"));
  fireEvent.click(await screen.findByRole("button", { name: "Edit" }));
  fireEvent.change(await field("Content"), {
    target: { value: "My rule." },
  });
  await write(global, "editing/conflict", "Their rule.", first.etag);
  click("button", "Save");
  const conflict = await screen.findByRole("region", {
    name: "Edit conflict",
  });
  expect(
    within(conflict).getByText("Their rule.").closest(".text-diff__line")
      ?.className,
  ).toContain("remove");
  expect(
    screen.getByRole("button", { name: "Save" }).hasAttribute("disabled"),
  ).toBe(true);
  expect((await field("Content")).value).toBe("My rule.");
  click("button", "Replace revision 2");
  click("button", "Save");
  await screen.findByRole("region", { name: "Content" });
  const saved = await readEntry(global, "editing/conflict");
  expect(saved.ok && saved.value).toMatchObject({
    content: "My rule.",
    revision: 3,
  });
});

test("an element's memory is compared with the global one that changed since", async () => {
  const element = "ticket/stale-1";
  const own: EntryLocation = { collection: "memory", element };
  const first = await write(global, "review/checks", "Run the linter.");
  await write(own, "review/checks", "Run the linter twice.");
  await write(global, "review/checks", "Run the formatter.", first.etag);

  renderPage("/memories?view=elements");
  fireEvent.click(await screen.findByRole("link", { name: element }));
  fireEvent.click(await screen.findByRole("link", { name: "review/checks" }));
  fireEvent.click(
    await screen.findByRole("button", { name: "Compare with global memory" }),
  );
  const theirs = await screen.findByText("Run the formatter.");
  expect(theirs.closest(".text-diff__line")?.className).toContain("remove");

  click("button", "Edit");
  await screen.findByText(`Only the runs of ${element} will see this version.`);
  const difference = await screen.findByRole("region", {
    name: "Difference with global memory",
  });
  await within(difference).findByText("Run the formatter.");
  fireEvent.change(await field("Content"), {
    target: { value: "Run the formatter twice." },
  });
  click("button", "Save");
  await screen.findByRole("region", { name: "Content" });
  const saved = await readEntry(own, "review/checks");
  if (!saved.ok) throw new Error(saved.error.message);
  expect(saved.value.stale).toBeUndefined();
  expect(saved.value.base).toBe(2);
});

test("a viewer reads memory without the actions that change it", async () => {
  await write(global, "viewing/note", "Readable by all.");
  const viewer = { id: "memory-viewer", password: "memory-viewer-password" };
  const { password: secret } = viewer;
  const account = await writeAccount(
    "users",
    viewer.id,
    { password: secret },
    true,
  );
  expect(account.ok).toBe(true);
  expect((await createBinding(viewer.id, [{ role: "viewer" }])).ok).toBe(true);
  // Every file shares the operator's session: signing out would revoke it.
  expect((await signIn(viewer)).ok).toBe(true);
  try {
    renderPage(path(global, "viewing/note"));
    await screen.findByText("Readable by all.");
    expect(screen.queryByRole("button", { name: "Edit" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Entry actions" })).toBeNull();
    backToList();
    await screen.findByRole("link", { name: "viewing/note" });
    expect(screen.queryByRole("link", { name: "New memory" })).toBeNull();
  } finally {
    await signOut();
    expect((await signIn({ id: operator, password })).ok).toBe(true);
  }
});

test("unsaved changes survive a cancelled navigation and are discarded once confirmed", async () => {
  renderPage("/memories/new");
  const content = await field("Content");
  fireEvent.change(content, { target: { value: "Unfinished" } });
  const confirm = vi.spyOn(window, "confirm").mockReturnValue(false);
  try {
    click("button", "Dashboard");
    click("link", "Runs");
    await waitFor(() => expect(confirm).toHaveBeenCalledTimes(1));
    expect(content.value).toBe("Unfinished");
    confirm.mockReturnValue(true);
    click("button", "Cancel");
    await screen.findByRole("link", { name: "New memory" });
    expect(confirm).toHaveBeenCalledTimes(2);
  } finally {
    confirm.mockRestore();
  }
});

test("search settings keep changes made elsewhere in the meantime", async () => {
  const original = await settings();
  if (!original.ok) throw new Error(original.error.message);
  const { indexConcurrency, logMaxRunMiB } = original.value;
  try {
    renderPage("/administration?section=search-index");
    fireEvent.change(await field("Entries indexed at once"), {
      target: { value: String(indexConcurrency + 1) },
    });
    expect((await changeSettings({ logMaxRunMiB: logMaxRunMiB + 1 })).ok).toBe(
      true,
    );
    click("button", "Save search settings");
    await screen.findByText("Search settings updated.");
    const saved = await settings();
    expect(saved.ok && saved.value).toMatchObject({
      ...original.value,
      indexConcurrency: indexConcurrency + 1,
      logMaxRunMiB: logMaxRunMiB + 1,
    });
  } finally {
    await changeSettings({ indexConcurrency, logMaxRunMiB });
  }
});

test("discarding an element draft clears it before creating a global memory", async () => {
  const router = renderPage("/memories/new?element=ticket%2Fone");
  const scope = await screen.findByText(
    "Only the runs of ticket/one will see this version.",
  );
  fireEvent.change(await field("Content"), {
    target: { value: "Only for this ticket" },
  });
  const confirm = vi.spyOn(window, "confirm").mockReturnValue(true);
  try {
    await router.navigate({ to: "/memories/new", search: {} });
    await waitFor(() => expect(scope.isConnected).toBe(false));
    expect(confirm).toHaveBeenCalledOnce();
    expect((await field("Content")).value).toBe("");
  } finally {
    confirm.mockRestore();
  }
});

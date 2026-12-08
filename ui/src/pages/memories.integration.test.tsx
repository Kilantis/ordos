import { queryClient } from "../shell/queries";
import { operator, password } from "../testing/live";
import {
  changeSettings,
  settings,
  signIn,
  signOut,
  writeAccount,
  createBinding,
} from "../api/api";
import { expect, test, vi } from "vitest";
import {
  act,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { renderPage } from "../testing/render";
import {
  memory as readMemory,
  memoryContent,
  putMemory,
} from "../api/memories";
import type { MemoryLocation } from "../api/memories";
import { encodeBase64Url } from "../api/base64url";

const memoryProject: MemoryLocation = { scope: "project" };

function memoryPath(key: string, extra = "") {
  return `/memories/${encodeBase64Url(key)}?scope=project${extra}`;
}

async function memory(key: string, content: string) {
  const answer = await putMemory(memoryProject, key, undefined, {
    content,
    title: key,
    mediaType: "text/markdown",
    language: "en",
  });
  if (!answer.ok) throw new Error(answer.error.code);
  return answer.value;
}

test("memory editing loads more than one page and preserves a conflicting draft", async () => {
  const original = "# Routing\n\n" + "Route through the proxy.\n".repeat(3000);
  const created = await memory("editor-conflict", original);
  const path = memoryPath(created.key);
  renderPage(path);
  fireEvent.click(await screen.findByRole("button", { name: "Edit memory" }));
  const content = await screen.findByRole("textbox", {
    name: "Memory content",
  });
  await waitFor(() =>
    expect((content as HTMLTextAreaElement).value).toBe(original),
  );
  fireEvent.change(content, { target: { value: "My revised routing rule." } });
  const fetch = globalThis.fetch;
  const encodedKey = encodeBase64Url(created.key);
  const unavailable = vi
    .spyOn(globalThis, "fetch")
    .mockImplementation((input, init) =>
      String(input).includes(`/project/memories/${encodedKey}`) &&
      !String(input).includes("/project/memories/" + encodedKey + "/")
        ? Promise.resolve(
            new Response(
              JSON.stringify({
                errorCode: "INDEX_UNAVAILABLE",
                message: "Temporary failure",
              }),
              { status: 503, headers: { "Content-Type": "application/json" } },
            ),
          )
        : fetch(input, init),
    );
  try {
    expect(screen.queryByRole("button", { name: "Refresh" })).toBeNull();
    await act(() =>
      queryClient.invalidateQueries({
        queryKey: ["memory", memoryProject, created.key],
      }),
    );
    await screen.findByText(
      "Vector search is unavailable. Check the search index status.",
    );
    expect(
      (
        screen.getByRole("textbox", {
          name: "Memory content",
        }) as HTMLTextAreaElement
      ).value,
    ).toBe("My revised routing rule.");
  } finally {
    unavailable.mockRestore();
  }
  const concurrent = await putMemory(
    memoryProject,
    created.key,
    created.etag,
    {
      mediaType: "text/markdown",
      content: "Another author changed the rule.",
      title: "Concurrent rule",
    },
  );
  expect(concurrent.ok).toBe(true);
  fireEvent.click(screen.getByRole("button", { name: "Save memory" }));
  await screen.findByText(
    "Your draft is preserved. Compare the current revision before choosing a new base.",
  );
  expect((content as HTMLTextAreaElement).value).toBe(
    "My revised routing rule.",
  );
  expect(
    screen
      .getByRole("button", { name: "Save memory" })
      .hasAttribute("disabled"),
  ).toBe(true);
  fireEvent.click(
    screen.getByRole("button", { name: "Compare current revision" }),
  );
  await screen.findByText("Another author changed the rule.");
  fireEvent.click(
    screen.getByRole("button", { name: /Use revision .* as edit base/ }),
  );
  expect((content as HTMLTextAreaElement).value).toBe(
    "My revised routing rule.",
  );
  fireEvent.click(screen.getByRole("button", { name: "Save memory" }));
  await waitFor(() =>
    expect(
      screen.queryByRole("textbox", { name: "Memory content" }),
    ).toBeNull(),
  );
  const stored = await readMemory(memoryProject, created.key);
  if (!stored.ok) throw new Error(stored.error.code);
  const body = await memoryContent(
    memoryProject,
    created.key,
    stored.value.revision,
  );
  expect(body.ok && body.value.content).toBe("My revised routing rule.");
  expect(stored.value.revision).toBe(created.revision + 2);
});

test("a stale citation requires an explicit switch to the current revision", async () => {
  const created = await memory("stale-citation", "Original statement.");
  const changed = await putMemory(memoryProject, created.key, created.etag, {
    mediaType: "text/plain",
    content: "Current statement.",
  });
  expect(changed.ok).toBe(true);
  renderPage(
    memoryPath(created.key, `&revision=${created.revision}&passage=0.8`),
  );
  await screen.findByText(/This citation refers to revision 1/);
  expect(screen.queryByText("Current statement.")).toBeNull();
  fireEvent.click(
    screen.getByRole("button", { name: "Read current revision" }),
  );
  await screen.findByText("Current statement.");
});

test("memory creation, filtered listing and explicit text search work through the interface", async () => {
  renderPage("/memories/new?scope=project");
  fireEvent.change(await screen.findByLabelText("Memory key"), {
    target: { value: "search-lantern" },
  });
  fireEvent.change(screen.getByLabelText("Title"), {
    target: { value: "Lantern routing" },
  });
  fireEvent.change(screen.getByRole("textbox", { name: "Memory content" }), {
    target: { value: "The lantern proxy accepts outbound connections." },
  });
  fireEvent.click(screen.getByRole("button", { name: "Save memory" }));
  const detail = await screen.findByRole("region", {
    name: "Memory details",
  });
  await within(detail).findByRole("heading", { name: "Lantern routing" });
  expect(within(detail).getByText("Memory")).toBeTruthy();
  fireEvent.click(screen.getAllByRole("link", { name: "Memories" }).at(-1)!);
  fireEvent.change(await screen.findByRole("combobox", { name: "Filter" }), {
    target: { value: "text:lantern" },
  });
  fireEvent.submit(
    screen.getByRole("combobox", { name: "Filter" }).closest("form")!,
  );
  const results = await screen.findByRole("region", { name: "Search results" });
  await waitFor(() =>
    expect(
      within(results).getByRole("link", { name: "Lantern routing" }),
    ).toBeTruthy(),
  );
  fireEvent.click(within(results).getByRole("link", { name: "Read revision" }));
  await screen.findByRole("region", { name: "Memory content" });
  expect(screen.queryByText(/Cited passage/)).toBeNull();
  expect(
    screen.getByText("The lantern proxy accepts outbound connections."),
  ).toBeTruthy();
});

test("viewer permissions hide memory mutations", async () => {
  const created = await memory("viewer-memory", "Read-only memory.");
  const account = await writeAccount(
    "users",
    "memories-viewer",
    { password: "memories-viewer-password" },
    true,
  );
  expect(account.ok).toBe(true);
  expect((await createBinding("memories-viewer", ["viewer"])).ok).toBe(true);
  const login = await signIn({
    id: "memories-viewer",
    password: "memories-viewer-password",
  });
  expect(login.ok).toBe(true);
  try {
    renderPage(memoryPath(created.key));
    await screen.findByRole("button", { name: "Account: memories-viewer" });
    await screen.findByText("Read-only memory.");
    for (const name of ["Edit memory", "Delete memory", "Exclude", "Reindex"])
      expect(screen.queryByRole("button", { name })).toBeNull();
  } finally {
    await signOut();
    const restored = await signIn({ id: operator, password });
    expect(restored.ok).toBe(true);
  }
});

test("search settings preserve unrelated concurrent changes", async () => {
  const original = await settings();
  if (!original.ok) throw new Error(original.error.code);
  try {
    renderPage("/administration?section=search-index");
    const tasks = await screen.findByLabelText(
      "Concurrent memory indexing tasks",
    );
    fireEvent.change(tasks, { target: { value: "2" } });
    const concurrent = await changeSettings({
      logMaxRunMiB: original.value.logMaxRunMiB + 1,
    });
    expect(concurrent.ok).toBe(true);
    fireEvent.click(
      screen.getByRole("button", { name: "Save search settings" }),
    );
    await screen.findByText("Search settings updated.");
    const saved = await settings();
    if (!saved.ok) throw new Error(saved.error.code);
    expect(saved.value.memoryIndexConcurrency).toBe(2);
    expect(saved.value.knowledgeIndexConcurrency).toBe(
      original.value.knowledgeIndexConcurrency,
    );
    expect(saved.value.logMaxRunMiB).toBe(original.value.logMaxRunMiB + 1);
    expect(saved.value.memoryLimits).toEqual(original.value.memoryLimits);
    expect(saved.value.knowledgeLimits).toEqual(original.value.knowledgeLimits);
  } finally {
    await changeSettings({
      memoryIndexConcurrency: original.value.memoryIndexConcurrency,
      logMaxRunMiB: original.value.logMaxRunMiB,
    });
  }
});

test("unsaved memory survives cancelled navigation and asks once before discard", async () => {
  renderPage("/memories/new?scope=project");
  const content = await screen.findByRole("textbox", {
    name: "Memory content",
  });
  fireEvent.change(content, { target: { value: "Unfinished memory" } });
  const confirm = vi.spyOn(window, "confirm").mockReturnValue(false);
  try {
    fireEvent.click(screen.getByRole("button", { name: "Dashboard" }));
    fireEvent.click(screen.getByRole("link", { name: "Runs" }));
    await waitFor(() => expect(confirm).toHaveBeenCalledTimes(1));
    expect((content as HTMLTextAreaElement).value).toBe("Unfinished memory");
    confirm.mockReturnValue(true);
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    await screen.findByRole("link", { name: "New memory" });
    expect(confirm).toHaveBeenCalledTimes(2);
    expect(
      screen.queryByRole("textbox", { name: "Memory content" }),
    ).toBeNull();
  } finally {
    confirm.mockRestore();
  }
});

import { afterEach, expect, onTestFinished, test, vi } from "vitest";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import type { MemoryEnvelope } from "../api/contract";
import { editableMemory, putMemory } from "../api/memories";
import { MemoryEditor } from "./memory-editor";
import { setLanguage } from "../../../design-system/src/i18n";

vi.mock("@tanstack/react-router", () => ({ useBlocker: vi.fn() }));
vi.mock("../shell/actions", () => ({
  PageActions: ({ children }: { children: React.ReactNode }) => (
    <div>{children}</div>
  ),
}));
vi.mock("../api/memories", async (original) => ({
  ...(await original<typeof import("../api/memories")>()),
  editableMemory: vi.fn(),
  putMemory: vi.fn(),
}));
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

const memory: MemoryEnvelope = {
  id: "one",
  key: "note",
  revision: 1,
  scope: { kind: "project" },
  state: "active",
  mediaType: "text/plain",
  createdAt: "2026-09-20T00:00:00Z",
  updatedAt: "2026-09-20T00:00:00Z",
  updatedBy: "operator",
  content: {
    id: "one",
    revision: 1,
    content: "original",
    offset: 0,
    totalBytes: 8,
  },
};

test("submitting a conflicted editor cannot retry without a new base", async () => {
  vi.mocked(editableMemory).mockResolvedValue({ ok: true, value: "original" });
  const write = vi
    .mocked(putMemory)
    .mockResolvedValue({
      ok: false,
      error: { code: "REVISION_CONFLICT", message: "Changed" },
    });
  render(
    <MemoryEditor
      location={{ scope: "project" }}
      initial={{ memory, etag: '"one"' }}
      onSaved={vi.fn()}
      onCancel={vi.fn()}
    />,
  );
  const content = screen.getByRole("textbox", { name: "Memory content" });
  await waitFor(() =>
    expect((content as HTMLTextAreaElement).value).toBe("original"),
  );
  fireEvent.submit(content.closest("form")!);
  await screen.findByRole("region", { name: "Resolve edit conflict" });
  fireEvent.submit(content.closest("form")!);
  expect(write).toHaveBeenCalledTimes(1);
});

test("removing a reference alone asks before discarding the draft", async () => {
  vi.mocked(editableMemory).mockResolvedValue({ ok: true, value: "original" });
  const cancel = vi.fn();
  const confirm = vi.spyOn(window, "confirm").mockReturnValue(false);
  render(
    <MemoryEditor
      location={{ scope: "project" }}
      initial={{
        memory: { ...memory, refs: [{ url: "https://example.com" }] },
        etag: '"one"',
      }}
      onSaved={vi.fn()}
      onCancel={cancel}
    />,
  );
  await waitFor(() =>
    expect(
      (
        screen.getByRole("textbox", {
          name: "Memory content",
        }) as HTMLTextAreaElement
      ).value,
    ).toBe("original"),
  );
  fireEvent.click(screen.getByRole("button", { name: "Remove reference 1" }));
  fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
  expect(confirm).toHaveBeenCalledOnce();
  expect(cancel).not.toHaveBeenCalled();
});

test("the French scope choice names the project scope", () => {
  onTestFinished(() => setLanguage("en"));
  setLanguage("fr");
  render(
    <MemoryEditor
      location={{ scope: "project" }}
      onSaved={vi.fn()}
      onCancel={vi.fn()}
    />,
  );
  expect(screen.getByText("projet")).toBeTruthy();
  expect(screen.queryByText(/espace de travail/)).toBeNull();
});

test.each([
  ["Memory scope", "workflow"],
  ["Format", "text/plain"],
])("changing only %s protects the unsaved draft", (label, option) => {
  const cancel = vi.fn();
  const confirm = vi.spyOn(window, "confirm").mockReturnValue(false);
  render(
    <MemoryEditor location={{ scope: "project" }} onSaved={vi.fn()} onCancel={cancel} />,
  );
  fireEvent.click(screen.getByRole("combobox", { name: label }));
  fireEvent.click(screen.getByRole("option", { name: option }));
  fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
  expect(confirm).toHaveBeenCalledOnce();
  expect(cancel).not.toHaveBeenCalled();
  expect(screen.getByRole("combobox", { name: label }).textContent).toContain(option);
  confirm.mockReturnValue(true);
  fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
  expect(cancel).toHaveBeenCalledOnce();
});

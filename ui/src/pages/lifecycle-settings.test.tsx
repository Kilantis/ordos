import { afterEach, expect, test, vi } from "vitest";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { LifecycleRule, LifecycleSettings as Saved } from "../api/contract";
import { withRouter } from "../testing/router";
import { LifecycleSettings } from "./lifecycle-settings";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});
HTMLDialogElement.prototype.showModal ??= function () {
  this.open = true;
};
HTMLDialogElement.prototype.close ??= function () {
  this.open = false;
};

// Serves the settings, and counts seven items for each rule on runs.
function draw(permissions = ["settings.get", "settings.update"]) {
  let lifecycle: Saved = {
    rules: [
      { kind: "context", elementClosedFor: "30d" },
      { kind: "scratch", runEndedFor: "0s" },
    ],
    limits: {
      memory: { entryKiB: 64 },
      knowledge: { entryKiB: 1024 },
      scratch: { runGiB: 10 },
      conversations: { conversationMiB: 16 },
    },
  };
  const calls: { method: string; path: string; body?: any }[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string, options?: RequestInit) => {
      if (path.endsWith("/auth/me")) return Response.json({ permissions });
      const body = options?.body
        ? JSON.parse(options.body as string)
        : undefined;
      calls.push({ method: options?.method ?? "GET", path, body });
      if (path.endsWith(":previewLifecycle"))
        return Response.json({
          counts: body.rules.map((rule: LifecycleRule) =>
            rule.kind === "runs" ? 7 : 0,
          ),
        });
      if (options?.method === "PATCH")
        lifecycle = {
          rules: body.lifecycle.rules ?? lifecycle.rules,
          limits: { ...lifecycle.limits, ...body.lifecycle.limits },
        };
      return Response.json({ lifecycle });
    }),
  );
  render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      {withRouter(<LifecycleSettings />)}
    </QueryClientProvider>,
  );
  return calls;
}

const button = (name: string) =>
  screen.findByRole("button", { name }) as Promise<HTMLButtonElement>;
const patches = (calls: ReturnType<typeof draw>) =>
  calls.filter((call) => call.method === "PATCH").map((call) => call.body);

test("each rule shows what it deletes and how many items match", async () => {
  draw();
  const scratch = await screen.findByRole("listitem", {
    name: "Temporary files",
  });
  within(scratch).getByText("When the run has ended");
  await within(scratch).findByText("Nothing to delete now");
  screen.getByText("When the element was closed over 30d ago");
  expect((await button("Save lifecycle")).disabled).toBe(true);
});

test("a new rule that matches something is confirmed before it is saved", async () => {
  const calls = draw();
  fireEvent.click(await button("Add rule"));
  const age = screen.getByRole("textbox", { name: "Time since the run ended" });
  fireEvent.change(age, { target: { value: "90" } });
  screen.getByText("Enter a whole number followed by d, h, m or s.");
  const save = await button("Save lifecycle");
  expect(save.disabled).toBe(true);
  fireEvent.change(age, { target: { value: "60d" } });
  fireEvent.click(await button("Done"));
  await screen.findByText("7 to delete now");

  fireEvent.click(save);
  const dialog = await screen.findByRole("dialog");
  within(dialog).getByText("Runs: 7");
  expect(patches(calls)).toEqual([]);
  fireEvent.click(
    within(dialog).getByRole("button", { name: "Save and delete" }),
  );
  await screen.findByText("Lifecycle updated.");
  expect(patches(calls)).toEqual([
    {
      lifecycle: {
        rules: [
          { kind: "context", elementClosedFor: "30d" },
          { kind: "scratch", runEndedFor: "0s" },
          { kind: "runs", runEndedFor: "60d" },
        ],
      },
    },
  ]);
});

test("changing the rule type keeps only supported conditions", async () => {
  draw();
  const context = await screen.findByRole("listitem", {
    name: "Element contexts",
  });
  fireEvent.click(within(context).getByRole("button", { name: "Edit" }));
  fireEvent.click(within(context).getByRole("combobox", { name: "Delete" }));
  fireEvent.click(await screen.findByRole("option", { name: "Knowledge" }));
  const knowledge = await screen.findByRole("listitem", { name: "Knowledge" });
  within(knowledge).getByText("Specify at least one condition.");
  within(knowledge).getByRole("textbox", { name: "Unchanged for" });
  expect(
    within(knowledge).queryByRole("textbox", { name: "Time since the element closed" }),
  ).toBeNull();
  expect((await button("Save lifecycle")).disabled).toBe(true);
});

test("saving sends only the updated rules and the changed limit", async () => {
  const calls = draw();
  const context = await screen.findByRole("listitem", {
    name: "Element contexts",
  });
  fireEvent.click(within(context).getByRole("button", { name: "Remove" }));
  fireEvent.change(
    screen.getByRole("textbox", { name: "Temporary files per run (GiB)" }),
    { target: { value: "20" } },
  );
  fireEvent.click(await button("Save lifecycle"));
  await screen.findByText("Lifecycle updated.");
  expect(patches(calls)).toEqual([
    {
      lifecycle: {
        rules: [{ kind: "scratch", runEndedFor: "0s" }],
        limits: { scratch: { runGiB: 20 } },
      },
    },
  ]);
});

test("a reader sees the rules without changing them", async () => {
  draw(["settings.get"]);
  await screen.findByRole("listitem", { name: "Element contexts" });
  await waitFor(() =>
    expect(screen.queryByRole("button", { name: "Add rule" })).toBeNull(),
  );
  expect(screen.queryByRole("button", { name: "Edit" })).toBeNull();
  expect(
    screen
      .getByRole("textbox", { name: "Memory entry size (KiB)" })
      .closest("fieldset")?.disabled,
  ).toBe(true);
});

test("replacing a rule with a copy of another still changes the list", async () => {
  const calls = draw();
  const context = await screen.findByRole("listitem", { name: "Element contexts" });
  fireEvent.click(within(context).getByRole("button", { name: "Edit" }));
  fireEvent.click(within(context).getByRole("combobox", { name: "Delete" }));
  fireEvent.click(await screen.findByRole("option", { name: "Temporary files" }));
  for (const [name, value] of [["Time since the element closed", ""], ["Time since the run ended", "0s"]] as const) {
    fireEvent.change(screen.getByRole("textbox", { name }), { target: { value } });
  }
  fireEvent.click(await button("Save lifecycle"));
  await screen.findByText("Lifecycle updated.");
  expect(patches(calls)[0].lifecycle.rules).toEqual([
    { kind: "scratch", runEndedFor: "0s" },
    { kind: "scratch", runEndedFor: "0s" },
  ]);
});

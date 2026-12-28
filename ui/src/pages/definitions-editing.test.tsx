import { afterEach, expect, test, vi } from "vitest";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { DefinitionsEditorScope } from "./definitions-actions";
import { DefinitionsVariables } from "./definitions-variables";
import { DefinitionsPrompts } from "./definitions-prompts";
import { DefinitionsSource } from "./definitions-source";
import { Workflows } from "./workflows";
import { ProjectChanges } from "./definitions-project-changes";
import { withRouter } from "../testing/router";

const clients: QueryClient[] = [];
afterEach(() => {
  cleanup();
  clients.splice(0).forEach((client) => client.clear());
  vi.unstubAllGlobals();
});

function open(page: ReactNode) {
  const definitions = {
    workflows: { new: { name: "Saved workflow", steps: [], jobs: {} } },
    triggers: {},
    variables: { channel: "original" },
    prompts: { rules: "original" },
  };
  let finish!: (response: Response) => void;
  const pending = new Promise<Response>((resolve) => {
    finish = resolve;
  });
  const fetch = vi.fn(async (url: string, options?: RequestInit) => {
    if (options?.method === "PUT") return pending;
    if (url.endsWith("/auth/me"))
      return Response.json({
        id: "operator",
        permissions: ["definitions.drafts.update"],
      });
    if (url.endsWith("/definitions")) return Response.json(definitions);
    if (url.endsWith("/definitions/drafts/draft-1"))
      return Response.json({
        id: "draft-1",
        revision: 1,
        etag: "1",
        baseVersion: 0,
        definitions,
      });
    throw new Error(`Unexpected request ${url}`);
  });
  vi.stubGlobal("fetch", fetch);
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  clients.push(client);
  render(
    withRouter(
      <QueryClientProvider client={client}>
        <DefinitionsEditorScope>{page}</DefinitionsEditorScope>
      </QueryClientProvider>,
    ),
  );
  return {
    fetch,
    fail: () =>
      finish(
        Response.json(
          { errorCode: "INTERNAL", message: "Save failed" },
          { status: 500 },
        ),
      ),
  };
}

test("a saved workflow named new opens its actual definition", async () => {
  open(<Workflows workflow="new" version={{ draft: "draft-1" }} />);
  expect(await screen.findByRole("textbox", { name: "Name" })).toHaveProperty(
    "value",
    "Saved workflow",
  );
});

test.each(["variables", "prompts", "source"] as const)(
  "%s YAML cannot accept edits while saving and unlocks after failure",
  async (kind) => {
    const page =
      kind === "variables" ? (
        <DefinitionsVariables version={{ draft: "draft-1" }} />
      ) : kind === "prompts" ? (
        <DefinitionsPrompts version={{ draft: "draft-1" }} />
      ) : (
        <DefinitionsSource version={{ draft: "draft-1" }} />
      );
    const { fetch, fail } = open(page);
    if (kind !== "source")
      fireEvent.click(await screen.findByRole("button", { name: "YAML" }));
    const input = await screen.findByRole<HTMLTextAreaElement>("textbox", {
      name: /YAML/i,
    });
    await waitFor(() => expect(input.readOnly).toBe(false));
    fireEvent.change(input, {
      target: { value: input.value.replaceAll("original", "edited") },
    });
    fireEvent.click(screen.getByRole("button", { name: "Save to draft" }));
    await waitFor(() =>
      expect(
        fetch.mock.calls.some(([, options]) => options?.method === "PUT"),
      ).toBe(true),
    );
    expect(input.readOnly).toBe(true);
    fail();
    await waitFor(() => expect(input.readOnly).toBe(false));
    expect(input.value).toContain("edited");
  },
);

test("variable form mutations are disabled during a save", async () => {
  const { fetch, fail } = open(
    <DefinitionsVariables version={{ draft: "draft-1" }} />,
  );
  const input = await screen.findByLabelText("Value of variable 1");
  fireEvent.change(input, { target: { value: "edited" } });
  fireEvent.click(screen.getByRole("button", { name: "Save to draft" }));
  await waitFor(() =>
    expect(
      fetch.mock.calls.some(([, options]) => options?.method === "PUT"),
    ).toBe(true),
  );
  expect(input).toHaveProperty("disabled", true);
  expect(screen.getByLabelText("Name of variable 1")).toHaveProperty(
    "disabled",
    true,
  );
  expect(screen.getByRole("button", { name: "Add a variable" })).toHaveProperty(
    "disabled",
    true,
  );
  expect(
    screen.getByRole("button", { name: "Remove variable channel" }),
  ).toHaveProperty("disabled", true);
  fail();
  await waitFor(() => expect(input).toHaveProperty("disabled", false));
  expect(input).toHaveProperty("value", "edited");
});

test("project changes report element additions, changes and removals without reference-only changes", () => {
  render(
    <ProjectChanges
      before={{
        workflows: {},
        triggers: {},
        elements: { kept: {}, changed: {}, removed: {} },
      }}
      after={{
        workflows: {},
        triggers: {},
        elements: { kept: {}, changed: { counters: [] }, added: {} },
      }}
    />,
  );
  expect(
    screen.getByRole("region", { name: "Element declarations" }).textContent,
  ).toContain("changed");
  expect(screen.getByText("added")).toBeDefined();
  expect(screen.getByText("removed")).toBeDefined();
  expect(screen.queryByText("kept")).toBeNull();
});

test("prompt text cannot be changed during a save", async () => {
  const { fetch, fail } = open(<DefinitionsPrompts version={{ draft: "draft-1" }} />);
  fireEvent.click(await screen.findByRole("button", { name: /^rules/ }));
  const input = await screen.findByRole<HTMLTextAreaElement>("textbox", { name: "Text of rules" });
  fireEvent.change(input, { target: { value: "edited" } });
  fireEvent.click(screen.getByRole("button", { name: "Save to draft" }));
  await waitFor(() => expect(fetch.mock.calls.some(([, options]) => options?.method === "PUT")).toBe(true));
  expect(input.readOnly).toBe(true);
  fail();
  await waitFor(() => expect(input.readOnly).toBe(false));
  expect(input.value).toBe("edited");
});

test("an experiment gives a variable one value per arm", async () => {
  const { fetch } = open(
    <DefinitionsVariables version={{ draft: "draft-1" }} />,
  );
  fireEvent.click(
    await screen.findByRole("button", { name: "Add an experiment" }),
  );
  const save = screen.getByRole("button", { name: "Save to draft" });
  expect(save).toHaveProperty("disabled", true);
  const change = (label: string, value: string) =>
    fireEvent.change(screen.getByLabelText(label), { target: { value } });
  change("Name of experiment 1", "depth");
  change("Weight of arm b of depth", "150");
  expect(
    screen.getByRole("article", { name: "Experiment depth" }).textContent,
  ).toMatch(/25\s?%.*75\s?%/);
  fireEvent.click(
    screen.getByRole("combobox", { name: "What gives variable 1 its value" }),
  );
  fireEvent.click(
    await screen.findByRole("option", { name: "By arm of depth" }),
  );
  change("Value of variable 1, arm b", "edited");
  expect(
    screen.getByRole("button", { name: "Remove experiment depth" }),
  ).toHaveProperty("disabled", true);

  // An arm added later has no value until someone gives one.
  fireEvent.click(screen.getByRole("button", { name: "Add an arm" }));
  screen.getByText("No value yet.");
  expect(save).toHaveProperty("disabled", true);
  fireEvent.click(
    screen.getByRole("button", { name: "Remove arm c of depth" }),
  );
  fireEvent.click(save);
  const put = () =>
    fetch.mock.calls.find(([, options]) => options?.method === "PUT")?.[1];
  await waitFor(() => expect(put()).toBeDefined());
  const saved = JSON.parse(String(put()?.body));
  expect(saved.definitions ?? saved).toMatchObject({
    variables: {
      channel: { experiment: "depth", arms: { a: "original", b: "edited" } },
    },
    experiments: { depth: { a: 50, b: 150 } },
  });
});

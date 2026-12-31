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
import { DefinitionsVariables } from "./definitions-variables";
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

function renderVariables(canCreate = false) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  const definitions = {
    workflows: {},
    triggers: {},
    variables: { channel: "original" },
  };
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, options?: RequestInit) => {
      if (url.endsWith("/auth/me"))
        return Response.json({
          id: "operator",
          permissions: [
            "definitions.drafts.update",
            ...(canCreate ? ["definitions.drafts.create"] : []),
          ],
        });
      if (url.endsWith("/definitions/drafts/draft-1"))
        return Response.json({
          id: "draft-1",
          revision: 1,
          etag: "1",
          baseVersion: 0,
          definitions,
        });
      if (
        canCreate &&
        url.endsWith("/definitions/drafts") &&
        options?.method === "POST"
      )
        return Response.json({
          id: "draft-2",
          revision: 1,
          etag: "1",
          baseVersion: 0,
          definitions,
        });
      if (url.endsWith("/definitions")) return Response.json(definitions);
      throw new Error(`Unexpected request ${url}`);
    }),
  );
  render(
    withRouter(
      <QueryClientProvider client={client}>
        <DefinitionsEditorScope>
          <DefinitionsVariables version={{ draft: "draft-1" }} />
        </DefinitionsEditorScope>
      </QueryClientProvider>,
    ),
  );
  return client;
}

test("staying after a comparison request preserves unsaved variable edits", async () => {
  renderVariables();
  const input = await screen.findByLabelText("Value of variable 1");
  fireEvent.change(input, { target: { value: "unsaved" } });
  fireEvent.click(screen.getByRole("button", { name: "Compare" }));
  const dialog = await screen.findByRole("dialog", {
    name: "Unsaved changes",
  });
  fireEvent.click(within(dialog).getByRole("button", { name: "Stay here" }));
  await waitFor(() =>
    expect(
      (screen.getByLabelText("Value of variable 1") as HTMLTextAreaElement)
        .value,
    ).toBe("unsaved"),
  );
});

test("invalid variable YAML stays visible when switching to the form", async () => {
  renderVariables();
  await screen.findByLabelText("Value of variable 1");
  fireEvent.click(screen.getByRole("button", { name: "YAML" }));
  const source = screen.getByRole("textbox");
  fireEvent.change(source, {
    target: { value: "type: variables\nvariables: [" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Form" }));
  expect((screen.getByRole("textbox") as HTMLTextAreaElement).value).toBe(
    "type: variables\nvariables: [",
  );
});

test("variable YAML keeps names inherited by ordinary JavaScript objects", async () => {
  renderVariables();
  await screen.findByLabelText("Value of variable 1");
  fireEvent.click(screen.getByRole("button", { name: "YAML" }));
  fireEvent.change(screen.getByRole("textbox"), {
    target: {
      value: "type: variables\nvariables:\n  __proto__: preserved\n",
    },
  });
  fireEvent.click(screen.getByRole("button", { name: "Form" }));
  expect(
    (
      (await screen.findByLabelText(
        "Value of variable 1",
      )) as HTMLTextAreaElement
    ).value,
  ).toBe("preserved");
});

test("creating another draft asks before leaving unsaved variable edits", async () => {
  renderVariables(true);
  const input = await screen.findByLabelText("Value of variable 1");
  fireEvent.change(input, { target: { value: "unsaved" } });
  fireEvent.click(screen.getByRole("button", { name: "New" }));
  fireEvent.click(
    await screen.findByRole("button", { name: "Create the draft" }),
  );
  const dialog = await screen.findByRole("dialog", {
    name: "Unsaved changes",
  });
  fireEvent.click(within(dialog).getByRole("button", { name: "Stay here" }));
  expect(
    (screen.getByLabelText("Value of variable 1") as HTMLTextAreaElement).value,
  ).toBe("unsaved");
});

test("duplicate names cannot discard a variable when switching to YAML", async () => {
  renderVariables();
  const first = await screen.findByLabelText("Value of variable 1");
  fireEvent.change(first, { target: { value: "keep me" } });
  fireEvent.click(screen.getByRole("button", { name: "Add a variable" }));
  fireEvent.change(screen.getByLabelText("Name of variable 2"), {
    target: { value: "channel" },
  });
  fireEvent.change(screen.getByLabelText("Value of variable 2"), {
    target: { value: "original" },
  });
  expect(screen.getByRole("button", { name: "YAML" })).toHaveProperty(
    "disabled",
    true,
  );
  fireEvent.click(screen.getByRole("button", { name: "Compare" }));
  expect(
    await screen.findByRole("dialog", { name: "Unsaved changes" }),
  ).toBeTruthy();
});

test("remote deletion leaves local text available to copy until discarded", async () => {
  const client = renderVariables();
  const input = await screen.findByLabelText("Value of variable 1");
  fireEvent.change(input, { target: { value: "not yet saved" } });
  client.setQueryData(["draft", "draft-1"], { ok: true, value: undefined });
  await screen.findByText(/Copy your edits before leaving/);
  expect(screen.getByLabelText("Value of variable 1")).toHaveProperty(
    "value",
    "not yet saved",
  );
  fireEvent.click(screen.getByRole("button", { name: "Compare" }));
  expect(
    await screen.findByRole("dialog", { name: "Unsaved changes" }),
  ).toBeTruthy();
});

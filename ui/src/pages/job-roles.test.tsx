import { useState } from "react";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, expect, test, vi } from "vitest";
import type { Assignment } from "../api/api";
import { ReadOnlyContext } from "../parts/read-only";
import { JobRoles } from "./job-roles";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

function draw({
  permissions = ["iam.roles.list"],
  readOnly = false,
  roles = [],
  inherited,
}: {
  permissions?: string[];
  readOnly?: boolean;
  roles?: Assignment[];
  inherited?: Assignment[];
}) {
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string) =>
      Response.json(
        url.endsWith("/auth/me")
          ? { id: "ana", permissions }
          : [
              { name: "user", builtin: true, conditions: ["prefix"] },
              { name: "viewer", builtin: true, conditions: ["prefix"] },
            ],
      ),
    ),
  );
  function Editor() {
    const [value, set] = useState(roles);
    return (
      <>
        <JobRoles job="import" roles={value} inherited={inherited} change={set} />
        <output aria-label="Declared roles">{JSON.stringify(value)}</output>
      </>
    );
  }
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ReadOnlyContext.Provider value={readOnly}>
        <Editor />
      </ReadOnlyContext.Provider>
    </QueryClientProvider>,
  );
}

test("a role is added to a job with a limit, next to those of the workflow", async () => {
  draw({ inherited: [{ role: "viewer" }] });
  await screen.findByRole("option", { name: "user" });
  expect(screen.getByText("From the workflow")).toBeTruthy();
  expect(screen.getByText("viewer", { selector: "li" })).toBeTruthy();
  fireEvent.change(screen.getByRole("combobox", { name: "Add role" }), {
    target: { value: "user" },
  });
  fireEvent.change(screen.getByRole("textbox", { name: "Keys starting with" }), {
    target: { value: "docs/billing/" },
  });
  expect(screen.getByLabelText("Declared roles").textContent).toBe(
    '[{"role":"user","condition":{"prefix":"docs/billing/"}}]',
  );
});

test.each([
  { name: "a published version", readOnly: true, hint: false },
  { name: "a person who cannot list roles", permissions: [], hint: true },
])("roles are only shown to $name", async ({ hint, ...setup }) => {
  draw({
    ...setup,
    roles: [{ role: "user", condition: { prefix: "docs/" } }],
  });
  expect(
    await screen.findByText("user (keys starting with docs/)"),
  ).toBeTruthy();
  expect(screen.queryByRole("combobox")).toBeNull();
  expect(screen.queryByText(/only be changed in YAML/) !== null).toBe(hint);
});

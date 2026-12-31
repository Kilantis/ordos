import { afterEach, expect, test, vi } from "vitest";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { QueryClientProvider } from "@tanstack/react-query";
import type { ReactElement } from "react";
import { accounts, deleteAccount, writeAccount, createBinding } from "../api/api";
import { queryClient } from "../shell/queries";
import { withRouter } from "../testing/router";
import { Credentials, IAM, SigningKeys } from "./access-settings";
import { Audit } from "./audit";

// jsdom does not implement the modal dialog the credential drawers open.
if (HTMLDialogElement.prototype.showModal === undefined) {
  HTMLDialogElement.prototype.showModal = function opens(
    this: HTMLDialogElement,
  ): void {
    this.open = true;
  };
  HTMLDialogElement.prototype.close = function closes(
    this: HTMLDialogElement,
  ): void {
    this.open = false;
    this.dispatchEvent(new Event("close"));
  };
}

// These pages are drawn by the routes the shell wires; the tests draw them
// directly so they exercise the real server rather than the navigation.
function draw(page: ReactElement): void {
  render(
    <QueryClientProvider client={queryClient}>
      {withRouter(page)}
    </QueryClientProvider>,
  );
}

afterEach(() => {
  cleanup();
  queryClient.clear();
  vi.restoreAllMocks();
});

// Removing a credential or an account asks first; these tests answer yes.
function answerConfirmations(): void {
  vi.spyOn(window, "confirm").mockReturnValue(true);
}

test("the accounts ordos holds are listed with the roles each has", async () => {
  draw(<IAM section="users" />);
  const listed = await screen.findByRole("table", { name: "User accounts" });
  const identity = await within(listed).findByRole("button", {
    name: "operator",
  });
  const row = identity.closest("tr") as HTMLElement;
  expect(row, "the account these tests sign in as").toBeDefined();
  expect(
    within(row).getAllByRole("cell")[1].textContent,
    "the roles it holds",
  ).toContain("operator");
});

test("an account is created without roles and removed", async () => {
  draw(<IAM section="users" />);
  await screen.findByRole("table", { name: "User accounts" });
  answerConfirmations();
  fireEvent.click(await screen.findByRole("button", { name: "Add user" }));
  fireEvent.change(screen.getByLabelText("Username"), {
    target: { value: "a-reader" },
  });
  fireEvent.change(screen.getByLabelText("Password"), {
    target: { value: "a-long-enough-secret" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Create account" }));

  const created = await screen.findByRole(
    "button",
    { name: "a-reader" },
    { timeout: 5000 },
  );
  const row = created.closest("tr") as HTMLElement;
  expect(within(row).getAllByRole("cell")[1].textContent).toContain("No roles");
  const saved = await accounts("users");
  expect(
    saved.ok && saved.value.find((account) => account.id === "a-reader")?.roles,
  ).toEqual([]);
  fireEvent.keyDown(
    within(row).getByRole("button", { name: "Actions for a-reader" }),
    { key: "Enter" },
  );
  fireEvent.click(
    await screen.findByRole("menuitem", { name: "Remove a-reader" }),
  );
  await waitFor(() =>
    expect(
      screen.queryByRole("button", { name: "a-reader" }),
      "the account row after the server confirms removal",
    ).toBeNull(),
  );
  const remaining = await accounts("users");
  expect(remaining.ok).toBe(true);
  expect(
    remaining.ok &&
      remaining.value.some((account) => account.id === "a-reader"),
  ).toBe(false);
});

test("a role is assigned to an account that already exists", async () => {
  // Not the account these tests sign in as: saving roles revokes its sessions.
  const created = await writeAccount(
    "users",
    "role-test",
    {password: "a-long-enough-secret"},
    true,
  );
  expect(created.ok).toBe(true);
  expect((await createBinding("role-test", [{ role: "viewer" }])).ok).toBe(true);
  try {
    draw(<IAM section="assignments" />);
    await screen.findByRole("button", { name: "Edit roles of role-test" });
    fireEvent.click(
      screen.getByRole("button", { name: "Edit roles of role-test" }),
    );
    const drawer = within(
      await screen.findByRole("dialog", { name: "Edit access" }),
    );
    await drawer.findByRole("option", { name: "user" });
    fireEvent.change(
      drawer.getByRole("combobox", { name: "Add another role" }),
      { target: { value: "user" } },
    );
    fireEvent.change(drawer.getAllByLabelText("Keys starting with")[1], {
      target: { value: "docs/" },
    });
    fireEvent.click(drawer.getByRole("button", { name: "Save roles" }));
    await waitFor(() =>
      expect(
        screen
          .getAllByRole("status")
          .map((one) => one.textContent)
          .join(" "),
      ).toContain("Roles of role-test saved"),
    );
    const listed = await accounts("users");
    const roles = listed.ok
      ? (listed.value.find((one) => one.id === "role-test")?.roles ?? [])
      : [];
    expect(roles, "the roles ordos now holds").toEqual([
      { role: "user", condition: { prefix: "docs/" } },
      { role: "viewer" },
    ]);
    expect(
      (await screen.findByText("user (keys starting with docs/)")).tagName,
    ).toBe("LI");
  } finally {
    await deleteAccount("users", "role-test");
  }
});

test("a secret is written from the drawer, recorded in the audit, replaced and removed", async () => {
  answerConfirmations();
  draw(<Credentials section="secrets" />);
  const listed = await screen.findByRole("region", { name: "Secrets" });

  fireEvent.click(await screen.findByRole("button", { name: "Add secret" }));
  const adding = screen.getByRole("dialog", { name: "Add a secret" });
  fireEvent.change(within(adding).getByLabelText("Name"), {
    target: { value: "a-test-secret" },
  });
  // A PEM key is pasted whole; ordos must keep its line breaks.
  fireEvent.change(within(adding).getByLabelText("Value"), {
    target: {
      value: "-----BEGIN KEY-----\nnot-a-real-key\n-----END KEY-----\n",
    },
  });
  fireEvent.click(within(adding).getByRole("button", { name: "Save secret" }));

  await within(listed).findByText("a-test-secret");
  expect(
    within(listed).queryByText(/not-a-real-key/),
    "whether the value is ever answered back",
  ).toBeNull();

  // Replacing it goes to the same name, which the drawer holds fixed.
  fireEvent.click(
    await screen.findByRole("button", { name: "Actions for a-test-secret" }),
  );
  fireEvent.click(screen.getByRole("menuitem", { name: "Edit a-test-secret" }));
  const replacing = screen.getByRole("dialog", {
    name: "Replace a-test-secret",
  });
  expect(
    within(replacing).queryByLabelText("Name"),
    "the name as something that could be edited",
  ).toBeNull();
  fireEvent.change(within(replacing).getByLabelText("New value"), {
    target: { value: "a-second-value" },
  });
  fireEvent.click(
    within(replacing).getByRole("button", { name: "Replace value" }),
  );
  await waitFor(() =>
    expect(
      screen
        .getAllByRole("status")
        .map((one) => one.textContent)
        .join(" "),
    ).toContain("Secret a-test-secret replaced"),
  );

  cleanup();
  queryClient.clear();
  draw(<Audit selection={{ text: "a-test-secret" }} />);
  const audit = await screen.findByRole("table", {
    name: "Recorded requests",
  });
  await waitFor(() =>
    expect(audit.textContent, "what the audit recorded").toContain(
      "PUT /secrets/a-test-secret",
    ),
  );

  cleanup();
  queryClient.clear();
  draw(<Credentials section="secrets" />);
  fireEvent.click(
    await screen.findByRole("button", { name: "Actions for a-test-secret" }),
  );
  fireEvent.click(
    screen.getByRole("menuitem", { name: "Remove a-test-secret" }),
  );
  await waitFor(() =>
    expect(
      screen.queryByRole("button", { name: "Actions for a-test-secret" }),
      "whether it is gone",
    ).toBeNull(),
  );
});

test("a registry credential is written from the drawer, edited and removed again", async () => {
  answerConfirmations();
  draw(<Credentials section="registries" />);
  const listed = await screen.findByRole("region", { name: "Registries" });
  await within(listed).findByText("No registry credentials configured.");

  fireEvent.click(await screen.findByRole("button", { name: "Add registry" }));
  const adding = screen.getByRole("dialog", {
    name: "Add registry credentials",
  });
  fireEvent.change(within(adding).getByRole("textbox", { name: "Host" }), {
    target: { value: "registry.example" },
  });
  fireEvent.change(within(adding).getByRole("textbox", { name: "Account" }), {
    target: { value: "builder" },
  });
  fireEvent.change(within(adding).getByLabelText("Registry password"), {
    target: { value: "private-registry-password" },
  });
  fireEvent.click(
    within(adding).getByRole("button", { name: "Save registry" }),
  );

  await within(listed).findByText("registry.example");
  expect(
    within(listed).getByText("builder"),
    "the account ordos authenticates as",
  ).toBeDefined();
  // The password is never returned, so it cannot appear anywhere on the page.
  expect(document.body.textContent).not.toContain("private-registry-password");

  // Editing keeps the host and starts from the account ordos holds.
  fireEvent.click(
    await screen.findByRole("button", { name: "Actions for registry.example" }),
  );
  fireEvent.click(
    screen.getByRole("menuitem", { name: "Edit registry.example" }),
  );
  const editing = screen.getByRole("dialog", { name: "Edit registry.example" });
  expect(within(editing).queryByRole("textbox", { name: "Host" })).toBeNull();
  expect(
    (
      within(editing).getByRole("textbox", {
        name: "Account",
      }) as HTMLInputElement
    ).value,
  ).toBe("builder");
  fireEvent.change(within(editing).getByRole("textbox", { name: "Account" }), {
    target: { value: "another-builder" },
  });
  fireEvent.change(within(editing).getByLabelText("New registry password"), {
    target: { value: "a-replacement-password" },
  });
  fireEvent.click(
    within(editing).getByRole("button", { name: "Save registry" }),
  );
  await within(listed).findByText("another-builder");

  fireEvent.click(
    await screen.findByRole("button", { name: "Actions for registry.example" }),
  );
  fireEvent.click(
    screen.getByRole("menuitem", { name: "Remove registry.example" }),
  );
  await within(listed).findByText("No registry credentials configured.");
});

test("the signing key is rotated, and the one it replaced is retired", async () => {
  answerConfirmations();
  draw(<SigningKeys />);
  const card = await screen.findByRole("region", { name: "Signing keys" });
  const before = (await within(card).findAllByRole("listitem")).length;
  fireEvent.click(await within(card).findByRole("button", { name: "Rotate" }));

  await waitFor(() =>
    expect(
      within(card).getAllByRole("listitem").length,
      "how many keys ordos holds",
    ).toBeGreaterThan(before),
  );
  expect(
    within(card).getAllByText(/^active/).length,
    "how many of them are active",
  ).toBe(1);
});

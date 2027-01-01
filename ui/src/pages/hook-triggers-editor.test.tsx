import { useState } from "react";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import {
  TriggerEndpointsEditor,
  type TriggerDefinitions,
} from "./hook-triggers";

vi.mock("@tanstack/react-router", () => ({
  useBlocker: () => ({ status: "idle" as const }),
}));
afterEach(cleanup);

test("an endpoint named constructor follows refreshed YAML when no local buffer exists", () => {
  const editor = (path: string) => (
    <TriggerEndpointsEditor
      initialEndpoint="constructor"
      hooks={{ constructor: { path, proof: { type: "none" }, triggers: {} } }}
      dirty={false}
      hasDraft
      save={async () => true}
      notice=""
      saving={false}
      change={() => {}}
      cancel={() => {}}
    />
  );
  const view = render(editor("/api/v1/hooks/old"));
  fireEvent.click(screen.getByRole("button", { name: "YAML" }));
  expect(
    (screen.getByLabelText("Selection YAML") as HTMLTextAreaElement).value,
  ).toContain("path: /api/v1/hooks/old");
  view.rerender(editor("/api/v1/hooks/new"));
  expect(
    (screen.getByLabelText("Selection YAML") as HTMLTextAreaElement).value,
  ).toContain("path: /api/v1/hooks/new");
});

function Editor() {
  const [hooks, setHooks] = useState<TriggerDefinitions>({
    tracker: { path: "/tracker", proof: { type: "none" }, triggers: {} },
    gitlab: { path: "/gitlab", proof: { type: "none" }, triggers: {} },
  });
  return (
    <TriggerEndpointsEditor
      hooks={hooks}
      dirty={false}
      hasDraft={false}
      save={async () => true}
      notice=""
      saving={false}
      change={setHooks}
      cancel={() => {}}
    />
  );
}

test("endpoint directory preserves search and edits when returning from details", () => {
  render(<Editor />);
  const search = screen.getByRole("searchbox", {
    name: "Search endpoints",
  });
  fireEvent.change(search, { target: { value: "tracker" } });
  expect(screen.queryByRole("button", { name: /gitlab/ })).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: /tracker/ }));
  expect(document.activeElement).toBe(
    screen.getByRole("heading", { name: "tracker" }),
  );
  const path = screen.getByLabelText("Path");
  fireEvent.change(path, { target: { value: "/tracker-updated" } });
  fireEvent.click(screen.getByRole("button", { name: /All endpoints/ }));
  expect((screen.getByRole("searchbox") as HTMLInputElement).value).toBe(
    "tracker",
  );
  expect(document.activeElement).toBe(screen.getByRole("searchbox"));
  expect(screen.getByRole("button", { name: /tracker-updated/ })).toBeDefined();
});

test("adding and removing a trigger updates the named-trigger map", () => {
  render(<Editor />);
  fireEvent.click(screen.getByRole("button", { name: /^tracker/ }));
  expect(screen.getByText("No triggers configured.")).toBeDefined();
  fireEvent.click(screen.getByRole("button", { name: "Add trigger" }));
  expect(
    (screen.getByLabelText("Trigger name") as HTMLInputElement).value,
  ).toBe("trigger");
  fireEvent.change(screen.getByLabelText("Condition"), {
    target: { value: 'body.action == "opened"' },
  });
  fireEvent.change(screen.getByLabelText("Element identifier"), {
    target: { value: "body.id" },
  });
  fireEvent.click(
    screen.getByRole("button", { name: "Remove trigger trigger" }),
  );
  expect(screen.getByText("No triggers configured.")).toBeDefined();
});

test("triggers fold to their name and description, and a new one comes first, unfolded", () => {
  function Folded() {
    const [hooks, setHooks] = useState<TriggerDefinitions>({
      tracker: {
        path: "/tracker",
        proof: { type: "none" },
        triggers: {
          opened: {
            when: 'body.action == "opened"',
            identifier: "body.id",
            description: "A ticket was opened",
          },
        },
      },
    });
    return (
      <TriggerEndpointsEditor
        hooks={hooks}
        dirty={false}
        hasDraft={false}
        save={async () => true}
        notice=""
        saving={false}
        change={setHooks}
        cancel={() => {}}
      />
    );
  }
  render(<Folded />);
  fireEvent.click(screen.getByRole("button", { name: /^tracker/ }));
  const opened = screen.getByRole("button", {
    name: /opened.*A ticket was opened/,
  });
  expect(opened.getAttribute("aria-expanded")).toBe("false");
  fireEvent.click(screen.getByRole("button", { name: "Add trigger" }));
  const toggles = [
    ...document.querySelectorAll<HTMLButtonElement>(
      ".ht-trigger > .ds-disclosure > .ds-disclosure__head > .ds-disclosure__toggle",
    ),
  ];
  expect(toggles.map((button) => button.textContent)).toEqual([
    "trigger",
    "openedA ticket was opened",
  ]);
  expect(toggles[0].getAttribute("aria-expanded")).toBe("true");
  fireEvent.click(
    screen.getByRole("button", { name: "Remove trigger opened" }),
  );
  expect(screen.queryByRole("button", { name: /^opened/ })).toBeNull();
});

test("editing an endpoint's YAML applies to the form, invalid YAML shows an error instead", () => {
  render(<Editor />);
  fireEvent.click(screen.getByRole("button", { name: /^tracker/ }));
  const yaml = () => screen.getByRole("button", { name: "YAML" });
  fireEvent.click(yaml());
  const source = () =>
    screen.getByLabelText("Selection YAML") as HTMLTextAreaElement;
  expect(source().value).toContain("id: tracker");
  expect(source().value).toContain("path: /tracker");

  fireEvent.change(source(), {
    target: {
      value: source().value.replace("/tracker", "/tracker-via-yaml"),
    },
  });
  expect(screen.queryByRole("alert")).toBeNull();
  // The YAML takes the place of the form, which shows the edit once back.
  expect(screen.queryByLabelText("Path")).toBeNull();
  fireEvent.click(yaml());
  expect((screen.getByLabelText("Path") as HTMLInputElement).value).toBe(
    "/tracker-via-yaml",
  );

  fireEvent.click(yaml());
  fireEvent.change(source(), { target: { value: "not: [valid" } });
  expect(screen.getAllByRole("alert").length).toBeGreaterThan(0);
  fireEvent.click(yaml());
  // The last valid form state survives an invalid edit.
  expect((screen.getByLabelText("Path") as HTMLInputElement).value).toBe(
    "/tracker-via-yaml",
  );
});

test("editing the directory YAML can rename an endpoint", () => {
  render(<Editor />);
  fireEvent.click(screen.getByRole("button", { name: "YAML" }));
  const source = screen.getByLabelText("Selection YAML") as HTMLTextAreaElement;
  expect(source.value).toContain("tracker:");
  expect(source.value).toContain("gitlab:");

  fireEvent.change(source, {
    target: { value: source.value.replace("gitlab:", "gitlab-renamed:") },
  });
  expect(screen.queryByRole("alert")).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "YAML" }));
  expect(screen.getByRole("button", { name: /gitlab-renamed/ })).toBeDefined();
  expect(screen.queryByText("gitlab", { selector: "strong" })).toBeNull();
});

test("form edits show in the YAML and invalid source stays with its endpoint", () => {
  render(<Editor />);
  fireEvent.click(screen.getByRole("button", { name: /^tracker/ }));
  fireEvent.change(screen.getByLabelText("Path"), {
    target: { value: "/api/v1/hooks/changed" },
  });
  fireEvent.click(screen.getByRole("button", { name: "YAML" }));
  expect(
    (screen.getByLabelText("Selection YAML") as HTMLTextAreaElement).value,
  ).toContain("/api/v1/hooks/changed");
  fireEvent.change(screen.getByLabelText("Selection YAML"), {
    target: { value: "broken: [" },
  });
  fireEvent.click(screen.getByRole("button", { name: "YAML" }));
  expect(
    (screen.getByLabelText("Path") as HTMLInputElement).closest("fieldset")
      ?.disabled,
  ).toBe(true);
  fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
  expect(screen.queryByLabelText("Selection YAML")).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: /All endpoints/ }));
  fireEvent.click(screen.getByRole("button", { name: /^gitlab/ }));
  fireEvent.click(screen.getByRole("button", { name: "YAML" }));
  expect(
    (screen.getByLabelText("Selection YAML") as HTMLTextAreaElement).value,
  ).toContain("id: gitlab");
  expect(screen.queryByRole("alert")).toBeNull();
});

// Trigger definitions with a name, among which `published` were published.
function NamedEditor({ published }: { published: string[] }) {
  const [hooks, setHooks] = useState<TriggerDefinitions>({
    forge: {
      name: "Forge GitLab",
      path: "/forge",
      proof: { type: "none" },
      triggers: {},
    },
    draft: { path: "/draft", proof: { type: "none" }, triggers: {} },
  });
  return (
    <TriggerEndpointsEditor
      hooks={hooks}
      dirty={false}
      hasDraft
      published={(id) => published.includes(id)}
      save={async () => true}
      notice=""
      saving={false}
      change={setHooks}
      cancel={() => {}}
    />
  );
}

test("an endpoint shows its name with its ID, which is fixed once published", () => {
  render(<NamedEditor published={["forge"]} />);
  expect(screen.getByText("forge").className).toBe("definition-id");
  fireEvent.change(screen.getByRole("searchbox"), {
    target: { value: "gitlab" },
  });
  fireEvent.click(screen.getByRole("button", { name: /^Forge GitLab/ }));
  expect(screen.getByRole("heading", { name: "Forge GitLab" })).toBeDefined();
  expect(screen.queryByRole("textbox", { name: "Endpoint ID" })).toBeNull();

  fireEvent.change(screen.getByRole("textbox", { name: "Name" }), {
    target: { value: "Forge" },
  });
  expect(screen.getByRole("heading", { name: "Forge" })).toBeDefined();
  fireEvent.change(screen.getByRole("textbox", { name: "Name" }), {
    target: { value: "tab\there" },
  });
  expect(screen.getByText(/cannot contain line breaks, tabs/)).toBeDefined();
});

test("the ID of an endpoint never published follows the rule for new IDs as it is typed", () => {
  render(<NamedEditor published={["forge"]} />);
  fireEvent.click(screen.getByRole("button", { name: /^draft/ }));
  const id = screen.getByRole("textbox", { name: "Endpoint ID" });
  fireEvent.change(id, { target: { value: "Draft_Hook" } });
  expect(screen.getByText(/^Use lowercase letters/)).toBeDefined();
  expect(screen.getByRole("heading", { name: "draft" })).toBeDefined();
  fireEvent.change(id, { target: { value: "forge" } });
  expect(
    screen.getByText("This identifier is already used in the draft."),
  ).toBeDefined();
  fireEvent.change(id, { target: { value: "draft-hook" } });
  expect(screen.getByRole("heading", { name: "draft-hook" })).toBeDefined();
  expect(id.isConnected, "the field stays while renaming").toBe(true);
  expect(screen.queryByText(/^Use lowercase letters/)).toBeNull();
});

test("YAML cannot change a published ID or give a new endpoint an invalid one", () => {
  render(<NamedEditor published={["forge"]} />);
  fireEvent.click(screen.getByRole("button", { name: /^Forge GitLab/ }));
  fireEvent.click(screen.getByRole("button", { name: "YAML" }));
  const source = screen.getByLabelText("Selection YAML") as HTMLTextAreaElement;
  expect(source.value).toContain("name: Forge GitLab");
  fireEvent.change(source, {
    target: { value: source.value.replace("id: forge", "id: forge-2") },
  });
  expect(
    screen.getByText("The identifier of a published definition cannot change."),
  ).toBeDefined();
  fireEvent.click(screen.getByRole("button", { name: "YAML" }));
  expect(screen.getByRole("heading", { name: "Forge GitLab" })).toBeDefined();
});

test("typing a second identity role keeps the comma until the name is complete", () => {
  function Roles() {
    const [hooks, setHooks] = useState<TriggerDefinitions>({
      forge: {
        path: "/forge",
        proof: { type: "identity", roles: ["build"] },
        triggers: {},
      },
    });
    return (
      <TriggerEndpointsEditor
        initialEndpoint="forge"
        hooks={hooks}
        dirty={false}
        hasDraft
        save={async () => true}
        notice=""
        saving={false}
        change={setHooks}
        cancel={() => {}}
      />
    );
  }
  render(<Roles />);
  const field = screen.getByLabelText("Allowed roles") as HTMLInputElement;
  fireEvent.change(field, { target: { value: "build," } });
  expect(field.value).toBe("build,");
  fireEvent.change(field, { target: { value: field.value + "publish" } });
  fireEvent.click(screen.getByRole("button", { name: "YAML" }));
  expect(
    (screen.getByLabelText("Selection YAML") as HTMLTextAreaElement).value,
  ).toContain("- publish");
});

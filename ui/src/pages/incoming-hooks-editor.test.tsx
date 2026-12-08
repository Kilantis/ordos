import { useState } from "react";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { IncomingTriggersEditor } from "./workflows";
import type { TriggerDefinitions } from "./hook-triggers";
import type { TriggerSubscription } from "../api/api";

afterEach(cleanup);

const hooks: TriggerDefinitions = {
  forge: {
    path: "/api/v1/hooks/forge",
    proof: { type: "none" },
    triggers: {
      opened: { when: 'body.action == "opened"', identifier: "body.number" },
      tagged: { when: 'body.action == "tagged"', identifier: "body.tag" },
    },
  },
};

function Editor() {
  const [subscriptions, setSubscriptions] = useState<TriggerSubscription[]>(
    [],
  );
  return (
    <IncomingTriggersEditor
      hooks={hooks}
      subscriptions={subscriptions}
      steps={["build", "deploy"]}
      editable
      change={setSubscriptions}
    />
  );
}

function choose(name: string, option: string) {
  fireEvent.click(screen.getByRole("combobox", { name }));
  fireEvent.click(screen.getByRole("option", { name: option }));
}

test("adding an incoming trigger subscribes to the first endpoint and trigger", () => {
  render(<Editor />);
  expect(screen.getByText("No incoming trigger configured.")).toBeDefined();
  fireEvent.click(screen.getByRole("button", { name: "Add incoming trigger" }));
  expect(
    screen.getByRole("combobox", { name: "Trigger 1 endpoint" }).textContent,
  ).toContain("forge");
  expect(
    screen.getByRole("combobox", { name: "Trigger 1 trigger" }).textContent,
  ).toContain("opened");
  choose("Trigger 1 trigger", "tagged");
  expect(
    screen.getByRole("combobox", { name: "Trigger 1 trigger" }).textContent,
  ).toContain("tagged");
  choose("Trigger 1 entry step", "deploy");
  expect(
    screen.getByRole("combobox", { name: "Trigger 1 entry step" }).textContent,
  ).toContain("deploy");
  fireEvent.click(screen.getByRole("button", { name: "Remove trigger 1" }));
  expect(screen.getByText("No incoming trigger configured.")).toBeDefined();
});

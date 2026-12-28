import { expect, test } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { renderPage } from "../testing/render";
import { findRunId, findAttemptIds } from "../testing/live";

async function pushAttempts(): Promise<{ run: string; attempts: string[] }> {
  const run = await findRunId("tag", "v2-4-0");
  return { run, attempts: await findAttemptIds(run, "push") };
}

test("logs group output by executed command", async () => {
  const { run, attempts } = await pushAttempts();
  renderPage(`/runs/${run}/attempts/${attempts[0]}`);

  expect(await screen.findByText("Logs"), "the logs").toBeDefined();
  const command = await screen.findByRole("button", {
    name: /\$ echo "pushing"/,
  });
  expect(command.getAttribute("aria-expanded")).toBe("true");
  fireEvent.click(command);
  expect(command.getAttribute("aria-expanded")).toBe("false");
  fireEvent.click(command);
  await waitFor(() =>
    expect(
      (document.querySelector(".watch__body") as HTMLElement).textContent,
      "what the job wrote",
    ).toContain("pushing"),
  );
  expect(
    (document.querySelector(".watch__body") as HTMLElement).textContent,
    "the command that block of output belongs to",
  ).toContain('$ echo "pushing"');
  expect(
    await screen.findByText(/Log closed. All retained records are displayed./),
    "whether more is coming",
  ).toBeDefined();
});

test("commands appear in execution order", async () => {
  // The fetch job runs its commands to the end; the push job crashes its
  // worker, so whether its last command is recorded depends on timing.
  const run = await findRunId("feed", "nightly");
  const [attempt] = await findAttemptIds(run, "fetch");
  renderPage(`/runs/${run}/attempts/${attempt}`);

  await screen.findByText("Log closed. All retained records are displayed.");
  const listed = Array.from(
    document.querySelectorAll(".command-log__heading code"),
  ).map((one) => one.textContent);
  expect(listed, "the commands, in order").toStrictEqual([
    '$ echo "read the feed"',
    '$ test "$LEVEL" = step && test "$PROJECT" = test && test "$LOCAL" = job',
    "$ cat",
  ]);
});

test("attempt details show its image and exit status", async () => {
  const { run, attempts } = await pushAttempts();
  renderPage(`/runs/${run}/attempts/${attempts[0]}`);

  fireEvent.click(await screen.findByRole("tab", { name: "Details" }));
  const card = await screen.findByRole("region", { name: "Attempt details" });
  expect(within(card).getByText("busybox:latest"), "the image").toBeDefined();
  expect(within(card).getByText("tag/v2-4-0"), "the element").toBeDefined();
  expect(within(card).getByText(/worker-lost/), "how it ended").toBeDefined();
});

test("attempt details show implicit reads and explicit denials", async () => {
  const { run, attempts } = await pushAttempts();
  renderPage(`/runs/${run}/attempts/${attempts[0]}`);
  fireEvent.click(await screen.findByRole("tab", { name: "Details" }));
  const access = await screen.findByRole("region", { name: "Context access" });
  const read = within(access).getByRole("heading", { name: "Read" }).parentElement!;
  const grant = (name: string) => within(read).getByText(name).nextElementSibling?.textContent;
  expect(grant("Element entries")).toBe("Allowed");
  expect(grant("Knowledge")).toBe("None");
  expect(grant("Build cache")).toBe("None");
});

test("attempts show the recorded count without per-job controls", async () => {
  const { run, attempts } = await pushAttempts();
  renderPage(`/runs/${run}/attempts/${attempts[0]}`);

  const tabs = await screen.findByRole("tablist", { name: "Attempts" });
  await waitFor(() => expect(within(tabs).getAllByRole("tab")).toHaveLength(2));
  expect(
    screen.queryByRole("button", { name: "Retry now" }),
    "a retry of one job",
  ).toBeNull();
  expect(
    screen.queryByRole("button", { name: "Cancel the job" }),
    "a cancel of one job",
  ).toBeNull();
});

test("choosing another attempt opens that attempt", async () => {
  const { run, attempts } = await pushAttempts();
  renderPage(`/runs/${run}/attempts/${attempts[0]}`);

  expect(
    await screen.findByText(/attempt 1 of step visit/),
    "the attempt opened",
  ).toBeDefined();

  fireEvent.click(await screen.findByRole("tab", { name: /Attempt 2 / }));
  await waitFor(() =>
    expect(
      screen
        .getByRole("tab", { name: /Attempt 2 / })
        .getAttribute("aria-selected"),
    ).toBe("true"),
  );
  expect(
    await screen.findByText(/attempt 2 of step visit/),
    "the attempt now open",
  ).toBeDefined();
});

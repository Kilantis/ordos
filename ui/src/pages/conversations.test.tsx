import { afterEach, beforeEach, expect, test, vi } from "vitest";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { ReactElement } from "react";
import type { Conversation, StoredMessage } from "../api/conversations";
import { clearPagePositions } from "../parts/pagination";
import { withRouter } from "../testing/router";
import { ConversationPage } from "./conversation";
import {
  Conversations,
  ElementConversations,
  RunConversations,
  readConversationSelection,
} from "./conversations";

const navigate = vi.hoisted(() => vi.fn());
vi.mock("@tanstack/react-router", async (original) => ({
  ...(await original<typeof import("@tanstack/react-router")>()),
  useNavigate: () => navigate,
}));

HTMLDialogElement.prototype.showModal ??= function () {
  this.open = true;
};
HTMLDialogElement.prototype.close ??= function () {
  this.open = false;
};

beforeEach(clearPagePositions);
afterEach(() => {
  cleanup();
  navigate.mockReset();
  vi.unstubAllGlobals();
});

const collected: Conversation = {
  id: "c1",
  source: "acp",
  title: "Fix the build",
  agent: "coder 1.0",
  author: "wf:build:code",
  elementType: "ticket",
  elementId: "T-1",
  runId: "r1",
  workflow: "build",
  step: "work",
  job: "code",
  jobRunId: "j1",
  createdAt: "2026-12-01T10:00:00Z",
  updatedAt: "2026-12-01T10:05:00Z",
  messages: 4,
  bytes: 2048,
  closed: true,
  stopReason: "end_turn",
  truncated: false,
};

const reader = ["conversations.list", "conversations.get", "runs.get"];

function draw(
  page: ReactElement,
  {
    permissions = reader,
    about = collected,
    pages = [] as StoredMessage[][],
  } = {},
) {
  const calls: { method: string; url: URL; body?: any }[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string, options?: RequestInit) => {
      const url = new URL(path, "http://localhost");
      if (url.pathname.endsWith("/auth/me"))
        return Response.json({ permissions });
      const body = options?.body
        ? JSON.parse(options.body as string)
        : undefined;
      calls.push({ method: options?.method ?? "GET", url, body });
      if (options?.method === "POST")
        return Response.json({ ...about, id: "c2" }, { status: 201 });
      if (url.pathname.endsWith("/messages")) {
        const after = Number(url.searchParams.get("after"));
        const items =
          pages.find((page) => (page[0]?.number ?? 0) > after) ?? [];
        return Response.json({
          items,
          next: items.at(-1)?.number ?? after,
          closed: about.closed,
        });
      }
      if (url.pathname.endsWith("/conversations"))
        return Response.json({ items: [about], nextPageToken: "next" });
      return Response.json(about);
    }),
  );
  const cache = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  render(
    withRouter(
      <QueryClientProvider client={cache}>{page}</QueryClientProvider>,
    ),
  );
  return calls;
}

test("a conversation shows its messages in order, tools and thoughts closed", async () => {
  draw(<ConversationPage id="c1" />, {
    pages: [
      [
        { number: 1, role: "user", text: "Fix <it>." },
        { number: 2, role: "thought", text: "The test fails." },
      ],
      [
        {
          number: 3,
          role: "tool",
          tool: { title: "Run tests", status: "failed", output: "1 failed" },
        },
        { number: 4, role: "agent", text: "It is **fixed**.", truncated: true },
      ],
    ],
  });
  expect((await screen.findByText("fixed")).tagName).toBe("STRONG");
  const list = screen.getByRole("region", { name: "Messages" });
  const messages = within(list).getAllByRole("listitem");
  expect(messages).toHaveLength(4);
  expect(within(messages[0]).getByText("Fix <it>.")).toBeDefined();
  const tool = within(messages[2]).getByRole("button");
  expect(tool.textContent).toContain("Run tests");
  expect(tool.textContent).toContain("failed");
  expect(tool.getAttribute("aria-expanded")).toBe("false");
  fireEvent.click(tool);
  expect(within(messages[2]).getByText("1 failed")).toBeDefined();
  expect(within(messages[3]).getByText(/message was truncated/)).toBeDefined();
  const facts = screen.getByRole("region", { name: "About this conversation" });
  expect(within(facts).getByText("Finished")).toBeDefined();
  expect(
    (await within(facts).findByRole("link")).getAttribute("href"),
  ).toBe("/runs/r1/attempts/j1");
});

test("an open conversation is followed until it ends", async () => {
  const about = { ...collected, closed: false, stopReason: undefined };
  const pages: StoredMessage[][] = [
    [{ number: 1, role: "agent", text: "Starting." }],
  ];
  draw(<ConversationPage id="c1" />, { about, pages });
  await screen.findByText("Starting.");
  expect(screen.getByText("The agent is working…")).toBeDefined();
  expect(screen.getByText("In progress")).toBeDefined();
  pages.push([{ number: 2, role: "agent", text: "Done." }]);
  about.closed = true;
  await screen.findByText("Done.", undefined, { timeout: 4000 });
  await waitFor(() =>
    expect(screen.queryByText("The agent is working…")).toBeNull(),
  );
});

test("the list filters by its address and pages", async () => {
  const calls = draw(
    <Conversations selection={{ elementType: "ticket", q: "build" }} />,
  );
  const link = await screen.findByRole("link", { name: "Fix the build" });
  expect(link.getAttribute("href")).toBe("/conversations/c1");
  expect(calls[0].url.search).toBe(
    "?elementType=ticket&q=build&pageSize=50",
  );
  fireEvent.click(screen.getByRole("button", { name: /next/i }));
  await waitFor(() => expect(calls).toHaveLength(2));
  expect(calls[1].url.searchParams.get("pageToken")).toBe("next");
  expect(
    screen.queryByRole("button", { name: "Upload a conversation" }),
  ).toBeNull();
  expect(readConversationSelection({ source: "other", run: 12 })).toEqual({
    run: "12",
  });
});

test("an upload is attached to the element of the page", async () => {
  const calls = draw(
    <ElementConversations elementType="ticket" elementId="T-1" />,
    { permissions: [...reader, "conversations.create"] },
  );
  fireEvent.click(
    await screen.findByRole("button", { name: "Upload a conversation" }),
  );
  const form = within(await screen.findByRole("dialog"));
  const send = form.getByRole("button", {
    name: "Upload",
  }) as HTMLButtonElement;
  expect(send.disabled).toBe(true);
  fireEvent.change(form.getByLabelText(/^Title/), {
    target: { value: "By hand" },
  });
  const choose = (name: string, content: string) =>
    fireEvent.change(form.getByLabelText(/^Choose /), {
      target: { files: [new File([content], name)] },
    });
  choose("chat.json", "{");
  fireEvent.click(send);
  await form.findByText(
    "chat.json is not UTF-8 text, or not valid JSON for a file of messages.",
  );
  choose("chat.jsonl", '{"role":"agent","text":"Done."}\n');
  fireEvent.click(send);
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(calls.filter((call) => call.method === "POST")).toMatchObject([
    {
      body: {
        title: "By hand",
        elementType: "ticket",
        elementId: "T-1",
        messages: [{ role: "agent", text: "Done." }],
      },
    },
  ]);
  expect(navigate).not.toHaveBeenCalled();
});

test("a list-only role sees run conversations scoped to the element type", async () => {
  const calls = draw(
    <RunConversations run="r1" elementType="ticket" active={false} />,
    { permissions: ["conversations.list"] },
  );
  await screen.findByText("Fix the build");
  expect(calls[0].url.searchParams.get("elementType")).toBe("ticket");
  expect(calls[0].url.searchParams.get("run")).toBe("r1");
  expect(screen.queryByRole("link", { name: "Fix the build" })).toBeNull();
});

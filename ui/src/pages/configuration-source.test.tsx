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
import type { ReactElement } from "react";
import { ConfigurationSource } from "./configuration-source";
import { ConfigurationTransfer } from "./configuration-transfer";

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

const plan = {
  revision: "preview-revision",
  applied: false,
  changes: [
    { subject: "parameters", name: "channel", change: "updated" },
    { subject: "parameters", name: "stale", change: "removed" },
    { subject: "parameters", name: "region", change: "unchanged" },
  ],
  missing: [],
};

// Serves the configuration API, recording each sync request.
function serve(syncs: unknown[]) {
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, options?: RequestInit) => {
      if (url.includes("/configuration/files"))
        return Response.json({
          files: {
            "parameters.yaml":
              "type: parameters\nparameters:\n  channel: '#old'\n  stale: x\n",
          },
        });
      if (url.endsWith("/configuration:sync")) {
        const body = JSON.parse(String(options?.body));
        syncs.push(body);
        return Response.json(body.dryRun ? plan : { ...plan, applied: true });
      }
      throw new Error(`Unexpected request ${url}`);
    }),
  );
}

function shown(element: ReactElement) {
  return render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      {element}
    </QueryClientProvider>,
  );
}

test("saving a page's YAML reviews the changes and leaves out the unchecked ones", async () => {
  const syncs: unknown[] = [];
  serve(syncs);
  let refreshed = 0;
  shown(
    <ConfigurationSource
      subject="parameters"
      editable
      applied={() => refreshed++}
    />,
  );
  const source = await screen.findByLabelText("Content of parameters.yaml");
  const edited = "type: parameters\nparameters:\n  channel: '#builds'\n";
  fireEvent.change(source, { target: { value: edited } });
  fireEvent.click(screen.getByRole("button", { name: "Review the changes" }));
  const dialog = within(
    await screen.findByRole("dialog", { name: "Changes to apply" }),
  );
  expect(syncs[0]).toEqual({
    files: { "parameters.yaml": edited },
    replace: true,
    dryRun: true,
  });
  expect(
    dialog.getByText("1 unchanged, 0 kept without a new value."),
  ).toBeDefined();
  fireEvent.click(dialog.getByRole("checkbox", { name: "Parameter · stale" }));
  fireEvent.click(dialog.getByRole("button", { name: "Apply 1 change" }));
  await screen.findByText("Configuration applied.");
  expect(syncs[1]).toEqual({
    files: { "parameters.yaml": edited },
    replace: true,
    ignore: ["parameters/stale"],
    expectedRevision: "preview-revision",
  });
  expect(refreshed).toBe(1);
});

test("secrets show their file read only", async () => {
  serve([]);
  shown(<ConfigurationSource subject="secrets" editable={false} />);
  const source = (await screen.findByLabelText(
    "Content of parameters.yaml",
  )) as HTMLTextAreaElement;
  expect(source.readOnly).toBe(true);
  expect(
    screen.queryByRole("button", { name: "Review the changes" }),
  ).toBeNull();
  expect(screen.getByText(/values cannot be read back/)).toBeDefined();
});

test("an import sends its files and .env, then applies the reviewed changes", async () => {
  const syncs: unknown[] = [];
  serve(syncs);
  shown(<ConfigurationTransfer />);
  expect(
    screen
      .getByRole("link", { name: "Export the configuration" })
      .getAttribute("href"),
  ).toMatch(/\/api\/v1\/configuration:export$/);
  fireEvent.click(
    screen.getByRole("button", { name: "Import a configuration" }),
  );
  const importing = within(
    await screen.findByRole("dialog", { name: "Import a configuration" }),
  );
  const yaml = new File(["type: parameters\nparameters: {}\n"], "parameters.yaml");
  const env = new File(["GITLAB_TOKEN=glpat-1\n"], ".env");
  fireEvent.change(
    importing.getByLabelText("Configuration files (ZIP or YAML)"),
    {
      target: { files: [yaml] },
    },
  );
  fireEvent.change(importing.getByLabelText(".env file (optional)"), {
    target: { files: [env] },
  });
  fireEvent.click(importing.getByRole("checkbox", { name: /^Replace/ }));
  fireEvent.click(
    importing.getByRole("button", { name: "Review the changes" }),
  );
  const review = within(
    await screen.findByRole("dialog", { name: "Changes to apply" }),
  );
  expect(syncs[0]).toEqual({
    files: { "parameters.yaml": "type: parameters\nparameters: {}\n" },
    envFile: "GITLAB_TOKEN=glpat-1\n",
    replace: true,
    dryRun: true,
  });
  fireEvent.click(review.getByRole("button", { name: "Apply 2 changes" }));
  await waitFor(() => expect(syncs).toHaveLength(2));
  expect(syncs[1]).toEqual({
    files: { "parameters.yaml": "type: parameters\nparameters: {}\n" },
    envFile: "GITLAB_TOKEN=glpat-1\n",
    replace: true,
    ignore: [],
    expectedRevision: "preview-revision",
  });
  await screen.findByText("Configuration imported.");
});

test("a sync that applies nothing preserves the edited configuration", async () => {
  serve([]);
  const original = globalThis.fetch;
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, options?: RequestInit) => {
      if (url.endsWith("/configuration:sync")) {
        const body = JSON.parse(String(options?.body));
        if (!body.dryRun)
          return Response.json({
            changes: [],
            missing: [
              { subject: "parameters", name: "token", problem: "no value" },
            ],
            applied: false,
          });
      }
      return original(url, options);
    }),
  );
  const refreshed = vi.fn();
  shown(
    <ConfigurationSource subject="parameters" editable applied={refreshed} />,
  );
  const source = await screen.findByLabelText("Content of parameters.yaml");
  const edited = "type: parameters\nparameters: {channel: changed}\n";
  fireEvent.change(source, { target: { value: edited } });
  fireEvent.click(screen.getByRole("button", { name: "Review the changes" }));
  const dialog = within(
    await screen.findByRole("dialog", { name: "Changes to apply" }),
  );
  fireEvent.click(dialog.getByRole("button", { name: "Apply 2 changes" }));
  await screen.findByText("Nothing was applied.");
  expect((source as HTMLTextAreaElement).value).toBe(edited);
  expect(refreshed).not.toHaveBeenCalled();
});

test("a file read failure stays in the import dialog", async () => {
  serve([]);
  shown(<ConfigurationTransfer />);
  fireEvent.click(
    screen.getByRole("button", { name: "Import a configuration" }),
  );
  const importing = within(
    await screen.findByRole("dialog", { name: "Import a configuration" }),
  );
  const file = new File([""], "parameters.yaml");
  file.text = async () => {
    throw new Error("The selected file could not be read.");
  };
  fireEvent.change(
    importing.getByLabelText("Configuration files (ZIP or YAML)"),
    { target: { files: [file] } },
  );
  fireEvent.click(
    importing.getByRole("button", { name: "Review the changes" }),
  );
  expect(await importing.findByRole("alert")).toHaveProperty(
    "textContent",
    "The selected file could not be read.",
  );
});

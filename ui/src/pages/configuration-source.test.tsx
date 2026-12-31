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
    {
      subject: "parameters",
      name: "image",
      change: "kept",
      usedBy: ["workflows/build"],
    },
  ],
  missing: [],
};

// Serves the configuration API, recording each request to apply.
function serve(requests: unknown[]) {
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
      if (url.endsWith("/configuration:apply")) {
        const body = JSON.parse(String(options?.body));
        requests.push(body);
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
  const requests: unknown[] = [];
  serve(requests);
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
  expect(requests[0]).toEqual({
    files: { "parameters.yaml": edited },
    prune: true,
    dryRun: true,
  });
  expect(
    dialog.getByText("1 unchanged, 0 kept without a new value."),
  ).toBeDefined();
  expect(
    dialog
      .getByText("These entries are not deleted, because they are still used:")
      .parentElement?.textContent,
  ).toContain("Parameter · image : workflows/build");
  fireEvent.click(dialog.getByRole("checkbox", { name: "Parameter · stale" }));
  fireEvent.click(dialog.getByRole("button", { name: "Apply 1 change" }));
  await screen.findByText("Configuration applied.");
  expect(requests[1]).toEqual({
    files: { "parameters.yaml": edited },
    prune: true,
    ignore: ["parameters/stale", "parameters/image"],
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
  const requests: unknown[] = [];
  serve(requests);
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
    importing.getByLabelText("Configuration files (ZIP, tar.gz, YAML or JSON)"),
    {
      target: { files: [yaml] },
    },
  );
  fireEvent.change(importing.getByLabelText(".env file (optional)"), {
    target: { files: [env] },
  });
  fireEvent.click(importing.getByRole("checkbox", { name: /^Also delete/ }));
  fireEvent.click(
    importing.getByRole("button", { name: "Review the changes" }),
  );
  const review = within(
    await screen.findByRole("dialog", { name: "Changes to apply" }),
  );
  expect(requests[0]).toEqual({
    files: { "parameters.yaml": "type: parameters\nparameters: {}\n" },
    envFile: "GITLAB_TOKEN=glpat-1\n",
    prune: true,
    dryRun: true,
  });
  fireEvent.click(review.getByRole("button", { name: "Apply 2 changes" }));
  await waitFor(() => expect(requests).toHaveLength(2));
  expect(requests[1]).toEqual({
    files: { "parameters.yaml": "type: parameters\nparameters: {}\n" },
    envFile: "GITLAB_TOKEN=glpat-1\n",
    prune: true,
    ignore: ["parameters/image"],
    expectedRevision: "preview-revision",
  });
  await screen.findByText("Configuration imported.");
});

test("an apply that changes nothing preserves the edited configuration", async () => {
  serve([]);
  const original = globalThis.fetch;
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, options?: RequestInit) => {
      if (url.endsWith("/configuration:apply")) {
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
  file.arrayBuffer = async () => {
    throw new Error("The selected file could not be read.");
  };
  fireEvent.change(
    importing.getByLabelText("Configuration files (ZIP, tar.gz, YAML or JSON)"),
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

test("two files with the same name cannot overwrite each other before review", async () => {
  const requests: unknown[] = [];
  serve(requests);
  shown(<ConfigurationTransfer />);
  fireEvent.click(screen.getByRole("button", { name: "Import a configuration" }));
  const importing = within(
    await screen.findByRole("dialog", { name: "Import a configuration" }),
  );
  fireEvent.change(
    importing.getByLabelText("Configuration files (ZIP, tar.gz, YAML or JSON)"),
    {
      target: {
        files: [
          new File(["type: secrets"], "project.yaml"),
          new File(["type: parameters"], "project.yaml"),
        ],
      },
    },
  );
  fireEvent.click(importing.getByRole("button", { name: "Review the changes" }));
  expect((await importing.findByRole("alert")).textContent).toContain(
    "Two files are named project.yaml",
  );
  expect(requests).toEqual([]);
});

test("an invalid UTF-8 secret never reaches the preview", async () => {
  const requests: unknown[] = [];
  serve(requests);
  shown(<ConfigurationTransfer />);
  fireEvent.click(screen.getByRole("button", { name: "Import a configuration" }));
  const importing = within(await screen.findByRole("dialog"));
  fireEvent.change(importing.getByLabelText("Configuration files (ZIP, tar.gz, YAML or JSON)"), {
    target: { files: [new File(["type: secrets"], "secrets.yaml")] },
  });
  fireEvent.change(importing.getByLabelText(".env file (optional)"), {
    target: { files: [new File(["TOKEN=", new Uint8Array([255])], ".env")] },
  });
  fireEvent.click(importing.getByRole("button", { name: "Review the changes" }));
  await waitFor(() => expect(requests.length || importing.queryByRole("alert")).toBeTruthy());
  expect(requests).toEqual([]);
});

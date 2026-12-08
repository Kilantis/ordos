import { expect, onTestFinished, test, vi } from "vitest";

const mocks = vi.hoisted(() => {
  const fill = vi.fn();
  const page = {
    goto: vi.fn(),
    getByLabel: vi.fn(() => ({ fill })),
    getByRole: vi.fn(() => ({ click: vi.fn() })),
    waitForURL: vi.fn(),
    waitForLoadState: vi.fn(),
    screenshot: vi.fn(),
  };
  return {
    page,
    spawn: vi.fn(() => ({ kill: vi.fn() })),
    execFileSync: vi.fn(() =>
      "running http://127.0.0.1:19099 origin=http://127.0.0.1:19099 operator=reviewer password=example",
    ),
    launch: vi.fn(async () => ({
      newContext: async () => ({ newPage: async () => page }),
      close: vi.fn(),
    })),
  };
});

vi.mock("node:child_process", () => ({ ...mocks, default: mocks }));
vi.mock("node:fs", () => {
  const fs = { mkdirSync: vi.fn() };
  return { ...fs, default: fs };
});
vi.mock("playwright-core", () => ({ chromium: { launch: mocks.launch } }));

test("screenshots sign in to the selected project through the Vite proxy", async () => {
  const argv = process.argv;
  const exitListeners = process.listeners("exit");
  onTestFinished(() => {
    process.argv = argv;
    for (const listener of process.listeners("exit")) {
      if (!exitListeners.includes(listener)) process.removeListener("exit", listener);
    }
    vi.unstubAllGlobals();
  });
  process.argv = ["node", "look.mjs", "/runs"];
  vi.stubGlobal("fetch", vi.fn(async () => ({})));
  const script = "../../tools/look.mjs";
  await import(script);

  expect(mocks.spawn).toHaveBeenCalledWith(
    "npx",
    expect.any(Array),
    expect.objectContaining({
      env: expect.objectContaining({
        ORDOS_SERVER: "http://127.0.0.1:19099",
        ORDOS_ORIGIN: "http://127.0.0.1:19099",
      }),
    }),
  );
  expect(mocks.page.getByLabel).toHaveBeenCalledWith("Username", { exact: true });
  expect(mocks.page.getByLabel).toHaveBeenCalledWith("Password", { exact: true });
  expect(mocks.page.goto).toHaveBeenCalledWith("http://127.0.0.1:5199/runs");
  expect(mocks.page.screenshot).toHaveBeenCalledOnce();
});

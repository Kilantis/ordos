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
    listen: vi.fn(),
    close: vi.fn(),
    execFileSync: vi.fn(() =>
      "running http://127.0.0.1:19099 origin=http://127.0.0.1:19099 operator=reviewer password=example",
    ),
    launch: vi.fn(async () => ({
      newContext: async () => ({ newPage: async () => page }),
      close: vi.fn(),
    })),
  };
});

vi.mock("vite", () => ({
  createServer: vi.fn(async () => ({
    listen: mocks.listen,
    close: mocks.close,
    httpServer: { address: () => ({ port: 43127 }) },
  })),
}));
vi.mock("node:child_process", () => ({ ...mocks, default: mocks }));
vi.mock("node:fs", () => {
  const fs = { mkdirSync: vi.fn() };
  return { ...fs, default: fs };
});
vi.mock("playwright-core", () => ({ chromium: { launch: mocks.launch } }));

test("screenshots sign in to the selected project through the Vite proxy", async () => {
  const argv = process.argv;
  vi.stubEnv("ORDOS_SERVER", undefined);
  vi.stubEnv("ORDOS_ORIGIN", undefined);
  onTestFinished(() => {
    process.argv = argv;
    vi.unstubAllEnvs();
  });
  process.argv = ["node", "look.mjs", "/runs"];
  const script = "../../tools/look.mjs";
  await import(script);

  expect(process.env.ORDOS_SERVER).toBe("http://127.0.0.1:19099");
  expect(process.env.ORDOS_ORIGIN).toBe("http://127.0.0.1:19099");
  expect(mocks.listen).toHaveBeenCalledOnce();
  expect(mocks.close).toHaveBeenCalledOnce();
  expect(mocks.page.getByLabel).toHaveBeenCalledWith("Username", { exact: true });
  expect(mocks.page.getByLabel).toHaveBeenCalledWith("Password", { exact: true });
  expect(mocks.page.goto).toHaveBeenCalledWith("http://127.0.0.1:43127/runs");
  expect(mocks.page.screenshot).toHaveBeenCalledOnce();
});

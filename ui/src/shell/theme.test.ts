import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { saveTheme, readTheme, applyTheme } from "./theme";

function setSystemTheme(dark: boolean): void {
  vi.stubGlobal("matchMedia", (query: string) => ({
    matches: query === "(prefers-color-scheme: dark)" && dark,
    media: query,
  }));
}

beforeEach(() => {
  window.localStorage.clear();
  delete document.documentElement.dataset.theme;
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

test("the saved theme overrides the system preference", () => {
  for (const dark of [true, false]) {
    setSystemTheme(dark);
    for (const choice of ["light", "dark"] as const) {
      saveTheme(choice);
      expect(readTheme()).toBe(choice);
    }
  }
});

test("the system preference applies when no theme is saved", () => {
  setSystemTheme(true);
  expect(readTheme()).toBe("dark");
  setSystemTheme(false);
  expect(readTheme()).toBe("light");
});

test("invalid saved themes fall back to the system preference", () => {
  setSystemTheme(true);
  for (const invalidTheme of ["", "Dark", "graphite", "null"]) {
    window.localStorage.setItem("ordos-theme", invalidTheme);
    expect(readTheme(), invalidTheme).toBe("dark");
  }
});

test("only saveTheme persists a change", () => {
  setSystemTheme(false);
  applyTheme("dark");
  expect(document.documentElement.dataset.theme).toBe("dark");
  expect(window.localStorage.getItem("ordos-theme")).toBeNull();

  saveTheme("dark");
  expect(window.localStorage.getItem("ordos-theme")).toBe("dark");
});

test("theme selection still works when browser storage is blocked", () => {
  setSystemTheme(true);
  vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => {
    throw new Error("blocked");
  });
  vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
    throw new Error("blocked");
  });
  expect(readTheme()).toBe("dark");
  expect(() => saveTheme("light")).not.toThrow();
  expect(document.documentElement.dataset.theme).toBe("light");
});

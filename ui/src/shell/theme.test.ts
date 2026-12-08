import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { saveTheme, readTheme, applyTheme } from "./theme";

function set(dark: boolean): void {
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

test("the theme chosen on this browser is the one a page is read in", () => {
  for (const dark of [true, false]) {
    set(dark);
    for (const choice of ["light", "dark"] as const) {
      saveTheme(choice);
      expect(
        readTheme(),
        `chosen() where ${choice} was chosen on a machine set to dark: ${dark}`,
      ).toBe(choice);
    }
  }
});

test("a browser where nobody chose is read in what the machine is set to", () => {
  set(true);
  expect(
    readTheme(),
    "chosen() on a machine set to dark, nobody having chosen",
  ).toBe("dark");
  set(false);
  expect(
    readTheme(),
    "chosen() on a machine set to light, nobody having chosen",
  ).toBe("light");
});

test("what was kept and is not a theme is no choice at all", () => {
  set(true);
  for (const invalidTheme of ["", "Dark", "graphite", "null"]) {
    window.localStorage.setItem("ordos-theme", invalidTheme);
    expect(
      readTheme(),
      `chosen() where ${JSON.stringify(invalidTheme)} was kept`,
    ).toBe("dark");
  }
});

test("drawing in a theme keeps nothing and choosing one keeps it", () => {
  set(false);

  applyTheme("dark");
  expect(
    document.documentElement.dataset.theme,
    "what the document is drawn in",
  ).toBe("dark");
  expect(
    window.localStorage.getItem("ordos-theme"),
    "what was kept by drawing alone",
  ).toBe(null);

  saveTheme("dark");
  expect(
    window.localStorage.getItem("ordos-theme"),
    "what was kept by choosing",
  ).toBe("dark");
});

test("theme selection still works when browser storage is blocked", () => {
  set(true);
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

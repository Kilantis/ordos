import { expect, test } from "vitest";
import { setLanguage } from "../../design-system/src/i18n";
import {
  formatBytes,
  formatDuration,
  formatMinute,
  formatPercent,
  formatTokens,
} from "./format";

test("durations use at most two units", () => {
  const cases: [number, string][] = [
    [0, "0s"],
    [4, "4s"],
    [59, "59s"],
    [60, "1m 00s"],
    [72, "1m 12s"],
    [362, "6m 02s"],
    [700, "11m 40s"],
    [3599, "59m 59s"],
    [3600, "1h 00m"],
    [15120, "4h 12m"],
    [112800, "31h 20m"],
    [187200, "2d 04h"],
  ];
  for (const [seconds, expected] of cases) {
    expect(formatDuration(seconds), `formatDuration(${seconds})`).toBe(expected);
  }
});

test("the smaller unit of a duration is padded and the larger is not", () => {
  expect(formatDuration(122), "formatDuration(122)").toBe("2m 02s");
  expect(formatDuration(3960), "formatDuration(3960)").toBe("1h 06m");
});

test("token counts use thousands and millions, preserving zero", () => {
  const cases: [number, string][] = [
    [0, "0"],
    [612000, "612 k"],
    [98000, "98 k"],
    [999499, "999 k"],
    [1100000, "1.1 M"],
    [4900000, "4.9 M"],
  ];
  for (const [count, expected] of cases) {
    expect(formatTokens(count), `tokens(${count})`).toBe(expected);
  }
});

test("percentages round to whole numbers", () => {
  expect(formatPercent(0), "share(0)").toBe("0%");
  expect(formatPercent(0.344), "share(0.344)").toBe("34%");
  expect(formatPercent(1), "share(1)").toBe("100%");
});

test("invalid timestamps display a dash", () => {
  expect(formatMinute("not a moment"), 'minute("not a moment")').toBe("—");
});

test("sizes are written in the unit that keeps them readable", () => {
  expect(formatBytes(512)).toBe("512 B");
  expect(formatBytes(2048)).toBe("2.0 KiB");
  expect(formatBytes(1024 * 1024 * 3.5)).toBe("3.5 MiB");
  expect(formatBytes(1024 * 1024 * 40)).toBe("40 MiB");
});

test("French uses French units and decimal commas", () => {
  setLanguage("fr");
  try {
    expect(formatDuration(72)).toBe("1\u00a0min 12\u00a0s");
    expect(formatDuration(187200)).toBe("2\u00a0j 04\u00a0h");
    expect(formatBytes(512)).toBe("512 o");
    expect(formatBytes(1024 * 1024 * 3.5)).toBe("3,5 Mio");
    expect(formatTokens(1100000)).toBe("1,1 M");
  } finally {
    setLanguage("en");
  }
});

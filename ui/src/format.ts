// Decimal prices and costs stay as strings. Number conversion is only for display.
import type { Element } from "./api/api";
import {
  currentLanguage,
  currentLocale,
  defineMessages,
} from "../../design-system/src/i18n";

const units = defineMessages({
  en: {
    bytes: (unit: number) => ["B", "KiB", "MiB", "GiB", "TiB"][unit],
    seconds: "s",
    minutes: "m",
    hours: "h",
    days: "d",
  },
  fr: {
    bytes: (unit) => ["o", "Kio", "Mio", "Gio", "Tio"][unit],
    seconds: "\u00a0s",
    minutes: "\u00a0min",
    hours: "\u00a0h",
    days: "\u00a0j",
  },
});

function decimal(value: number): string {
  return value.toLocaleString(currentLocale(), {
    minimumFractionDigits: 1,
    maximumFractionDigits: 1,
  });
}

// The arm of each experiment, by experiment.
export function formatArms(arms: Record<string, string>): string {
  return Object.keys(arms)
    .sort()
    .map((experiment) => `${experiment} = ${arms[experiment]}`)
    .join(", ");
}

export function formatElement(element: Element): string {
  return `${element.type}/${element.id}`;
}

export function formatBytes(size: number): string {
  const name = units[currentLanguage()].bytes;
  if (size < 1024) return `${size} ${name(0)}`;
  let value = size / 1024;
  let unit = 1;
  while (value >= 1024 && unit < 4) {
    value /= 1024;
    unit += 1;
  }
  return `${value < 10 ? decimal(value) : Math.round(value)} ${name(unit)}`;
}

export function displayNumber(value: string | undefined): number {
  const number = Number(value ?? "0");
  return Number.isFinite(number) ? number : 0;
}

export function formatCosts(costs: { [currency: string]: string }): string {
  const formatted = Object.entries(costs).map(
    ([currency, cost]) => `${cost} ${currency}`,
  );
  return formatted.length === 0 ? "—" : formatted.join(" · ");
}

export function elapsedSeconds(
  from: string | undefined,
  to?: string,
): number | undefined {
  if (from === undefined) {
    return undefined;
  }
  const start = Date.parse(from);
  if (Number.isNaN(start)) {
    return undefined;
  }
  const end = to === undefined ? Date.now() : Date.parse(to);
  if (!Number.isFinite(end)) return undefined;
  return Math.max(0, Math.round((end - start) / 1000));
}

export function formatDuration(seconds: number): string {
  const unit = units[currentLanguage()];
  if (seconds < 60) {
    return `${Math.round(seconds)}${unit.seconds}`;
  }
  if (seconds < 3600) {
    return `${Math.floor(seconds / 60)}${unit.minutes} ${pad(Math.floor(seconds % 60))}${unit.seconds}`;
  }
  if (seconds < 48 * 3600) {
    return `${Math.floor(seconds / 3600)}${unit.hours} ${pad(Math.floor((seconds % 3600) / 60))}${unit.minutes}`;
  }
  return `${Math.floor(seconds / 86400)}${unit.days} ${pad(Math.floor((seconds % 86400) / 3600))}${unit.hours}`;
}

export function formatTokens(count: number): string {
  if (count < 1000) {
    return String(count);
  }
  if (count < 1000000) {
    return `${Math.round(count / 1000)} k`;
  }
  return `${decimal(count / 1000000)} M`;
}

export function formatPercent(fraction: number): string {
  return `${Math.round(fraction * 100)}%`;
}

export function formatTime(at: string): string {
  return formatClock(at, {
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
  });
}

export function formatDateTime(at: string): string {
  return formatClock(at, {
    year: "numeric",
    month: "short",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
  });
}

export function formatMinute(at: string): string {
  return formatClock(at, { hour: "2-digit", minute: "2-digit" });
}

function formatClock(at: string, options: Intl.DateTimeFormatOptions): string {
  const when = new Date(at);
  if (Number.isNaN(when.getTime())) {
    return "—";
  }
  return when.toLocaleTimeString(currentLocale(), {
    hourCycle: "h23",
    ...options,
  });
}

const moments = defineMessages({
  en: {
    at: (time: string) => `at ${time}`,
    on: (day: string, time: string) => `on ${day} at ${time}`,
  },
  fr: {
    at: (time) => `à ${time}`,
    on: (day, time) => `le ${day} à ${time}`,
  },
});

// The time of a moment, with its day and month when it is not today.
function momentParts(
  at: string,
  now: Date,
): { day?: string; time: string } | undefined {
  const when = new Date(at);
  if (Number.isNaN(when.getTime())) return undefined;
  const time = formatMinute(at);
  if (when.toDateString() === now.toDateString()) return { time };
  return {
    day: when.toLocaleDateString(currentLocale(), {
      day: "2-digit",
      month: "2-digit",
      ...(when.getFullYear() === now.getFullYear() ? {} : { year: "numeric" }),
    }),
    time,
  };
}

/** When something happened, in a sentence: "at 14:32", "on 13/10 at 14:32". */
export function formatWhen(at: string, now = new Date()): string {
  const parts = momentParts(at, now);
  if (parts === undefined) return "";
  const text = moments[currentLanguage()];
  return parts.day === undefined
    ? text.at(parts.time)
    : text.on(parts.day, parts.time);
}

/** A short moment: "14:32" today, "13/10 14:32" before. */
export function formatMoment(at: string, now = new Date()): string {
  const parts = momentParts(at, now);
  if (parts === undefined) return "—";
  return parts.day === undefined ? parts.time : `${parts.day} ${parts.time}`;
}

function pad(number: number): string {
  return number < 10 ? `0${number}` : String(number);
}

/** Costs by currency in the reader's language, such as "18,40 €" in French. */
export function formatMoney(costs: { [currency: string]: string }): string {
  const formatted = Object.entries(costs).map(([currency, cost]) => {
    try {
      return Number(cost).toLocaleString(currentLocale(), {
        style: "currency",
        currency,
      });
    } catch {
      return `${cost} ${currency}`;
    }
  });
  return formatted.length === 0 ? "—" : formatted.join(" · ");
}

/** How long ago a moment was, such as "il y a 9 h". */
export function formatRelative(at: string, now = Date.now()): string {
  const when = Date.parse(at);
  if (Number.isNaN(when)) return "—";
  const seconds = Math.round((when - now) / 1000);
  const format = new Intl.RelativeTimeFormat(currentLocale(), {
    numeric: "auto",
    style: "short",
  });
  const units: [Intl.RelativeTimeFormatUnit, number][] = [
    ["day", 86400],
    ["hour", 3600],
    ["minute", 60],
  ];
  for (const [unit, size] of units) {
    if (Math.abs(seconds) >= size) {
      return format.format(Math.trunc(seconds / size), unit);
    }
  }
  return format.format(seconds, "second");
}

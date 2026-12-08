// Dates travel as YYYY-MM-DD and times as HH:MM, in the office's time zone.

const parse = (iso: string) => new Date(`${iso}T12:00:00`);
const iso = (d: Date) =>
  `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;

export const today = () => iso(new Date());

export function addDays(date: string, n: number) {
  const d = parse(date);
  d.setDate(d.getDate() + n);
  return iso(d);
}

// longDate writes "Thursday 3 December 2026", shortDate "Thu 3 Dec".
export const longDate = (date: string) =>
  parse(date).toLocaleDateString("en-GB", { weekday: "long", day: "numeric", month: "long", year: "numeric" });
export const shortDate = (date: string) =>
  parse(date).toLocaleDateString("en-GB", { weekday: "short", day: "numeric", month: "short" });

export const minutes = (time: string) => Number(time.slice(0, 2)) * 60 + Number(time.slice(3, 5));
export const clock = (m: number) => `${String(Math.floor(m / 60)).padStart(2, "0")}:${String(m % 60).padStart(2, "0")}`;

// times lists the HH:MM times from from to to included, every step minutes.
export function times(from: string, to: string, step: number) {
  const out: string[] = [];
  for (let m = minutes(from); m <= minutes(to); m += step) out.push(clock(m));
  return out;
}

export const capitalize = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

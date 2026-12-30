// Relative days: a filter value of a date or datetime field that names a
// day relative to today (in the preferred time zone) instead of a fixed
// one, so a saved filter moves with the calendar. The same rules as the
// server's (server/internal/list/reldate.go):
//
//   value  = anchor [ ("+" | "-") count unit ]       e.g. today-7d, monthEnd-1m
//   anchor = today | weekStart | weekEnd | monthStart | monthEnd | yearStart | yearEnd
//   unit   = d | w | m | y   (days, weeks, months, years)
//
// Weeks start on Monday. A month or year added to a day past the end of the
// target month ends at its last day. An offset in the unit of the anchor's
// period or a larger one moves the day first and takes the anchor of that
// day (monthEnd-1m: the end of last month); a smaller one moves from the
// anchor (monthStart+14d: the 15th). Case is ignored when parsing.

export const anchors = ["today", "weekStart", "weekEnd", "monthStart", "monthEnd", "yearStart", "yearEnd"] as const;
export type Anchor = (typeof anchors)[number];
export const relUnits = ["d", "w", "m", "y"] as const;
export type RelUnit = (typeof relUnits)[number];

/** A relative day: count (negative: before) units from the anchor. */
export interface RelativeDay {
  anchor: Anchor;
  count: number;
  unit: RelUnit;
}

export const maxRelativeCount = 9999;

export const strings = {
  anchors: {
    today: "today",
    weekStart: "start of week",
    weekEnd: "end of week",
    monthStart: "start of month",
    monthEnd: "end of month",
    yearStart: "start of year",
    yearEnd: "end of year",
  } satisfies Record<Anchor, string>,
  units: { d: ["day", "days"], w: ["week", "weeks"], m: ["month", "months"], y: ["year", "years"] } satisfies Record<RelUnit, [string, string]>,
} as const;

const re = /^(today|weekstart|weekend|monthstart|monthend|yearstart|yearend)(?:([+-])(\d{1,4})([dwmy]))?$/i;
const rank: Record<RelUnit, number> = { d: 0, w: 1, m: 2, y: 3 };

/** The relative day s; undefined if s is none. */
export function parseRelative(s: string): RelativeDay | undefined {
  const m = re.exec(s.trim());
  if (!m) return undefined;
  const anchor = anchors.find((a) => a.toLowerCase() === m[1]!.toLowerCase())!;
  if (!m[2]) return { anchor, count: 0, unit: "d" };
  const n = Number(m[3]);
  return { anchor, count: m[2] === "-" ? -n : n, unit: m[4]!.toLowerCase() as RelUnit };
}

/** Whether v is a relative day. */
export function isRelative(v: unknown): v is string {
  return typeof v === "string" && parseRelative(v) !== undefined;
}

/** The value of r: "today-7d", "monthStart" (no offset). */
export function relativeValue(r: RelativeDay): string {
  const n = Math.min(Math.abs(Math.trunc(r.count)), maxRelativeCount);
  return n === 0 ? r.anchor : `${r.anchor}${r.count < 0 ? "-" : "+"}${n}${r.unit}`;
}

/** The relative day as words: "today", "today − 7 days", "end of month − 1 month". */
export function describeRelative(s: string): string {
  const r = parseRelative(s);
  if (!r) return s;
  const a = strings.anchors[r.anchor];
  if (r.count === 0) return a;
  const n = Math.abs(r.count);
  return `${a} ${r.count < 0 ? "−" : "+"} ${n} ${strings.units[r.unit][n === 1 ? 0 : 1]}`;
}

/** The day "YYYY-MM-DD" the relative day s stands for when today is the day today; undefined if s is none. */
export function resolveRelative(s: string, today: string): string | undefined {
  const r = parseRelative(s);
  const t = /^(\d{4})-(\d{2})-(\d{2})$/.exec(today);
  if (!r || !t || Math.abs(r.count) > maxRelativeCount) return undefined;
  const base = new Date(Date.UTC(Number(t[1]), Number(t[2]) - 1, Number(t[3])));
  let day: Date;
  if (r.anchor === "today") {
    day = addUnits(base, r.count, r.unit);
  } else {
    const end = r.anchor.endsWith("End");
    const period = r.anchor.replace(/(Start|End)$/, "") as "week" | "month" | "year";
    const periodRank = { week: 1, month: 2, year: 3 }[period];
    day = rank[r.unit] >= periodRank ? boundary(addUnits(base, r.count, r.unit), period, end) : addUnits(boundary(base, period, end), r.count, r.unit);
  }
  return day.toISOString().slice(0, 10);
}

/** Adds n days, weeks, months or years (UTC dates); months and years end at the last day of a shorter month. */
function addUnits(t: Date, n: number, unit: RelUnit): Date {
  const y = t.getUTCFullYear();
  const m = t.getUTCMonth();
  const d = t.getUTCDate();
  switch (unit) {
    case "d":
      return new Date(Date.UTC(y, m, d + n));
    case "w":
      return new Date(Date.UTC(y, m, d + 7 * n));
    default: {
      const months = unit === "y" ? 12 * n : n;
      const last = new Date(Date.UTC(y, m + months + 1, 0)).getUTCDate();
      return new Date(Date.UTC(y, m + months, Math.min(d, last)));
    }
  }
}

/** The first (end: last) day of the week (from Monday), month or year of t. */
function boundary(t: Date, period: "week" | "month" | "year", end: boolean): Date {
  const y = t.getUTCFullYear();
  const m = t.getUTCMonth();
  const d = t.getUTCDate();
  switch (period) {
    case "week": {
      const start = d - ((t.getUTCDay() + 6) % 7);
      return new Date(Date.UTC(y, m, end ? start + 6 : start));
    }
    case "month":
      return end ? new Date(Date.UTC(y, m + 1, 0)) : new Date(Date.UTC(y, m, 1));
    case "year":
      return end ? new Date(Date.UTC(y, 11, 31)) : new Date(Date.UTC(y, 0, 1));
  }
}

// Formatting of values for display and for copying, with the Intl API in
// the browser's locale.

import type { FieldDef, Scalar } from "./types.ts";

export const strings = {
  yes: "Yes",
  no: "No",
  empty: "(empty)",
} as const;

const numberFormat = new Intl.NumberFormat(undefined, { maximumFractionDigits: 6 });
const intFormat = new Intl.NumberFormat(undefined, { maximumFractionDigits: 0 });
const dateTimeFormat = new Intl.DateTimeFormat(undefined, { dateStyle: "short", timeStyle: "short" });
const dateFormat = new Intl.DateTimeFormat(undefined, { dateStyle: "medium" });

/** A number as text in the locale, with unit; decimals that come as strings are shown rounded to 6 places. */
export function formatNumber(v: unknown, unit = ""): string {
  if (v === null || v === undefined || v === "") return "";
  const n = typeof v === "number" ? v : Number(v);
  if (!Number.isFinite(n)) return String(v);
  const s = numberFormat.format(n);
  return unit ? `${s} ${unit}` : s;
}

export function formatCount(n: number): string {
  return intFormat.format(n);
}

/** A day "YYYY-MM-DD" as a local date (no time zone shift). */
export function formatDay(day: string): string {
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(day);
  if (!m) return day;
  return dateFormat.format(new Date(Number(m[1]), Number(m[2]) - 1, Number(m[3])));
}

/** A value of field f as text, for cells, tooltips and the clipboard. */
export function formatValue(f: FieldDef, v: unknown): string {
  if (v === null || v === undefined) return "";
  switch (f.type) {
    case "bool":
      return v ? strings.yes : strings.no;
    case "number":
    case "int":
      return formatNumber(v, f.unit);
    case "datetime": {
      if (typeof v !== "string") return String(v);
      if (/^\d{4}-\d{2}-\d{2}$/.test(v)) return formatDay(v);
      const d = new Date(v);
      return Number.isNaN(d.getTime()) ? v : dateTimeFormat.format(d);
    }
    default:
      return String(v);
  }
}

/** A group key or picker value as text; null is "(empty)". */
export function formatKey(f: FieldDef, v: Scalar): string {
  if (v === null || v === "") return strings.empty;
  return formatValue(f, v);
}

/** Today in the browser's time zone, "YYYY-MM-DD". */
export function today(): string {
  return isoDay(new Date());
}

export function isoDay(d: Date): string {
  const p = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`;
}

/** Whether a field's values are right-aligned (numbers). */
export function isNumeric(f: FieldDef): boolean {
  return f.type === "number" || f.type === "int";
}

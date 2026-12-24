// The aggregates of the grid's columns, shown in group lines and the
// footer: which functions a column's type offers, the default one, the
// request for the server, and the text of a computed value. No DOM.

import { formatCount, formatNumber, formatValue } from "./format.ts";
import { roundDecimal } from "./prefs.ts";
import type { AggFn, Aggregates, FieldDef } from "./types.ts";

export const strings = {
  names: {
    distinct: "Count distinct",
    sum: "Sum",
    avg: "Average",
    min: "Minimum",
    max: "Maximum",
    yes: "Count yes",
    no: "Count no",
    none: "None",
  } satisfies Record<AggFn, string>,
  /** The short label before (or, for distinct, after) the value in a cell. */
  short: {
    distinct: "distinct",
    sum: "Σ",
    avg: "Ø",
    min: "Min",
    max: "Max",
    yes: "Yes",
    no: "No",
    none: "",
  } satisfies Record<AggFn, string>,
} as const;

/** Decimals of an average (the server's has up to 16). */
const avgDecimals = 2;

/** The functions a column of field f offers, its default first. */
export function aggChoices(f: FieldDef): AggFn[] {
  switch (f.type) {
    case "number":
    case "int":
      return ["sum", "avg", "min", "max", "none"];
    case "bool":
      return ["yes", "no", "none"];
    case "choice":
      return ["distinct", "none"];
    case "codes":
    case "rows":
    case "mltext":
      return ["none"];
    default:
      return ["distinct", "min", "max", "none"];
  }
}

/** The function shown for f: the chosen one if f offers it, else f's default. */
export function aggOf(f: FieldDef, chosen: AggFn | undefined): AggFn {
  const choices = aggChoices(f);
  return chosen !== undefined && choices.includes(chosen) ? chosen : choices[0]!;
}

/** QueryRequest.aggregate for the columns cols: "field:fn" for each one that shows an aggregate. */
export function aggRequest(cols: readonly FieldDef[], chosen: Readonly<Record<string, AggFn>>): string[] {
  const out: string[] = [];
  for (const f of cols) {
    const fn = aggOf(f, chosen[f.name]);
    if (fn !== "none") out.push(`${f.name}:${fn}`);
  }
  return out;
}

/** A computed aggregate for a cell: its label and value apart, and a tooltip; undefined if there is nothing to show. */
export interface AggText {
  label: string;
  value: string;
  /** The label goes after the value ("12 distinct"). */
  labelAfter: boolean;
  title: string;
}

/** The text of aggregate fn of field f out of a; undefined if a lacks it. */
export function aggText(f: FieldDef, fn: AggFn, a: Aggregates | undefined): AggText | undefined {
  if (!a || fn === "none") return undefined;
  let value: string;
  switch (fn) {
    case "distinct":
    case "yes":
    case "no": {
      const n = a[fn];
      if (n === undefined) return undefined;
      value = formatCount(n);
      break;
    }
    case "sum":
      if (a.sum === undefined || a.sum === null) return undefined;
      value = f.currency ? formatValue(f, a.sum) : formatNumber(a.sum, f.unit);
      break;
    case "avg":
      if (a.avg === undefined || a.avg === null) return undefined;
      value = f.currency ? formatValue(f, roundDecimal(a.avg, avgDecimals) ?? a.avg) : formatNumber(a.avg, f.unit, avgDecimals);
      break;
    case "min":
    case "max":
      if (a[fn] === undefined || a[fn] === null) return undefined;
      value = formatValue(f, a[fn]);
      break;
  }
  return { label: strings.short[fn], value, labelAfter: fn === "distinct", title: `${strings.names[fn]}: ${value}` };
}

/** At most so many of the first columns can be frozen. */
export const maxFrozen = 4;

/** frozen limited to what the visible columns allow: 0 … min(count, maxFrozen). */
export function clampFrozen(frozen: number | undefined, count: number): number {
  if (frozen === undefined || !Number.isFinite(frozen)) return 0;
  return Math.max(0, Math.min(Math.trunc(frozen), count, maxFrozen));
}

/** list with the item at from moved to index to (a new array). */
export function moveItem<T>(list: readonly T[], from: number, to: number): T[] {
  const out = [...list];
  if (from < 0 || from >= out.length) return out;
  const [item] = out.splice(from, 1);
  out.splice(Math.max(0, Math.min(to, out.length)), 0, item!);
  return out;
}

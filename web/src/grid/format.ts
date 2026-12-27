// Formatting of values for display and for copying, and parsing of typed
// values, by the user's preferences (prefs.ts): separators, date and time
// format, time zone, and weights and lengths in the preferred units.

import { allCodes, type Choice, currencyKey, type FieldDef, mltextLang, mltextText, type Scalar } from "./types.ts";
import {
  browserLanguage,
  contentLanguage,
  decimalInput,
  displayUnit,
  formatCurrency,
  formatDate,
  formatDateTime,
  formatDecimal,
  formatMeasure,
  fromZonedInput,
  measureInput,
  parseMeasure,
  roundDecimal,
  todayISO,
  toZonedInput,
} from "./prefs.ts";

export const strings = {
  yes: "Yes",
  no: "No",
  empty: "(empty)",
  all: "All",
  entries: (n: string) => `${n} entries`,
} as const;

/** The most codes shown one by one; a longer list is shown as "n entries" (codesSummary). */
export const maxCodesShown = 9;

/** "12 entries" for a list of more than maxCodesShown codes, else "". */
export function codesSummary(codes: readonly unknown[]): string {
  return codes.length > maxCodesShown ? strings.entries(formatCount(codes.length)) : "";
}

/** One value of a codes field as text: "*" is All. */
export function codeText(code: string): string {
  return code === allCodes ? strings.all : code;
}

/** A UUID as number ranges keep it (32 hex digits of version 4 or 7, upper case) as it is shown: lower case, with the dashes; any other value as it is. */
export function rangeText(v: string): string {
  if (!/^[0-9A-F]{12}[47][0-9A-F]{3}[89AB][0-9A-F]{15}$/.test(v)) return v;
  const h = v.toLowerCase();
  return `${h.slice(0, 8)}-${h.slice(8, 12)}-${h.slice(12, 16)}-${h.slice(16, 20)}-${h.slice(20)}`;
}

/** A number as text with the preferred separators, and with unit (converted to the preferred one) if given; at most maxFrac decimals. */
export function formatNumber(v: unknown, unit = "", maxFrac = 6): string {
  if (v === null || v === undefined || v === "") return "";
  const s = formatMeasure(v, unit, undefined, maxFrac);
  const u = displayUnit(unit);
  return u ? `${s} ${u}` : s;
}

export function formatCount(n: number): string {
  return formatDecimal(n, 0);
}

/** A point in time (RFC 3339) as date and time in the preferred time zone and format. */
export function formatTime(iso: string): string {
  return formatDateTime(iso);
}

/** A point in time (RFC 3339) as the value of an <input type="datetime-local">, in the preferred time zone. */
export function toLocalInput(iso: string): string {
  return toZonedInput(iso);
}

/** The value of an <input type="datetime-local"> (preferred time zone) as RFC 3339 in UTC; "" if invalid. */
export function fromLocalInput(value: string): string {
  return fromZonedInput(value);
}

/** A day "YYYY-MM-DD" in the preferred format (no time zone shift). */
export function formatDay(day: string): string {
  return formatDate(day);
}

/** The unit a field's values are shown and entered in ("" if none). */
export function fieldUnit(f: FieldDef): string {
  return displayUnit(f.unit);
}

/** A field's title with its (preferred) unit or its currency: "Max. load (lb)", "Price (EUR)". The currency of a record's company (currencyOf) is with each amount. */
export function fieldTitle(f: FieldDef): string {
  const u = f.currency ?? fieldUnit(f);
  return u ? `${f.title} (${u})` : f.title;
}

/** The option of a choice field with this value. */
export function choiceOf(f: FieldDef, v: unknown): Choice | undefined {
  return f.options?.find((o) => o.value === v);
}

/** A web address that can be shown as a link: http and https only. */
export function linkHref(f: FieldDef, v: unknown): string | undefined {
  return f.link && typeof v === "string" && /^https?:\/\/\S+$/i.test(v) ? v : undefined;
}

/** The rows of a table value; [] for none. */
export function tableRows(v: unknown): Record<string, unknown>[] {
  return Array.isArray(v) ? v.filter((r): r is Record<string, unknown> => typeof r === "object" && r !== null) : [];
}

/**
 * The text of a Multi Language Text to show: in the content language (the
 * user's, else the browser's), else the browser's, else English, else the
 * first one; "" if it has none. Any other value as text.
 */
export function mltextShown(v: unknown, lang = contentLanguage()): string {
  if (!Array.isArray(v)) return v === null || v === undefined ? "" : String(v);
  const rows = tableRows(v);
  const pick = (l: string) => rows.find((r) => r[mltextLang] === l);
  const r = pick(lang) ?? pick(browserLanguage()) ?? pick("en") ?? rows[0];
  return r ? String(r[mltextText] ?? "") : "";
}

/**
 * The rows of a table field f as text: the values of each row joined with
 * f.join ("MPN:A-100"), the rows with ", "; a yes/no column by its title
 * where it is yes. Numbers that all have the same unit show it once, at the
 * end: "600 × 400 × 300 mm".
 */
export function tableText(f: FieldDef, v: unknown): string {
  const subs = f.fields ?? [];
  const units = new Set(subs.map((sf) => sf.unit ?? ""));
  const shared = units.size === 1 && subs.every(isNumeric) ? (subs[0]?.unit ?? "") : "";
  return tableRows(v)
    .map((r) => {
      const parts = subs
        .map((sf) => {
          const x = r[sf.name];
          if (x === null || x === undefined || x === "") return "";
          if (sf.type === "bool") return x === true ? sf.title : ""; // "Bolt · 4 · Spare"
          return shared ? formatMeasure(x, shared) : formatValue(sf, x);
        })
        .filter((x) => x !== "");
      const text = parts.join(f.join ?? " ");
      const u = shared ? displayUnit(shared) : "";
      return u && text ? `${text} ${u}` : text;
    })
    .join(", ");
}

/** The currency of amounts of field f in row: fixed (currency), or that of the row's company (currencyOf); "" if none. */
export function currencyOf(f: FieldDef, row?: Record<string, unknown>): string {
  if (f.currency) return f.currency;
  const c = f.currencyOf ? row?.[currencyKey(f.currencyOf)] : undefined;
  return typeof c === "string" ? c : "";
}

/** A value of field f (of row, for the currency of its company) as text, for cells, tooltips and the clipboard. */
/** The text of a rule condition (filterexpr.ts sets it, which needs this module). */
let conditionTextOf: (json: string) => string = (json) => json;

export function setConditionText(fn: (json: string) => string): void {
  conditionTextOf = fn;
}

export function formatValue(f: FieldDef, v: unknown, row?: Record<string, unknown>): string {
  if (v === null || v === undefined) return "";
  switch (f.type) {
    case "condition":
      return conditionTextOf(String(v));
    case "bool":
      return v ? strings.yes : strings.no;
    case "number":
    case "int": {
      const currency = currencyOf(f, row);
      return currency ? formatCurrency(v, currency) : formatNumber(v, f.unit);
    }
    case "mltext":
      return mltextShown(v);
    case "rows":
      return tableText(f, v);
    case "choice":
      return choiceOf(f, v)?.title ?? String(v);
    case "codes": {
      const text = (c: string) => (f.numberRange ? rangeText(c) : codeText(c));
      return Array.isArray(v) ? v.map((c) => text(String(c))).join(", ") : String(v);
    }
    case "code":
      return f.numberRange ? rangeText(String(v)) : String(v);
    case "date":
      return formatDay(String(v));
    case "datetime": {
      if (typeof v !== "string") return String(v);
      if (/^\d{4}-\d{2}-\d{2}$/.test(v)) return formatDay(v);
      return formatDateTime(v);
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

/** A number of field f in its preferred unit, without the unit (for the clipboard, under a "Title (unit)" header). */
export function numberText(f: FieldDef, v: unknown): string {
  if (v === null || v === undefined || v === "") return "";
  return formatMeasure(v, f.unit);
}

/** A number of field f as the text of an input: preferred unit and decimal mark, no grouping. */
export function numberInput(f: FieldDef, v: unknown): string {
  if (v === null || v === undefined || v === "") return "";
  return f.unit ? measureInput(v, f.unit) : decimalInput(v);
}

/**
 * Text typed into a number input of field f as the value to send: a JS
 * number where that is exact, else the decimal string (the server reads
 * decimals); undefined if it is no number.
 */
export function parseNumberInput(f: FieldDef, text: string): number | string | undefined {
  let s = parseMeasure(text, f.unit);
  // Converted from another unit: within the decimals the field allows.
  if (s !== undefined && f.decimals !== undefined && fieldUnit(f) !== (f.unit ?? "")) s = roundDecimal(s, f.decimals);
  if (s === undefined) return undefined;
  const n = Number(s);
  return Number.isFinite(n) && String(n) === s ? n : s;
}

/** Today in the preferred time zone, "YYYY-MM-DD". */
export function today(): string {
  return todayISO();
}

/**
 * Today (in the preferred time zone) as a local Date at midnight, for
 * calendar arithmetic: new Date(y, m, d + n) and isoDay give other days.
 */
export function todayDate(): Date {
  const [y, m, d] = todayISO().split("-").map(Number) as [number, number, number];
  return new Date(y, m - 1, d);
}

/** The calendar day of a local Date, "YYYY-MM-DD". */
export function isoDay(d: Date): string {
  const p = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`;
}

/** Whether a field's values are right-aligned (numbers). */
export function isNumeric(f: FieldDef): boolean {
  return f.type === "number" || f.type === "int";
}

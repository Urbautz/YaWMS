// The user's display preferences (the settings in the main menu, stored as
// base.user preferences) and the formatting and parsing they govern:
// numbers, amounts, dates and times in the chosen time zone, and weights and
// lengths in the chosen units.
//
// The grid module uses this file through format.ts; the app sets the
// preferences once at start and after a change (setPreferences). Until then,
// and for a user who never saved any, the browser's conventions apply
// (defaultPreferences).
//
// Numbers are handled as decimal strings, never rounded through binary
// floating point: the server sends decimals as strings ("1.1200000111"), and
// an entered weight in pounds is converted to kilograms exactly.

export const dateFormats = ["YYYY-MM-DD", "DD.MM.YYYY", "DD/MM/YYYY", "MM/DD/YYYY", "DD-MM-YYYY", "YYYY/MM/DD"] as const;
export type DateFormat = (typeof dateFormats)[number];
export const weightUnits = ["mg", "g", "kg", "lb"] as const;
export type WeightUnit = (typeof weightUnits)[number];
export const lengthUnits = ["mm", "cm", "m", "in", "yd"] as const;
export type LengthUnit = (typeof lengthUnits)[number];
export const volumeUnits = ["ml", "l", "m³", "gal", "ft³"] as const;
export type VolumeUnit = (typeof volumeUnits)[number];

/** base.user preferences (server/internal/store/preferences.go). */
export interface Preferences {
  decimalSeparator: "." | ",";
  /** "" = none. Never the decimal separator. */
  thousandsSeparator: "" | " " | "'" | "." | ",";
  currencyPosition: "before" | "after";
  currencySpace: boolean;
  /** currency: the currency's minor units (2 for EUR); all: every decimal there is. */
  currencyDecimals: "currency" | "all";
  currencyNegative: "leading" | "trailing" | "parentheses";
  dateFormat: DateFormat;
  timeFormat: "24h" | "12h";
  showSeconds: boolean;
  /** IANA name; "" = the browser's time zone. */
  timeZone: string;
  weightUnit: WeightUnit;
  lengthUnit: LengthUnit;
  /** Stored settings from before volumes have "": the browser's convention. */
  volumeUnit: VolumeUnit | "";
  /** Records opened from a list open in a sub-tab, not in the detail panel. Missing: false. */
  openInSubTab?: boolean;
  /** Code of the language (base.language) Multi Language Texts are shown in; "" or missing: the browser's. */
  contentLanguage?: string;
}

// --- The current preferences ---

let current: Preferences = defaultPreferences();

/** The preferences in force. */
export function preferences(): Readonly<Preferences> {
  return current;
}

/** Puts p in force. Values the browser cannot use (an unknown time zone) fall back to the defaults. */
export function setPreferences(p: Preferences): void {
  const next = { ...p };
  if (next.timeZone !== "" && !validTimeZone(next.timeZone)) next.timeZone = "";
  if (next.thousandsSeparator === next.decimalSeparator) next.thousandsSeparator = "";
  if (!(volumeUnits as readonly string[]).includes(next.volumeUnit)) next.volumeUnit = defaultPreferences().volumeUnit;
  current = next;
  wallFormat = undefined;
}

/** The time zone dates and times are shown in: the chosen one, else the browser's. */
export function effectiveTimeZone(p: Preferences = current): string {
  return p.timeZone || browserTimeZone();
}

/** The language Multi Language Texts are shown in: the chosen one, else the browser's. */
export function contentLanguage(p: Preferences = current): string {
  return p.contentLanguage || browserLanguage();
}

/** The browser's language as a code of base.language: its primary subtag in lower case, e.g. "de" of "de-AT". */
export function browserLanguage(): string {
  const tag = typeof navigator === "undefined" ? "" : navigator.language;
  return (tag || "en").split("-")[0]!.toLowerCase();
}

export function browserTimeZone(): string {
  return Intl.DateTimeFormat().resolvedOptions().timeZone;
}

export function validTimeZone(tz: string): boolean {
  try {
    new Intl.DateTimeFormat("en-US", { timeZone: tz });
    return true;
  } catch {
    return false;
  }
}

/** The conventions of locale (default: the browser's language) as preferences. */
export function defaultPreferences(locale?: string): Preferences {
  let loc: string;
  try {
    loc = new Intl.NumberFormat(locale).resolvedOptions().locale;
  } catch {
    loc = "en-US";
  }
  const parts = new Intl.NumberFormat(loc).formatToParts(1234567.5);
  const decimalSeparator = parts.find((x) => x.type === "decimal")?.value === "," ? "," : ".";
  const group = parts.find((x) => x.type === "group")?.value ?? "";
  let thousandsSeparator: Preferences["thousandsSeparator"] = /\s/.test(group) ? " " : group === "." || group === "," ? group : /['’]/.test(group) ? "'" : "";
  if (thousandsSeparator === decimalSeparator) thousandsSeparator = "";

  const money = new Intl.NumberFormat(loc, { style: "currency", currency: "EUR" }).formatToParts(-1.5);
  const at = (t: string) => money.findIndex((x) => x.type === t);
  const before = at("currency") < at("integer");
  const between = before ? money.slice(at("currency") + 1, at("integer")) : money.slice(at("fraction") + 1, at("currency"));
  const currencySpace = between.some((x) => x.type === "literal" && /\s/.test(x.value));
  const currencyNegative = at("minusSign") > at("integer") ? "trailing" : "leading";

  const dateParts = new Intl.DateTimeFormat(loc, { year: "numeric", month: "2-digit", day: "2-digit" }).formatToParts(new Date(2001, 1, 3));
  const order = dateParts.filter((x) => x.type === "year" || x.type === "month" || x.type === "day").map((x) => x.type[0]).join("");
  const sep = dateParts.find((x) => x.type === "literal")?.value.trim() ?? "-";
  const pattern = order === "ymd" ? `YYYY${sep}MM${sep}DD` : order === "mdy" ? `MM${sep}DD${sep}YYYY` : `DD${sep}MM${sep}YYYY`;
  const dateFormat = (dateFormats as readonly string[]).includes(pattern) ? (pattern as DateFormat) : order === "dmy" ? "DD.MM.YYYY" : "YYYY-MM-DD";

  const hourCycle = new Intl.DateTimeFormat(loc, { hour: "numeric" }).resolvedOptions().hourCycle;
  let region = "";
  try {
    region = new Intl.Locale(loc).maximize().region ?? "";
  } catch {
    // no region known
  }
  const imperial = region === "US" || region === "LR" || region === "MM";
  return {
    decimalSeparator,
    thousandsSeparator,
    currencyPosition: before ? "before" : "after",
    currencySpace,
    currencyDecimals: "currency",
    currencyNegative,
    dateFormat,
    timeFormat: hourCycle === "h11" || hourCycle === "h12" ? "12h" : "24h",
    showSeconds: false,
    timeZone: "",
    weightUnit: imperial ? "lb" : "kg",
    lengthUnit: imperial ? "in" : "m",
    volumeUnit: imperial ? "gal" : "l",
    openInSubTab: false,
  };
}

// --- Decimals as strings ---

/** A decimal number: sign, integer digits (no leading zeros but "0"), fraction digits. */
interface Dec {
  neg: boolean;
  int: string;
  frac: string;
}

/** v (a number or a decimal string, also with exponent) as a Dec; undefined if it is none. */
function toDec(v: unknown): Dec | undefined {
  let s: string;
  if (typeof v === "number") {
    if (!Number.isFinite(v)) return undefined;
    s = String(v);
  } else if (typeof v === "string") {
    s = v.trim();
  } else if (typeof v === "bigint") {
    s = v.toString();
  } else {
    return undefined;
  }
  const m = /^([+-])?(\d*)(?:\.(\d*))?(?:[eE]([+-]?\d+))?$/.exec(s);
  if (!m || (m[2] === "" && (m[3] ?? "") === "")) return undefined;
  let int = m[2] ?? "";
  let frac = m[3] ?? "";
  const exp = Number(m[4] ?? 0);
  if (exp > 0) {
    frac = frac.padEnd(exp, "0");
    int += frac.slice(0, exp);
    frac = frac.slice(exp);
  } else if (exp < 0) {
    int = int.padStart(-exp, "0");
    frac = int.slice(int.length + exp) + frac;
    int = int.slice(0, int.length + exp);
  }
  int = int.replace(/^0+(?=\d)/, "") || "0";
  frac = frac.replace(/0+$/, "");
  const neg = m[1] === "-" && (/[1-9]/.test(int) || /[1-9]/.test(frac));
  return { neg, int, frac };
}

/** d rounded half away from zero to at most max fraction digits. */
function round(d: Dec, max: number): Dec {
  if (d.frac.length <= max) return d;
  const keep = d.int + d.frac.slice(0, max);
  let n = BigInt(keep);
  if (d.frac.charCodeAt(max) >= 53 /* "5" */) n += 1n;
  const s = n.toString().padStart(max + 1, "0");
  const int = s.slice(0, s.length - max).replace(/^0+(?=\d)/, "") || "0";
  const frac = s.slice(s.length - max).replace(/0+$/, "");
  return { neg: d.neg && (/[1-9]/.test(int) || /[1-9]/.test(frac)), int, frac };
}

function decString(d: Dec): string {
  return `${d.neg ? "-" : ""}${d.int}${d.frac ? `.${d.frac}` : ""}`;
}

/** d as a scaled integer: d * 10^scale (scale ≥ d.frac.length). */
function scaled(d: Dec, scale: number): bigint {
  const n = BigInt(d.int + d.frac.padEnd(scale, "0"));
  return d.neg ? -n : n;
}

/** The scaled integer n / 10^scale as a Dec. */
function unscaled(n: bigint, scale: number): Dec {
  const neg = n < 0n;
  const s = (neg ? -n : n).toString().padStart(scale + 1, "0");
  const int = s.slice(0, s.length - scale).replace(/^0+(?=\d)/, "") || "0";
  const frac = s.slice(s.length - scale).replace(/0+$/, "");
  return { neg: neg && (int !== "0" || frac !== ""), int, frac };
}

/** a * b / c, exact where the result is a finite decimal, else rounded to 15 places; and whether it was exact. */
function mulDiv(a: Dec, b: Dec, c: Dec): { value: Dec; exact: boolean } {
  const places = 15;
  const sa = a.frac.length + b.frac.length;
  const num = scaled(a, a.frac.length) * scaled(b, b.frac.length) * 10n ** BigInt(c.frac.length + places);
  const den = scaled(c, c.frac.length) * 10n ** BigInt(sa);
  let q = num / den;
  const r = num % den;
  const absR = r < 0n ? -r : r;
  const absDen = den < 0n ? -den : den;
  if (absR * 2n >= absDen) q += (num < 0n) !== (den < 0n) ? -1n : 1n;
  return { value: unscaled(q, places), exact: r === 0n };
}

/** The digits of d with the preferred separators; sign handled by the caller. */
function digits(d: Dec, p: Preferences, minFrac = 0): string {
  const sep = p.thousandsSeparator === " " ? "\u202f" : p.thousandsSeparator;
  let int = d.int;
  if (sep) int = int.replace(/\B(?=(\d{3})+(?!\d))/g, sep);
  const frac = d.frac.padEnd(minFrac, "0");
  return frac ? `${int}${p.decimalSeparator}${frac}` : int;
}

/** A number (or decimal string) as text: at most maxFrac decimals, with the preferred separators; "" if v is none. */
export function formatDecimal(v: unknown, maxFrac = 6, minFrac = 0, p: Preferences = current): string {
  const d = toDec(v);
  if (!d) return v === null || v === undefined ? "" : String(v);
  const r = round(d, maxFrac);
  return `${r.neg ? "-" : ""}${digits(r, p, minFrac)}`;
}

/**
 * A number as the user typed it (with the preferred separators) as a plain
 * decimal string ("-1234.5"); undefined if it is no number. The thousands
 * separator and spaces may appear anywhere in the integer part; the other of
 * "." and "," also counts as decimal mark when it is not the thousands
 * separator.
 */
export function parseDecimal(text: string, p: Preferences = current): string | undefined {
  let s = text.trim().replace(/[\s\u00a0\u202f]/g, "");
  if (s === "") return undefined;
  if (p.thousandsSeparator && p.thousandsSeparator !== " ") s = s.split(p.thousandsSeparator).join("");
  const other = p.decimalSeparator === "." ? "," : ".";
  s = s.split(p.decimalSeparator).join(".");
  if (other !== p.thousandsSeparator) s = s.split(other).join(".");
  s = s.replace(/^\+/, "").replace(/^\u2212/, "-");
  if (!/^-?(\d+\.?\d*|\.\d+)$/.test(s)) return undefined;
  const d = toDec(s);
  return d ? decString(d) : undefined;
}

/** A plain decimal string as the text of an input: the preferred decimal mark, no thousands separators. */
export function decimalInput(v: unknown, maxFrac = 15, p: Preferences = current): string {
  const d = toDec(v);
  if (!d) return v === null || v === undefined ? "" : String(v);
  const r = round(d, maxFrac);
  return `${r.neg ? "-" : ""}${r.int}${r.frac ? `${p.decimalSeparator}${r.frac}` : ""}`;
}

/** A decimal rounded half away from zero to at most max decimals, as a plain decimal string; undefined if v is no number. */
export function roundDecimal(v: unknown, max: number): string | undefined {
  const d = toDec(v);
  return d && decString(round(d, max));
}

/** Compares two decimals exactly: < 0, 0 or > 0; undefined if one is no number. */
export function compareDecimal(a: unknown, b: unknown): number | undefined {
  const x = toDec(a);
  const y = toDec(b);
  if (!x || !y) return undefined;
  const scale = Math.max(x.frac.length, y.frac.length);
  const d = scaled(x, scale) - scaled(y, scale);
  return d < 0n ? -1 : d > 0n ? 1 : 0;
}

// --- Amounts ---

const currencyCache = new Map<string, { symbol: string; minor: number }>();

function currencyInfo(code: string): { symbol: string; minor: number } {
  let c = currencyCache.get(code);
  if (!c) {
    try {
      const f = new Intl.NumberFormat("en", { style: "currency", currency: code, currencyDisplay: "narrowSymbol" });
      c = { symbol: f.formatToParts(0).find((x) => x.type === "currency")?.value ?? code, minor: f.resolvedOptions().maximumFractionDigits ?? 2 };
    } catch {
      c = { symbol: code, minor: 2 };
    }
    currencyCache.set(code, c);
  }
  return c;
}

/** An amount in currency (ISO 4217 code) as text: -1.12 €, €1.12-, (1.12 €) … as preferred. */
export function formatCurrency(v: unknown, currency = "EUR", p: Preferences = current): string {
  const d = toDec(v);
  if (!d) return v === null || v === undefined ? "" : String(v);
  const { symbol, minor } = currencyInfo(currency);
  const r = p.currencyDecimals === "all" ? d : round(d, minor);
  const n = digits(r, p, minor);
  const gap = p.currencySpace ? "\u00a0" : "";
  const body = p.currencyPosition === "before" ? `${symbol}${gap}${n}` : `${n}${gap}${symbol}`;
  if (!r.neg) return body;
  if (p.currencyNegative === "parentheses") return `(${body})`;
  return p.currencyNegative === "trailing" ? `${body}-` : `-${body}`;
}

// --- Units ---

export type Dimension = "weight" | "length" | "volume";

/** The unit each dimension's values are stored in when nothing else is said. */
export const baseUnits: Record<Dimension, string> = { weight: "kg", length: "m", volume: "l" };

/** Each unit as a multiple of its dimension's base unit (kg, m, l); exact decimals. */
const unitFactors: Record<string, { dim: Dimension; factor: string }> = {
  mg: { dim: "weight", factor: "0.000001" },
  g: { dim: "weight", factor: "0.001" },
  kg: { dim: "weight", factor: "1" },
  t: { dim: "weight", factor: "1000" },
  lb: { dim: "weight", factor: "0.45359237" },
  mm: { dim: "length", factor: "0.001" },
  cm: { dim: "length", factor: "0.01" },
  m: { dim: "length", factor: "1" },
  in: { dim: "length", factor: "0.0254" },
  yd: { dim: "length", factor: "0.9144" },
  ml: { dim: "volume", factor: "0.001" },
  l: { dim: "volume", factor: "1" },
  "m³": { dim: "volume", factor: "1000" },
  gal: { dim: "volume", factor: "3.785411784" },
  "ft³": { dim: "volume", factor: "28.316846592" },
};

/** The dimension of unit; undefined for a unit YaWMS does not convert. */
export function unitDimension(unit: string | undefined): Dimension | undefined {
  return unit ? unitFactors[unit]?.dim : undefined;
}

/** The unit values stored in unit are shown and entered in: the preferred one of its dimension, else unit itself. */
export function displayUnit(unit: string | undefined, p: Preferences = current): string {
  if (!unit) return "";
  const u = unitFactors[unit];
  if (!u) return unit;
  if (u.dim === "volume") return p.volumeUnit || defaultPreferences().volumeUnit;
  return u.dim === "weight" ? p.weightUnit : p.lengthUnit;
}

/** v from unit `from` to unit `to`; exact says whether no rounding was needed. undefined if v is no number. */
export function convert(v: unknown, from: string, to: string): { value: string; exact: boolean } | undefined {
  const d = toDec(v);
  if (!d) return undefined;
  const a = unitFactors[from];
  const b = unitFactors[to];
  if (from === to || !a || !b || a.dim !== b.dim) return { value: decString(d), exact: true };
  const r = mulDiv(d, toDec(a.factor)!, toDec(b.factor)!);
  return { value: decString(r.value), exact: r.exact };
}

/**
 * A stored value of unit as text in the preferred unit, without the unit:
 * at most maxFrac (6) decimals, or 3 where the conversion is not exact
 * (kg → lb).
 */
export function formatMeasure(v: unknown, unit: string | undefined, p: Preferences = current, maxFrac = 6): string {
  const to = displayUnit(unit, p);
  if (!unit || to === unit) return formatDecimal(v, maxFrac, 0, p);
  const c = convert(v, unit, to);
  if (!c) return formatDecimal(v, maxFrac, 0, p);
  return formatDecimal(c.value, Math.min(maxFrac, c.exact ? 6 : 3), 0, p);
}

/** A stored value of unit as the text of an input, in the preferred unit and with the preferred decimal mark. */
export function measureInput(v: unknown, unit: string | undefined, p: Preferences = current): string {
  const to = displayUnit(unit, p);
  if (!unit || to === unit) return decimalInput(v, 15, p);
  const c = convert(v, unit, to);
  return c ? decimalInput(c.value, c.exact ? 15 : 6, p) : decimalInput(v, 15, p);
}

/** Text typed in the preferred unit as a decimal string in the stored unit; undefined if it is no number. */
export function parseMeasure(text: string, unit: string | undefined, p: Preferences = current): string | undefined {
  const s = parseDecimal(text, p);
  if (s === undefined) return undefined;
  const from = displayUnit(unit, p);
  if (!unit || from === unit) return s;
  return convert(s, from, unit)?.value;
}

// --- Dates and times ---

let wallFormat: { tz: string; f: Intl.DateTimeFormat } | undefined;

interface Wall {
  y: number;
  mo: number;
  d: number;
  h: number;
  mi: number;
  s: number;
}

/** The wall-clock time of t in the time zone tz. */
function wall(t: Date, tz: string): Wall {
  if (wallFormat?.tz !== tz) {
    wallFormat = {
      tz,
      f: new Intl.DateTimeFormat("en-US", {
        timeZone: tz,
        hourCycle: "h23",
        year: "numeric",
        month: "numeric",
        day: "numeric",
        hour: "numeric",
        minute: "numeric",
        second: "numeric",
      }),
    };
  }
  const n: Record<string, number> = {};
  for (const x of wallFormat.f.formatToParts(t)) n[x.type] = Number(x.value);
  return { y: n.year!, mo: n.month!, d: n.day!, h: n.hour! % 24, mi: n.minute!, s: n.second! };
}

const pad = (n: number, w = 2) => String(n).padStart(w, "0");

/** A calendar day as text in the preferred format. */
function dayText(y: number, mo: number, d: number, p: Preferences): string {
  return p.dateFormat.replace("YYYY", pad(y, 4)).replace("MM", pad(mo)).replace("DD", pad(d));
}

/** A clock time as text: 24h or 12h with AM/PM, with seconds if preferred. */
function clockText(h: number, mi: number, s: number, p: Preferences): string {
  const sec = p.showSeconds ? `:${pad(s)}` : "";
  if (p.timeFormat === "24h") return `${pad(h)}:${pad(mi)}${sec}`;
  return `${h % 12 === 0 ? 12 : h % 12}:${pad(mi)}${sec}\u202f${h < 12 ? "AM" : "PM"}`;
}

/** A point in time (RFC 3339 or Date) as date and time in the preferred time zone and format. */
export function formatDateTime(t: string | Date, p: Preferences = current): string {
  const d = typeof t === "string" ? new Date(t) : t;
  if (Number.isNaN(d.getTime())) return String(t);
  const w = wall(d, effectiveTimeZone(p));
  return `${dayText(w.y, w.mo, w.d, p)} ${clockText(w.h, w.mi, w.s, p)}`;
}

/** The clock time of t in the preferred time zone and clock; seconds: always (true) or as preferred. */
export function formatClock(t: Date, seconds?: boolean, p: Preferences = current): string {
  if (Number.isNaN(t.getTime())) return "";
  const w = wall(t, effectiveTimeZone(p));
  return clockText(w.h, w.mi, w.s, seconds ? { ...p, showSeconds: true } : p);
}

/** A day "YYYY-MM-DD" in the preferred format (a calendar day: no time zone shift). */
export function formatDate(day: string, p: Preferences = current): string {
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(day);
  return m ? dayText(Number(m[1]), Number(m[2]), Number(m[3]), p) : day;
}

/**
 * A day typed in the preferred date format (day and month may have one
 * digit, the year two: 2000 onwards), or as YYYY-MM-DD, as "YYYY-MM-DD";
 * undefined if it is no day. "." "/" and "-" count as separators in either.
 */
export function parseDate(text: string, p: Preferences = current): string | undefined {
  const t = text.trim();
  let y: number, mo: number, d: number;
  const iso = /^(\d{4})-(\d{1,2})-(\d{1,2})$/.exec(t);
  if (iso) {
    [y, mo, d] = [Number(iso[1]), Number(iso[2]), Number(iso[3])];
  } else {
    const parts = t.split(/[./-]/);
    const order = p.dateFormat.match(/YYYY|MM|DD/g) ?? ["YYYY", "MM", "DD"];
    if (parts.length !== 3 || parts.some((x) => !/^\d{1,4}$/.test(x))) return undefined;
    const at = (k: string) => parts[order.indexOf(k)]!;
    const year = at("YYYY");
    if (year.length !== 4 && year.length !== 2) return undefined;
    [y, mo, d] = [year.length === 2 ? 2000 + Number(year) : Number(year), Number(at("MM")), Number(at("DD"))];
  }
  const date = new Date(Date.UTC(y, mo - 1, d));
  if (date.getUTCFullYear() !== y || date.getUTCMonth() !== mo - 1 || date.getUTCDate() !== d) return undefined;
  return `${pad(y, 4)}-${pad(mo)}-${pad(d)}`;
}

/** A clock time typed as 14:30, 14:30:15, 2:30 PM or 2 pm (either clock, whatever the preference); undefined if it is none. */
export function parseClock(text: string): { h: number; mi: number; s: number } | undefined {
  const m = /^(\d{1,2})(?::(\d{2}))?(?::(\d{2}))?\s*([ap])\.?\s*m\.?$/i.exec(text.trim()) ?? /^(\d{1,2}):(\d{2})(?::(\d{2}))?()$/.exec(text.trim());
  if (!m) return undefined;
  let h = Number(m[1]);
  const mi = Number(m[2] ?? 0);
  const s = Number(m[3] ?? 0);
  if (m[4]) {
    if (h < 1 || h > 12) return undefined;
    h = (h % 12) + (m[4].toLowerCase() === "p" ? 12 : 0);
  }
  return h < 24 && mi < 60 && s < 60 ? { h, mi, s } : undefined;
}

/**
 * A point in time typed as a day (parseDate) and a clock time (parseClock),
 * separated by a space or a T, as wall time in the preferred time zone: as
 * RFC 3339 in UTC; undefined if it is none.
 */
export function parseDateTime(text: string, p: Preferences = current): string | undefined {
  const m = /^(\S+?)(?:\s+|T)(\d[\s\S]*)$/.exec(text.trim());
  const day = m && parseDate(m[1]!, p);
  const clock = m && parseClock(m[2]!);
  if (!day || !clock) return undefined;
  return fromZonedInput(`${day}T${pad(clock.h)}:${pad(clock.mi)}:${pad(clock.s)}`, p) || undefined;
}

/** The pattern of the preferred date format for people: "DD.MM.YYYY" → "dd.mm.yyyy". */
export function datePlaceholder(p: Preferences = current): string {
  return p.dateFormat.toLowerCase();
}

/** Today in the preferred time zone, "YYYY-MM-DD". */
export function todayISO(p: Preferences = current): string {
  const w = wall(new Date(), effectiveTimeZone(p));
  return `${pad(w.y, 4)}-${pad(w.mo)}-${pad(w.d)}`;
}

/** A point in time as the value of an <input type="datetime-local">, in the preferred time zone. */
export function toZonedInput(iso: string, p: Preferences = current): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  const w = wall(d, effectiveTimeZone(p));
  return `${pad(w.y, 4)}-${pad(w.mo)}-${pad(w.d)}T${pad(w.h)}:${pad(w.mi)}:${pad(w.s)}`;
}

/** The value of an <input type="datetime-local"> (wall time in the preferred time zone) as RFC 3339 in UTC; "" if invalid. */
export function fromZonedInput(value: string, p: Preferences = current): string {
  const m = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})(?::(\d{2})(?:\.\d+)?)?$/.exec(value);
  if (!m) return "";
  const [y, mo, d, h, mi, s] = [1, 2, 3, 4, 5, 6].map((i) => Number(m[i] ?? 0)) as [number, number, number, number, number, number];
  const target = Date.UTC(y, mo - 1, d, h, mi, s);
  if (Number.isNaN(target)) return "";
  const tz = effectiveTimeZone(p);
  // The zone's offset at a moment: its wall time read as UTC, minus the moment.
  const offset = (t: number) => {
    const w = wall(new Date(t), tz);
    return Date.UTC(w.y, w.mo - 1, w.d, w.h, w.mi, w.s) - t;
  };
  let t = target - offset(target);
  t = target - offset(t); // again, in case the offset changes in between (DST)
  return new Date(t).toISOString();
}

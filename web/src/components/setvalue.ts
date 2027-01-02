// The standard function "set" of the command bar (core/command.ts):
//
//   mas.itemhut -e set maxQty=12 pattern="2 x 3" [SKU-1,BOX;SKU-2,BOX]
//
// It sets fields of the records the command names, like Save for all in the
// detail panel: which fields it may set (settableFields), and the text typed
// as the value to save (parseSetValue), read like the record form reads its
// inputs: numbers with the preferred decimal mark and in the preferred unit
// (or with a unit of their own: 12kg, 600 mm), dates and times in the
// preferred format (or as YYYY-MM-DD; today, now), a choice by its value or
// title. A Multi Language Text gets the text in the content language, its
// other languages stay (valueFor).

import { setFunction } from "../core/command.ts";
import { fold } from "../core/text.ts";
import { fieldUnit, parseNumberInput, tableRows } from "../grid/format.ts";
import {
  contentLanguage,
  convert,
  datePlaceholder,
  formatDate,
  formatDateTime,
  parseDate,
  parseDateTime,
  parseDecimal,
  preferences,
  roundDecimal,
  todayISO,
  unitDimension,
} from "../grid/prefs.ts";
import { type FieldDef, type FieldType, type FieldValue, type ListMeta, mltextLang, mltextText, type RecordAction, type Row, type TableRow } from "../grid/types.ts";

/** All user-visible strings, ready for the i18n catalog. */
export const strings = {
  title: "Set a value",
  required: (field: string) => `${field} needs a value.`,
  number: (field: string, value: string) => `${field}: “${value}” is no number.`,
  integer: (field: string, value: string) => `${field}: “${value}” is no whole number.`,
  bool: (field: string, value: string) => `${field}: “${value}” is neither yes nor no.`,
  date: (field: string, value: string, example: string) => `${field}: “${value}” is no date; write it like ${example}, or today.`,
  datetime: (field: string, value: string, example: string) => `${field}: “${value}” is no time; write it like ${example}, or now.`,
  unit: (field: string, unit: string, want: string) => `${field}: ${unit} is no unit of it; write the value in ${want}.`,
  yesNo: "yes · no",
  codesHint: "A,B",
  clock12: "h:mm am",
  clock24: "hh:mm",
  today: "today",
  choice: (field: string, value: string, choices: string[]) => `${field}: “${value}” is none of ${choices.join(", ")}.`,
  noValue: "no value",
} as const;

/** The standard function, as the command bar offers it among the list's functions. */
export const setAction: RecordAction = { name: setFunction, title: strings.title, icon: "edit_note", multi: true };

/** The types set can write: not tables (but Multi Language Texts) and conditions. */
const settableTypes: ReadonlySet<FieldType> = new Set(["code", "string", "text", "number", "int", "bool", "datetime", "date", "choice", "codes", "mltext"]);

/** The fields of meta that set may change: those the role may change in a record that exists. */
export function settableFields(meta: ListMeta): FieldDef[] {
  if (!meta.canWrite) return [];
  return meta.fields.filter((f) => !f.readOnly && !f.immutable && settableTypes.has(f.type) && /^[A-Za-z_][A-Za-z0-9_.]{0,63}$/.test(f.name));
}

/** A value to set: the value to save, or for a Multi Language Text the text in a language. */
export type SetValue = { field: string; value: FieldValue } | { field: string; lang: string; text: string };

const yes = new Set(["true", "yes", "y", "1", "on", "x"]);
const no = new Set(["false", "no", "n", "0", "off"]);

/**
 * The text typed for field f as the value to set, or what is wrong with it.
 * typed is the value as the command keeps it, meaning the same whatever the
 * preferences later are: a number with its unit (12kg), a day typed in the
 * preferred format as YYYY-MM-DD; shown is the value for people.
 */
export function parseSetValue(f: FieldDef, input: string): { value: SetValue; typed: string; shown: string } | { error: string } {
  const text = f.type === "text" ? input : input.trim();
  const ok = (value: FieldValue, typed = text, shown = text === "" ? strings.noValue : text) => ({ value: { field: f.name, value }, typed, shown });
  if (f.type === "mltext") {
    const t = text.trim();
    return { value: { field: f.name, lang: contentLanguage(), text: t }, typed: t, shown: t === "" ? strings.noValue : t };
  }
  if (f.type === "codes") {
    const codes = [...new Set(text.split(",").map((c) => c.trim()).filter((c) => c !== ""))];
    if (codes.length === 0 && f.required) return { error: strings.required(f.title) };
    return ok(codes, codes.join(","), codes.length === 0 ? strings.noValue : codes.join(", "));
  }
  if (text === "") return f.required ? { error: strings.required(f.title) } : ok(null, "");
  switch (f.type) {
    case "number":
    case "int":
      return parseNumber(f, text);
    case "bool": {
      const b = fold(text);
      if (yes.has(b)) return ok(true);
      if (no.has(b)) return ok(false);
      return { error: strings.bool(f.title, text) };
    }
    case "date": {
      if (fold(text) === strings.today) return ok(todayISO(), text, formatDate(todayISO()));
      const day = parseDate(text);
      return day ? ok(day, day, formatDate(day)) : { error: strings.date(f.title, text, formatDate(todayISO())) };
    }
    case "datetime": {
      if (fold(text) === "now") return ok(new Date().toISOString());
      // With a zone (Z, +01:00): that moment; else the wall time in the preferred time zone.
      const at = /(Z|[+-]\d{2}:\d{2})$/i.test(text) && !Number.isNaN(Date.parse(text)) ? new Date(text).toISOString() : parseDateTime(text);
      return at ? ok(at, at, formatDateTime(at)) : { error: strings.datetime(f.title, text, formatDateTime(new Date())) };
    }
    case "choice": {
      const t = fold(text);
      const options = (f.options ?? []).filter((o) => !o.inactive);
      const o = options.find((x) => fold(x.value) === t) ?? options.find((x) => fold(x.title) === t);
      return o ? ok(o.value, o.value, o.title) : { error: strings.choice(f.title, text, options.map((x) => x.value)) };
    }
    default:
      return ok(text);
  }
}

/**
 * A number typed for f: in the preferred unit of its dimension, or with a
 * unit of its own at the end (12kg, 600 mm, 2.5 lb); with the decimals f
 * allows where it is converted. typed has the unit it was read in.
 */
function parseNumber(f: FieldDef, text: string): { value: SetValue; typed: string; shown: string } | { error: string } {
  const m = /^(.*?\d)\s*([A-Za-zµ³]+)$/.exec(text);
  const preferred = fieldUnit(f);
  let n: number | string | undefined;
  let number = text;
  let unit = preferred;
  if (m) {
    number = m[1]!;
    unit = m[2]!;
    const same = unit === f.unit || unit === preferred;
    if (!f.unit || (!same && unitDimension(unit) !== unitDimension(f.unit))) return { error: strings.unit(f.title, unit, preferred || strings.noValue) };
    if (unit === preferred) n = parseNumberInput(f, number);
    else {
      let s = parseDecimal(number);
      const c = s === undefined ? undefined : convert(s, unit, f.unit);
      s = c?.value;
      if (s !== undefined && f.decimals !== undefined && unit !== f.unit) s = roundDecimal(s, f.decimals);
      n = s === undefined ? undefined : Number.isFinite(Number(s)) && String(Number(s)) === s ? Number(s) : s;
    }
  } else n = parseNumberInput(f, text);
  if (n === undefined) return { error: strings.number(f.title, text) };
  if (f.type === "int" && !/^-?\d+$/.test(String(n))) return { error: strings.integer(f.title, text) };
  return { value: { field: f.name, value: n }, typed: unit ? `${number}${unit}` : number, shown: unit ? `${number} ${unit}` : number };
}

/** What to type for f, for the command bar's hint: its (preferred) unit, the date format, yes or no … */
export function valueHint(f: FieldDef): string {
  switch (f.type) {
    case "number":
    case "int":
      return fieldUnit(f);
    case "date":
      return datePlaceholder();
    case "datetime":
      return `${datePlaceholder()} ${preferences().timeFormat === "12h" ? strings.clock12 : strings.clock24}`;
    case "bool":
      return strings.yesNo;
    case "codes":
      return strings.codesHint;
    default:
      return "";
  }
}

/** The value to save in row for v: a Multi Language Text with the text in v's language in place of the one there (none if it is empty). */
export function valueFor(row: Row, v: SetValue): FieldValue {
  if (!("text" in v)) return v.value;
  const rows: TableRow[] = tableRows(row[v.field])
    .map((r) => ({ [mltextLang]: String(r[mltextLang] ?? ""), [mltextText]: String(r[mltextText] ?? "") }))
    .filter((r) => r[mltextLang] !== v.lang);
  if (v.text !== "") rows.push({ [mltextLang]: v.lang, [mltextText]: v.text });
  return rows.length > 0 ? rows : null;
}

/** Whether row has value in field already (then nothing is saved). */
export function hasValue(row: Row, field: string, value: FieldValue): boolean {
  const cur = row[field];
  if (value === null) return cur === undefined || cur === null || cur === "" || (Array.isArray(cur) && cur.length === 0);
  if (Array.isArray(value)) {
    const rows = value.map((x) => (typeof x === "object" ? JSON.stringify(x) : String(x)));
    const have = Array.isArray(cur) ? cur.map((x) => (typeof x === "object" && x !== null ? JSON.stringify(x) : String(x))) : [];
    return rows.length === have.length && rows.every((x) => have.includes(x));
  }
  return cur !== undefined && cur !== null && String(cur) === String(value);
}

/** What is set, for a question or a message: "Max. load = 12 kg, Pattern = no value" (shown: parseSetValue's). */
export function describeSet(fields: readonly FieldDef[], set: readonly { field: string; shown: string }[]): string {
  return set.map((a) => `${fields.find((f) => f.name === a.field)?.title ?? a.field} = ${a.shown}`).join(", ");
}

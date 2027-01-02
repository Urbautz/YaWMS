import assert from "node:assert/strict";
import { test } from "node:test";
import {
  convert,
  decimalInput,
  defaultPreferences,
  displayUnit,
  formatCurrency,
  formatDate,
  formatDateTime,
  formatDecimal,
  formatMeasure,
  fromZonedInput,
  measureInput,
  parseClock,
  parseDate,
  parseDateTime,
  parseDecimal,
  parseMeasure,
  type Preferences,
  toZonedInput,
} from "./prefs.ts";

const de: Preferences = {
  decimalSeparator: ",",
  thousandsSeparator: ".",
  currencyPosition: "after",
  currencySpace: true,
  currencyDecimals: "currency",
  currencyNegative: "leading",
  dateFormat: "DD.MM.YYYY",
  timeFormat: "24h",
  showSeconds: false,
  timeZone: "Europe/Berlin",
  weightUnit: "kg",
  lengthUnit: "m",
  volumeUnit: "l",
};
const us: Preferences = {
  ...de,
  decimalSeparator: ".",
  thousandsSeparator: ",",
  currencyPosition: "before",
  currencySpace: false,
  dateFormat: "MM/DD/YYYY",
  timeFormat: "12h",
  timeZone: "America/New_York",
  weightUnit: "lb",
  lengthUnit: "in",
  volumeUnit: "gal",
};

test("formatDecimal: separators, rounding, decimals as strings", () => {
  assert.equal(formatDecimal(1234567.891, 6, 0, de), "1.234.567,891");
  assert.equal(formatDecimal(1234567.891, 2, 0, us), "1,234,567.89");
  assert.equal(formatDecimal("-0.0000004", 6, 0, de), "0"); // no "-0"
  assert.equal(formatDecimal("1.1200000111", 6, 0, de), "1,12");
  assert.equal(formatDecimal("99999.9999995", 6, 0, us), "100,000");
  assert.equal(formatDecimal(1e21, 6, 0, us), "1,000,000,000,000,000,000,000");
  assert.equal(formatDecimal(1.5e-7, 9, 0, us), "0.00000015");
  assert.equal(formatDecimal(2.5, 6, 2, { ...de, thousandsSeparator: "'" }), "2,50");
  assert.equal(formatDecimal(12345, 6, 0, { ...de, thousandsSeparator: " " }), "12\u202f345");
  assert.equal(formatDecimal(12345, 6, 0, { ...de, thousandsSeparator: "" }), "12345");
  assert.equal(formatDecimal("n/a", 6, 0, de), "n/a");
  assert.equal(formatDecimal(null, 6, 0, de), "");
});

test("parseDecimal: the preferred separators, leniently", () => {
  assert.equal(parseDecimal("1.234,5", de), "1234.5");
  assert.equal(parseDecimal(" -12,50 ", de), "-12.5");
  assert.equal(parseDecimal("1,234.5", us), "1234.5");
  assert.equal(parseDecimal("1 234,5", { ...de, thousandsSeparator: " " }), "1234.5");
  assert.equal(parseDecimal("1'234.5", { ...us, thousandsSeparator: "'" }), "1234.5");
  // "." is no thousands separator here, so it is a decimal mark too
  assert.equal(parseDecimal("2.5", { ...de, thousandsSeparator: "'" }), "2.5");
  assert.equal(parseDecimal("1,2,3", { ...de, thousandsSeparator: "" }), undefined);
  assert.equal(parseDecimal("12a", de), undefined);
  assert.equal(parseDecimal("", de), undefined);
  assert.equal(decimalInput("1234.5", 15, de), "1234,5");
});

test("formatCurrency: position, space, decimals, negatives", () => {
  assert.equal(formatCurrency(1.12, "EUR", de), "1,12\u00a0€");
  assert.equal(formatCurrency(-1.14, "EUR", de), "-1,14\u00a0€");
  assert.equal(formatCurrency("1.1200000111", "EUR", { ...de, currencyDecimals: "all", currencySpace: false }), "1,1200000111€");
  assert.equal(formatCurrency(1.1, "EUR", { ...de, currencyDecimals: "all" }), "1,10\u00a0€");
  assert.equal(formatCurrency(-1.12, "EUR", { ...us, currencyNegative: "trailing" }), "€1.12-");
  assert.equal(formatCurrency(-1234.5, "USD", { ...us, currencyNegative: "parentheses" }), "($1,234.50)");
  assert.equal(formatCurrency(1234.5, "JPY", us), "¥1,235");
});

test("units: exact conversion in, rounded display out", () => {
  assert.equal(displayUnit("kg", us), "lb");
  assert.equal(displayUnit("m", us), "in");
  assert.equal(displayUnit("pcs", us), "pcs");
  assert.equal(displayUnit(undefined, us), "");
  assert.deepEqual(convert("2500", "kg", "g"), { value: "2500000", exact: true });
  assert.equal(convert(2500, "kg", "lb")?.exact, false);
  assert.equal(formatMeasure(2500, "kg", us), "5,511.557");
  assert.equal(formatMeasure(2500, "kg", { ...de, weightUnit: "mg" }), "2.500.000.000");
  assert.equal(formatMeasure(1.2, "m", { ...de, lengthUnit: "cm" }), "120");
  assert.equal(formatMeasure(1, "m", { ...de, lengthUnit: "yd" }), "1,094");
  assert.equal(formatMeasure(1.5, "l", { ...de, volumeUnit: "ml" }), "1.500");
  assert.equal(formatMeasure(2000, "l", { ...de, volumeUnit: "m³" }), "2");
  // No unit chosen: the one of the locale, which differs between machines.
  assert.equal(formatMeasure(1, "l", { ...de, volumeUnit: "" }), defaultPreferences().volumeUnit === "gal" ? "0,264" : "1");
  // Typed in the preferred unit, stored exactly in the field's unit.
  assert.equal(parseMeasure("5000", "kg", us), "2267.96185");
  assert.equal(parseMeasure("10", "m", us), "0.254");
  assert.equal(parseMeasure("1.500", "kg", { ...de, weightUnit: "g" }), "1.5");
  assert.equal(parseMeasure("abc", "kg", us), undefined);
  assert.equal(measureInput(2500, "kg", us), "5511.556555");
  assert.equal(measureInput("0.254", "m", us), "10");
});

test("dates and times: format, clock and time zone", () => {
  const t = "2026-03-29T00:30:05Z"; // 01:30 in Berlin, DST starts at 02:00
  assert.equal(formatDateTime(t, de), "29.03.2026 01:30");
  assert.equal(formatDateTime(t, { ...de, showSeconds: true }), "29.03.2026 01:30:05");
  assert.equal(formatDateTime(t, us), "03/28/2026 8:30\u202fPM");
  assert.equal(formatDateTime("2026-01-01T12:00:00Z", { ...us, timeZone: "UTC" }), "01/01/2026 12:00\u202fPM");
  assert.equal(formatDateTime("2026-01-01T00:00:00Z", { ...us, timeZone: "UTC" }), "01/01/2026 12:00\u202fAM");
  assert.equal(formatDate("2026-12-21", { ...de, dateFormat: "YYYY/MM/DD" }), "2026/12/21");
  assert.equal(formatDate("2026-12-21", us), "12/21/2026");
  assert.equal(toZonedInput(t, de), "2026-03-29T01:30:05");
  assert.equal(fromZonedInput("2026-03-29T01:30:05", de), "2026-03-29T00:30:05.000Z");
  assert.equal(fromZonedInput("2026-03-29T03:30", de), "2026-03-29T01:30:00.000Z"); // after the switch: UTC+2
  assert.equal(fromZonedInput("2026-07-01T12:00", us), "2026-07-01T16:00:00.000Z");
  assert.equal(fromZonedInput("nope", de), "");
});

test("defaultPreferences follow the locale", () => {
  const g = defaultPreferences("de-DE");
  assert.equal(g.decimalSeparator, ",");
  assert.equal(g.thousandsSeparator, ".");
  assert.equal(g.currencyPosition, "after");
  assert.equal(g.currencySpace, true);
  assert.equal(g.dateFormat, "DD.MM.YYYY");
  assert.equal(g.timeFormat, "24h");
  assert.equal(g.weightUnit, "kg");
  const a = defaultPreferences("en-US");
  assert.equal(a.decimalSeparator, ".");
  assert.equal(a.thousandsSeparator, ",");
  assert.equal(a.currencyPosition, "before");
  assert.equal(a.dateFormat, "MM/DD/YYYY");
  assert.equal(a.timeFormat, "12h");
  assert.equal(a.weightUnit, "lb");
  assert.equal(a.lengthUnit, "in");
  assert.equal(defaultPreferences("sv-SE").dateFormat, "YYYY-MM-DD");
});

test("parseDate: the preferred format, or YYYY-MM-DD", () => {
  assert.equal(parseDate("31.01.2027", de), "2027-01-31");
  assert.equal(parseDate("1.2.27", de), "2027-02-01", "short day, month and year");
  assert.equal(parseDate("01/31/2027", us), "2027-01-31");
  assert.equal(parseDate("2027-01-31", us), "2027-01-31", "ISO in any format");
  assert.equal(parseDate("2027/01/31", { ...de, dateFormat: "YYYY/MM/DD" }), "2027-01-31");
  assert.equal(parseDate("31.02.2027", de), undefined, "no such day");
  assert.equal(parseDate("01/31/2027", de), undefined, "month 31");
  assert.equal(parseDate("31.01.", de), undefined);
});

test("parseClock: either clock", () => {
  assert.deepEqual(parseClock("14:30"), { h: 14, mi: 30, s: 0 });
  assert.deepEqual(parseClock("2:30:15 PM"), { h: 14, mi: 30, s: 15 });
  assert.deepEqual(parseClock("12 am"), { h: 0, mi: 0, s: 0 });
  assert.deepEqual(parseClock("12:05 p.m."), { h: 12, mi: 5, s: 0 });
  assert.equal(parseClock("14"), undefined, "an hour alone only with AM/PM");
  assert.equal(parseClock("13 pm"), undefined);
  assert.equal(parseClock("24:00"), undefined);
});

test("parseDateTime: day and time as wall time in the preferred time zone", () => {
  assert.equal(parseDateTime("31.01.2027 14:30", de), "2027-01-31T13:30:00.000Z");
  assert.equal(parseDateTime("07/01/2027 2:30 PM", us), "2027-07-01T18:30:00.000Z");
  assert.equal(parseDateTime("2027-01-31T14:30", de), "2027-01-31T13:30:00.000Z");
  assert.equal(parseDateTime("31.01.2027", de), undefined, "the time is needed");
});

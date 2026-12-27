import assert from "node:assert/strict";
import { test } from "node:test";
import { aggChoices } from "./aggregate.ts";
import { codesSummary, codeText, currencyOf, formatValue, mltextShown, rangeText, tableText } from "./format.ts";
import { browserLanguage, defaultPreferences, setPreferences } from "./prefs.ts";
import type { FieldDef } from "./types.ts";

const roles: FieldDef = { name: "roles", title: "Roles", type: "codes", ops: ["eq"], groupable: false, all: true };

test("codes: joined, * is All, no aggregates", () => {
  assert.equal(formatValue(roles, ["ADMIN", "PICKER"]), "ADMIN, PICKER");
  assert.equal(formatValue(roles, ["*"]), "All");
  assert.equal(formatValue(roles, []), "");
  assert.equal(codeText("WH1"), "WH1");
  assert.deepEqual(aggChoices(roles), ["none"]);
});

test("number ranges: a UUID with its dashes, other numbers as they are", () => {
  const run: FieldDef = { name: "run", title: "Run", type: "code", ops: ["eq"], groupable: true, numberRange: "WORKFLOW_RUN" };
  const runs: FieldDef = { ...run, name: "workflowRuns", type: "codes", groupable: false };
  assert.equal(formatValue(run, "01A2B6837C007ABC8DEF0123456789AB"), "01a2b683-7c00-7abc-8def-0123456789ab");
  assert.equal(formatValue(runs, ["3D0F1B9E6C1A4F8E9B7D2A5C8E4F1A60", "17"]), "3d0f1b9e-6c1a-4f8e-9b7d-2a5c8e4f1a60, 17");
  assert.equal(formatValue(run, "WF-202612-A0DF3C"), "WF-202612-A0DF3C");
  // 32 hex digits that are no UUID of version 4 or 7.
  assert.equal(rangeText("ABCDEF01234520261227000000000001"), "ABCDEF01234520261227000000000001");
  assert.equal(formatValue({ name: "code", title: "Code", type: "code", ops: ["eq"], groupable: true }, "01A2B6837C007ABC8DEF0123456789AB"), "01A2B6837C007ABC8DEF0123456789AB");
});

const description: FieldDef = {
  name: "description",
  title: "Description",
  type: "mltext",
  ops: ["like"],
  groupable: false,
  join: ": ",
  fields: [
    { name: "lang", title: "Language", type: "code", ops: [], groupable: false, lowercase: true },
    { name: "text", title: "Text", type: "string", ops: [], groupable: false },
  ],
};

test("mltext: the content language, else English, else the first text", () => {
  const texts = [
    { lang: "fr", text: "Boîte" },
    { lang: "en", text: "Box" },
    { lang: "de", text: "Kiste" },
  ];
  assert.equal(mltextShown(texts, "de"), "Kiste");
  assert.equal(mltextShown(texts, "xx"), mltextShown(texts, browserLanguage() === "fr" ? "fr" : browserLanguage() === "de" ? "de" : "en")); // the browser's, then English
  assert.equal(mltextShown([{ lang: "zu", text: "Ibhokisi" }, { lang: "en", text: "Box" }], "xx"), "Box");
  assert.equal(mltextShown([{ lang: "zu", text: "Ibhokisi" }], "xx"), "Ibhokisi");
  assert.equal(mltextShown([], "de"), "");
  assert.equal(mltextShown(undefined), "");
  try {
    setPreferences({ ...defaultPreferences("en-US"), contentLanguage: "de" });
    assert.equal(formatValue(description, texts), "Kiste");
  } finally {
    setPreferences(defaultPreferences("en-US"));
  }
  assert.equal(tableText(description, texts), "fr: Boîte, en: Box, de: Kiste");
  assert.deepEqual(aggChoices(description), ["none"]);
});

test("rows: each row joined, one unit for measures", () => {
  const ids: FieldDef = {
    name: "otherIds",
    title: "Other IDs",
    type: "rows",
    ops: ["like"],
    groupable: false,
    join: ":",
    fields: [
      { name: "type", title: "Type", type: "string", ops: [], groupable: false },
      { name: "value", title: "Value", type: "string", ops: [], groupable: false },
    ],
  };
  assert.equal(formatValue(ids, [{ type: "MPN", value: "A-100" }, { type: "OLD", value: "77" }]), "MPN:A-100, OLD:77");
  assert.equal(formatValue(ids, []), "");
  const parts: FieldDef = {
    name: "ind_parts",
    title: "Parts",
    type: "rows",
    ops: [],
    groupable: false,
    join: " · ",
    fields: [
      { name: "part", title: "Part", type: "string", ops: [], groupable: false },
      { name: "qty", title: "Quantity", type: "int", ops: [], groupable: false },
      { name: "spare", title: "Spare", type: "bool", ops: [], groupable: false },
      { name: "size", title: "Size", type: "choice", ops: [], groupable: false, options: [{ value: "l", title: "Large" }] },
    ],
  };
  assert.equal(formatValue(parts, [{ part: "Bolt", qty: 4, spare: true, size: "l" }, { part: "Nut", spare: false }]), "Bolt · 4 · Spare · Large, Nut");
  const mm = (name: string): FieldDef => ({ name, title: name, type: "int", ops: [], groupable: false, unit: "mm" });
  const folded: FieldDef = { name: "folded", title: "Folded", type: "rows", ops: [], groupable: false, join: " × ", fields: [mm("lengthMm"), mm("widthMm"), mm("heightMm")] };
  try {
    setPreferences({ ...defaultPreferences("de-DE"), lengthUnit: "mm" });
    assert.equal(formatValue(folded, [{ lengthMm: 600, widthMm: 400, heightMm: 30 }]), "600 × 400 × 30 mm");
  } finally {
    setPreferences(defaultPreferences("en-US"));
  }
});

test("currencyOf: the currency of the row's company", () => {
  const price: FieldDef = { name: "values.sales", title: "Sales", type: "number", ops: [], groupable: false, currencyOf: "company" };
  assert.equal(currencyOf(price, { "company@currency": "USD" }), "USD");
  assert.equal(currencyOf(price, {}), "");
  assert.equal(currencyOf({ ...price, currency: "EUR" }, { "company@currency": "USD" }), "EUR");
  assert.match(formatValue(price, 12.5, { "company@currency": "USD" }), /\$|USD/);
  assert.ok(!/\$|USD|€/.test(formatValue(price, 12.5)));
});

test("codesSummary: more than 9 codes are n entries", () => {
  assert.equal(codesSummary(["A", "B", "C", "D", "E", "F", "G", "H", "I"]), "");
  assert.equal(codesSummary(["A", "B", "C", "D", "E", "F", "G", "H", "I", "J"]), "10 entries");
});

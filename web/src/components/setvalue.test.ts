import assert from "node:assert/strict";
import { test } from "node:test";
import { defaultPreferences, setPreferences } from "../grid/prefs.ts";
import type { FieldDef, ListMeta } from "../grid/types.ts";
import { describeSet, hasValue, parseSetValue, settableFields, valueFor, valueHint } from "./setvalue.ts";

const field = (name: string, type: FieldDef["type"], more: Partial<FieldDef> = {}): FieldDef => ({ name, title: name.toUpperCase(), type, ops: [], groupable: false, ...more });
const value = (f: FieldDef, text: string) => {
  const r = parseSetValue(f, text);
  return "value" in r ? r.value : { error: r.error };
};

test("settableFields: what the role may change in a record that exists", () => {
  const meta = {
    canWrite: true,
    fields: [
      field("name", "string"),
      field("code", "code", { immutable: true }),
      field("createdAt", "datetime", { readOnly: true }),
      field("dims", "rows"),
      field("address.street", "string"),
      field("title", "mltext"),
    ],
  } as ListMeta;
  assert.deepEqual(
    settableFields(meta).map((f) => f.name),
    ["name", "address.street", "title"],
  );
  assert.deepEqual(settableFields({ ...meta, canWrite: false }), []);
});

test("parseSetValue: numbers with the preferred decimal mark", () => {
  setPreferences({ ...defaultPreferences("de-DE"), thousandsSeparator: "." });
  assert.deepEqual(value(field("qty", "number"), "1.234,5"), { field: "qty", value: 1234.5 });
  assert.deepEqual(value(field("qty", "int"), "12"), { field: "qty", value: 12 });
  assert.match(String((value(field("qty", "int"), "1,5") as { error: string }).error), /no whole number/);
  assert.match(String((value(field("qty", "number"), "abc") as { error: string }).error), /no number/);
  setPreferences(defaultPreferences("en-US"));
});

test("parseSetValue: yes and no, choices, dates, codes, no value", () => {
  assert.deepEqual(value(field("active", "bool"), "No"), { field: "active", value: false });
  assert.deepEqual(value(field("active", "bool"), "yes"), { field: "active", value: true });
  assert.ok("error" in (value(field("active", "bool"), "maybe") as object));
  const kind = field("kind", "choice", { options: [{ value: "box", title: "Box" }, { value: "old", title: "Old", inactive: true }, { value: "pallet", title: "Euro pallet" }] });
  assert.deepEqual(value(kind, "BOX"), { field: "kind", value: "box" });
  assert.deepEqual(value(kind, "euro pallet"), { field: "kind", value: "pallet" }, "by its title");
  assert.ok("error" in (value(kind, "old") as object), "not an inactive one");
  assert.deepEqual(value(field("due", "date"), "2027-01-31"), { field: "due", value: "2027-01-31" });
  assert.deepEqual(value(field("due", "date"), "01/31/2027"), { field: "due", value: "2027-01-31" }, "in the preferred format (en-US)");
  assert.ok("error" in (value(field("due", "date"), "31.01.2027") as object));
  assert.deepEqual(value(field("roles", "codes"), "A, B,A"), { field: "roles", value: ["A", "B"] });
  assert.deepEqual(value(field("note", "string"), " "), { field: "note", value: null });
  assert.ok("error" in (value(field("note", "string", { required: true }), "") as object));
  assert.deepEqual(value(field("note", "text"), " two  spaces "), { field: "note", value: " two  spaces " }, "texts as typed");
});

test("valueFor: a Multi Language Text keeps its other languages", () => {
  const row = { id: "1", title: [{ lang: "en", text: "Box" }, { lang: "de", text: "Kiste" }] };
  assert.deepEqual(valueFor(row, { field: "title", lang: "de", text: "Karton" }), [
    { lang: "en", text: "Box" },
    { lang: "de", text: "Karton" },
  ]);
  assert.deepEqual(valueFor(row, { field: "title", lang: "de", text: "" }), [{ lang: "en", text: "Box" }], "empty: the language goes");
  assert.equal(valueFor({ id: "2" }, { field: "title", lang: "de", text: "" }), null);
  assert.equal(valueFor(row, { field: "qty", value: 5 }), 5);
});

test("hasValue: nothing to save", () => {
  const row = { id: "1", qty: 5, note: "", roles: ["A", "B"] };
  assert.ok(hasValue(row, "qty", 5));
  assert.ok(!hasValue(row, "qty", 6));
  assert.ok(hasValue(row, "note", null));
  assert.ok(hasValue(row, "roles", ["B", "A"]));
  assert.ok(!hasValue(row, "roles", ["A"]));
  assert.ok(hasValue(row, "missing", null));
});

test("describeSet: titles and values", () => {
  assert.equal(
    describeSet([field("qty", "int")], [
      { field: "qty", shown: "12 kg" },
      { field: "x", shown: "no value" },
    ]),
    "QTY = 12 kg, x = no value",
  );
});

const typedShown = (f: FieldDef, text: string) => {
  const r = parseSetValue(f, text);
  return "value" in r ? [r.value, r.typed, r.shown] : r.error;
};

test("parseSetValue: measures in the preferred unit, or with a unit of their own", () => {
  setPreferences({ ...defaultPreferences("de-DE"), weightUnit: "kg", lengthUnit: "mm" });
  const tara = field("taraMg", "int", { unit: "mg", decimals: 0 });
  assert.deepEqual(typedShown(tara, "1,5"), [{ field: "taraMg", value: 1500000 }, "1,5kg", "1,5 kg"], "the preferred unit, kept with the value");
  assert.deepEqual(typedShown(tara, "250 g"), [{ field: "taraMg", value: 250000 }, "250g", "250 g"]);
  assert.deepEqual(typedShown(tara, "1lb"), [{ field: "taraMg", value: 453592 }, "1lb", "1 lb"], "rounded to the decimals of the field");
  assert.deepEqual(typedShown(tara, "1,5kg")[0], { field: "taraMg", value: 1500000 }, "read back as kept");
  assert.match(String(typedShown(tara, "2 mm")), /mm is no unit of it; write the value in kg/);
  assert.match(String(typedShown(field("qty", "int"), "2kg")), /kg is no unit of it/);
  assert.equal(valueHint(tara), "kg");
  assert.equal(valueHint(field("len", "int", { unit: "mm" })), "mm");
  setPreferences(defaultPreferences("en-US"));
});

test("parseSetValue: dates and times in the preferred format", () => {
  setPreferences({ ...defaultPreferences("de-DE"), dateFormat: "DD.MM.YYYY", timeFormat: "24h", timeZone: "Europe/Berlin" });
  assert.deepEqual(typedShown(field("due", "date"), "31.1.2027"), [{ field: "due", value: "2027-01-31" }, "2027-01-31", "31.01.2027"], "kept as YYYY-MM-DD");
  assert.deepEqual(typedShown(field("at", "datetime"), "31.01.2027 14:30")[0], { field: "at", value: "2027-01-31T13:30:00.000Z" });
  assert.deepEqual(typedShown(field("at", "datetime"), "2027-01-31T13:30:00Z")[0], { field: "at", value: "2027-01-31T13:30:00.000Z" });
  assert.match(String(typedShown(field("due", "date"), "2027/31/01")), /no date; write it like \d{2}\.\d{2}\.\d{4}, or today/);
  assert.match(String(typedShown(field("at", "datetime"), "31.01.2027")), /no time/);
  assert.equal(valueHint(field("due", "date")), "dd.mm.yyyy");
  assert.equal(valueHint(field("at", "datetime")), "dd.mm.yyyy hh:mm");
  setPreferences(defaultPreferences("en-US"));
});

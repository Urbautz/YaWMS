import assert from "node:assert/strict";
import { test } from "node:test";
import { aggChoices, aggOf, aggRequest, aggText, clampFrozen, moveItem } from "./aggregate.ts";
import { defaultPreferences, setPreferences } from "./prefs.ts";
import type { FieldDef } from "./types.ts";

// Fixed preferences: German separators, kg, whatever the machine's locale.
setPreferences({ ...defaultPreferences("de-DE"), weightUnit: "kg" });

const code: FieldDef = { name: "code", title: "Code", type: "code", ops: [], groupable: true };
const load: FieldDef = { name: "maxWeightKg", title: "Max. load", type: "number", unit: "kg", ops: [], groupable: true };
const active: FieldDef = { name: "active", title: "Active", type: "bool", ops: [], groupable: true };
const created: FieldDef = { name: "createdAt", title: "Created", type: "datetime", ops: [], groupable: true };

test("aggChoices and aggOf: per type, default first, unknown choices fall back", () => {
  assert.deepEqual(aggChoices(code), ["distinct", "min", "max", "none"]);
  assert.deepEqual(aggChoices(created), ["distinct", "min", "max", "none"]);
  assert.deepEqual(aggChoices(load), ["sum", "avg", "min", "max", "none"]);
  assert.deepEqual(aggChoices(active), ["yes", "no", "none"]);
  assert.equal(aggOf(load, undefined), "sum");
  assert.equal(aggOf(load, "avg"), "avg");
  assert.equal(aggOf(active, "min"), "yes"); // not offered for yes/no
});

test("aggRequest: one function per column, none left out", () => {
  assert.deepEqual(aggRequest([code, load, active], { maxWeightKg: "max", active: "none" }), ["code:distinct", "maxWeightKg:max"]);
  assert.deepEqual(aggRequest([active], { active: "none" }), []);
});

test("aggText: the requested value, formatted like the column", () => {
  assert.deepEqual(aggText(load, "sum", { sum: "4525.5" }), { label: "Σ", value: "4.525,5 kg", labelAfter: false, title: "Sum: 4.525,5 kg" });
  assert.equal(aggText(load, "avg", { avg: 1508.3333333333333 })?.value, "1.508,33 kg");
  assert.deepEqual(aggText(code, "distinct", { distinct: 4 }), { label: "distinct", value: "4", labelAfter: true, title: "Count distinct: 4" });
  assert.equal(aggText(code, "max", { max: "WEB" })?.value, "WEB");
  assert.equal(aggText(active, "no", { no: 0 })?.value, "0");
  assert.equal(aggText(code, "min", {}), undefined); // no row has a value
  assert.equal(aggText(code, "none", { distinct: 1 }), undefined);
  assert.equal(aggText(code, "distinct", undefined), undefined);
});

test("clampFrozen and moveItem", () => {
  assert.equal(clampFrozen(undefined, 5), 0);
  assert.equal(clampFrozen(3, 2), 2);
  assert.equal(clampFrozen(-1, 2), 0);
  assert.equal(clampFrozen(6, 10), 4); // maxFrozen
  assert.deepEqual(moveItem(["a", "b", "c", "d"], 0, 2), ["b", "c", "a", "d"]);
  assert.deepEqual(moveItem(["a", "b", "c", "d"], 3, 0), ["d", "a", "b", "c"]);
  assert.deepEqual(moveItem(["a", "b"], 1, 9), ["a", "b"]);
});

test("choices, days and amounts", () => {
  const state: FieldDef = { name: "state", title: "State", type: "choice", ops: [], groupable: true, options: [{ value: "in_use", title: "In use" }] };
  const expiry: FieldDef = { name: "expiry", title: "Expiry", type: "date", ops: [], groupable: true };
  const price: FieldDef = { name: "price", title: "Price", type: "number", currency: "EUR", ops: [], groupable: true };
  assert.equal(aggOf(state, undefined), "distinct");
  assert.equal(aggText(expiry, "max", { max: "2026-12-24" })?.value, "24.12.2026");
  assert.match(aggText(price, "sum", { sum: "1234.50" })!.value, /1\.234,50/);
});

import assert from "node:assert/strict";
import { test } from "node:test";
import { comparableFields, describe, dropIncomplete, fieldMap, isComplete } from "./filter.ts";
import { conditionText, highlight, parse, ParseError, print, type RuleSyntax } from "./filterexpr.ts";
import { formatValue } from "./format.ts";
import type { FieldDef, FilterGroup, Op } from "./types.ts";

// The conditions of plausibility rules: comparisons with fields, fields of
// related records, counts.

const text: Op[] = ["eq", "ne", "like", "notLike", "in", "notIn", "gt", "ge", "lt", "le", "between", "empty", "notEmpty"];
const num: Op[] = ["eq", "ne", "gt", "ge", "lt", "le", "between", "in", "notIn", "empty", "notEmpty"];
const ruleFields: FieldDef[] = [
  { name: "code", title: "Code", type: "code", ops: text, groupable: true },
  { name: "maxWeightKg", title: "Max. load", type: "number", unit: "kg", ops: num, groupable: true },
  { name: "active", title: "Active", type: "bool", ops: ["eq", "ne"], groupable: true },
  { name: "version", title: "Version", type: "int", ops: num, groupable: true },
  { name: "minWeightKg", title: "Min. load", type: "number", unit: "kg", ops: num, groupable: true },
  { name: "tags", title: "Tags", type: "codes", ops: ["eq", "ne", "in", "notIn", "like", "notLike", "empty", "notEmpty"], groupable: false },
  { name: "type.active", title: "Type › Active", type: "bool", ops: ["eq", "ne"], groupable: true },
];
const items: FieldDef[] = [
  { name: "sku", title: "SKU", type: "string", ops: ["eq", "like", "empty", "notEmpty"], groupable: true },
  { name: "abcClass", title: "ABC class", type: "choice", options: [{ value: "A", title: "A" }], ops: ["eq", "ne", "in", "notIn", "empty", "notEmpty"], groupable: true },
];
const rule: RuleSyntax = { counts: [{ ref: "mas.item:company", title: "Items", fields: items }] };

test("rules: a field compared with a field, and fields of related records", () => {
  assert.deepEqual(parse("maxWeightKg >= [minWeightKg] and type.active = true", ruleFields, rule), {
    op: "and",
    items: [
      { field: "maxWeightKg", op: "ge", valueField: "minWeightKg" },
      { field: "type.active", op: "eq", value: true },
    ],
  });
  // By title, too; a codes field contains the value of a text field.
  assert.deepEqual(parse("[Max. load] < [Min. load] or tags != [code]", ruleFields, rule), {
    op: "or",
    items: [
      { field: "maxWeightKg", op: "lt", valueField: "minWeightKg" },
      { field: "tags", op: "ne", valueField: "code" },
    ],
  });
  // Not of different kinds, not in a list filter.
  assert.throws(() => parse("maxWeightKg = [code]", ruleFields, rule), ParseError);
  assert.throws(() => parse("maxWeightKg >= [minWeightKg]", ruleFields), ParseError);
});

test("rules: counts of the records that refer to the record", () => {
  const t = parse("active = true or count([Items] where abcClass = A) = 0", ruleFields, rule);
  assert.deepEqual(t, {
    op: "or",
    items: [
      { field: "active", op: "eq", value: true },
      { op: "count", ref: "mas.item:company", cmp: "eq", value: 0, where: { op: "and", items: [{ field: "abcClass", op: "eq", value: "A" }] } },
    ],
  });
  assert.deepEqual(parse("count(mas.item:company) > 2", ruleFields, rule).items, [{ op: "count", ref: "mas.item:company", cmp: "gt", value: 2 }]);
  for (const bad of ["count([Nothing]) = 0", "count([Items]) like 0", "count([Items]) = -1", "count([Items] where code = X) = 0", "count([Items]) = 1.5"]) {
    assert.throws(() => parse(bad, ruleFields, rule), ParseError, bad);
  }
  // Without rules, count is a field name like any other: unknown here.
  assert.throws(() => parse("count([Items]) = 0", ruleFields), ParseError);
});

test("rules: print → parse round-trips", () => {
  for (const src of [
    "maxWeightKg >= [minWeightKg]",
    "type.active = true and not (tags = [code])",
    "count([Items] where abcClass = \"A\" and sku like \"X*\") >= 1",
    "count([Items]) = 0 or active = false",
  ]) {
    const t = parse(src, ruleFields, rule);
    assert.deepEqual(parse(print(t, ruleFields, rule), ruleFields, rule), t, src);
  }
  assert.equal(print(parse("count([Items] where abcClass = A) = 0", ruleFields, rule), ruleFields, rule), 'count([Items] where abcClass = "A") = 0');
});

test("rules: completeness, words, comparable fields, highlighting", () => {
  assert.equal(isComplete({ field: "maxWeightKg", op: "ge", valueField: "minWeightKg" }), true);
  assert.equal(isComplete({ op: "count", ref: "mas.item:company", cmp: "eq", value: 0 }), true);
  assert.equal(isComplete({ op: "count", ref: "mas.item:company", cmp: "eq", value: Number.NaN }), false);
  const draft: FilterGroup = { op: "and", items: [{ op: "count", ref: "", cmp: "eq", value: 0 }, { field: "active", op: "eq", value: true }] };
  assert.equal(dropIncomplete(draft).items.length, 1);

  const byName = fieldMap(ruleFields);
  assert.equal(describe({ field: "maxWeightKg", op: "ge", valueField: "minWeightKg" }, byName), "Max. load ≥ Min. load");
  assert.equal(
    describe({ op: "count", ref: "mas.item:company", cmp: "gt", value: 0, where: { op: "and", items: [{ field: "abcClass", op: "eq", value: "A" }] } }, byName, false, rule.counts),
    "Number of Items with ABC class = A > 0",
  );

  const f = (n: string) => ruleFields.find((x) => x.name === n)!;
  assert.equal(comparableFields(f("maxWeightKg"), f("version"), "ge"), true); // number and int
  assert.equal(comparableFields(f("maxWeightKg"), f("maxWeightKg"), "ge"), false); // itself
  assert.equal(comparableFields(f("active"), f("type.active"), "gt"), false);
  assert.equal(comparableFields(f("tags"), f("code"), "gt"), false);
  assert.equal(comparableFields(f("maxWeightKg"), f("minWeightKg"), "like"), false);

  const kinds = highlight("count([Items] where sku = X) > [Max. load]", ruleFields, rule).map((s) => s.kind);
  assert.deepEqual(kinds, ["keyword", "punct", "field", "keyword", "field", "op", "value", "punct", "op", "field"]);
});

test("rules: a stored condition as text", () => {
  const stored = JSON.stringify({ field: "grossWeightMg", op: "ge", valueField: "netWeightMg" });
  assert.equal(conditionText(stored), "grossWeightMg >= [netWeightMg]");
  assert.equal(conditionText('{"op":"and","items":[{"field":"n","op":"gt","value":5}]}'), "n > 5");
  assert.equal(conditionText("not json"), "not json");
  const condition: FieldDef = { name: "require", title: "Must hold", type: "condition", ops: [], groupable: false };
  assert.equal(formatValue(condition, stored), "grossWeightMg >= [netWeightMg]");
});

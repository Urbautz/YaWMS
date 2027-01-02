import assert from "node:assert/strict";
import { test } from "node:test";
import {
  conditionsFor,
  countConditions,
  depth,
  describe,
  dropIncomplete,
  fieldMap,
  isComplete,
  normalize,
  nodeAt,
  replaceAt,
  withConditions,
  withOp,
  withoutField,
} from "./filter.ts";
import { mltextShown } from "./format.ts";
import { highlight, parse, ParseError, print } from "./filterexpr.ts";
import { defaultPreferences, setPreferences } from "./prefs.ts";
import type { FieldDef, FilterGroup, Limits, Op } from "./types.ts";

// Fixed preferences, so that describe() shows the same text (kg, separators) whatever the machine's locale.
setPreferences(defaultPreferences("de-DE"));

const text: Op[] = ["eq", "ne", "like", "notLike", "in", "notIn", "gt", "ge", "lt", "le", "between", "empty", "notEmpty"];
const num: Op[] = ["eq", "ne", "gt", "ge", "lt", "le", "between", "in", "notIn", "empty", "notEmpty"];
export const fields: FieldDef[] = [
  { name: "code", title: "Code", type: "code", ops: text, groupable: true },
  { name: "name", title: "Name", type: "string", ops: text, groupable: true },
  { name: "description", title: "Description", type: "text", ops: ["like", "notLike", "eq", "ne", "empty", "notEmpty"], groupable: false },
  { name: "maxWeightKg", title: "Max. load", type: "number", unit: "kg", ops: num, groupable: true },
  { name: "active", title: "Active", type: "bool", ops: ["eq", "ne"], groupable: true },
  { name: "createdAt", title: "Created", type: "datetime", ops: ["eq", "ne", "gt", "ge", "lt", "le", "between", "empty", "notEmpty"], groupable: true },
  { name: "version", title: "Version", type: "int", ops: num, groupable: true },
];

test("parse: precedence, brackets, not", () => {
  assert.deepEqual(parse("code = WEB and active = yes", fields), {
    op: "and",
    items: [
      { field: "code", op: "eq", value: "WEB" },
      { field: "active", op: "eq", value: true },
    ],
  });
  // and binds tighter than or
  assert.deepEqual(parse("code = A or code = B and active = false", fields), {
    op: "or",
    items: [
      { field: "code", op: "eq", value: "A" },
      {
        op: "and",
        items: [
          { field: "code", op: "eq", value: "B" },
          { field: "active", op: "eq", value: false },
        ],
      },
    ],
  });
  assert.deepEqual(parse("(code = A or code = B) and not (description is empty)", fields), {
    op: "and",
    items: [
      {
        op: "or",
        items: [
          { field: "code", op: "eq", value: "A" },
          { field: "code", op: "eq", value: "B" },
        ],
      },
      { op: "and", not: true, items: [{ field: "description", op: "empty" }] },
    ],
  });
});

test("parse: operators and values", () => {
  const one = (s: string) => parse(s, fields).items[0];
  assert.deepEqual(one(`name like "F*"`), { field: "name", op: "like", value: "F*" });
  assert.deepEqual(one(`name not like 'a"b'`), { field: "name", op: "notLike", value: 'a"b' });
  assert.deepEqual(one(`[Max. load] >= 1000`), { field: "maxWeightKg", op: "ge", value: 1000 });
  assert.deepEqual(one(`maxweightkg <> 12.5`), { field: "maxWeightKg", op: "ne", value: 12.5 });
  assert.deepEqual(one(`maxWeightKg = 1500.50`), { field: "maxWeightKg", op: "eq", value: "1500.50" });
  assert.deepEqual(one(`code not in (WEB, "FORKLIFT", null)`), { field: "code", op: "notIn", values: ["WEB", "FORKLIFT", null] });
  assert.deepEqual(one(`createdAt between 2026-01-01 and 2026-12-31`), {
    field: "createdAt",
    op: "between",
    values: ["2026-01-01", "2026-12-31"],
  });
  assert.deepEqual(one(`maxWeightKg is not empty`), { field: "maxWeightKg", op: "notEmpty" });
  assert.deepEqual(parse("   ", fields), { op: "and", items: [] });
});

test("parse: errors carry the position", () => {
  const err = (s: string): ParseError => {
    let caught: unknown;
    try {
      parse(s, fields);
    } catch (e) {
      caught = e;
    }
    assert.ok(caught instanceof ParseError, `no ParseError for ${s}: ${String(caught)}`);
    return caught;
  };
  assert.equal(err("nope = 1").start, 0);
  assert.equal(err("code = A and").message, "The filter ends too early.");
  assert.equal(err("maxWeightKg = abc").start, 14);
  assert.match(err("active like x").message, /cannot be used/);
  assert.match(err("version = 1.5").message, /whole number/);
  assert.match(err('name = "open').message, /not closed/);
  assert.match(err("(code = A").message, /too early/);
  assert.match(err("code = A code = B").message, /Unexpected/);
});

test("print → parse round-trips normalized trees", () => {
  const cases = [
    `code = "WEB"`,
    `(code like "F*" or maxWeightKg >= 1000) and active = true`,
    `code = "A" or (code = "B" and active = false)`,
    `not (code in ("A", "B", null)) and createdAt between 2026-01-01 and 2026-12-31`,
    `description is empty and maxWeightKg is not empty and name not like "x\\"y"`,
    `not (code = "A" or code = "B")`,
    `maxWeightKg = 1500.50 and version != 3`,
  ];
  for (const c of cases) {
    const tree = parse(c, fields);
    assert.equal(print(tree, fields), c);
    assert.deepEqual(parse(print(tree, fields), fields), tree);
  }
});

test("normalize, depth, count", () => {
  const t: FilterGroup = {
    op: "and",
    items: [
      { op: "and", items: [{ field: "code", op: "eq", value: "A" }] },
      { op: "or", items: [] },
      { op: "and", items: [{ field: "name", op: "eq", value: "x" }, { op: "and", items: [{ field: "active", op: "eq", value: true }] }] },
    ],
  };
  assert.deepEqual(normalize(t), {
    op: "and",
    items: [
      { field: "code", op: "eq", value: "A" },
      { field: "name", op: "eq", value: "x" },
      { field: "active", op: "eq", value: true },
    ],
  });
  assert.equal(countConditions(t), 3);
  assert.equal(depth(t), 3);
  assert.deepEqual(normalize({ op: "or", not: true, items: [{ field: "code", op: "empty" }] }), {
    op: "and",
    items: [{ op: "or", not: true, items: [{ field: "code", op: "empty" }] }],
  });
});

test("paths, completeness, withoutField, describe", () => {
  const t = parse(`code = A and (name = x or active = true)`, fields);
  assert.deepEqual(nodeAt(t, [1, 0]), { field: "name", op: "eq", value: "x" });
  assert.deepEqual(replaceAt(t, [1, 0], undefined).items[1], { op: "or", items: [{ field: "active", op: "eq", value: true }] });
  // Inside an OR the condition becomes "true", so the whole OR goes; under NOT it becomes "false".
  assert.deepEqual(withoutField(t, "name"), parse(`code = A`, fields));
  assert.deepEqual(withoutField(t, "code"), parse(`name = x or active = true`, fields));
  const n = parse(`code = A and not (name = x or active = true) and not (name = y and active = false)`, fields);
  assert.deepEqual(withoutField(n, "name"), {
    op: "and",
    items: [
      { field: "code", op: "eq", value: "A" },
      { op: "or", not: true, items: [{ field: "active", op: "eq", value: true }] },
    ],
  });
  assert.deepEqual(withoutField(parse(`name = x`, fields), "name"), { op: "and", items: [] });

  const f = fields[0]!;
  assert.equal(isComplete({ field: "code", op: "eq", value: "" }), false);
  assert.equal(isComplete({ field: "code", op: "empty" }), true);
  assert.deepEqual(withOp({ field: "code", op: "eq", value: "A" }, "in", f), { field: "code", op: "in", values: ["A"] });
  assert.deepEqual(withOp({ field: "code", op: "in", values: ["A", "B"] }, "between", f), { field: "code", op: "between", values: ["A", "B"] });
  assert.deepEqual(dropIncomplete({ op: "and", items: [{ field: "code", op: "eq", value: null }, { field: "code", op: "empty" }] }), {
    op: "and",
    items: [{ field: "code", op: "empty" }],
  });

  const m = fieldMap(fields);
  assert.equal(describe(parse(`code like "F*"`, fields).items[0]!, m), `Code like "F*"`);
  assert.equal(describe(parse(`active = true or maxWeightKg > 100`, fields), m), `Active = Yes or Max. load > 100 kg`);
});

test("highlight: every piece by its role, also in broken text", () => {
  const kinds = (src: string) => highlight(src, fields).map((s) => `${s.kind}:${src.slice(s.start, s.end)}`);
  assert.deepEqual(kinds(`(code like "F*" or [Max. load] >= 1000) and not active = true`), [
    "punct:(", "field:code", "keyword:like", 'string:"F*"', "keyword:or", "field:[Max. load]", "op:>=", "number:1000", "punct:)",
    "keyword:and", "keyword:not", "field:active", "op:=", "literal:true",
  ]);
  assert.deepEqual(kinds("version between 1 and 5 or code in (WEB, name) and createdAt is not empty"), [
    "field:version", "keyword:between", "number:1", "keyword:and", "number:5", "keyword:or", "field:code", "keyword:in",
    "punct:(", "value:WEB", "punct:,", "value:name", "punct:)", "keyword:and", "field:createdAt", "keyword:is", "keyword:not", "keyword:empty",
  ]);
  assert.deepEqual(kinds("code not like 'x"), ["field:code", "keyword:not", "keyword:like", "string:'x"]);
  assert.deepEqual(kinds("nope = 2026-01-31 ~"), ["unknownField:nope", "op:=", "date:2026-01-31", "value:~"]);
  assert.deepEqual(kinds("[Weight"), ["unknownField:[Weight"]);
});

test("choices, days and amounts", () => {
  const ops: Op[] = ["eq", "ne", "in", "notIn", "gt", "lt", "between", "empty", "notEmpty"];
  const own: FieldDef[] = [
    { name: "state", title: "State", type: "choice", ops, groupable: true, options: [{ value: "in_use", title: "In use" }, { value: "new", title: "New" }] },
    { name: "expiry", title: "Expiry", type: "date", ops, groupable: true },
    { name: "price", title: "Price", type: "number", currency: "EUR", ops: num, groupable: true },
  ];
  const map = fieldMap(own);
  const state: FilterGroup = { op: "and", items: [{ field: "state", op: "eq", value: "in_use" }] };
  assert.equal(describe(state, map), "State = In use"); // the title, not the key
  const day: FilterGroup = { op: "and", items: [{ field: "expiry", op: "between", values: ["2026-12-01", "2026-12-31"] }] };
  assert.match(describe(day, map), /01\.12\.2026 – 31\.12\.2026/);
  const all: FilterGroup = { op: "and", items: [...state.items, ...day.items, { field: "price", op: "gt", value: 12.5 }] };
  assert.deepEqual(parse(print(all, own), own), all);
  // A saved filter with a field that is gone: still described, so it can be removed.
  assert.equal(describe({ field: "gone", op: "eq", value: "x" }, map), "gone = x");
});

const limits: Limits = { maxDepth: 3, maxConditions: 4, maxValues: 50, maxValueLength: 10, maxGroup: 3, maxLimit: 500 };
const byName = (name: string) => fields.find((f) => f.name === name)!;

test("conditionsFor: the value of a cell as conditions", () => {
  assert.deepEqual(conditionsFor(byName("code"), "WEB", limits), [{ field: "code", op: "eq", value: "WEB" }]);
  assert.deepEqual(conditionsFor(byName("maxWeightKg"), 12.5, limits), [{ field: "maxWeightKg", op: "eq", value: 12.5 }]);
  assert.deepEqual(conditionsFor(byName("active"), false, limits), [{ field: "active", op: "eq", value: false }]);
  assert.deepEqual(conditionsFor(byName("name"), null, limits), [{ field: "name", op: "empty" }], "no value");
  assert.equal(conditionsFor(byName("active"), null, limits), undefined, "yes/no has no is empty");
  assert.equal(conditionsFor(byName("name"), "longer than ten", limits), undefined, "too long for a value");

  setPreferences({ ...defaultPreferences("de-DE"), timeZone: "Europe/Berlin" });
  assert.deepEqual(conditionsFor(byName("createdAt"), "2027-01-01T23:30:00Z", limits), [{ field: "createdAt", op: "eq", value: "2027-01-02" }], "the day in the time zone");
  setPreferences(defaultPreferences("de-DE"));

  const tags: FieldDef = { name: "tags", title: "Tags", type: "codes", ops: ["eq", "ne", "in", "notIn", "like", "notLike", "empty", "notEmpty"], groupable: false };
  assert.deepEqual(conditionsFor(tags, ["A", "B", "A"], limits), [
    { field: "tags", op: "eq", value: "A" },
    { field: "tags", op: "eq", value: "B" },
  ]);
  assert.deepEqual(conditionsFor(tags, [], limits), [{ field: "tags", op: "empty" }]);

  const title: FieldDef = { name: "title", title: "Title", type: "mltext", ops: ["like", "notLike", "empty", "notEmpty"], groupable: false };
  const v = [
    { lang: "en", text: "Box" },
    { lang: "de", text: "Kiste" },
  ];
  assert.deepEqual(conditionsFor(title, v, limits), [{ field: "title", op: "like", value: mltextShown(v) }]);
  assert.equal(conditionsFor({ ...title, type: "rows" }, [{ a: 1 }], limits), undefined);
});

test("withConditions: added by and", () => {
  const a = { field: "code", op: "eq" as const, value: "A" };
  const b = { field: "active", op: "eq" as const, value: true };
  assert.deepEqual(withConditions({ op: "and", items: [] }, [a], limits), { op: "and", items: [a] });
  assert.deepEqual(withConditions({ op: "and", items: [b] }, [a], limits), { op: "and", items: [b, a] });
  const or: FilterGroup = { op: "or", items: [a, b] };
  assert.deepEqual(withConditions(or, [a], limits), { op: "and", items: [or, a] }, "around an or");
  const not: FilterGroup = { op: "and", not: true, items: [a, b] };
  assert.deepEqual(withConditions(not, [a], limits), { op: "and", items: [not, a] }, "around a not");
  const same: FilterGroup = { op: "and", items: [a] };
  assert.equal(withConditions(same, [a], limits), same, "already there: unchanged");
  assert.equal(withConditions({ op: "and", items: [a, b, a, b] }, [{ ...a, value: "C" }], limits), "limit");
});

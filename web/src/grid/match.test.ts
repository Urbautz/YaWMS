import assert from "node:assert/strict";
import { test } from "node:test";
import { cleanRules, rowColors, styleClass } from "./colors.ts";
import { fieldMap } from "./filter.ts";
import { likePattern, matches } from "./match.ts";
import { defaultPreferences, setPreferences } from "./prefs.ts";
import type { ColorRule, FieldDef, FilterGroup, FilterNode, Op, Row } from "./types.ts";

// Days of datetime filters are days in this time zone (UTC+1 in winter).
setPreferences({ ...defaultPreferences("de-DE"), timeZone: "Europe/Berlin" });

const all: Op[] = ["eq", "ne", "like", "notLike", "gt", "ge", "lt", "le", "between", "in", "notIn", "empty", "notEmpty"];
const f = (name: string, type: FieldDef["type"], extra: Partial<FieldDef> = {}): FieldDef => ({ name, title: name, type, ops: all, groupable: true, ...extra });
const fields = fieldMap([
  f("code", "code"),
  f("name", "string"),
  f("qty", "number"),
  f("min", "number"),
  f("count", "int"),
  f("active", "bool"),
  f("status", "choice"),
  f("roles", "codes"),
  f("day", "date"),
  f("at", "datetime"),
  f("title", "mltext", { fields: [f("lang", "code"), f("text", "string")] }),
  f("parts", "rows", { fields: [f("mpn", "string"), f("qty", "number")] }),
  f("run", "code", { numberRange: "WORKFLOW_RUN" }),
]);

const row: Row = {
  id: "1",
  code: "FORK-1",
  name: "Fork lift",
  qty: "12.50",
  min: 20,
  count: 3,
  active: true,
  status: "OPEN",
  roles: ["ADMIN", "PICKER"],
  day: "2026-03-15",
  at: "2026-01-10T23:30:00Z", // 11 January in Berlin
  title: [
    { lang: "en", text: "Fork lift" },
    { lang: "de", text: "Gabelstapler" },
  ],
  parts: [{ mpn: "A-100", qty: 2 }],
  run: "0190A2B4C5D67E8F9A0B1C2D3E4F5A6B",
  empty: "",
};

const and = (...items: FilterNode[]): FilterGroup => ({ op: "and", items });
const holds = (n: FilterNode) => matches(n.op === "and" || n.op === "or" ? (n as FilterGroup) : and(n), row, fields);

test("matches: text", () => {
  assert.ok(holds({ field: "code", op: "eq", value: "FORK-1" }));
  assert.ok(!holds({ field: "code", op: "eq", value: "fork-1" }), "eq is exact");
  assert.ok(holds({ field: "code", op: "ne", value: "X" }));
  assert.ok(holds({ field: "name", op: "like", value: "LIFT" }), "like without wildcards: contains, any case");
  assert.ok(holds({ field: "name", op: "like", value: "fork*" }));
  assert.ok(!holds({ field: "name", op: "like", value: "lift*" }), "with wildcards: the whole text");
  assert.ok(holds({ field: "name", op: "like", value: "Fork?lift" }));
  assert.ok(holds({ field: "name", op: "notLike", value: "crane" }));
  assert.ok(holds({ field: "code", op: "gt", value: "A" }));
  assert.ok(holds({ field: "code", op: "between", values: ["F", "G"] }));
  assert.ok(holds({ field: "status", op: "in", values: ["DONE", "OPEN"] }));
  assert.ok(holds({ field: "status", op: "notIn", values: ["DONE"] }));
});

test("matches: numbers are exact decimals, from strings or numbers", () => {
  assert.ok(holds({ field: "qty", op: "eq", value: 12.5 }));
  assert.ok(holds({ field: "qty", op: "eq", value: "12.500" }));
  assert.ok(holds({ field: "qty", op: "lt", value: 13 }));
  assert.ok(!holds({ field: "qty", op: "gt", value: "12.5" }));
  assert.ok(holds({ field: "qty", op: "ge", value: "12.5" }));
  assert.ok(holds({ field: "qty", op: "between", values: [10, 12.5] }));
  assert.ok(!holds({ field: "qty", op: "between", values: [12.51, 20] }));
  assert.ok(holds({ field: "count", op: "le", value: 3 }));
  assert.ok(!holds({ field: "qty", op: "gt", value: "much" }), "a value that is no number matches nothing");
});

test("matches: yes/no, dates and datetimes", () => {
  assert.ok(holds({ field: "active", op: "eq", value: true }));
  assert.ok(!holds({ field: "active", op: "ne", value: true }));
  assert.ok(holds({ field: "day", op: "ge", value: "2026-03-15" }));
  assert.ok(holds({ field: "day", op: "lt", value: "2026-04-01" }));
  assert.ok(holds({ field: "at", op: "eq", value: "2026-01-11" }), "a day in the preferred time zone");
  assert.ok(!holds({ field: "at", op: "eq", value: "2026-01-10" }));
  assert.ok(holds({ field: "at", op: "gt", value: "2026-01-10" }), "after the whole day");
  assert.ok(!holds({ field: "at", op: "gt", value: "2026-01-11" }));
  assert.ok(holds({ field: "at", op: "le", value: "2026-01-11" }), "up to the day's end");
  assert.ok(holds({ field: "at", op: "lt", value: "2026-01-12" }));
  assert.ok(holds({ field: "at", op: "between", values: ["2026-01-01", "2026-01-11"] }));
  assert.ok(holds({ field: "at", op: "eq", value: "2026-01-10T23:30:00Z" }), "an instant");
  assert.ok(holds({ field: "at", op: "ge", value: "2026-01-10T23:30:00.000Z" }));
});

test("matches: codes, tables, number ranges", () => {
  assert.ok(holds({ field: "roles", op: "eq", value: "PICKER" }), "eq on codes: contains");
  assert.ok(!holds({ field: "roles", op: "eq", value: "VIEWER" }));
  assert.ok(holds({ field: "roles", op: "in", values: ["VIEWER", "ADMIN"] }));
  assert.ok(holds({ field: "roles", op: "like", value: "pick" }));
  assert.ok(holds({ field: "title", op: "like", value: "gabel" }), "a Multi Language Text: any language");
  assert.ok(!holds({ field: "title", op: "like", value: "de" }), "not in the language codes");
  assert.ok(holds({ field: "parts", op: "like", value: "A-1" }), "rows: their text sub-fields");
  assert.ok(holds({ field: "run", op: "eq", value: "0190a2b4-c5d6-7e8f-9a0b-1c2d3e4f5a6b" }), "a UUID with dashes");
});

test("matches: empty and not empty", () => {
  assert.ok(holds({ field: "nothing", op: "empty" }) === false, "an unknown field never matches");
  const r: Row = { id: "2", name: "", qty: null, roles: [], title: [] };
  const on = (n: FilterNode) => matches(and(n), r, fields);
  assert.ok(on({ field: "name", op: "empty" }), "an empty text");
  assert.ok(on({ field: "qty", op: "empty" }));
  assert.ok(on({ field: "roles", op: "empty" }));
  assert.ok(on({ field: "title", op: "empty" }));
  assert.ok(on({ field: "code", op: "empty" }), "absent");
  assert.ok(holds({ field: "name", op: "notEmpty" }));
  assert.ok(on({ field: "qty", op: "eq", value: null }), "eq null: no value");
  assert.ok(!on({ field: "qty", op: "lt", value: 5 }), "no value is not less");
});

test("matches: groups, not, comparisons with fields, counts", () => {
  assert.ok(matches(and(), row, fields), "an empty group matches everything");
  assert.ok(!matches({ op: "and", not: true, items: [] }, row, fields));
  assert.ok(holds({ op: "or", items: [{ field: "code", op: "eq", value: "X" }, { field: "active", op: "eq", value: true }] }));
  assert.ok(!holds(and({ field: "code", op: "eq", value: "X" }, { field: "active", op: "eq", value: true })));
  assert.ok(!holds({ op: "or", not: true, items: [{ field: "active", op: "eq", value: true }] }));
  assert.ok(holds({ field: "qty", op: "lt", valueField: "min" }), "12.50 < 20");
  assert.ok(!holds({ field: "qty", op: "ge", valueField: "min" }));
  assert.ok(holds({ field: "roles", op: "ne", valueField: "status" }), "codes do not contain OPEN");
  assert.ok(matches(and({ field: "qty", op: "ne", valueField: "min" }), { id: "3", qty: 1 }, fields), "one empty: ne");
  assert.ok(!holds({ op: "count", ref: "x:y", cmp: "gt", value: 0 }), "counts never match in the browser");
});

test("likePattern: literal apart from * and ?", () => {
  assert.ok(likePattern("a.b").test("xa.bx"));
  assert.ok(!likePattern("a.b").test("axb"));
  assert.ok(likePattern("(1)*").test("(1) one"));
});

test("rowColors: the first rule wins, a column rule over the row's", () => {
  const rules: ColorRule[] = [
    { filter: and({ field: "code", op: "eq", value: "X" }), color: "blue" }, // does not hold
    { filter: and({ field: "status", op: "eq", value: "OPEN" }), color: "green", bold: true, columns: ["status"] },
    { filter: and(), color: "red" },
    { filter: and(), color: "yellow" }, // the row has its color already
    { filter: and(), color: "purple", columns: ["status", "qty"] }, // status has one already
  ];
  const c = rowColors(rules, row, fields);
  assert.deepEqual(c.row, { color: "red", bold: false });
  assert.deepEqual(c.cells.get("status"), { color: "green", bold: true });
  assert.deepEqual(c.cells.get("qty"), { color: "purple", bold: false });
  assert.equal(c.cells.get("name"), undefined);
  assert.equal(rowColors([], row, fields).row, undefined);
  assert.equal(styleClass(c.cells.get("status")), "g-c-green g-bold");
  assert.equal(styleClass(undefined), "");
});

test("cleanRules: drops what does not fit", () => {
  const ok: ColorRule = { filter: and(), color: "red" };
  assert.deepEqual(cleanRules(undefined, fields), []);
  assert.deepEqual(
    cleanRules(
      [ok, { filter: and(), color: "pink" }, { color: "red" }, { filter: and(), color: "blue", columns: ["gone", "qty"] }, { filter: and(), color: "grey", columns: ["gone"] }],
      fields,
    ),
    [ok, { filter: and(), color: "blue", columns: ["qty"] }],
  );
  assert.equal(cleanRules(Array.from({ length: 30 }, () => ok), fields).length, 20);
});

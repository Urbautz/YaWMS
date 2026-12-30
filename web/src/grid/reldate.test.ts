import assert from "node:assert/strict";
import { test } from "node:test";
import { describe, fieldMap } from "./filter.ts";
import { parse, print } from "./filterexpr.ts";
import { matches } from "./match.ts";
import { defaultPreferences, setPreferences, todayISO } from "./prefs.ts";
import { describeRelative, isRelative, parseRelative, relativeValue, resolveRelative } from "./reldate.ts";
import type { FieldDef, Op } from "./types.ts";

setPreferences({ ...defaultPreferences("en-GB"), timeZone: "Europe/Berlin" });

test("resolveRelative: the same days as the server (reldate_test.go)", () => {
  // Wednesday 1 April 2026.
  const cases: [string, string][] = [
    ["today", "2026-04-01"],
    [" TODAY ", "2026-04-01"],
    ["today-1d", "2026-03-31"],
    ["today-6d", "2026-03-26"],
    ["today+2w", "2026-04-15"],
    ["today-1m", "2026-03-01"],
    ["today+1y", "2027-04-01"],
    ["weekStart", "2026-03-30"],
    ["weekend", "2026-04-05"],
    ["weekStart-1w", "2026-03-23"],
    ["weekStart+2d", "2026-04-01"],
    ["monthStart", "2026-04-01"],
    ["monthEnd", "2026-04-30"],
    ["monthStart-1m", "2026-03-01"],
    ["monthEnd-1m", "2026-03-31"],
    ["monthEnd-2m", "2026-02-28"],
    ["monthStart+14d", "2026-04-15"],
    ["yearStart", "2026-01-01"],
    ["yearEnd", "2026-12-31"],
    ["yearEnd-1y", "2025-12-31"],
    ["yearStart+2m", "2026-03-01"],
  ];
  for (const [s, want] of cases) assert.equal(resolveRelative(s, "2026-04-01"), want, s);
  assert.equal(resolveRelative("today-1m", "2026-03-31"), "2026-02-28");
  assert.equal(resolveRelative("monthEnd-1m", "2026-03-31"), "2026-02-28");
  assert.equal(resolveRelative("today+1m", "2026-03-31"), "2026-04-30");
  assert.equal(resolveRelative("today+1y", "2028-02-29"), "2029-02-28");
  for (const s of ["", "tomorrow", "today-7", "today - 7d", "today-10000d", "today-7x", "2026-01-01", "monthStart-1m-1d"]) {
    assert.equal(resolveRelative(s, "2026-04-01"), undefined, s);
    assert.ok(!isRelative(s), s);
  }
});

test("parseRelative, relativeValue and describeRelative", () => {
  assert.deepEqual(parseRelative("MonthEnd-1M"), { anchor: "monthEnd", count: -1, unit: "m" });
  assert.equal(relativeValue({ anchor: "monthEnd", count: -1, unit: "m" }), "monthEnd-1m");
  assert.equal(relativeValue({ anchor: "today", count: 0, unit: "w" }), "today", "no offset: the anchor");
  assert.equal(relativeValue({ anchor: "today", count: 3, unit: "w" }), "today+3w");
  assert.equal(describeRelative("today"), "today");
  assert.equal(describeRelative("today-7d"), "today − 7 days");
  assert.equal(describeRelative("monthStart+1m"), "start of month + 1 month");
});

const days: Op[] = ["eq", "ne", "gt", "ge", "lt", "le", "between", "empty", "notEmpty"];
const fields: FieldDef[] = [
  { name: "due", title: "Due", type: "date", ops: days, groupable: true },
  { name: "createdAt", title: "Created", type: "datetime", ops: days, groupable: true },
  { name: "name", title: "Name", type: "string", ops: ["eq", "like"], groupable: true },
];

test("the formula: relative days parse, print and show as words", () => {
  const tree = parse("due >= TODAY-7D and createdAt between monthStart-1m and monthEnd-1m", fields);
  assert.deepEqual(tree, {
    op: "and",
    items: [
      { field: "due", op: "ge", value: "today-7d" },
      { field: "createdAt", op: "between", values: ["monthStart-1m", "monthEnd-1m"] },
    ],
  });
  assert.equal(print(tree, fields), "due >= today-7d and createdAt between monthStart-1m and monthEnd-1m");
  assert.equal(describe(tree, fieldMap(fields)), "Due on or after today − 7 days and Created between start of month − 1 month – end of month − 1 month");
  assert.deepEqual(parse('name = today', fields).items[0], { field: "name", op: "eq", value: "today" }, "a text stays a text");
  assert.throws(() => parse("due = someday", fields));
});

test("matches: relative days, today in the preferred time zone", () => {
  const byName = fieldMap(fields);
  const today = todayISO();
  const row = { id: "1", due: today, createdAt: new Date().toISOString() };
  const on = (field: string, op: Op, value: string) => matches({ op: "and", items: [{ field, op, value }] }, row, byName);
  assert.ok(on("due", "eq", "today"));
  assert.ok(on("due", "gt", "today-1d"));
  assert.ok(!on("due", "lt", "today"));
  assert.ok(on("due", "le", "monthEnd"));
  assert.ok(on("createdAt", "eq", "today"));
  assert.ok(on("createdAt", "ge", "weekStart"));
  assert.ok(!on("createdAt", "gt", "today"));
  assert.equal(resolveRelative("today", today), today);
});

import assert from "node:assert/strict";
import { test } from "node:test";
import type { ViewState } from "../grid/types.ts";
import { applyPart, defaultOf, findSaved, namePattern, partOf, type SavedView, samePart, savedOf, type ViewList } from "./viewstate.ts";

const full: ViewState = {
  filter: { op: "and", items: [{ field: "code", op: "like", value: "F*" }] },
  search: "fork",
  sort: [{ field: "name", desc: true }],
  group: [],
  columns: ["code", "name"],
  widths: { code: 120 },
  aggregates: {},
  frozen: 0,
  open: "r1",
  panel: 400,
  asOf: "2026-01-01T00:00:00Z",
  autoRefresh: 5,
};

test("partOf: the saved part of each kind, without empty parts", () => {
  assert.deepEqual(partOf("filter", full), { filter: full.filter, search: "fork" });
  assert.deepEqual(partOf("view", full), { columns: ["code", "name"], widths: { code: 120 }, sort: full.sort, panel: 400, autoRefresh: 5 });
  assert.deepEqual(partOf("filter", { filter: { op: "and", items: [] }, search: "" }), {}, "an empty filter is no filter");
});

test("partOf: coloring rules belong to the view, not the filter", () => {
  const colors = [{ filter: { op: "and" as const, items: [{ field: "qty", op: "lt" as const, value: 10 }] }, color: "red" as const }];
  assert.deepEqual(partOf("view", { colors }), { colors });
  assert.deepEqual(partOf("filter", { colors }), {});
  assert.deepEqual(partOf("view", { colors: [] }), {}, "no rules are no part");
  assert.ok(!samePart("view", { colors }, {}));
});

test("applyPart: replaces the part, keeps the rest", () => {
  const v = applyPart("view", full, { columns: ["name"], filter: { op: "or", items: [] } });
  assert.deepEqual(v.columns, ["name"]);
  assert.equal(v.widths, undefined, "the old layout is gone");
  assert.equal(v.filter, full.filter, "the filter stays, and the saved view's filter is not taken");
  assert.equal(v.open, "r1");
  const f = applyPart("filter", full, undefined);
  assert.equal(f.filter, undefined);
  assert.equal(f.search, undefined);
  assert.deepEqual(f.columns, full.columns);
});

test("samePart: key order and empty parts do not matter", () => {
  assert.ok(samePart("view", { widths: { a: 1, b: 2 }, group: [] }, { widths: { b: 2, a: 1 } }));
  assert.ok(!samePart("view", { widths: { a: 1 } }, { widths: { a: 2 } }));
  assert.ok(samePart("view", full, { ...full, search: "other" }), "the filter is not part of the view");
});

const sv = (id: string, kind: "view" | "filter", name: string, shared: boolean, def = false): SavedView => ({
  id,
  kind,
  name,
  shared,
  default: def,
  version: 1,
  state: {},
});

test("findSaved and savedOf: own ones first", () => {
  const views = [sv("1", "view", "Team", true), sv("2", "view", "team", false), sv("3", "filter", "team", false), sv("4", "view", "alpha", true)];
  assert.equal(findSaved(views, "view", "TEAM")?.id, "2");
  assert.equal(findSaved(views, "view", "alpha")?.id, "4");
  assert.equal(findSaved(views, "filter", "alpha"), undefined);
  assert.deepEqual(
    savedOf(views, "view").map((v) => v.id),
    ["2", "4", "1"],
  );
});

test("defaultOf: own default, else the one for everyone, else standard", () => {
  const views = [sv("1", "view", "a", true, true), sv("2", "view", "b", false)];
  const list = (defaults: ViewList["defaults"]): ViewList => ({ views, defaults, canShare: false });
  assert.equal(defaultOf(list({}), "view"), views[0]);
  assert.equal(defaultOf(list({ view: "2" }), "view"), views[1]);
  assert.equal(defaultOf(list({ view: "standard" }), "view"), "standard");
  assert.equal(defaultOf(list({ view: "gone" }), "view"), views[0], "a deleted own default: the one for everyone");
  assert.equal(defaultOf(list({}), "filter"), "standard");
});

test("namePattern: no spaces", () => {
  assert.ok(namePattern.test("open-orders_2.b"));
  assert.ok(!namePattern.test("open orders"));
  assert.ok(!namePattern.test("-f"));
  assert.ok(!namePattern.test("x".repeat(41)));
});

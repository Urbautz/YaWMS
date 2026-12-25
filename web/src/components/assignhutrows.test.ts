import assert from "node:assert/strict";
import { test } from "node:test";
import { errorsByHut, initialRows, matchesSearch, paramsOf } from "./assignhutrows.ts";

const types = [
  { code: "EUR1", name: "EUR pallet", active: true },
  { code: "PB6440", name: "Plastic box", active: true },
  { code: "OLD", name: "Old box", active: false },
];
const entries = [
  { id: "e1", version: 3, hut: "EUR1", maxQty: 150, calculated: true, pattern: "18 layers" },
  { id: "e2", version: 1, hut: "OLD", maxQty: 4, calculated: false },
];

test("the rows start with what the item has", () => {
  const rows = initialRows(types, entries);
  assert.deepEqual(
    rows.map((r) => [r.type.code, r.assigned, r.calculate, r.qty, r.pattern]),
    [
      ["EUR1", true, true, "150", "18 layers"],
      ["PB6440", false, false, "", ""],
      ["OLD", true, false, "4", ""],
    ],
  );
});

test("the parameters: kept, new and removed types; calculated ones without a quantity", () => {
  const rows = initialRows(types, entries);
  rows[1]!.assigned = true;
  rows[1]!.qty = " 10 ";
  rows[1]!.pattern = " by hand ";
  rows[2]!.assigned = false;
  const { params, problems } = paramsOf(rows);
  assert.deepEqual(problems, []);
  assert.deepEqual(params, {
    rows: [
      { id: "e1", version: 3, hut: "EUR1", calculate: true },
      { hut: "PB6440", calculate: false, maxQty: 10, pattern: "by hand" },
    ],
    removed: [{ id: "e2", version: 1 }],
  });
});

test("a ticked type needs a quantity or the calculation", () => {
  const rows = initialRows(types, []);
  for (const r of rows) r.assigned = true;
  rows[0]!.qty = "0";
  rows[1]!.qty = "2.5";
  rows[2]!.calculate = true;
  assert.deepEqual(paramsOf(rows).problems, [0, 1]);
});

test("a second time: as given, with the server's reasons at the types", () => {
  const params = { rows: [{ hut: "PB6440", calculate: true }, { id: "e1", version: 3, hut: "EUR1", calculate: false, maxQty: 7 }], removed: [] };
  const rows = initialRows(types, entries, params);
  assert.deepEqual(
    rows.map((r) => [r.type.code, r.assigned, r.calculate, r.qty]),
    [
      ["EUR1", true, false, "7"],
      ["PB6440", true, true, ""],
      ["OLD", false, false, "4"],
    ],
  );
  const errors = errorsByHut(params, { "rows.0.calculate": "doesNotFit", "rows.1.maxQty": "tooSmall", "rows.1.pattern": "tooLong", other: "x" });
  assert.deepEqual([...errors], [
    ["PB6440", "doesNotFit"],
    ["EUR1", "tooSmall"],
  ]);
});

test("the search finds types by the words of their code and name", () => {
  const found = (q: string) => types.filter((t) => matchesSearch(t, q)).map((t) => t.code);
  assert.deepEqual(found(""), ["EUR1", "PB6440", "OLD"]);
  assert.deepEqual(found("  box "), ["PB6440", "OLD"]);
  assert.deepEqual(found("eur"), ["EUR1"]);
  assert.deepEqual(found("box pb64"), ["PB6440"]);
  assert.deepEqual(found("crate"), []);
});

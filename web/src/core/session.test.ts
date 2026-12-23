import assert from "node:assert/strict";
import { test } from "node:test";
import type { FilterGroup } from "../grid/types.ts";
import { presetCompany } from "./session.ts";

const acme = { field: "owner", op: "eq" as const, value: "ACME" };
const beta = { field: "owner", op: "eq" as const, value: "BETA" };
const open = { field: "status", op: "eq" as const, value: "open" };

test("presetCompany: added first, replaced, removed for Any", () => {
  assert.deepEqual(presetCompany(undefined, "owner", "", "ACME"), { op: "and", items: [acme] });
  assert.equal(presetCompany(undefined, "owner", "", ""), undefined);

  const own: FilterGroup = { op: "and", items: [open] };
  assert.deepEqual(presetCompany(own, "owner", "", "ACME"), { op: "and", items: [acme, open] });
  // Another company: the old condition goes.
  assert.deepEqual(presetCompany({ op: "and", items: [acme, open] }, "owner", "ACME", "BETA"), { op: "and", items: [beta, open] });
  // Any: only the preset goes; nothing left: no filter.
  assert.deepEqual(presetCompany({ op: "and", items: [acme, open] }, "owner", "ACME", ""), { op: "and", items: [open] });
  assert.equal(presetCompany({ op: "and", items: [acme] }, "owner", "ACME", ""), undefined);
  // Already there: unchanged.
  const both: FilterGroup = { op: "and", items: [open, acme] };
  assert.equal(presetCompany(both, "owner", "", "ACME"), both);
});

test("presetCompany: an OR or NOT filter is kept as a whole", () => {
  const or: FilterGroup = { op: "or", items: [open, beta] };
  assert.deepEqual(presetCompany(or, "owner", "", "ACME"), { op: "and", items: [acme, or] });
  // The user removed the preset: nothing to take away, only the new one.
  const not: FilterGroup = { op: "and", not: true, items: [acme] };
  assert.deepEqual(presetCompany(not, "owner", "ACME", "BETA"), { op: "and", items: [beta, not] });
});

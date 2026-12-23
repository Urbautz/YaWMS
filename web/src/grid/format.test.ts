import assert from "node:assert/strict";
import { test } from "node:test";
import { aggChoices } from "./aggregate.ts";
import { codesSummary, codeText, formatValue } from "./format.ts";
import type { FieldDef } from "./types.ts";

const roles: FieldDef = { name: "roles", title: "Roles", type: "codes", ops: ["eq"], groupable: false, all: true };

test("codes: joined, * is All, no aggregates", () => {
  assert.equal(formatValue(roles, ["ADMIN", "PICKER"]), "ADMIN, PICKER");
  assert.equal(formatValue(roles, ["*"]), "All");
  assert.equal(formatValue(roles, []), "");
  assert.equal(codeText("WH1"), "WH1");
  assert.deepEqual(aggChoices(roles), ["none"]);
});

test("codesSummary: more than 9 codes are n entries", () => {
  assert.equal(codesSummary(["A", "B", "C", "D", "E", "F", "G", "H", "I"]), "");
  assert.equal(codesSummary(["A", "B", "C", "D", "E", "F", "G", "H", "I", "J"]), "10 entries");
});

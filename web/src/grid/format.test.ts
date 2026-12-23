import assert from "node:assert/strict";
import { test } from "node:test";
import { aggChoices } from "./aggregate.ts";
import { codeText, formatValue } from "./format.ts";
import type { FieldDef } from "./types.ts";

const roles: FieldDef = { name: "roles", title: "Roles", type: "codes", ops: ["eq"], groupable: false, all: true };

test("codes: joined, * is All, no aggregates", () => {
  assert.equal(formatValue(roles, ["ADMIN", "PICKER"]), "ADMIN, PICKER");
  assert.equal(formatValue(roles, ["*"]), "All");
  assert.equal(formatValue(roles, []), "");
  assert.equal(codeText("WH1"), "WH1");
  assert.deepEqual(aggChoices(roles), ["none"]);
});

import assert from "node:assert/strict";
import { test } from "node:test";
import { optionItems } from "./codepicker.ts";
import type { FieldDef } from "./types.ts";

const permissions: FieldDef = {
  name: "permissions",
  title: "Permissions",
  type: "codes",
  ops: ["eq"],
  groupable: false,
  options: [
    { value: "*", title: "Everything" },
    { value: "*:read", title: "All: Read" },
    { value: "base.device:read", title: "Devices: Read" },
    { value: "base.device:write", title: "Devices: Change" },
    { value: "old:read", title: "Old: Read", inactive: true },
  ],
};

test("optionItems: grouped by the title before the colon, searched, no inactive ones", () => {
  assert.deepEqual(optionItems(permissions, ""), [
    { value: "*", hint: "Everything" },
    { value: "*:read", hint: "Read", group: "All" },
    { value: "base.device:read", hint: "Read", group: "Devices" },
    { value: "base.device:write", hint: "Change", group: "Devices" },
  ]);
  assert.deepEqual(
    optionItems(permissions, "WRITE").map((i) => i.value),
    ["base.device:write"],
  );
  assert.deepEqual(
    optionItems(permissions, "devices").map((i) => i.value),
    ["base.device:read", "base.device:write"],
  );
});

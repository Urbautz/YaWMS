import assert from "node:assert/strict";
import { test } from "node:test";
import { type CommandItem, idCompletion, parseCommand, resolveCommand, suggest } from "./command.ts";

const items: CommandItem[] = [
  { id: "base.company", title: "Companies", icon: "domain", area: "Base" },
  { id: "base.device", title: "Devices", icon: "devices", area: "Base" },
  { id: "base.devicetype", title: "Device types", icon: "category", area: "Base" },
  { id: "base.user", title: "Users", icon: "person", area: "Base" },
  { id: "stock.unit", title: "Handling units", icon: "inventory", area: "Stock" },
];
const ids = (xs: CommandItem[]) => xs.map((x) => x.id);

test("parseCommand: the first word, then the search text", () => {
  assert.deepEqual(parseCommand(""), { name: "", hasSpace: false, search: "" });
  assert.deepEqual(parseCommand("  base.dev"), { name: "base.dev", hasSpace: false, search: "" });
  assert.deepEqual(parseCommand("base.device "), { name: "base.device", hasSpace: true, search: "" });
  assert.deepEqual(parseCommand("base.device  scanner  12 "), { name: "base.device", hasSpace: true, search: "scanner  12" });
});

test("suggest: id first, then the part after the dot, then the title", () => {
  assert.deepEqual(ids(suggest(items, "base.dev")), ["base.device", "base.devicetype"]);
  assert.deepEqual(ids(suggest([items[2]!, items[1]!], "base.dev")), ["base.device", "base.devicetype"], "the shorter id first, whatever the menu order");
  assert.deepEqual(ids(suggest(items, "DEVICE")), ["base.device", "base.devicetype"], "exact local name first");
  assert.deepEqual(ids(suggest(items, "types")), ["base.devicetype"], "a word of the title");
  assert.deepEqual(ids(suggest(items, "units")), ["stock.unit"]);
  assert.deepEqual(ids(suggest(items, "u")), ["base.user", "stock.unit"]);
  assert.deepEqual(ids(suggest(items, "")).length, items.length);
  assert.deepEqual(ids(suggest(items, "", 2)), ["base.company", "base.device"]);
  assert.deepEqual(suggest(items, "xyz"), []);
});

test("resolveCommand: clear, unknown or ambiguous", () => {
  assert.deepEqual(resolveCommand(items, "   "), { kind: "empty" });
  const r = resolveCommand(items, "base.device scanner 12");
  assert.equal(r.kind, "function");
  assert.equal(r.kind === "function" && r.item.id, "base.device", "the full id wins over the longer one");
  assert.equal(r.kind === "function" && r.search, "scanner 12");
  const t = resolveCommand(items, "devicetypes");
  assert.equal(t.kind === "function" && t.item.id, "base.devicetype", "the title without spaces");
  const one = resolveCommand(items, "comp acme");
  assert.equal(one.kind === "function" && one.item.id, "base.company", "the only match");
  assert.equal(one.kind === "function" && one.search, "acme");
  const amb = resolveCommand(items, "base.dev x");
  assert.equal(amb.kind, "ambiguous");
  assert.deepEqual(amb.kind === "ambiguous" && ids(amb.candidates), ["base.device", "base.devicetype"]);
  assert.deepEqual(resolveCommand(items, "nothing here"), { kind: "unknown", name: "nothing" });
});

test("idCompletion: the rest of the id, as typed so far", () => {
  assert.equal(idCompletion(items[2]!, "base.dev"), "icetype");
  assert.equal(idCompletion(items[2]!, "BASE.DEV"), "icetype");
  assert.equal(idCompletion(items[2]!, "base.devicetype"), "");
  assert.equal(idCompletion(items[2]!, "dev"), "icetype", "the part after the dot");
  assert.equal(idCompletion(items[2]!, "stock.dev"), undefined);
  assert.equal(idCompletion(items[2]!, "types"), undefined);
  assert.equal(idCompletion(items[2]!, ""), undefined);
});

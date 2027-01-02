import assert from "node:assert/strict";
import { test } from "node:test";
import {
  type CommandItem,
  formatCommand,
  idCompletion,
  parseCodes,
  parseCommand,
  resolveAction,
  resolveCommand,
  suggest,
  suggestActions,
} from "./command.ts";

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

test("parseCommand: -v and -f in any order, the rest is the search text", () => {
  assert.deepEqual(parseCommand("base.device -v compact scanner -f open"), {
    name: "base.device",
    hasSpace: true,
    search: "scanner",
    view: "compact",
    filter: "open",
    pending: { flag: "f", prefix: "open" },
  });
  const a = parseCommand("base.device -f open -v compact");
  const b = parseCommand("base.device -v compact -f open");
  assert.deepEqual([a.view, a.filter, a.search], [b.view, b.filter, b.search]);
  assert.deepEqual(parseCommand("base.device scanner  12 -f open "), { name: "base.device", hasSpace: true, search: "scanner 12", filter: "open" });
  assert.equal(parseCommand("base.device -f a -f b").filter, "b", "the last one wins");
  assert.equal(parseCommand("base.device -fx").search, "-fx", "not a flag");
});

test("parseCommand: the name of a flag being typed", () => {
  assert.deepEqual(parseCommand("base.device -f ").pending, { flag: "f", prefix: "" });
  assert.deepEqual(parseCommand("base.device -v co").pending, { flag: "v", prefix: "co" });
  assert.equal(parseCommand("base.device -v co").view, "co");
  assert.equal(parseCommand("base.device -v compact ").pending, undefined, "done: a space follows");
  assert.equal(parseCommand("base.device -v compact x").pending, undefined);
  const typing = parseCommand("base.device -f");
  assert.equal(typing.pending, undefined, "the flag itself is still being typed");
  assert.equal(typing.filter, undefined);
});

test("formatCommand: the command of a target", () => {
  assert.equal(formatCommand("base.device", { search: "" }), "base.device");
  assert.equal(formatCommand("base.device", { search: " scanner ", view: "compact", filter: "open" }), "base.device scanner -v compact -f open");
  assert.equal(formatCommand("base.device", { filter: "open" }), "base.device -f open");
  const p = parseCommand(formatCommand("base.device", { search: "a b", view: "v1", filter: "f1" }));
  assert.deepEqual([p.name, p.search, p.view, p.filter], ["base.device", "a b", "v1", "f1"], "round trip");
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
  const f = resolveCommand(items, "device -f open x");
  assert.deepEqual(f.kind === "function" && [f.item.id, f.search, f.filter, f.view], ["base.device", "x", "open", undefined]);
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

test("parseCommand: -e names a function of the list, the rest are the objects", () => {
  assert.deepEqual(parseCommand("base.user -e setPassword ADMIN"), { name: "base.user", hasSpace: true, search: "", exec: "setPassword", codes: ["ADMIN"] });
  assert.deepEqual(parseCommand("mas.itemhut -e recalculate [A, B  C,A]").codes, ["A", "B", "C"], "in brackets, each once");
  assert.deepEqual(parseCommand("mas.itemhut A -e recalculate").codes, ["A"], "before the flag too");
  assert.deepEqual(parseCommand("mas.itemhut -e recalculate").pending, { flag: "e", prefix: "recalculate" });
  const none = parseCommand("base.user -e ");
  assert.deepEqual([none.exec, none.codes, none.pending], ["", [], { flag: "e", prefix: "" }]);
  assert.equal(parseCommand("base.user -e").exec, undefined, "the flag itself is still being typed");
});

test("parseCodes: one code, or several in brackets", () => {
  assert.deepEqual(parseCodes(""), []);
  assert.deepEqual(parseCodes(" BOX 1 "), ["BOX 1"], "without brackets: one code");
  assert.deepEqual(parseCodes("[A,B;C D]"), ["A", "B", "C", "D"]);
  assert.deepEqual(parseCodes("[A, B"), ["A", "B"], "the closing bracket may be missing");
  assert.deepEqual(parseCodes("[ ]"), []);
});

test("resolveCommand: -e gives the function to run and the codes", () => {
  const r = resolveCommand(items, "user -e setPassword [A, B] -v compact");
  assert.deepEqual(r.kind === "function" && [r.item.id, r.search, r.view, r.run], ["base.user", "", "compact", { action: "setPassword", codes: ["A", "B"] }]);
  const plain = resolveCommand(items, "base.user x");
  assert.equal(plain.kind === "function" && plain.run, undefined);
});

const actions = [
  { name: "setPassword", title: "Set password" },
  { name: "recalculate", title: "Recalculate max. quantity" },
  { name: "retry", title: "Retry workflow" },
];
const names = (xs: { name: string }[]) => xs.map((x) => x.name);

test("suggestActions: by name, then by a word of the title", () => {
  assert.deepEqual(names(suggestActions(actions, "")), ["setPassword", "recalculate", "retry"]);
  assert.deepEqual(names(suggestActions(actions, "re")), ["recalculate", "retry"]);
  assert.deepEqual(names(suggestActions(actions, "pass")), ["setPassword"], "a word of the title");
  assert.deepEqual(names(suggestActions(actions, "work")), ["retry"]);
  assert.deepEqual(suggestActions(actions, "xyz"), []);
});

test("resolveAction: clear, unknown or ambiguous", () => {
  assert.deepEqual(resolveAction(actions, ""), { kind: "empty" });
  const t = resolveAction(actions, "SETPASSWORD");
  assert.equal(t.kind === "action" && t.action.name, "setPassword", "ignoring case");
  const w = resolveAction(actions, "retryworkflow");
  assert.equal(w.kind === "action" && w.action.name, "retry", "the title without spaces");
  const one = resolveAction(actions, "recalc");
  assert.equal(one.kind === "action" && one.action.name, "recalculate", "the only match");
  const amb = resolveAction(actions, "re");
  assert.deepEqual(amb.kind === "ambiguous" && names(amb.candidates), ["recalculate", "retry"]);
  assert.deepEqual(resolveAction(actions, "xyz"), { kind: "unknown" });
});

import assert from "node:assert/strict";
import { test } from "node:test";
import {
  type CommandItem,
  formatCommand,
  idCompletion,
  formatObjects,
  parseCommand,
  parseObjects,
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
  assert.deepEqual(parseCommand("base.user -e setPassword ANNA"), { name: "base.user", hasSpace: true, search: "", exec: "setPassword", objects: [["ANNA"]] });
  assert.deepEqual(parseCommand("mas.itemhut -e recalculate [A,BOX; B,BOX;A,BOX]").objects, [["A", "BOX"], ["B", "BOX"]], "in brackets, each once");
  assert.deepEqual(parseCommand("mas.itemhut -e recalculate SKU-1,BOX").objects, [["SKU-1", "BOX"]], "one object without brackets");
  assert.deepEqual(parseCommand("mas.itemhut A -e recalculate").objects, [["A"]], "before the flag too");
  assert.deepEqual(parseCommand("mas.itemhut -e recalculate").pending, { flag: "e", prefix: "recalculate" });
  const none = parseCommand("base.user -e ");
  assert.deepEqual([none.exec, none.objects, none.pending], ["", [], { flag: "e", prefix: "" }]);
  assert.equal(parseCommand("base.user -e").exec, undefined, "the flag itself is still being typed");
  assert.equal(parseCommand("base.user -e setPassword ANNA").set, undefined, "values only for set");
});

test("parseCommand: -e set, the values to set before the objects", () => {
  const p = parseCommand('mas.itemhut -e set maxQty=12 pattern="2 x 3; flat" [SKU-1,BOX;SKU-2,BOX]');
  assert.deepEqual(p.set, [
    { field: "maxQty", value: "12" },
    { field: "pattern", value: "2 x 3; flat" },
  ]);
  assert.deepEqual(p.objects, [
    ["SKU-1", "BOX"],
    ["SKU-2", "BOX"],
  ]);
  assert.equal(p.assigning, undefined);
  assert.deepEqual(parseCommand('x -e set name="say \\"hi\\"" A').set, [{ field: "name", value: 'say "hi"' }], "escaped quotes");
  assert.deepEqual(parseCommand("x -e set name= A").set, [{ field: "name", value: "" }], "no value");
  assert.deepEqual(parseCommand("x -e set max").assigning, { prefix: "max" }, "a field being named");
  assert.deepEqual(parseCommand("x -e set outer.length=600mm A").set, [{ field: "outer.length", value: "600mm" }], "a field of a group");
  assert.deepEqual(parseCommand("x -e set outer.le").assigning, { prefix: "outer.le" });
  assert.deepEqual(parseCommand("x -e set ").assigning, { prefix: "" });
  assert.deepEqual(parseCommand("x -e set a=1 ").assigning, { prefix: "" }, "the next field, before any object");
  assert.deepEqual(parseCommand('x -e set name="Box 1').assigning, { field: "name", prefix: "Box 1" }, "a value being typed, in an open quote");
  assert.deepEqual(parseCommand('x -e set name="Box ').assigning, { field: "name", prefix: "Box " }, "the space is inside the quote");
  assert.equal(parseCommand("x -e set a=1 SKU-1,BOX").assigning, undefined, "an object");
  assert.equal(parseCommand("x -e set a=1 A B").assigning, undefined, "not after an object");
  assert.deepEqual(parseCommand("x -e set a=1 A -v co").set, [{ field: "a", value: "1" }], "while a view is named");
});

test("parseObjects: key values by commas, objects by semicolons", () => {
  assert.deepEqual(parseObjects(""), []);
  assert.deepEqual(parseObjects(" BOX 1 "), [["BOX 1"]]);
  assert.deepEqual(parseObjects("[A,B;C , D]"), [
    ["A", "B"],
    ["C", "D"],
  ]);
  assert.deepEqual(parseObjects("[A, B"), [["A", "B"]], "the closing bracket may be missing");
  assert.deepEqual(parseObjects("[ ; ]"), []);
  assert.deepEqual(parseObjects('["a,b";" c;d "]'), [["a,b"], [" c;d "]], "quoted: commas, semicolons and spaces kept");
});

test("formatObjects, formatCommand: read back by parseCommand", () => {
  assert.equal(formatObjects([["ANNA"]]), "ANNA");
  assert.equal(formatObjects([["SKU-1", "BOX"]]), "SKU-1,BOX");
  assert.equal(formatObjects([["A"], ["B C"]]), '[A;"B C"]');
  const run = { exec: "set", set: [{ field: "name", value: 'Box "1"' }, { field: "qty", value: "" }], objects: [["a,b", "X"], ["c", "Y"]], view: "v1" };
  const text = formatCommand("mas.itemhut", run);
  assert.equal(text, 'mas.itemhut -v v1 -e set name="Box \\"1\\"" qty="" ["a,b",X;c,Y]');
  const p = parseCommand(text);
  assert.deepEqual([p.view, p.exec, p.set, p.objects], ["v1", "set", run.set, run.objects], "round trip");
  assert.equal(formatCommand("base.user", { search: "ignored", exec: "setPassword", objects: [["ANNA"]] }), "base.user -e setPassword ANNA");
});

test("resolveCommand: -e gives the function to run and the objects", () => {
  const r = resolveCommand(items, "user -e setPassword [A; B] -v compact");
  assert.deepEqual(r.kind === "function" && [r.item.id, r.search, r.view, r.run], ["base.user", "", "compact", { action: "setPassword", objects: [["A"], ["B"]] }]);
  const s = resolveCommand(items, "user -e set name=x A");
  assert.deepEqual(s.kind === "function" && s.run, { action: "set", objects: [["A"]], set: [{ field: "name", value: "x" }] });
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

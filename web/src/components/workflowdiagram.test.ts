import assert from "node:assert/strict";
import { test } from "node:test";
import { type Layout, type LayoutNode, type Names, definitionModel, diagramModel, layout, runModel, sizes, wrap } from "./workflowdiagram.ts";

// The drawing of a workflow: its model from the rows of the list API, and
// its layout (workflowdiagram.ts).

/** Every character as wide as half the font size. */
const measure = (text: string, size: number) => text.length * size * 0.5;

const names: Names = {
  list: (id) => ({ "mas.item": "Items", "mas.itemhut": "Item HU types" })[id] ?? id,
  field: (_list, name) => ({ netWeightMg: "Net weight", grossWeightMg: "Gross weight" })[name] ?? name,
};

// The seeded workflow Maintain item family (store/workflows.go).
const familyTriggers = [
  { id: "t1", code: "FAMILY_CHANGED", description: "A change goes to the family", list: "mas.item", event: "change", fields: ["netWeightMg", "grossWeightMg"], active: true },
];
const familySteps = [
  { id: "s5", code: "FAMILY_HUT_UPSERT", seq: 23, title: "Assign or update HU type", type: "upsert", list: "mas.itemhut", parent: "FAMILY_HUTS", active: true },
  { id: "s1", code: "FAMILY_APPROVE", seq: 10, title: "Approve family change", type: "approval", list: "mas.item", params: [{ name: "huts", title: "Also assign / update HU types" }], active: true },
  { id: "s2", code: "FAMILY_ITEMS", seq: 20, title: "Update family items", type: "loop", list: "mas.item", of: "object", active: true },
  { id: "s3", code: "FAMILY_COPY", seq: 21, title: "Copy measures and weights", type: "copy", list: "mas.item", parent: "FAMILY_ITEMS", fields: ["netWeightMg", "grossWeightMg"], active: true },
  { id: "s4", code: "FAMILY_HUTS", seq: 22, title: "HU types of the item", type: "loop", list: "mas.itemhut", of: "object", parent: "FAMILY_ITEMS", onlyIf: "FAMILY_APPROVE:huts", active: true },
];

/** The node of l with id. */
function node(l: Layout, id: string): LayoutNode {
  const n = l.nodes.find((x) => x.id === id);
  assert.ok(n, `node ${id}`);
  return n;
}

const inside = (a: LayoutNode, b: LayoutNode) => a.x >= b.x && a.y >= b.y && a.x + a.w <= b.x + b.w && a.y + a.h <= b.y + b.h;
const overlap = (a: LayoutNode, b: LayoutNode) => a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h;

test("the model of a workflow: steps by seq, loops with their steps, notes", () => {
  const m = definitionModel(familyTriggers, familySteps, names);
  assert.deepEqual(
    m.items.map((i) => i.step.code),
    ["FAMILY_APPROVE", "FAMILY_ITEMS"],
  );
  const loop = m.items[1]!;
  assert.deepEqual(
    loop.children.map((c) => c.step.code),
    ["FAMILY_COPY", "FAMILY_HUTS"],
  );
  assert.deepEqual(
    loop.children[1]!.children.map((c) => c.step.code),
    ["FAMILY_HUT_UPSERT"],
  );
  assert.deepEqual(m.items[0]!.step.notes, ["? Also assign / update HU types"]);
  assert.deepEqual(loop.step.notes, ["Items of the object"]);
  assert.deepEqual(loop.children[0]!.step.notes, ["Copies Net weight, Gross weight"]);
  assert.deepEqual(loop.children[1]!.step.notes, ["Item HU types of the object", "Only if: Also assign / update HU types"]);
  assert.deepEqual(m.triggers[0]!.notes, ["Items · Changed", "Change of Net weight, Gross weight"]);
  assert.deepEqual(m.triggers[0]!.ref, { list: "base.workflowtrigger", id: "t1" });
  assert.deepEqual(loop.step.ref, { list: "base.workflowstep", id: "s2" });
});

test("the model: inactive steps, a missing parent, a cycle of parents", () => {
  const m = definitionModel(
    [],
    [
      { code: "A", seq: 10, title: "A", type: "clientTask", list: "mas.item", active: false },
      { code: "B", seq: 20, title: "B", type: "copy", list: "mas.item", parent: "GONE" },
      { code: "C", seq: 30, title: "C", type: "loop", list: "mas.item", parent: "D" },
      { code: "D", seq: 40, title: "D", type: "loop", list: "mas.item", parent: "C" },
    ],
    names,
  );
  assert.equal(m.items[0]!.step.inactive, true);
  assert.deepEqual(
    m.items.map((i) => i.step.code),
    ["A", "B", "C"],
  );
  assert.deepEqual(
    m.items[2]!.children.map((c) => c.step.code),
    ["D"],
  );
  assert.equal(m.items[2]!.children[0]!.children.length, 0);
});

test("the layout of a workflow: stacked steps, loops around their steps, no overlaps", () => {
  const l = layout(definitionModel(familyTriggers, familySteps, names), measure);
  assert.deepEqual(
    l.nodes.map((n) => n.id),
    ["FAMILY_CHANGED", "FAMILY_APPROVE", "FAMILY_ITEMS", "FAMILY_COPY", "FAMILY_HUTS", "FAMILY_HUT_UPSERT", "end"],
  );
  const items = node(l, "FAMILY_ITEMS");
  const huts = node(l, "FAMILY_HUTS");
  for (const id of ["FAMILY_COPY", "FAMILY_HUTS", "FAMILY_HUT_UPSERT"]) assert.ok(inside(node(l, id), items), `${id} in FAMILY_ITEMS`);
  assert.ok(inside(node(l, "FAMILY_HUT_UPSERT"), huts));
  assert.ok(huts.w > node(l, "FAMILY_HUT_UPSERT").w && items.w > huts.w, "each loop is wider than what it holds");
  // Below each other, and nothing overlaps but a loop and its steps.
  const order = ["FAMILY_CHANGED", "FAMILY_APPROVE", "FAMILY_ITEMS", "end"].map((id) => node(l, id));
  for (let i = 1; i < order.length; i++) assert.ok(order[i]!.y >= order[i - 1]!.y + order[i - 1]!.h + sizes.gap - 0.001);
  for (const a of l.nodes) {
    for (const b of l.nodes) {
      if (a === b || inside(a, b) || inside(b, a)) continue;
      assert.ok(!overlap(a, b), `${a.id} overlaps ${b.id}`);
    }
  }
  for (const n of l.nodes) assert.ok(n.x >= 0 && n.y >= 0 && n.x + n.w <= l.width && n.y + n.h <= l.height, `${n.id} in the drawing`);
  // The approval's arrow says so; each loop has its arrow back.
  assert.ok(l.edges.some((e) => e.label === "approved"));
  assert.equal(l.edges.filter((e) => e.back).length, 2);
  assert.equal(node(l, "FAMILY_ITEMS").kind, "loop");
  assert.equal(node(l, "FAMILY_ITEMS").kindLabel, "Loop");
});

test("the layout: every edge ends where a node begins", () => {
  const l = layout(definitionModel(familyTriggers, familySteps, names), measure);
  for (const e of l.edges) {
    const [x, y] = e.points[e.points.length - 1]!;
    const into = l.nodes.some((n) => (Math.abs(n.y - y) < 0.001 && x >= n.x && x <= n.x + n.w) || (Math.abs(n.x + n.w - x) < 0.001 && y >= n.y && y <= n.y + n.h));
    assert.ok(into, `edge to ${x},${y}`);
  }
});

test("the layout: a workflow without steps or triggers still ends", () => {
  const l = layout(diagramModel([], []), measure);
  assert.deepEqual(
    l.nodes.map((n) => n.id),
    ["end"],
  );
  assert.equal(l.edges.length, 0);
});

test("the model of a run: status, decision, progress of a loop", () => {
  const run = { code: "12", workflow: "MAINTAIN_FAMILY", trigger: "FAMILY_CHANGED", event: "change", list: "mas.item" };
  const steps = [
    { step: "FAMILY_APPROVE", seq: 10, title: "Approve family change", type: "approval", list: "mas.item", status: "done", decision: "approved", decidedBy: "user:anna" },
    { step: "FAMILY_ITEMS", seq: 20, title: "Update family items", type: "loop", list: "mas.item", status: "active", loopDone: 1, loopTotal: 3 },
    { step: "FAMILY_COPY", seq: 21, title: "Copy", type: "copy", list: "mas.item", parent: "FAMILY_ITEMS", status: "waiting" },
    { step: "FAMILY_HUTS", seq: 22, title: "HU types", type: "loop", list: "mas.itemhut", parent: "FAMILY_ITEMS", status: "skipped" },
  ];
  const m = runModel(run, steps, names);
  assert.equal(m.triggers[0]!.code, "FAMILY_CHANGED");
  assert.deepEqual(m.items[0]!.step.notes, ["Approved by anna"]);
  assert.deepEqual(m.items[1]!.step.notes, ["Items", "1 of 3 records"]);
  const l = layout(m, measure);
  assert.equal(node(l, "FAMILY_ITEMS").status, "active");
  assert.equal(node(l, "FAMILY_HUTS").status, "skipped");
  assert.equal(node(l, "FAMILY_HUTS").ref, undefined);
});

test("wrap: words in lines, long words cut, at most max lines", () => {
  // 10 px per character at size 20.
  assert.deepEqual(wrap("one two three", 70, 20, measure, 3), ["one two", "three"]);
  assert.deepEqual(wrap("abcdefghij", 40, 20, measure, 5), ["abcd", "efgh", "ij"]);
  assert.deepEqual(wrap("aa bb cc dd", 20, 20, measure, 2), ["aa", "b…"]);
  assert.deepEqual(wrap("", 50, 20, measure, 2), []);
});

test("the layout: notes beyond the last line shown end in …", () => {
  const fields = Array.from({ length: 30 }, (_, i) => `field${i}`);
  const m = definitionModel([{ code: "T", list: "mas.item", event: "change", fields }], [], names);
  const t = node(layout(m, measure), "T");
  assert.equal(t.notes.length, sizes.maxNoteLines);
  assert.ok(t.notes[t.notes.length - 1]!.endsWith("…"));
});

test("a run started by time: no object, what its job did", () => {
  const m = runModel({ code: "7", trigger: "C", event: "cycle", status: "failed" }, [
    { step: "A", seq: 1, title: "Clean", type: "job", status: "done", result: "deleted 3" },
    { step: "B", seq: 2, title: "More", type: "job", status: "failed", message: "no space" },
  ], names);
  assert.deepEqual(m.triggers[0]!.notes, ["Scheduled"]);
  assert.deepEqual(m.items.map((i) => i.step.notes), [["deleted 3"], ["no space"]]);
  assert.equal(node(layout(m, measure), "B").status, "failed");
});

test("a cycle and its system job", () => {
  const m = definitionModel(
    [{ id: "c", code: "C", event: "cycle", everyMinutes: 10 }],
    [{ id: "j", code: "J", seq: 10, title: "Clean", type: "job", job: "cleanupLogs" }],
    names,
  );
  assert.deepEqual(m.triggers[0]?.notes, ["Every 10 minutes"]);
  assert.deepEqual(node(layout(m, measure), "J").notes, []);
});

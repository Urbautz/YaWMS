import assert from "node:assert/strict";
import { test } from "node:test";
import { allows, collectionNameFrom, draftOf, exportOf, importedDefinition, indexable, issueIndex, keyFrom, moved, nameFrom } from "./definitions.ts";

test("names and keys from titles", () => {
  assert.equal(nameFrom("Packed at"), "packedAt");
  assert.equal(nameFrom("Größe (cm)"), "groesseCm");
  assert.equal(nameFrom("2nd Label"), "ndLabel");
  assert.equal(nameFrom("  "), "");
  assert.equal(nameFrom("Détail à voir"), "detailAVoir");
  assert.equal(keyFrom("In use"), "in_use");
  assert.equal(keyFrom("Außer Betrieb!"), "ausser_betrieb");
  assert.equal(keyFrom("x".repeat(60)).length, 40);
});

test("allows", () => {
  const ts = [{ from: "new", to: ["packed", "sent"] }];
  assert.ok(allows(ts, "new", "sent") && !allows(ts, "sent", "new"));
});

test("moved, issueIndex, draftOf", () => {
  assert.deepEqual(moved(["a", "b", "c"], 0, 2), ["b", "c", "a"]);
  assert.deepEqual(moved(["a", "b"], 0, -1), ["a", "b"]);
  assert.equal(issueIndex({ path: "properties.12.maxLength", reason: "outOfRange" }, "properties"), 12);
  assert.equal(issueIndex({ path: "properties.2", reason: "violated" }, "properties"), 2);
  assert.equal(issueIndex({ path: "properties", reason: "tooMany" }, "properties"), -1);
  assert.equal(issueIndex({ path: "statuses.0.field", reason: "unknown" }, "properties"), -1);
  const info = { collection: "base.device", title: "Devices", icon: "devices", system: true, active: true, fields: [], custom: null };
  assert.equal(draftOf(info).collection, "base.device");
  assert.equal(draftOf(info).properties.length, 0);
  assert.equal(draftOf(undefined).history, true);
  assert.deepEqual(
    draftOf(undefined).properties.map((p) => [p.name, p.type, p.required]),
    [["name", "text", false]],
  );
  const custom = { ...draftOf(undefined), collection: "ind.a" };
  const d = draftOf({ ...info, custom });
  d.properties.push({ name: "x", title: "X", type: "text", active: true, required: false, hidden: false });
  assert.equal(custom.properties.length, 1); // a copy
  assert.equal(collectionNameFrom("Packed goods"), "packed_goods");
  assert.equal(collectionNameFrom("2nd Größe"), "nd_groesse");
});

test("exportOf, importedDefinition", () => {
  const info = { collection: "base.device", title: "Devices", icon: "devices", system: true, active: true, fields: [], custom: null };
  const custom = { ...draftOf(undefined), id: "x", version: 3, collection: "ind.pallet", title: "Pallets" };
  const file = exportOf({ ...info, system: false, collection: "ind.pallet", custom });
  assert.equal(file.kind, "yawms.collection");
  assert.equal("id" in file.definition || "version" in file.definition, false);
  assert.equal(file.definition.properties.length, 1);
  // Through JSON and back, as Import reads it.
  const back = importedDefinition(JSON.parse(JSON.stringify(file)));
  assert.deepEqual(back, file.definition);
  assert.equal(exportOf(info).definition.collection, "base.device");
  assert.equal(importedDefinition({ ...file, format: 2 }), undefined);
  assert.equal(importedDefinition({ collection: "ind.a" }), undefined);
  assert.equal(importedDefinition({ ...file, definition: { collection: "sys.session" } }), undefined);
  const loose = importedDefinition({ kind: "yawms.collection", format: 1, definition: { collection: " ind.a ", properties: [1, { name: "x" }], history: "no" } });
  assert.deepEqual(loose && [loose.collection, loose.properties.length, loose.history, loose.title], ["ind.a", 1, true, ""]);
});

test("indexable", () => {
  assert.deepEqual(indexable("text"), { index: true, unique: true });
  assert.deepEqual(indexable("longtext"), { index: false, unique: false });
  assert.deepEqual(indexable("rows"), { index: false, unique: false });
  assert.deepEqual(indexable("status"), { index: true, unique: false });
  assert.deepEqual(indexable("reference"), { index: true, unique: true });
  assert.deepEqual(indexable("selector"), { index: true, unique: false });
});

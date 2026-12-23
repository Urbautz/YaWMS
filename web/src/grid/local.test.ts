import assert from "node:assert/strict";
import { test } from "node:test";
import { localSource } from "./local.ts";
import { GridModel, pageSize } from "./model.ts";
import { DataError, type Row } from "./types.ts";

const settle = () => new Promise((f) => setTimeout(f, 0));

test("a local source shows its rows in their order, as they are at each load", async () => {
  let rows: Row[] = Array.from({ length: pageSize + 5 }, (_, i) => ({ id: `r${i}` }));
  const m = new GridModel(localSource(() => rows), () => {}, (err) => assert.fail(String(err)));
  m.load({});
  await settle();
  assert.equal(m.length, pageSize + 5);
  assert.equal(m.totals?.count, pageSize + 5);
  m.ensure(pageSize, pageSize + 4);
  await settle();
  assert.equal(m.indexOf(`r${pageSize + 4}`), pageSize + 4);

  rows = [{ id: "b" }, { id: "a" }];
  m.load({}, true);
  await settle();
  assert.deepEqual(m.loadedRows().map((r) => r.id), ["b", "a"]);
});

test("a local source finds a row, and saves nothing", async () => {
  const src = localSource(() => [{ id: "a", title: "A" }]);
  assert.equal((await src.row("a")).title, "A");
  const code = (p: Promise<unknown>) => p.then(() => "", (e: unknown) => (e instanceof DataError ? e.code : "?"));
  assert.equal(await code(src.row("x")), "notFound");
  assert.equal(await code(src.save({ values: {} })), "unavailable");
});

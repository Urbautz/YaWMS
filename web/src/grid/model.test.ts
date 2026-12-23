import assert from "node:assert/strict";
import { test } from "node:test";
import { GridModel, pageSize, visibleRange } from "./model.ts";
import type { DataSource, QueryRequest, QueryResult, Row } from "./types.ts";

/** 250 rows; grouped by "even" (true/false) on request. */
function fakeSource(log: QueryRequest[]): DataSource {
  const all: Row[] = Array.from({ length: 250 }, (_, i) => ({ id: `r${i}`, n: i, even: i % 2 === 0 }));
  return {
    async query(q: QueryRequest): Promise<QueryResult> {
      log.push(q);
      await Promise.resolve();
      let rows = all;
      for (const [i, key] of (q.groupPath ?? []).entries()) rows = rows.filter((r) => r[q.group![i]!] === key);
      const totals = q.totals ? { count: rows.length, aggregates: {} } : undefined;
      if (q.group && (q.groupPath?.length ?? 0) < q.group.length) {
        const keys = [...new Set(rows.map((r) => r[q.group![q.groupPath?.length ?? 0]!] as boolean))].sort((a, b) => Number(a) - Number(b));
        return { groups: keys.map((key) => ({ key, count: rows.filter((r) => r.even === key).length, aggregates: {} })), total: keys.length, ...(totals ? { totals } : {}) };
      }
      return { rows: rows.slice(q.offset, q.offset + q.limit), total: rows.length, ...(totals ? { totals } : {}) };
    },
    values: async () => [],
    row: async (id) => all.find((r) => r.id === id)!,
    save: async (r) => ({ row: { id: r.id ?? "new", ...r.values } }),
    delete: async () => {},
    history: async () => ({ entries: [] }),
  };
}

const settle = () => new Promise((r) => setTimeout(r, 0));

test("rows are loaded page by page", async () => {
  const log: QueryRequest[] = [];
  const m = new GridModel(fakeSource(log), () => {}, (err) => assert.fail(String(err)));
  m.load({});
  assert.equal(m.state, "loading");
  await settle();
  assert.equal(m.state, "ready");
  assert.equal(m.length, 250);
  assert.equal(m.totals?.count, 250);
  assert.equal(log.length, 1);
  const l5 = m.line(5);
  assert.equal(l5?.kind, "row");
  assert.deepEqual(l5?.kind === "row" ? [l5.index, l5.row] : [], [5, { id: "r5", n: 5, even: false }]);
  assert.equal((m.line(150) as { row: Row | undefined }).row, undefined); // page 1 not loaded yet

  m.ensure(140, 210);
  await settle();
  assert.deepEqual(
    log.slice(1).map((q) => q.offset),
    [pageSize, 2 * pageSize],
  );
  assert.equal((m.line(210) as { row: Row }).row.id, "r210");
  assert.equal(m.indexOf("r210"), 210);
  assert.equal(m.loadedRows().length, 250);
});

test("groups open lazily and stay open on reload", async () => {
  const log: QueryRequest[] = [];
  const m = new GridModel(fakeSource(log), () => {}, (err) => assert.fail(String(err)));
  m.load({ group: ["even"] });
  await settle();
  assert.equal(m.length, 2);
  const g = m.line(0);
  assert.equal(g?.kind, "group");
  if (g?.kind !== "group") return;
  assert.equal(g.node.key, false);
  assert.equal(g.node.count, 125);

  m.toggle(g.node);
  assert.equal(m.length, 2 + 125); // the count is known before the rows load
  m.ensure(0, 10);
  await settle();
  assert.deepEqual(log.at(-1)?.groupPath, [false]);
  assert.equal((m.line(1) as { row: Row }).row.id, "r1");

  m.load({ group: ["even"] }, true);
  await settle();
  assert.equal(m.length, 2 + 125);
});

test("visibleRange", () => {
  assert.deepEqual(visibleRange(0, 100, 28, 0), [0, -1]);
  assert.deepEqual(visibleRange(0, 280, 28, 1000, 2), [0, 12]);
  assert.deepEqual(visibleRange(2800, 280, 28, 1000, 2), [98, 112]);
  assert.deepEqual(visibleRange(2800, 280, 28, 105, 2), [98, 104]);
});

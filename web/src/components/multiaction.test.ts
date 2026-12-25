import assert from "node:assert/strict";
import { test } from "node:test";
import { DataError, type Row } from "../grid/types.ts";
import { outcomeMessage, runOnRows } from "./multiaction.ts";

const rows: Row[] = [
  { id: "a", version: 1 },
  { id: "b", version: 4 },
  { id: "c", version: 2 },
  { id: "d", version: 7 },
];
const name = (r: Row) => r.id.toUpperCase();
const why = (err: unknown) => (err instanceof DataError ? err.code : "?");

test("runOnRows counts updated, unchanged and failed records, with the progress", async () => {
  const seen: number[] = [];
  const o = await runOnRows(
    rows,
    async (r) => {
      if (r.id === "c") throw new DataError("versionConflict");
      return r.id === "b" ? r : { ...r, version: (r.version ?? 0) + 1 };
    },
    { progress: (n) => seen.push(n), stopped: () => false, fatal: () => false },
  );
  assert.deepEqual(
    o.updated.map((r) => [r.id, r.version]),
    [
      ["a", 2],
      ["d", 8],
    ],
  );
  assert.equal(o.unchanged, 1);
  assert.deepEqual(
    o.failed.map((f) => f.row.id),
    ["c"],
  );
  assert.deepEqual(seen, [0, 1, 2, 3, 4]);
  assert.equal(o.done, 4);
  assert.deepEqual(outcomeMessage("Recalculate", 4, o, name, why), {
    kind: "error",
    text: "Recalculate: 2 updated, 1 unchanged. 1 failed: C: versionConflict",
  });
});

test("runOnRows stops when asked, and after a fatal error", async () => {
  let calls = 0;
  const stopped = await runOnRows(
    rows,
    async (r) => {
      calls++;
      return r;
    },
    { progress: () => {}, stopped: () => calls === 2, fatal: () => false },
  );
  assert.equal(stopped.stopped, true);
  assert.equal(stopped.done, 2);
  assert.deepEqual(outcomeMessage("Recalculate", 4, stopped, name, why), { kind: "ok", text: "Recalculate stopped after 2 of 4: 0 updated, 2 unchanged." });

  const lost = new DataError("notLoggedIn");
  const fatal = await runOnRows(
    rows,
    async () => {
      throw lost;
    },
    { progress: () => {}, stopped: () => false, fatal: (err) => err === lost },
  );
  assert.equal(fatal.fatal, lost);
  assert.equal(fatal.done, 0);
  assert.equal(fatal.failed.length, 0);
});

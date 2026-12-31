// A function of a list that runs on each of the selected records, one after
// the other (RecordAction.multi, e.g. "Recalculate max. quantity" of the item
// HU types): the list view (listview.ts) shows its progress in the message
// bar, with Stop, and then its result, "x updated, y unchanged", with what
// failed and why. A record counts as updated if the server gives it back at
// another version.

import { formatCount } from "../grid/format.ts";
import type { Row } from "../grid/types.ts";

export const strings = {
  progress: (title: string, done: number, total: number) => `${title}: ${formatCount(done)} of ${formatCount(total)}…`,
  stop: "Stop",
  result: (title: string, updated: number, unchanged: number) => `${title}: ${formatCount(updated)} updated, ${formatCount(unchanged)} unchanged.`,
  stopped: (title: string, done: number, total: number, updated: number, unchanged: number) =>
    `${title} stopped after ${formatCount(done)} of ${formatCount(total)}: ${formatCount(updated)} updated, ${formatCount(unchanged)} unchanged.`,
  failed: (n: number) => `${formatCount(n)} failed:`,
  failure: (name: string, why: string) => `${name}: ${why}`,
  report: (name: string, report: string) => `${name}: ${report}.`,
} as const;

/** What a run on several records did. */
export interface MultiOutcome {
  /** The records changed, as the server gave them back. */
  updated: Row[];
  unchanged: number;
  failed: { row: Row; error: unknown }[];
  /** The records run on (fewer than given if it stopped). */
  done: number;
  /** Stopped by the user. */
  stopped: boolean;
  /** The error after which it did not go on, e.g. the session ended. */
  fatal?: unknown;
}

export interface MultiOptions {
  /** Called before each record, and at the end, with the records done. */
  progress(done: number): void;
  /** Whether the user asked it to stop; asked before each record. */
  stopped(): boolean;
  /** Whether nothing should be tried after err. */
  fatal(err: unknown): boolean;
}

/** Runs run on each of rows, one after the other, and counts what it did. */
export async function runOnRows(rows: readonly Row[], run: (row: Row) => Promise<Row>, opts: MultiOptions): Promise<MultiOutcome> {
  const out: MultiOutcome = { updated: [], unchanged: 0, failed: [], done: 0, stopped: false };
  for (const row of rows) {
    if (opts.stopped()) {
      out.stopped = true;
      break;
    }
    opts.progress(out.done);
    try {
      const saved = await run(row);
      if (saved.version !== undefined && saved.version === row.version) out.unchanged++;
      else out.updated.push(saved);
    } catch (err) {
      if (opts.fatal(err)) {
        out.fatal = err;
        break;
      }
      out.failed.push({ row, error: err });
    }
    out.done++;
  }
  opts.progress(out.done);
  return out;
}

/** The message of outcome: ok if nothing failed. name names a record, why says why it failed. */
export function outcomeMessage(
  title: string,
  total: number,
  o: MultiOutcome,
  name: (row: Row) => string,
  why: (err: unknown) => string,
): { kind: "ok" | "error"; text: string } {
  const head = o.stopped ? strings.stopped(title, o.done, total, o.updated.length, o.unchanged) : strings.result(title, o.updated.length, o.unchanged);
  if (o.failed.length === 0) return { kind: "ok", text: head };
  const failures = o.failed.map((f) => strings.failure(name(f.row), why(f.error))).join(" ");
  return { kind: "error", text: `${head} ${strings.failed(o.failed.length)} ${failures}` };
}

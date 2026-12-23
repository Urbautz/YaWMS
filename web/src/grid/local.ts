// A DataSource for rows that are in the page already, e.g. the parts of a
// record being edited. The grid shows them in the order given: use it with
// the grid's fixedOrder (no sorting, grouping or totals); filter and search
// are ignored too. Call the grid's reload after a change.

import { DataError, type DataSource, type Row } from "./types.ts";

/** The rows as rows() returns them at each load. */
export function localSource(rows: () => readonly Row[]): DataSource {
  const refuse = (): Promise<never> => Promise.reject(new DataError("unavailable"));
  return {
    query: async (q) => {
      const all = rows();
      return {
        rows: all.slice(q.offset, q.offset + q.limit),
        total: all.length,
        ...(q.totals ? { totals: { count: all.length, aggregates: {} } } : {}),
      };
    },
    row: async (id) => {
      const r = rows().find((x) => x.id === id);
      if (!r) throw new DataError("notFound");
      return r;
    },
    values: async () => [],
    save: refuse,
    delete: refuse,
    history: refuse,
  };
}

// The rows of the dialog "Assign handling unit types" (assignhut.ts): what
// they start with, and the parameters of the action they make. Without the
// DOM, so that node:test can run it.

/** A handling unit type the dialog offers (list.AssignHUType). */
export interface HUType {
  code: string;
  name: string;
  active: boolean;
}

/** A type the item has (list.AssignEntry). */
export interface Entry {
  id: string;
  version: number;
  hut: string;
  maxQty: number;
  calculated: boolean;
  pattern?: string;
}

/** A ticked type (list.AssignRow). */
export interface AssignRow {
  id?: string;
  version?: number;
  hut: string;
  calculate: boolean;
  maxQty?: number;
  pattern?: string;
}

export interface AssignParams {
  rows: AssignRow[];
  removed: { id: string; version: number }[];
}

/** The state of one row of the dialog. */
export interface RowState {
  type: HUType;
  entry?: Entry;
  assigned: boolean;
  calculate: boolean;
  qty: string;
  pattern: string;
}

/** The rows of the dialog: from the data, and with params as given before. */
export function initialRows(types: HUType[], entries: Entry[], params?: AssignParams): RowState[] {
  return types.map((type) => {
    const entry = entries.find((e) => e.hut === type.code);
    const given = params?.rows.find((r) => r.hut === type.code);
    if (params) {
      return {
        type,
        ...(entry ? { entry } : {}),
        assigned: given !== undefined,
        calculate: given?.calculate ?? entry?.calculated ?? false,
        qty: given?.maxQty !== undefined ? String(given.maxQty) : entry ? String(entry.maxQty) : "",
        pattern: given?.pattern ?? entry?.pattern ?? "",
      };
    }
    return {
      type,
      ...(entry ? { entry } : {}),
      assigned: entry !== undefined,
      calculate: entry?.calculated ?? false,
      qty: entry ? String(entry.maxQty) : "",
      pattern: entry?.pattern ?? "",
    };
  });
}

/** The parameters of rows; problems: the rows (indexes) without a valid quantity. */
export function paramsOf(rows: RowState[]): { params: AssignParams; problems: number[] } {
  const params: AssignParams = { rows: [], removed: [] };
  const problems: number[] = [];
  rows.forEach((r, i) => {
    if (!r.assigned) {
      if (r.entry) params.removed.push({ id: r.entry.id, version: r.entry.version });
      return;
    }
    const row: AssignRow = { hut: r.type.code, calculate: r.calculate };
    if (r.entry) {
      row.id = r.entry.id;
      row.version = r.entry.version;
    }
    if (!r.calculate) {
      const qty = r.qty.trim();
      if (!/^[0-9]{1,15}$/.test(qty) || Number(qty) < 1) problems.push(i);
      else row.maxQty = Number(qty);
      const pattern = r.pattern.trim();
      if (pattern !== "") row.pattern = pattern;
    }
    params.rows.push(row);
  });
  return { params, problems };
}

/** The server's reasons (rows.<i>.<field> of params) by the code of the row's type: the first of each row. */
export function errorsByHut(params: AssignParams | undefined, errors: Record<string, string> | undefined): Map<string, string> {
  const out = new Map<string, string>();
  const given = params?.rows ?? [];
  for (const [path, reason] of Object.entries(errors ?? {})) {
    const m = /^rows\.(\d+)\.(\w+)$/.exec(path);
    const hut = m ? given[Number(m[1])]?.hut : undefined;
    if (hut && !out.has(hut)) out.set(hut, reason);
  }
  return out;
}

/** Whether type matches search: each of its words is part of the code or the name, whatever the case. */
export function matchesSearch(type: HUType, search: string): boolean {
  const text = `${type.code} ${type.name}`.toLocaleLowerCase();
  return search
    .toLocaleLowerCase()
    .split(/\s+/)
    .every((w) => text.includes(w));
}

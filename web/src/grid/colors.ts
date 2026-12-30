// Coloring rules of the grid (types.ts ColorRule): which rule colors a row,
// which ones its cells. Rules are checked in order; for the row the first
// whole-row rule that holds wins, for a cell the first rule naming its
// column that holds, over the row's.

import { matches } from "./match.ts";
import { type ColorName, colorNames, type ColorRule, type FieldDef, maxColorRules, type Row } from "./types.ts";

/** How a rule shows a row or a cell. */
export interface ColorStyle {
  color: ColorName;
  bold: boolean;
}

/** The style of a row: the whole row's, and per column name those of cells that differ. */
export interface RowColors {
  row: ColorStyle | undefined;
  cells: Map<string, ColorStyle>;
}

const none: RowColors = { row: undefined, cells: new Map<string, ColorStyle>() };

/** The colors of row under rules. */
export function rowColors(rules: readonly ColorRule[], row: Row, fields: ReadonlyMap<string, FieldDef>): RowColors {
  if (rules.length === 0) return none;
  let whole: ColorStyle | undefined;
  const cells = new Map<string, ColorStyle>();
  for (const r of rules) {
    const cols = r.columns ?? [];
    if (cols.length === 0 ? whole !== undefined : cols.every((c) => cells.has(c))) continue;
    if (!matches(r.filter, row, fields)) continue;
    const style = { color: r.color, bold: Boolean(r.bold) };
    if (cols.length === 0) whole = style;
    else for (const c of cols) if (!cells.has(c)) cells.set(c, style);
  }
  return { row: whole, cells };
}

/** The CSS classes of a style: "g-c-red g-bold". */
export function styleClass(s: ColorStyle | undefined): string {
  if (!s) return "";
  return `g-c-${s.color}${s.bold ? " g-bold" : ""}`;
}

/** The rules of a saved state that fit: known colors, at most maxColorRules, columns of fields; others are dropped. */
export function cleanRules(rules: unknown, fields: ReadonlyMap<string, FieldDef>): ColorRule[] {
  if (!Array.isArray(rules)) return [];
  const out: ColorRule[] = [];
  for (const r of rules as Partial<ColorRule>[]) {
    if (out.length >= maxColorRules) break;
    if (typeof r !== "object" || r === null || !r.filter || !(colorNames as readonly string[]).includes(r.color ?? "")) continue;
    const columns = (r.columns ?? []).filter((c) => fields.has(c));
    if ((r.columns?.length ?? 0) > 0 && columns.length === 0) continue; // all its columns are gone
    out.push({ filter: r.filter, color: r.color as ColorName, ...(r.bold ? { bold: true } : {}), ...(columns.length ? { columns } : {}) });
  }
  return out;
}

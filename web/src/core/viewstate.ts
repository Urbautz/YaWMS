// Saved views and filters of the lists (server: sys.view, the views API in
// server/internal/child/views.go), without the DOM: which part of a list
// view's state each kind saves, how a saved one is put into a state, how a
// name is found, and which one a list opens with.
//
//   view    the layout: columns, widths, sort, grouping, aggregates, frozen
//           columns, the detail panel's width, the auto-refresh interval
//   filter  the filter and the quick search
//
// Never saved: the open record and the history time (asOf).

import type { ViewState } from "../grid/types.ts";

export type SavedKind = "view" | "filter";

/** A saved view or filter as the server sends it. */
export interface SavedView {
  id: string;
  kind: SavedKind;
  name: string;
  /** Shared with all users (else the user's own). */
  shared: boolean;
  /** Shared only: the default for everyone. */
  default: boolean;
  version: number;
  state: ViewState;
}

/** The saved views and filters of a list that the user sees. */
export interface ViewList {
  views: SavedView[];
  /** The user's own defaults: a view id, or "standard" (absent: the default for everyone applies). */
  defaults: { view?: string; filter?: string };
  /** May share views and filters and set the defaults for everyone. */
  canShare: boolean;
}

/** Which saved view or filter a tab shows, remembered in its state. */
export interface SavedRef {
  id: string;
  name: string;
  shared: boolean;
}

/** What a list view remembers in its tab: the view state, and which saved view and filter it shows. */
export interface ListState extends ViewState {
  savedView?: SavedRef;
  savedFilter?: SavedRef;
  /**
   * A fresh open (from the menu or the command bar): the list still has to
   * apply the named view and filter (-v, -f), or else the defaults.
   */
  request?: { view?: string; filter?: string };
  /**
   * The company the filter was preset with (session.ts presetCompany), ""
   * for none (Any); absent: not preset yet.
   */
  company?: string;
}

/** A saved name: like the server's pattern, no spaces (the command bar names it). */
export const namePattern = /^[A-Za-z0-9][A-Za-z0-9_.-]{0,39}$/;

const viewKeys = ["columns", "widths", "sort", "group", "aggregates", "frozen", "colors", "panel", "autoRefresh"] as const;
const filterKeys = ["filter", "search"] as const;

/** Whether v adds nothing: undefined, "", 0, an empty array or object, an empty filter group. */
function isEmpty(v: unknown): boolean {
  if (v === undefined || v === null || v === "" || v === 0) return true;
  if (Array.isArray(v)) return v.length === 0;
  if (typeof v === "object") {
    const o = v as Record<string, unknown>;
    if (Array.isArray(o.items) && "op" in o) return o.items.length === 0; // a filter group
    return Object.keys(o).length === 0;
  }
  return false;
}

function pick(st: ViewState, keys: readonly (keyof ViewState)[]): ViewState {
  const out: Record<string, unknown> = {};
  for (const k of keys) if (!isEmpty(st[k])) out[k] = st[k];
  return out as ViewState;
}

/** The part of st that kind saves, without empty parts. */
export function partOf(kind: SavedKind, st: ViewState): ViewState {
  return kind === "view" ? pick(st, viewKeys) : pick(st, filterKeys);
}

/** st with its part of kind replaced by saved (undefined: the standard layout, or no filter). */
export function applyPart(kind: SavedKind, st: ViewState, saved: ViewState | undefined): ViewState {
  const out: Record<string, unknown> = { ...st };
  for (const k of kind === "view" ? viewKeys : filterKeys) delete out[k];
  return { ...(out as ViewState), ...(saved ? partOf(kind, saved) : {}) };
}

/** Whether the part of kind of a and b is the same (keys in any order). */
export function samePart(kind: SavedKind, a: ViewState, b: ViewState): boolean {
  return canonical(partOf(kind, a)) === canonical(partOf(kind, b));
}

/** JSON with the object keys sorted, for comparing. */
function canonical(v: unknown): string {
  return JSON.stringify(v, (_k, val: unknown) => {
    if (val === null || typeof val !== "object" || Array.isArray(val)) return val;
    const o = val as Record<string, unknown>;
    return Object.fromEntries(Object.keys(o).sort().map((k) => [k, o[k]]));
  });
}

/** The saved view or filter of kind named name (ignoring case); the user's own one before a shared one. */
export function findSaved(views: readonly SavedView[], kind: SavedKind, name: string): SavedView | undefined {
  const n = name.toLowerCase();
  const all = views.filter((v) => v.kind === kind && v.name.toLowerCase() === n);
  return all.find((v) => !v.shared) ?? all[0];
}

/** The views or filters of kind, the user's own first, each by name. */
export function savedOf(views: readonly SavedView[], kind: SavedKind): SavedView[] {
  const byName = (a: SavedView, b: SavedView) => a.name.localeCompare(b.name, undefined, { sensitivity: "base" });
  const of = views.filter((v) => v.kind === kind);
  return [...of.filter((v) => !v.shared).sort(byName), ...of.filter((v) => v.shared).sort(byName)];
}

/**
 * What a list opens with, for kind: the user's own default (a saved one, or
 * "standard"), else the default for everyone, else "standard".
 */
export function defaultOf(list: ViewList, kind: SavedKind): SavedView | "standard" {
  const own = list.defaults[kind];
  if (own === "standard") return "standard";
  const mine = own ? list.views.find((v) => v.id === own && v.kind === kind) : undefined;
  if (mine) return mine;
  return list.views.find((v) => v.kind === kind && v.shared && v.default) ?? "standard";
}

export function refOf(v: SavedView): SavedRef {
  return { id: v.id, name: v.name, shared: v.shared };
}

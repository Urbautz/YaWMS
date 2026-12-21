// The command bar's language (components/commandbar.ts), without the DOM:
//
//   <function> [<search text>]
//
// The function is the first word: a menu point id ("base.devicetype"), the
// part after its dot ("devicetype"), or its title without spaces
// ("devicetypes"); ignoring case and accents. Everything after the first
// space is the search text, which prefills the list's simple search.

import { fold } from "./text.ts";

/** A function the command bar can open: a menu point the role may read. */
export interface CommandItem {
  /** The menu point id, e.g. "base.devicetype". */
  id: string;
  title: string;
  icon: string;
  /** The title of its menu area, e.g. "Base". */
  area: string;
}

export interface ParsedCommand {
  /** The first word: the function as typed. */
  name: string;
  /** Whether a space follows the name: the user has gone on to the search text. */
  hasSpace: boolean;
  /** The rest, trimmed: the search text. */
  search: string;
}

/** What Enter does with the input. */
export type Resolution<T extends CommandItem = CommandItem> =
  | { kind: "empty" }
  | { kind: "function"; item: T; search: string }
  | { kind: "unknown"; name: string }
  | { kind: "ambiguous"; name: string; candidates: T[] };

export function parseCommand(input: string): ParsedCommand {
  const text = input.trimStart();
  const m = /^(\S*)(\s+)?([\s\S]*)$/.exec(text);
  return { name: m?.[1] ?? "", hasSpace: m?.[2] !== undefined, search: (m?.[3] ?? "").trim() };
}

/** How well item matches the folded name: 0 exact … 4 somewhere inside; undefined: not at all. */
function score(item: CommandItem, name: string): number | undefined {
  const id = fold(item.id);
  const local = id.slice(id.indexOf(".") + 1);
  const title = fold(item.title);
  const compact = title.replace(/\s+/g, "");
  if (id === name || local === name || compact === name) return 0;
  if (id.startsWith(name)) return 1;
  if (local.startsWith(name)) return 2;
  if (compact.startsWith(name) || title.split(/\s+/).some((w) => w.startsWith(name))) return 3;
  if (id.includes(name) || compact.includes(name)) return 4;
  return undefined;
}

/**
 * The functions matching name, best first; of equally good ones the
 * shorter id first ("base.dev": base.device before base.devicetype), then
 * menu order. All, in menu order, for an empty name.
 */
export function suggest<T extends CommandItem>(items: readonly T[], name: string, limit = Infinity): T[] {
  const n = fold(name);
  if (n === "") return items.slice(0, limit);
  return items
    .map((item, i) => ({ item, i, s: score(item, n) }))
    .filter((x): x is { item: T; i: number; s: number } => x.s !== undefined)
    .sort((a, b) => a.s - b.s || a.item.id.length - b.item.id.length || a.i - b.i)
    .slice(0, limit)
    .map((x) => x.item);
}

/**
 * The function name stands for, if it is clear: the menu point with exactly
 * this id, else the only exact match (id after the dot, title), else the
 * only match at all.
 */
export function resolveName<T extends CommandItem>(items: readonly T[], name: string): Resolution<T> {
  const n = fold(name);
  if (n === "") return { kind: "empty" };
  const byId = items.find((i) => fold(i.id) === n);
  if (byId) return { kind: "function", item: byId, search: "" };
  const exact = items.filter((i) => score(i, n) === 0);
  if (exact.length === 1) return { kind: "function", item: exact[0]!, search: "" };
  if (exact.length > 1) return { kind: "ambiguous", name, candidates: exact };
  const all = suggest(items, name);
  if (all.length === 1) return { kind: "function", item: all[0]!, search: "" };
  if (all.length === 0) return { kind: "unknown", name };
  return { kind: "ambiguous", name, candidates: all };
}

/** What the input means: see resolveName; the search text goes with it. */
export function resolveCommand<T extends CommandItem>(items: readonly T[], input: string): Resolution<T> {
  const p = parseCommand(input);
  const r = resolveName(items, p.name);
  return r.kind === "function" ? { ...r, search: p.search } : r;
}

/**
 * The rest of item's id after the name typed so far, for the inline
 * completion: "icetype" for "base.dev" or "dev" and base.devicetype.
 * Undefined if neither the id nor the part after its dot starts with the
 * name (Tab then still completes the whole id).
 */
export function idCompletion(item: CommandItem, name: string): string | undefined {
  const n = fold(name);
  if (n === "") return undefined;
  if (fold(item.id).startsWith(n)) return item.id.slice(name.length);
  const local = item.id.slice(item.id.indexOf(".") + 1);
  if (!n.includes(".") && fold(local).startsWith(n)) return local.slice(name.length);
  return undefined;
}

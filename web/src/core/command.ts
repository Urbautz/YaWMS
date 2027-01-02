// The command bar's language (components/commandbar.ts), without the DOM:
//
//   <function> [<search text>] [-v <view>] [-f <filter>]
//   <function> -e <list function> <object> | [<object>; <object> …]
//   <function> -e set <field>=<value> … <object> | [<object>; …]
//
// The function is the first word: a menu point id ("base.devicetype"), the
// part after its dot ("devicetype"), or its title without spaces
// ("devicetypes"); ignoring case and accents. After it, in any order:
//   -v <view>    open the list with this saved view (its layout)
//   -f <filter>  … and with this saved filter
//   -e <name>    run this function of the list (RecordAction, e.g.
//                setPassword, or the standard function set) on the objects
//                named by the rest
// The rest is the search text, which prefills the list's simple search.
// With -e, it names the objects instead: an object by the values of the
// list's key fields, separated by commas ("SKU-1,BOX" where an SKU and a HU
// type name it), several objects in brackets, separated by semicolons
// ("[SKU-1,BOX;SKU-2,BOX]"). With set, the words field=value before them
// are the values to set ("maxQty=12", "name=\"Box 1\"").
// A part in double quotes keeps its spaces (\" and \\ inside: a quote and a
// backslash). Names of views, filters and list functions have no spaces
// (sys.view in the server).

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

/** The flags of a command: -v names a saved view, -f a saved filter, -e a function of the list to run. */
export type CommandFlag = "v" | "f" | "e";

/** The standard function of every list the role may change: it sets values of fields (-e set field=value). */
export const setFunction = "set";

/** A function of a list that the command bar can run (RecordAction), or a field it can set. */
export interface CommandAction {
  name: string;
  title: string;
}

/** A value set with -e set: the field as typed, and the value, without its quotes ("" for none). */
export interface Assignment {
  field: string;
  value: string;
}

/** A function of the list to run on objects (-e). */
export interface CommandRun {
  /** The function as typed ("" if none is named yet). */
  action: string;
  /** The objects, each the values of the list's key fields as typed (see parseObjects). */
  objects: string[][];
  /** With set: the values to set. */
  set?: Assignment[];
}

export interface ParsedCommand {
  /** The first word: the function as typed. */
  name: string;
  /** Whether a space follows the name: the user has gone on to the search text. */
  hasSpace: boolean;
  /** The rest without the flags, trimmed: the search text. */
  search: string;
  /** The saved view named with -v (the last one, if there are several). */
  view?: string;
  /** The saved filter named with -f. */
  filter?: string;
  /** The function of the list named with -e ("" for "-e " with no name yet); search is then empty. */
  exec?: string;
  /** With -e: the objects (the rest of the input, see parseObjects). */
  objects?: string[][];
  /** With -e set: the values to set, the words field=value. */
  set?: Assignment[];
  /**
   * A flag whose name is being typed at the end of the input ("-f " or
   * "-f op"), for the completion: the name typed so far.
   */
  pending?: { flag: CommandFlag; prefix: string };
  /**
   * With -e set, for the completion: a field being named at the end of the
   * input (field undefined: the name typed so far; "" after a space, before
   * any object), or its value being typed (the value so far).
   */
  assigning?: { field?: string; prefix: string };
}

/** What to open: a function with its search text and saved view and filter, or a function of its list to run. */
export interface CommandTarget {
  search: string;
  view?: string;
  filter?: string;
  run?: CommandRun;
}

/** What Enter does with the input. */
export type Resolution<T extends CommandItem = CommandItem> =
  | { kind: "empty" }
  | ({ kind: "function"; item: T } & CommandTarget)
  | { kind: "unknown"; name: string }
  | { kind: "ambiguous"; name: string; candidates: T[] };

const flagToken = /^-([vfe])$/;
const assignmentToken = /^([A-Za-z_][A-Za-z0-9_.]*)=([\s\S]*)$/;

/** The words of text: runs of characters other than spaces; a part in double quotes counts as one with its spaces (an unclosed one runs to the end). */
function tokenize(text: string): string[] {
  return text.match(/(?:"(?:[^"\\]|\\[\s\S]?)*"?|[^\s"])+/g) ?? [];
}

/** s without its double quotes, \" and \\ inside it as a quote and a backslash; s itself if it does not start with a quote. */
export function unquote(s: string): string {
  if (!s.startsWith('"')) return s;
  let out = "";
  for (let i = 1; i < s.length; i++) {
    const c = s[i]!;
    if (c === "\\" && i + 1 < s.length) out += s[++i];
    else if (c === '"') break;
    else out += c;
  }
  return out;
}

/** s in double quotes if it has to be (where it is empty or has a space, a quote, a backslash or a character of special), else as it is. */
function quoted(s: string, special: RegExp): string {
  return s === "" || /[\s"\\]/.test(s) || special.test(s) ? `"${s.replace(/[\\"]/g, "\\$&")}"` : s;
}

/** A value to set as the command bar writes it: in double quotes where it has to be (field="Box 1"). */
export function quoteValue(v: string): string {
  return quoted(v, /(?!)/);
}

export function parseCommand(input: string): ParsedCommand {
  const text = input.trimStart();
  const m = /^(\S*)(\s+)?([\s\S]*)$/.exec(text);
  const out: ParsedCommand = { name: m?.[1] ?? "", hasSpace: m?.[2] !== undefined, search: "" };
  const rest = m?.[3] ?? "";
  const tokens = tokenize(rest);
  if (!tokens.some((t) => flagToken.test(t))) {
    out.search = rest.trim();
    return out;
  }
  // A space after the last word, not one inside an unclosed quote: the next word starts.
  const endsWithSpace = /\s$/.test(rest) && !/\s$/.test(tokens.at(-1)!);
  const words: string[] = [];
  /** The last word of the input, if it is still being typed. */
  let typing: string | undefined;
  for (let i = 0; i < tokens.length; i++) {
    const flag = flagToken.exec(tokens[i]!)?.[1] as CommandFlag | undefined;
    if (!flag) {
      words.push(tokens[i]!);
      if (i === tokens.length - 1 && !endsWithSpace) typing = tokens[i];
      continue;
    }
    const value = tokens[i + 1];
    if (value === undefined) {
      // "-f " at the end: the name comes next.
      if (endsWithSpace) {
        out.pending = { flag, prefix: "" };
        if (flag === "e") out.exec = "";
      } else words.push(tokens[i]!); // "-f" still being typed: may become a word
      break;
    }
    if (flag === "v") out.view = value;
    else if (flag === "f") out.filter = value;
    else out.exec = value;
    i++;
    if (i === tokens.length - 1 && !endsWithSpace) out.pending = { flag, prefix: value };
  }
  if (out.exec === undefined) {
    out.search = words.join(" ");
    return out;
  }
  let objects = words;
  if (fold(out.exec) === setFunction && out.pending?.flag !== "e") {
    const set: Assignment[] = [];
    objects = [];
    for (const w of words) {
      const a = assignmentToken.exec(w);
      if (a) set.push({ field: a[1]!, value: unquote(a[2]!) });
      else objects.push(w);
    }
    out.set = set;
    const a = typing !== undefined ? assignmentToken.exec(typing) : null;
    if (out.pending) {
      // A view or filter is being named.
    } else if (a) out.assigning = { field: a[1]!, prefix: unquote(a[2]!) };
    // A name at the end, before any object: maybe a field.
    else if (typing !== undefined && objects.length === 1 && /^[A-Za-z_][A-Za-z0-9_.]*$/.test(typing)) out.assigning = { prefix: typing };
    else if (endsWithSpace && objects.length === 0) out.assigning = { prefix: "" };
  }
  out.objects = parseObjects(objects.join(" "));
  return out;
}

/**
 * The objects of a command with -e: the values of their key fields,
 * separated by commas, the objects by semicolons; in brackets or not (the
 * closing bracket may be missing): "[SKU-1,BOX; SKU-2,BOX]" gives
 * [SKU-1, BOX] and [SKU-2, BOX]. A value in double quotes may hold commas
 * and semicolons. Values are trimmed, empty ones left out; each object once.
 */
export function parseObjects(text: string): string[][] {
  let t = text.trim();
  if (t.startsWith("[")) {
    t = t.slice(1);
    if (t.endsWith("]")) t = t.slice(0, -1);
  }
  const objects: string[][] = [];
  const seen = new Set<string>();
  let parts: string[] = [];
  let cur = "";
  let isQuoted = false;
  let inQuote = false;
  const endPart = (): void => {
    const p = isQuoted ? cur : cur.trim();
    if (p !== "") parts.push(p);
    cur = "";
    isQuoted = false;
  };
  const endObject = (): void => {
    endPart();
    const key = JSON.stringify(parts);
    if (parts.length > 0 && !seen.has(key)) {
      seen.add(key);
      objects.push(parts);
    }
    parts = [];
  };
  for (let i = 0; i < t.length; i++) {
    const c = t[i]!;
    if (inQuote) {
      if (c === "\\" && i + 1 < t.length) cur += t[++i];
      else if (c === '"') inQuote = false;
      else cur += c;
    } else if (c === '"') {
      inQuote = true;
      if (!isQuoted) {
        cur = "";
        isQuoted = true;
      }
    } else if (c === ",") endPart();
    else if (c === ";") endObject();
    else if (!(isQuoted && /\s/.test(c))) cur += c;
  }
  endObject();
  return objects;
}

/** The text of objects, as parseObjects reads it: "ANNA", "SKU-1,BOX", "[A;B]". */
export function formatObjects(objects: readonly (readonly string[])[]): string {
  const text = objects.map((o) => o.map((p) => quoted(p, /[,;[\]]/)).join(",")).join(";");
  return objects.length > 1 ? `[${text}]` : text;
}

/**
 * The command for a target: "<id> [<search>] [-v <view>] [-f <filter>]
 * [-e <function> [<field>=<value> …] <objects>]", e.g. for the command
 * history; parseCommand reads it back.
 */
export function formatCommand(
  id: string,
  target: {
    search?: string | undefined;
    view?: string | undefined;
    filter?: string | undefined;
    exec?: string | undefined;
    set?: readonly Assignment[] | undefined;
    objects?: readonly (readonly string[])[] | undefined;
  },
): string {
  const run = target.exec
    ? [`-e ${target.exec}`, ...(target.set ?? []).map((a) => `${a.field}=${quoteValue(a.value)}`), formatObjects(target.objects ?? [])]
    : [];
  return [id, target.exec ? "" : target.search?.trim() || "", target.view ? `-v ${target.view}` : "", target.filter ? `-f ${target.filter}` : "", ...run]
    .filter((p) => p !== "")
    .join(" ");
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

/** What the input means: see resolveName; the search text, view and filter go with it. */
export function resolveCommand<T extends CommandItem>(items: readonly T[], input: string): Resolution<T> {
  const p = parseCommand(input);
  const r = resolveName(items, p.name);
  if (r.kind !== "function") return r;
  return {
    kind: "function",
    item: r.item,
    search: p.search,
    ...(p.view ? { view: p.view } : {}),
    ...(p.filter ? { filter: p.filter } : {}),
    ...(p.exec !== undefined ? { run: { action: p.exec, objects: p.objects ?? [], ...(p.set ? { set: p.set } : {}) } } : {}),
  };
}

/** How well a function of a list matches the folded name: 0 exact … 3 somewhere inside; undefined: not at all. */
function actionScore(a: CommandAction, name: string): number | undefined {
  const n = fold(a.name);
  const title = fold(a.title);
  const compact = title.replace(/\s+/g, "");
  if (n === name || compact === name) return 0;
  if (n.startsWith(name)) return 1;
  if (compact.startsWith(name) || title.split(/\s+/).some((w) => w.startsWith(name))) return 2;
  if (n.includes(name) || compact.includes(name)) return 3;
  return undefined;
}

/** The functions of a list matching name (its name or title), best first, else in the list's order; all for an empty name. */
export function suggestActions<T extends CommandAction>(actions: readonly T[], name: string, limit = Infinity): T[] {
  const n = fold(name);
  if (n === "") return actions.slice(0, limit);
  return actions
    .map((a, i) => ({ a, i, s: actionScore(a, n) }))
    .filter((x): x is { a: T; i: number; s: number } => x.s !== undefined)
    .sort((x, y) => x.s - y.s || x.i - y.i)
    .slice(0, limit)
    .map((x) => x.a);
}

/** The function of a list name stands for, if it is clear: the one with this name, else the only exact match (its title without spaces), else the only match at all. */
export function resolveAction<T extends CommandAction>(
  actions: readonly T[],
  name: string,
): { kind: "empty" } | { kind: "action"; action: T } | { kind: "unknown" } | { kind: "ambiguous"; candidates: T[] } {
  const n = fold(name);
  if (n === "") return { kind: "empty" };
  const byName = actions.find((a) => fold(a.name) === n);
  if (byName) return { kind: "action", action: byName };
  const exact = actions.filter((a) => actionScore(a, n) === 0);
  if (exact.length === 1) return { kind: "action", action: exact[0]! };
  if (exact.length > 1) return { kind: "ambiguous", candidates: exact };
  const all = suggestActions(actions, name);
  if (all.length === 1) return { kind: "action", action: all[0]! };
  if (all.length === 0) return { kind: "unknown" };
  return { kind: "ambiguous", candidates: all };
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

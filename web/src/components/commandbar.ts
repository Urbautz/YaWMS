// The command bar in the main menu (the "menu" partial in
// public/partials.html): opens a function directly, optionally with a
// search text that prefills its list's simple search, and a saved view and
// filter (core/command.ts has the language):
//
//   base.devicetype                       opens Device types
//   base.devicetype scanner               opens it and searches for "scanner"
//   base.device -v compact -f open        with the saved view "compact" and
//                                         the saved filter "open" (any order)
//   base.user -e setPassword ANNA         runs the list's function "Set
//                                         password" on the user ANNA
//   mas.itemhut -e recalculate [A,BOX;B,BOX]
//                                         … one for several records on all
//                                         of them, each named by its key
//                                         fields (SKU, HU type)
//   mas.itemhut -e set maxQty=12 A,BOX    the standard function set: sets
//                                         fields (setvalue.ts)
//
// Ctrl+E or a click puts the focus into it. Before anything is typed, the
// list below shows the latest commands (the history, core/history.ts), the
// latest objects of the scratchpad and some favorites. While the function
// is typed, the list suggests the recent commands that start with it, then
// the matching functions; after -v or -f, the saved views or filters of the function's
// list; after -e, the functions of its list (its actions, those the role may
// run, and set where the role may change records); after set, the fields it
// may set, and the values of a choice or yes/no field. The rest of the first
// suggestion (a function's id, a name, a recent command), then the options,
// are shown in light grey after the text (the "ghost").
//
// Keys (WAI-ARIA combobox with inline and list autocomplete):
//   ArrowDown/ArrowUp  move through the suggestions (and open the list)
//   Tab                takes the highlighted function into the input, with
//                      a space for the search text; a view, filter or list
//                      function name, or a field or value to set, in place
//                      of the one being typed; a recent command as it is;
//                      otherwise moves on
//   Enter              runs the input, or the suggestion picked with the
//                      arrow keys; a command that is not clear is reported
//                      in the message bar, and the input stays
//   Shift+Delete       removes the highlighted recent command
//   Escape             closes the list, then clears the input, then leaves
//
// Every command that opens a function goes into the history, as the
// function's id with its search text, view and filter; one that runs a
// function of the list with the function, the values it sets and the
// objects, once it has been checked.
//
// Before a function of the list runs, the command bar checks the command:
// the function must be one of the list's; each object must give a value for
// each key field of the list (where the key is one field, commas separate
// objects too), and name one record (looked up in the company chosen); a
// function for one record runs on one object only; set needs fields it may
// change, with values of their type. Otherwise it is reported in the message
// bar, and the input stays.
//
// What it opens shows in the shown tab if that is a new tab page, else in
// a new tab (tabs.ts).

import {
  type Assignment,
  type CommandItem,
  type CommandRun,
  type CommandTarget,
  formatObjects,
  idCompletion,
  parseCommand,
  quoteValue,
  resolveAction,
  resolveCommand,
  setFunction,
  suggest,
  suggestActions,
} from "../core/command.ts";
import { byId } from "../core/dom.ts";
import { getFavorites } from "../core/favorites.ts";
import { commandText, getHistory, type HistoryCommand, recordCommand, removeCommand } from "../core/history.ts";
import type { Menu, MenuItem } from "../core/menu.ts";
import { getScratchpad, type ScratchpadEntry } from "../core/scratchpad.ts";
import { chosenCompany } from "../core/session.ts";
import { fold } from "../core/text.ts";
import { cachedViews, loadViews } from "../core/views.ts";
import { type SavedView, savedOf } from "../core/viewstate.ts";
import { formatCount } from "../grid/format.ts";
import type { FieldDef, ListMeta, RecordAction } from "../grid/types.ts";
import { collectionsItem } from "./collections.ts";
import { findObjects, keyFieldsOf, type ListRun, loadListMeta, reportListError } from "./listview.ts";
import { loadMenu } from "./menuload.ts";
import { messageBar } from "./messagebar.ts";
import { icon, text } from "./newtab.ts";
import { describeSet, parseSetValue, setAction, settableFields, type SetValue, valueHint } from "./setvalue.ts";

/** All user-visible strings of the command bar, ready for the i18n catalog. */
const strings = {
  recent: "Recent",
  scratchpad: "Scratchpad",
  favorites: "Favorites",
  functions: "Functions",
  views: "Views",
  filters: "Filters",
  shared: "shared",
  mine: "mine",
  open: "Open",
  search: (what: string) => `Search “${what}”`,
  searchHint: "search",
  searchIn: (fields: string[]) => `search ${fields.join(", ")}`,
  flagsHint: "-v view · -f filter",
  flagsHintRun: "-v view · -f filter · -e function",
  listFunctions: (list: string) => `Functions of ${list}`,
  fieldsOf: (list: string) => `Fields of ${list}`,
  valuesOf: (field: string) => `Values of ${field}`,
  objectsHint: (key: string) => `${key} · [${key}; ${key}]`,
  assignHint: "field=value",
  runOn: (objects: string[]) => `Run on ${named(objects, "; ")}`,
  tip: "Type a function, then a space and a search text, e.g. base.device scanner; -v name and -f name open a saved view and filter; -e name code runs a function of the list on an object, -e set field=value code sets a field. Tab completes, Enter opens.",
  noMatches: "No function matches. Try part of its name or id, e.g. device.",
  noSaved: (kind: "v" | "f") => (kind === "v" ? "The list has no saved views yet: save one with its Views button." : "The list has no saved filters yet: save one with the arrow next to Filter."),
  loading: "Loading the menu …",
  loadingSaved: "Loading the saved views …",
  loadingFunctions: "Loading the functions …",
  noActions: (list: string) => `${list} has no functions your role may run.`,
  noActionMatches: (list: string) => `No function of ${list} matches.`,
  nameAction: (list: string, names: string[]) => `Name the function of ${list} to run after -e: ${named(names)}.`,
  unknownAction: (name: string, list: string, names: string[]) => `${list} has no function “${name}”. Its functions: ${named(names)}.`,
  ambiguousAction: (name: string, names: string[]) => `“${name}” could be ${named(names)}. Type more, or press Tab to complete.`,
  noObjects: (action: string, key: string) => `${action}: name the object after the function (${key}), or several in brackets: [${key}; ${key}].`,
  keyParts: (list: string, key: string, object: string) =>
    `“${object}”: an object of ${list} is named by ${key}, separated by commas; several objects by semicolons: [${key}; ${key}].`,
  oneOnly: (action: string) => `${action} runs on one object at a time.`,
  tooMany: (max: number) => `At most ${formatCount(max)} objects at a time.`,
  notFound: (list: string, objects: string[], company: string) =>
    `${list} has no ${objects.length === 1 ? "object" : "objects"} ${named(objects.map((c) => `“${c}”`), "; ")}${company ? ` in company ${company}` : ""}.`,
  notUnique: (object: string, n: number, list: string, anyCompany: boolean) =>
    `“${object}” names ${formatCount(n)} records of ${list}${anyCompany ? "; choose a company in the menu bar" : ""}.`,
  nameField: (list: string, names: string[]) => `Set what? Name the fields of ${list} before the objects, e.g. ${names[0] ?? "field"}=value: ${named(names)}.`,
  unknownField: (name: string, list: string, names: string[]) => `${list} has no field “${name}” to set. Its fields: ${named(names)}.`,
  notSettable: (field: string) => `${field} cannot be set here.`,
  ambiguousField: (name: string, names: string[]) => `“${name}” could be ${named(names)}. Type more, or press Tab to complete.`,
  unknown: (name: string) => `There is no function “${name}”. Try part of its name or id, e.g. device.`,
  ambiguous: (name: string, ids: string[], more: number) =>
    `“${name}” could be ${ids.join(", ")}${more > 0 ? ` and ${more} more` : ""}. Type more, or press Tab to complete.`,
} as const;

/** How many candidates an ambiguous command names in the message bar. */
const maxNamed = 4;

/** The first of names, and how many more there are: "A, B, C and 2 more". */
function named(names: string[], sep = ", "): string {
  const shown = names.slice(0, maxNamed).join(sep);
  return names.length > maxNamed ? `${shown} and ${names.length - maxNamed} more` : shown;
}

/** How many objects of the scratchpad, favorites and suggestions the list shows. */
const examples = 5;
const maxSuggestions = 8;
/** Recent commands shown: before anything is typed, and matching the input. */
const maxRecent = 5;
const maxRecentMatches = 3;

/** What the command bar asks of the page. */
export interface CommandHost {
  /** Opens a function, with search prefilled if it is not empty, and the saved view and filter named; with run, its list runs that action. */
  openFunction(item: MenuItem, target: CommandTarget, run?: ListRun): void;
  /** Opens an object of the scratchpad. */
  openObject(entry: ScratchpadEntry): void;
}

interface Fn extends CommandItem {
  item: MenuItem;
}

/**
 * A line of the list: a function, an object of the scratchpad, a recent
 * command, a saved view or filter of the function being typed, a function
 * of its list (after -e: while its name is typed, or with the objects to run
 * it on), or a field to set or a value for it (after -e set).
 */
type Option =
  | { kind: "function"; fn: Fn; search?: string }
  | { kind: "object"; entry: ScratchpadEntry }
  | { kind: "history"; entry: HistoryCommand; command: string }
  | { kind: "saved"; fn: Fn; saved: SavedView }
  | { kind: "action"; fn: Fn; action: RecordAction; objects?: string[][] }
  | { kind: "field"; fn: Fn; field: FieldDef }
  | { kind: "value"; fn: Fn; field: FieldDef; value: string; title: string };

/** Wires up the command bar of the current page. Call once. */
export function initCommandBar(host: CommandHost): void {
  const input = byId("command", HTMLInputElement);
  const list = byId("command-list", HTMLUListElement);
  const ghostTyped = byId("command-typed", HTMLElement);
  const ghostHint = byId("command-hint", HTMLElement);
  const ghost = ghostHint.parentElement!;

  let fns: Fn[] | undefined;
  let loading: Promise<void> | undefined;
  let options: Option[] = [];
  let active = -1;
  /** The highlighted option was chosen with the arrow keys, so Enter runs it. */
  let picked = false;
  /** The description of each function's list, by menu point id; null: not a list. */
  const metas = new Map<string, ListMeta | null>();
  /** Descriptions being loaded. */
  const metaLoads = new Map<string, Promise<ListMeta | undefined>>();
  /** A function of a list is being checked before it runs (its objects looked up). */
  let checking = false;
  /** Lists whose saved views were asked for (cachedViews has them once loaded). */
  const askedViews = new Set<string>();

  const isOpen = (): boolean => !list.hidden;

  /** The functions of the session's role, loaded on first use. */
  const loadFns = (): void => {
    if (fns || loading) return;
    loading = loadMenu().then(
      (menu: Menu) => {
        fns = menu.areas.flatMap((a) => a.items.map((item) => ({ id: item.id, title: item.title, icon: item.icon, area: a.title, item })));
        loading = undefined;
        if (isOpen()) update();
      },
      () => {
        loading = undefined; // reported by loadMenu; tried again on the next focus
      },
    );
  };

  /** The description of fn's list; undefined if it has no list. Throws DataError. */
  const listMeta = (fn: Fn): Promise<ListMeta | undefined> => {
    if (metas.has(fn.id)) return Promise.resolve(metas.get(fn.id) ?? undefined);
    let load = metaLoads.get(fn.id);
    if (!load) {
      load = loadListMeta(fn.id).then(
        (meta) => {
          metaLoads.delete(fn.id);
          metas.set(fn.id, meta ?? null);
          // A function of the list is being typed: offer it now.
          if (isOpen() && parseCommand(input.value).exec !== undefined) update();
          else if (document.activeElement === input) renderGhost();
          return meta;
        },
        (err: unknown) => {
          metaLoads.delete(fn.id); // ask again next time
          throw err;
        },
      );
      metaLoads.set(fn.id, load);
    }
    return load;
  };

  /** fn's list description if loaded (asked for on first use); null: not a list. */
  const cachedMeta = (fn: Fn): ListMeta | null | undefined => {
    if (!metas.has(fn.id)) listMeta(fn).catch(() => undefined);
    return metas.get(fn.id);
  };

  /** The search hint for fn: its search fields once known, nothing if it has no list. */
  const searchHint = (fn: Fn): string => {
    const meta = cachedMeta(fn);
    if (meta === null) return "";
    const fields = meta?.search.map((n) => meta.fields.find((f) => f.name === n)?.title ?? n);
    const search = fields && fields.length > 0 ? strings.searchIn(fields) : strings.searchHint;
    return `${search} · ${meta && functionsOf(fn, meta).length > 0 ? strings.flagsHintRun : strings.flagsHint}`;
  };

  /** The fields of fn's list that set may change: none for Collections, which saves its records elsewhere. */
  const settableOf = (fn: Fn, meta: ListMeta): FieldDef[] => (fn.id === collectionsItem ? [] : settableFields(meta));

  /** The functions of the list meta of fn: its actions, then set if there are fields it may set. */
  const functionsOf = (fn: Fn, meta: ListMeta): RecordAction[] => [...(meta.actions ?? []), ...(settableOf(fn, meta).length > 0 ? [setAction] : [])];

  /** The functions of fn's list, undefined until its description is loaded. */
  const actionsOf = (fn: Fn): RecordAction[] | undefined => {
    const meta = cachedMeta(fn);
    return meta === undefined ? undefined : meta ? functionsOf(fn, meta) : [];
  };

  /** The function of fn's list that name stands for, if it is clear and the list is loaded. */
  const actionFor = (fn: Fn, name: string): RecordAction | undefined => {
    const r = resolveAction(actionsOf(fn) ?? [], name);
    return r.kind === "action" ? r.action : undefined;
  };

  /** The key fields of fn's list by their titles, as an object is typed: "SKU,HU type". */
  const keyText = (fn: Fn): string => {
    const meta = cachedMeta(fn);
    return meta ? keyFieldsOf(meta).map((k) => meta.fields.find((f) => f.name === k)?.title ?? k).join(",") : "";
  };

  /** The hint for what comes after the function a of fn's list: for set its fields (while none is named), else the objects. */
  const nextHint = (fn: Fn, a: RecordAction, set: readonly Assignment[] = []): string => {
    if (a.name === setFunction && set.length === 0) return strings.assignHint;
    const key = keyText(fn);
    return a.multi ? strings.objectsHint(key) : key;
  };

  /**
   * The hint while the value of the field named is typed (prefix so far)
   * after "-e set" of the function name: what to type, before anything is;
   * the unit after a number typed without one ("12" → " kg").
   */
  const valueTypingHint = (name: string, fieldName: string, prefix: string): string => {
    const fn = resolvedFn(name);
    const meta = fn && cachedMeta(fn);
    if (!fn || !meta) return "";
    const r = resolveAction(settableOf(fn, meta), fieldName);
    if (r.kind !== "action") return "";
    const what = valueHint(r.action);
    if (prefix === "") return what;
    const numeric = (r.action.type === "number" || r.action.type === "int") && /\d$/.test(prefix);
    return numeric && what ? ` ${what}` : "";
  };

  /** A value to offer for field f: the choices that can be set, yes and no. */
  const valuesOf = (f: FieldDef): { value: string; title: string }[] => {
    if (f.type === "bool") return [{ value: "yes", title: "Yes" }, { value: "no", title: "No" }];
    if (f.type === "choice") return (f.options ?? []).filter((o) => !o.inactive).map((o) => ({ value: o.value, title: o.title }));
    return [];
  };

  /** The saved views of fn's list, undefined until loaded (asked for on first use). */
  const savedViews = (fn: Fn): SavedView[] | undefined => {
    const have = cachedViews(fn.id);
    if (have) return have.views;
    if (!askedViews.has(fn.id)) {
      askedViews.add(fn.id);
      loadViews(fn.id).then(
        () => {
          if (isOpen()) update();
        },
        () => askedViews.delete(fn.id), // no list, or no access: nothing to offer
      );
    }
    return undefined;
  };

  /** The function the input names, if it is clear. */
  const resolvedFn = (value: string): Fn | undefined => {
    if (!fns) return undefined;
    const r = resolveCommand(fns, value);
    return r.kind === "function" ? r.item : undefined;
  };

  /** Recent commands that start with the typed value (all for an empty one), but not the value itself. */
  const recentFor = (value: string, limit: number): Option[] => {
    const v = fold(value.trim());
    return getHistory()
      .map((entry): Option & { kind: "history" } => ({ kind: "history", entry, command: commandText(entry) }))
      .filter((o) => fold(o.command).startsWith(v) && o.command !== value.trim())
      .slice(0, limit);
  };

  const optionsFor = (value: string): Option[] => {
    if (!fns) return [];
    const p = parseCommand(value);
    if (p.name === "") {
      const recent = recentFor("", maxRecent);
      const objects = getScratchpad()
        .slice(0, examples)
        .map((entry): Option => ({ kind: "object", entry }));
      const favorites = getFavorites()
        .map((id) => fns!.find((f) => f.id === id))
        .filter((f): f is Fn => f !== undefined)
        .slice(0, examples)
        .map((fn): Option => ({ kind: "function", fn }));
      return [...recent, ...objects, ...favorites];
    }
    if (p.pending?.flag === "e") {
      // A function of the list is being named: the list's functions.
      const fn = resolvedFn(p.name);
      const actions = fn && actionsOf(fn);
      if (!fn || !actions) return [];
      return suggestActions(actions, p.pending.prefix, maxSuggestions).map((action): Option => ({ kind: "action", fn, action }));
    }
    if (p.pending) {
      // A view or filter name is being typed: the list's saved ones.
      const fn = resolvedFn(p.name);
      const views = fn && savedViews(fn);
      if (fn && views) {
        const kind = p.pending.flag === "v" ? "view" : "filter";
        const prefix = fold(p.pending.prefix);
        const all = savedOf(views, kind);
        const matching = [...all.filter((v) => fold(v.name).startsWith(prefix)), ...all.filter((v) => !fold(v.name).startsWith(prefix) && fold(v.name).includes(prefix))];
        return matching.slice(0, maxSuggestions).map((saved): Option => ({ kind: "saved", fn, saved }));
      }
      return [];
    }
    if (p.exec !== undefined && p.assigning) {
      // set: a field being named, or its value being typed.
      const fn = resolvedFn(p.name);
      const meta = fn && cachedMeta(fn);
      const fields = fn && meta ? settableOf(fn, meta) : [];
      const prefix = p.assigning.prefix;
      if (fn && p.assigning.field === undefined) {
        const used = new Set((p.set ?? []).map((a) => fold(a.field)));
        const matching = suggestActions(
          fields.filter((f) => !used.has(fold(f.name))),
          prefix,
          maxSuggestions,
        );
        if (matching.length > 0) return matching.map((field): Option => ({ kind: "field", fn, field }));
      } else if (fn) {
        const r = resolveAction(fields, p.assigning.field ?? "");
        const field = r.kind === "action" ? r.action : undefined;
        const values = field ? suggestActions(valuesOf(field).map((v) => ({ ...v, name: v.value })), prefix, maxSuggestions) : [];
        if (field && values.length > 0) return values.map((v): Option => ({ kind: "value", fn, field, value: v.value, title: v.title }));
      }
      // Else: an object, or a value of no choice; on below.
    }
    if (p.exec !== undefined) {
      // A function of the list with its objects: what Enter runs.
      const r = resolveCommand(fns, value);
      const a = r.kind === "function" ? actionFor(r.item, p.exec) : undefined;
      if (r.kind !== "function" || !a) return recentFor(value, maxRecentMatches);
      return [...recentFor(value, maxRecentMatches), { kind: "action", fn: r.item, action: a, objects: p.objects ?? [] }];
    }
    const recent = recentFor(value, maxRecentMatches);
    if (p.hasSpace) {
      const r = resolveCommand(fns, value);
      if (r.kind === "function") return [...recent, { kind: "function", fn: r.item, search: r.search }];
    }
    return [...recent, ...suggest(fns, p.name, maxSuggestions).map((fn): Option => ({ kind: "function", fn }))];
  };

  /** Rebuilds the list for the input, the first suggestion highlighted while typing. */
  const update = (): void => {
    options = optionsFor(input.value);
    active = input.value.trim() !== "" && options.length > 0 ? 0 : -1;
    picked = false;
    render();
  };

  /** The heading above an option: what kind of line it is. */
  const headingOf = (o: Option, empty: boolean): string => {
    switch (o.kind) {
      case "history":
        return strings.recent;
      case "object":
        return strings.scratchpad;
      case "saved":
        return o.saved.kind === "view" ? strings.views : strings.filters;
      case "action":
        return strings.listFunctions(o.fn.title);
      case "field":
        return strings.fieldsOf(o.fn.title);
      case "value":
        return strings.valuesOf(o.field.title);
      case "function":
        return empty ? strings.favorites : strings.functions;
    }
  };

  const render = (): void => {
    list.replaceChildren();
    const p = parseCommand(input.value);
    const empty = p.name === "";
    const heading = (label: string): void => {
      const li = document.createElement("li");
      li.className = "cmd-heading";
      li.setAttribute("role", "presentation");
      li.textContent = label;
      list.append(li);
    };
    if (!fns) {
      list.append(note(strings.loading));
    } else if ((p.pending?.flag === "e" || (p.exec !== undefined && !p.pending)) && options.length === 0) {
      const fn = resolvedFn(p.name);
      const actions = fn && actionsOf(fn);
      if (fn && !actions && metaLoads.has(fn.id)) list.append(note(strings.loadingFunctions));
      else if (fn && actions?.length === 0) list.append(note(strings.noActions(fn.title)));
      else if (fn && actions) list.append(note(strings.noActionMatches(fn.title)));
      else list.append(note(strings.noMatches));
    } else if (p.pending && options.length === 0) {
      const fn = resolvedFn(p.name);
      if (fn && !cachedViews(fn.id) && askedViews.has(fn.id)) list.append(note(strings.loadingSaved));
      else if (fn && cachedViews(fn.id)) list.append(note(strings.noSaved(p.pending.flag === "v" ? "v" : "f")));
      else list.append(note(strings.noMatches));
    } else if (!empty && options.length === 0) {
      list.append(note(strings.noMatches));
    }
    let last = "";
    options.forEach((o, i) => {
      const h = headingOf(o, empty);
      if (h !== last) heading(h);
      last = h;
      list.append(optionElement(o, i));
    });
    if (fns && empty) list.append(note(strings.tip));
    highlight();
    renderGhost();
  };

  const optionElement = (o: Option, i: number): HTMLLIElement => {
    const li = document.createElement("li");
    li.id = `command-option-${i}`;
    li.dataset.index = String(i);
    li.className = "cmd-option";
    li.setAttribute("role", "option");
    switch (o.kind) {
      case "object": {
        const e = o.entry;
        li.append(icon(e.listIcon || "description", "icon-sm cmd-icon"), text("cmd-code", e.code || e.id));
        if (e.name) li.append(text("cmd-title", e.name));
        li.append(text("cmd-meta", e.listTitle));
        break;
      }
      case "history": {
        const fn = resolvedFn(o.command);
        li.append(icon("history", "icon-sm cmd-icon"), text("cmd-code cmd-command", o.command));
        if (fn) li.append(text("cmd-meta", fn.title));
        break;
      }
      case "saved": {
        const v = o.saved;
        li.append(icon(v.kind === "view" ? "view_quilt" : "bookmarks", "icon-sm cmd-icon"), text("cmd-code", v.name));
        li.append(text("cmd-meta", `${o.fn.title} · ${v.shared ? strings.shared : strings.mine}`));
        break;
      }
      case "action": {
        const a = o.action;
        li.append(icon(a.icon || "handyman", "icon-sm cmd-icon"), text("cmd-code", a.name), text("cmd-title", a.title));
        if (o.objects && o.objects.length > 0) li.append(text("cmd-meta cmd-action", strings.runOn(o.objects.map((x) => formatObjects([x])))));
        break;
      }
      case "field": {
        li.append(icon("edit_note", "icon-sm cmd-icon"), text("cmd-code", o.field.name), text("cmd-title", o.field.title));
        // The unit it is typed in (from the settings), the date format …
        const hint = valueHint(o.field);
        if (hint) li.append(text("cmd-meta", hint));
        break;
      }
      case "value":
        li.append(icon("label", "icon-sm cmd-icon"), text("cmd-code", o.value), text("cmd-title", o.title));
        break;
      case "function": {
        li.append(icon(o.fn.icon, "icon-sm cmd-icon"), text("cmd-code", o.fn.id), text("cmd-title", o.fn.title));
        const meta = o.search === undefined ? o.fn.area : o.search === "" ? strings.open : strings.search(o.search);
        li.append(text(o.search ? "cmd-meta cmd-action" : "cmd-meta", meta));
        break;
      }
    }
    return li;
  };

  const note = (content: string): HTMLLIElement => {
    const li = document.createElement("li");
    li.className = "cmd-note";
    li.setAttribute("role", "presentation");
    li.textContent = content;
    return li;
  };

  const highlight = (): void => {
    for (const li of list.querySelectorAll<HTMLElement>(".cmd-option")) {
      li.classList.toggle("active", Number(li.dataset.index) === active);
      li.setAttribute("aria-selected", String(Number(li.dataset.index) === active));
    }
    const el = active >= 0 ? list.querySelector(`#command-option-${active}`) : null;
    if (el) {
      input.setAttribute("aria-activedescendant", el.id);
      el.scrollIntoView({ block: "nearest" });
    } else {
      input.removeAttribute("aria-activedescendant");
    }
  };

  /** The input with the name being typed after -v or -f replaced by name, and a space. */
  const withName = (value: string, prefix: string, name: string): string => `${value.slice(0, value.length - prefix.length)}${name} `;

  /**
   * The light grey text after the input: the rest of the highlighted
   * function's id while its name is typed, then the options; the rest of a
   * view or filter name; the rest of a recent command. Only while the caret
   * is at the end and the text fits.
   */
  const renderGhost = (): void => {
    const value = input.value;
    let hint = "";
    const atEnd = input.selectionStart === value.length && input.selectionEnd === value.length;
    if (fns && value.trim() !== "" && atEnd && document.activeElement === input) {
      const p = parseCommand(value);
      const o = options[active];
      if (o?.kind === "history") {
        if (fold(o.command).startsWith(fold(value))) hint = o.command.slice(value.length);
      } else if (o?.kind === "saved" && p.pending) {
        if (fold(o.saved.name).startsWith(fold(p.pending.prefix))) hint = o.saved.name.slice(p.pending.prefix.length);
      } else if (o?.kind === "action" && p.pending) {
        if (fold(o.action.name).startsWith(fold(p.pending.prefix))) hint = `${o.action.name.slice(p.pending.prefix.length)} ${nextHint(o.fn, o.action)}`;
      } else if (p.assigning?.field !== undefined && o?.kind !== "value") {
        // A value being typed: its unit or format.
        hint = valueTypingHint(p.name, p.assigning.field, p.assigning.prefix);
      } else if (o?.kind === "action") {
        // After "-e name ": what comes next.
        if (o.objects?.length === 0) hint = nextHint(o.fn, o.action, p.set);
      } else if (o?.kind === "field" && p.assigning) {
        if (fold(o.field.name).startsWith(fold(p.assigning.prefix))) hint = `${o.field.name.slice(p.assigning.prefix.length)}=`;
      } else if (o?.kind === "value" && p.assigning) {
        if (fold(o.value).startsWith(fold(p.assigning.prefix)) && !/"$/.test(value)) hint = o.value.slice(p.assigning.prefix.length);
      } else if (!p.hasSpace && o?.kind === "function") {
        const rest = idCompletion(o.fn, p.name);
        const resolved = resolveCommand(fns, p.name);
        const exact = resolved.kind === "function" && resolved.item === o.fn;
        if (rest !== undefined || exact) {
          const search = searchHint(o.fn);
          hint = (rest ?? "") + (search ? ` ${search}` : "");
        }
      } else if (p.hasSpace && p.search === "" && !p.view && !p.filter && o?.kind === "function") {
        hint = searchHint(o.fn);
      }
    }
    ghostTyped.textContent = value;
    ghostHint.textContent = hint;
    ghost.hidden = hint === "" || input.scrollWidth > input.clientWidth;
  };

  const open = (): void => {
    loadFns();
    update();
    list.hidden = false;
    input.setAttribute("aria-expanded", "true");
  };

  const close = (): void => {
    list.hidden = true;
    active = -1;
    input.setAttribute("aria-expanded", "false");
    input.removeAttribute("aria-activedescendant");
    renderGhost();
  };

  /** Opens fn with target, and remembers the command. */
  const openFn = (fn: Fn, target: CommandTarget): void => {
    input.value = "";
    close();
    recordCommand({ fn: fn.id, search: target.search, ...(target.view ? { view: target.view } : {}), ...(target.filter ? { filter: target.filter } : {}) });
    host.openFunction(fn.item, target);
  };

  /** Runs a command typed or taken from the history; one that is not clear is reported, and the input keeps it. */
  const runText = (value: string): void => {
    if (!fns) {
      loadFns();
      return messageBar.info(strings.loading);
    }
    const r = resolveCommand(fns, value);
    if (r.kind === "function" && r.run) return void runAction(r.item, r.run, { search: "", ...(r.view ? { view: r.view } : {}), ...(r.filter ? { filter: r.filter } : {}) });
    if (r.kind === "function") return openFn(r.item, { search: r.search, ...(r.view ? { view: r.view } : {}), ...(r.filter ? { filter: r.filter } : {}) });
    if (r.kind === "unknown") return messageBar.error(strings.unknown(r.name));
    if (r.kind === "ambiguous") {
      const named = r.candidates.slice(0, maxNamed).map((c) => c.id);
      messageBar.info(strings.ambiguous(r.name, named, r.candidates.length - named.length));
      if (!isOpen()) open();
    }
  };

  /**
   * Runs the function run.action of fn's list on the objects run.objects
   * (with run.set for set), after checking them (see the top): the list
   * opens with target and runs it, and the command goes into the history.
   * What is wrong is reported, and the input stays.
   */
  const runAction = async (fn: Fn, run: CommandRun, target: CommandTarget): Promise<void> => {
    if (checking) return;
    checking = true;
    const typed = input.value;
    try {
      let meta: ListMeta | undefined;
      try {
        meta = await listMeta(fn);
      } catch (err) {
        return reportListError(err);
      }
      const actions = meta ? functionsOf(fn, meta) : [];
      if (!meta || actions.length === 0) return messageBar.error(strings.noActions(fn.title));
      const names = actions.map((a) => a.name);
      const r = resolveAction(actions, run.action);
      if (r.kind === "empty") return messageBar.error(strings.nameAction(fn.title, names));
      if (r.kind === "unknown") return messageBar.error(strings.unknownAction(run.action, fn.title, names));
      if (r.kind === "ambiguous") return messageBar.info(strings.ambiguousAction(run.action, r.candidates.map((a) => a.name)));
      const a = r.action;

      // What set sets: fields it may change, values of their type (the last one of a field counts).
      let set: SetValue[] | undefined;
      let assigned: Assignment[] | undefined;
      let describe = "";
      if (a.name === setFunction) {
        const fields = settableOf(fn, meta);
        const fieldNames = fields.map((f) => f.name);
        if (!run.set || run.set.length === 0) return messageBar.error(strings.nameField(meta.title, fieldNames));
        const byField = new Map<string, { value: SetValue; typed: Assignment; shown: string }>();
        for (const typedSet of run.set) {
          const fr = resolveAction(fields, typedSet.field);
          if (fr.kind === "ambiguous") return messageBar.info(strings.ambiguousField(typedSet.field, fr.candidates.map((f) => f.name)));
          if (fr.kind !== "action") {
            const other = meta.fields.find((f) => fold(f.name) === fold(typedSet.field));
            return messageBar.error(other ? strings.notSettable(other.title) : strings.unknownField(typedSet.field, meta.title, fieldNames));
          }
          const v = parseSetValue(fr.action, typedSet.value);
          if ("error" in v) return messageBar.error(v.error);
          // Kept as parseSetValue writes it (12kg, 2027-01-31), so the history means the same under other settings.
          byField.set(fr.action.name, { value: v.value, typed: { field: fr.action.name, value: v.typed }, shown: v.shown });
        }
        set = [...byField.values()].map((x) => x.value);
        assigned = [...byField.values()].map((x) => x.typed);
        describe = describeSet(meta.fields, [...byField.entries()].map(([field, x]) => ({ field, shown: x.shown })));
      }

      // The objects: a value for each key field; where the key is one field, commas separate objects too.
      const keys = keyFieldsOf(meta);
      const key = keyText(fn);
      let objects = run.objects;
      if (keys.length === 1) objects = [...new Set(objects.flat())].map((k) => [k]);
      if (objects.length === 0) return messageBar.error(strings.noObjects(a.title, key));
      const wrong = objects.find((o) => o.length !== keys.length);
      if (wrong) return messageBar.error(strings.keyParts(meta.title, key, formatObjects([wrong])));
      if (objects.length > 1 && !a.multi) return messageBar.error(strings.oneOnly(a.title));
      const max = Math.min(meta.limits.maxValues, meta.limits.maxLimit);
      if (objects.length > max) return messageBar.error(strings.tooMany(max));
      let result: Awaited<ReturnType<typeof findObjects>>;
      try {
        result = await findObjects(meta, objects);
      } catch (err) {
        return reportListError(err);
      }
      if (result.total > result.loaded) return messageBar.error(strings.tooMany(result.loaded));
      const company = meta.companyField ? chosenCompany() : "";
      const missing = objects.filter((_, i) => result.found[i]!.length === 0);
      if (missing.length > 0) return messageBar.error(strings.notFound(meta.title, missing.map((o) => formatObjects([o])), company));
      const several = objects.findIndex((_, i) => result.found[i]!.length > 1);
      if (several >= 0)
        return messageBar.error(strings.notUnique(formatObjects([objects[several]!]), result.found[several]!.length, meta.title, meta.companyField !== undefined && !company));

      if (input.value === typed) {
        input.value = "";
        close();
      }
      recordCommand({
        fn: fn.id,
        ...(target.view ? { view: target.view } : {}),
        ...(target.filter ? { filter: target.filter } : {}),
        exec: a.name,
        ...(assigned ? { set: assigned } : {}),
        objects,
      });
      const rows = result.found.map((f) => f[0]!);
      host.openFunction(fn.item, target, {
        action: a.name,
        rows,
        ...(set ? { set, describe } : {}),
      });
    } finally {
      checking = false;
    }
  };

  /** Runs option o: the function (with the input's search text, view and filter if useInput), the object, the command. */
  const run = (o: Option, useInput: boolean): void => {
    switch (o.kind) {
      case "object":
        input.value = "";
        close();
        return host.openObject(o.entry);
      case "history":
        input.value = o.command;
        return runText(o.command);
      case "saved": {
        const p = parseCommand(input.value);
        input.value = withName(input.value, p.pending?.prefix ?? "", o.saved.name);
        return runText(input.value);
      }
      case "action": {
        if (o.objects !== undefined) return runText(input.value);
        // Its name into the input: the objects come next.
        const p = parseCommand(input.value);
        input.value = withName(input.value, p.pending?.prefix ?? "", o.action.name);
        return update();
      }
      case "field":
      case "value":
        input.value = withAssigned(input.value, o);
        return update();
      case "function": {
        const p = parseCommand(input.value);
        const target: CommandTarget = useInput
          ? { search: p.search, ...(p.view ? { view: p.view } : {}), ...(p.filter ? { filter: p.filter } : {}) }
          : { search: "" };
        return openFn(o.fn, target);
      }
    }
  };

  /** Enter: the picked suggestion, else what the input says. */
  const execute = (): void => {
    const p = parseCommand(input.value);
    const o = options[active];
    if (o && (picked || p.name === "")) return run(o, p.hasSpace);
    if (p.name === "") return;
    runText(input.value);
  };

  /** Tab: the highlighted function, name or command into the input. Returns false if there is none. */
  const complete = (): boolean => {
    const o = options[active];
    const p = parseCommand(input.value);
    if (!isOpen() || !o) return false;
    if (o.kind === "history") {
      input.value = o.command;
    } else if ((o.kind === "saved" || (o.kind === "action" && o.objects === undefined)) && p.pending) {
      input.value = withName(input.value, p.pending.prefix, o.kind === "saved" ? o.saved.name : o.action.name);
    } else if ((o.kind === "field" || o.kind === "value") && p.assigning) {
      input.value = withAssigned(input.value, o);
    } else if (o.kind === "function" && !p.hasSpace) {
      input.value = `${o.fn.id} `;
    } else {
      return false;
    }
    update();
    return true;
  };

  /**
   * The input with the field being named replaced by o's name and "=", or
   * the value being typed (the rest of the last word after its "=") by o's
   * value and a space.
   */
  const withAssigned = (value: string, o: Option & { kind: "field" | "value" }): string => {
    if (o.kind === "field") {
      const prefix = /[A-Za-z0-9_.]*$/.exec(value)?.[0] ?? "";
      return `${value.slice(0, value.length - prefix.length)}${o.field.name}=`;
    }
    const m = /=("(?:[^"\\]|\\[\s\S]?)*"?|[^\s"]*)$/.exec(value);
    const at = m ? m.index + 1 : value.length;
    return `${value.slice(0, at)}${quoteValue(o.value)} `;
  };

  const move = (by: number): void => {
    if (!isOpen()) return open();
    if (options.length === 0) return;
    active = active < 0 ? (by > 0 ? 0 : options.length - 1) : Math.min(Math.max(active + by, 0), options.length - 1);
    picked = true;
    highlight();
    renderGhost();
  };

  /** Shift+Delete: the highlighted recent command out of the history. */
  const forget = (): boolean => {
    const o = options[active];
    if (!isOpen() || o?.kind !== "history") return false;
    const keep = active;
    removeCommand(o.entry); // updates through "yawms:commandhistory"
    active = Math.min(keep, options.length - 1);
    picked = true;
    highlight();
    return true;
  };

  input.addEventListener("focus", open);
  input.addEventListener("click", () => {
    if (!isOpen()) open();
  });
  input.addEventListener("input", () => {
    if (!isOpen()) open();
    else update();
  });
  input.addEventListener("blur", close);
  // The ghost follows the caret: only shown at the end.
  input.addEventListener("keyup", renderGhost);
  input.addEventListener("select", renderGhost);
  input.addEventListener("keydown", (ev) => {
    if (ev.isComposing) return;
    switch (ev.key) {
      case "ArrowDown":
      case "ArrowUp":
        ev.preventDefault();
        return move(ev.key === "ArrowDown" ? 1 : -1);
      case "Tab":
        if (!ev.shiftKey && !ev.ctrlKey && !ev.altKey && !ev.metaKey && complete()) ev.preventDefault();
        return;
      case "Delete":
        if (ev.shiftKey && forget()) ev.preventDefault();
        return;
      case "Enter":
        ev.preventDefault();
        return execute();
      case "Escape":
        ev.preventDefault();
        if (isOpen()) return close();
        if (input.value !== "") {
          input.value = "";
          return renderGhost();
        }
        input.blur();
        return byId("main", HTMLElement).focus();
    }
  });
  // mousedown, not click: the input keeps the focus until the choice is made.
  list.addEventListener("mousedown", (ev) => {
    ev.preventDefault();
    const li = (ev.target as Element).closest<HTMLElement>(".cmd-option");
    const o = li && options[Number(li.dataset.index)];
    if (!o) return;
    run(o, o.kind === "function" && o.search !== undefined);
  });

  // Ctrl+E from anywhere on the page (not from a modal dialog: the page behind it is inert).
  window.addEventListener("keydown", (ev) => {
    if (!ev.ctrlKey || ev.altKey || ev.shiftKey || ev.metaKey || ev.key.toLowerCase() !== "e") return;
    if (document.querySelector("dialog[open]")) return;
    ev.preventDefault();
    if (document.activeElement === input) {
      input.select();
      if (!isOpen()) open();
    } else {
      input.focus();
      input.select();
    }
  });

  // Another role, or changed collections: other functions, other lists.
  for (const type of ["yawms:selection", "yawms:definitions"]) {
    document.addEventListener(type, () => {
      fns = undefined;
      metas.clear();
      metaLoads.clear();
      askedViews.clear();
      if (isOpen()) open();
    });
  }
  for (const type of ["yawms:favorites", "yawms:scratchpad"]) {
    document.addEventListener(type, () => {
      if (isOpen() && parseCommand(input.value).name === "") update();
    });
  }
  // The history or the saved views changed (here or in another tab).
  for (const type of ["yawms:commandhistory", "yawms:views"]) {
    document.addEventListener(type, () => {
      if (!isOpen()) return;
      const keep = active;
      const wasPicked = picked;
      options = optionsFor(input.value);
      active = options.length === 0 ? -1 : Math.min(keep, options.length - 1);
      picked = wasPicked && active >= 0;
      render();
    });
  }
}

// The command bar in the main menu (the "menu" partial in
// public/partials.html): opens a function directly, optionally with a
// search text that prefills its list's simple search, and a saved view and
// filter (core/command.ts has the language):
//
//   base.devicetype                       opens Device types
//   base.devicetype scanner               opens it and searches for "scanner"
//   base.device -v compact -f open        with the saved view "compact" and
//                                         the saved filter "open" (any order)
//
// Ctrl+E or a click puts the focus into it. Before anything is typed, the
// list below shows the latest commands (the history, core/history.ts), the
// latest objects of the scratchpad and some favorites. While the function
// is typed, the list suggests the recent commands that start with it, then
// the matching functions; after -v or -f, the saved views or filters of the function's
// list. The rest of the first suggestion (a function's id, a name, a recent
// command), then the options, are shown in light grey after the text (the
// "ghost").
//
// Keys (WAI-ARIA combobox with inline and list autocomplete):
//   ArrowDown/ArrowUp  move through the suggestions (and open the list)
//   Tab                takes the highlighted function into the input, with
//                      a space for the search text; a view or filter name
//                      in place of the one being typed; a recent command as
//                      it is; otherwise moves on
//   Enter              runs the input, or the suggestion picked with the
//                      arrow keys; a command that is not clear is reported
//                      in the message bar, and the input stays
//   Shift+Delete       removes the highlighted recent command
//   Escape             closes the list, then clears the input, then leaves
//
// Every command that opens a function goes into the history, as the
// function's id with its search text, view and filter.
//
// What it opens shows in the shown tab if that is a new tab page, else in
// a new tab (tabs.ts).

import { type CommandItem, type CommandTarget, idCompletion, parseCommand, resolveCommand, suggest } from "../core/command.ts";
import { byId } from "../core/dom.ts";
import { getFavorites } from "../core/favorites.ts";
import { commandText, getHistory, type HistoryCommand, recordCommand, removeCommand } from "../core/history.ts";
import type { Menu, MenuItem } from "../core/menu.ts";
import { getScratchpad, type ScratchpadEntry } from "../core/scratchpad.ts";
import { fold } from "../core/text.ts";
import { cachedViews, loadViews } from "../core/views.ts";
import { type SavedView, savedOf } from "../core/viewstate.ts";
import { loadListMeta } from "./listview.ts";
import { loadMenu } from "./menuload.ts";
import { messageBar } from "./messagebar.ts";
import { icon, text } from "./newtab.ts";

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
  tip: "Type a function, then a space and a search text, e.g. base.device scanner; -v name and -f name open a saved view and filter. Tab completes, Enter opens.",
  noMatches: "No function matches. Try part of its name or id, e.g. device.",
  noSaved: (kind: "v" | "f") => (kind === "v" ? "The list has no saved views yet: save one with its Views button." : "The list has no saved filters yet: save one with the arrow next to Filter."),
  loading: "Loading the menu …",
  loadingSaved: "Loading the saved views …",
  unknown: (name: string) => `There is no function “${name}”. Try part of its name or id, e.g. device.`,
  ambiguous: (name: string, ids: string[], more: number) =>
    `“${name}” could be ${ids.join(", ")}${more > 0 ? ` and ${more} more` : ""}. Type more, or press Tab to complete.`,
} as const;

/** How many objects of the scratchpad, favorites and suggestions the list shows. */
const examples = 5;
const maxSuggestions = 8;
/** Recent commands shown: before anything is typed, and matching the input. */
const maxRecent = 5;
const maxRecentMatches = 3;
/** How many candidates an ambiguous command names in the message bar. */
const maxNamed = 4;

/** What the command bar asks of the page. */
export interface CommandHost {
  /** Opens a function, with search prefilled if it is not empty, and the saved view and filter named. */
  openFunction(item: MenuItem, target: CommandTarget): void;
  /** Opens an object of the scratchpad. */
  openObject(entry: ScratchpadEntry): void;
}

interface Fn extends CommandItem {
  item: MenuItem;
}

/**
 * A line of the list: a function, an object of the scratchpad, a recent
 * command, or a saved view or filter of the function being typed.
 */
type Option =
  | { kind: "function"; fn: Fn; search?: string }
  | { kind: "object"; entry: ScratchpadEntry }
  | { kind: "history"; entry: HistoryCommand; command: string }
  | { kind: "saved"; fn: Fn; saved: SavedView };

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
  /** The search fields of each list, by menu point id; null: not a list. */
  const searchFields = new Map<string, string[] | null>();
  const asked = new Set<string>();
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

  /** The search hint for fn: its search fields once known (asked for on first use), nothing if it has no list. */
  const searchHint = (fn: Fn): string => {
    if (!asked.has(fn.id)) {
      asked.add(fn.id);
      loadListMeta(fn.id).then(
        (meta) => {
          const titles = meta?.search.map((n) => meta.fields.find((f) => f.name === n)?.title ?? n) ?? null;
          searchFields.set(fn.id, titles);
          if (document.activeElement === input) renderGhost();
        },
        () => asked.delete(fn.id), // ask again next time
      );
    }
    const fields = searchFields.get(fn.id);
    if (fields === null) return "";
    const search = fields && fields.length > 0 ? strings.searchIn(fields) : strings.searchHint;
    return `${search} · ${strings.flagsHint}`;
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
    } else if (p.pending && options.length === 0) {
      const fn = resolvedFn(p.name);
      if (fn && !cachedViews(fn.id) && askedViews.has(fn.id)) list.append(note(strings.loadingSaved));
      else if (fn && cachedViews(fn.id)) list.append(note(strings.noSaved(p.pending.flag)));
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
    if (r.kind === "function") return openFn(r.item, { search: r.search, ...(r.view ? { view: r.view } : {}), ...(r.filter ? { filter: r.filter } : {}) });
    if (r.kind === "unknown") return messageBar.error(strings.unknown(r.name));
    if (r.kind === "ambiguous") {
      const named = r.candidates.slice(0, maxNamed).map((c) => c.id);
      messageBar.info(strings.ambiguous(r.name, named, r.candidates.length - named.length));
      if (!isOpen()) open();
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
    } else if (o.kind === "saved" && p.pending) {
      input.value = withName(input.value, p.pending.prefix, o.saved.name);
    } else if (o.kind === "function" && !p.hasSpace) {
      input.value = `${o.fn.id} `;
    } else {
      return false;
    }
    update();
    return true;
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
      searchFields.clear();
      asked.clear();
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

// The command bar in the main menu (the "menu" partial in
// public/partials.html): opens a function directly, optionally with a
// search text that prefills its list's simple search (core/command.ts has
// the language):
//
//   base.devicetype            opens Device types
//   base.devicetype scanner    opens it and searches for "scanner"
//
// Ctrl+E or a click puts the focus into it. Before anything is typed, the
// list below shows the latest objects of the scratchpad and some
// favorites, as examples. While the function is typed, the list suggests
// the matching ones, and the rest of the first one's id, then the search
// option, are shown in light grey after the text (the "ghost").
//
// Keys (WAI-ARIA combobox with inline and list autocomplete):
//   ArrowDown/ArrowUp  move through the suggestions (and open the list)
//   Tab                takes the highlighted function into the input, with
//                      a space for the search text; otherwise moves on
//   Enter              runs the input, or the suggestion picked with the
//                      arrow keys; a command that is not clear is reported
//                      in the message bar, and the input stays
//   Escape             closes the list, then clears the input, then leaves
//
// What it opens shows in the shown tab if that is a new tab page, else in
// a new tab (tabs.ts).

import { type CommandItem, idCompletion, parseCommand, resolveCommand, suggest } from "../core/command.ts";
import { byId } from "../core/dom.ts";
import { getFavorites } from "../core/favorites.ts";
import type { Menu, MenuItem } from "../core/menu.ts";
import { getScratchpad, type ScratchpadEntry } from "../core/scratchpad.ts";
import { loadListMeta } from "./listview.ts";
import { loadMenu } from "./menuload.ts";
import { messageBar } from "./messagebar.ts";
import { icon, text } from "./newtab.ts";

/** All user-visible strings of the command bar, ready for the i18n catalog. */
const strings = {
  scratchpad: "Scratchpad",
  favorites: "Favorites",
  functions: "Functions",
  open: "Open",
  search: (what: string) => `Search “${what}”`,
  searchHint: "search",
  searchIn: (fields: string[]) => `search ${fields.join(", ")}`,
  tip: "Type a function, then a space and a search text, e.g. base.device scanner. Tab completes, Enter opens.",
  noMatches: "No function matches. Try part of its name or id, e.g. device.",
  loading: "Loading the menu …",
  unknown: (name: string) => `There is no function “${name}”. Try part of its name or id, e.g. device.`,
  ambiguous: (name: string, ids: string[], more: number) =>
    `“${name}” could be ${ids.join(", ")}${more > 0 ? ` and ${more} more` : ""}. Type more, or press Tab to complete.`,
} as const;

/** How many objects of the scratchpad, favorites and suggestions the list shows. */
const examples = 5;
const maxSuggestions = 8;
/** How many candidates an ambiguous command names in the message bar. */
const maxNamed = 4;

/** What the command bar asks of the page. */
export interface CommandHost {
  /** Opens a function, with search prefilled if it is not empty. */
  openFunction(item: MenuItem, search: string): void;
  /** Opens an object of the scratchpad. */
  openObject(entry: ScratchpadEntry): void;
}

interface Fn extends CommandItem {
  item: MenuItem;
}

/** A line of the list: a function, or an object of the scratchpad. */
type Option = { kind: "function"; fn: Fn; search?: string } | { kind: "object"; entry: ScratchpadEntry };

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
    return fields && fields.length > 0 ? strings.searchIn(fields) : strings.searchHint;
  };

  const optionsFor = (value: string): Option[] => {
    if (!fns) return [];
    const p = parseCommand(value);
    if (p.name === "") {
      const objects = getScratchpad()
        .slice(0, examples)
        .map((entry): Option => ({ kind: "object", entry }));
      const favorites = getFavorites()
        .map((id) => fns!.find((f) => f.id === id))
        .filter((f): f is Fn => f !== undefined)
        .slice(0, examples)
        .map((fn): Option => ({ kind: "function", fn }));
      return [...objects, ...favorites];
    }
    if (p.hasSpace) {
      const r = resolveCommand(fns, value);
      if (r.kind === "function") return [{ kind: "function", fn: r.item, search: r.search }];
    }
    return suggest(fns, p.name, maxSuggestions).map((fn): Option => ({ kind: "function", fn }));
  };

  /** Rebuilds the list for the input, the first suggestion highlighted while typing. */
  const update = (): void => {
    options = optionsFor(input.value);
    active = input.value.trim() !== "" && options.length > 0 ? 0 : -1;
    picked = false;
    render();
  };

  const render = (): void => {
    list.replaceChildren();
    const empty = parseCommand(input.value).name === "";
    const heading = (label: string): void => {
      const li = document.createElement("li");
      li.className = "cmd-heading";
      li.setAttribute("role", "presentation");
      li.textContent = label;
      list.append(li);
    };
    if (!fns) {
      list.append(note(strings.loading));
    } else if (!empty && options.length === 0) {
      list.append(note(strings.noMatches));
    }
    options.forEach((o, i) => {
      if (empty && (i === 0 || o.kind !== options[i - 1]!.kind)) heading(o.kind === "object" ? strings.scratchpad : strings.favorites);
      if (!empty && i === 0) heading(strings.functions);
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
    if (o.kind === "object") {
      const e = o.entry;
      li.append(icon(e.listIcon || "description", "icon-sm cmd-icon"), text("cmd-code", e.code || e.id));
      if (e.name) li.append(text("cmd-title", e.name));
      li.append(text("cmd-meta", e.listTitle));
    } else {
      li.append(icon(o.fn.icon, "icon-sm cmd-icon"), text("cmd-code", o.fn.id), text("cmd-title", o.fn.title));
      const meta = o.search === undefined ? o.fn.area : o.search === "" ? strings.open : strings.search(o.search);
      li.append(text(o.search ? "cmd-meta cmd-action" : "cmd-meta", meta));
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

  /**
   * The light grey text after the input: the rest of the highlighted
   * function's id while its name is typed, then the search option. Only
   * while the caret is at the end and the text fits.
   */
  const renderGhost = (): void => {
    const value = input.value;
    let hint = "";
    const atEnd = input.selectionStart === value.length && input.selectionEnd === value.length;
    if (fns && value.trim() !== "" && atEnd && document.activeElement === input) {
      const p = parseCommand(value);
      const o = options[active];
      if (!p.hasSpace && o?.kind === "function") {
        const rest = idCompletion(o.fn, p.name);
        const resolved = resolveCommand(fns, p.name);
        const exact = resolved.kind === "function" && resolved.item === o.fn;
        if (rest !== undefined || exact) {
          const search = searchHint(o.fn);
          hint = (rest ?? "") + (search ? ` ${search}` : "");
        }
      } else if (p.hasSpace && p.search === "" && o?.kind === "function") {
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

  const run = (o: Option, search: string): void => {
    input.value = "";
    close();
    if (o.kind === "object") host.openObject(o.entry);
    else host.openFunction(o.fn.item, search);
  };

  /** Enter: the picked suggestion, else what the input says; a command that is not clear is reported and stays. */
  const execute = (): void => {
    const p = parseCommand(input.value);
    const o = options[active];
    if (o && (picked || p.name === "")) return run(o, o.kind === "function" && p.hasSpace ? p.search : "");
    if (p.name === "") return;
    if (!fns) {
      loadFns();
      return messageBar.info(strings.loading);
    }
    const r = resolveCommand(fns, input.value);
    if (r.kind === "function") return run({ kind: "function", fn: r.item }, r.search);
    if (r.kind === "unknown") return messageBar.error(strings.unknown(r.name));
    if (r.kind === "ambiguous") {
      const named = r.candidates.slice(0, maxNamed).map((c) => c.id);
      messageBar.info(strings.ambiguous(r.name, named, r.candidates.length - named.length));
      if (!isOpen()) open();
    }
  };

  /** Tab: the highlighted function into the input, ready for the search text. Returns false if there is none. */
  const complete = (): boolean => {
    const o = options[active];
    const p = parseCommand(input.value);
    if (!isOpen() || o?.kind !== "function" || p.hasSpace) return false;
    input.value = `${o.fn.id} `;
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
    const p = parseCommand(input.value);
    run(o, o.kind === "function" && o.search !== undefined ? p.search : "");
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

  // Another role: other functions, other lists.
  document.addEventListener("yawms:selection", () => {
    fns = undefined;
    searchFields.clear();
    asked.clear();
    if (isOpen()) open();
  });
  for (const type of ["yawms:favorites", "yawms:scratchpad"]) {
    document.addEventListener(type, () => {
      if (isOpen() && parseCommand(input.value).name === "") update();
    });
  }
}

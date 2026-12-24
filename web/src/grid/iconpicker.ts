// The picker of an icon: a modal dialog with every icon of the icon font
// (Material Symbols, icons.css) as a tile with its name, and a search. While
// nothing is searched, the suggested icons come first. A tile chosen (click,
// Enter) is the answer; "No icon" answers "".
//
// The names come from /assets/fonts/material-symbols-names.json (written by
// build.mjs from the font's package), loaded when the picker first opens.
// Tiles are added as the list scrolls, so the dialog opens at once.

import { icon } from "./popup.ts";

export const strings = {
  search: "Search icons, e.g. pallet",
  count: (n: number) => (n === 1 ? "1 icon" : `${n.toLocaleString()} icons`),
  suggested: "Suggested",
  all: "All icons",
  none: "No icon matches.",
  loading: "Loading…",
  failed: "The icons could not be loaded.",
  noIcon: "No icon",
  cancel: "Cancel",
} as const;

export interface IconPickerConfig {
  /** The dialog's heading. */
  title: string;
  /** The icon chosen now ("" none). */
  selected: string;
  /** Shown first while nothing is searched. */
  suggested?: readonly string[];
  /** Offer "No icon" (answers ""). */
  allowNone?: boolean;
}

/** Tiles added at a time, as the list scrolls. */
const chunk = 240;

let names: Promise<string[]> | undefined;

/** The names of all icons of the font, loaded once. */
export function iconNames(): Promise<string[]> {
  names ??= fetch("/assets/fonts/material-symbols-names.json")
    .then((r) => {
      if (!r.ok) throw new Error(`icon names: ${r.status}`);
      return r.json() as Promise<string[]>;
    })
    .catch((err: unknown) => {
      names = undefined; // try again next time
      throw err;
    });
  return names;
}

/**
 * The names matching search, best first: the name itself, then names
 * starting with it, then the rest. Every word of search (spaces or _) must
 * be part of the name.
 */
export function matchIcons(all: readonly string[], search: string): string[] {
  const q = search.trim().toLowerCase().replace(/\s+/g, "_");
  if (q === "") return [...all];
  const words = q.split("_").filter((w) => w !== "");
  const found = all.filter((n) => words.every((w) => n.includes(w)));
  const rank = (n: string) => (n === q ? 0 : n.startsWith(q) ? 1 : n.includes(q) ? 2 : 3);
  return found.sort((a, b) => rank(a) - rank(b) || a.localeCompare(b));
}

let dialogs = 0;

/** Opens the picker; resolves with the chosen icon ("" for none), or undefined if cancelled. */
export function pickIcon(cfg: IconPickerConfig): Promise<string | undefined> {
  const back = document.activeElement instanceof HTMLElement ? document.activeElement : null;
  const uid = `ip-${++dialogs}`;
  let answer: string | undefined;

  const dlg = document.createElement("dialog");
  dlg.className = "rec-pick-dialog ip-dialog";
  dlg.setAttribute("aria-labelledby", `${uid}-title`);
  const form = document.createElement("form");
  form.method = "dialog";
  const h = document.createElement("h2");
  h.id = `${uid}-title`;
  h.textContent = cfg.title;

  const head = document.createElement("div");
  head.className = "rec-pick-head";
  const search = document.createElement("input");
  search.type = "search";
  search.className = "rec-pick-search";
  search.placeholder = strings.search;
  search.setAttribute("aria-label", strings.search);
  search.setAttribute("aria-controls", `${uid}-list`);
  search.autocomplete = "off";
  search.spellcheck = false;
  const count = document.createElement("span");
  count.className = "rec-pick-count";
  count.setAttribute("aria-live", "polite");
  head.append(search, count);

  const list = document.createElement("div");
  list.className = "rec-pick-list ip-list";
  list.id = `${uid}-list`;
  list.setAttribute("aria-label", cfg.title);
  const note = document.createElement("p");
  note.className = "rec-pick-note";
  note.hidden = true;

  const foot = document.createElement("footer");
  foot.className = "rec-secret-foot";
  if (cfg.allowNone) {
    const none = document.createElement("button");
    none.type = "button";
    none.className = "g-button ip-none";
    none.textContent = strings.noIcon;
    none.addEventListener("click", () => choose(""));
    foot.append(none);
  }
  const cancel = document.createElement("button");
  cancel.type = "button";
  cancel.className = "g-button";
  cancel.textContent = strings.cancel;
  cancel.addEventListener("click", () => dlg.close());
  foot.append(cancel);

  form.append(h, head, list, note, foot);
  dlg.append(form);
  document.body.append(dlg);

  function choose(name: string): void {
    answer = name;
    dlg.close();
  }

  let all: string[] | undefined;
  /** The names still to add as tiles, in order; and the grid they go into. */
  let pending: string[] = [];
  let target: HTMLElement | undefined;
  const more = document.createElement("div");
  more.className = "ip-more";
  const observer = new IntersectionObserver((entries) => {
    if (entries.some((e) => e.isIntersecting)) addTiles();
  }, { root: list });

  function tile(name: string): HTMLButtonElement {
    const b = document.createElement("button");
    b.type = "button";
    b.className = "ip-tile";
    b.title = name;
    b.dataset.icon = name;
    if (name === cfg.selected) {
      b.classList.add("ip-selected");
      b.setAttribute("aria-current", "true");
    }
    const label = document.createElement("span");
    label.className = "ip-name";
    label.textContent = name;
    b.append(icon(name, "icon-lg"), label);
    b.addEventListener("click", () => choose(name));
    return b;
  }

  /** A grid of tiles, under a heading if it has a title. */
  function section(title: string, names: readonly string[]): HTMLElement {
    const grid = document.createElement("div");
    grid.className = "ip-grid";
    if (title) {
      const heading = document.createElement("p");
      heading.className = "rec-pick-group";
      heading.textContent = title;
      grid.setAttribute("role", "group");
      grid.setAttribute("aria-label", title);
      list.append(heading);
    }
    list.append(grid);
    for (const n of names) grid.append(tile(n));
    return grid;
  }

  function addTiles(): void {
    if (!target) return;
    for (const n of pending.splice(0, chunk)) target.append(tile(n));
    if (pending.length === 0) {
      observer.unobserve(more);
      more.remove();
    }
  }

  function render(): void {
    observer.unobserve(more);
    more.remove();
    list.replaceChildren();
    list.scrollTop = 0;
    note.hidden = true;
    if (!all) return;
    const q = search.value.trim();
    const found = matchIcons(all, q);
    count.textContent = strings.count(found.length);
    if (found.length === 0) {
      note.textContent = strings.none;
      note.hidden = false;
      return;
    }
    const known = new Set(all);
    const suggested = q === "" ? (cfg.suggested ?? []).filter((n) => known.has(n)) : [];
    if (suggested.length > 0) section(strings.suggested, suggested);
    // No heading over the results of a search.
    target = section(suggested.length > 0 ? strings.all : "", []);
    pending = found;
    addTiles();
    if (pending.length > 0) {
      list.append(more);
      observer.observe(more);
    }
  }

  // Arrows move between the tiles of a grid, row by row; Down from the search goes to the first.
  list.addEventListener("keydown", (ev) => {
    const at = ev.target instanceof HTMLElement ? ev.target.closest<HTMLButtonElement>(".ip-tile") : null;
    if (!at || !["ArrowLeft", "ArrowRight", "ArrowUp", "ArrowDown", "Home", "End"].includes(ev.key)) return;
    const tiles = [...list.querySelectorAll<HTMLButtonElement>(".ip-tile")];
    const i = tiles.indexOf(at);
    const top = tiles[0]?.offsetTop;
    const perRow = Math.max(1, tiles.findIndex((t) => t.offsetTop !== top));
    const step = { ArrowLeft: -1, ArrowRight: 1, ArrowUp: -perRow, ArrowDown: perRow, Home: -i, End: tiles.length - 1 - i }[ev.key] ?? 0;
    const next = tiles[Math.min(tiles.length - 1, Math.max(0, i + step))];
    if (next) {
      ev.preventDefault();
      next.focus();
      next.scrollIntoView({ block: "nearest" });
    }
  });
  let timer: ReturnType<typeof setTimeout> | undefined;
  search.addEventListener("input", () => {
    clearTimeout(timer);
    timer = setTimeout(render, 120);
  });
  search.addEventListener("keydown", (ev) => {
    if (ev.key === "Enter") {
      ev.preventDefault(); // not the dialog's submit
      clearTimeout(timer);
      render();
      // The best match: the first of the results (a search shows no suggestions).
      const best = target?.querySelector<HTMLButtonElement>(".ip-tile");
      if (best && search.value.trim() !== "") choose(best.dataset.icon ?? "");
    } else if (ev.key === "ArrowDown") {
      const first = list.querySelector<HTMLButtonElement>(".ip-tile");
      if (!first) return;
      ev.preventDefault();
      first.focus();
    }
  });

  return new Promise((resolve) => {
    dlg.addEventListener("close", () => {
      clearTimeout(timer);
      observer.disconnect();
      dlg.remove();
      back?.focus();
      resolve(answer);
    });
    dlg.showModal();
    note.textContent = strings.loading;
    note.hidden = false;
    iconNames().then(
      (n) => {
        all = n;
        render();
        // The chosen icon in view, to start from.
        list.querySelector<HTMLElement>(".ip-selected")?.scrollIntoView({ block: "nearest" });
      },
      () => {
        note.textContent = strings.failed;
        note.hidden = false;
      },
    );
    search.focus();
  });
}

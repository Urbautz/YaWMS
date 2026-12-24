// The page of a new tab (<template id="tab-start"> in home.html), in three
// sections side by side: the main menu, the scratchpad (the objects the user
// put aside: scratchpad.ts) and dashboard tiles (a placeholder for now).
//
// The main menu starts with the user's favorites (core/favorites.ts), then
// lists the areas (Base, Topology, …) as disclosure buttons, each with its
// menu points, as far as the session's role may read them. The star behind a
// menu point adds it to the favorites or takes it away. A filter above
// narrows the menu as you type. Keys:
//   ArrowUp/ArrowDown     previous/next entry (from the filter: the first)
//   ArrowRight/ArrowLeft  from a menu point to its star and back
//   Enter in the filter opens the first menu point that matches
//   Escape in the filter clears it
// Clicking a menu point opens it in this tab; with Ctrl (⌘) or Shift, or
// with the middle button, in a new tab in the background.
//
// Which areas are open is remembered in this browser (localStorage); Base is
// open at first.

import { FavoriteError, getFavorites, isFavorite, setFavorite } from "../core/favorites.ts";
import { findItem, type Menu, type MenuItem } from "../core/menu.ts";
import { query } from "../core/dom.ts";
import { matchesAll } from "../core/text.ts";
import { canWrite, loadMenu } from "./menuload.ts";
import { messageBar } from "./messagebar.ts";
import { renderScratchpad } from "./scratchpad.ts";
import type { ScratchpadEntry } from "../core/scratchpad.ts";

/** All user-visible strings of the page, ready for the i18n catalog. */
const strings = {
  loading: "Loading the menu",
  failed: "The menu could not be loaded.",
  retry: "Try again",
  planned: "Planned",
  plannedText: "Nothing here yet: the functions of this area are still to be built.",
  count: (n: number) => (n === 1 ? "1 function" : `${n} functions`),
  readOnly: "Read only",
  readOnlyTitle: "You may look, but not change anything here.",
  noMatch: (q: string) => `No menu point matches “${q}”.`,
  noAccess: (role: string) => `Your role ${role} has no access to any function yet.`,
  favorites: "Favorites",
  favoritesHint: ["Click", "next to a menu point to keep it here."] as const,
  favoritesElsewhere: (role: string) => `None of your favorites is available in the role ${role}.`,
  addFavorite: (title: string) => `Add “${title}” to the favorites`,
  removeFavorite: (title: string) => `Remove “${title}” from the favorites`,
  favoriteNetwork: "Cannot reach the server to save the favorite. Check your connection and try again.",
  favoriteTooMany: (max: number) => `You can have at most ${max} favorites. Remove one first.`,
  favoriteFailed: "The favorite could not be saved. Try again later.",
} as const;

/** What the page asks of the tab it lives in. */
export interface NewTabHost {
  /** Opens a menu point in this tab, or in a new tab in the background. */
  open(item: MenuItem, inNewTab: boolean): void;
  /** Opens an object of the scratchpad, in its current version, in this tab or a new one in the background. */
  openObject(entry: ScratchpadEntry, inNewTab: boolean): void;
}

/** A view inside a tab panel. */
export interface View {
  /** Shows the menu again, e.g. after the role changed. */
  refresh(): void;
  /** Moves the focus into the view. */
  focus(): void;
  /** There are changes that closing the tab would lose. */
  readonly dirty?: boolean;
}

const expandedKey = "yawms.menu.expanded";

/** Fills panel with the new tab page from template. */
export function renderNewTab(panel: HTMLElement, template: HTMLTemplateElement, host: NewTabHost): View {
  panel.append(template.content.cloneNode(true));
  const body = query(panel, ".nt-menu-body", HTMLElement);
  const filter = query(panel, ".nt-filter", HTMLInputElement);
  filter.id = `${panel.id}-filter`;
  query(panel, ".nt-filter-label", HTMLLabelElement).htmlFor = filter.id;
  renderScratchpad(query(panel, ".nt-scratchpad-body", HTMLElement), { open: (e, inNewTab) => host.openObject(e, inNewTab) });
  let menu: Menu | undefined;
  let loads = 0;
  // focus() before the menu is there: the filter gets it once it is usable.
  let focusFilter = false;

  const status = (text: string, retry: boolean): void => {
    const p = document.createElement("p");
    p.className = "nt-status";
    p.textContent = text;
    if (retry) {
      const b = document.createElement("button");
      b.type = "button";
      b.className = "link-button";
      b.textContent = strings.retry;
      b.addEventListener("click", load);
      p.append(" ", b);
    }
    body.replaceChildren(p);
    body.setAttribute("aria-busy", String(!retry && !menu));
  };

  function load(): void {
    const n = ++loads;
    // Keep what is shown until the new menu is there, so a refresh doesn't flicker.
    if (!menu) status(strings.loading, false);
    loadMenu().then(
      (m) => {
        if (n !== loads) return;
        menu = m;
        filter.disabled = false;
        draw();
        if (focusFilter && (document.activeElement === panel || document.activeElement === document.body)) filter.focus();
        focusFilter = false;
      },
      () => {
        if (n !== loads) return;
        menu = undefined;
        filter.disabled = true;
        status(strings.failed, true);
      },
    );
  }

  function draw(): void {
    if (!menu) return;
    body.removeAttribute("aria-busy");
    const q = filter.value.trim();
    const expanded = readExpanded();
    const areas = document.createElement("ul");
    areas.className = "nt-areas";
    const favs = favoritesGroup(menu, q, panel.id);
    let matches = favs.matches;
    for (const area of menu.areas) {
      const items = q ? area.items.filter((i) => matchesAll(q, i.title, area.title)) : area.items;
      if (q && items.length === 0) continue;
      matches += items.length;
      const open = q !== "" || expanded.has(area.id);
      const bodyId = `${panel.id}-area-${area.id}`;

      const li = document.createElement("li");
      li.className = "nt-area";
      const head = document.createElement("h3");
      head.className = "nt-area-head";
      const toggle = document.createElement("button");
      toggle.type = "button";
      toggle.className = "nt-area-toggle";
      toggle.dataset.area = area.id;
      toggle.setAttribute("aria-expanded", String(open));
      toggle.setAttribute("aria-controls", bodyId);
      const note = document.createElement("span");
      note.className = area.planned ? "nt-badge" : "nt-count";
      note.textContent = area.planned ? strings.planned : strings.count(items.length);
      toggle.append(icon(area.icon, "nt-area-icon"), text("nt-area-title", area.title), note, icon("keyboard_arrow_down", "nt-chevron"));
      head.append(toggle);

      const content = document.createElement("div");
      content.className = "nt-area-body";
      content.id = bodyId;
      content.hidden = !open;
      if (area.planned) {
        content.append(text("nt-empty", strings.plannedText, "p"));
      } else {
        const list = document.createElement("ul");
        list.className = "nt-items";
        for (const item of items) list.append(itemEntry(item, "area"));
        content.append(list);
      }
      li.append(head, content);
      areas.append(li);
    }
    const noAccess = !q && menu.areas.every((a) => a.planned);
    body.replaceChildren(...(favs.group && !noAccess ? [favs.group] : []), areas);
    if (q && matches === 0) body.append(text("nt-status", strings.noMatch(q), "p"));
    else if (noAccess) body.prepend(text("nt-status", strings.noAccess(menu.role), "p"));
  }

  // The favorites changed (here or in another tab): draw them anew, and keep
  // the focus on the entry it was on, or where that entry was.
  const onFavorites = (): void => {
    if (!body.isConnected) {
      document.removeEventListener("yawms:favorites", onFavorites);
      return;
    }
    const active = document.activeElement;
    const row = active instanceof HTMLElement && body.contains(active) ? active.closest<HTMLElement>(".nt-entry") : null;
    const kind = active instanceof HTMLElement && active.classList.contains("nt-star") ? "nt-star" : "nt-item";
    const favRows = (): HTMLElement[] => [...body.querySelectorAll<HTMLElement>('.nt-entry[data-group="fav"]')];
    const favIndex = row ? favRows().indexOf(row) : -1;
    draw();
    if (!row) return;
    const same = body.querySelector<HTMLElement>(
      `.nt-entry[data-group="${row.dataset.group}"][data-item="${CSS.escape(row.dataset.item ?? "")}"] .${kind}`,
    );
    const rows = favRows();
    const near = favIndex >= 0 ? rows[Math.min(favIndex, rows.length - 1)]?.querySelector<HTMLElement>(`.${kind}`) : null;
    (same ?? near ?? filter).focus();
  };
  document.addEventListener("yawms:favorites", onFavorites);

  const toggleFavorite = (id: string): void => {
    setFavorite(id, !isFavorite(id)).catch((err: unknown) => {
      const code = err instanceof FavoriteError ? err.code : "";
      if (code === "network") messageBar.error(strings.favoriteNetwork);
      else if (code === "tooManyFavorites" && err instanceof FavoriteError && err.max) messageBar.error(strings.favoriteTooMany(err.max));
      else messageBar.error(strings.favoriteFailed);
    });
  };

  const entries = (): HTMLElement[] =>
    [...body.querySelectorAll<HTMLElement>(".nt-area-toggle, .nt-item")].filter((el) => el.offsetParent !== null);

  const openFrom = (el: Element | null, inNewTab: boolean): boolean => {
    const id = el?.closest<HTMLElement>(".nt-item")?.dataset.item;
    const item = menu && id ? findItem(menu, id)?.item : undefined;
    if (item) host.open(item, inNewTab);
    return item !== undefined;
  };

  body.addEventListener("click", (ev) => {
    const target = ev.target as Element;
    const star = target.closest<HTMLButtonElement>(".nt-star");
    if (star) {
      if (star.dataset.item) toggleFavorite(star.dataset.item);
      return;
    }
    const toggle = target.closest<HTMLButtonElement>(".nt-area-toggle");
    if (toggle) {
      const open = toggle.getAttribute("aria-expanded") !== "true";
      toggle.setAttribute("aria-expanded", String(open));
      document.getElementById(toggle.getAttribute("aria-controls") ?? "")?.toggleAttribute("hidden", !open);
      // While filtering all areas are open; that is not remembered.
      if (filter.value.trim() === "" && toggle.dataset.area) writeExpanded(toggle.dataset.area, open);
      return;
    }
    openFrom(target, ev.ctrlKey || ev.metaKey || ev.shiftKey);
  });
  // Middle click opens in a new tab, as links do in browsers.
  body.addEventListener("mousedown", (ev) => {
    if (ev.button === 1 && (ev.target as Element).closest(".nt-item")) ev.preventDefault(); // no autoscroll
  });
  body.addEventListener("auxclick", (ev) => {
    if (ev.button === 1 && openFrom(ev.target as Element, true)) ev.preventDefault();
  });
  body.addEventListener("keydown", (ev) => {
    const active = document.activeElement as HTMLElement | null;
    const onStar = active?.classList.contains("nt-star") ?? false;
    const item = onStar ? active?.parentElement?.querySelector<HTMLElement>(".nt-item") : active;
    if (ev.key === "ArrowRight" || ev.key === "ArrowLeft") {
      const to = ev.key === "ArrowRight" && !onStar ? item?.parentElement?.querySelector<HTMLElement>(".nt-star") : onStar ? item : null;
      if (to && item?.classList.contains("nt-item")) {
        ev.preventDefault();
        to.focus();
      }
      return;
    }
    if (ev.key !== "ArrowDown" && ev.key !== "ArrowUp") return;
    const all = entries();
    const i = item ? all.indexOf(item) : -1;
    if (i < 0) return;
    ev.preventDefault();
    if (ev.key === "ArrowUp" && i === 0) return filter.focus();
    const next = all[Math.min(Math.max(i + (ev.key === "ArrowDown" ? 1 : -1), 0), all.length - 1)];
    // From a star to the star of the next menu point, if it has one.
    ((onStar && next?.parentElement?.querySelector<HTMLElement>(".nt-star")) || next)?.focus();
  });

  filter.addEventListener("input", draw);
  filter.addEventListener("keydown", (ev) => {
    if (ev.key === "Escape" && filter.value !== "") {
      ev.preventDefault();
      filter.value = "";
      draw();
    } else if (ev.key === "Enter") {
      ev.preventDefault();
      openFrom(body.querySelector(".nt-item"), ev.ctrlKey || ev.metaKey || ev.shiftKey);
    } else if (ev.key === "ArrowDown") {
      ev.preventDefault();
      entries()[0]?.focus();
    }
  });

  load();
  return {
    refresh: load,
    focus: () => {
      focusFilter = filter.disabled;
      (filter.disabled ? panel : filter).focus();
    },
  };
}

/**
 * The favorites at the top of the menu: those the role may read, matching
 * the filter q. Without a match while filtering there is no group.
 */
function favoritesGroup(menu: Menu, q: string, panelId: string): { group: HTMLElement | null; matches: number } {
  const all = getFavorites().flatMap((id) => findItem(menu, id) ?? []);
  const shown = q ? all.filter(({ area, item }) => matchesAll(q, item.title, area.title)) : all;
  if (q && shown.length === 0) return { group: null, matches: 0 };

  const group = document.createElement("div");
  group.className = "nt-favs";
  const head = document.createElement("h3");
  head.className = "nt-favs-head";
  head.id = `${panelId}-favorites`;
  head.append(icon("star", "nt-area-icon"), text("nt-area-title", strings.favorites));
  group.setAttribute("role", "group");
  group.setAttribute("aria-labelledby", head.id);
  group.append(head);
  if (shown.length === 0) {
    const p = document.createElement("p");
    p.className = "nt-empty nt-favs-empty";
    if (getFavorites().length > 0) p.textContent = strings.favoritesElsewhere(menu.role);
    else p.append(`${strings.favoritesHint[0]} `, icon("star", "icon-sm icon-outline"), ` ${strings.favoritesHint[1]}`);
    group.append(p);
  } else {
    const list = document.createElement("ul");
    list.className = "nt-items";
    for (const { area, item } of shown) list.append(itemEntry(item, "fav", area.title));
    group.append(list);
  }
  return { group, matches: shown.length };
}

/**
 * A menu point with its star. group says where it is listed: in the
 * favorites (with the title of its area) or in its area.
 */
function itemEntry(item: MenuItem, group: "fav" | "area", areaTitle = ""): HTMLLIElement {
  const li = document.createElement("li");
  li.className = "nt-entry";
  li.dataset.group = group;
  li.dataset.item = item.id;
  const b = document.createElement("button");
  b.type = "button";
  b.className = "nt-item";
  b.dataset.item = item.id;
  b.append(icon(item.icon, "icon-sm nt-item-icon"), text("nt-item-title", item.title));
  if (areaTitle) b.append(text("nt-item-area", areaTitle));
  if (!canWrite(item.rights)) {
    const badge = text("nt-badge", strings.readOnly);
    badge.title = strings.readOnlyTitle;
    b.append(badge);
  }
  const fav = isFavorite(item.id);
  const star = document.createElement("button");
  star.type = "button";
  star.className = "nt-star";
  star.dataset.item = item.id;
  star.classList.toggle("is-favorite", fav);
  star.title = fav ? strings.removeFavorite(item.title) : strings.addFavorite(item.title);
  star.setAttribute("aria-label", star.title);
  star.append(icon("star", fav ? "icon-sm" : "icon-sm icon-outline"));
  li.append(b, star);
  return li;
}

export function icon(name: string, cls = ""): HTMLSpanElement {
  const s = document.createElement("span");
  s.className = `icon ${cls}`.trim();
  s.setAttribute("aria-hidden", "true");
  s.translate = false;
  s.textContent = name;
  return s;
}

export function text(cls: string, content: string, tag: "span" | "p" = "span"): HTMLElement {
  const el = document.createElement(tag);
  el.className = cls;
  el.textContent = content;
  return el;
}

function readExpanded(): Set<string> {
  try {
    const raw: unknown = JSON.parse(localStorage.getItem(expandedKey) ?? "null");
    if (Array.isArray(raw)) return new Set(raw.filter((a): a is string => typeof a === "string"));
  } catch {
    // Unreadable: start over.
  }
  return new Set(); // all areas closed until the user opens one
}

function writeExpanded(area: string, open: boolean): void {
  const set = readExpanded();
  if (open) set.add(area);
  else set.delete(area);
  try {
    localStorage.setItem(expandedKey, JSON.stringify([...set].slice(0, 50)));
  } catch {
    // Storage full or disabled: just not remembered.
  }
}

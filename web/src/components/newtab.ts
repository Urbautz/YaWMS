// The page of a new tab (<template id="tab-start"> in home.html), in three
// sections side by side: the main menu, favorites and dashboard tiles. The
// last two are placeholders for now.
//
// The main menu lists the areas (Base, Topology, …) as disclosure buttons,
// each with its menu points, as far as the session's role may read them. A
// filter above narrows the menu as you type. Keys:
//   ArrowUp/ArrowDown   previous/next entry (from the filter: the first)
//   Enter in the filter opens the first menu point that matches
//   Escape in the filter clears it
// Clicking a menu point opens it in this tab; with Ctrl (⌘) or Shift, or
// with the middle button, in a new tab in the background.
//
// Which areas are open is remembered in this browser (localStorage); Base is
// open at first.

import type { Menu, MenuItem } from "../core/menu.ts";
import { query } from "../core/dom.ts";
import { matchesAll } from "../core/text.ts";
import { canWrite, loadMenu } from "./menuload.ts";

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
} as const;

/** What the page asks of the tab it lives in. */
export interface NewTabHost {
  /** Opens a menu point in this tab, or in a new tab in the background. */
  open(item: MenuItem, inNewTab: boolean): void;
}

/** A view inside a tab panel. */
export interface View {
  /** Shows the menu again, e.g. after the role changed. */
  refresh(): void;
  /** Moves the focus into the view. */
  focus(): void;
}

const expandedKey = "yawms.menu.expanded";

/** Fills panel with the new tab page from template. */
export function renderNewTab(panel: HTMLElement, template: HTMLTemplateElement, host: NewTabHost): View {
  panel.append(template.content.cloneNode(true));
  const body = query(panel, ".nt-menu-body", HTMLElement);
  const filter = query(panel, ".nt-filter", HTMLInputElement);
  filter.id = `${panel.id}-filter`;
  query(panel, ".nt-filter-label", HTMLLabelElement).htmlFor = filter.id;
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
    let matches = 0;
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
      toggle.append(icon(area.icon, "nt-area-icon"), text("nt-area-title", area.title), note, icon("expand_more", "nt-chevron"));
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
        for (const item of items) list.append(itemEntry(item));
        content.append(list);
      }
      li.append(head, content);
      areas.append(li);
    }
    body.replaceChildren(areas);
    if (q && matches === 0) body.append(text("nt-status", strings.noMatch(q), "p"));
    else if (!q && menu.areas.every((a) => a.planned)) body.prepend(text("nt-status", strings.noAccess(menu.role), "p"));
  }

  const entries = (): HTMLElement[] =>
    [...body.querySelectorAll<HTMLElement>(".nt-area-toggle, .nt-item")].filter((el) => el.offsetParent !== null);

  const openFrom = (el: Element | null, inNewTab: boolean): boolean => {
    const id = el?.closest<HTMLElement>(".nt-item")?.dataset.item;
    const item = menu?.areas.flatMap((a) => a.items).find((i) => i.id === id);
    if (item) host.open(item, inNewTab);
    return item !== undefined;
  };

  body.addEventListener("click", (ev) => {
    const target = ev.target as Element;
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
    if (ev.key !== "ArrowDown" && ev.key !== "ArrowUp") return;
    const all = entries();
    const i = all.indexOf(document.activeElement as HTMLElement);
    if (i < 0) return;
    ev.preventDefault();
    if (ev.key === "ArrowUp" && i === 0) filter.focus();
    else all[Math.min(Math.max(i + (ev.key === "ArrowDown" ? 1 : -1), 0), all.length - 1)]?.focus();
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

function itemEntry(item: MenuItem): HTMLLIElement {
  const li = document.createElement("li");
  const b = document.createElement("button");
  b.type = "button";
  b.className = "nt-item";
  b.dataset.item = item.id;
  b.append(icon(item.icon, "icon-sm nt-item-icon"), text("nt-item-title", item.title));
  if (!canWrite(item.rights)) {
    const badge = text("nt-badge", strings.readOnly);
    badge.title = strings.readOnlyTitle;
    b.append(badge);
  }
  li.append(b);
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
  return new Set(["base"]);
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

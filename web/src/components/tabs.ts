// The tabs of the app page (home.html): a vertical list on the left, one
// work area panel per tab on the right.
//
// Follows the WAI-ARIA tabs pattern with automatic activation:
//   ArrowUp/ArrowDown (ArrowLeft/ArrowRight where the list is horizontal,
//   on narrow screens)  move to the previous/next tab and show it
//   Home/End            first/last tab
//   Delete              close the focused tab
// Every tab has a close button (✕), for the mouse; "New tab" opens a tab
// with the new tab page (newtab.ts: main menu, favorites, dashboard).
// Closing the last tab leaves an empty work area with a "New tab" button.
//
// A menu point chosen on the new tab page turns that tab into the
// function's tab (funcview.ts), or opens it in a new tab.
//
// Every tab has a history of its own: going back (goBack(): the browser's
// Back button through backnav.ts, or "Menu" in a function's breadcrumb)
// shows what the tab showed before; a function tab without history goes
// back to the menu.
//
// Each tab keeps its own panel, so its content (and later its state) stays
// when another tab is shown. Which tabs are open, with their history, is
// remembered for this browser tab (sessionStorage), so a reload restores
// them; their content is rebuilt. When the role changes ("yawms:selection",
// menu.ts), every tab shows the menu and rights of the new role.

import { byId } from "../core/dom.ts";
import { invalidateMenu, type MenuItem } from "../core/menu.ts";
import { renderFunction } from "./funcview.ts";
import { messageBar } from "./messagebar.ts";
import { renderNewTab, type View } from "./newtab.ts";

/** All user-visible strings of the tabs, ready for the i18n catalog. */
const strings = {
  newTab: "New tab",
  close: (title: string) => `Close ${title}`,
  tooMany: (max: number) => `You can have at most ${max} tabs open. Close one first.`,
  openedInNewTab: (title: string) => `${title} opened in a new tab.`,
} as const;

/** What a tab shows: the new tab page, or a function of the main menu. */
type TabKind = "start" | "function";

/** What a tab shows at one point of its history. */
interface Content {
  kind: TabKind;
  /** The menu point of a function tab, e.g. "base.user". */
  item?: string;
  title: string;
  icon: string;
  /** What the function's view remembers, e.g. a list's filter (FunctionHost.saveState). */
  state?: unknown;
}

interface Tab extends Content {
  id: string;
  /** What the tab showed before, the latest last. */
  back: Content[];
}

interface Saved {
  tabs: Tab[];
  active: string;
}

export const maxTabs = 20;
/** Entries of a tab's history that are kept. */
const maxBack = 30;
/** Longest view state kept per history entry (JSON characters). */
const maxStateSize = 16_000;
const storageKey = "yawms.tabs";
/** A menu point id (server/internal/auth). */
const itemPattern = /^[a-z][a-zA-Z0-9]{0,39}\.[a-z][a-zA-Z0-9]{0,39}$/;
const narrow = window.matchMedia("(max-width: 720px)");

let tabs: Tab[] = [];
let active = "";
let nextId = 0;
const panels = new Map<string, HTMLElement>();
const views = new Map<string, View>();

let list: HTMLUListElement;
let area: HTMLElement;
let empty: HTMLElement;
let startTemplate: HTMLTemplateElement;
let functionTemplate: HTMLTemplateElement;

/** Sets up the tabs of the current page and restores the open ones. Call once. */
export function initTabs(): void {
  list = byId("tablist", HTMLUListElement);
  area = byId("main", HTMLElement);
  empty = byId("tab-empty", HTMLElement);
  startTemplate = byId("tab-start", HTMLTemplateElement);
  functionTemplate = byId("tab-function", HTMLTemplateElement);

  byId("tab-new", HTMLButtonElement).addEventListener("click", () => openTab(startTab()));
  byId("tab-empty-new", HTMLButtonElement).addEventListener("click", () => openTab(startTab()));
  list.addEventListener("keydown", onKey);
  list.addEventListener("click", (ev) => {
    const target = ev.target as Element;
    const close = target.closest<HTMLElement>(".tab-close");
    const tab = target.closest<HTMLElement>('[role="tab"]');
    if (close?.dataset.id) closeTab(close.dataset.id, false);
    else if (tab?.dataset.id) select(tab.dataset.id, true);
  });
  // Middle click closes, as in browsers.
  list.addEventListener("auxclick", (ev) => {
    const tab = (ev.target as Element).closest<HTMLElement>("[data-id]");
    if (ev.button === 1 && tab?.dataset.id) {
      ev.preventDefault();
      closeTab(tab.dataset.id, false);
    }
  });
  narrow.addEventListener("change", () => {
    setOrientation();
    tabElement(active)?.scrollIntoView({ block: "nearest", inline: "nearest" });
  });
  setOrientation();
  // Another role: other menu points and rights, in every tab.
  document.addEventListener("yawms:selection", () => {
    invalidateMenu();
    for (const v of views.values()) v.refresh();
  });

  const saved = restore();
  if (saved) {
    tabs = saved.tabs;
    for (const t of tabs) panels.set(t.id, createPanel(t));
    active = saved.active;
    render();
  } else {
    openTab(startTab(), { focus: false });
  }
}

function startContent(): Content {
  return { kind: "start", title: strings.newTab, icon: "tab" };
}

function functionContent(item: MenuItem): Content {
  return { kind: "function", item: item.id, title: item.title, icon: item.icon };
}

function contentOf(t: Tab): Content {
  const c: Content = t.item === undefined ? { kind: t.kind, title: t.title, icon: t.icon } : { kind: t.kind, item: t.item, title: t.title, icon: t.icon };
  if (t.state !== undefined) c.state = t.state;
  return c;
}

function startTab(): Tab {
  return { ...startContent(), id: newId(), back: [] };
}

function functionTab(item: MenuItem): Tab {
  return { ...functionContent(item), id: newId(), back: [] };
}

/**
 * Opens a new tab after the last one. It is shown, with the focus on it,
 * unless background is set. Returns false if too many tabs are open.
 */
function openTab(tab: Tab, { focus = true, background = false } = {}): boolean {
  if (tabs.length >= maxTabs) {
    messageBar.error(strings.tooMany(maxTabs));
    return false;
  }
  tabs.push(tab);
  panels.set(tab.id, createPanel(tab));
  if (!background) active = tab.id;
  render();
  save();
  if (focus && !background) tabElement(tab.id)?.focus();
  return true;
}

/** Shows something else in tab id, with back as its history. */
function replaceTab(id: string, next: Content, back: Content[]): void {
  const i = tabs.findIndex((t) => t.id === id);
  const panel = panels.get(id);
  if (i < 0 || !panel) return;
  const tab: Tab = { ...next, id, back: back.slice(-maxBack) };
  tabs[i] = tab;
  panel.replaceChildren();
  fill(panel, tab);
  render();
  save();
  views.get(id)?.focus();
}

/** Shows next in tab id; its current content goes into its history. */
function navigate(id: string, next: Content): void {
  const tab = tabs.find((t) => t.id === id);
  if (tab) replaceTab(id, next, [...tab.back, contentOf(tab)]);
}

/**
 * Goes back in tab id (default: the shown one): to what it showed before,
 * or from a function to the menu. Returns false if there is nothing to go
 * back to.
 */
export function goBack(id = active): boolean {
  const tab = tabs.find((t) => t.id === id);
  if (!tab) return false;
  const prev = tab.back.at(-1);
  if (prev) replaceTab(id, prev, tab.back.slice(0, -1));
  else if (tab.kind !== "start") replaceTab(id, startContent(), []);
  else return false;
  return true;
}

/** Loads the content of every tab again, e.g. on the Reload key. */
export function reloadTabs(): void {
  invalidateMenu();
  for (const v of views.values()) v.refresh();
}

/** Changes title and icon of tab, once its content knows them. */
function retitle(tab: Tab, title: string, icon: string): void {
  // A view replaced meanwhile (replaceTab) has no say any more.
  if (!tabs.includes(tab) || (tab.title === title && tab.icon === icon)) return;
  tab.title = title;
  tab.icon = icon;
  render();
  save();
}

function closeTab(id: string, fromKeyboard: boolean): void {
  const i = tabs.findIndex((t) => t.id === id);
  if (i < 0) return;
  const hadFocus = list.contains(document.activeElement);
  tabs.splice(i, 1);
  panels.get(id)?.remove();
  panels.delete(id);
  views.delete(id);
  if (active === id) {
    // Like browsers: the tab below, else the one above.
    active = tabs[Math.min(i, tabs.length - 1)]?.id ?? "";
  }
  render();
  save();
  if (fromKeyboard || hadFocus) {
    const next = tabElement(active);
    if (next) next.focus();
    else byId("tab-empty-new", HTMLButtonElement).focus();
  }
}

function select(id: string, focus: boolean): void {
  if (!tabs.some((t) => t.id === id)) return;
  active = id;
  render();
  save();
  if (focus) tabElement(id)?.focus();
}

function onKey(ev: KeyboardEvent): void {
  const tab = (ev.target as Element).closest<HTMLElement>('[role="tab"]');
  if (!tab?.dataset.id) return;
  const i = tabs.findIndex((t) => t.id === tab.dataset.id);
  const horizontal = narrow.matches;
  setOrientation();
  const prev = horizontal ? "ArrowLeft" : "ArrowUp";
  const next = horizontal ? "ArrowRight" : "ArrowDown";
  let to = -1;
  switch (ev.key) {
    case prev:
      to = (i - 1 + tabs.length) % tabs.length;
      break;
    case next:
      to = (i + 1) % tabs.length;
      break;
    case "Home":
      to = 0;
      break;
    case "End":
      to = tabs.length - 1;
      break;
    case "Delete":
      ev.preventDefault();
      closeTab(tab.dataset.id, true);
      return;
    default:
      return;
  }
  ev.preventDefault();
  select(tabs[to]!.id, true);
}

/** The list runs across on narrow screens (tabs.css), else down. */
function setOrientation(): void {
  list.setAttribute("aria-orientation", narrow.matches ? "horizontal" : "vertical");
}

/** Rebuilds the tab list and shows the active panel. */
function render(): void {
  setOrientation();
  list.replaceChildren();
  for (const t of tabs) {
    const selected = t.id === active;
    const li = document.createElement("li");
    li.className = "tab-item";
    li.setAttribute("role", "presentation");
    li.dataset.id = t.id;

    const tab = document.createElement("button");
    tab.type = "button";
    tab.className = "tab";
    tab.id = `tab-${t.id}`;
    tab.dataset.id = t.id;
    tab.setAttribute("role", "tab");
    tab.setAttribute("aria-selected", String(selected));
    tab.setAttribute("aria-controls", `panel-${t.id}`);
    tab.setAttribute("aria-keyshortcuts", "Delete");
    tab.tabIndex = selected ? 0 : -1;
    tab.title = t.title;
    const icon = document.createElement("span");
    icon.className = "icon";
    icon.setAttribute("aria-hidden", "true");
    icon.translate = false;
    icon.textContent = t.icon;
    const title = document.createElement("span");
    title.className = "tab-title";
    title.textContent = t.title;
    tab.append(icon, title);

    // Not inside the tab: a button must not contain another one. Keyboard
    // users close with Delete, so it is not in the tab order.
    const close = document.createElement("button");
    close.type = "button";
    close.className = "tab-close";
    close.dataset.id = t.id;
    close.tabIndex = -1;
    close.setAttribute("aria-label", strings.close(t.title));
    close.title = strings.close(t.title);
    const x = document.createElement("span");
    x.className = "icon icon-sm";
    x.setAttribute("aria-hidden", "true");
    x.translate = false;
    x.textContent = "close";
    close.append(x);

    li.append(tab, close);
    list.append(li);
  }
  for (const [id, panel] of panels) panel.hidden = id !== active;
  empty.hidden = tabs.length > 0;
  tabElement(active)?.scrollIntoView({ block: "nearest", inline: "nearest" });
}

function createPanel(t: Tab): HTMLElement {
  const panel = document.createElement("section");
  panel.className = "tabpanel";
  panel.id = `panel-${t.id}`;
  panel.setAttribute("role", "tabpanel");
  panel.setAttribute("aria-labelledby", `tab-${t.id}`);
  panel.tabIndex = 0;
  panel.hidden = true;
  area.append(panel);
  fill(panel, t);
  return panel;
}

/** Puts the content of tab t into its (empty) panel. */
function fill(panel: HTMLElement, t: Tab): void {
  if (t.kind === "function" && t.item) {
    views.set(
      t.id,
      renderFunction(panel, functionTemplate, t.item, {
        setTitle: (title, icon) => retitle(t, title, icon),
        back: () => goBack(t.id),
        state: t.state,
        saveState: (state) => {
          if (!tabs.includes(t)) return; // replaced meanwhile
          t.state = state;
          save();
        },
      }),
    );
    return;
  }
  views.set(
    t.id,
    renderNewTab(panel, startTemplate, {
      open: (item, inNewTab) => {
        if (!inNewTab) return navigate(t.id, functionContent(item));
        if (openTab(functionTab(item), { background: true })) messageBar.info(strings.openedInNewTab(item.title));
      },
    }),
  );
}

function tabElement(id: string): HTMLElement | null {
  return document.getElementById(`tab-${id}`);
}

function newId(): string {
  return `${Date.now().toString(36)}${(nextId++).toString(36)}`;
}

function save(): void {
  try {
    sessionStorage.setItem(storageKey, JSON.stringify({ tabs, active } satisfies Saved));
  } catch {
    // Storage full or disabled: the tabs just won't survive a reload.
  }
}

/** The tabs saved for this browser tab, if they are usable. */
function restore(): Saved | undefined {
  let raw: unknown;
  try {
    raw = JSON.parse(sessionStorage.getItem(storageKey) ?? "null");
  } catch {
    return undefined;
  }
  if (typeof raw !== "object" || raw === null || !Array.isArray((raw as Saved).tabs)) return undefined;
  const saved = raw as Saved;
  const valid = saved.tabs
    .filter((t) => typeof t?.id === "string" && /^[a-z0-9]{1,40}$/.test(t.id))
    .map((t): Tab | undefined => {
      const content = parseContent(t);
      if (!content) return undefined;
      const back = Array.isArray(t.back) ? t.back.map(parseContent).filter((c) => c !== undefined) : [];
      return { ...content, id: t.id, back: back.slice(-maxBack) };
    })
    .filter((t): t is Tab => t !== undefined)
    .slice(0, maxTabs);
  if (valid.length === 0) return undefined;
  const activeOk = valid.some((t) => t.id === saved.active);
  return { tabs: valid, active: activeOk ? saved.active : valid[0]!.id };
}

/** A tab's content as saved, if it is usable. */
function parseContent(raw: unknown): Content | undefined {
  if (typeof raw !== "object" || raw === null) return undefined;
  const c = raw as Partial<Content>;
  if (c.kind === "start") return startContent();
  // The title and icon are shown until the menu is loaded, then replaced.
  if (c.kind === "function" && typeof c.item === "string" && itemPattern.test(c.item)) {
    const title = typeof c.title === "string" && c.title.length <= 100 ? c.title : c.item;
    const icon = typeof c.icon === "string" && /^[a-z0-9_]{1,40}$/.test(c.icon) ? c.icon : "widgets";
    const out: Content = { kind: "function", item: c.item, title, icon };
    // A view's state is its own business; only its size is limited here.
    if (typeof c.state === "object" && c.state !== null && JSON.stringify(c.state).length <= maxStateSize) out.state = c.state;
    return out;
  }
  return undefined;
}

// The tabs of the app page (home.html): a vertical list on the left, one
// work area panel per tab on the right.
//
// Follows the WAI-ARIA tabs pattern with automatic activation:
//   ArrowUp/ArrowDown (ArrowLeft/ArrowRight where the list is horizontal,
//   on narrow screens)  move to the previous/next tab and show it
//   Home/End            first/last tab
//   Delete              close the focused tab
// Every tab has a close button (✕), for the mouse; "New tab" opens a tab
// with the new tab page (newtab.ts: main menu with the favorites, scratchpad, dashboard).
// Closing the last tab leaves an empty work area with a "New tab" button.
//
// A menu point chosen on the new tab page turns that tab into the
// function's tab (funcview.ts), or opens it in a new tab; so does an object
// of the scratchpad, as a record tab (recordview.ts). Back from such a
// record tab leads to the new tab page again.
//
// The command bar (commandbar.ts) opens a function, with a search text
// prefilled, or an object of the scratchpad through openFunction() and
// openObject(): in the shown tab if it is a new tab page, else in a new tab.
// A function of the list to run there (-e) goes to the list once, when it
// is shown; it is not saved with the tabs, so a reload does not run it again.
//
// Every tab has a history of its own: going back (goBack(): the browser's
// Back button through backnav.ts, or "Menu" in a function's breadcrumb)
// shows what the tab showed before; a function tab without history goes
// back to the menu.
//
// A record opened from a list can get a sub-tab of the list's tab
// (recordview.ts): it is listed indented right under the list's tab, after
// the list's other sub-tabs, and closes with it. Going back from a sub-tab
// shows its list. If the list's tab moves on to something else, its
// sub-tabs stay, as tabs of their own.
//
// A related list (related.ts: e.g. the devices of a device type) popped out
// of a detail panel gets a sub-tab too ("related"), and so does a record
// opened from a related list (a record tab of another list than its
// parent's). Sub-tabs are one level deep: what a sub-tab opens becomes a
// sub-tab of the same list's tab.
//
// A function can open parts of what it shows in sub-tabs ("part"), e.g. a
// property of a collection (collections.ts): they hand their result back to
// the function's tab. Closing a tab whose view has unsaved changes asks
// first.
//
// A deep link to a record (core/deeplink.ts) opens it in a sub-tab of a tab
// with its list, else in a tab of its own.
//
// The rail can be collapsed to its icons (initCollapse); it then opens over
// the work area while hovered.
//
// Each tab keeps its own panel, so its content (and later its state) stays
// when another tab is shown. Which tabs are open, with their history, is
// remembered for this browser tab (sessionStorage), so a reload restores
// them; their content is rebuilt. When the role changes ("yawms:selection",
// menu.ts), every tab shows the menu and rights of the new role.

import type { RecordLink } from "../core/deeplink.ts";
import { byId } from "../core/dom.ts";
import { invalidateMenu, type MenuItem } from "../core/menu.ts";
import type { ScratchpadEntry } from "../core/scratchpad.ts";
import type { YawmsRecord } from "../grid/record.ts";
import type { Row } from "../grid/types.ts";
import { renderCollectionPart } from "./collections.ts";
import { type OpenPart, renderFunction } from "./funcview.ts";
import type { ListRun, OpenRecord } from "./listview.ts";
import { messageBar } from "./messagebar.ts";
import { renderNewTab, type View } from "./newtab.ts";
import { maxSelection, renderRecordTab, type RecordState } from "./recordview.ts";
import type { PartDelivery } from "./collections.ts";
import { type OpenRelated, renderRelatedTab, sameScope, type Scope, scopeTitle } from "./related.ts";

/** All user-visible strings of the tabs, ready for the i18n catalog. */
const strings = {
  newTab: "New tab",
  close: (title: string) => `Close ${title}`,
  subTab: (title: string, list: string) => `${title} (in ${list})`,
  inList: (list: string) => `Sub-tab of ${list}`,
  linked: "Record",
  collapseRail: "Collapse the tab bar",
  expandRail: "Keep the tab bar open",
  collapse: "Collapse",
  keepOpen: "Keep open",
  tooMany: (max: number) => `You can have at most ${max} tabs open. Close one first.`,
  openedInNewTab: (title: string) => `${title} opened in a new tab.`,
  discard: "Discard the changes?",
} as const;

/** What a tab shows: the new tab page, a function of the main menu, one record of a list, a related list of a record, or a part of what a function shows. */
type TabKind = "start" | "function" | "record" | "related" | "part";

/** What a tab shows at one point of its history. */
interface Content {
  kind: TabKind;
  /** The menu point of a function tab, e.g. "base.user"; of a record tab, its list. */
  item?: string;
  /** The record of a record tab; the key of a part. */
  record?: string;
  /** What a related tab shows of its list (item): the records that refer to one record. */
  scope?: Scope;
  title: string;
  icon: string;
  /** What the function's view remembers, e.g. a list's filter (FunctionHost.saveState). */
  state?: unknown;
}

interface Tab extends Content {
  id: string;
  /** What the tab showed before, the latest last. */
  back: Content[];
  /** A sub-tab: the id of the list's tab it belongs to. */
  parent?: string;
}

const recordIcon = "description";
const relatedIcon = "table_rows";

interface Saved {
  tabs: Tab[];
  active: string;
}

export const maxTabs = 20;
/** Entries of a tab's history that are kept. */
const maxBack = 30;
/** Longest view state kept per history entry (JSON characters). */
const maxStateSize = 16_000;
/** The same for a record tab, which keeps the selected records. */
const maxRecordStateSize = 80_000;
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
let recordTemplate: HTMLTemplateElement;

/**
 * Sets up the tabs of the current page and restores the open ones; link (a
 * deep link the page was opened with) opens its record too. Call once.
 */
export function initTabs(link?: RecordLink): void {
  list = byId("tablist", HTMLUListElement);
  area = byId("main", HTMLElement);
  empty = byId("tab-empty", HTMLElement);
  startTemplate = byId("tab-start", HTMLTemplateElement);
  functionTemplate = byId("tab-function", HTMLTemplateElement);
  recordTemplate = byId("tab-record", HTMLTemplateElement);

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

  // Collections were changed (collections.ts): other menu points and fields.
  document.addEventListener("yawms:definitions", (ev) => {
    const origin = (ev as CustomEvent<Element>).detail;
    invalidateMenu();
    for (const [id, v] of views) {
      const panel = panels.get(id);
      const editing = [...(panel?.querySelectorAll("yawms-record") ?? [])].some((r) => (r as YawmsRecord).dirty);
      if (!editing && !panel?.contains(origin)) v.refresh();
    }
  });

  initCollapse();

  const saved = restore();
  if (saved) {
    tabs = saved.tabs;
    for (const t of tabs) panels.set(t.id, createPanel(t));
    active = saved.active;
    render();
  } else if (!link) {
    openTab(startTab(), { focus: false });
  }
  if (link) openLinked(link);
}

/**
 * Opens the record of a deep link: the tab that shows it already, else a
 * sub-tab of a tab with its list, else a tab of its own.
 */
function openLinked(link: RecordLink): void {
  const open = tabs.find((t) => t.kind === "record" && t.item === link.list && t.record === link.id);
  if (open) {
    select(open.id, false);
    return;
  }
  const list = tabs.find((t) => t.kind === "function" && t.item === link.list);
  if (list) {
    openSubTab(list.id, { id: link.id, title: strings.linked, selection: [] });
    return;
  }
  openTab({ kind: "record", item: link.list, record: link.id, title: strings.linked, icon: recordIcon, state: {}, id: newId(), back: [] }, { focus: false });
}

// --- Collapsing the tab rail ---

const collapsedKey = "yawms.tabs.collapsed";

/** How long the pointer rests on the collapsed rail before it opens (passing over it does nothing). */
const railOpenDelay = 250;

/**
 * The button at the foot of the rail collapses it to its icons (remembered
 * in this browser). A collapsed rail opens over the work area while the
 * pointer is on it (after railOpenDelay: class rail-open) or the keyboard
 * focus is in it (tabs.css). Width and content switch together, so the
 * rail never shows its full content squeezed into the narrow column.
 */
function initCollapse(): void {
  const button = byId("tab-collapse", HTMLButtonElement);
  const workspace = list.closest<HTMLElement>(".workspace");
  const rail = list.closest<HTMLElement>(".tabrail");
  let openTimer = 0;
  rail?.addEventListener("pointerenter", () => {
    clearTimeout(openTimer);
    openTimer = window.setTimeout(() => rail.classList.add("rail-open"), railOpenDelay);
  });
  rail?.addEventListener("pointerleave", () => {
    clearTimeout(openTimer);
    rail.classList.remove("rail-open");
  });
  const set = (collapsed: boolean) => {
    workspace?.classList.toggle("rail-collapsed", collapsed);
    // A toggle: the label stays, aria-pressed tells the state.
    button.setAttribute("aria-pressed", String(collapsed));
    button.title = collapsed ? strings.expandRail : strings.collapseRail;
    const ic = button.querySelector(".icon");
    if (ic) ic.textContent = collapsed ? "keyboard_double_arrow_right" : "keyboard_double_arrow_left";
    const label = button.querySelector(".tab-collapse-label"); // visible only, aria-hidden
    if (label) label.textContent = collapsed ? strings.keepOpen : strings.collapse;
  };
  let collapsed = false;
  try {
    collapsed = localStorage.getItem(collapsedKey) === "1";
  } catch {
    // Storage disabled: start open.
  }
  set(collapsed);
  button.addEventListener("click", () => {
    collapsed = !collapsed;
    set(collapsed);
    try {
      localStorage.setItem(collapsedKey, collapsed ? "1" : "0");
    } catch {
      // Not remembered, then.
    }
  });
}

function startContent(): Content {
  return { kind: "start", title: strings.newTab, icon: "tab" };
}

function functionContent(item: MenuItem): Content {
  return { kind: "function", item: item.id, title: item.title, icon: item.icon };
}

/** A record tab with an object of the scratchpad. */
function objectContent(entry: ScratchpadEntry): Content {
  return { kind: "record", item: entry.list, record: entry.id, title: entry.code || strings.linked, icon: recordIcon, state: {} };
}

/** Function tabs (ids) whose list runs a function of its own on some objects when shown next (the command bar's -e); not saved with the tabs. */
const runOnce = new Map<string, ListRun>();

/**
 * Opens the function item, with state for its view (e.g. { search } to
 * prefill a list's simple search): in the shown tab if it is a new tab
 * page, else in a new tab. The focus goes into it. With run, its list runs
 * that function of its own on the records given, once.
 */
export function openFunction(item: MenuItem, state?: unknown, run?: ListRun): void {
  show(state === undefined ? functionContent(item) : { ...functionContent(item), state }, run);
}

/** Opens an object of the scratchpad, like openFunction(). */
export function openObject(entry: ScratchpadEntry): void {
  show(objectContent(entry));
}

function show(content: Content, run?: ListRun): void {
  const shown = tabs.find((t) => t.id === active);
  if (shown?.kind === "start") {
    if (run) runOnce.set(shown.id, run);
    return navigate(shown.id, content);
  }
  const tab: Tab = { ...content, id: newId(), back: [] };
  if (run) runOnce.set(tab.id, run);
  if (openTab(tab, { focus: false })) views.get(tab.id)?.focus();
  else runOnce.delete(tab.id);
}

function contentOf(t: Tab): Content {
  const c: Content = t.item === undefined ? { kind: t.kind, title: t.title, icon: t.icon } : { kind: t.kind, item: t.item, title: t.title, icon: t.icon };
  if (t.record !== undefined) c.record = t.record;
  if (t.scope !== undefined) c.scope = { ...t.scope };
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
function openTab(tab: Tab, { focus = true, background = false, at = tabs.length } = {}): boolean {
  if (tabs.length >= maxTabs) {
    messageBar.error(strings.tooMany(maxTabs));
    return false;
  }
  tabs.splice(at, 0, tab);
  panels.set(tab.id, createPanel(tab));
  if (!background) active = tab.id;
  render();
  save();
  if (focus && !background) tabElement(tab.id)?.focus();
  return true;
}

function recordState(record: OpenRecord): RecordState {
  return {
    ...(record.selection.length > 1 ? { selection: record.selection.slice(0, maxSelection) } : {}),
    ...(record.edit ? { edit: true } : {}),
  };
}

/**
 * Opens record in a sub-tab of tab parentId, after the list's other
 * sub-tabs, and shows it; edit: in edit mode. The record is of the tab's
 * list, or of record.list (a related list). A sub-tab of the list that has
 * the record already is shown instead, with the new selection (if one is
 * given, or edit) unless its record is being edited.
 */
function openSubTab(parentId: string, record: OpenRecord): void {
  const parent = tabs.find((t) => t.id === parentId);
  const item = record.list ?? parent?.item;
  if (!parent || !item) return;
  const state = recordState(record);
  const open = tabs.find((t) => t.parent === parentId && t.kind === "record" && t.item === item && t.record === record.id);
  if (open) {
    select(open.id, true);
    if (record.selection.length > 1 || record.edit) {
      open.state = state;
      save();
      views.get(open.id)?.refresh(); // keeps a record being edited as it is
    }
    return;
  }
  openChild(parentId, { kind: "record", item, record: record.id, title: record.title, icon: recordIcon, state, id: newId(), back: [] });
}

/** Opens tab as a sub-tab of tab parentId, after its other sub-tabs; without that tab, as a tab of its own. */
function openChild(parentId: string | undefined, tab: Tab): void {
  const parent = tabs.find((t) => t.id === parentId);
  if (!parent) {
    openTab(tab);
    return;
  }
  tab.parent = parent.id;
  let at = tabs.indexOf(parent) + 1;
  while (tabs[at]?.parent === parent.id) at++;
  openTab(tab, { at });
}

/** The tab what tab from opens becomes a sub-tab of: from itself (a list), or the list's tab of a sub-tab. */
function parentFor(from: Tab): string | undefined {
  return from.kind === "function" ? from.id : from.parent;
}

/** Opens record from tab from (a sub-tab, see parentFor); a record of from's list unless record.list says otherwise. */
function openRecordFrom(from: Tab, record: OpenRecord): void {
  // Of from's list, not of the parent's (they differ for a related list).
  const item = record.list ?? from.item;
  if (!item) return;
  const parentId = parentFor(from);
  if (parentId && tabs.some((t) => t.id === parentId)) {
    openSubTab(parentId, { ...record, list: item });
    return;
  }
  openTab({ kind: "record", item, record: record.id, title: record.title, icon: recordIcon, state: recordState(record), id: newId(), back: [] });
}

/**
 * Opens a related list from tab from in a sub-tab (see parentFor), with the
 * filter and layout it had. A sub-tab with the same related list is shown
 * instead, with the new filter and layout, unless a record is being edited
 * there.
 */
/** Related tabs (ids) that start a new record, or a copy of a row, when shown next (OpenRelated.create); not saved with the tabs. */
const startNew = new Map<string, true | Row>();

function openRelatedFrom(from: Tab, rel: OpenRelated): void {
  const parentId = parentFor(from);
  const open = tabs.find(
    (t) => t.kind === "related" && t.parent === parentId && t.item === rel.list && t.scope !== undefined && sameScope(t.scope, rel.scope),
  );
  if (open) {
    select(open.id, true);
    const editing = [...(panels.get(open.id)?.querySelectorAll("yawms-record") ?? [])].some((r) => (r as YawmsRecord).dirty);
    if (!editing) {
      open.state = rel.state;
      if (rel.create) startNew.set(open.id, rel.copyOf ?? true);
      save();
      views.get(open.id)?.refresh();
    }
    return;
  }
  const id = newId();
  if (rel.create) startNew.set(id, rel.copyOf ?? true);
  openChild(parentId, {
    kind: "related",
    item: rel.list,
    scope: { ...rel.scope },
    title: scopeTitle(rel.title, rel.scope),
    icon: relatedIcon,
    state: rel.state,
    id,
    back: [],
  });
}

/** Shows something else in tab id, with back as its history. Its sub-tabs become tabs of their own. */
function replaceTab(id: string, next: Content, back: Content[]): void {
  const i = tabs.findIndex((t) => t.id === id);
  const panel = panels.get(id);
  if (i < 0 || !panel) return;
  const tab: Tab = { ...next, id, back: back.slice(-maxBack) };
  for (const t of tabs) if (t.parent === id) delete t.parent;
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
  // A record or related list goes back to its list, unless it was opened in
  // this tab from the new tab page (the scratchpad).
  if ((tab.kind === "record" || tab.kind === "related" || tab.kind === "part") && (tab.parent || tab.back.length === 0)) {
    showList(tab);
    return true;
  }
  const prev = tab.back.at(-1);
  if (prev) replaceTab(id, prev, tab.back.slice(0, -1));
  else if (tab.kind !== "start") replaceTab(id, startContent(), []);
  else return false;
  return true;
}

/**
 * From sub-tab t to its list: the list's tab, or (without one) the list in
 * t: the record's list, or for a related list the list of the record it
 * belongs to.
 */
function showList(t: Tab): void {
  if (t.parent && tabs.some((x) => x.id === t.parent)) {
    select(t.parent, true);
    return;
  }
  const item = t.kind === "related" ? t.scope?.list : t.item;
  if (item) replaceTab(t.id, { kind: "function", item, title: item, icon: "widgets" }, []);
}

/** The tab of sub-tab t's list, if it is open. */
function parentOf(t: Tab): Tab | undefined {
  return t.parent ? tabs.find((p) => p.id === t.parent) : undefined;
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

/** Closes tab id, with its sub-tabs; unless force, it asks first if one of them has unsaved changes. Returns false if the user said no. */
function closeTab(id: string, fromKeyboard: boolean, force = false): boolean {
  const i = tabs.findIndex((t) => t.id === id);
  if (i < 0) return true;
  const hadFocus = list.contains(document.activeElement);
  const parent = tabs[i]!.parent;
  const gone = new Set([id, ...tabs.filter((t) => t.parent === id).map((t) => t.id)]);
  if (!force && [...gone].some((g) => views.get(g)?.dirty === true) && !window.confirm(strings.discard)) return false;
  tabs = tabs.filter((t) => !gone.has(t.id));
  for (const g of gone) {
    panels.get(g)?.remove();
    panels.delete(g);
    views.delete(g);
    runOnce.delete(g);
  }
  if (gone.has(active)) {
    // A sub-tab: back to its list. Else like browsers: the tab below, else the one above.
    active = parent && tabs.some((t) => t.id === parent) ? parent : (tabs[Math.min(i, tabs.length - 1)]?.id ?? "");
  }
  render();
  save();
  if (fromKeyboard || hadFocus) {
    const next = tabElement(active);
    if (next) next.focus();
    else byId("tab-empty-new", HTMLButtonElement).focus();
  }
  return true;
}

/** The part sub-tabs of tab id. */
function partsOf(id: string): Tab[] {
  return tabs.filter((t) => t.parent === id && t.kind === "part");
}

/** Opens part as a sub-tab of tab from; the sub-tab with its key, if there is one, is shown instead. */
function openPartFrom(from: Tab, part: OpenPart): void {
  const open = partsOf(from.id).find((t) => t.record === part.key);
  if (open) {
    select(open.id, true);
    views.get(open.id)?.focus();
    return;
  }
  openChild(from.id, { kind: "part", item: from.item!, record: part.key, title: part.title, icon: part.icon, state: part.state, id: newId(), back: [] });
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
    const parent = t.parent ? tabs.find((p) => p.id === t.parent) : undefined;
    const li = document.createElement("li");
    li.className = parent ? "tab-item tab-sub" : "tab-item";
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
    tab.title = parent ? strings.subTab(t.title, parent.title) : t.title;
    // The list a sub-tab belongs to, for screen readers too.
    if (parent) tab.setAttribute("aria-description", strings.inList(parent.title));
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
        openRecord: (record) => {
          if (tabs.includes(t)) openSubTab(t.id, record);
        },
        openRelated: (rel) => {
          if (tabs.includes(t)) openRelatedFrom(t, rel);
        },
        openPart: (part) => {
          if (tabs.includes(t)) openPartFrom(t, part);
        },
        takeRun: () => {
          const run = runOnce.get(t.id);
          runOnce.delete(t.id);
          return run;
        },
        parts: {
          dirty: () => partsOf(t.id).some((p) => views.get(p.id)?.dirty === true),
          close: () => {
            for (const p of partsOf(t.id)) closeTab(p.id, false, true);
          },
        },
      }),
    );
    return;
  }
  if (t.kind === "part" && t.item && t.record) {
    views.set(
      t.id,
      renderCollectionPart(panel, recordTemplate, {
        get state() {
          return t.state;
        },
        saveState: (state) => {
          if (!tabs.includes(t)) return;
          t.state = state;
          save();
        },
        get backTitle() {
          return parentOf(t)?.title;
        },
        toList: () => showList(t),
        close: () => {
          if (!tabs.includes(t)) return;
          closeTab(t.id, false, true);
          const next = views.get(active);
          if (next) next.focus();
          else byId("tab-empty-new", HTMLButtonElement).focus();
        },
        deliver: (result) => {
          const target = t.parent ? panels.get(t.parent) : undefined;
          if (!target) return undefined;
          const detail: PartDelivery = { panel: target, result };
          document.dispatchEvent(new CustomEvent<PartDelivery>("yawms:part", { detail }));
          return detail.answer;
        },
      }),
    );
    return;
  }
  if (t.kind === "record" && t.item && t.record) {
    views.set(
      t.id,
      renderRecordTab(panel, recordTemplate, t.item, t.record, {
        setRecord: (id, title) => {
          if (!tabs.includes(t) || (t.record === id && t.title === title)) return;
          t.record = id;
          t.title = title;
          render();
          save();
        },
        toList: () => showList(t),
        // A record of a related list: Back leads to the list it was opened from.
        get backTitle() {
          const p = parentOf(t);
          return p && p.item !== t.item ? p.title : undefined;
        },
        openRecord: (record) => {
          if (tabs.includes(t)) openRecordFrom(t, record);
        },
        openRelated: (rel) => {
          if (tabs.includes(t)) openRelatedFrom(t, rel);
        },
        get state() {
          return t.state;
        },
        close: () => {
          if (!tabs.includes(t)) return;
          closeTab(t.id, false);
          // The focus was in the closed panel: on to what is shown now, e.g. the list.
          const next = views.get(active);
          if (next) next.focus();
          else byId("tab-empty-new", HTMLButtonElement).focus();
        },
        saveState: (state) => {
          if (!tabs.includes(t)) return;
          t.state = state;
          save();
        },
      }),
    );
    return;
  }
  if (t.kind === "related" && t.item && t.scope) {
    views.set(
      t.id,
      renderRelatedTab(panel, recordTemplate, t.item, t.scope, {
        setTitle: (title, icon) => retitle(t, title, icon),
        toList: () => showList(t),
        get backTitle() {
          return parentOf(t)?.title;
        },
        get state() {
          return t.state;
        },
        saveState: (state) => {
          if (!tabs.includes(t)) return;
          t.state = state;
          save();
        },
        takeNew: () => {
          const n = startNew.get(t.id);
          startNew.delete(t.id);
          return n;
        },
        openRecord: (record) => {
          if (tabs.includes(t)) openRecordFrom(t, record);
        },
        openRelated: (rel) => {
          if (tabs.includes(t)) openRelatedFrom(t, rel);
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
      openObject: (entry, inNewTab) => {
        const content = objectContent(entry);
        if (!inNewTab) return navigate(t.id, content);
        if (openTab({ ...content, id: newId(), back: [] }, { background: true })) messageBar.info(strings.openedInNewTab(content.title));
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
      if (content.kind === "record" || content.kind === "related" || content.kind === "part") {
        // A sub-tab, if its list's tab comes before it.
        const tab: Tab = { ...content, id: t.id, back: [] };
        if (typeof t.parent === "string") tab.parent = t.parent;
        return tab;
      }
      const back = Array.isArray(t.back) ? t.back.map(parseContent).filter((c) => c !== undefined) : [];
      return { ...content, id: t.id, back: back.slice(-maxBack) };
    })
    .filter((t): t is Tab => t !== undefined)
    .slice(0, maxTabs);
  for (const [i, t] of valid.entries()) {
    if (t.parent === undefined) continue;
    const p = valid.findIndex((x) => x.id === t.parent);
    // Right after the list's tab or its other sub-tabs, as openChild puts it.
    const ok = p >= 0 && p < i && valid[p]!.kind === "function" && valid.slice(p + 1, i).every((x) => x.parent === t.parent);
    if (!ok) delete t.parent;
  }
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
  if (c.kind === "record" && typeof c.item === "string" && itemPattern.test(c.item) && typeof c.record === "string" && c.record.length > 0 && c.record.length <= 200) {
    const title = typeof c.title === "string" && c.title.length <= 200 ? c.title : c.record;
    const out: Content = { kind: "record", item: c.item, record: c.record, title, icon: recordIcon };
    // The selection it was opened with (recordview.ts): up to maxSelection records.
    if (typeof c.state === "object" && c.state !== null && JSON.stringify(c.state).length <= maxRecordStateSize) out.state = c.state;
    return out;
  }
  if (c.kind === "part" && typeof c.item === "string" && itemPattern.test(c.item) && typeof c.record === "string" && c.record.length <= 200) {
    if (typeof c.state !== "object" || c.state === null || JSON.stringify(c.state).length > maxRecordStateSize) return undefined;
    const title = typeof c.title === "string" && c.title.length <= 200 ? c.title : c.item;
    const icon = typeof c.icon === "string" && /^[a-z0-9_]{1,40}$/.test(c.icon) ? c.icon : "edit_note";
    return { kind: "part", item: c.item, record: c.record, title, icon, state: c.state };
  }
  if (c.kind === "related" && typeof c.item === "string" && itemPattern.test(c.item)) {
    const scope = parseScope(c.scope);
    if (!scope) return undefined;
    const title = typeof c.title === "string" && c.title.length <= 300 ? c.title : c.item;
    const icon = typeof c.icon === "string" && /^[a-z0-9_]{1,40}$/.test(c.icon) ? c.icon : relatedIcon;
    const out: Content = { kind: "related", item: c.item, scope, title, icon };
    if (typeof c.state === "object" && c.state !== null && JSON.stringify(c.state).length <= maxStateSize) out.state = c.state;
    return out;
  }
  return undefined;
}

/** A related tab's scope as saved, if it is usable. */
function parseScope(raw: unknown): Scope | undefined {
  if (typeof raw !== "object" || raw === null) return undefined;
  const s = raw as Partial<Scope>;
  if (typeof s.field !== "string" || !/^[a-zA-Z][a-zA-Z0-9_]{0,39}$/.test(s.field)) return undefined;
  if (typeof s.value !== "string" || s.value.length === 0 || s.value.length > 200) return undefined;
  if (typeof s.list !== "string" || !itemPattern.test(s.list)) return undefined;
  const label = typeof s.label === "string" && s.label.length <= 300 ? s.label : s.value;
  const out: Scope = { field: s.field, value: s.value, label, list: s.list };
  if (s.with !== undefined) {
    if (typeof s.with !== "object" || s.with === null) return undefined;
    const entries = Object.entries(s.with);
    if (entries.length > 5) return undefined;
    out.with = {};
    for (const [k, v] of entries) {
      if (!/^[a-zA-Z][a-zA-Z0-9_]{0,39}$/.test(k) || typeof v !== "string" || v.length === 0 || v.length > 200) return undefined;
      out.with[k] = v;
    }
  }
  return out;
}

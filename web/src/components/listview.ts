// A function of the main menu that is an object list: the filter bar, the
// grid and the detail panel (src/grid/), on the session's list API
// (GET /api/list/{id}/meta etc., server/internal/child/lists.go).
//
//   ┌ toolbar: Refresh▾ · search · Filter▾ · View · Edit · New · Delete · Functions┐
//   │ filter chips (if any), the filter editor (when open)                │
//   │ ┌ grid: Columns · grouping · Views ─┐ ┃ ┌ detail panel ───────────┐ │
//   │ │                                   │ ┃ │ ↑↓ 2/5 KEY  [✎][⤴][⧉][✕] │ │
//   └─┴───────────────────────────────────┴─┸─┴─────────────────────────┴─┘
//
// Single click selects a row (and shows it in the panel if that is open),
// double-click or Enter opens it: in the panel, or in a sub-tab
// (recordview.ts) if the user's setting "Always open records in a sub-tab"
// is on; the panel's pop-out button moves the record there too. While
// several rows are selected, the panel goes through them ("2/5")
// and offers "Save for all". The panel can be resized with the separator
// (mouse or ArrowLeft/ArrowRight). On narrow screens it covers the grid.
//
// A right-click on a row (or the menu key) opens its menu: Copy cell, Copy
// the selected rows (with the column titles, to paste into Excel), View,
// Edit, New as copy (its values, but a new code), Delete the selected rows,
// Get link, Add to scratchpad. The row is selected first, unless it is part of the selection.
//
// New with one row selected starts with its values, but not its unique
// fields (meta.unique, e.g. the code), like New as copy.
//
// Functions (the toolbar's last button, in every list) offers the list's
// actions for one selected row (e.g. Set password; run in the detail panel),
// and those for all selected rows (RecordAction.multi, e.g. Recalculate max.
// quantity; also in the row menu), run one after the other with the progress
// and the result in the message bar (multiaction.ts); copying the selected
// rows, and the host's own functions. The command bar can run one of the
// list's actions too (-e, ListHost.run): once the list is shown, on the
// records it looked up by their key fields (findObjects), a single one in
// the detail panel, those for several records on all of them; and the
// standard function set (setvalue.ts), which saves values in each of them
// like Save for all. A host can also
// show the rows in a panel of its own instead of the record form
// (ListHost.panel): "Collections" does both (collections.ts).
//
// Saves and deletes are announced (announceChange), so other tabs of the
// same list (and its sub-tabs) show them.
//
// Under the fields, the detail panel has a tab per related list (e.g. the
// devices of a device type, related.ts), closed and not loaded until the
// user opens one; before them, the record's comments and documents (notes.ts). A list can itself be such a related list in a sub-tab:
// renderList with a scope shows only the records of one record (e.g.
// deviceType = FORKLIFT), on top of the user's filter; New starts with the
// scope's field set.
//
// Filter (with the history time), sort, grouping, columns (order, widths,
// totals, frozen ones), the open record and the auto-refresh interval are
// the view's state: the tab keeps it
// (FunctionHost.saveState), so Back and Reload restore it.
//
// The layout can be saved as a named view and the filter as a named
// filter, for the user or for everyone (viewmenu.ts: the Views button in
// the grid's group bar and the arrow next to Filter). Loading a view builds
// the list view anew with it. Saving a filter or a view, and loading a
// filter, add the command that opens the list that way to the command bar's
// history
// ("base.device -v compact -f open"); not in a list limited to a record.
//
// Every load is reported in the status bar (rows, time); saves and deletes
// as messages, green or red.
//
// Auto-refresh (the arrow of the Refresh button) reloads the list every 1,
// 5 or 15 minutes while it is
// visible; a refresh missed while the tab or the window was hidden runs when
// it is shown again. A record being edited is never reloaded.

import { api, errorCode } from "../core/api.ts";
import { setFunction } from "../core/command.ts";
import { recordLink } from "../core/deeplink.ts";
import { recordCommand } from "../core/history.ts";
import { chosenCompany } from "../core/session.ts";
import { applyPart, type ListState, refOf, type SavedKind, type SavedView } from "../core/viewstate.ts";
import "../grid/filterbar.ts";
import "../grid/grid.ts";
import "../grid/record.ts";
import type { YawmsFilterBar } from "../grid/filterbar.ts";
import { conditionsFor, withConditions } from "../grid/filter.ts";
import type { YawmsGrid } from "../grid/grid.ts";
import { formatCount, formatTime, mltextShown } from "../grid/format.ts";
import { contentLanguage, effectiveTimeZone, formatDecimal, preferences } from "../grid/prefs.ts";
import { copyText } from "../grid/clipboard.ts";
import { iconButton, type MenuEntry, openMenu, separator } from "../grid/popup.ts";
import { actionRefusal, recordName, saveConfirmed, type SelectionRef, type YawmsRecord } from "../grid/record.ts";
import {
  type CompletedStep,
  DataError,
  type DataSource,
  type FilterCondition,
  type FilterGroup,
  type FilterNode,
  type HistoryResult,
  type ListMeta,
  type RecordAction,
  type Row,
  type RuleViolation,
  type ActionResult,
  type SaveResult,
  type Scalar,
  type Target,
  type Use,
} from "../grid/types.ts";
import { actionDialogs } from "./actiondialogs.ts";
import { conditionFields, listFields } from "./conditions.ts";
import { type MessageAction, messageBar } from "./messagebar.ts";
import { logOpener, logTabs } from "./logs.ts";
import { strings as multiStrings, outcomeMessage, runOnRows } from "./multiaction.ts";
import { hasValue, type SetValue, valueFor } from "./setvalue.ts";
import { followNotes, noteEvents, noteTabs } from "./notes.ts";
import { diagramTabs } from "./workflowdiagramview.ts";
import { workflowTabs } from "./workflows.ts";
import { type OpenRelated, relatedTabs, type Scope, scopedFields, scopedLimits, scopedSource, scopeTitle } from "./related.ts";
import { putOnScratchpad, scratchpadObject } from "./scratchpad.ts";
import { withCompleted } from "./taskmessage.ts";
import { announceTasks, tasksEvent } from "./tasks.ts";
import { savedMenus } from "./viewmenu.ts";

const strings = {
  view: "View",
  viewHint: "Open the selected rows, the first one shown, the others with ↑ ↓",
  edit: "Edit",
  editHint: "Edit the selected rows: the first one shown; Save for all changes them all",
  newRecord: "New",
  newHint: "Create a new record",
  copy: "Copy",
  copyHint: "Create a new record with the values of the selected row",
  refresh: "Refresh",
  refreshHint: "Load the list again",
  refreshedAt: (t: string) => `Load the list again (last loaded ${t})`,
  auto: "Auto-refresh",
  autoOff: "Off",
  autoEvery: (m: number) => (m === 1 ? "Every minute" : `Every ${m} minutes`),
  autoBadge: (m: number) => `${m}m`,
  autoHint: "Auto-refresh: off",
  autoOn: (m: number) => `Auto-refresh: every ${m === 1 ? "minute" : `${m} minutes`}`,
  loaded: (list: string, rows: string, s: string) => `${list}: ${rows} loaded in ${s} s.`,
  loadedAsOf: (list: string, rows: string, s: string, t: string) => `${list} as of ${t}: ${rows} loaded in ${s} s.`,
  rows: (n: number) => (n === 1 ? "1 row" : `${formatCount(n)} rows`),
  problem: (name: string, message: string) => `${name}: ${message}`,
  delete: "Delete",
  deleteHint: "Delete the selected rows",
  deleteConfirm: (n: number, list: string, history: boolean) =>
    `Delete ${n} selected ${n === 1 ? "record" : "records"} of ${list}? Their comments and documents go with them. This cannot be undone${history ? "; the history keeps their last state" : ""}.`,
  deleted: (name: string) => `${name} deleted.`,
  deletedN: (n: number) => `${n} deleted.`,
  notDeleted: (name: string, why: string) => `${name} not deleted: ${why}`,
  inUse: (uses: string) => `still used by ${uses}.`,
  locked: "it cannot be deleted.",
  lastAdmin: "it is the last administrator.",
  changedMeanwhile: "changed by someone else meanwhile; refresh and check it.",
  deleteFailed: "the server refused.",
  notChanged: "it cannot be changed.",
  gone: "it no longer exists.",
  notAllowed: "your role may not do this.",
  asOfReadOnly: "The list shows a past state: nothing can be created, changed or deleted.",
  resizePanel: "Resize the detail panel",
  network: "Cannot reach the server. Check your connection and try again.",
  failed: "The list could not be loaded. Try again later.",
  forbidden: "Your role has no access to this list.",
  sessionEnded: "Your session has ended. Please sign in again.",
  invalidFilter: "The server did not accept the filter: see the highlighted condition.",
  copyFailed: "Copying is not allowed by the browser here.",
  functions: "Functions",
  saved: (name: string) => `${name} saved.`,
  savedAll: (n: number) => `Saved in ${n} records.`,
  created: (name: string) => `${name} created.`,
  deactivated: (name: string) => `${name} deactivated.`,
  notFound: "The record is no longer there.",
  rowMenu: "Row",
  copyCell: "Copy cell",
  addToFilter: "Add to filter",
  filterFull: "The filter cannot take more conditions.",
  filterHas: "The filter has this condition already.",
  newAsCopy: "New as copy",
  deleteRows: (n: number) => (n === 1 ? "Delete" : `Delete ${formatCount(n)} selected rows`),
  getLink: "Get link",
  addToScratchpad: "Add to scratchpad",
  linkCopied: "Link copied (opens the record in its current version):",
  linkManual: "The browser does not allow copying here. Copy the link (right-click it):",
  setTitle: (what: string) => `Set ${what}`,
  setConfirm: (what: string, n: number, list: string) => `Set ${what} in ${formatCount(n)} records of ${list}?`,
  fieldProblem: (field: string, why: string) => `${field}: ${why}`,
} as const;

/** The error codes after which the session has to start over. */
export const sessionCodes: ReadonlySet<string> = new Set(["notLoggedIn", "passwordChangeRequired", "selectionRequired", "userInactive"]);

/** Records of a list that were saved or deleted (announceChange). */
export interface RecordChange {
  list: string;
  rows?: Row[];
  deleted?: string[];
  /** The view that changed them; it shows the change already. */
  origin: Element;
}

const changeEvent = "yawms:recordchange";

/** Tells the other views of list (other tabs, sub-tabs) that records were saved or deleted. */
export function announceChange(list: string, origin: Element, change: { rows?: Row[]; deleted?: string[] }): void {
  document.dispatchEvent(new CustomEvent<RecordChange>(changeEvent, { detail: { list, origin, ...change } }));
}

/** Calls run for changes of list made by other views, as long as view is in the page. */
export function onRecordChange(view: Element, list: string, run: (change: RecordChange) => void): void {
  const listener = (ev: Event) => {
    if (!view.isConnected) {
      document.removeEventListener(changeEvent, listener);
      return;
    }
    const change = (ev as CustomEvent<RecordChange>).detail;
    if (change.list === list && change.origin !== view) run(change);
  };
  document.addEventListener(changeEvent, listener);
}

/** Loads a list's description; undefined if the menu point has no list (yet). Throws DataError. */
export function loadListMeta(id: string): Promise<ListMeta | undefined> {
  return call<ListMeta>("GET", `/api/list/${encodeURIComponent(id)}/meta`);
}

/** A request to the list API; a 404 "unknownList" resolves to undefined. */
export async function call<T>(method: "GET" | "POST", url: string, body?: unknown, signal?: AbortSignal): Promise<T | undefined> {
  let res;
  try {
    res = await api<T>(method, url, body, signal);
  } catch (err) {
    if (signal?.aborted) throw err;
    throw new DataError("network");
  }
  if (res.ok) return res.body; // undefined for 204 No Content
  const code = errorCode(res);
  if (res.status === 404 && code === "unknownList") return undefined;
  throw new DataError(code || (res.status === 401 ? "notLoggedIn" : "unavailable"), (res.body ?? {}) as Record<string, unknown>);
}

/** res, after telling the bell and My tasks about the run steps it completed. */
function tasksOf<T extends { completed?: CompletedStep[] }>(res: T): T {
  announceTasks(res.completed);
  return res;
}

/** The DataSource of list id on the server, with the preferred time zone for days and the content language for sorting texts. */
export function remoteSource(id: string): DataSource {
  const base = `/api/list/${encodeURIComponent(id)}`;
  const timeZone = effectiveTimeZone();
  const lang = contentLanguage();
  const need = <T>(v: T | undefined): T => {
    if (v === undefined) throw new DataError("unknownList");
    return v;
  };
  return {
    query: async (q, signal) => need(await call("POST", `${base}/query`, { ...q, timeZone, lang }, signal)),
    values: async (field, filter, search, prefix, signal, asOf) =>
      need(await call<{ values: [] }>("POST", `${base}/values`, { field, filter, search, prefix, timeZone, ...(asOf ? { asOf } : {}) }, signal)).values,
    row: async (rowId, asOf) =>
      need(await call<{ row: Row }>("GET", `${base}/row/${encodeURIComponent(rowId)}${asOf ? `?asOf=${encodeURIComponent(asOf)}` : ""}`)).row,
    // Rules give their messages in the content language, and days of datetimes in the time zone.
    save: async (req) => tasksOf(need(await call<SaveResult>("POST", `${base}/save`, { ...req, timeZone, lang }))),
    action: async (name, rowId, version, params) =>
      tasksOf(need(await call<ActionResult>("POST", `${base}/action/${encodeURIComponent(name)}`, { id: rowId, version, ...(params !== undefined ? { params } : {}) }))),
    actionData: async (name, rowId) =>
      need(await call<{ data: unknown }>("GET", `${base}/action/${encodeURIComponent(name)}/${encodeURIComponent(rowId)}`)).data,
    delete: async (id, version) => {
      await call("POST", `${base}/delete`, { id, version });
    },
    history: async (rowId) => need(await call<HistoryResult>("GET", `${base}/history/${encodeURIComponent(rowId)}`)),
    targets: async (field, search, signal, limit) =>
      need(
        await call<{ targets: Target[] }>(
          "GET",
          `${base}/targets/${encodeURIComponent(field)}?q=${encodeURIComponent(search)}${limit ? `&limit=${limit}` : ""}`,
          undefined,
          signal,
        ),
      ).targets,
  };
}

/** The fields that name a record of meta together: meta.keyFields, else its key. */
export function keyFieldsOf(meta: ListMeta): string[] {
  return meta.keyFields && meta.keyFields.length > 0 ? meta.keyFields : [meta.key];
}

/**
 * The records of list meta that objects name, each object the values of
 * its key fields (keyFieldsOf), in the company chosen in the session if the
 * list has records of companies: for each object the records it names (more
 * than one only where no company is chosen). At most limits.maxLimit records
 * are looked at (loaded); total says how many the filter found. Throws
 * DataError.
 */
export async function findObjects(
  meta: ListMeta,
  objects: readonly (readonly string[])[],
  signal?: AbortSignal,
): Promise<{ found: Row[][]; total: number; loaded: number }> {
  const keys = keyFieldsOf(meta);
  // Each key field one of the values given; which combinations, the rows say.
  const items: FilterNode[] = keys.map((name, i): FilterNode => {
    const values = [...new Set(objects.map((o) => o[i] ?? ""))];
    if (values.length === 1) return { field: name, op: "eq", value: values[0]! };
    return meta.fields.find((f) => f.name === name)?.ops.includes("in")
      ? { field: name, op: "in", values }
      : { op: "or", items: values.map((v): FilterNode => ({ field: name, op: "eq", value: v })) };
  });
  const company = meta.companyField ? chosenCompany() : "";
  if (company) items.push({ field: meta.companyField!, op: "eq", value: company });
  const res = await remoteSource(meta.id).query(
    { filter: { op: "and", items }, offset: 0, limit: meta.limits.maxLimit, aggregate: [] },
    signal ?? new AbortController().signal,
  );
  const rows = res.rows ?? [];
  const found = objects.map((o) => rows.filter((r) => keys.every((k, i) => String(r[k] ?? "") === o[i])));
  return { found, total: res.total, loaded: rows.length };
}

/** An action of the list to run on records once the list is shown (the command bar's -e). */
export interface ListRun {
  /** RecordAction.name, or setFunction. */
  action: string;
  /** One record, or several for an action that runs on several (RecordAction.multi). */
  rows: Row[];
  /** With setFunction: the values to set, and what they are in words ("Max. quantity = 12"). */
  set?: SetValue[];
  describe?: string;
}

/** A record to open in a sub-tab: of the list, or (list) of another one, e.g. a related list. */
export interface OpenRecord {
  /** The record's list, if it is not the list's own. */
  list?: string;
  id: string;
  title: string;
  /** The selected rows to go through, if the record is one of them. */
  selection: SelectionRef[];
  /** Open it in edit mode. */
  edit?: boolean;
}

/**
 * What shows a row beside the list: the record form (<yawms-record>), or a
 * panel of the host's own. Events: "close", "saved" {row, created, message?,
 * open?} (message: said instead of "saved"; open: show the row), "navigate"
 * {dir}.
 */
export interface DetailPanel extends HTMLElement {
  /** The id of the row shown ("" for a new one or none). */
  readonly recordId: string;
  readonly dirty: boolean;
  /** Asks before unsaved changes would be lost; true if it is fine to go on. */
  confirmDiscard(): boolean;
  show(row: Row): void;
  create(preset?: Record<string, Scalar>): void;
  createCopy?(row: Row, preset: Record<string, Scalar>, clear: readonly string[]): void;
  edit(): void;
  focusTitle(): void;
  /** Loads what it shows again. */
  reload(): Promise<void>;
  setAsOf?(asOf: string | undefined): void;
  setSelection?(refs: SelectionRef[]): void;
}

export interface ListHost {
  /** The view's state as the tab remembers it. */
  state: ListState | undefined;
  saveState(state: ListState): void;
  /** Opens a record in a sub-tab of the list's tab, with the selected rows if it is one of them; edit: in edit mode. */
  openRecord?(record: OpenRecord): void;
  /** Opens a related list of a record in a sub-tab (the pop-out of a related list). */
  openRelated?(rel: OpenRelated): void;
  /** Shows the rows in a panel of the host's own, e.g. because they are saved elsewhere. */
  panel?: {
    make(): DetailPanel;
    /** Offer Edit and New. */
    canWrite: boolean;
    /** Whether a new record is still being entered, to go on with. */
    creating(): boolean;
  };
  /** The host's own functions, under Functions in the toolbar, for the selected rows. */
  functions?(selected: readonly Row[]): (MenuEntry | typeof separator)[];
  /** Start with a new record, or a copy of the row (once: not when a saved view rebuilds the list). */
  startNew?: true | Row;
  /** Run an action on records when shown (once, like startNew). */
  run?: ListRun;
}

/** Shows the detail panel's messages (e.g. "Link copied:" with the link) in the message bar. */
export function forwardMessages(record: YawmsRecord): void {
  record.addEventListener("message", (ev) => {
    const { kind, text, link } = (ev as CustomEvent<{ kind: "ok" | "info"; text: string; link?: string }>).detail;
    if (kind === "ok") messageBar.ok(text, link);
    else messageBar.info(text, undefined, link);
  });
}

/** Reports a failed request to the message bar; a lost session goes back to the login. */
export function reportListError(err: unknown): void {
  if (!(err instanceof DataError)) {
    if (err instanceof DOMException && err.name === "AbortError") return;
    messageBar.error(strings.failed);
    return;
  }
  if (sessionCodes.has(err.code)) {
    messageBar.error(strings.sessionEnded);
    setTimeout(() => location.assign("/"), 1500);
    return;
  }
  if (err.code === "network") messageBar.error(strings.network);
  else if (err.code === "forbidden") messageBar.error(strings.forbidden);
  else messageBar.error(strings.failed);
}

/**
 * Fills content with the list view of meta; with scope, only the records of
 * scope (a related list). Returns a function that focuses it.
 */
export function renderList(content: HTMLElement, meta: ListMeta, host: ListHost, scope?: Scope): { focus(): void } {
  let current: { focus(): void } | undefined;
  // A saved view loaded: the list view anew, with the new layout.
  const build = (h: ListHost): void => {
    current = buildList(content, meta, h, scope, (st) => {
      h.saveState(st);
      const { startNew: _, run: __, ...rest } = h;
      build({ ...rest, state: st });
      current?.focus();
    });
  };
  build(host);
  return { focus: () => current?.focus() };
}

function buildList(content: HTMLElement, meta: ListMeta, host: ListHost, scope: Scope | undefined, rebuild: (state: ListState) => void): { focus(): void } {
  const source = scope ? scopedSource(remoteSource(meta.id), () => scope) : remoteSource(meta.id);
  /** The list's name in messages: "Devices", or "Devices of FORKLIFT". */
  const listTitle = scope ? scopeTitle(meta.title, scope) : meta.title;
  const state: ListState = { ...(host.state ?? {}) };
  let menus: { update(): void } | undefined;
  const save = () => {
    host.saveState({ ...state });
    menus?.update();
  };
  const label = (row: Row) => String(row[meta.key] ?? (mltextShown(row[meta.label]) || meta.title));
  // Read when the view is built: saving the settings rebuilds every tab.
  const subTabs = host.openRecord !== undefined && preferences().openInSubTab === true;

  const root = document.createElement("div");
  root.className = host.panel ? "lv lv-wide" : "lv";

  // Toolbar
  const toolbar = document.createElement("div");
  toolbar.className = "lv-toolbar";
  toolbar.setAttribute("role", "toolbar");
  toolbar.setAttribute("aria-label", listTitle);
  // Refresh, with its arrow for auto-refresh: a split button.
  const refreshGroup = document.createElement("div");
  refreshGroup.className = "lv-refresh-group";
  refreshGroup.setAttribute("role", "group");
  refreshGroup.setAttribute("aria-label", strings.refresh);
  const refresh = iconButton("refresh", strings.refreshHint, "primary lv-refresh", strings.refresh);
  const auto = iconButton("arrow_drop_down", strings.autoHint, "primary lv-auto");
  auto.setAttribute("aria-haspopup", "menu");
  const autoBadge = document.createElement("span");
  autoBadge.className = "lv-auto-badge";
  autoBadge.hidden = true;
  auto.prepend(autoBadge);
  refreshGroup.append(refresh, auto);
  toolbar.append(refreshGroup);
  // The filter bar's search and Filter button come here, before New.
  const filterSlot = document.createElement("div");
  filterSlot.className = "lv-filter";
  toolbar.append(filterSlot);
  // View / Edit: the selected rows, the first one shown ("1/5").
  const view = iconButton("visibility", strings.viewHint, "g-button lv-view", strings.view);
  view.disabled = true;
  view.addEventListener("click", () => openSelected(false));
  toolbar.append(view);
  const canWrite = host.panel ? host.panel.canWrite : meta.canWrite;
  // Some roles may change only some fields (e.g. assign roles): not create.
  const canCreate = canWrite && meta.canCreate !== false;
  const editHint = host.panel ? strings.edit : strings.editHint;
  let edit: HTMLButtonElement | undefined;
  if (canWrite) {
    edit = iconButton("edit", editHint, "g-button lv-edit", strings.edit);
    edit.disabled = true;
    edit.addEventListener("click", () => openSelected(true));
    toolbar.append(edit);
  }
  let add: HTMLButtonElement | undefined;
  if (canCreate) {
    add = iconButton("add", strings.newHint, "g-button lv-new", strings.newRecord);
    // One row selected: a new record with its values.
    add.addEventListener("click", () => newRecord(grid.selectedRows.length === 1 ? grid.selectedRows[0] : undefined));
    toolbar.append(add);
  }
  let del: HTMLButtonElement | undefined;
  if (meta.canDelete) {
    del = iconButton("delete", strings.deleteHint, "g-button lv-delete", strings.delete);
    del.disabled = true;
    toolbar.append(del);
  }
  const more = iconButton("handyman", strings.functions, "g-button lv-more", strings.functions);
  more.setAttribute("aria-haspopup", "menu");
  more.addEventListener("click", () => openMenu(more, functions(grid.selectedRows), strings.functions));
  toolbar.append(more);
  /** What Functions offers for the selected rows. */
  function functions(rows: readonly Row[]): (MenuEntry | typeof separator)[] {
    const out: (MenuEntry | typeof separator)[] = [];
    const one = rows.length === 1 && !state.asOf ? rows[0] : undefined;
    for (const a of meta.actions ?? []) {
      if (a.multi) {
        out.push(multiEntry(a, rows));
        continue;
      }
      // The others run in the detail panel, which shows their result (and a secret).
      if (host.panel || subTabs) continue;
      out.push({
        label: a.title,
        icon: a.icon,
        disabled: !one,
        run: () => {
          if (!one || !record.confirmDiscard()) return;
          showRow(one, false);
          (record as YawmsRecord).action(a.name);
        },
      });
    }
    if (out.length > 0) out.push(separator);
    const own = host.functions?.(rows) ?? [];
    if (own.length > 0) out.push(...own);
    else if (out.length > 0) out.pop(); // no separator at the end
    return out;
  }

  /** The menu entry of the action a for all of rows (RecordAction.multi). */
  function multiEntry(a: RecordAction, rows: readonly Row[]): MenuEntry {
    return { label: a.title, icon: a.icon, disabled: rows.length === 0 || state.asOf !== undefined || running, run: () => void runOnSelected(a, rows) };
  }
  /** An action is running on the selected rows. */
  let running = false;
  /**
   * Runs the action a on each of rows, one after the other, with its
   * progress (and Stop) in the message bar, then its result there; the rows
   * it changed are shown and announced.
   */
  async function runOnSelected(a: RecordAction, rows: readonly Row[]): Promise<void> {
    const act = source.action;
    if (!act || running || state.asOf || rows.length === 0) return;
    if (a.confirm && !window.confirm(a.confirm.replace("%s", strings.rows(rows.length)))) return;
    await runEach(
      a.title,
      rows,
      async (r) => {
        const res = await act(a.name, r.id, r.version ?? 0);
        return { row: res.row ?? r, ...(res.report ? { report: res.report } : {}) };
      },
      actionProblem,
      a.reports === true,
    );
  }

  /**
   * The command bar's set: values saved in each of rows, one after the
   * other, like Save for all (warnings asked once for all; declining stops
   * it); a record that has them already is not saved.
   */
  async function setOnRows(rows: readonly Row[], set: readonly SetValue[], describe: string): Promise<void> {
    if (running || state.asOf || rows.length === 0 || !meta.canWrite) return;
    if (rows.length > 1 && !window.confirm(strings.setConfirm(describe, rows.length, listTitle))) return;
    const confirmed: string[] = [];
    // The rows of the list come without these fields: their values from the record.
    const detail = set.some((v) => meta.fields.find((f) => f.name === v.field)?.detailOnly);
    await runEach(
      strings.setTitle(describe),
      rows,
      async (r) => {
        const full = detail ? await source.row(r.id) : r;
        const values = Object.fromEntries(set.map((v) => [v.field, valueFor(full, v)]));
        if (Object.entries(values).every(([f, v]) => hasValue(full, f, v))) return { row: r };
        // At the version the command looked at, like Save for all.
        return { row: (await saveConfirmed(source, { id: r.id, version: r.version ?? 0, values }, confirmed)).row };
      },
      setProblem,
    );
  }

  /** Why saving a value in a record failed, in a few words: the rule it breaks, or what is wrong at the field. */
  function setProblem(err: unknown): string {
    if (err instanceof DataError && err.code === "invalid") {
      const rule = ((err.details.rules ?? []) as RuleViolation[])[0];
      if (rule) return rule.message;
      const field = Object.keys((err.details.fields ?? {}) as Record<string, string>)[0];
      const why = actionRefusal(err);
      if (field && why) return strings.fieldProblem(meta.fields.find((f) => f.name === field)?.title ?? field, why);
    }
    return actionProblem(err);
  }

  /**
   * Runs run on each of rows, one after the other, with its progress (and
   * Stop) in the message bar under title, then its result there (problem:
   * why one failed; withReports: what run reported instead of the records
   * changed); the rows it changed are shown and announced.
   */
  async function runEach(
    title: string,
    rows: readonly Row[],
    run: (r: Row) => Promise<{ row: Row; report?: string }>,
    problem: (err: unknown) => string,
    withReports = false,
  ): Promise<void> {
    running = true;
    updateToolbar();
    let stop = false;
    const stopAction: MessageAction = { label: multiStrings.stop, run: () => (stop = true) };
    const total = rows.length;
    const reports: string[] = [];
    const o = await runOnRows(rows, async (r) => {
      const res = await run(r);
      if (res.report) reports.push(multiStrings.report(recordName(r, meta.key, meta.label) || label(r), res.report));
      return res.row;
    }, {
      progress: (done) => messageBar.progress(multiStrings.progress(title, done, total), done / total, stop ? undefined : stopAction),
      stopped: () => stop,
      fatal: (err) =>
        err instanceof DataError && (sessionCodes.has(err.code) || err.code === "network" || err.code === "forbidden" || err.code === "cancelled"),
    });
    running = false;
    // Warnings not confirmed: stopped by the user.
    const declined = o.fatal instanceof DataError && o.fatal.code === "cancelled";
    if (o.fatal && !declined) reportListError(o.fatal);
    else {
      const m = outcomeMessage(title, total, declined ? { ...o, stopped: true } : o, (r) => recordName(r, meta.key, meta.label) || label(r), problem);
      // A function that reports says what it did, not which records changed.
      const text = !withReports || reports.length === 0 ? m.text : m.kind === "ok" ? `${title}: ${reports.join(" ")}` : `${m.text} ${reports.join(" ")}`;
      if (m.kind === "ok") messageBar.ok(text);
      else messageBar.error(text);
    }
    if (o.updated.length > 0) {
      for (const r of o.updated) grid.updateRow(r);
      grid.reload(true);
      announceChange(meta.id, root, { rows: o.updated });
      const shown = o.updated.find((r) => r.id === record.recordId);
      if (shown && !record.hidden && !record.dirty) record.show(shown);
    }
    updateToolbar();
  }

  /**
   * The command bar's -e: the action run.action on run.rows, a single one
   * in the detail panel (with its question, dialog and result, as from
   * Functions), one for several records on all of them.
   */
  function runCommand(run: ListRun): void {
    if (run.action === setFunction && run.set) {
      void setOnRows(run.rows, run.set, run.describe ?? "");
      return;
    }
    const a = (meta.actions ?? []).find((x) => x.name === run.action);
    const one = run.rows.length === 1 ? run.rows[0] : undefined;
    if (!a || state.asOf || run.rows.length === 0) return;
    if (a.multi) {
      void runOnSelected(a, run.rows);
      return;
    }
    if (!one || host.panel || !record.confirmDiscard()) return;
    showRow(one, false);
    (record as YawmsRecord).action(a.name);
  }

  // Saved views and filters (viewmenu.ts).
  /** The command that opens the list as it is now, for the command bar's history. */
  const remember = () => {
    if (scope) return;
    const { savedView, savedFilter } = state;
    recordCommand({ fn: meta.id, ...(savedView ? { view: savedView.name } : {}), ...(savedFilter ? { filter: savedFilter.name } : {}) });
  };
  const saved = savedMenus({
    meta,
    state: () => state,
    load: (kind: SavedKind, v: SavedView | undefined) => {
      if (kind === "filter") {
        if (v) state.savedFilter = refOf(v);
        else delete state.savedFilter;
        filterbar.setValue({ ...(v?.state.filter ? { filter: v.state.filter } : {}), search: v?.state.search ?? "" });
        if (v) remember();
        return;
      }
      if (!record.confirmDiscard()) return;
      const next: ListState = applyPart("view", state, v?.state);
      if (v) next.savedView = refOf(v);
      else delete next.savedView;
      rebuild(next);
    },
    saved: (kind: SavedKind, v: SavedView) => {
      state[kind === "view" ? "savedView" : "savedFilter"] = refOf(v);
      save();
      remember();
    },
  });
  menus = saved;
  // The Views button goes into the grid's group bar, after Group by (below).

  // Filter bar, grid, panel
  const filterbar = document.createElement("yawms-filterbar") as YawmsFilterBar;
  const main = document.createElement("div");
  main.className = "lv-main";
  const grid = document.createElement("yawms-grid") as YawmsGrid;
  const split = document.createElement("div");
  split.className = "lv-split";
  split.setAttribute("role", "separator");
  split.setAttribute("aria-orientation", "vertical");
  split.setAttribute("aria-label", strings.resizePanel);
  split.tabIndex = 0;
  const record: DetailPanel = host.panel ? host.panel.make() : (document.createElement("yawms-record") as YawmsRecord);
  main.append(grid, split, record);
  root.append(toolbar, filterbar, main);
  content.replaceChildren(root);

  const searchTitles = meta.search.map((n) => meta.fields.find((f) => f.name === n)?.title ?? n);
  const onFilterBarReady = () => filterSlot.append(filterbar.controls, saved.filterButton);
  const filterLimits = scope ? scopedLimits(meta.limits, scope) : meta.limits;
  filterbar.configure({
    fields: meta.fields,
    source,
    limits: filterLimits,
    searchFields: searchTitles,
    history: meta.canHistory,
    ...(state.filter ? { filter: state.filter } : {}),
    ...(state.search ? { search: state.search } : {}),
    ...(state.asOf && meta.canHistory ? { asOf: state.asOf } : {}),
  });
  if (!meta.canHistory) delete state.asOf;
  onFilterBarReady();
  grid.configure({
    fields: scope ? scopedFields(meta.fields, scope) : meta.fields,
    source,
    state,
    defaultSort: meta.defaultSort,
    maxGroup: meta.limits.maxGroup,
    label: listTitle,
    rowMenu: true,
    limits: meta.limits,
  });
  grid.addControl(saved.viewButton);
  if (!host.panel) configureRecord(record as YawmsRecord);
  record.setAsOf?.(state.asOf);

  /** The record form of the list's own rows. */
  function configureRecord(form: YawmsRecord): void {
    form.configure({
      fields: meta.fields,
      source,
      keyField: meta.key,
      labelField: meta.label,
      listTitle: meta.title,
      canWrite: meta.canWrite,
      canDelete: meta.canDelete,
      canHistory: meta.canHistory,
      keepsHistory: meta.history,
      popOut: host.openRecord !== undefined && !subTabs,
      linkFor: (id) => recordLink(meta.id, id),
      scratchpad: (row, withRemark) => void putOnScratchpad(scratchpadObject(meta, row), meta.title, withRemark),
      related: [
        ...workflowTabs(meta, host.openRecord ? { openRecord: host.openRecord } : {}),
        ...logTabs(meta, host.openRecord ? { openRecord: host.openRecord } : {}),
        ...diagramTabs(meta, host.openRecord ? { openRecord: host.openRecord } : {}),
        ...noteTabs(meta),
        ...relatedTabs(meta, {
          ...(host.openRecord ? { openRecord: host.openRecord } : {}),
          ...(host.openRelated ? { openList: host.openRelated } : {}),
        }),
      ],
      events: noteEvents(meta.id),
      ...logOpener(host.openRecord ? { openRecord: host.openRecord } : {}),
      locks: meta.locks ?? [],
      actions: meta.actions ?? [],
      dialogs: actionDialogs,
      conditions: conditionFields,
      listFields,
    });
    followNotes(form, meta.id);
    forwardMessages(form);
    form.addEventListener("problem", (ev) => {
      const { message, action } = (ev as CustomEvent<{ message: string; action?: MessageAction }>).detail;
      messageBar.error(strings.problem(form.heading, message), action);
    });
  }

  // Panel open/close and width
  const setPanelWidth = (w: number) => {
    const max = Math.max(320, main.clientWidth - 280);
    const width = Math.round(Math.min(max, Math.max(280, w)));
    root.style.setProperty("--lv-panel", `${width}px`);
    split.setAttribute("aria-valuenow", String(width));
    return width;
  };
  if (state.panel) setPanelWidth(state.panel);
  const openPanel = () => {
    root.classList.add("lv-open");
    record.hidden = false;
    split.hidden = false;
  };
  const closePanel = () => {
    root.classList.remove("lv-open");
    record.hidden = true;
    split.hidden = true;
    grid.setActive("");
    delete state.open;
    save();
    grid.focusGrid();
  };
  record.hidden = true;
  split.hidden = true;
  /** Selection and history time decide what the toolbar offers. */
  let selected = 0;
  const updateToolbar = () => {
    view.disabled = selected === 0;
    if (edit) edit.disabled = selected === 0 || state.asOf !== undefined;
    if (del) del.disabled = selected === 0 || state.asOf !== undefined;
    // One row selected: New becomes Copy, a new record with its values.
    const copying = selected === 1;
    if (add) {
      add.disabled = state.asOf !== undefined;
      add.querySelector(".icon")!.textContent = copying ? "file_copy" : "add";
      add.querySelector(".btn-text")!.textContent = copying ? strings.copy : strings.newRecord;
    }
    more.disabled = functions(grid.selectedRows).length === 0;
    const why = state.asOf ? strings.asOfReadOnly : "";
    const hints = new Map([
      [add, copying ? strings.copyHint : strings.newHint],
      [edit, editHint],
      [del, strings.deleteHint],
    ]);
    for (const [b, hint] of hints) if (b) b.title = why || hint;
  };
  const showRow = (row: Row, focus: boolean) => {
    openPanel();
    record.show(row);
    grid.setActive(row.id);
    state.open = row.id;
    save();
    if (focus) record.focusTitle();
  };
  /** The selected rows, for the panel: "2/5", Save for all. */
  const selectionRefs = (): SelectionRef[] =>
    grid.selectedRows.map((r) => ({ id: r.id, ...(r.version !== undefined ? { version: r.version } : {}), label: recordName(r, meta.key, meta.label) || label(r) }));
  /** Opens row in a sub-tab, with the selection if row is part of it; edit: in edit mode. */
  const openSubTab = (row: Row, edit = false) => {
    const selection = selectionRefs();
    host.openRecord?.({
      id: row.id,
      title: recordName(row, meta.key, meta.label) || meta.title,
      selection: selection.length > 1 && selection.some((r) => r.id === row.id) ? selection : [],
      edit,
    });
  };
  /**
   * View / Edit: the first selected row, with the others to go through and
   * (in edit mode) to save for all.
   */
  function openSelected(editing: boolean): void {
    const first = grid.selectedRows[0];
    if (first) openRow(first, editing);
  }
  /**
   * Opens row (edit: in edit mode), with the selected rows to go through: in
   * a sub-tab if the user's setting says so (not while the list shows a past
   * state), else in the panel.
   */
  function openRow(row: Row, editing: boolean): void {
    if (editing && state.asOf) return;
    if (subTabs && !state.asOf) {
      openSubTab(row, editing);
      return;
    }
    if (record.recordId !== row.id || record.hidden) {
      if (!record.confirmDiscard()) return;
      showRow(row, !editing);
    }
    if (editing && !record.dirty) void record.edit(); // changes being made stay
  }
  /** New (from: New as copy, with its values but a new code), in the panel; in a related list with the scope's field set. */
  function newRecord(from?: Row): void {
    if (state.asOf || !record.confirmDiscard()) return;
    openPanel();
    const company = meta.companyField && chosenCompany();
    // A copy keeps the company of the record it copies.
    const preset = { ...(company && !from ? { [meta.companyField!]: company } : {}), ...(scope ? { ...scope.with, [scope.field]: scope.value } : {}) };
    if (from && record.createCopy) record.createCopy(from, preset, [meta.key, ...(meta.unique ?? [])]);
    else record.create(preset);
  }

  split.addEventListener("pointerdown", (ev) => {
    ev.preventDefault();
    split.setPointerCapture(ev.pointerId);
    const right = main.getBoundingClientRect().right;
    const move = (e: PointerEvent) => setPanelWidth(right - e.clientX);
    const up = () => {
      split.removeEventListener("pointermove", move);
      split.removeEventListener("pointerup", up);
      state.panel = record.getBoundingClientRect().width;
      save();
    };
    split.addEventListener("pointermove", move);
    split.addEventListener("pointerup", up);
  });
  split.addEventListener("keydown", (ev) => {
    if (ev.key !== "ArrowLeft" && ev.key !== "ArrowRight") return;
    ev.preventDefault();
    const w = record.getBoundingClientRect().width + (ev.key === "ArrowLeft" ? 24 : -24);
    state.panel = setPanelWidth(w);
    save();
  });

  // Wiring
  filterbar.addEventListener("change", () => {
    const { filter, search, asOf } = filterbar.value;
    const asOfChanged = asOf !== state.asOf;
    state.filter = filter;
    state.search = search;
    if (asOf) state.asOf = asOf;
    else delete state.asOf;
    save();
    grid.setQuery(queryOf(filter, search, asOf));
    if (asOfChanged) {
      if (record.dirty && !record.confirmDiscard()) {
        // Keep the edit; the panel stays on the current state.
      } else {
        record.setAsOf?.(asOf);
        reopenRecord();
      }
      updateToolbar();
    }
  });
  grid.addEventListener("statechange", () => {
    Object.assign(state, grid.viewState);
    save();
  });
  grid.addEventListener("rowopen", (ev) => {
    const { row } = (ev as CustomEvent<{ row: Row }>).detail;
    // My tasks: the object of the task, not the task.
    const opens = meta.opens;
    if (opens && host.openRecord) {
      const list = row[opens.list];
      const id = row[opens.record];
      if (typeof list === "string" && typeof id === "string") {
        host.openRecord({ list, id, title: String(row[opens.key] ?? "") || meta.title, selection: [] });
        return;
      }
    }
    if (state.asOf === undefined && subTabs) {
      openSubTab(row);
      return;
    }
    if (record.recordId === row.id && !record.hidden) {
      record.focusTitle();
      return;
    }
    if (!record.confirmDiscard()) return;
    showRow(row, true);
  });
  grid.addEventListener("rowfocus", (ev) => {
    // The open panel follows the active row, unless it is being edited.
    const { row } = (ev as CustomEvent<{ row: Row }>).detail;
    if (record.hidden || record.dirty || record.recordId === row.id) return;
    if (record.recordId === "") return; // a new record is being created
    showRow(row, false);
  });
  grid.addEventListener("selectionchange", (ev) => {
    selected = (ev as CustomEvent<{ count: number }>).detail.count;
    updateToolbar();
    record.setSelection?.(selectionRefs());
  });
  grid.addEventListener("dataerror", (ev) => {
    const { error } = (ev as CustomEvent<{ error: unknown }>).detail;
    if (error instanceof DataError && error.code === "invalidFilter") {
      messageBar.error(strings.invalidFilter);
      filterbar.showServerError((error.details.path as number[] | undefined) ?? [], String(error.details.reason ?? ""));
      return;
    }
    reportListError(error);
  });
  grid.addEventListener("notice", (ev) => messageBar.info((ev as CustomEvent<{ message: string }>).detail.message));
  grid.addEventListener("loaded", (ev) => {
    const { count, ms } = (ev as CustomEvent<{ count: number | undefined; ms: number }>).detail;
    record.setSelection?.(selectionRefs()); // the rows as loaded now, with their versions
    if (count === undefined) return;
    const s = formatDecimal(ms / 1000, 2, 2);
    messageBar.status(
      state.asOf ? strings.loadedAsOf(listTitle, strings.rows(count), s, formatTime(state.asOf)) : strings.loaded(listTitle, strings.rows(count), s),
      state.asOf ? "history" : "check",
    );
  });

  record.addEventListener("close", closePanel);
  record.addEventListener("reloaded", (ev) => grid.updateRow((ev as CustomEvent<{ row: Row }>).detail.row));
  record.addEventListener("navigate", (ev) => {
    const { dir, ref } = (ev as CustomEvent<{ dir: 1 | -1; ref?: SelectionRef }>).detail;
    if (ref) {
      // Through the selection: the selected rows are loaded.
      const next = grid.selectedRows.find((r) => r.id === ref.id);
      if (next) showRow(next, false);
      return;
    }
    const next = grid.neighbor(record.recordId, dir);
    if (next) showRow(next, false);
  });
  record.addEventListener("popout", (ev) => {
    const { row } = (ev as CustomEvent<{ row: Row }>).detail;
    closePanel(); // first: it focuses the grid, the sub-tab then takes the focus
    openSubTab(row);
  });
  record.addEventListener("saved", (ev) => {
    const { row, created, deactivated, message, open, completed } = (
      ev as CustomEvent<{ row: Row; created: boolean; deactivated?: boolean; message?: string; open?: boolean; completed?: CompletedStep[] }>
    ).detail;
    messageBar.ok(
      withCompleted(message ?? (created ? strings.created(label(row)) : deactivated ? strings.deactivated(label(row)) : strings.saved(label(row))), completed),
    );
    if (open) showRow(row, false);
    state.open = row.id;
    save();
    grid.updateRow(row);
    // Reload: the row may now sort, group or filter differently, and the
    // totals change. Open groups stay open.
    grid.reload(true);
    grid.setActive(row.id);
    announceChange(meta.id, root, { rows: [row] });
  });
  record.addEventListener("savedall", (ev) => {
    const { rows, failed } = (ev as CustomEvent<{ rows: Row[]; failed: { error: unknown }[] }>).detail;
    const lost = failed.find(({ error }) => error instanceof DataError && sessionCodes.has(error.code));
    if (lost) reportListError(lost.error);
    else if (failed.length === 0) messageBar.ok(strings.savedAll(rows.length));
    // (what failed comes through "problem", into the message bar)
    for (const r of rows) grid.updateRow(r);
    grid.reload(true);
    if (rows[0]) grid.setActive(rows[0].id);
    announceChange(meta.id, root, { rows });
  });

  // An action took the record out of the list (an approved task).
  record.addEventListener("left", (ev) => {
    const { row, message, completed } = (ev as CustomEvent<{ row: Row; message: string; completed?: CompletedStep[] }>).detail;
    messageBar.ok(withCompleted(message, completed));
    grid.clearSelection();
    closePanel();
    grid.reload(true);
    announceChange(meta.id, root, { deleted: [row.id] });
  });
  record.addEventListener("deleted", (ev) => {
    const { row } = (ev as CustomEvent<{ row: Row }>).detail;
    messageBar.ok(strings.deleted(label(row)));
    grid.clearSelection();
    closePanel();
    grid.reload(true);
    announceChange(meta.id, root, { deleted: [row.id] });
  });

  // Saved or deleted in another view of this list (a sub-tab, another tab).
  onRecordChange(root, meta.id, (change) => {
    for (const r of change.rows ?? []) grid.updateRow(r);
    grid.reload(true);
    if (record.hidden || record.dirty || state.asOf) return;
    if (change.deleted?.includes(record.recordId)) closePanel();
    else {
      const r = change.rows?.find((x) => x.id === record.recordId);
      if (r) record.show(r);
    }
  });

  // My tasks: a save elsewhere completed run steps.
  if (meta.opens) {
    const reload = () => {
      if (!root.isConnected) document.removeEventListener(tasksEvent, reload);
      else grid.reload(true);
    };
    document.addEventListener(tasksEvent, reload);
  }

  // Delete the selected rows, one after the other; report what failed.
  async function deleteSelected(): Promise<void> {
    if (state.asOf) return;
    const deleted = await deleteRows(meta, source, grid, listTitle, root, () => {
      if (del) del.disabled = true;
    });
    if (deleted.includes(record.recordId)) closePanel();
  }
  del?.addEventListener("click", () => void deleteSelected());

  /** Copies the link that opens row in its current version; shows it, to copy by hand where the browser refuses. */
  const copyLink = async (row: Row) => {
    const url = recordLink(meta.id, row.id);
    if (await copyText(url)) messageBar.ok(strings.linkCopied, url);
    else messageBar.info(strings.linkManual, undefined, url);
  };

  /** Adds the conditions to the applied filter, by AND (Add to filter). */
  const addToFilter = (conditions: FilterCondition[]) => {
    const { filter, search } = filterbar.value;
    const next = withConditions(filter, conditions, filterLimits);
    if (next === "limit") messageBar.error(strings.filterFull);
    else if (next === filter) messageBar.info(strings.filterHas);
    else filterbar.setValue({ filter: next, search });
  };

  // The context menu of a row (right-click; the grid selects the row first,
  // unless it is part of the selection). Read-only while the list shows a
  // past state.
  grid.addEventListener("rowmenu", (ev) => {
    const { row, field, x, y } = (ev as CustomEvent<{ row: Row; field?: string; x: number; y: number }>).detail;
    const n = grid.selectedRows.length;
    const past = state.asOf !== undefined;
    // The column under the pointer with the row's value in it.
    const fieldDef = field === undefined ? undefined : meta.fields.find((f) => f.name === field);
    const conditions = fieldDef && conditionsFor(fieldDef, row[fieldDef.name], filterLimits);
    const entries: (MenuEntry | typeof separator)[] = [
      {
        label: strings.copyCell,
        icon: "content_copy",
        disabled: field === undefined,
        run: () => {
          if (field) grid.copyCell(row, field).catch(() => messageBar.error(strings.copyFailed));
        },
      },
      {
        label: strings.addToFilter,
        icon: "filter_list",
        disabled: conditions === undefined,
        run: () => {
          if (conditions) addToFilter(conditions);
        },
      },
      separator,
      { label: strings.view, icon: "visibility", run: () => openRow(row, false) },
    ];
    if (canWrite) entries.push({ label: strings.edit, icon: "edit", disabled: past, run: () => openRow(row, true) });
    if (meta.canWrite && meta.canCreate !== false) entries.push({ label: strings.newAsCopy, icon: "file_copy", disabled: past, run: () => newRecord(row) });
    if (meta.canDelete) entries.push({ label: strings.deleteRows(n), icon: "delete", disabled: past, run: () => void deleteSelected() });
    const multi = (meta.actions ?? []).filter((a) => a.multi);
    if (multi.length > 0) entries.push(separator, ...multi.map((a) => multiEntry(a, grid.selectedRows)));
    if (!host.panel) {
      entries.push(
        separator,
        { label: strings.getLink, icon: "link", run: () => void copyLink(row) },
        { label: strings.addToScratchpad, icon: "keep", run: () => void putOnScratchpad(scratchpadObject(meta, row), meta.title, false) },
      );
    }
    openMenu(grid.focusElement, entries, strings.rowMenu, { x, y });
  });

  // Refresh, by hand and automatically
  const doRefresh = () => {
    grid.reload(true);
    if (!record.hidden && record.recordId && !record.dirty) void record.reload();
    refresh.title = strings.refreshedAt(formatTime(new Date().toISOString()));
  };
  refresh.addEventListener("click", doRefresh);

  let timer = 0;
  let missed = false;
  const visible = () => root.isConnected && !document.hidden && root.offsetParent !== null;
  const tick = () => {
    if (!root.isConnected) {
      setAuto(undefined, false);
      return;
    }
    if (visible()) doRefresh();
    else missed = true;
  };
  const catchUp = () => {
    if (missed && state.autoRefresh && visible()) {
      missed = false;
      doRefresh();
    }
  };
  // Shown again: the tab became active (size from 0) or the window visible.
  new ResizeObserver(catchUp).observe(root);
  const onVisibility = () => {
    if (!root.isConnected) document.removeEventListener("visibilitychange", onVisibility);
    else catchUp();
  };
  document.addEventListener("visibilitychange", onVisibility);

  const autoChoices = [1, 5, 15];
  function setAuto(minutes: number | undefined, persist = true): void {
    clearInterval(timer);
    timer = 0;
    missed = false;
    if (minutes && autoChoices.includes(minutes)) {
      state.autoRefresh = minutes;
      timer = window.setInterval(tick, minutes * 60_000);
    } else {
      delete state.autoRefresh;
    }
    if (persist) save();
    const on = state.autoRefresh !== undefined;
    auto.classList.toggle("lv-auto-on", on);
    autoBadge.hidden = !on;
    autoBadge.textContent = on ? strings.autoBadge(state.autoRefresh!) : "";
    auto.title = on ? strings.autoOn(state.autoRefresh!) : strings.autoHint;
    auto.setAttribute("aria-label", auto.title);
  }
  auto.addEventListener("click", () => {
    openMenu(
      auto,
      [
        { label: strings.autoOff, checked: state.autoRefresh === undefined, run: () => setAuto(undefined) },
        ...autoChoices.map((m) => ({ label: strings.autoEvery(m), checked: state.autoRefresh === m, run: () => setAuto(m) })),
      ],
      strings.auto,
    );
  });

  // The record in the panel again, as it is or as of the history time.
  function reopenRecord(): void {
    const id = state.open;
    if (!id) return;
    source.row(id, state.asOf).then(
      (row) => {
        if (state.open === id) showRow(row, false);
      },
      (err: unknown) => {
        if (state.open !== id) return;
        if (err instanceof DataError && err.code === "notFound") closePanel();
        else reportListError(err);
      },
    );
  }

  // Start
  grid.setQuery(queryOf(filterbar.value.filter, filterbar.value.search, state.asOf));
  setAuto(state.autoRefresh, false);
  updateToolbar();
  if (host.panel?.creating()) newRecord();
  else if (host.startNew && canCreate) newRecord(host.startNew === true ? undefined : host.startNew);
  else reopenRecord();
  if (host.run) runCommand(host.run);

  return { focus: () => grid.focusGrid() };
}

/** The grid's query for what the filter bar applies. */
export function queryOf(filter: FilterGroup, search: string, asOf: string | undefined): { filter?: FilterGroup; search?: string; asOf?: string } {
  return { ...(filter.items.length > 0 ? { filter } : {}), ...(search ? { search } : {}), ...(asOf ? { asOf } : {}) };
}

/** Why a delete failed, for the message bar. */
/**
 * Deletes the rows selected in grid, of list meta (titled listTitle in the
 * messages), after a confirmation; then the grid loads again and the other
 * views of the list hear of it (origin: the view). started runs once the
 * user confirmed. Returns the ids deleted.
 */
export async function deleteRows(meta: ListMeta, source: DataSource, grid: YawmsGrid, listTitle: string, origin: Element, started?: () => void): Promise<string[]> {
  const rows = grid.selectedRows;
  if (!meta.canDelete || rows.length === 0) return [];
  if (!window.confirm(strings.deleteConfirm(rows.length, listTitle, meta.history))) return [];
  started?.();
  const label = (row: Row) => String(row[meta.key] ?? (mltextShown(row[meta.label]) || meta.title));
  let done = 0;
  const failed: string[] = [];
  const deleted: string[] = [];
  for (const row of rows) {
    try {
      await source.delete(row.id, row.version ?? 0);
      done++;
      deleted.push(row.id);
    } catch (err) {
      if (err instanceof DataError && sessionCodes.has(err.code)) {
        reportListError(err);
        return deleted;
      }
      failed.push(strings.notDeleted(label(row), deleteProblem(err)));
    }
  }
  grid.clearSelection();
  grid.reload(true);
  if (deleted.length > 0) announceChange(meta.id, origin, { deleted });
  if (failed.length === 0) messageBar.ok(rows.length === 1 ? strings.deleted(label(rows[0]!)) : strings.deletedN(done));
  else messageBar.error([...(done > 0 ? [strings.deletedN(done)] : []), ...failed].join(" "));
  return deleted;
}

/** Why an action failed on one of several rows, in a few words. */
function actionProblem(err: unknown): string {
  const refused = actionRefusal(err);
  if (refused) return refused;
  if (err instanceof DataError) {
    if (err.code === "versionConflict") return strings.changedMeanwhile;
    if (err.code === "notFound") return strings.gone;
    if (err.code === "locked") return strings.notChanged;
    if (err.code === "forbidden") return strings.notAllowed;
  }
  return strings.deleteFailed;
}

function deleteProblem(err: unknown): string {
  if (err instanceof DataError) {
    if (err.code === "inUse") return strings.inUse(((err.details.uses ?? []) as Use[]).map((u) => `${u.title} (${u.count})`).join(", "));
    if (err.code === "versionConflict") return strings.changedMeanwhile;
    if (err.code === "locked") return strings.locked;
    if (err.code === "lastAdmin") return strings.lastAdmin;
    if (err.code === "network") return strings.network;
  }
  return strings.deleteFailed;
}

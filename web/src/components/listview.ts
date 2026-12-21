// A function of the main menu that is an object list: the filter bar, the
// grid and the detail panel (src/grid/), on the session's list API
// (GET /api/list/{id}/meta etc., server/internal/child/lists.go).
//
//   ┌ toolbar: New · Copy · Columns · Refresh ─────────────────────────┐
//   │ filter bar: search · Filter · chips                              │
//   │ ┌ grid ─────────────────────────────┐ ┃ ┌ detail panel ────────┐ │
//   │ │                                   │ ┃ │ title   ↑ ↓ Edit  ✕  │ │
//   └─┴───────────────────────────────────┴─┸─┴──────────────────────┴─┘
//
// Single click selects a row (and shows it in the panel if that is open),
// double-click or Enter opens it. The panel can be resized with the
// separator (mouse or ArrowLeft/ArrowRight). On narrow screens it covers
// the grid.
//
// Filter, sort, grouping, columns and the open record are the view's state:
// the tab keeps it (FunctionHost.saveState), so Back and Reload restore it.

import { api, errorCode } from "../core/api.ts";
import "../grid/filterbar.ts";
import "../grid/grid.ts";
import "../grid/record.ts";
import type { YawmsFilterBar } from "../grid/filterbar.ts";
import type { YawmsGrid } from "../grid/grid.ts";
import { iconButton } from "../grid/popup.ts";
import type { YawmsRecord } from "../grid/record.ts";
import { DataError, type DataSource, type FilterGroup, type ListMeta, type Row, type ViewState } from "../grid/types.ts";
import { messageBar } from "./messagebar.ts";

const strings = {
  newRecord: "New",
  newHint: "Create a new record",
  copy: "Copy",
  copyHint: "Copy the selected rows (Ctrl+C), to paste into a spreadsheet",
  columns: "Columns",
  refresh: "Refresh",
  resizePanel: "Resize the detail panel",
  network: "Cannot reach the server. Check your connection and try again.",
  failed: "The list could not be loaded. Try again later.",
  forbidden: "Your role has no access to this list.",
  sessionEnded: "Your session has ended. Please sign in again.",
  invalidFilter: "The server did not accept the filter: see the highlighted condition.",
  copyFailed: "Copying is not allowed by the browser here.",
  saved: (name: string) => `${name} saved.`,
  created: (name: string) => `${name} created.`,
  notFound: "The record is no longer there.",
} as const;

/** The error codes after which the session has to start over. */
const sessionCodes = new Set(["notLoggedIn", "passwordChangeRequired", "selectionRequired", "userInactive"]);

/** Loads a list's description; undefined if the menu point has no list (yet). Throws DataError. */
export function loadListMeta(id: string): Promise<ListMeta | undefined> {
  return call<ListMeta>("GET", `/api/list/${encodeURIComponent(id)}/meta`);
}

/** A request to the list API; a 404 "unknownList" resolves to undefined. */
async function call<T>(method: "GET" | "POST", url: string, body?: unknown, signal?: AbortSignal): Promise<T | undefined> {
  let res;
  try {
    res = await api<T>(method, url, body, signal);
  } catch (err) {
    if (signal?.aborted) throw err;
    throw new DataError("network");
  }
  if (res.ok && res.body !== undefined) return res.body;
  const code = errorCode(res);
  if (res.status === 404 && code === "unknownList") return undefined;
  throw new DataError(code || (res.status === 401 ? "notLoggedIn" : "unavailable"), (res.body ?? {}) as Record<string, unknown>);
}

/** The DataSource of list id on the server, with the browser's time zone for days. */
function remoteSource(id: string): DataSource {
  const base = `/api/list/${encodeURIComponent(id)}`;
  const timeZone = Intl.DateTimeFormat().resolvedOptions().timeZone;
  const need = <T>(v: T | undefined): T => {
    if (v === undefined) throw new DataError("unknownList");
    return v;
  };
  return {
    query: async (q, signal) => need(await call("POST", `${base}/query`, { ...q, timeZone }, signal)),
    values: async (field, filter, search, prefix, signal) =>
      need(await call<{ values: [] }>("POST", `${base}/values`, { field, filter, search, prefix, timeZone }, signal)).values,
    row: async (rowId) => need(await call<{ row: Row }>("GET", `${base}/row/${encodeURIComponent(rowId)}`)).row,
    save: async (req) => need(await call<{ row: Row }>("POST", `${base}/save`, req)).row,
  };
}

export interface ListHost {
  /** The view's state as the tab remembers it. */
  state: ViewState | undefined;
  saveState(state: ViewState): void;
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

/** Fills content with the list view of meta. Returns a function that focuses it. */
export function renderList(content: HTMLElement, meta: ListMeta, host: ListHost): { focus(): void } {
  const source = remoteSource(meta.id);
  const state: ViewState = { ...(host.state ?? {}) };
  const save = () => host.saveState({ ...state });
  const label = (row: Row) => String(row[meta.key] ?? row[meta.label] ?? meta.title);

  const root = document.createElement("div");
  root.className = "lv";

  // Toolbar
  const toolbar = document.createElement("div");
  toolbar.className = "lv-toolbar";
  toolbar.setAttribute("role", "toolbar");
  toolbar.setAttribute("aria-label", meta.title);
  const copy = iconButton("content_copy", strings.copyHint, "g-button", strings.copy);
  copy.disabled = true;
  const columns = iconButton("view_column", strings.columns, "g-button", strings.columns);
  const refresh = iconButton("refresh", strings.refresh, "g-icon-button");
  if (meta.canWrite) {
    const add = iconButton("add", strings.newHint, "primary lv-new", strings.newRecord);
    add.addEventListener("click", () => {
      if (!record.confirmDiscard()) return;
      openPanel();
      record.create();
    });
    toolbar.append(add);
  }
  const spacer = document.createElement("span");
  spacer.className = "lv-spacer";
  toolbar.append(copy, spacer, columns, refresh);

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
  const record = document.createElement("yawms-record") as YawmsRecord;
  main.append(grid, split, record);
  root.append(toolbar, filterbar, main);
  content.replaceChildren(root);

  const searchTitles = meta.search.map((n) => meta.fields.find((f) => f.name === n)?.title ?? n);
  filterbar.configure({
    fields: meta.fields,
    source,
    limits: meta.limits,
    searchFields: searchTitles,
    ...(state.filter ? { filter: state.filter } : {}),
    ...(state.search ? { search: state.search } : {}),
  });
  grid.configure({
    fields: meta.fields,
    source,
    state,
    defaultSort: meta.defaultSort,
    maxGroup: meta.limits.maxGroup,
    label: meta.title,
  });
  record.configure({
    fields: meta.fields,
    source,
    keyField: meta.key,
    labelField: meta.label,
    listTitle: meta.title,
    canWrite: meta.canWrite,
  });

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
  const showRow = (row: Row, focus: boolean) => {
    openPanel();
    record.show(row);
    grid.setActive(row.id);
    state.open = row.id;
    save();
    if (focus) record.focusTitle();
  };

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
    const { filter, search } = filterbar.value;
    state.filter = filter;
    state.search = search;
    save();
    grid.setQuery(queryOf(filter, search));
  });
  grid.addEventListener("statechange", () => {
    Object.assign(state, grid.viewState);
    save();
  });
  grid.addEventListener("rowopen", (ev) => {
    const { row } = (ev as CustomEvent<{ row: Row }>).detail;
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
    const { count } = (ev as CustomEvent<{ count: number }>).detail;
    copy.disabled = count === 0;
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

  record.addEventListener("close", closePanel);
  record.addEventListener("reloaded", (ev) => grid.updateRow((ev as CustomEvent<{ row: Row }>).detail.row));
  record.addEventListener("navigate", (ev) => {
    const { dir } = (ev as CustomEvent<{ dir: 1 | -1 }>).detail;
    const next = grid.neighbor(record.recordId, dir);
    if (next) showRow(next, false);
  });
  record.addEventListener("saved", (ev) => {
    const { row, created } = (ev as CustomEvent<{ row: Row; created: boolean }>).detail;
    messageBar.ok(created ? strings.created(label(row)) : strings.saved(label(row)));
    state.open = row.id;
    save();
    grid.updateRow(row);
    // Reload: the row may now sort, group or filter differently, and the
    // totals change. Open groups stay open.
    grid.reload(true);
    grid.setActive(row.id);
  });

  copy.addEventListener("click", () => {
    grid.copySelection().catch(() => messageBar.error(strings.copyFailed));
  });
  columns.addEventListener("click", () => grid.openColumnChooser(columns));
  refresh.addEventListener("click", () => {
    grid.reload(true);
    if (!record.hidden && record.recordId && !record.dirty) void record.reload();
  });

  // Start
  grid.setQuery(queryOf(filterbar.value.filter, filterbar.value.search));
  if (state.open) {
    const id = state.open;
    source.row(id).then(
      (row) => showRow(row, false),
      (err: unknown) => {
        delete state.open;
        save();
        if (!(err instanceof DataError && err.code === "notFound")) reportListError(err);
      },
    );
  }

  return { focus: () => grid.focusGrid() };
}

function queryOf(filter: FilterGroup, search: string): { filter?: FilterGroup; search?: string } {
  return { ...(filter.items.length > 0 ? { filter } : {}), ...(search ? { search } : {}) };
}

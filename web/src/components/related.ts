// Related records (list.Relation, server/internal/list): the lists whose
// records refer to a record by its key, e.g. the devices of a device type
// (base.device.deviceType = FORKLIFT).
//
// In the detail panel (grid/record.ts) every related list is a tab under the
// fields. The tabs start closed, and nothing is loaded until the user opens
// one (not even the related list's description). An open tab shows the
// related list's grid, limited to the shown record: the scope. On top of
// the scope the user has a search and a filter of their own. The scope's
// column is hidden at first (it is the same in every row). Double-click or
// Enter opens a record in a sub-tab.
//
// "Open in a sub-tab" moves the list into a sub-tab of its own
// (renderRelatedTab), next to the records opened from the list: the full
// list view (toolbar, detail panel) with the same scope, and with the
// filter, search, history time, sort, grouping and columns it had. New
// there starts with the scope's field set, e.g. the device type.
//
// The scope is not part of the user's filter: scopedSource adds it to every
// request, so it cannot be removed. That costs one level and one condition
// of the filter limits (scopedLimits).

import { findItem } from "../core/menu.ts";
import { query } from "../core/dom.ts";
import "../grid/filterbar.ts";
import "../grid/grid.ts";
import type { YawmsFilterBar } from "../grid/filterbar.ts";
import type { YawmsGrid } from "../grid/grid.ts";
import { iconButton } from "../grid/popup.ts";
import { recordName, type RelatedTab } from "../grid/record.ts";
import { DataError, type DataSource, type FieldDef, type FilterCondition, type FilterGroup, type Limits, type ListMeta, type Relation, type Row, type ViewState } from "../grid/types.ts";
import { loadListMeta, onRecordChange, type OpenRecord, queryOf, remoteSource, renderList, reportListError } from "./listview.ts";
import { loadMenu } from "./menuload.ts";
import { messageBar } from "./messagebar.ts";
import type { View } from "./newtab.ts";

/** All user-visible strings of the related lists, ready for the i18n catalog. */
const strings = {
  loading: "Loading …",
  failed: "The list could not be loaded.",
  notAvailable: "This list is not available.",
  retry: "Try again",
  refresh: "Load the list again",
  popOut: "Open in a sub-tab, with the filter",
  of: (list: string, record: string) => `${list} of ${record}`,
  noAccess: "No access",
  noAccessText: (role: string) =>
    `Your role ${role} has no access to this list. Choose another role in the menu bar, or ask an administrator for access.`,
  failedText: "The list could not be loaded.",
  invalidFilter: "The server did not accept the filter: see the highlighted condition.",
} as const;

/** The records of a related list that refer to one record: field = value. */
export interface Scope {
  /** The field of the related list that holds the key, e.g. deviceType. */
  field: string;
  /** The record's key, e.g. FORKLIFT. */
  value: string;
  /** The record, for the user: "FORKLIFT · Forklift". */
  label: string;
  /** The record's list, e.g. base.devicetype: where Back leads without the list's tab. */
  list: string;
}

/** A related list to open in a sub-tab: list, limited to scope, with the filter and layout of state. */
export interface OpenRelated {
  list: string;
  title: string;
  scope: Scope;
  state: ViewState;
}

/** What a related list asks of the view it is in. */
export interface RelatedHost {
  /** Opens a record of the related list (in a sub-tab); without it, rows do not open. */
  openRecord?(record: OpenRecord): void;
  /** Opens the related list in a sub-tab; without it, there is no pop-out. */
  openList?(rel: OpenRelated): void;
}

/** "Devices of FORKLIFT". */
export function scopeTitle(listTitle: string, scope: Scope, long = false): string {
  return strings.of(listTitle, long ? scope.label : scope.value);
}

/**
 * source, limited to the records of scope (read at every request) on top of
 * the request's own filter. A refused filter is reported at the path of the
 * request's filter, as the filter bar knows it.
 */
export function scopedSource(source: DataSource, scope: () => Scope): DataSource {
  const withScope = (filter: FilterGroup | undefined): FilterGroup => {
    const s = scope();
    const cond: FilterCondition = { field: s.field, op: "eq", value: s.value };
    return { op: "and", items: filter && filter.items.length > 0 ? [cond, filter] : [cond] };
  };
  return {
    ...source,
    query: async (q, signal) => {
      try {
        return await source.query({ ...q, filter: withScope(q.filter) }, signal);
      } catch (err) {
        throw userPath(err);
      }
    },
    values: async (field, filter, search, prefix, signal, asOf) => {
      try {
        return await source.values(field, withScope(filter), search, prefix, signal, asOf);
      } catch (err) {
        throw userPath(err);
      }
    },
  };
}

/** An invalid filter at [1, …] (in the scoped request) is the user's filter at […]. */
function userPath(err: unknown): unknown {
  if (!(err instanceof DataError) || err.code !== "invalidFilter") return err;
  const path = err.details.path;
  if (!Array.isArray(path) || path[0] !== 1) return err;
  return new DataError(err.code, { ...err.details, path: path.slice(1) });
}

/** The filter limits left to the user beside the scope's condition (scopedSource): a level and a condition less. */
export function scopedLimits(limits: Limits): Limits {
  return { ...limits, maxDepth: Math.max(1, limits.maxDepth - 1), maxConditions: Math.max(1, limits.maxConditions - 1) };
}

/** The fields as columns of a scoped list: the scope's field hidden at first, it is the same in every row. */
export function scopedFields(fields: FieldDef[], scope: Scope): FieldDef[] {
  return fields.map((f) => (f.name === scope.field ? { ...f, hidden: true } : f));
}

/** The related tabs of the detail panel for records of meta (meta.related). */
export function relatedTabs(meta: ListMeta, host: RelatedHost): RelatedTab[] {
  return (meta.related ?? []).map((rel) => relatedTab(meta, rel, host));
}

function note(text: string, error = false): HTMLElement {
  const p = document.createElement("p");
  p.className = error ? "rl-note rl-error" : "rl-note";
  p.textContent = text;
  return p;
}

function retryButton(run: () => void): HTMLButtonElement {
  const b = document.createElement("button");
  b.type = "button";
  b.className = "link-button";
  b.textContent = strings.retry;
  b.addEventListener("click", run);
  return b;
}

/** One related tab: the related list is loaded when the tab is first opened, then follows the shown record. */
function relatedTab(meta: ListMeta, rel: Relation, host: RelatedHost): RelatedTab {
  let list: { setScope(scope: Scope): void } | undefined;
  let loading = false;
  let latest: { container: HTMLElement; scope: Scope } | undefined;
  const load = (): void => {
    if (!latest || loading) return;
    loading = true;
    const { container } = latest;
    container.replaceChildren(note(strings.loading));
    loadListMeta(rel.list).then(
      (relMeta) => {
        loading = false;
        if (!relMeta) {
          container.replaceChildren(note(strings.notAvailable));
          return;
        }
        list = embeddedList(container, relMeta, rel, latest!.scope, host);
      },
      (err: unknown) => {
        loading = false;
        reportListError(err);
        container.replaceChildren(note(strings.failed, true), retryButton(load));
      },
    );
  };
  return {
    title: rel.title,
    show(container, row) {
      const key = row[meta.key];
      if (typeof key !== "string" || key === "") return;
      const scope: Scope = { field: rel.field, value: key, label: recordName(row, meta.key, meta.label) || key, list: meta.id };
      latest = { container, scope };
      if (list) list.setScope(scope);
      else load();
    },
  };
}

/**
 * The related list in the detail panel: a small toolbar (Refresh, search,
 * Filter, pop-out), the filter's chips and editor, and the grid. Its
 * filter and layout stay while the panel shows other records.
 */
function embeddedList(container: HTMLElement, meta: ListMeta, rel: Relation, first: Scope, host: RelatedHost): { setScope(scope: Scope): void } {
  let scope = first;
  const state: ViewState = {};
  const source = scopedSource(remoteSource(meta.id), () => scope);

  const root = document.createElement("div");
  root.className = "rl";
  const toolbar = document.createElement("div");
  toolbar.className = "rl-toolbar";
  toolbar.setAttribute("role", "toolbar");
  const refresh = iconButton("refresh", strings.refresh, "g-icon-button rl-refresh");
  // The filter bar's search and Filter button come here.
  const slot = document.createElement("div");
  slot.className = "rl-filter";
  toolbar.append(refresh, slot);
  let popOut: HTMLButtonElement | undefined;
  if (host.openList) {
    popOut = iconButton("open_in_new", strings.popOut, "g-icon-button rl-popout");
    toolbar.append(popOut);
  }
  const filterbar = document.createElement("yawms-filterbar") as YawmsFilterBar;
  const grid = document.createElement("yawms-grid") as YawmsGrid;
  root.append(toolbar, filterbar, grid);
  container.replaceChildren(root);

  filterbar.configure({
    fields: meta.fields,
    source,
    limits: scopedLimits(meta.limits),
    searchFields: meta.search.map((n) => meta.fields.find((f) => f.name === n)?.title ?? n),
    history: meta.canHistory,
  });
  slot.append(filterbar.controls);
  grid.configure({
    fields: scopedFields(meta.fields, scope),
    source,
    state,
    defaultSort: meta.defaultSort,
    maxGroup: meta.limits.maxGroup,
    label: rel.title,
  });
  const name = () => toolbar.setAttribute("aria-label", scopeTitle(rel.title, scope, true));
  name();

  const load = (): void => {
    const { filter, search, asOf } = filterbar.value;
    grid.setQuery(queryOf(filter, search, asOf));
  };
  filterbar.addEventListener("change", () => {
    const { filter, search, asOf } = filterbar.value;
    state.filter = filter;
    state.search = search;
    if (asOf) state.asOf = asOf;
    else delete state.asOf;
    load();
  });
  grid.addEventListener("statechange", () => Object.assign(state, grid.viewState));
  grid.addEventListener("rowopen", (ev) => {
    const { row } = (ev as CustomEvent<{ row: Row }>).detail;
    host.openRecord?.({ list: meta.id, id: row.id, title: recordName(row, meta.key, meta.label) || meta.title, selection: [] });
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
  refresh.addEventListener("click", () => grid.reload(true));
  popOut?.addEventListener("click", () => {
    const { filter, search, asOf } = filterbar.value;
    host.openList?.({
      list: meta.id,
      title: rel.title,
      scope: { ...scope },
      state: { ...grid.viewState, ...(filter.items.length > 0 ? { filter } : {}), ...(search ? { search } : {}), ...(asOf ? { asOf } : {}) },
    });
  });

  // Saved or deleted elsewhere: shown at once if the list is in view, else
  // when it comes into view again.
  let stale = false;
  const inView = () => root.isConnected && root.offsetParent !== null;
  onRecordChange(root, meta.id, () => {
    if (inView()) grid.reload(true);
    else stale = true;
  });
  new ResizeObserver(() => {
    if (stale && inView()) {
      stale = false;
      grid.reload(true);
    }
  }).observe(root);

  load();
  return {
    setScope(next) {
      const same = next.field === scope.field && next.value === scope.value;
      scope = next;
      name();
      if (same) return;
      grid.clearSelection();
      load();
    },
  };
}

/** What a related list's sub-tab asks of the tab it lives in. */
export interface RelatedTabHost {
  /** The tab now shows title with icon. */
  setTitle(title: string, icon: string): void;
  /** Back: shows the list the record is in (its tab). */
  toList(): void;
  /** The name of what Back leads to, if that is not the scope's list. */
  readonly backTitle: string | undefined;
  /** What the view remembered in this tab (ViewState). */
  state: unknown;
  saveState(state: unknown): void;
  openRecord?(record: OpenRecord): void;
  openRelated?(rel: OpenRelated): void;
}

/**
 * Fills panel (from template, the record sub-tab's) with list itemId
 * limited to scope: the breadcrumb leads back to the record's list, the
 * rest is the list view.
 */
export function renderRelatedTab(panel: HTMLElement, template: HTMLTemplateElement, itemId: string, scope: Scope, host: RelatedTabHost): View {
  panel.append(template.content.cloneNode(true));
  const backName = query(panel, ".fn-list-name", HTMLElement);
  const crumbItem = query(panel, ".fn-current", HTMLLIElement);
  const header = query(panel, ".fn-head", HTMLElement);
  const headIcon = query(panel, ".fn-icon", HTMLElement);
  const title = query(panel, ".fn-title", HTMLHeadingElement);
  const description = query(panel, ".fn-description", HTMLParagraphElement);
  const content = query(panel, ".fn-content", HTMLElement);
  query(panel, ".fn-back", HTMLButtonElement).addEventListener("click", () => host.toList());
  panel.classList.add("fn-list");
  let loads = 0;
  let list: { focus(): void } | undefined;

  const head = (iconName: string, heading: string, desc: string): void => {
    list = undefined;
    header.hidden = false;
    headIcon.textContent = iconName;
    title.textContent = heading;
    description.textContent = desc;
    description.hidden = desc === "";
  };

  async function show(n: number): Promise<void> {
    const menu = await loadMenu();
    if (n !== loads) return;
    backName.textContent = host.backTitle ?? findItem(menu, scope.list)?.item.title ?? scope.list;
    const found = findItem(menu, itemId);
    if (!found) {
      head("lock", strings.noAccess, strings.noAccessText(menu.role));
      content.replaceChildren();
      return;
    }
    crumbItem.textContent = scopeTitle(found.item.title, scope, true);
    host.setTitle(scopeTitle(found.item.title, scope), found.item.icon);
    const meta = await loadListMeta(itemId);
    if (n !== loads) return;
    if (!meta) throw new DataError("unknownList");
    header.hidden = true;
    list = renderList(
      content,
      meta,
      {
        state: host.state as ViewState | undefined,
        saveState: (st) => host.saveState(st),
        ...(host.openRecord ? { openRecord: host.openRecord } : {}),
        ...(host.openRelated ? { openRelated: host.openRelated } : {}),
      },
      scope,
    );
  }

  function load(): void {
    const n = ++loads;
    show(n).catch((err: unknown) => {
      if (n !== loads) return;
      reportListError(err);
      head("cloud_off", strings.notAvailable, strings.failedText);
      content.replaceChildren(retryButton(load));
    });
  }

  load();
  return {
    refresh: load,
    focus: () => {
      if (list) list.focus();
      else if (!header.hidden) title.focus();
      else crumbItem.focus();
    },
  };
}

// The saved views and filters of a list view (listview.ts):
//
//   [▦ Views compact• ▾]  the Views button, in the grid's group bar after
//                 Group by: the active saved view's name after the label (•
//                 when the layout has changed since; also when it was opened
//                 as the default), its menu lists the user's own views, then
//                 the shared ones, and offers Save, Save as, the defaults and
//                 Delete; "Standard layout" goes back to the list's own layout
//   [Filter][open ▾]  the arrow next to the filter bar's Filter button: the
//                 same for saved filters, with "No filter"
//
// Own views and filters need only read on the list; shared ones, and the
// default for everyone, the views right (meta.canShareViews). Names have
// no spaces, so the command bar can name them: base.device -v compact -f open.
// The data is in core/views.ts, the rules in core/viewstate.ts.

import { cachedViews, deleteView, loadViews, saveView, setDefault, ViewError } from "../core/views.ts";
import {
  applyPart,
  defaultOf,
  findSaved,
  type ListState,
  namePattern,
  partOf,
  refOf,
  type SavedKind,
  type SavedRef,
  type SavedView,
  samePart,
  savedOf,
  type ViewList,
} from "../core/viewstate.ts";
import { icon, iconButton, type MenuEntry, openMenu, separator } from "../grid/popup.ts";
import type { ListMeta } from "../grid/types.ts";
import { messageBar } from "./messagebar.ts";

/** All user-visible strings, ready for the i18n catalog. */
const strings = {
  views: "Views",
  viewsHint: "Saved views: the layout of the list (columns, widths, sort, grouping, totals)",
  viewHint: (name: string, changed: boolean) => `View ${name}${changed ? " (changed since it was saved)" : ""}`,
  filters: "Saved filters",
  filtersHint: "Saved filters: load, save or set as default",
  filterHint: (name: string, changed: boolean) => `Saved filter ${name}${changed ? " (changed since it was saved)" : ""}`,
  standardView: "Standard layout",
  noFilter: "No filter",
  mine: "My views",
  mineFilters: "My filters",
  shared: "Shared with all users",
  myDefault: "my default",
  everyonesDefault: "default for everyone",
  save: (name: string) => `Save “${name}”`,
  saveAs: "Save as",
  useAsMyDefault: (name: string) => `Open the list with “${name}”`,
  standardAsMyDefault: (kind: SavedKind) => (kind === "view" ? "Open the list with the standard layout" : "Open the list without a filter"),
  clearMyDefault: "Follow the default for everyone",
  everyoneDefault: (name: string) => `Make “${name}” the default for everyone`,
  noEveryoneDefault: "No default for everyone",
  delete: (name: string) => `Delete “${name}”`,
  deleteConfirm: (name: string, shared: boolean) => `Delete “${name}”?${shared ? " It is shared: nobody will see it any more." : ""}`,
  dialogView: "Save the view",
  dialogFilter: "Save the filter",
  dialogViewText: "The columns, their order and widths, sort, grouping, totals, frozen columns and auto-refresh.",
  dialogFilterText: "The filter conditions and the quick search.",
  name: "Name",
  nameHint: "Letters, digits, - _ and . (no spaces), up to 40",
  badName: "Use letters, digits, - _ and . only, no spaces, at most 40 characters.",
  share: "Share with all users",
  asMyDefault: "Open the list with it (my default)",
  asEveryoneDefault: "Default for everyone",
  cancel: "Cancel",
  saveButton: "Save",
  overwrite: (name: string) => `“${name}” exists already. Replace it?`,
  saved: (name: string) => `“${name}” saved.`,
  deleted: (name: string) => `“${name}” deleted.`,
  defaultSet: "Default saved.",
  loading: "Loading the saved views …",
  unknownName: (kind: SavedKind, name: string, list: string) =>
    kind === "view" ? `${list} has no view “${name}”: opened with the default.` : `${list} has no filter “${name}”: opened with the default.`,
  failed: (code: string) => {
    switch (code) {
      case "network":
        return "Cannot reach the server. Check your connection and try again.";
      case "forbidden":
        return "Your role may not share views and filters of this list.";
      case "invalidName":
        return "This name is not allowed: no spaces, at most 40 characters.";
      case "invalidState":
      case "invalidFilter":
        return "The server did not accept this view or filter.";
      case "versionConflict":
      case "notFound":
        return "It was changed or deleted meanwhile. Try again.";
      case "tooManyDefaults":
        return "You have too many defaults already.";
      default:
        return "The saved views could not be changed. Try again later.";
    }
  },
} as const;

/** What the menus ask of the list view. */
export interface SavedMenuHost {
  meta: ListMeta;
  /** The view's state now. */
  state(): ListState;
  /** Shows saved (a view or filter), or for undefined the standard layout / no filter. */
  load(kind: SavedKind, saved: SavedView | undefined): void;
  /** saved is now the active view or filter (just saved). */
  saved(kind: SavedKind, saved: SavedView): void;
}

export interface SavedMenus {
  /** The Views button, for the grid's group bar. */
  viewButton: HTMLButtonElement;
  /** The arrow of saved filters, for next to the Filter button. */
  filterButton: HTMLButtonElement;
  /** Shows the active names and whether they changed; call after state changes. */
  update(): void;
}

const refKey = (kind: SavedKind): "savedView" | "savedFilter" => (kind === "view" ? "savedView" : "savedFilter");

/** The active saved view or filter of st, if it still exists. */
export function activeSaved(vl: ViewList | undefined, kind: SavedKind, st: ListState): SavedView | undefined {
  const ref: SavedRef | undefined = st[refKey(kind)];
  return ref ? vl?.views.find((v) => v.id === ref.id && v.kind === kind) : undefined;
}

export function savedMenus(host: SavedMenuHost): SavedMenus {
  const list = host.meta.id;
  const viewButton = iconButton("view_quilt", strings.viewsHint, "g-button g-small lv-views", strings.views);
  viewButton.setAttribute("aria-haspopup", "menu");
  // "Views", then the active view's name (like the saved filter's after Filter), the caret.
  const viewName = document.createElement("span");
  viewName.className = "g-barvalue lv-views-name";
  viewButton.append(viewName, icon("arrow_drop_down", "icon-sm lv-caret lv-views-caret"));
  const filterButton = iconButton("bookmarks", strings.filtersHint, "g-button lv-filters");
  filterButton.setAttribute("aria-haspopup", "menu");
  const filterName = document.createElement("span");
  filterName.className = "lv-filters-name";
  filterButton.append(filterName, icon("arrow_drop_down", "icon-sm lv-caret"));

  const update = (): void => {
    const vl = cachedViews(list);
    const st = host.state();
    for (const kind of ["view", "filter"] as const) {
      const ref = st[refKey(kind)];
      const v = activeSaved(vl, kind, st);
      // Before the views are loaded, the name as remembered.
      const name = v?.name ?? (vl ? undefined : ref?.name);
      const changed = v !== undefined && !samePart(kind, st, v.state);
      if (kind === "view") {
        viewName.textContent = name ?? "";
        viewName.hidden = name === undefined;
        viewButton.classList.toggle("lv-saved-on", name !== undefined);
        viewButton.classList.toggle("lv-saved-changed", changed);
        viewButton.title = name ? strings.viewHint(name, changed) : strings.viewsHint;
      } else {
        filterName.textContent = name ?? "";
        filterName.hidden = name === undefined;
        filterButton.classList.toggle("lv-saved-on", name !== undefined);
        filterButton.classList.toggle("lv-saved-changed", changed);
        filterButton.title = name ? strings.filterHint(name, changed) : strings.filtersHint;
      }
      filterButton.setAttribute("aria-label", filterButton.title);
    }
  };

  const fail = (err: unknown): void => {
    messageBar.error(strings.failed(err instanceof ViewError ? err.code : "unavailable"));
  };

  /** Runs a change; reports a failure. */
  const run = (p: Promise<unknown>, ok?: string): void => {
    p.then(
      () => {
        if (ok) messageBar.ok(ok);
        update();
      },
      fail,
    );
  };

  const entries = (kind: SavedKind, vl: ViewList): (MenuEntry | typeof separator)[] => {
    const st = host.state();
    const active = activeSaved(vl, kind, st);
    const own = vl.defaults[kind];
    const all = savedOf(vl.views, kind);
    const out: (MenuEntry | typeof separator)[] = [];
    const heading = (label: string) => out.push({ label, icon: "", disabled: true, run: () => {} });
    const entry = (v: SavedView): MenuEntry => {
      const marks = [own === v.id ? strings.myDefault : "", v.shared && v.default ? strings.everyonesDefault : ""].filter((m) => m !== "");
      return {
        label: marks.length > 0 ? `${v.name} · ${marks.join(", ")}` : v.name,
        icon: v === active ? "check" : v.shared ? "groups" : "person",
        run: () => host.load(kind, v),
      };
    };
    out.push({
      label: kind === "view" ? strings.standardView : strings.noFilter,
      icon: active === undefined && st[refKey(kind)] === undefined ? "check" : kind === "view" ? "view_quilt" : "filter_list_off",
      run: () => host.load(kind, undefined),
    });
    const mine = all.filter((v) => !v.shared);
    const shared = all.filter((v) => v.shared);
    if (mine.length > 0) {
      out.push(separator);
      heading(kind === "view" ? strings.mine : strings.mineFilters);
      out.push(...mine.map(entry));
    }
    if (shared.length > 0) {
      out.push(separator);
      heading(strings.shared);
      out.push(...shared.map(entry));
    }
    out.push(separator);
    const mayChange = (v: SavedView) => !v.shared || vl.canShare;
    if (active && mayChange(active) && !samePart(kind, st, active.state)) {
      out.push({ label: strings.save(active.name), icon: "save", run: () => void save(kind, active.name, active.shared, false, true) });
    }
    out.push({ label: strings.saveAs, icon: "save_as", run: () => void openSaveDialog(kind, vl, active) });
    if (active && own !== active.id) {
      out.push({ label: strings.useAsMyDefault(active.name), icon: "star", run: () => run(setDefault(list, kind, { id: active.id }), strings.defaultSet) });
    }
    if (!active && own !== "standard") {
      out.push({ label: strings.standardAsMyDefault(kind), icon: "star", iconOutline: true, run: () => run(setDefault(list, kind, { id: null, standard: true }), strings.defaultSet) });
    }
    if (own !== undefined) {
      out.push({ label: strings.clearMyDefault, icon: "groups", run: () => run(setDefault(list, kind, { id: null }), strings.defaultSet) });
    }
    if (vl.canShare) {
      if (active?.shared && !active.default) {
        out.push({ label: strings.everyoneDefault(active.name), icon: "public", run: () => run(setDefault(list, kind, { id: active.id, shared: true }), strings.defaultSet) });
      }
      if (vl.views.some((v) => v.kind === kind && v.shared && v.default)) {
        out.push({ label: strings.noEveryoneDefault, icon: "public_off", run: () => run(setDefault(list, kind, { id: null, shared: true }), strings.defaultSet) });
      }
    }
    if (active && mayChange(active)) {
      out.push({
        label: strings.delete(active.name),
        icon: "delete",
        run: () => {
          if (window.confirm(strings.deleteConfirm(active.name, active.shared))) run(deleteView(list, active), strings.deleted(active.name));
        },
      });
    }
    return out;
  };

  const open = (kind: SavedKind, anchor: HTMLButtonElement): void => {
    const show = (vl: ViewList) => openMenu(anchor, entries(kind, vl), kind === "view" ? strings.views : strings.filters);
    const vl = cachedViews(list);
    if (vl) return show(vl);
    messageBar.info(strings.loading);
    loadViews(list).then(show, fail);
  };
  viewButton.addEventListener("click", () => open("view", viewButton));
  filterButton.addEventListener("click", () => open("filter", filterButton));

  /** Saves the state's part of kind as name; asks before replacing one. Returns whether it was saved. */
  async function save(kind: SavedKind, name: string, shared: boolean, ask: boolean, overwrite: boolean, defaults?: { mine: boolean; everyone: boolean }): Promise<boolean> {
    const state = partOf(kind, host.state());
    let v: SavedView;
    try {
      v = await saveView(list, { kind, name, shared, state, overwrite });
    } catch (err) {
      if (err instanceof ViewError && err.code === "nameTaken" && ask && window.confirm(strings.overwrite(name))) {
        return save(kind, name, shared, false, true, defaults);
      }
      fail(err);
      return false;
    }
    try {
      if (defaults?.mine) await setDefault(list, kind, { id: v.id });
      if (defaults?.everyone && shared) await setDefault(list, kind, { id: v.id, shared: true });
    } catch (err) {
      fail(err);
    }
    messageBar.ok(strings.saved(v.name));
    host.saved(kind, v);
    update();
    return true;
  }

  /** The Save as dialog: name, share, defaults. */
  function openSaveDialog(kind: SavedKind, vl: ViewList, active: SavedView | undefined): Promise<void> {
    const back = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    const uid = `vm-${window.crypto.getRandomValues(new Uint32Array(1))[0]!.toString(36).slice(0, 6)}`;
    const dlg = document.createElement("dialog");
    dlg.className = "sp-dialog vm-dialog";
    dlg.setAttribute("aria-labelledby", `${uid}-title`);
    const form = document.createElement("form");
    form.method = "dialog";
    form.noValidate = true;
    const h = document.createElement("h2");
    h.id = `${uid}-title`;
    h.textContent = kind === "view" ? strings.dialogView : strings.dialogFilter;
    const what = document.createElement("p");
    what.className = "vm-dialog-text";
    what.textContent = kind === "view" ? strings.dialogViewText : strings.dialogFilterText;
    const label = document.createElement("label");
    label.className = "sp-dialog-field";
    label.htmlFor = `${uid}-name`;
    label.textContent = strings.name;
    const input = document.createElement("input");
    input.id = `${uid}-name`;
    input.type = "text";
    input.maxLength = 40;
    input.required = true;
    input.autocomplete = "off";
    input.spellcheck = false;
    input.placeholder = strings.nameHint;
    input.value = active?.name ?? "";
    input.setAttribute("aria-describedby", `${uid}-error`);
    const error = document.createElement("p");
    error.id = `${uid}-error`;
    error.className = "message vm-dialog-error";
    error.setAttribute("role", "alert");
    error.hidden = true;
    const check = (text: string, name: string): HTMLInputElement => {
      const l = document.createElement("label");
      l.className = "vm-dialog-check";
      const c = document.createElement("input");
      c.type = "checkbox";
      c.name = name;
      l.append(c, document.createTextNode(text));
      form.append(l);
      return c;
    };
    form.append(h, what, label, input, error);
    const share = vl.canShare ? check(strings.share, "shared") : undefined;
    if (share) share.checked = active?.shared === true;
    const mine = check(strings.asMyDefault, "mine");
    const everyone = vl.canShare ? check(strings.asEveryoneDefault, "everyone") : undefined;
    const sync = () => {
      if (!everyone || !share) return;
      everyone.disabled = !share.checked;
      if (!share.checked) everyone.checked = false;
    };
    share?.addEventListener("change", sync);
    sync();
    const foot = document.createElement("footer");
    foot.className = "sp-dialog-foot";
    const cancel = document.createElement("button");
    cancel.type = "button";
    cancel.className = "g-button";
    cancel.textContent = strings.cancel;
    cancel.addEventListener("click", () => dlg.close());
    const ok = document.createElement("button");
    ok.type = "submit";
    ok.className = "primary";
    ok.append(icon("save", "icon-sm"), document.createTextNode(strings.saveButton));
    foot.append(cancel, ok);
    form.append(foot);
    dlg.append(form);
    document.body.append(dlg);

    form.addEventListener("submit", (ev) => {
      ev.preventDefault();
      const name = input.value.trim();
      if (!namePattern.test(name)) {
        error.textContent = strings.badName;
        error.hidden = false;
        input.setAttribute("aria-invalid", "true");
        input.focus();
        return;
      }
      ok.disabled = true;
      void save(kind, name, share?.checked === true, true, false, { mine: mine.checked, everyone: everyone?.checked === true }).then((done) => {
        ok.disabled = false;
        if (done) dlg.close();
      });
    });
    return new Promise((resolve) => {
      dlg.addEventListener("close", () => {
        dlg.remove();
        back?.focus();
        resolve();
      });
      dlg.showModal();
      input.select();
    });
  }

  // Changed here or in another tab: show the names anew.
  const onViews = (ev: Event): void => {
    if (!viewButton.isConnected) {
      document.removeEventListener("yawms:views", onViews);
      return;
    }
    if ((ev as CustomEvent<{ list: string }>).detail?.list === list) update();
  };
  document.addEventListener("yawms:views", onViews);
  // Failures: offered again when a menu opens.
  loadViews(list).then(update, () => {});
  update();
  return { viewButton, filterButton, update };
}

/**
 * The state a freshly opened list starts with (st.request, from the menu or
 * the command bar): the view and filter it names (-v, -f), else the user's
 * own defaults, else the defaults for everyone. A search text of the command
 * replaces the filter's. Unknown names are reported; if the saved views
 * cannot be loaded, the list opens as it is.
 */
export async function initialState(meta: ListMeta, st: ListState | undefined): Promise<ListState> {
  let out: ListState = { ...(st ?? {}) };
  const request = out.request;
  delete out.request;
  let vl: ViewList;
  try {
    vl = await loadViews(meta.id);
  } catch {
    return out;
  }
  for (const kind of ["view", "filter"] as const) {
    const name = request?.[kind];
    let saved: SavedView | "standard" | undefined = name ? findSaved(vl.views, kind, name) : undefined;
    if (name && !saved) messageBar.error(strings.unknownName(kind, name, meta.title));
    saved ??= defaultOf(vl, kind);
    if (saved === "standard") continue;
    const search = out.search;
    out = applyPart(kind, out, saved.state);
    if (kind === "filter" && search) out.search = search;
    out[refKey(kind)] = refOf(saved);
  }
  return out;
}

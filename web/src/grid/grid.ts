// <yawms-grid>: the data grid (docs/TECH_STACK.md §5.3).
//
// - Rows are virtualized: only the visible lines plus a few around them
//   exist in the DOM, and their elements are reused while scrolling. Every
//   line has the same height (--g-row-h), which keeps the maths simple.
// - Data comes from a DataSource, page by page (model.ts): sorting,
//   filtering, grouping and aggregates run on the server.
// - Sorting: click a column title (ascending, descending, off); Shift+click
//   adds the column as a further sort key.
// - Grouping: up to three levels, chosen in the group bar or a column's
//   menu; group lines show their count and aggregates and open on click.
// - Totals in the footer: per column the number of distinct values, and
//   the sum for numbers; the row count is in the group bar.
// - Selection: click selects a row, Ctrl/⌘+click adds or removes one,
//   Shift+click selects a range; the checkbox column works like Ctrl+click.
// - Keyboard (WAI-ARIA treegrid, one row at a time): ArrowUp/ArrowDown,
//   PageUp/PageDown, Home/End move; Shift extends the selection; Space
//   selects; Enter opens the row (or a group); ArrowRight/ArrowLeft open and
//   close groups; Ctrl+A selects all; Ctrl+C copies the selection as TSV
//   (pastes into spreadsheets).
// - Columns can be shown, hidden and resized (drag the right edge of a
//   column title; double-click it for the default width).
//
// Events: "rowopen" {row} (double-click, Enter), "rowfocus" {row} (the active
// row changed), "selectionchange" {count}, "statechange" (sort, grouping or
// columns changed: read .viewState), "dataerror" {error}, "notice" {message}
// (something to tell the user, e.g. "4 rows copied."), "loaded" {count, ms}
// (a load or reload answered: matching rows, time taken).

import { copyText } from "./clipboard.ts";
import { fieldTitle, formatCount, formatKey, formatNumber, formatValue, isNumeric, numberText } from "./format.ts";
import { GridModel, type GroupNode, type Line, visibleRange } from "./model.ts";
import { closeMenu, icon, iconButton, type MenuEntry, openMenu, separator } from "./popup.ts";
import type { Aggregates, DataSource, FieldDef, FilterGroup, Row, SortKey, ViewState } from "./types.ts";

export const strings = {
  groupBy: "Group by",
  addGrouping: "Add grouping",
  removeGrouping: (f: string) => `Remove grouping by ${f}`,
  rows: (n: string) => `${n} rows`,
  oneRow: "1 row",
  selected: (n: string) => `${n} selected`,
  loading: "Loading…",
  failed: "The data could not be loaded.",
  retry: "Try again",
  noRows: "No rows match.",
  moreGroups: (shown: string, total: string) => `Showing the first ${shown} of ${total} groups. Filter to narrow them down.`,
  selectAll: "Select all",
  selectRow: "Select row",
  sortAsc: "Sort ascending",
  sortDesc: "Sort descending",
  sortOff: "Remove sort",
  groupByColumn: "Group by this column",
  hideColumn: "Hide column",
  columns: "Columns…",
  columnMenu: (f: string) => `Menu of column ${f}`,
  chooseColumns: "Columns",
  resetColumns: "Reset columns",
  distinct: (n: string) => `${n} distinct`,
  sum: (s: string) => `Σ ${s}`,
  aggTitle: (sum: string, distinct: string) => (sum ? `Sum: ${sum} · Distinct values: ${distinct}` : `Distinct values: ${distinct}`),
  sortHint: "Click to sort, Shift+click to add a sort key",
  expand: "Open group",
  collapse: "Close group",
  tooManyToSelect: (n: string) => `Only the first ${n} rows can be selected at once.`,
  copied: (n: string) => `${n} rows copied.`,
} as const;

const defaultWidths: Record<FieldDef["type"], number> = {
  code: 130,
  string: 200,
  text: 260,
  number: 120,
  int: 90,
  bool: 80,
  datetime: 150,
};
const minWidth = 48;
const checkWidth = 34;
const maxSelectAll = 10_000;

export interface GridConfig {
  fields: FieldDef[];
  source: DataSource;
  /** Sort, grouping and columns to start with. */
  state?: ViewState;
  defaultSort?: SortKey[];
  maxGroup?: number;
  /** Accessible name of the grid. */
  label: string;
}

let nextGridId = 0;

export class YawmsGrid extends HTMLElement {
  private fields: FieldDef[] = [];
  private byName = new Map<string, FieldDef>();
  private cols: FieldDef[] = [];
  private widths: Record<string, number> = {};
  private sort: SortKey[] = [];
  private defaultSort: SortKey[] = [];
  private group: string[] = [];
  private maxGroup = 3;
  private query: { filter?: FilterGroup; search?: string; asOf?: string } = {};
  private model!: GridModel;
  private readonly uid = `g${nextGridId++}`;

  private groupBar!: HTMLElement;
  private countText!: HTMLElement;
  private scroller!: HTMLElement;
  private head!: HTMLElement;
  private body!: HTMLElement;
  private foot!: HTMLElement;
  private overlay!: HTMLElement;
  private headCheck!: HTMLInputElement;
  private pool: HTMLElement[] = [];
  private signatures: string[] = [];

  private rowH = 28;
  private active = -1;
  private activeId = "";
  private anchor = -1;
  private readonly selected = new Set<string>();
  private frame = 0;
  private configured = false;

  /** Sets the grid up; call once. */
  configure(cfg: GridConfig): void {
    this.fields = cfg.fields;
    this.byName = new Map(cfg.fields.map((f) => [f.name, f]));
    this.defaultSort = cfg.defaultSort ?? [];
    this.maxGroup = cfg.maxGroup ?? 3;
    const st = cfg.state ?? {};
    this.sort = (st.sort ?? []).filter((s) => this.byName.has(s.field));
    this.group = (st.group ?? []).filter((g) => this.byName.get(g)?.groupable).slice(0, this.maxGroup);
    const cols = (st.columns ?? []).map((c) => this.byName.get(c)).filter((f): f is FieldDef => f !== undefined);
    this.cols = cols.length > 0 ? cols : this.fields.filter((f) => !f.hidden);
    this.widths = { ...(st.widths ?? {}) };
    this.model = new GridModel(
      cfg.source,
      () => this.schedule(),
      (error) => this.dispatchEvent(new CustomEvent("dataerror", { detail: { error } })),
      (totals, ms) => this.dispatchEvent(new CustomEvent("loaded", { detail: { count: totals?.count, ms } })),
    );
    this.build(cfg.label);
    this.configured = true;
    new ResizeObserver(() => this.schedule()).observe(this.scroller);
  }

  /** Shows the rows matching filter and search (from the filter bar), as of a time if asOf is set. */
  setQuery(q: { filter?: FilterGroup; search?: string; asOf?: string }): void {
    this.query = q;
    this.reload(false);
  }

  /** Loads the data again; keepOpen keeps open groups open. */
  reload(keepOpen = true): void {
    if (!this.configured) return;
    this.model.load(
      {
        ...(this.query.filter && this.query.filter.items.length > 0 ? { filter: this.query.filter } : {}),
        ...(this.query.search ? { search: this.query.search } : {}),
        ...(this.query.asOf ? { asOf: this.query.asOf } : {}),
        ...(this.sort.length > 0 ? { sort: this.sort } : {}),
        ...(this.group.length > 0 ? { group: this.group } : {}),
        aggregate: this.cols.map((c) => c.name),
      },
      keepOpen,
    );
    if (!keepOpen) {
      this.scroller.scrollTop = 0;
      this.active = -1;
    }
    this.renderGroupBar();
  }

  /** Shows a row as saved, without reloading. */
  updateRow(row: Row): void {
    this.model.updateRow(row);
  }

  /** Sort, grouping and columns, to remember. */
  get viewState(): Pick<ViewState, "sort" | "group" | "columns" | "widths"> {
    return { sort: this.sort, group: this.group, columns: this.cols.map((c) => c.name), widths: this.widths };
  }

  /** The selected rows (those loaded), in display order. */
  get selectedRows(): Row[] {
    return this.model.loadedRows().filter((r) => this.selected.has(r.id));
  }

  /** Makes the row with id the active one, e.g. the one in the detail panel ("" for none). */
  setActive(id: string): void {
    this.activeId = id;
    const i = id ? this.model.indexOf(id) : -1;
    if (i >= 0) {
      this.active = i;
      this.scrollToLine(i);
    }
    this.signatures = [];
    this.schedule();
  }

  /** The loaded row next to the row with id in direction dir (1 or -1), skipping group lines. */
  neighbor(id: string, dir: 1 | -1): Row | undefined {
    let i = this.model.indexOf(id);
    if (i < 0) return undefined;
    for (i += dir; i >= 0 && i < this.model.length; i += dir) {
      const l = this.model.line(i);
      if (l?.kind === "row") return l.row;
    }
    return undefined;
  }

  /** Selects every row (an ungrouped list loads them first, up to a limit). */
  async selectAll(): Promise<void> {
    if (!this.model.grouped) {
      const all = await this.model.loadAll(maxSelectAll);
      if (!all) this.dispatchEvent(new CustomEvent("notice", { detail: { message: strings.tooManyToSelect(formatCount(maxSelectAll)) } }));
    }
    for (const r of this.model.loadedRows()) this.selected.add(r.id);
    this.selectionChanged();
  }

  clearSelection(): void {
    this.selected.clear();
    this.selectionChanged();
  }

  /** Copies the selected rows (else the active one) as tab-separated text. Resolves to the number of rows. */
  async copySelection(): Promise<number> {
    let rows = this.selectedRows;
    if (rows.length === 0) {
      const l = this.model.line(this.active);
      if (l?.kind === "row" && l.row) rows = [l.row];
    }
    if (rows.length === 0) return 0;
    const clean = (s: string) => s.replace(/[\t\r\n]+/g, " ");
    const cell = (f: FieldDef, v: unknown) => (isNumeric(f) ? numberText(f, v) : formatValue(f, v));
    const lines = [this.cols.map((c) => clean(isNumeric(c) ? fieldTitle(c) : c.title)).join("\t"), ...rows.map((r) => this.cols.map((c) => clean(cell(c, r[c.name]))).join("\t"))];
    if (!(await copyText(`${lines.join("\r\n")}\r\n`))) throw new Error("copy refused");
    this.dispatchEvent(new CustomEvent("notice", { detail: { message: strings.copied(formatCount(rows.length)) } }));
    return rows.length;
  }

  /** Opens the column chooser below anchor. */
  openColumnChooser(anchor: HTMLElement): void {
    const entries: (MenuEntry | typeof separator)[] = this.fields.map((f) => ({
      label: f.title,
      checked: this.cols.includes(f),
      keepOpen: true,
      run: () => this.toggleColumn(f),
    }));
    entries.push(separator, {
      label: strings.resetColumns,
      icon: "restart_alt",
      run: () => {
        this.cols = this.fields.filter((f) => !f.hidden);
        this.widths = {};
        this.columnsChanged();
      },
    });
    openMenu(anchor, entries, strings.chooseColumns);
  }

  focusGrid(): void {
    this.scroller.focus();
  }

  // --- building ---

  private build(label: string): void {
    this.classList.add("g");
    this.groupBar = document.createElement("div");
    this.groupBar.className = "g-groupbar";
    this.countText = document.createElement("span");
    this.countText.className = "g-count";
    this.countText.setAttribute("aria-live", "polite");

    this.scroller = document.createElement("div");
    this.scroller.className = "g-scroll";
    this.scroller.tabIndex = 0;
    this.scroller.setAttribute("role", "treegrid");
    this.scroller.setAttribute("aria-label", label);
    this.scroller.setAttribute("aria-multiselectable", "true");

    this.head = document.createElement("div");
    this.head.className = "g-head";
    this.head.setAttribute("role", "rowgroup");
    this.body = document.createElement("div");
    this.body.className = "g-body";
    this.body.setAttribute("role", "rowgroup");
    this.foot = document.createElement("div");
    this.foot.className = "g-foot";
    this.foot.setAttribute("role", "rowgroup");
    this.scroller.append(this.head, this.body, this.foot);

    this.overlay = document.createElement("div");
    this.overlay.className = "g-overlay";
    this.overlay.setAttribute("aria-live", "polite");

    this.replaceChildren(this.groupBar, this.scroller, this.overlay);

    this.scroller.addEventListener("scroll", () => this.schedule(), { passive: true });
    this.scroller.addEventListener("keydown", (ev) => this.onKey(ev));
    this.body.addEventListener("click", (ev) => this.onClick(ev));
    this.body.addEventListener("dblclick", (ev) => this.onDblClick(ev));
    this.overlay.addEventListener("click", (ev) => {
      if ((ev.target as Element).closest(".g-retry")) this.reload(true);
    });

    const css = getComputedStyle(this).getPropertyValue("--g-row-h");
    const h = Number.parseFloat(css);
    if (h > 0) this.rowH = h;

    this.buildHead();
    this.renderGroupBar();
  }

  private width(f: FieldDef): number {
    return this.widths[f.name] ?? defaultWidths[f.type];
  }

  private applyColumns(): void {
    const ws = this.cols.map((c) => `${this.width(c)}px`);
    this.style.setProperty("--g-cols", `${checkWidth}px ${ws.join(" ")} minmax(0, 1fr)`);
    const total = checkWidth + this.cols.reduce((s, c) => s + this.width(c), 0);
    this.style.setProperty("--g-width", `${total}px`);
  }

  private buildHead(): void {
    this.applyColumns();
    this.scroller.setAttribute("aria-colcount", String(this.cols.length + 1));
    const row = document.createElement("div");
    row.className = "g-row g-header";
    row.setAttribute("role", "row");
    row.setAttribute("aria-rowindex", "1");

    const checkCell = document.createElement("div");
    checkCell.className = "g-cell g-check";
    checkCell.setAttribute("role", "columnheader");
    this.headCheck = document.createElement("input");
    this.headCheck.type = "checkbox";
    this.headCheck.setAttribute("aria-label", strings.selectAll);
    this.headCheck.title = strings.selectAll;
    this.headCheck.addEventListener("click", (ev) => {
      ev.preventDefault();
      if (this.selected.size > 0) this.clearSelection();
      else void this.selectAll();
    });
    checkCell.append(this.headCheck);
    row.append(checkCell);

    // Without a chosen sort, the list's default sort applies (on the server).
    const sort = this.sort.length > 0 ? this.sort : this.defaultSort;
    this.cols.forEach((f, ci) => {
      const cell = document.createElement("div");
      cell.className = `g-cell g-colhead${isNumeric(f) ? " g-num" : ""}`;
      cell.setAttribute("role", "columnheader");
      cell.setAttribute("aria-colindex", String(ci + 2));
      const si = sort.findIndex((s) => s.field === f.name);
      if (si === 0) cell.setAttribute("aria-sort", sort[0]!.desc ? "descending" : "ascending");

      const btn = document.createElement("button");
      btn.type = "button";
      btn.className = "g-sort";
      btn.title = `${fieldTitle(f)} — ${strings.sortHint}`;
      const t = document.createElement("span");
      t.className = "g-coltitle";
      t.textContent = f.title;
      btn.append(t);
      if (si >= 0) {
        btn.append(icon(sort[si]!.desc ? "arrow_downward" : "arrow_upward", "icon-sm g-sortind"));
        if (sort.length > 1) {
          const p = document.createElement("span");
          p.className = "g-sortprio";
          p.textContent = String(si + 1);
          btn.append(p);
        }
      }
      btn.addEventListener("click", (ev) => this.clickSort(f, ev.shiftKey));

      const menuBtn = iconButton("more_vert", strings.columnMenu(f.title), "g-icon-button g-colmenu");
      menuBtn.addEventListener("click", () => this.openColumnMenu(f, menuBtn));

      const resizer = document.createElement("span");
      resizer.className = "g-resizer";
      resizer.setAttribute("aria-hidden", "true");
      resizer.addEventListener("pointerdown", (ev) => this.startResize(ev, f, resizer));
      resizer.addEventListener("dblclick", () => {
        delete this.widths[f.name];
        this.applyColumns();
        this.emitState();
      });

      cell.append(btn, menuBtn, resizer);
      row.append(cell);
    });
    const filler = document.createElement("div");
    filler.className = "g-cell g-filler";
    filler.setAttribute("role", "presentation");
    row.append(filler);
    this.head.replaceChildren(row);

    // Rendered lines carry the old columns.
    this.body.replaceChildren();
    this.pool = [];
    this.signatures = [];
  }

  private startResize(ev: PointerEvent, f: FieldDef, handle: HTMLElement): void {
    ev.preventDefault();
    handle.setPointerCapture(ev.pointerId);
    const startX = ev.clientX;
    const startW = this.width(f);
    const move = (e: PointerEvent) => {
      this.widths[f.name] = Math.max(minWidth, Math.round(startW + e.clientX - startX));
      this.applyColumns();
    };
    const up = () => {
      handle.removeEventListener("pointermove", move);
      handle.removeEventListener("pointerup", up);
      handle.removeEventListener("pointercancel", up);
      this.emitState();
    };
    handle.addEventListener("pointermove", move);
    handle.addEventListener("pointerup", up);
    handle.addEventListener("pointercancel", up);
  }

  private clickSort(f: FieldDef, add: boolean): void {
    const i = this.sort.findIndex((s) => s.field === f.name);
    const cur = this.sort[i];
    if (add) {
      if (!cur) this.sort = [...this.sort, { field: f.name }].slice(0, 5);
      else if (!cur.desc) this.sort = this.sort.map((s) => (s.field === f.name ? { field: f.name, desc: true } : s));
      else this.sort = this.sort.filter((s) => s.field !== f.name);
    } else if (this.sort.length === 1 && cur && !cur.desc) {
      this.sort = [{ field: f.name, desc: true }];
    } else if (this.sort.length === 1 && cur?.desc) {
      this.sort = [];
    } else {
      this.sort = [{ field: f.name }];
    }
    this.sortChanged();
  }

  private setSort(f: FieldDef, desc: boolean | undefined): void {
    this.sort = desc === undefined ? this.sort.filter((s) => s.field !== f.name) : [{ field: f.name, ...(desc ? { desc } : {}) }];
    this.sortChanged();
  }

  private sortChanged(): void {
    const focused = document.activeElement;
    const focusIndex = [...this.head.querySelectorAll(".g-sort")].indexOf(focused as Element);
    this.buildHead();
    if (focusIndex >= 0) (this.head.querySelectorAll<HTMLElement>(".g-sort")[focusIndex])?.focus();
    this.reload(true);
    this.emitState();
  }

  private openColumnMenu(f: FieldDef, anchor: HTMLElement): void {
    const entries: (MenuEntry | typeof separator)[] = [
      { label: strings.sortAsc, icon: "arrow_upward", run: () => this.setSort(f, false) },
      { label: strings.sortDesc, icon: "arrow_downward", run: () => this.setSort(f, true) },
      { label: strings.sortOff, icon: "close", disabled: !this.sort.some((s) => s.field === f.name), run: () => this.setSort(f, undefined) },
      separator,
      {
        label: strings.groupByColumn,
        icon: "segment",
        disabled: !f.groupable || this.group.includes(f.name) || this.group.length >= this.maxGroup,
        run: () => this.setGroup([...this.group, f.name]),
      },
      { label: strings.hideColumn, icon: "visibility_off", disabled: this.cols.length <= 1, run: () => this.toggleColumn(f) },
      separator,
      { label: strings.columns, icon: "view_column", run: () => this.openColumnChooser(anchor) },
    ];
    openMenu(anchor, entries, strings.columnMenu(f.title));
  }

  private toggleColumn(f: FieldDef): void {
    if (this.cols.includes(f)) {
      if (this.cols.length <= 1) return;
      this.cols = this.cols.filter((c) => c !== f);
    } else {
      // Keep the definition's order for re-added columns.
      const order = new Map(this.fields.map((x, i) => [x.name, i]));
      this.cols = [...this.cols, f].sort((a, b) => order.get(a.name)! - order.get(b.name)!);
    }
    this.columnsChanged();
  }

  private columnsChanged(): void {
    this.buildHead();
    this.reload(true); // aggregates follow the visible columns
    this.emitState();
  }

  private setGroup(group: string[]): void {
    this.group = group.slice(0, this.maxGroup);
    this.reload(false);
    this.emitState();
  }

  private emitState(): void {
    this.dispatchEvent(new CustomEvent("statechange"));
  }

  private renderGroupBar(): void {
    const label = document.createElement("span");
    label.className = "g-grouplabel";
    label.append(icon("segment", "icon-sm"), document.createTextNode(strings.groupBy));
    const chips = document.createElement("span");
    chips.className = "g-groupchips";
    this.group.forEach((name, i) => {
      if (i > 0) chips.append(icon("chevron_right", "icon-sm g-groupsep"));
      const f = this.byName.get(name);
      const chip = document.createElement("span");
      chip.className = "g-chip";
      chip.textContent = f?.title ?? name;
      const x = iconButton("close", strings.removeGrouping(f?.title ?? name), "g-chip-x");
      x.addEventListener("click", () => this.setGroup(this.group.filter((g) => g !== name)));
      chip.append(x);
      chips.append(chip);
    });
    const free = this.fields.filter((f) => f.groupable && !this.group.includes(f.name));
    if (this.group.length < this.maxGroup && free.length > 0) {
      const sel = document.createElement("select");
      sel.className = "g-groupadd";
      sel.setAttribute("aria-label", strings.addGrouping);
      const first = document.createElement("option");
      first.value = "";
      first.textContent = strings.addGrouping;
      sel.append(first);
      for (const f of free) {
        const o = document.createElement("option");
        o.value = f.name;
        o.textContent = f.title;
        sel.append(o);
      }
      sel.addEventListener("change", () => {
        if (sel.value) this.setGroup([...this.group, sel.value]);
      });
      chips.append(sel);
    }
    this.groupBar.replaceChildren(label, chips, this.countText);
  }

  // --- rendering ---

  private schedule(): void {
    if (this.frame) return;
    this.frame = requestAnimationFrame(() => {
      this.frame = 0;
      this.render();
    });
  }

  private render(): void {
    const m = this.model;
    const length = m.length;
    this.body.style.height = `${length * this.rowH}px`;
    this.scroller.setAttribute("aria-rowcount", String(length + 2));
    if (this.activeId) {
      const i = m.indexOf(this.activeId);
      if (i >= 0) this.active = i;
    }
    if (this.active >= length) this.active = length - 1;

    const viewport = this.scroller.clientHeight - this.head.offsetHeight - this.foot.offsetHeight;
    const top = Math.max(0, this.scroller.scrollTop);
    const [first, last] = visibleRange(top, viewport, this.rowH, length);
    m.ensure(first, last);

    let k = 0;
    for (let i = first; i <= last; i++, k++) {
      let el = this.pool[k];
      if (!el) {
        el = document.createElement("div");
        this.pool.push(el);
        this.body.append(el);
      }
      el.hidden = false;
      this.fill(el, i, k);
    }
    for (; k < this.pool.length; k++) {
      this.pool[k]!.hidden = true;
      this.signatures[k] = "";
    }

    const activeEl = this.pool.find((el) => !el.hidden && el.dataset.line === String(this.active));
    if (activeEl) this.scroller.setAttribute("aria-activedescendant", activeEl.id);
    else this.scroller.removeAttribute("aria-activedescendant");

    this.renderFoot();
    this.renderOverlay(length);
    this.renderCount();
    this.updateHeadCheck();
  }

  /** Fills the pooled element el with line i (slot k of the pool). */
  private fill(el: HTMLElement, i: number, k: number): void {
    const line = this.model.line(i);
    const sig = this.signature(i, line);
    el.style.transform = `translateY(${i * this.rowH}px)`;
    if (this.signatures[k] === sig) return;
    this.signatures[k] = sig;

    el.id = `${this.uid}-l${i}`;
    el.dataset.line = String(i);
    el.setAttribute("role", "row");
    el.setAttribute("aria-rowindex", String(i + 2));
    el.removeAttribute("aria-expanded");
    el.removeAttribute("aria-level");
    el.removeAttribute("aria-selected");
    el.classList.toggle("g-active", i === this.active);
    const level = (line?.kind === "group" ? line.node.level : line?.kind === "status" ? line.level : this.model.grouped ? this.group.length : 0) + 1;
    if (this.model.grouped) el.setAttribute("aria-level", String(level));
    el.style.setProperty("--g-level", String(level - 1));

    if (!line) {
      el.className = "g-row";
      el.replaceChildren();
      return;
    }
    switch (line.kind) {
      case "row":
        this.fillRow(el, line.row, i);
        return;
      case "group":
        this.fillGroup(el, line.node, i);
        return;
      case "status":
        this.fillStatus(el, line);
        return;
    }
  }

  private signature(i: number, line: Line | undefined): string {
    const base = `${i}|${i === this.active}`;
    if (!line) return `${base}|-`;
    switch (line.kind) {
      case "row":
        return line.row ? `${base}|r|${line.row.id}|${line.row.version}|${this.selected.has(line.row.id)}|${line.row === this.model.rows.get(line.row.id)}` : `${base}|p`;
      case "group":
        return `${base}|g|${JSON.stringify(line.node.path)}|${line.node.expanded}|${line.node.count}`;
      case "status":
        return `${base}|s|${line.state}`;
    }
  }

  private fillRow(el: HTMLElement, row: Row | undefined, i: number): void {
    const cells: HTMLElement[] = [];
    const check = document.createElement("div");
    check.className = "g-cell g-check";
    check.setAttribute("role", "gridcell");
    cells.push(check);
    if (!row) {
      el.className = `g-row g-placeholder${i === this.active ? " g-active" : ""}`;
      for (const f of this.cols) {
        const c = document.createElement("div");
        c.className = "g-cell";
        c.setAttribute("role", "gridcell");
        const bar = document.createElement("span");
        bar.className = "g-skeleton";
        bar.style.width = `${40 + ((i * 7 + f.name.length * 13) % 50)}%`;
        c.append(bar);
        cells.push(c);
      }
      el.replaceChildren(...cells, filler());
      return;
    }
    const sel = this.selected.has(row.id);
    el.className = `g-row g-data${sel ? " g-selected" : ""}${i === this.active ? " g-active" : ""}`;
    el.setAttribute("aria-selected", String(sel));
    el.dataset.id = row.id;
    const box = icon(sel ? "check_box" : "check_box_outline_blank", "icon-sm g-checkbox");
    box.title = strings.selectRow;
    check.append(box);
    this.cols.forEach((f, ci) => {
      const c = document.createElement("div");
      c.className = `g-cell g-t-${f.type}${isNumeric(f) ? " g-num" : ""}`;
      c.setAttribute("role", "gridcell");
      c.setAttribute("aria-colindex", String(ci + 2));
      const v = row[f.name];
      if (f.type === "bool") {
        if (v === true) c.append(icon("check", "icon-sm g-true"));
        else if (v === false) c.append(icon("remove", "icon-sm g-false"));
        const sr = document.createElement("span");
        sr.className = "visually-hidden";
        sr.textContent = formatValue(f, v);
        c.append(sr);
      } else {
        const text = formatValue(f, v);
        c.textContent = text;
        if (f.type === "string" || f.type === "text") c.title = text;
      }
      cells.push(c);
    });
    el.replaceChildren(...cells, filler());
  }

  private fillGroup(el: HTMLElement, node: GroupNode, i: number): void {
    el.className = `g-row g-grouprow${i === this.active ? " g-active" : ""}`;
    el.setAttribute("aria-expanded", String(node.expanded));
    delete el.dataset.id;
    const f = this.byName.get(this.group[node.level] ?? "");
    const toggle = document.createElement("div");
    toggle.className = "g-cell g-check";
    toggle.setAttribute("role", "gridcell");
    toggle.append(icon(node.expanded ? "expand_more" : "chevron_right", "icon-sm"));
    toggle.title = node.expanded ? strings.collapse : strings.expand;
    const cells: HTMLElement[] = [toggle];
    this.cols.forEach((col, ci) => {
      const c = document.createElement("div");
      c.className = `g-cell${isNumeric(col) ? " g-num" : ""}`;
      c.setAttribute("role", "gridcell");
      c.setAttribute("aria-colindex", String(ci + 2));
      if (ci === 0) {
        c.classList.add("g-grouplabelcell");
        const name = document.createElement("span");
        name.className = "g-groupname";
        name.textContent = `${f?.title ?? ""}: `;
        const val = document.createElement("strong");
        val.textContent = f ? formatKey(f, node.key) : String(node.key);
        const count = document.createElement("span");
        count.className = "g-groupcount";
        count.textContent = formatCount(node.count);
        c.append(name, val, count);
        c.title = `${name.textContent}${val.textContent} (${count.textContent})`;
      } else {
        fillAggregate(c, col, node.aggregates[col.name]);
      }
      cells.push(c);
    });
    el.replaceChildren(...cells, filler());
  }

  private fillStatus(el: HTMLElement, line: Extract<Line, { kind: "status" }>): void {
    el.className = "g-row g-statusrow";
    delete el.dataset.id;
    const c = document.createElement("div");
    c.className = "g-cell g-statuscell";
    c.setAttribute("role", "gridcell");
    if (line.state === "loading") c.textContent = strings.loading;
    else if (line.state === "more" && line.of.kind === "groups") c.textContent = strings.moreGroups(formatCount(line.of.groups.length), formatCount(line.of.total));
    else {
      c.textContent = `${strings.failed} `;
      const b = document.createElement("button");
      b.type = "button";
      b.className = "link-button";
      b.textContent = strings.retry;
      b.addEventListener("click", () => this.model.retry(line.of));
      c.append(b);
    }
    el.replaceChildren(c);
  }

  private renderFoot(): void {
    const t = this.model.totals;
    const row = document.createElement("div");
    row.className = "g-row g-total";
    row.setAttribute("role", "row");
    const sigma = document.createElement("div");
    sigma.className = "g-cell g-check";
    sigma.setAttribute("role", "gridcell");
    sigma.append(icon("functions", "icon-sm"));
    row.append(sigma);
    for (const f of this.cols) {
      const c = document.createElement("div");
      c.className = `g-cell${isNumeric(f) ? " g-num" : ""}`;
      c.setAttribute("role", "gridcell");
      if (t) fillAggregate(c, f, t.aggregates[f.name]);
      row.append(c);
    }
    row.append(filler());
    const sig = JSON.stringify([t, this.cols.map((c) => c.name)]);
    if (this.foot.dataset.sig !== sig) {
      this.foot.dataset.sig = sig;
      this.foot.replaceChildren(row);
    }
  }

  private renderOverlay(length: number): void {
    const m = this.model;
    let content: (Node | string)[] = [];
    if (m.state === "loading" && length === 0) content = [strings.loading];
    else if (m.state === "error") {
      const b = document.createElement("button");
      b.type = "button";
      b.className = "link-button g-retry";
      b.textContent = strings.retry;
      content = [`${strings.failed} `, b];
    } else if (m.state === "ready" && length === 0) content = [strings.noRows];
    const sig = content.map((c) => (typeof c === "string" ? c : "btn")).join("|");
    if (this.overlay.dataset.sig === sig) return;
    this.overlay.dataset.sig = sig;
    this.overlay.hidden = content.length === 0;
    this.overlay.replaceChildren(...content);
    this.classList.toggle("g-busy", m.state === "loading");
  }

  private renderCount(): void {
    const n = this.model.totals?.count;
    let text = n === undefined ? "" : n === 1 ? strings.oneRow : strings.rows(formatCount(n));
    if (this.selected.size > 0) text += ` · ${strings.selected(formatCount(this.selected.size))}`;
    if (this.countText.textContent !== text) this.countText.textContent = text;
  }

  private updateHeadCheck(): void {
    const n = this.selected.size;
    const loaded = this.model.totals?.count ?? 0;
    this.headCheck.checked = n > 0 && n >= loaded;
    this.headCheck.indeterminate = n > 0 && n < loaded;
  }

  // --- interaction ---

  private lineIndex(ev: Event): number {
    const el = (ev.target as Element).closest<HTMLElement>(".g-row");
    return el?.dataset.line === undefined ? -1 : Number(el.dataset.line);
  }

  private onClick(ev: MouseEvent): void {
    const i = this.lineIndex(ev);
    if (i < 0) return;
    const line = this.model.line(i);
    if (!line) return;
    if (line.kind === "group") {
      this.setActiveLine(i, false);
      this.model.toggle(line.node);
      return;
    }
    if (line.kind !== "row" || !line.row) return;
    const inCheck = (ev.target as Element).closest(".g-check") !== null;
    if (ev.shiftKey && this.anchor >= 0) {
      this.selectRange(this.anchor, i, ev.ctrlKey || ev.metaKey);
    } else if (ev.ctrlKey || ev.metaKey || inCheck) {
      this.toggleSelected(line.row.id);
      this.anchor = i;
    } else {
      this.selected.clear();
      this.selected.add(line.row.id);
      this.anchor = i;
      this.selectionChanged();
    }
    this.setActiveLine(i, false);
    if (!inCheck && !ev.shiftKey && !ev.ctrlKey && !ev.metaKey) this.scroller.focus({ preventScroll: true });
  }

  private onDblClick(ev: MouseEvent): void {
    const i = this.lineIndex(ev);
    const line = this.model.line(i);
    if (line?.kind === "row" && line.row && !(ev.target as Element).closest(".g-check")) {
      this.dispatchEvent(new CustomEvent("rowopen", { detail: { row: line.row } }));
    }
  }

  private onKey(ev: KeyboardEvent): void {
    if (ev.target !== this.scroller) return;
    const m = this.model;
    const page = Math.max(1, Math.floor((this.scroller.clientHeight - this.head.offsetHeight) / this.rowH) - 1);
    const ctrl = ev.ctrlKey || ev.metaKey;
    const line = m.line(this.active);
    let to = -1;
    switch (ev.key) {
      case "ArrowDown":
        to = Math.min(m.length - 1, this.active + 1);
        break;
      case "ArrowUp":
        to = Math.max(0, this.active - 1);
        break;
      case "PageDown":
        to = Math.min(m.length - 1, this.active + page);
        break;
      case "PageUp":
        to = Math.max(0, this.active - page);
        break;
      case "Home":
        to = 0;
        break;
      case "End":
        to = m.length - 1;
        break;
      case "ArrowRight":
        if (line?.kind === "group") {
          ev.preventDefault();
          if (!line.node.expanded) m.toggle(line.node, true);
          else this.setActiveLine(this.active + 1, true);
        }
        return;
      case "ArrowLeft": {
        ev.preventDefault();
        if (line?.kind === "group" && line.node.expanded) {
          m.toggle(line.node, false);
          return;
        }
        // To the group the line belongs to.
        const level = line?.kind === "group" ? line.node.level : this.group.length;
        for (let i = this.active - 1; i >= 0; i--) {
          const l = m.line(i);
          if (l?.kind === "group" && l.node.level < level) {
            this.setActiveLine(i, true);
            break;
          }
        }
        return;
      }
      case "Enter":
        ev.preventDefault();
        if (line?.kind === "group") m.toggle(line.node);
        else if (line?.kind === "row" && line.row) this.dispatchEvent(new CustomEvent("rowopen", { detail: { row: line.row } }));
        return;
      case " ":
        ev.preventDefault();
        if (line?.kind === "group") m.toggle(line.node);
        else if (line?.kind === "row" && line.row) {
          this.toggleSelected(line.row.id);
          this.anchor = this.active;
        }
        return;
      case "a":
      case "A":
        if (!ctrl) return;
        ev.preventDefault();
        void this.selectAll();
        return;
      case "c":
      case "C":
        if (!ctrl) return;
        ev.preventDefault();
        void this.copySelection();
        return;
      case "Escape":
        if (this.selected.size > 0) {
          ev.preventDefault();
          this.clearSelection();
        }
        return;
      default:
        return;
    }
    ev.preventDefault();
    if (m.length === 0) return;
    if (this.active < 0) to = Math.max(0, to);
    if (ev.shiftKey) {
      if (this.anchor < 0) this.anchor = Math.max(0, this.active);
      this.selectRange(this.anchor, to, false);
    } else {
      this.anchor = to;
    }
    this.setActiveLine(to, true);
  }

  private setActiveLine(i: number, scroll: boolean): void {
    this.active = i;
    const line = this.model.line(i);
    this.activeId = line?.kind === "row" && line.row ? line.row.id : "";
    if (scroll) this.scrollToLine(i);
    this.signatures = [];
    this.schedule();
    if (line?.kind === "row" && line.row) this.dispatchEvent(new CustomEvent("rowfocus", { detail: { row: line.row } }));
  }

  private scrollToLine(i: number): void {
    const top = i * this.rowH;
    const viewTop = this.scroller.scrollTop;
    const viewH = this.scroller.clientHeight - this.head.offsetHeight - this.foot.offsetHeight;
    if (top < viewTop) this.scroller.scrollTop = top;
    else if (top + this.rowH > viewTop + viewH) this.scroller.scrollTop = top + this.rowH - viewH;
  }

  private toggleSelected(id: string): void {
    if (this.selected.has(id)) this.selected.delete(id);
    else this.selected.add(id);
    this.selectionChanged();
  }

  private selectRange(a: number, b: number, add: boolean): void {
    if (!add) this.selected.clear();
    const [lo, hi] = a <= b ? [a, b] : [b, a];
    for (let i = lo; i <= hi; i++) {
      const l = this.model.line(i);
      if (l?.kind === "row" && l.row) this.selected.add(l.row.id);
    }
    this.selectionChanged();
  }

  private selectionChanged(): void {
    this.signatures = [];
    this.schedule();
    closeMenu();
    this.dispatchEvent(new CustomEvent("selectionchange", { detail: { count: this.selected.size } }));
  }
}

function filler(): HTMLElement {
  const d = document.createElement("div");
  d.className = "g-cell g-filler";
  d.setAttribute("role", "presentation");
  return d;
}

/** Puts a column's aggregates into a footer or group cell. */
function fillAggregate(c: HTMLElement, f: FieldDef, a: Aggregates | undefined): void {
  if (!a) return;
  const distinct = formatCount(a.distinct);
  const sum = a.sum !== undefined && isNumeric(f) ? formatNumber(a.sum, f.unit) : "";
  c.classList.add("g-agg");
  // The distinct count gives way first when the column is narrow; the sum
  // comes last, so it lines up with the numbers above it.
  const d = document.createElement("span");
  d.className = "g-agg-distinct";
  d.textContent = strings.distinct(distinct);
  c.append(d);
  if (sum) {
    const s = document.createElement("span");
    s.className = "g-agg-sum";
    s.textContent = strings.sum(sum);
    c.append(s);
  }
  c.title = strings.aggTitle(sum, distinct);
}

customElements.define("yawms-grid", YawmsGrid);

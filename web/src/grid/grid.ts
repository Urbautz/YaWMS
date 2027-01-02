// <yawms-grid>: the data grid (docs/TECH_STACK.md §5.3).
//
// - Rows are virtualized: only the visible lines plus a few around them
//   exist in the DOM, and their elements are reused while scrolling. Every
//   line has the same height (--g-row-h), which keeps the maths simple.
// - Data comes from a DataSource, page by page (model.ts): sorting,
//   filtering, grouping and aggregates run on the server.
// - Sorting: click a column title (ascending, descending, off); Shift+click
//   adds the column as a further sort key.
// - Grouping: up to three levels, chosen in the Group by menu of the group
//   bar (its button shows the current grouping) or a column's menu; group
//   lines show their count and aggregates and open on click.
// - Aggregates in group lines and the footer: one per column, chosen in the
//   column dialog (aggregate.ts): distinct values, minimum or maximum of
//   texts and dates; sum, average, minimum or maximum of numbers; the number
//   of yes or no. The row count is in the group bar.
// - Selection: click selects a row, Ctrl/⌘+click adds or removes one,
//   Shift+click selects a range; the checkbox column works like Ctrl+click.
// - Keyboard (WAI-ARIA treegrid, one row at a time): ArrowUp/ArrowDown,
//   PageUp/PageDown, Home/End move; Shift extends the selection; Space
//   selects; Enter opens the row (or a group); ArrowRight/ArrowLeft open and
//   close groups; Ctrl+A selects all; Ctrl+C copies the selection as TSV
//   with the column titles first (pastes into spreadsheets as a table).
// - Context menu (config rowMenu): a right-click on a row (or the menu
//   key, Shift+F10) selects it unless it is selected already, and asks the host for the
//   menu ("rowmenu"); copyCell and copySelection are there for it. A
//   right-click on a column title opens the column's menu (sort, group by,
//   hide, freeze …), the one of its ⋮ button.
// - Columns: the Columns button in the group bar opens the column dialog
//   (columns.ts): show, hide and reorder them (drag and drop), choose their
//   aggregates and freeze up to 4 of the first columns (they stay in place
//   when scrolling sideways, position: sticky). Resize a column by
//   dragging the right edge of its title; double-click it for the default
//   width.
// - fixedOrder (config): a short list whose order matters, usually with a
//   local source (local.ts): no sorting, grouping or totals.
//
// Events: "rowopen" {row} (double-click, Enter), "rowfocus" {row} (the active
// row changed), "selectionchange" {count}, "statechange" (sort, grouping or
// columns changed: read .viewState), "dataerror" {error}, "notice" {message}
// (something to tell the user, e.g. "4 rows copied."), "loaded" {count, ms}
// (a load or reload answered: matching rows, time taken), "rowmenu" {row,
// field?, x, y} (the context menu of row: the column under the pointer, the
// point to open it at).

import { aggOf, aggRequest, aggText, clampFrozen, maxFrozen } from "./aggregate.ts";
import { copyText } from "./clipboard.ts";
import { openColorRulesDialog } from "./colorrules.ts";
import { cleanRules, rowColors, styleClass } from "./colors.ts";
import { type ColumnLayout, openColumnDialog } from "./columns.ts";
import { codesSummary, fieldTip, fieldTitle, formatCount, formatKey, formatValue, isNumeric, linkHref, numberInput, tableText } from "./format.ts";
import { GridModel, type GroupNode, type Line, visibleRange } from "./model.ts";
import { closeMenu, icon, iconButton, type MenuEntry, openMenu, separator } from "./popup.ts";
import type { AggFn, Aggregates, ColorRule, DataSource, FieldDef, FilterGroup, Limits, Row, SortKey, ViewState } from "./types.ts";

export const strings = {
  groupBy: "Group by",
  groupHint: (by: string) => `Group by: ${by}`,
  groupLevel: (f: string, level: number) => `${f} (${level})`,
  ungroup: "Remove grouping",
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
  freezeHere: "Freeze up to this column",
  unfreeze: "Unfreeze columns",
  columns: "Columns",
  colorRules: "Coloring rules",
  colors: "Colors",
  columnMenu: (f: string) => `Menu of column ${f}`,
  chooseColumns: "Columns",
  chooseColumnsHint: "Columns: show, hide and order them, choose their totals, freeze the first ones",
  sortHint: "Click to sort, Shift+click to add a sort key",
  expand: "Open group",
  collapse: "Close group",
  tooManyToSelect: (n: string) => `Only the first ${n} rows can be selected at once.`,
  copied: (n: string) => `${n} rows copied.`,
  cellCopied: "Cell copied.",
} as const;

const defaultWidths: Record<FieldDef["type"], number> = {
  code: 130,
  string: 200,
  text: 260,
  rows: 220,
  mltext: 260,
  condition: 320,
  number: 120,
  int: 90,
  bool: 80,
  datetime: 150,
  date: 110,
  choice: 120,
  codes: 200,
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
  /** The host shows a context menu for rows ("rowmenu"); else a right-click opens the browser's. */
  rowMenu?: boolean;
  /** The rows stay in the source's order, for a short list whose order matters: no sorting, grouping or totals. */
  fixedOrder?: boolean;
  /** Extra class names for a row's line. */
  rowClass?: (row: Row) => string;
  /** The limits of filters: given, the user can color rows by rules (their conditions are filters). */
  limits?: Limits;
}

let nextGridId = 0;

/** A text for one cell of copied rows: without tabs and line breaks. */
function cleanCell(s: string): string {
  return s.replace(/[\t\r\n]+/g, " ");
}

/**
 * The value v of field f as copied: numbers without thousands separators, in
 * the preferred unit (named in the column title) and with the preferred
 * decimal mark, so a spreadsheet reads them as numbers; the rest as shown.
 */
function cellText(f: FieldDef, v: unknown): string {
  return cleanCell(isNumeric(f) ? numberInput(f, v) : formatValue(f, v));
}

export class YawmsGrid extends HTMLElement {
  private fields: FieldDef[] = [];
  private byName = new Map<string, FieldDef>();
  private cols: FieldDef[] = [];
  private widths: Record<string, number> = {};
  /** Aggregate chosen per column; absent: the type's default. */
  private aggs: Record<string, AggFn> = {};
  /** Frozen visible columns, from the first one; clamp with frozenCount. */
  private frozen = 0;
  /** The coloring rules, in order. */
  private colors: ColorRule[] = [];
  /** Counts changes of the rules: part of a row's signature, so rows are colored again. */
  private colorGen = 0;
  private limits: Limits | undefined;
  private source!: DataSource;
  private sort: SortKey[] = [];
  private defaultSort: SortKey[] = [];
  private group: string[] = [];
  private maxGroup = 3;
  private query: { filter?: FilterGroup; search?: string; asOf?: string } = {};
  private model!: GridModel;
  private readonly uid = `g${nextGridId++}`;

  private groupBar!: HTMLElement;
  private groupButton!: HTMLButtonElement;
  /** The grouping, after "Group by" in its button. */
  private groupValue!: HTMLElement;
  private columnsButton!: HTMLButtonElement;
  private colorsButton!: HTMLButtonElement;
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
  private rowMenu = false;
  private fixedOrder = false;
  private rowClass: (row: Row) => string = () => "";

  /** Sets the grid up; call once. */
  configure(cfg: GridConfig): void {
    this.fields = cfg.fields.filter((f) => !f.detailOnly);
    this.byName = new Map(this.fields.map((f) => [f.name, f]));
    this.defaultSort = cfg.defaultSort ?? [];
    this.maxGroup = cfg.maxGroup ?? 3;
    this.rowMenu = cfg.rowMenu === true;
    this.fixedOrder = cfg.fixedOrder === true;
    if (cfg.rowClass) this.rowClass = cfg.rowClass;
    this.limits = cfg.limits;
    this.source = cfg.source;
    const st = cfg.state ?? {};
    this.colors = this.limits ? cleanRules(st.colors, this.byName) : [];
    this.sort = (st.sort ?? []).filter((s) => this.byName.has(s.field));
    this.group = (st.group ?? []).filter((g) => this.byName.get(g)?.groupable).slice(0, this.maxGroup);
    const cols = (st.columns ?? []).map((c) => this.byName.get(c)).filter((f): f is FieldDef => f !== undefined);
    this.cols = cols.length > 0 ? cols : this.fields.filter((f) => !f.hidden);
    this.widths = { ...(st.widths ?? {}) };
    this.aggs = { ...(st.aggregates ?? {}) };
    this.frozen = clampFrozen(st.frozen, this.cols.length);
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

  /** Puts a host's control (e.g. saved views) in the group bar, after Group by; call after configure. */
  addControl(el: HTMLElement): void {
    this.groupBar.insertBefore(el, this.countText);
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
        aggregate: this.fixedOrder ? [] : aggRequest(this.cols, this.aggs),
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
  get viewState(): Pick<ViewState, "sort" | "group" | "columns" | "widths" | "aggregates" | "frozen" | "colors"> {
    return {
      sort: this.sort,
      group: this.group,
      columns: this.cols.map((c) => c.name),
      widths: this.widths,
      aggregates: this.aggs,
      frozen: this.frozenCount,
      colors: this.colors,
    };
  }

  /** Opens the dialog of the coloring rules (only with limits); the focus goes back to returnFocus. */
  openColorRules(returnFocus: HTMLElement = this.colorsButton): void {
    if (!this.limits) return;
    closeMenu();
    openColorRulesDialog({
      fields: this.fields,
      columns: this.cols,
      source: this.source,
      limits: this.limits,
      rules: this.colors,
      returnFocus,
      apply: (rules) => {
        this.colors = rules;
        this.colorGen++;
        this.renderColorsButton();
        this.schedule();
        this.emitState();
      },
    });
  }

  /** The frozen columns, at most all visible ones. */
  private get frozenCount(): number {
    return clampFrozen(this.frozen, this.cols.length);
  }

  /** The Group by menu: the groupable fields as checkboxes, in the order chosen (numbered levels). */
  private openGroupMenu(): void {
    const fields = this.fields.filter((f) => f.groupable);
    // The menu redraws the same entries after a choice (keepOpen): update brings them up to date.
    const items = fields.map(
      (f): MenuEntry => ({
        label: f.title,
        keepOpen: true,
        run: () => {
          this.toggleGroup(f.name);
          update();
        },
      }),
    );
    const ungroup: MenuEntry = { label: strings.ungroup, icon: "close", run: () => this.setGroup([]) };
    const update = () => {
      fields.forEach((f, i) => {
        const level = this.group.indexOf(f.name);
        const e = items[i]!;
        e.checked = level >= 0;
        e.label = level >= 0 && this.group.length > 1 ? strings.groupLevel(f.title, level + 1) : f.title;
        e.disabled = level < 0 && this.group.length >= this.maxGroup;
      });
      ungroup.disabled = this.group.length === 0;
    };
    update();
    openMenu(this.groupButton, [...items, separator, ungroup], strings.groupBy);
  }

  private toggleGroup(name: string): void {
    this.setGroup(this.group.includes(name) ? this.group.filter((g) => g !== name) : [...this.group, name]);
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
    // Tab-separated with the column titles first: pastes into Excel as a table.
    const lines = [this.cols.map((c) => cleanCell(isNumeric(c) ? fieldTitle(c) : c.title)).join("\t"), ...rows.map((r) => this.cols.map((c) => cellText(c, r[c.name])).join("\t"))];
    if (!(await copyText(`${lines.join("\r\n")}\r\n`))) throw new Error("copy refused");
    this.dispatchEvent(new CustomEvent("notice", { detail: { message: strings.copied(formatCount(rows.length)) } }));
    return rows.length;
  }

  /** Copies the value of field in row, as copySelection writes it. Rejects if the browser refuses. */
  async copyCell(row: Row, field: string): Promise<void> {
    const f = this.byName.get(field);
    if (!f) return;
    if (!(await copyText(cellText(f, row[f.name])))) throw new Error("copy refused");
    this.dispatchEvent(new CustomEvent("notice", { detail: { message: strings.cellCopied } }));
  }

  /** Opens the column dialog; the focus goes back to returnFocus (default: the Columns button). */
  openColumnChooser(returnFocus: HTMLElement = this.columnsButton): void {
    closeMenu();
    const layout = (cols: FieldDef[], aggs: Record<string, AggFn>, frozen: number): ColumnLayout => ({
      // The visible columns in their order, then the others in the list's order.
      columns: [...cols, ...this.fields.filter((f) => !cols.includes(f))].map((f) => ({ name: f.name, visible: cols.includes(f), agg: aggOf(f, aggs[f.name]) })),
      frozen,
    });
    openColumnDialog({
      fields: this.fields,
      layout: layout(this.cols, this.aggs, this.frozenCount),
      defaults: layout(
        this.fields.filter((f) => !f.hidden),
        {},
        0,
      ),
      returnFocus,
      noTotals: this.fixedOrder,
      apply: (l) => {
        const cols = l.columns.filter((c) => c.visible).map((c) => this.byName.get(c.name)).filter((f): f is FieldDef => f !== undefined);
        if (cols.length === 0) return;
        this.cols = cols;
        // Only choices that differ from the default are kept.
        this.aggs = {};
        for (const c of l.columns) {
          const f = this.byName.get(c.name);
          if (f && c.agg !== aggOf(f, undefined)) this.aggs[c.name] = c.agg;
        }
        this.frozen = clampFrozen(l.frozen, cols.length);
        if (l.resetWidths) this.widths = {};
        this.columnsChanged();
      },
    });
  }

  focusGrid(): void {
    this.scroller.focus();
  }

  // --- building ---

  private build(label: string): void {
    this.classList.add("g");
    // Group bar: Columns, Group by (showing the grouping), the host's controls (addControl), the row count.
    this.groupBar = document.createElement("div");
    this.groupBar.className = "g-groupbar";
    this.columnsButton = iconButton("view_column", strings.chooseColumnsHint, "g-button g-small g-columnsbutton", strings.chooseColumns);
    this.columnsButton.setAttribute("aria-haspopup", "dialog");
    this.columnsButton.addEventListener("click", () => this.openColumnChooser(this.columnsButton));
    this.colorsButton = iconButton("format_color_fill", strings.colorRules, "g-button g-small g-colorsbutton", strings.colors);
    this.colorsButton.setAttribute("aria-haspopup", "dialog");
    this.colorsButton.hidden = !this.limits;
    this.colorsButton.addEventListener("click", () => this.openColorRules(this.colorsButton));
    this.renderColorsButton();
    // "Group by", then the grouping itself ("Active › Created"; none without one), the caret.
    this.groupButton = iconButton("segment", strings.groupBy, "g-button g-small g-groupbutton", strings.groupBy);
    this.groupValue = document.createElement("span");
    this.groupValue.className = "g-barvalue";
    this.groupButton.append(this.groupValue, icon("arrow_drop_down", "icon-sm g-groupcaret"));
    this.groupButton.hidden = this.fixedOrder || !this.fields.some((f) => f.groupable);
    this.groupButton.addEventListener("click", () => this.openGroupMenu());
    this.countText = document.createElement("span");
    this.countText.className = "g-count";
    this.countText.setAttribute("aria-live", "polite");
    this.groupBar.append(this.columnsButton, this.colorsButton, this.groupButton, this.countText);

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
    this.foot.hidden = this.fixedOrder;
    this.scroller.append(this.head, this.body, this.foot);

    this.overlay = document.createElement("div");
    this.overlay.className = "g-overlay";
    this.overlay.setAttribute("aria-live", "polite");

    this.replaceChildren(this.groupBar, this.scroller, this.overlay);

    this.scroller.addEventListener("scroll", () => this.schedule(), { passive: true });
    this.scroller.addEventListener("keydown", (ev) => this.onKey(ev));
    this.body.addEventListener("click", (ev) => this.onClick(ev));
    this.body.addEventListener("dblclick", (ev) => this.onDblClick(ev));
    // On the scroller, so the keyboard's menu key (and Shift+F10) on the focused grid counts too.
    this.scroller.addEventListener("contextmenu", (ev) => this.onContextMenu(ev));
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
    // Where the frozen columns stick: after the check column and the frozen ones before.
    let left = checkWidth;
    for (let i = 0; i < this.frozenCount; i++) {
      this.style.setProperty(`--g-fl${i}`, `${left}px`);
      left += this.width(this.cols[i]!);
    }
  }

  /** Makes cell (column ci, -1: the check column) stick to the left if it is frozen. */
  private freezeCell(cell: HTMLElement, ci: number): void {
    const n = this.frozenCount;
    if (n === 0 || ci >= n) return;
    cell.classList.add("g-frozen");
    if (ci === n - 1) cell.classList.add("g-frozen-last");
    cell.style.left = ci < 0 ? "0" : `var(--g-fl${ci})`;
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
    this.freezeCell(checkCell, -1);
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

      const btn = document.createElement(this.fixedOrder ? "span" : "button");
      if (btn instanceof HTMLButtonElement) btn.type = "button";
      btn.className = this.fixedOrder ? "g-sort g-fixed" : "g-sort";
      // The title, the field's description below it, then how to sort.
      btn.title = [fieldTitle(f), fieldTip(f), this.fixedOrder ? "" : strings.sortHint].filter(Boolean).join("\n");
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
      if (!this.fixedOrder) btn.addEventListener("click", (ev) => this.clickSort(f, (ev as MouseEvent).shiftKey));

      const menuBtn = iconButton("more_vert", strings.columnMenu(f.title), "g-icon-button g-colmenu");
      menuBtn.addEventListener("click", () => this.openColumnMenu(f, menuBtn));
      // A right-click on the title (or the menu key on it): the same menu, at the pointer.
      cell.addEventListener("contextmenu", (ev) => {
        ev.preventDefault();
        const fromKey = ev.clientX === 0 && ev.clientY === 0;
        this.openColumnMenu(f, menuBtn, fromKey ? undefined : { x: ev.clientX, y: ev.clientY });
      });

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
      this.freezeCell(cell, ci);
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

  /** The menu of column f, below anchor (its ⋮ button), or at a point (a right-click on the title). */
  private openColumnMenu(f: FieldDef, anchor: HTMLElement, at?: { x: number; y: number }): void {
    const ci = this.cols.indexOf(f);
    const order: (MenuEntry | typeof separator)[] = [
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
    ];
    const entries: (MenuEntry | typeof separator)[] = [
      ...(this.fixedOrder ? [] : order),
      { label: strings.hideColumn, icon: "visibility_off", disabled: this.cols.length <= 1, run: () => this.toggleColumn(f) },
      separator,
      {
        label: strings.freezeHere,
        icon: "keep",
        disabled: this.frozenCount === ci + 1 || ci >= maxFrozen || ci === this.cols.length - 1,
        run: () => this.setFrozen(ci + 1),
      },
      { label: strings.unfreeze, icon: "close", disabled: this.frozenCount === 0, run: () => this.setFrozen(0) },
      separator,
      { label: strings.columns, icon: "view_column", run: () => this.openColumnChooser(anchor) },
      ...(this.limits ? [{ label: strings.colorRules, icon: "format_color_fill", run: () => this.openColorRules(anchor) }] : []),
    ];
    openMenu(anchor, entries, strings.columnMenu(f.title), at);
  }

  private setFrozen(n: number): void {
    this.frozen = clampFrozen(n, this.cols.length);
    this.buildHead();
    this.emitState();
  }

  private toggleColumn(f: FieldDef): void {
    const i = this.cols.indexOf(f);
    if (i >= 0) {
      if (this.cols.length <= 1) return;
      this.cols = this.cols.filter((c) => c !== f);
      if (i < this.frozenCount) this.frozen--; // the other frozen columns stay frozen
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

  /** The Colors button stands out while there are rules. */
  private renderColorsButton(): void {
    this.colorsButton.classList.toggle("g-on", this.colors.length > 0);
  }

  /** The Group by button shows the grouping after its label ("Active › Created"); nothing while there is none. */
  private renderGroupBar(): void {
    const grouped = this.group.length > 0;
    const by = this.group.map((n) => this.byName.get(n)?.title ?? n).join(" › ");
    this.groupValue.textContent = by;
    this.groupValue.hidden = !grouped;
    const hint = grouped ? strings.groupHint(by) : strings.groupBy;
    this.groupButton.title = hint;
    this.groupButton.setAttribute("aria-label", hint);
    this.groupButton.classList.toggle("g-grouped", this.group.length > 0);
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
        return line.row ? `${base}|r|${line.row.id}|${line.row.version}|${this.selected.has(line.row.id)}|${line.row === this.model.rows.get(line.row.id)}|${this.colorGen}` : `${base}|p`;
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
    this.freezeCell(check, -1);
    cells.push(check);
    if (!row) {
      el.className = `g-row g-placeholder${i === this.active ? " g-active" : ""}`;
      for (const [ci, f] of this.cols.entries()) {
        const c = document.createElement("div");
        c.className = "g-cell";
        c.setAttribute("role", "gridcell");
        this.freezeCell(c, ci);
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
    const colors = rowColors(this.colors, row, this.byName);
    const rowStyle = styleClass(colors.row);
    el.className = `g-row g-data${sel ? " g-selected" : ""}${i === this.active ? " g-active" : ""}${rowStyle ? ` g-colored ${rowStyle}` : ""} ${this.rowClass(row)}`.trimEnd();
    el.setAttribute("aria-selected", String(sel));
    el.dataset.id = row.id;
    const box = icon(sel ? "check_box" : "check_box_outline_blank", "icon-sm g-checkbox");
    box.title = strings.selectRow;
    check.append(box);
    this.cols.forEach((f, ci) => {
      const c = document.createElement("div");
      const cellStyle = styleClass(colors.cells.get(f.name));
      c.className = `g-cell g-t-${f.type}${isNumeric(f) ? " g-num" : ""}${cellStyle ? ` g-colored ${cellStyle}` : ""}`;
      c.setAttribute("role", "gridcell");
      c.setAttribute("aria-colindex", String(ci + 2));
      this.freezeCell(c, ci);
      const v = row[f.name];
      if (f.type === "bool") {
        if (v === true) c.append(icon("check", "icon-sm g-true"));
        else if (v === false) c.append(icon("remove", "icon-sm g-false"));
        const sr = document.createElement("span");
        sr.className = "visually-hidden";
        sr.textContent = formatValue(f, v);
        c.append(sr);
      } else {
        const text = formatValue(f, v, row);
        const href = linkHref(f, v);
        if (href) {
          const a = document.createElement("a");
          a.href = href;
          a.target = "_blank";
          a.rel = "noopener noreferrer";
          a.textContent = text;
          a.tabIndex = -1;
          c.append(a);
        } else c.textContent = (f.type === "codes" && Array.isArray(v) && codesSummary(v)) || text; // many codes: "12 entries"
        if (f.type === "string" || f.type === "text" || f.type === "codes" || f.type === "rows") c.title = text;
        else if (f.type === "mltext") c.title = tableText(f, v); // every language: "de: Kiste, en: Box"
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
    toggle.append(icon(node.expanded ? "keyboard_arrow_down" : "chevron_right", "icon-sm"));
    toggle.title = node.expanded ? strings.collapse : strings.expand;
    this.freezeCell(toggle, -1);
    const cells: HTMLElement[] = [toggle];
    this.cols.forEach((col, ci) => {
      const c = document.createElement("div");
      c.className = `g-cell${isNumeric(col) ? " g-num" : ""}`;
      c.setAttribute("role", "gridcell");
      c.setAttribute("aria-colindex", String(ci + 2));
      this.freezeCell(c, ci);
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
        fillAggregate(c, col, aggOf(col, this.aggs[col.name]), node.aggregates[col.name]);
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
    if (this.fixedOrder) return;
    const t = this.model.totals;
    const row = document.createElement("div");
    row.className = "g-row g-total";
    row.setAttribute("role", "row");
    const sigma = document.createElement("div");
    sigma.className = "g-cell g-check";
    sigma.setAttribute("role", "gridcell");
    sigma.append(icon("functions", "icon-sm"));
    this.freezeCell(sigma, -1);
    row.append(sigma);
    for (const [ci, f] of this.cols.entries()) {
      const c = document.createElement("div");
      c.className = `g-cell${isNumeric(f) ? " g-num" : ""}`;
      c.setAttribute("role", "gridcell");
      this.freezeCell(c, ci);
      if (t) fillAggregate(c, f, aggOf(f, this.aggs[f.name]), t.aggregates[f.name]);
      row.append(c);
    }
    row.append(filler());
    const sig = JSON.stringify([t, this.cols.map((c) => c.name), this.aggs, this.frozenCount]);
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

  /**
   * Right-click on a row (or the menu key on the grid: the active row): the
   * row is selected unless it already is (then the selection stays), it
   * becomes the active one, and "rowmenu" asks the host for its menu, with
   * the column under the pointer. On a group line the browser's own menu
   * opens; a column title has its own (buildHead).
   */
  private onContextMenu(ev: MouseEvent): void {
    if (!this.rowMenu) return;
    const fromKey = ev.target === this.scroller;
    const i = fromKey ? this.active : this.lineIndex(ev);
    const line = i >= 0 ? this.model.line(i) : undefined;
    if (line?.kind !== "row" || !line.row) return;
    ev.preventDefault();
    const row = line.row;
    if (!this.selected.has(row.id)) {
      this.selected.clear();
      this.selected.add(row.id);
      this.anchor = i;
      this.selectionChanged();
    }
    this.setActiveLine(i, fromKey);
    const cell = fromKey ? null : (ev.target as Element).closest<HTMLElement>(".g-cell[aria-colindex]");
    const field = cell ? this.cols[Number(cell.getAttribute("aria-colindex")) - 2]?.name : undefined;
    let { clientX: x, clientY: y } = ev;
    if (fromKey) {
      const el = this.pool.find((p) => !p.hidden && p.dataset.line === String(i));
      const r = (el ?? this.scroller).getBoundingClientRect();
      x = r.left + 24;
      y = el ? r.bottom : r.top;
    }
    this.scroller.focus({ preventScroll: true });
    this.dispatchEvent(new CustomEvent("rowmenu", { detail: { row, field, x, y } }));
  }

  /** The element that has the focus in the grid, e.g. to return it to after a menu. */
  get focusElement(): HTMLElement {
    return this.scroller;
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

/** Puts a column's aggregate fn into a footer or group cell. */
function fillAggregate(c: HTMLElement, f: FieldDef, fn: AggFn, a: Aggregates | undefined): void {
  const t = aggText(f, fn, a);
  if (!t) return;
  c.classList.add("g-agg");
  // The label gives way first when the column is narrow; the value of
  // numbers comes last, so it lines up with the numbers above it.
  const label = document.createElement("span");
  label.className = "g-agg-label";
  label.textContent = t.label;
  const value = document.createElement("span");
  value.className = "g-agg-value";
  value.textContent = t.value;
  if (t.labelAfter) c.append(value, label);
  else c.append(label, value);
  c.title = t.title;
}

customElements.define("yawms-grid", YawmsGrid);

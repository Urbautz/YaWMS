// <yawms-filterbar>: the filter above a grid.
//
// The bar: a quick search over the list's search fields, the "Filter"
// button, and one chip per top-level condition or group of the active
// filter (click: edit it, ✕: remove it). The search and the button
// (.controls) can be moved elsewhere, e.g. into a toolbar; they keep working
// there.
//
// The editor opens below the bar, with tabs. The first two edit the filter
// and convert into each other:
//   Builder  conditions (field · operator · value) in groups; each group
//            combines its items with AND or OR and can be negated, so groups
//            are brackets. Value editors follow the field type: text, number,
//            date with presets, yes/no, and a picker with the existing values
//            (and their counts) for "is one of" / "is none of".
//   Formula  the same filter as an expression (filterexpr.ts), with syntax
//            highlighting, e.g.
//            (code like "F*" or maxWeightKg >= 1000) and active = true
//   History  (with the history right) search history: the list shows the
//            data as it was at a chosen time, rebuilt from the records'
//            history; the filter then applies to those states. A chip
//            "As of …" shows that it is on.
// Apply (Ctrl+Enter) applies the draft, Cancel (Escape) drops it.
//
// Ctrl+F goes to the quick search of the list the focus is in (e.g. a
// related list in the detail panel), else of the first list shown; where no
// list is shown, the browser's own find stays.
//
// Events: "change" {filter, search, asOf} when the applied filter, search
// or history time changes.
//
// For the condition of a plausibility rule (FilterBarConfig.rule) the
// builder also compares a field with another one (the toggle after the
// operator) and counts the records that refer to the record ("Add count").

import {
  arity,
  clone,
  comparableFields,
  countConditions,
  dateOpNames,
  depth,
  describe,
  dropIncomplete,
  emptyFilter,
  fieldMap,
  isComplete,
  newCondition,
  newCount,
  normalize,
  opLabels,
  opNames,
  replaceAt,
  withOp,
  withoutField,
} from "./filter.ts";
import { highlight, ParseError, parse, print, type RuleSyntax } from "./filterexpr.ts";
import { attachChoices } from "./lookup.ts";
import {
  fieldUnit,
  formatCount,
  formatKey,
  formatTime,
  fromLocalInput,
  isNumeric,
  numberInput,
  parseNumberInput,
  today,
  toLocalInput,
} from "./format.ts";
import { preferences } from "./prefs.ts";
import { type Anchor, anchors, isRelative, maxRelativeCount, parseRelative, type RelUnit, relUnits, relativeValue, resolveRelative, strings as relStrings } from "./reldate.ts";
import { icon, iconButton, openMenu } from "./popup.ts";
import {
  type CompareOp,
  compareOps,
  type DataSource,
  type FieldDef,
  type FilterCondition,
  type FilterCount,
  type FilterGroup,
  type FilterNode,
  isCount,
  isGroup,
  type Limits,
  type Op,
  type Scalar,
  type ValueCount,
} from "./types.ts";

export const strings = {
  search: "Search",
  searchIn: (fields: string) => `Search in ${fields}`,
  filter: "Filter",
  editFilter: (d: string) => `Edit filter: ${d}`,
  removeCondition: (d: string) => `Remove filter: ${d}`,
  builder: "Builder",
  text: "Formula",
  historyTab: "History",
  apply: "Apply",
  cancel: "Cancel",
  clear: "Clear",
  applyHint: "Ctrl+Enter applies, Escape cancels.",
  and: "AND",
  or: "OR",
  andHint: "All conditions must match",
  orHint: "Any condition may match",
  not: "Not",
  notHint: "Negate the group: rows that do not match it",
  addCondition: "Condition",
  addGroup: "Group (brackets)",
  addCount: "Count",
  countOf: "Number of",
  countList: "Records that refer to this one",
  countWhere: "where …",
  otherField: "Other field",
  compareField: "Compare with another field",
  compareValue: "Compare with a value",
  removeGroup: "Remove group",
  remove: "Remove condition",
  field: "Field",
  operator: "Operator",
  value: "Value",
  from: "From",
  to: "To",
  yes: "Yes",
  no: "No",
  presets: "Date presets",
  relative: "Relative to today",
  fixedDate: "A fixed date",
  anchor: "From",
  direction: "Before or after",
  count: "How many",
  unit: "Unit",
  today: "Today",
  yesterday: "Yesterday",
  last7: "Last 7 days",
  thisMonth: "This month",
  lastMonth: "Last month",
  addValue: "Add a value",
  noValues: "No values",
  valueCount: (n: string) => `${n} rows`,
  emptyGroup: "No conditions yet: add one.",
  textPlaceholder: '(code like "F*" or maxWeightKg >= 1000) and active = true',
  textHelp:
    "Operators: = != > >= < <= · like / not like (* any text, ? one character) · in (…) / not in (…) · between … and … · is empty / is not empty. Combine with and, or, not and brackets. Field names or [Titles].",
  incomplete: "Fill in or remove the highlighted conditions.",
  badNumber: "Enter a number.",
  tooMany: (n: number) => `A filter can have at most ${n} conditions.`,
  tooDeep: (n: number) => `Groups can be nested at most ${n} deep.`,
  tooManyValues: (n: number) => `At most ${n} values per condition.`,
  serverReason: {
    unknownField: "This field cannot be filtered.",
    unknownOperator: "This operator is not known.",
    operatorNotAllowed: "This operator cannot be used with this field.",
    invalidValue: "This value is not valid for the field.",
    valueCount: "This condition has the wrong number of values.",
    tooDeep: "The groups are nested too deep.",
    tooManyConditions: "The filter has too many conditions.",
    tooLong: "A value is too long.",
    invalidTimeZone: "Your time zone is not known to the server.",
    invalidSearch: "The search text is too long.",
  } as Record<string, string>,
  serverOther: "The server did not accept this filter.",
  history: "Search history: show the data as it was at",
  historyTime: "Date and time to look back to",
  historyHelp: "Rebuilt from the change history. Records deleted since then are included; past states cannot be changed.",
  asOfChip: (t: string) => `As of ${t}`,
  editAsOf: (t: string) => `Change the history time: ${t}`,
  removeAsOf: "Show the current data again",
  badAsOf: "Enter the date and time to look back to.",
  futureAsOf: "Pick a time in the past.",
} as const;

export interface FilterBarConfig {
  fields: FieldDef[];
  source: DataSource;
  limits: Limits;
  /** Titles of the fields the quick search looks in. */
  searchFields: string[];
  filter?: FilterGroup;
  search?: string;
  /** The user may search the history (as of a past time). */
  history?: boolean;
  /** RFC 3339: the applied history time. */
  asOf?: string;
  /** The filter is the condition of a plausibility rule: comparisons with fields and counts. */
  rule?: RuleSyntax;
}

/** What the filter bar applies. */
export interface FilterValue {
  filter: FilterGroup;
  search: string;
  /** RFC 3339: show the data as it was then; absent: as it is now. */
  asOf?: string;
}

/** How the filter is edited: in the builder or as a formula. */
type Mode = "builder" | "text";
/** The editor's tabs: the two modes, and the history time. */
type Tab = Mode | "history";

export class YawmsFilterBar extends HTMLElement {
  private fields: FieldDef[] = [];
  private byName = new Map<string, FieldDef>();
  private source!: DataSource;
  private limits!: Limits;
  private applied: FilterGroup = emptyFilter();
  private search = "";
  private draft: FilterGroup = emptyFilter();
  /** The mode the draft is in (Apply reads it); stays while the history tab is shown. */
  private mode: Mode = "builder";
  private tab: Tab = "builder";
  private invalid = new Set<string>();
  private historyAllowed = false;
  private asOf: string | undefined;
  private historyCheck: HTMLInputElement | undefined;
  private historyInput: HTMLInputElement | undefined;
  private rule: RuleSyntax | undefined;
  /** Counts whose "where" formula does not parse, by key. */
  private badWhere = new Set<string>();

  private searchInput!: HTMLInputElement;
  private filterButton!: HTMLButtonElement;
  private controlsEl!: HTMLElement;
  private chips!: HTMLElement;
  private editor!: HTMLElement;
  private builderPane!: HTMLElement;
  private textPane!: HTMLElement;
  private textArea!: HTMLTextAreaElement;
  /** The highlighted copy of the formula, under the (transparent) text area. */
  private textHighlight!: HTMLElement;
  private historyPane: HTMLElement | undefined;
  private message!: HTMLElement;
  private tabs!: Partial<Record<Tab, HTMLButtonElement>>;
  private searchTimer = 0;
  private readonly uid = YawmsFilterBar.makeUid();

  private static makeUid(): string {
    const bytes = new Uint32Array(1);
    globalThis.crypto.getRandomValues(bytes);
    return `fb${bytes[0]!.toString(36).slice(0, 6)}`;
  }

  configure(cfg: FilterBarConfig): void {
    this.fields = cfg.fields;
    this.byName = fieldMap(cfg.fields);
    this.source = cfg.source;
    this.limits = cfg.limits;
    this.applied = cfg.filter ? normalize(cfg.filter) : emptyFilter();
    this.search = cfg.search ?? "";
    this.historyAllowed = cfg.history === true;
    this.asOf = this.historyAllowed ? cfg.asOf : undefined;
    this.rule = cfg.rule;
    this.build(cfg.searchFields);
    this.renderChips();
  }

  get value(): FilterValue {
    return { filter: this.applied, search: this.search, ...(this.asOf ? { asOf: this.asOf } : {}) };
  }

  /**
   * Applies filter and search from outside (e.g. a saved filter), as if the
   * user had applied them: an open editor closes, "change" is fired. The
   * history time stays.
   */
  setValue(v: { filter?: FilterGroup; search?: string }): void {
    clearTimeout(this.searchTimer);
    this.applied = v.filter ? normalize(v.filter) : emptyFilter();
    this.search = (v.search ?? "").trim();
    this.searchInput.value = this.search;
    if (!this.editor.hidden) {
      this.editor.hidden = true;
      this.filterButton.setAttribute("aria-expanded", "false");
    }
    this.renderChips();
    this.emit();
  }

  /** Opens the editor at the node the server refused, with its reason. */
  showServerError(path: readonly number[], reason: string): void {
    this.openEditor();
    this.setMode("builder");
    this.invalid = new Set([key(path)]);
    this.renderBuilder();
    this.say(strings.serverReason[reason] ?? strings.serverOther, true);
  }

  focusSearch(): void {
    this.searchInput.focus();
    this.searchInput.select();
  }

  /** The quick search can be seen (its bar is in the shown tab, not in a closed panel). */
  get searchShown(): boolean {
    return this.searchInput?.checkVisibility() ?? false;
  }

  /** The search field and the Filter button (display: contents), to place elsewhere. */
  get controls(): HTMLElement {
    return this.controlsEl;
  }

  // --- the bar ---

  private build(searchFields: string[]): void {
    this.classList.add("fb");
    const bar = document.createElement("div");
    bar.className = "fb-bar";

    const searchField = document.createElement("label");
    searchField.className = "fb-search";
    this.searchInput = document.createElement("input");
    this.searchInput.type = "search";
    this.searchInput.placeholder = strings.search;
    this.searchInput.autocomplete = "off";
    this.searchInput.spellcheck = false;
    this.searchInput.value = this.search;
    this.searchInput.title = strings.searchIn(searchFields.join(", "));
    this.searchInput.setAttribute("aria-label", strings.searchIn(searchFields.join(", ")));
    this.searchInput.addEventListener("input", () => {
      clearTimeout(this.searchTimer);
      this.searchTimer = window.setTimeout(() => this.setSearch(this.searchInput.value), 300);
    });
    this.searchInput.addEventListener("keydown", (ev) => {
      if (ev.key === "Enter") {
        clearTimeout(this.searchTimer);
        this.setSearch(this.searchInput.value);
      }
    });
    searchField.append(icon("search", "icon-sm"), this.searchInput);

    this.filterButton = document.createElement("button");
    this.filterButton.type = "button";
    this.filterButton.className = "fb-filterbutton";
    this.filterButton.setAttribute("aria-expanded", "false");
    this.filterButton.setAttribute("aria-controls", `${this.uid}-editor`);
    this.filterButton.addEventListener("click", () => (this.editor.hidden ? this.openEditor() : this.cancel()));

    this.chips = document.createElement("div");
    this.chips.className = "fb-chips";

    this.controlsEl = document.createElement("div");
    this.controlsEl.className = "fb-controls";
    this.controlsEl.append(searchField, this.filterButton);
    bar.append(this.controlsEl, this.chips);

    this.editor = document.createElement("div");
    this.editor.className = "fb-editor";
    this.editor.id = `${this.uid}-editor`;
    this.editor.hidden = true;
    this.editor.addEventListener("keydown", (ev) => {
      if (ev.key === "Enter" && (ev.ctrlKey || ev.metaKey)) {
        ev.preventDefault();
        this.apply();
      } else if (ev.key === "Escape" && !ev.defaultPrevented) {
        ev.preventDefault();
        this.cancel();
      }
    });

    const tablist = document.createElement("div");
    tablist.className = "fb-tabs";
    tablist.setAttribute("role", "tablist");
    const order: Tab[] = this.historyAllowed ? ["builder", "text", "history"] : ["builder", "text"];
    const tab = (t: Tab, label: string, ic: string) => {
      const b = document.createElement("button");
      b.type = "button";
      b.className = "fb-tab";
      b.id = `${this.uid}-tab-${t}`;
      b.setAttribute("role", "tab");
      b.setAttribute("aria-controls", `${this.uid}-${t}`);
      b.append(icon(ic, "icon-sm"), document.createTextNode(label));
      b.addEventListener("click", () => this.setMode(t));
      b.addEventListener("keydown", (ev) => {
        if (ev.key === "ArrowLeft" || ev.key === "ArrowRight") {
          ev.preventDefault();
          const i = order.indexOf(t) + (ev.key === "ArrowRight" ? 1 : -1);
          this.setMode(order[(i + order.length) % order.length]!);
          this.tabs[this.tab]?.focus();
        }
      });
      return b;
    };
    this.tabs = { builder: tab("builder", strings.builder, "account_tree"), text: tab("text", strings.text, "functions") };
    if (this.historyAllowed) this.tabs.history = tab("history", strings.historyTab, "history");
    tablist.append(...order.map((t) => this.tabs[t]!));

    this.builderPane = document.createElement("div");
    this.builderPane.className = "fb-builder";
    this.builderPane.id = `${this.uid}-builder`;
    this.builderPane.setAttribute("role", "tabpanel");
    this.builderPane.setAttribute("aria-labelledby", this.tabs.builder!.id);

    this.textPane = document.createElement("div");
    this.textPane.className = "fb-textpane";
    this.textPane.id = `${this.uid}-text`;
    this.textPane.setAttribute("role", "tabpanel");
    this.textPane.setAttribute("aria-labelledby", this.tabs.text!.id);
    // Syntax highlighting: the text area's own text is transparent; a copy
    // with coloured pieces lies exactly under it, in the same font and box.
    const code = document.createElement("div");
    code.className = "fb-code";
    this.textHighlight = document.createElement("pre");
    this.textHighlight.className = "fb-code-hl";
    this.textHighlight.setAttribute("aria-hidden", "true");
    this.textArea = document.createElement("textarea");
    this.textArea.className = "fb-textarea";
    this.textArea.rows = 3;
    this.textArea.spellcheck = false;
    this.textArea.setAttribute("autocapitalize", "none");
    this.textArea.placeholder = strings.textPlaceholder;
    this.textArea.setAttribute("aria-label", strings.text);
    this.textArea.addEventListener("input", () => this.checkText());
    this.textArea.addEventListener("scroll", () => {
      this.textHighlight.scrollTop = this.textArea.scrollTop;
      this.textHighlight.scrollLeft = this.textArea.scrollLeft;
    });
    code.append(this.textHighlight, this.textArea);
    const help = document.createElement("p");
    help.className = "fb-help";
    help.textContent = strings.textHelp;
    this.textPane.append(code, help);

    this.message = document.createElement("p");
    this.message.className = "fb-message";
    this.message.setAttribute("aria-live", "polite");
    this.message.hidden = true;

    const actions = document.createElement("div");
    actions.className = "fb-actions";
    const applyBtn = document.createElement("button");
    applyBtn.type = "button";
    applyBtn.className = "primary fb-apply";
    applyBtn.append(icon("check", "icon-sm"), document.createTextNode(strings.apply));
    applyBtn.addEventListener("click", () => this.apply());
    const cancelBtn = document.createElement("button");
    cancelBtn.type = "button";
    cancelBtn.className = "g-button";
    cancelBtn.textContent = strings.cancel;
    cancelBtn.addEventListener("click", () => this.cancel());
    const clearBtn = document.createElement("button");
    clearBtn.type = "button";
    clearBtn.className = "link-button";
    clearBtn.textContent = strings.clear;
    clearBtn.addEventListener("click", () => {
      this.draft = emptyFilter();
      this.textArea.value = "";
      this.renderHighlight();
      if (this.historyCheck && this.historyInput) {
        this.historyCheck.checked = false;
        this.historyInput.disabled = true;
      }
      this.invalid.clear();
      this.say("", false);
      this.renderBuilder();
    });
    const hint = document.createElement("span");
    hint.className = "fb-hint";
    hint.textContent = strings.applyHint;
    actions.append(applyBtn, cancelBtn, clearBtn, hint);

    this.editor.append(tablist, this.builderPane, this.textPane);
    if (this.historyAllowed) {
      this.historyPane = this.buildHistory();
      this.historyPane.id = `${this.uid}-history`;
      this.historyPane.setAttribute("role", "tabpanel");
      this.historyPane.setAttribute("aria-labelledby", this.tabs.history!.id);
      this.editor.append(this.historyPane);
    }
    this.editor.append(this.message, actions);
    this.replaceChildren(bar, this.editor);
  }

  /** The history option of the editor: a checkbox and the time. */
  private buildHistory(): HTMLElement {
    const box = document.createElement("div");
    box.className = "fb-history";
    const check = document.createElement("input");
    check.type = "checkbox";
    check.className = "fb-history-check";
    check.id = `${this.uid}-history-on`;
    const label = document.createElement("label");
    label.htmlFor = check.id;
    label.append(icon("history", "icon-sm"), document.createTextNode(strings.history));
    const time = document.createElement("input");
    time.type = "datetime-local";
    time.step = "1";
    time.className = "fb-history-time";
    time.setAttribute("aria-label", strings.historyTime);
    time.disabled = true;
    check.addEventListener("change", () => {
      time.disabled = !check.checked;
      if (check.checked && time.value === "") time.value = toLocalInput(new Date().toISOString());
      if (check.checked) time.focus();
    });
    const help = document.createElement("p");
    help.className = "fb-help";
    help.textContent = strings.historyHelp;
    const row = document.createElement("div");
    row.className = "fb-history-row";
    row.append(check, label, time);
    box.append(row, help);
    this.historyCheck = check;
    this.historyInput = time;
    return box;
  }

  /** The history time the editor holds: RFC 3339, "" if invalid, undefined if off. */
  private draftAsOf(): string | undefined {
    if (!this.historyCheck?.checked || !this.historyInput) return undefined;
    return fromLocalInput(this.historyInput.value);
  }

  private setSearch(s: string): void {
    const v = s.trim();
    if (v === this.search) return;
    this.search = v;
    this.emit();
  }

  private emit(): void {
    this.dispatchEvent(new CustomEvent("change", { detail: this.value }));
  }

  private renderChips(): void {
    const n = countConditions(this.applied);
    const label = document.createElement("span");
    label.className = "btn-text";
    label.textContent = strings.filter;
    this.filterButton.replaceChildren(icon("filter_list", "icon-sm"), label);
    this.filterButton.title = strings.filter;
    if (n > 0) {
      const badge = document.createElement("span");
      badge.className = "fb-badge";
      badge.textContent = String(n);
      this.filterButton.append(badge);
    }
    this.chips.replaceChildren();
    if (this.asOf) {
      const t = formatTime(this.asOf);
      const chip = document.createElement("span");
      chip.className = "fb-chip fb-chip-asof";
      const b = document.createElement("button");
      b.type = "button";
      b.className = "fb-chip-text";
      b.append(icon("history", "icon-sm"), document.createTextNode(strings.asOfChip(t)));
      b.title = strings.editAsOf(t);
      b.addEventListener("click", () => {
        this.openEditor();
        this.setMode("history");
        this.historyInput?.focus();
      });
      const x = iconButton("close", strings.removeAsOf, "fb-chip-x");
      x.addEventListener("click", () => {
        this.asOf = undefined;
        this.renderChips();
        this.emit();
      });
      chip.append(b, x);
      this.chips.append(chip);
    }
    const items = this.applied.op === "and" && !this.applied.not ? this.applied.items : [this.applied];
    items.forEach((item, i) => {
      if (isGroup(item) && item.items.length === 0) return;
      const text = describe(item, this.byName, false, this.rule?.counts);
      const chip = document.createElement("span");
      chip.className = "fb-chip";
      const b = document.createElement("button");
      b.type = "button";
      b.className = "fb-chip-text";
      b.textContent = text;
      b.title = strings.editFilter(text);
      b.addEventListener("click", () => {
        this.openEditor();
        this.setMode("builder");
        this.focusNode(items === this.applied.items ? [i] : []);
      });
      const x = iconButton("close", strings.removeCondition(text), "fb-chip-x");
      x.addEventListener("click", () => {
        this.applied = items === this.applied.items ? normalize(replaceAt(this.applied, [i], undefined)) : emptyFilter();
        this.renderChips();
        this.emit();
      });
      chip.append(b, x);
      this.chips.append(chip);
    });
  }

  // --- the editor ---

  private openEditor(): void {
    if (!this.editor.hidden) return;
    this.draft = clone(this.applied);
    this.invalid.clear();
    this.say("", false);
    if (this.historyCheck && this.historyInput) {
      this.historyCheck.checked = this.asOf !== undefined;
      this.historyInput.disabled = this.asOf === undefined;
      this.historyInput.value = this.asOf ? toLocalInput(this.asOf) : "";
    }
    this.editor.hidden = false;
    this.filterButton.setAttribute("aria-expanded", "true");
    this.setMode(this.mode, true);
  }

  private closeEditor(): void {
    this.editor.hidden = true;
    this.filterButton.setAttribute("aria-expanded", "false");
    this.filterButton.focus();
  }

  private cancel(): void {
    this.closeEditor();
  }

  /**
   * Shows tab t. Builder and formula convert the draft into each other (the
   * formula → builder only if it is valid); the history tab leaves the mode
   * as it is, so coming back finds the draft as it was. force: show t anew
   * (on opening the editor), from the applied filter.
   */
  private setMode(t: Tab, force = false): void {
    if (t === this.tab && !force) return;
    if (t === "builder" && this.mode === "text" && !force) {
      const tree = this.parseText();
      if (!tree) {
        // Show the formula with its error.
        if (this.tab === "text") this.tabs.text?.focus();
        else this.setMode("text");
        return;
      }
      this.draft = tree;
    }
    if (t === "text" && (this.mode !== "text" || force)) {
      this.textArea.value = print(normalize(dropIncomplete(this.draft)), this.fields, this.rule);
    }
    if (t !== "history") this.mode = t;
    this.tab = t;
    for (const [name, b] of Object.entries(this.tabs) as [Tab, HTMLButtonElement][]) {
      b.setAttribute("aria-selected", String(name === t));
      b.tabIndex = name === t ? 0 : -1;
    }
    this.builderPane.hidden = t !== "builder";
    this.textPane.hidden = t !== "text";
    if (this.historyPane) this.historyPane.hidden = t !== "history";
    this.say("", false);
    if (t === "builder") {
      this.renderBuilder();
      if (force) this.focusNode([]);
    } else if (t === "text") {
      this.checkText();
      this.textArea.focus();
    } else {
      (this.historyCheck?.checked ? this.historyInput : this.historyCheck)?.focus();
    }
  }

  /** Colours the formula's copy under the text area; error: the range a syntax error is about. */
  private renderHighlight(error?: { start: number; end: number }): void {
    const src = this.textArea.value;
    const out: Node[] = [];
    let at = 0;
    for (const s of highlight(src, this.fields, this.rule)) {
      if (s.start > at) out.push(document.createTextNode(src.slice(at, s.start)));
      const span = document.createElement("span");
      span.className = `fb-hl-${s.kind}`;
      if (error && s.start < error.end && s.end > error.start) span.classList.add("fb-hl-error");
      span.textContent = src.slice(s.start, s.end);
      out.push(span);
      at = s.end;
    }
    // A last line break needs something after it to take up its line.
    out.push(document.createTextNode(`${src.slice(at)} `));
    this.textHighlight.replaceChildren(...out);
    this.textHighlight.scrollTop = this.textArea.scrollTop;
  }

  private say(text: string, error: boolean): void {
    this.message.textContent = text;
    this.message.hidden = text === "";
    this.message.classList.toggle("fb-error", error);
  }

  private parseText(): FilterGroup | undefined {
    try {
      const tree = parse(this.textArea.value, this.fields, this.rule);
      this.textArea.removeAttribute("aria-invalid");
      this.renderHighlight();
      return tree;
    } catch (err) {
      if (!(err instanceof ParseError)) throw err;
      this.textArea.setAttribute("aria-invalid", "true");
      this.say(`${err.message} (${err.start + 1})`, true);
      this.renderHighlight(err);
      this.textArea.setSelectionRange(err.start, err.end);
      return undefined;
    }
  }

  private checkText(): void {
    try {
      parse(this.textArea.value, this.fields, this.rule);
      this.textArea.removeAttribute("aria-invalid");
      this.say("", false);
      this.renderHighlight();
    } catch (err) {
      if (!(err instanceof ParseError)) throw err;
      this.textArea.setAttribute("aria-invalid", "true");
      this.say(`${err.message} (${err.start + 1})`, true);
      this.renderHighlight(err);
    }
  }

  /** Applies an open editor; false if it has a mistake (the editor then shows it). */
  applyOpen(): boolean {
    if (!this.editor.hidden) this.apply();
    return this.editor.hidden === true;
  }

  private apply(): void {
    let tree: FilterGroup;
    if (this.mode === "text") {
      const t = this.parseText();
      if (!t) {
        this.setMode("text"); // from the history tab: show the error
        this.textArea.focus();
        return;
      }
      tree = t;
    } else {
      const problem = this.validateDraft();
      if (problem) {
        this.setMode("builder");
        this.say(problem, true);
        this.renderBuilder();
        this.builderPane.querySelector<HTMLElement>(".fb-invalid select, .fb-invalid input")?.focus();
        return;
      }
      tree = normalize(this.draft);
    }
    if (countConditions(tree) > this.limits.maxConditions) {
      this.say(strings.tooMany(this.limits.maxConditions), true);
      return;
    }
    if (depth(tree) > this.limits.maxDepth) {
      this.say(strings.tooDeep(this.limits.maxDepth), true);
      return;
    }
    const asOf = this.draftAsOf();
    if (asOf === "" || (asOf && Date.parse(asOf) > Date.now())) {
      this.setMode("history");
      this.say(asOf === "" ? strings.badAsOf : strings.futureAsOf, true);
      this.historyInput?.focus();
      return;
    }
    this.asOf = asOf;
    this.applied = tree;
    this.renderChips();
    this.closeEditor();
    this.emit();
  }

  /** Marks incomplete or invalid conditions; returns the message, or "" if the draft is fine. */
  private validateDraft(): string {
    this.invalid.clear();
    let message = "";
    const walk = (n: FilterNode, path: number[]) => {
      if (isGroup(n)) {
        n.items.forEach((c, i) => walk(c, [...path, i]));
        return;
      }
      if (isCount(n)) {
        if (!isComplete(n) || this.badWhere.has(key(path))) {
          this.invalid.add(key(path));
          message ||= strings.incomplete;
        }
        return;
      }
      const f = this.byName.get(n.field);
      const vals = arity(n.op) === "one" ? [n.value] : arity(n.op) === "none" ? [] : (n.values ?? []);
      const numeric = f?.type === "number" || f?.type === "int";
      const badNumber = numeric && vals.some((v) => v !== null && v !== undefined && typeof v === "string" && !/^-?(\d+\.?\d*|\.\d+)$/.test(v.trim()));
      if (!isComplete(n)) {
        this.invalid.add(key(path));
        message ||= strings.incomplete;
      } else if (badNumber) {
        this.invalid.add(key(path));
        message ||= strings.badNumber;
      } else if ((n.values?.length ?? 0) > this.limits.maxValues) {
        this.invalid.add(key(path));
        message ||= strings.tooManyValues(this.limits.maxValues);
      }
    };
    walk(this.draft, []);
    return message;
  }

  // --- the builder ---

  /** Rebuilds the builder from the draft, keeping the focus on the same control. */
  private renderBuilder(): void {
    const focused = document.activeElement as HTMLElement | null;
    const focusKey = this.builderPane.contains(focused) ? focused?.dataset.focus : undefined;
    this.builderPane.replaceChildren(this.groupEl(this.draft, [], 1));
    if (focusKey) this.builderPane.querySelector<HTMLElement>(`[data-focus="${CSS.escape(focusKey)}"]`)?.focus();
  }

  /** Changes the draft at path and rebuilds the builder. */
  private change(path: readonly number[], node: FilterNode | undefined, focusKey?: string): void {
    this.draft = replaceAt(this.draft, path, node);
    this.invalid.delete(key(path));
    this.renderBuilder();
    if (focusKey) this.builderPane.querySelector<HTMLElement>(`[data-focus="${CSS.escape(focusKey)}"]`)?.focus();
  }

  /** Focuses the first control of the node at path. */
  private focusNode(path: readonly number[]): void {
    const el = this.builderPane.querySelector<HTMLElement>(`[data-path="${key(path)}"]`);
    el?.querySelector<HTMLElement>("select, input, button")?.focus();
  }

  private groupEl(g: FilterGroup, path: number[], level: number): HTMLElement {
    const box = document.createElement("div");
    box.className = `fb-group${g.not ? " fb-not" : ""}`;
    box.dataset.path = key(path);
    box.setAttribute("role", "group");

    const head = document.createElement("div");
    head.className = "fb-grouphead";
    const seg = document.createElement("div");
    seg.className = "fb-seg";
    seg.setAttribute("role", "radiogroup");
    seg.setAttribute("aria-label", strings.operator);
    for (const op of ["and", "or"] as const) {
      const b = document.createElement("button");
      b.type = "button";
      b.setAttribute("role", "radio");
      b.setAttribute("aria-checked", String(g.op === op));
      b.textContent = op === "and" ? strings.and : strings.or;
      b.title = op === "and" ? strings.andHint : strings.orHint;
      b.dataset.focus = `${key(path)}:op:${op}`;
      b.addEventListener("click", () => this.change(path, { ...g, op }, `${key(path)}:op:${op}`));
      seg.append(b);
    }
    const notLabel = document.createElement("label");
    notLabel.className = "fb-notlabel";
    notLabel.title = strings.notHint;
    const notBox = document.createElement("input");
    notBox.type = "checkbox";
    notBox.checked = g.not === true;
    notBox.dataset.focus = `${key(path)}:not`;
    notBox.addEventListener("change", () => {
      const next: FilterGroup = notBox.checked ? { ...g, not: true } : { op: g.op, items: g.items };
      this.change(path, next, `${key(path)}:not`);
    });
    notLabel.append(notBox, document.createTextNode(strings.not));
    head.append(seg, notLabel);
    if (path.length > 0) {
      const rm = iconButton("delete", strings.removeGroup, "g-icon-button fb-remove");
      rm.addEventListener("click", () => this.change(path, undefined));
      head.append(rm);
    }

    const items = document.createElement("div");
    items.className = "fb-items";
    if (g.items.length === 0) {
      const p = document.createElement("p");
      p.className = "fb-empty";
      p.textContent = strings.emptyGroup;
      items.append(p);
    }
    g.items.forEach((item, i) => {
      const p = [...path, i];
      if (i > 0) {
        const j = document.createElement("span");
        j.className = "fb-joiner";
        j.textContent = g.op === "and" ? strings.and : strings.or;
        j.setAttribute("aria-hidden", "true");
        items.append(j);
      }
      items.append(isGroup(item) ? this.groupEl(item, p, level + 1) : isCount(item) ? this.countEl(item, p) : this.conditionEl(item, p));
    });

    const foot = document.createElement("div");
    foot.className = "fb-groupfoot";
    const addCond = iconButton("add", strings.addCondition, "g-button g-small", strings.addCondition);
    addCond.dataset.focus = `${key(path)}:addc`;
    addCond.addEventListener("click", () => {
      const f = this.fields[0];
      if (!f) return;
      const n = [...path, g.items.length];
      this.change(path, { ...g, items: [...g.items, newCondition(f)] });
      this.focusNode(n);
    });
    foot.append(addCond);
    if (level < this.limits.maxDepth) {
      const addGroup = iconButton("data_array", strings.addGroup, "g-button g-small", strings.addGroup);
      addGroup.addEventListener("click", () => {
        const f = this.fields[0];
        if (!f) return;
        const n = [...path, g.items.length];
        this.change(path, { ...g, items: [...g.items, { op: g.op === "and" ? "or" : "and", items: [newCondition(f)] }] });
        this.focusNode([...n, 0]);
      });
      foot.append(addGroup);
    }
    const target = this.rule?.counts[0];
    if (target) {
      const addCount = iconButton("tag", strings.addCount, "g-button g-small", strings.addCount);
      addCount.addEventListener("click", () => {
        const n = [...path, g.items.length];
        this.change(path, { ...g, items: [...g.items, newCount(target)] });
        this.focusNode(n);
      });
      foot.append(addCount);
    }
    box.append(head, items, foot);
    return box;
  }

  /** A count of a rule: the list counted, its "where" as a formula, the comparison and the number. */
  private countEl(c: FilterCount, path: number[]): HTMLElement {
    const counts = this.rule?.counts ?? [];
    const k = key(path);
    const row = document.createElement("div");
    row.className = `fb-cond fb-count${this.invalid.has(k) ? " fb-invalid" : ""}`;
    row.dataset.path = k;
    const set = (next: FilterCount) => {
      this.draft = replaceAt(this.draft, path, next);
      c = next;
    };

    const label = document.createElement("span");
    label.className = "fb-countlabel";
    label.textContent = strings.countOf;
    const listSel = select(
      counts.map((x) => [x.ref, x.title]),
      c.ref,
      strings.countList,
    );
    listSel.dataset.focus = `${k}:ref`;
    listSel.addEventListener("change", () => {
      this.badWhere.delete(k);
      this.change(path, { op: "count", ref: listSel.value, cmp: c.cmp, value: c.value }, `${k}:ref`);
    });

    const target = counts.find((x) => x.ref === c.ref);
    const where = document.createElement("input");
    where.type = "text";
    where.className = "fb-input fb-where";
    where.autocomplete = "off";
    where.spellcheck = false;
    where.placeholder = strings.countWhere;
    where.setAttribute("aria-label", strings.countWhere);
    where.dataset.focus = `${k}:where`;
    where.value = c.where && c.where.items.length > 0 ? print(c.where, target?.fields ?? []) : "";
    where.addEventListener("input", () => {
      try {
        const tree = parse(where.value, target?.fields ?? []);
        const next: FilterCount = { op: "count", ref: c.ref, cmp: c.cmp, value: c.value };
        set(tree.items.length > 0 ? { ...next, where: tree } : next);
        this.badWhere.delete(k);
        where.removeAttribute("aria-invalid");
        where.title = "";
      } catch (err) {
        if (!(err instanceof ParseError)) throw err;
        this.badWhere.add(k);
        where.setAttribute("aria-invalid", "true");
        where.title = err.message;
      }
    });

    const cmpSel = select(
      compareOps.map((op) => [op, opLabels[op]]),
      c.cmp,
      strings.operator,
    );
    cmpSel.dataset.focus = `${k}:cmp`;
    cmpSel.addEventListener("change", () => set({ ...c, cmp: cmpSel.value as CompareOp }));

    const n = document.createElement("input");
    n.type = "number";
    n.min = "0";
    n.step = "1";
    n.className = "fb-input fb-countvalue";
    n.setAttribute("aria-label", strings.value);
    n.dataset.focus = `${k}:v0`;
    n.value = String(c.value);
    n.addEventListener("input", () => set({ ...c, value: n.value === "" ? Number.NaN : Number(n.value) }));

    const rm = iconButton("close", strings.remove, "g-icon-button fb-remove");
    rm.addEventListener("click", () => {
      this.badWhere.delete(k);
      this.change(path, undefined);
    });
    row.append(label, listSel, where, cmpSel, n, rm);
    return row;
  }

  private conditionEl(c: FilterCondition, path: number[]): HTMLElement {
    const row = document.createElement("div");
    row.className = `fb-cond${this.invalid.has(key(path)) ? " fb-invalid" : ""}`;
    row.dataset.path = key(path);
    const f = this.byName.get(c.field) ?? this.fields[0]!;
    const k = key(path);

    const fieldSel = fieldPicker(this.fields, c.field, strings.field, `${k}:field`, (name) => {
      const nf = this.byName.get(name)!;
      // Keep the operator where the new field allows it.
      const op: Op = nf.ops.includes(c.op) ? c.op : (nf.ops[0] ?? "eq");
      const other = c.valueField ? this.byName.get(c.valueField) : undefined;
      if (other && comparableFields(nf, other, op)) {
        this.change(path, { field: nf.name, op, valueField: other.name }, `${k}:field`);
        return;
      }
      const keepValues = nf.type === f.type && f.type !== "choice" && !c.valueField;
      const base: FilterCondition = keepValues ? { ...c, field: nf.name } : { field: nf.name, op };
      this.change(path, withOp(base, op, nf), `${k}:field`);
    });

    const opNamesFor = (op: Op) => (isDay(f) ? (dateOpNames[op] ?? opNames[op]) : opNames[op]);
    const opSel = select(
      f.ops.map((op) => [op, opNamesFor(op)]),
      c.op,
      strings.operator,
    );
    opSel.dataset.focus = `${k}:op`;
    opSel.addEventListener("change", () => {
      const op = opSel.value as Op;
      const other = c.valueField ? this.byName.get(c.valueField) : undefined;
      if (other && comparableFields(f, other, op)) this.change(path, { field: c.field, op, valueField: other.name }, `${k}:op`);
      else this.change(path, withOp({ field: c.field, op, ...(c.value !== undefined ? { value: c.value } : {}) }, op, f), `${k}:op`);
    });

    const value = document.createElement("div");
    value.className = "fb-value";
    const others = this.rule ? this.fields.filter((g) => comparableFields(f, g, c.op)) : [];
    if (c.valueField) {
      const other = fieldPicker(others, c.valueField, strings.otherField, `${k}:v0`, (name) =>
        this.change(path, { field: c.field, op: c.op, valueField: name }, `${k}:v0`),
      );
      value.append(other);
    } else {
      this.valueEditor(value, c, f, path);
    }

    const rm = iconButton("close", strings.remove, "g-icon-button fb-remove");
    rm.addEventListener("click", () => this.change(path, undefined));
    row.append(fieldSel, opSel, value);
    if (this.rule && (others.length > 0 || c.valueField)) {
      // Compare with another field, or with a value again.
      const toggle = iconButton(c.valueField ? "text_fields" : "compare_arrows", c.valueField ? strings.compareValue : strings.compareField, "g-icon-button fb-fieldtoggle");
      toggle.setAttribute("aria-pressed", String(c.valueField !== undefined));
      toggle.dataset.focus = `${k}:toggle`;
      toggle.addEventListener("click", () => {
        if (c.valueField) this.change(path, withOp({ field: c.field, op: c.op }, c.op, f), `${k}:toggle`);
        else this.change(path, { field: c.field, op: c.op, valueField: others[0]!.name }, `${k}:toggle`);
      });
      row.append(toggle);
    }
    row.append(rm);
    return row;
  }

  /** Puts the editor for c's values into box; edits change the draft in place. */
  private valueEditor(box: HTMLElement, c: FilterCondition, f: FieldDef, path: number[]): void {
    const k = key(path);
    const set = (next: FilterCondition) => {
      this.draft = replaceAt(this.draft, path, next);
      c = next;
    };
    switch (arity(c.op)) {
      case "none":
        return;
      case "one": {
        const el = this.scalarInput(f, c.value ?? null, (v) => set({ ...c, value: v }), `${k}:v0`, c.op);
        box.append(el);
        if (isDay(f)) box.append(this.presetButton(path, f));
        return;
      }
      case "two": {
        const vals = [...(c.values ?? [null, null])];
        const a = this.scalarInput(f, vals[0] ?? null, (v) => set({ ...c, values: [v, (c.values ?? [])[1] ?? null] }), `${k}:v0`, c.op, strings.from);
        const and = document.createElement("span");
        and.className = "fb-and";
        and.textContent = "–";
        const b = this.scalarInput(f, vals[1] ?? null, (v) => set({ ...c, values: [(c.values ?? [])[0] ?? null, v] }), `${k}:v1`, c.op, strings.to);
        box.append(a, and, b);
        if (isDay(f)) box.append(this.presetButton(path, f));
        return;
      }
      case "list":
        box.append(this.picker(f, c, (vals) => set({ ...c, values: vals }), k));
        return;
    }
  }

  /** An input for one value of field f. */
  private scalarInput(f: FieldDef, v: Scalar, onChange: (v: Scalar) => void, focus: string, op: Op, label: string = strings.value): HTMLElement {
    if (f.type === "bool") {
      const s = select(
        [
          ["true", strings.yes],
          ["false", strings.no],
        ],
        v === false ? "false" : "true",
        label,
      );
      s.dataset.focus = focus;
      s.addEventListener("change", () => onChange(s.value === "true"));
      return s;
    }
    if (f.type === "choice") {
      const options = f.options ?? [];
      const s = select(options.map((o) => [o.value, o.title]), typeof v === "string" ? v : "", label);
      s.dataset.focus = focus;
      s.addEventListener("change", () => onChange(s.value));
      return s;
    }
    const input = document.createElement("input");
    input.dataset.focus = focus;
    input.setAttribute("aria-label", label);
    input.className = "fb-input";
    if (isDay(f)) return dayInput(v, onChange, focus, label);
    input.type = "text";
    input.autocomplete = "off";
    input.spellcheck = false;
    const numeric = f.type === "number" || f.type === "int";
    // Numbers in the preferred unit and with the preferred decimal mark.
    input.value = v === null ? "" : numeric ? numberInput(f, v) : String(v);
    if (numeric) {
      input.inputMode = "decimal";
      const u = f.currency ?? fieldUnit(f);
      if (u) input.setAttribute("aria-label", `${label} (${u})`);
    }
    const keyCase = (f.type === "code" || (f.type === "codes" && f.refersTo !== undefined)) && op !== "like" && op !== "notLike";
    input.addEventListener("input", () => {
      if (keyCase) {
        const pos = input.selectionStart;
        input.value = f.lowercase ? input.value.toLowerCase() : input.value.toUpperCase();
        input.setSelectionRange(pos, pos);
      }
      const t = input.value;
      if (t.trim() === "") onChange(null);
      else if (numeric) onChange(parseNumberInput(f, t) ?? t);
      else onChange(t);
    });
    if (op === "like" || op === "notLike") input.placeholder = "*";
    return input;
  }

  private presetButton(path: number[], f: FieldDef): HTMLElement {
    const b = iconButton("event", strings.presets, "g-icon-button fb-presets");
    const set = (op: Op, a: string, z?: string) => {
      const c: FilterCondition = z === undefined ? { field: f.name, op, value: a } : { field: f.name, op, values: [a, z] };
      this.change(path, c, `${key(path)}:v0`);
    };
    // Relative days (reldate.ts): a saved filter moves with the calendar.
    b.addEventListener("click", () => {
      openMenu(
        b,
        [
          { label: strings.today, icon: "today", run: () => set("eq", "today") },
          { label: strings.yesterday, icon: "history", run: () => set("eq", "today-1d") },
          { label: strings.last7, icon: "date_range", run: () => set("between", "today-6d", "today") },
          { label: strings.thisMonth, icon: "calendar_month", run: () => set("between", "monthStart", "monthEnd") },
          { label: strings.lastMonth, icon: "calendar_month", run: () => set("between", "monthStart-1m", "monthEnd-1m") },
        ],
        strings.presets,
      );
    });
    return b;
  }

  /**
   * The value picker for in/notIn: the chosen values as chips, and an input
   * that suggests existing values (with their counts) as you type. Enter
   * takes the highlighted suggestion, else the typed text.
   */
  private picker(f: FieldDef, c: FilterCondition, onChange: (vals: Scalar[]) => void, k: string): HTMLElement {
    const box = document.createElement("div");
    box.className = "fb-picker";
    let values = [...(c.values ?? [])];
    const chips = document.createElement("span");
    chips.className = "fb-picked";
    const input = document.createElement("input");
    input.type = "text";
    input.className = "fb-pickinput";
    input.dataset.focus = `${k}:pick`;
    input.autocomplete = "off";
    input.spellcheck = false;
    input.placeholder = strings.addValue;
    input.setAttribute("role", "combobox");
    input.setAttribute("aria-autocomplete", "list");
    input.setAttribute("aria-expanded", "false");
    input.setAttribute("aria-label", strings.addValue);
    if (f.type === "number" || f.type === "int") input.inputMode = "decimal";
    const list = document.createElement("ul");
    list.className = "fb-suggest";
    list.id = `${this.uid}-${k.replace(/\W/g, "_")}-list`;
    list.setAttribute("role", "listbox");
    // A popover lives in the top layer, so the scrolling builder cannot
    // clip it; it is placed under the picker (or above, near the bottom).
    list.popover = "manual";
    input.setAttribute("aria-controls", list.id);

    let suggestions: ValueCount[] = [];
    let highlighted = -1;
    let abort: AbortController | undefined;
    let timer = 0;

    const same = (a: Scalar, b: Scalar) => a === b || (a !== null && b !== null && String(a) === String(b));
    const renderChips = () => {
      chips.replaceChildren();
      values.forEach((v, i) => {
        const chip = document.createElement("span");
        chip.className = "fb-pickchip";
        chip.textContent = formatKey(f, v);
        const x = iconButton("close", strings.remove, "fb-chip-x");
        x.addEventListener("click", () => {
          values = values.filter((_, j) => j !== i);
          onChange(values);
          renderChips();
          input.focus();
        });
        chip.append(x);
        chips.append(chip);
      });
    };
    const add = (v: Scalar) => {
      if (!values.some((x) => same(x, v))) values = [...values, v];
      onChange(values);
      this.invalid.delete(k);
      input.value = "";
      renderChips();
      load();
    };
    const renderList = () => {
      list.replaceChildren();
      const free = suggestions.filter((s) => !values.some((v) => same(v, s.value)));
      if (free.length === 0) {
        const li = document.createElement("li");
        li.className = "fb-suggest-empty";
        li.textContent = strings.noValues;
        list.append(li);
      }
      free.forEach((s, i) => {
        const li = document.createElement("li");
        li.id = `${list.id}-${i}`;
        li.setAttribute("role", "option");
        li.setAttribute("aria-selected", String(i === highlighted));
        li.className = i === highlighted ? "fb-hl" : "";
        const t = document.createElement("span");
        t.textContent = formatKey(f, s.value);
        const n = document.createElement("span");
        n.className = "fb-count";
        n.textContent = formatCount(s.count);
        n.title = strings.valueCount(formatCount(s.count));
        li.append(t, n);
        li.addEventListener("pointerdown", (ev) => {
          ev.preventDefault(); // keep the focus in the input
          add(s.value);
        });
        list.append(li);
      });
      if (highlighted >= 0) input.setAttribute("aria-activedescendant", `${list.id}-${highlighted}`);
      else input.removeAttribute("aria-activedescendant");
      if (isOpen()) place();
      return free;
    };
    const load = () => {
      abort?.abort();
      abort = new AbortController();
      const signal = abort.signal;
      const filter = withoutField(normalize(dropIncomplete(this.applied)), f.name);
      // Numbers are typed with the preferred separators, and maybe in another
      // unit than stored: then the server's values are matched here.
      const typed = input.value.trim();
      let prefix = typed;
      let local = "";
      if (isNumeric(f)) {
        const p = preferences();
        const plain = typed.replace(/[\s\u00a0\u202f]/g, "").split(p.thousandsSeparator || "\u0000").join("");
        if (fieldUnit(f) !== (f.unit ?? "")) [prefix, local] = ["", plain];
        else prefix = plain.split(p.decimalSeparator).join(".");
      }
      this.source
        .values(f.name, filter.items.length > 0 ? filter : undefined, "", prefix, signal, this.draftAsOf() || this.asOf)
        .then((vals) => {
          if (signal.aborted) return;
          if (f.type === "choice") {
            // Every value can be chosen, also those no record has now.
            const words = typed.toLowerCase();
            const all = (f.options ?? []).map((o) => vals.find((s) => s.value === o.value) ?? { value: o.value, count: 0 });
            suggestions = [...all, ...vals.filter((s) => s.value === null)].filter((s) => formatKey(f, s.value).toLowerCase().includes(words));
          } else suggestions = local ? vals.filter((s) => numberInput(f, s.value).startsWith(local)) : vals;
          highlighted = -1;
          if (document.activeElement === input) open();
        })
        .catch(() => {
          // No suggestions; typing still works.
        });
    };
    const isOpen = () => list.matches(":popover-open");
    const place = () => {
      const r = box.getBoundingClientRect();
      const h = list.offsetHeight;
      const below = window.innerHeight - r.bottom;
      const top = below >= h + 4 || below >= r.top ? r.bottom + 2 : r.top - h - 2;
      list.style.left = `${Math.max(4, Math.min(r.left, window.innerWidth - list.offsetWidth - 4))}px`;
      list.style.top = `${Math.max(4, top)}px`;
      list.style.minWidth = `${Math.max(240, r.width)}px`;
    };
    // Follows the picker while anything scrolls or the window resizes.
    const follow = () => {
      if (!box.isConnected) close();
      else if (isOpen()) place();
    };
    const open = () => {
      if (!box.isConnected) return;
      if (!isOpen()) {
        list.showPopover();
        window.addEventListener("scroll", follow, true);
        window.addEventListener("resize", follow);
      }
      input.setAttribute("aria-expanded", "true");
      renderList();
      place();
    };
    const close = () => {
      if (isOpen()) list.hidePopover();
      window.removeEventListener("scroll", follow, true);
      window.removeEventListener("resize", follow);
      input.setAttribute("aria-expanded", "false");
      input.removeAttribute("aria-activedescendant");
    };
    input.addEventListener("focus", load);
    input.addEventListener("blur", close);
    input.addEventListener("input", () => {
      clearTimeout(timer);
      timer = window.setTimeout(load, 200);
    });
    input.addEventListener("keydown", (ev) => {
      const free = suggestions.filter((s) => !values.some((v) => same(v, s.value)));
      switch (ev.key) {
        case "ArrowDown":
          ev.preventDefault();
          if (!isOpen()) open();
          highlighted = Math.min(free.length - 1, highlighted + 1);
          renderList();
          return;
        case "ArrowUp":
          ev.preventDefault();
          highlighted = Math.max(-1, highlighted - 1);
          renderList();
          return;
        case "Enter": {
          if (ev.ctrlKey || ev.metaKey) return; // apply the filter
          ev.preventDefault();
          const s = free[highlighted];
          if (s) add(s.value);
          else if (input.value.trim() !== "") add(this.typed(f, input.value.trim()));
          return;
        }
        case "Escape":
          if (isOpen()) {
            ev.preventDefault();
            close();
          }
          return;
        case "Backspace":
          if (input.value === "" && values.length > 0) {
            values = values.slice(0, -1);
            onChange(values);
            renderChips();
          }
          return;
      }
    });
    renderChips();
    box.append(chips, input, list);
    return box;
  }

  /** Typed text as a value of field f. */
  private typed(f: FieldDef, t: string): Scalar {
    switch (f.type) {
      case "number":
      case "int":
        return parseNumberInput(f, t) ?? t;
      case "code":
        return f.lowercase ? t.toLowerCase() : t.toUpperCase();
      case "codes":
        return !f.refersTo ? t : f.lowercase ? t.toLowerCase() : t.toUpperCase();
      case "choice":
        return f.options?.find((o) => o.title.toLowerCase() === t.toLowerCase())?.value ?? t;
      default:
        return t;
    }
  }
}

/** Whether conditions on f take days. */
function isDay(f: FieldDef): boolean {
  return f.type === "datetime" || f.type === "date";
}

/**
 * The input of a day: a switch between a fixed date (the browser's date
 * input) and a day relative to today (reldate.ts), entered as it reads:
 * [today] [−] [7] [days]. Switching keeps the day: a fixed date becomes
 * "today", a relative day the date it stands for now.
 */
function dayInput(v: Scalar, onChange: (v: Scalar) => void, focus: string, label: string): HTMLElement {
  const box = document.createElement("span");
  box.className = "fb-day";
  let value = typeof v === "string" ? v : null;
  const toggle = iconButton("event_repeat", strings.relative, "g-icon-button fb-reltoggle");
  toggle.dataset.focus = `${focus}:rel`;
  const fields = document.createElement("span");
  fields.className = "fb-dayfields";

  const fixed = () => {
    const input = document.createElement("input");
    input.type = "date";
    input.className = "fb-input";
    input.dataset.focus = focus;
    input.setAttribute("aria-label", label);
    input.value = value?.slice(0, 10) ?? "";
    input.addEventListener("input", () => {
      value = input.value || null;
      onChange(value);
    });
    return [input];
  };

  const relative = () => {
    const r = parseRelative(value ?? "") ?? { anchor: "today" as const, count: 0, unit: "d" as const };
    const anchor = select(
      anchors.map((a) => [a, relStrings.anchors[a]]),
      r.anchor,
      `${label}: ${strings.anchor}`,
    );
    anchor.dataset.focus = focus;
    const sign = select(
      [
        ["-", "−"],
        ["+", "+"],
      ],
      r.count > 0 ? "+" : "-",
      `${label}: ${strings.direction}`,
    );
    sign.classList.add("fb-relsign");
    const count = document.createElement("input");
    count.type = "number";
    count.className = "fb-input fb-relcount";
    count.min = "0";
    count.max = String(maxRelativeCount);
    count.step = "1";
    count.inputMode = "numeric";
    count.value = String(Math.abs(r.count));
    count.setAttribute("aria-label", `${label}: ${strings.count}`);
    const unit = select(
      relUnits.map((u) => [u, relStrings.units[u][1]]),
      r.unit,
      `${label}: ${strings.unit}`,
    );
    const emit = () => {
      const n = Math.min(Math.max(Math.trunc(Number(count.value) || 0), 0), maxRelativeCount);
      value = relativeValue({ anchor: anchor.value as Anchor, count: sign.value === "-" ? -n : n, unit: unit.value as RelUnit });
      onChange(value);
    };
    for (const el of [anchor, sign, unit]) el.addEventListener("change", emit);
    count.addEventListener("input", emit);
    return [anchor, sign, count, unit];
  };

  const render = () => {
    const rel = value !== null && isRelative(value);
    toggle.setAttribute("aria-pressed", String(rel));
    toggle.title = rel ? strings.fixedDate : strings.relative;
    toggle.setAttribute("aria-label", strings.relative);
    fields.replaceChildren(...(rel ? relative() : fixed()));
  };
  toggle.addEventListener("click", () => {
    value = value !== null && isRelative(value) ? (resolveRelative(value, today()) ?? null) : "today";
    onChange(value);
    render();
  });
  render();
  box.append(toggle, fields);
  return box;
}

function key(path: readonly number[]): string {
  return path.length === 0 ? "r" : `r.${path.join(".")}`;
}

/**
 * A find-as-you-type choice of one of fields (by title), showing value;
 * pick gets the name of another one. The input has focusKey (data-focus).
 */
function fieldPicker(fields: FieldDef[], value: string, label: string, focusKey: string, pick: (name: string) => void): HTMLElement {
  const box = document.createElement("div");
  box.className = "fb-fieldbox";
  const input = document.createElement("input");
  input.type = "text";
  input.className = "fb-fieldinput";
  input.autocomplete = "off";
  input.spellcheck = false;
  input.dataset.focus = focusKey;
  input.setAttribute("aria-label", label);
  box.append(input);
  attachChoices(
    box,
    input,
    () => fields.map((f) => ({ value: f.name, label: f.title })),
    () => value,
    (name) => {
      if (name !== null && name !== value) pick(name);
    },
  );
  const caret = icon("arrow_drop_down", "fb-fieldcaret");
  box.append(caret);
  return box;
}

function select(options: [string, string][], value: string, label: string): HTMLSelectElement {
  const s = document.createElement("select");
  s.className = "fb-select";
  s.setAttribute("aria-label", label);
  for (const [v, t] of options) {
    const o = document.createElement("option");
    o.value = v;
    o.textContent = t;
    s.append(o);
  }
  s.value = value;
  return s;
}

customElements.define("yawms-filterbar", YawmsFilterBar);

// Ctrl+F: the quick search of the list the focus is in (the innermost one,
// e.g. a related list in the detail panel), else of the first list shown.
// Not from a modal dialog: the page behind it is inert.
window.addEventListener("keydown", (ev) => {
  if (!(ev.ctrlKey || ev.metaKey) || ev.altKey || ev.shiftKey || ev.key.toLowerCase() !== "f") return;
  if (document.querySelector("dialog[open]")) return;
  const bars = [...document.querySelectorAll<YawmsFilterBar>("yawms-filterbar")].filter((b) => b.searchShown);
  const focus = document.activeElement;
  // A bar's parent holds its whole list (toolbar, bar, grid, panel); later bars are nested deeper.
  const bar = bars.findLast((b) => focus !== null && b.parentElement?.contains(focus)) ?? bars[0];
  if (!bar) return;
  ev.preventDefault();
  bar.focusSearch();
});

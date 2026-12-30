// The dialog of the coloring rules of the grid (colors.ts): the rules in
// order, each with
//   - its condition, in a filter bar (the builder or the formula; it may
//     compare with fields, but has no counts),
//   - its color (a swatch of the palette) and bold,
//   - what it colors: the whole row or chosen columns,
//   - buttons to move it up or down and to remove it.
//
// Nothing changes until OK; Cancel, Escape and a click on the backdrop
// leave the grid as it was. "Remove all" empties the list (OK still applies it).

import { describe, dropIncomplete, emptyFilter, fieldMap, normalize } from "./filter.ts";
import "./filterbar.ts"; // defines <yawms-filterbar>
import type { YawmsFilterBar } from "./filterbar.ts";
import { fieldTitle } from "./format.ts";
import { icon, iconButton } from "./popup.ts";
import { type ColorName, colorNames, type ColorRule, type DataSource, type FieldDef, type FilterGroup, type Limits, maxColorRules } from "./types.ts";

export const strings = {
  title: "Coloring rules",
  close: "Close",
  none: "No coloring rules.",
  rule: (n: number) => `Rule ${n}`,
  allRows: "All rows",
  color: "Color",
  colorNames: { red: "Red", orange: "Orange", yellow: "Yellow", green: "Green", blue: "Blue", purple: "Purple", grey: "Grey" } satisfies Record<ColorName, string>,
  bold: "Bold",
  target: "Colors",
  wholeRow: "Whole row",
  columns: "Columns",
  column: (f: string) => `Color column ${f}`,
  moveUp: "Move up",
  moveDown: "Move down",
  remove: "Remove rule",
  add: "Add rule",
  removeAll: "Remove all",
  cancel: "Cancel",
  ok: "OK",
  noColumn: (n: number) => `Rule ${n}: choose at least one column.`,
} as const;

export interface ColorRulesDialogOptions {
  /** Every field of the list: what conditions can test. */
  fields: readonly FieldDef[];
  /** The visible columns: what a rule can color. */
  columns: readonly FieldDef[];
  source: DataSource;
  limits: Limits;
  rules: readonly ColorRule[];
  /** Gets the focus back when the dialog closes. */
  returnFocus?: HTMLElement;
  apply(rules: ColorRule[]): void;
}

/** A rule while it is edited. */
interface Draft {
  filter: FilterGroup;
  color: ColorName;
  bold: boolean;
  /** Color only columns (else the whole row). */
  byColumn: boolean;
  columns: string[];
}

let nextDialog = 0;

/** Opens the dialog of the coloring rules. */
export function openColorRulesDialog(opts: ColorRulesDialogOptions): void {
  const uid = `g-cr${nextDialog++}`;
  const byName = fieldMap(opts.fields);
  let work: Draft[] = opts.rules.map((r) => ({
    filter: r.filter,
    color: r.color,
    bold: Boolean(r.bold),
    byColumn: (r.columns?.length ?? 0) > 0,
    columns: [...(r.columns ?? [])],
  }));

  const dialog = document.createElement("dialog");
  dialog.className = "g-dialog g-crdialog";
  dialog.setAttribute("aria-labelledby", `${uid}-title`);

  const head = document.createElement("header");
  head.className = "g-dialog-head";
  const h = document.createElement("h2");
  h.id = `${uid}-title`;
  h.textContent = strings.title;
  const headText = document.createElement("div");
  headText.append(h);
  const closeBtn = iconButton("close", strings.close, "g-icon-button g-dialog-close");
  head.append(headText, closeBtn);

  const list = document.createElement("ol");
  list.className = "g-crlist";

  const empty = document.createElement("p");
  empty.className = "g-crempty";
  empty.textContent = strings.none;

  const error = document.createElement("p");
  error.className = "message g-coldialog-error";
  error.setAttribute("role", "alert");
  error.hidden = true;

  const foot = document.createElement("footer");
  foot.className = "g-dialog-foot";
  const add = document.createElement("button");
  add.type = "button";
  add.className = "g-button";
  add.append(icon("add", "icon-sm"), document.createTextNode(strings.add));
  const removeAll = document.createElement("button");
  removeAll.type = "button";
  removeAll.className = "link-button";
  removeAll.textContent = strings.removeAll;
  const spacer = document.createElement("span");
  spacer.className = "g-dialog-spacer";
  const cancel = document.createElement("button");
  cancel.type = "button";
  cancel.className = "g-button";
  cancel.textContent = strings.cancel;
  const ok = document.createElement("button");
  ok.type = "button";
  ok.className = "primary";
  ok.append(icon("check"), document.createTextNode(strings.ok));
  foot.append(add, removeAll, spacer, cancel, ok);

  // One box fills the dialog, so that only a click outside it hits the dialog itself.
  const frame = document.createElement("div");
  frame.className = "g-dialog-box";
  frame.append(head, list, empty, error, foot);
  dialog.append(frame);

  /** The columns a rule can color: the visible ones, and those it colors already. */
  const columnsOf = (d: Draft): FieldDef[] => {
    const out = [...opts.columns];
    for (const name of d.columns) {
      const f = byName.get(name);
      if (f && !out.includes(f)) out.push(f);
    }
    return out;
  };

  const renderPreview = (el: HTMLElement, d: Draft) => {
    el.className = `g-crpreview g-c-${d.color}${d.bold ? " g-bold" : ""}`;
    el.textContent = d.filter.items.length > 0 ? describe(d.filter, byName) : strings.allRows;
    el.title = el.textContent;
  };

  const renderItem = (d: Draft, i: number): HTMLLIElement => {
    const li = document.createElement("li");
    li.className = "g-critem";
    li.setAttribute("aria-label", strings.rule(i + 1));

    // The rule's head: its preview, then move and remove.
    const top = document.createElement("div");
    top.className = "g-crtop";
    const preview = document.createElement("span");
    renderPreview(preview, d);
    const up = iconButton("arrow_upward", strings.moveUp, "g-icon-button g-crmove");
    up.disabled = i === 0;
    up.addEventListener("click", () => move(i, i - 1));
    const down = iconButton("arrow_downward", strings.moveDown, "g-icon-button g-crmove");
    down.disabled = i === work.length - 1;
    down.addEventListener("click", () => move(i, i + 1));
    const del = iconButton("delete", strings.remove, "g-icon-button");
    del.addEventListener("click", () => {
      work.splice(i, 1);
      render();
      (list.querySelectorAll<HTMLElement>(".g-critem")[Math.min(i, work.length - 1)]?.querySelector<HTMLElement>(".fb-filterbutton") ?? add).focus();
    });
    top.append(preview, up, down, del);

    // The condition.
    const bar = document.createElement("yawms-filterbar") as YawmsFilterBar;
    bar.classList.add("g-crfilter");
    bar.configure({ fields: [...opts.fields], source: opts.source, limits: opts.limits, searchFields: [], filter: d.filter, rule: { counts: [] } });
    bar.addEventListener("change", () => {
      d.filter = normalize(dropIncomplete(bar.value.filter));
      renderPreview(preview, d);
    });

    // Color and bold.
    const style = document.createElement("div");
    style.className = "g-crstyle";
    const swatches = document.createElement("div");
    swatches.className = "g-crswatches";
    swatches.setAttribute("role", "radiogroup");
    swatches.setAttribute("aria-label", strings.color);
    for (const c of colorNames) {
      const label = document.createElement("label");
      label.className = `g-crswatch g-c-${c}`;
      label.title = strings.colorNames[c];
      const radio = document.createElement("input");
      radio.type = "radio";
      radio.name = `${uid}-color-${i}`;
      radio.value = c;
      radio.checked = d.color === c;
      radio.setAttribute("aria-label", strings.colorNames[c]);
      radio.addEventListener("change", () => {
        if (!radio.checked) return;
        d.color = c;
        renderPreview(preview, d);
      });
      label.append(radio);
      swatches.append(label);
    }
    const boldLabel = document.createElement("label");
    boldLabel.className = "g-crcheck";
    const bold = document.createElement("input");
    bold.type = "checkbox";
    bold.checked = d.bold;
    bold.addEventListener("change", () => {
      d.bold = bold.checked;
      renderPreview(preview, d);
    });
    boldLabel.append(bold, document.createTextNode(strings.bold));
    style.append(swatches, boldLabel);

    // What it colors: the whole row, or columns.
    const target = document.createElement("div");
    target.className = "g-crtarget";
    target.setAttribute("role", "radiogroup");
    target.setAttribute("aria-label", strings.target);
    const cols = document.createElement("div");
    cols.className = "g-crcols";
    cols.hidden = !d.byColumn;
    const choice = (text: string, byColumn: boolean) => {
      const label = document.createElement("label");
      label.className = "g-crcheck";
      const radio = document.createElement("input");
      radio.type = "radio";
      radio.name = `${uid}-target-${i}`;
      radio.checked = d.byColumn === byColumn;
      radio.addEventListener("change", () => {
        if (!radio.checked) return;
        d.byColumn = byColumn;
        cols.hidden = !byColumn;
        if (byColumn) cols.querySelector<HTMLInputElement>("input")?.focus();
      });
      label.append(radio, document.createTextNode(text));
      return label;
    };
    target.append(choice(strings.wholeRow, false), choice(strings.columns, true));
    for (const f of columnsOf(d)) {
      const label = document.createElement("label");
      label.className = "g-crcheck";
      const box = document.createElement("input");
      box.type = "checkbox";
      box.checked = d.columns.includes(f.name);
      box.setAttribute("aria-label", strings.column(fieldTitle(f)));
      box.addEventListener("change", () => {
        d.columns = box.checked ? [...d.columns, f.name] : d.columns.filter((c) => c !== f.name);
      });
      label.append(box, document.createTextNode(fieldTitle(f)));
      cols.append(label);
    }

    li.append(top, bar, style, target, cols);
    return li;
  };

  const render = () => {
    list.replaceChildren(...work.map(renderItem));
    empty.hidden = work.length > 0;
    add.disabled = work.length >= maxColorRules;
    error.hidden = true;
  };

  const move = (from: number, to: number) => {
    if (to < 0 || to >= work.length) return;
    const [d] = work.splice(from, 1);
    work.splice(to, 0, d!);
    render();
    // The focus stays on the moved rule: on the same button, or on the other one at the top or the end.
    const [upBtn, downBtn] = list.querySelectorAll<HTMLElement>(".g-critem")[to]?.querySelectorAll<HTMLButtonElement>(".g-crmove") ?? [];
    const same = to < from ? upBtn : downBtn;
    (same && !same.disabled ? same : to < from ? downBtn : upBtn)?.focus();
  };

  add.addEventListener("click", () => {
    if (work.length >= maxColorRules) return;
    work.push({ filter: emptyFilter(), color: colorNames[work.length % colorNames.length]!, bold: false, byColumn: false, columns: [] });
    render();
    list.lastElementChild?.querySelector<HTMLButtonElement>(".fb-filterbutton")?.click();
  });
  removeAll.addEventListener("click", () => {
    work = [];
    render();
  });

  const close = () => dialog.close();
  closeBtn.addEventListener("click", close);
  cancel.addEventListener("click", close);
  ok.addEventListener("click", () => {
    const bad = work.findIndex((d) => d.byColumn && d.columns.length === 0);
    if (bad >= 0) {
      error.textContent = strings.noColumn(bad + 1);
      error.hidden = false;
      return;
    }
    opts.apply(
      work.map((d) => ({
        filter: d.filter,
        color: d.color,
        ...(d.bold ? { bold: true } : {}),
        ...(d.byColumn ? { columns: d.columns } : {}),
      })),
    );
    close();
  });
  // A click on the backdrop (outside the box) closes it.
  dialog.addEventListener("click", (ev) => {
    if (ev.target === dialog) close();
  });
  dialog.addEventListener("close", () => {
    dialog.remove();
    if (opts.returnFocus?.isConnected) opts.returnFocus.focus();
  });

  render();
  document.body.append(dialog);
  dialog.showModal();
  (list.querySelector<HTMLElement>(".fb-filterbutton") ?? add).focus();
}

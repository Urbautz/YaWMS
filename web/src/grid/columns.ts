// The column dialog of the grid: a modal <dialog> listing every field of
// the list, with
//   - a checkbox to show or hide the column,
//   - a drag handle to change the order (drag with the mouse or a finger;
//     on the focused handle ArrowUp/ArrowDown move the column, Home/End to
//     the start or the end),
//   - the aggregate shown in group lines and the footer (aggregate.ts),
//   - on the first 4 visible columns a pin: a click freezes the columns up
//     to this one (they stay in place when scrolling sideways), a click on
//     a frozen one's pin unfreezes it and the ones after it.
//
// Nothing changes until OK; Cancel, Escape and a click on the backdrop
// leave the grid as it was. "Reset" fills in the list's defaults, default
// widths included (OK still applies them).

import { aggChoices, aggOf, strings as aggStrings, clampFrozen, maxFrozen, moveItem } from "./aggregate.ts";
import { fieldTitle } from "./format.ts";
import { icon, iconButton } from "./popup.ts";
import type { AggFn, FieldDef } from "./types.ts";

export const strings = {
  title: "Columns",
  intro: `Drag the columns into the order you want. Click a pin to freeze the columns up to it (at most ${maxFrozen}): they stay in place when you scroll sideways.`,
  close: "Close",
  freezeUpTo: (f: string) => `Freeze the columns up to ${f}`,
  unfreezeFrom: (f: string) => `Unfreeze ${f} and the columns after it`,
  show: (f: string) => `Show column ${f}`,
  move: (f: string) => `Move ${f}: drag, or use the arrow keys`,
  moved: (f: string, pos: number, of: number) => `${f}: position ${pos} of ${of}.`,
  aggregate: (f: string) => `Total of ${f}`,
  showAll: "Show all",
  reset: "Reset to the defaults",
  cancel: "Cancel",
  ok: "OK",
  oneVisible: "At least one column has to stay visible.",
} as const;

/** One field in the dialog. */
export interface ColumnChoice {
  name: string;
  visible: boolean;
  agg: AggFn;
}

/** The grid's columns as the dialog edits them: every field, in order, and the number of frozen visible columns. */
export interface ColumnLayout {
  columns: ColumnChoice[];
  frozen: number;
  /** Reset was chosen: the columns go back to their default widths too. */
  resetWidths?: boolean;
}

export interface ColumnDialogOptions {
  fields: readonly FieldDef[];
  layout: ColumnLayout;
  /** What Reset fills in. */
  defaults: ColumnLayout;
  /** Gets the focus back when the dialog closes. */
  returnFocus?: HTMLElement;
  /** The columns have no totals to choose. */
  noTotals?: boolean;
  apply(layout: ColumnLayout): void;
}

/** Opens the column dialog. */
export function openColumnDialog(opts: ColumnDialogOptions): void {
  const byName = new Map(opts.fields.map((f) => [f.name, f]));
  const copy = (l: ColumnLayout): ColumnLayout => ({
    columns: l.columns.filter((c) => byName.has(c.name)).map((c) => ({ ...c })),
    frozen: l.frozen,
    ...(l.resetWidths ? { resetWidths: true } : {}),
  });
  let work = copy(opts.layout);

  const dialog = document.createElement("dialog");
  dialog.className = "g-dialog g-coldialog";
  const titleId = `g-coldialog-title-${Date.now()}`;
  dialog.setAttribute("aria-labelledby", titleId);

  const head = document.createElement("header");
  head.className = "g-dialog-head";
  const headText = document.createElement("div");
  const h = document.createElement("h2");
  h.id = titleId;
  h.textContent = strings.title;
  const intro = document.createElement("p");
  intro.textContent = strings.intro;
  headText.append(h, intro);
  const closeBtn = iconButton("close", strings.close, "g-icon-button g-dialog-close");
  head.append(headText, closeBtn);

  const list = document.createElement("ul");
  list.className = "g-collist";
  list.setAttribute("role", "list");

  const live = document.createElement("p");
  live.className = "visually-hidden";
  live.setAttribute("aria-live", "polite");

  const error = document.createElement("p");
  error.className = "message g-coldialog-error";
  error.setAttribute("role", "alert");
  error.hidden = true;

  const foot = document.createElement("footer");
  foot.className = "g-dialog-foot";
  const reset = document.createElement("button");
  reset.type = "button";
  reset.className = "link-button";
  reset.textContent = strings.reset;
  const showAll = document.createElement("button");
  showAll.type = "button";
  showAll.className = "link-button";
  showAll.textContent = strings.showAll;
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
  foot.append(reset, showAll, spacer, cancel, ok);

  // One box fills the dialog, so that only a click outside it hits the dialog itself.
  const frame = document.createElement("div");
  frame.className = "g-dialog-box";
  frame.append(head, list, live, error, foot);
  dialog.append(frame);

  const visibleNames = () => work.columns.filter((c) => c.visible).map((c) => c.name);
  const titleOf = (name: string) => byName.get(name)?.title ?? name;

  /** Position of column name among the visible ones; -1 if hidden. */
  const visibleIndex = (name: string) => visibleNames().indexOf(name);

  /** Pins (offered on the first visible columns, pressed on the frozen ones) and the line after the last frozen column. */
  const markFrozen = () => {
    work.frozen = clampFrozen(work.frozen, visibleNames().length);
    for (const li of list.children) {
      const name = (li as HTMLElement).dataset.name!;
      const vi = visibleIndex(name);
      const frozen = vi >= 0 && vi < work.frozen;
      li.classList.toggle("g-col-frozen", frozen);
      li.classList.toggle("g-col-frozenlast", frozen && vi === work.frozen - 1);
      const pin = li.querySelector<HTMLButtonElement>(".g-colpin");
      if (!pin) continue;
      pin.hidden = vi < 0 || vi >= maxFrozen;
      pin.setAttribute("aria-pressed", String(frozen));
      const label = frozen ? strings.unfreezeFrom(titleOf(name)) : strings.freezeUpTo(titleOf(name));
      pin.title = label;
      pin.setAttribute("aria-label", label);
    }
  };

  const renderItem = (c: ColumnChoice): HTMLLIElement => {
    const f = byName.get(c.name)!;
    const li = document.createElement("li");
    li.className = "g-colitem";
    li.dataset.name = c.name;
    li.classList.toggle("g-col-hidden", !c.visible);

    const handle = iconButton("drag_indicator", strings.move(fieldTitle(f)), "g-icon-button g-colhandle");
    handle.addEventListener("pointerdown", (ev) => startDrag(ev, li));
    handle.addEventListener("keydown", (ev) => {
      const i = work.columns.findIndex((x) => x.name === c.name);
      const to = ev.key === "ArrowUp" ? i - 1 : ev.key === "ArrowDown" ? i + 1 : ev.key === "Home" ? 0 : ev.key === "End" ? work.columns.length - 1 : -2;
      if (to === -2) return;
      ev.preventDefault();
      if (to < 0 || to >= work.columns.length || to === i) return;
      moveTo(c.name, to);
      handle.focus();
      live.textContent = strings.moved(f.title, to + 1, work.columns.length);
    });

    const check = document.createElement("label");
    check.className = "g-colcheck";
    const box = document.createElement("input");
    box.type = "checkbox";
    box.checked = c.visible;
    box.setAttribute("aria-label", strings.show(f.title));
    box.addEventListener("change", () => {
      if (!box.checked && visibleNames().length <= 1) {
        box.checked = true;
        error.textContent = strings.oneVisible;
        error.hidden = false;
        return;
      }
      error.hidden = true;
      c.visible = box.checked;
      li.classList.toggle("g-col-hidden", !c.visible);
      markFrozen();
    });
    const name = document.createElement("span");
    name.className = "g-colname";
    name.textContent = fieldTitle(f);
    check.append(box, name);

    const pin = iconButton("push_pin", strings.freezeUpTo(f.title), "g-icon-button g-colpin");
    pin.addEventListener("click", () => {
      const vi = visibleIndex(c.name);
      if (vi < 0) return;
      // On a frozen column: unfreeze it and the ones after it; else freeze up to it.
      work.frozen = vi < work.frozen ? vi : vi + 1;
      markFrozen();
    });

    const agg = document.createElement("select");
    agg.className = "g-colagg";
    agg.setAttribute("aria-label", strings.aggregate(f.title));
    for (const fn of aggChoices(f)) {
      const o = document.createElement("option");
      o.value = fn;
      o.textContent = aggStrings.names[fn];
      agg.append(o);
    }
    agg.value = aggOf(f, c.agg);
    agg.addEventListener("change", () => {
      c.agg = agg.value as AggFn;
    });

    li.append(handle, check, pin, ...(opts.noTotals ? [] : [agg]));
    return li;
  };

  const render = () => {
    list.replaceChildren(...work.columns.map(renderItem));
    markFrozen();
  };

  /** Moves the column name to index to, in the data and in the list (the other items keep their elements). */
  const moveTo = (name: string, to: number) => {
    const from = work.columns.findIndex((x) => x.name === name);
    if (from < 0 || from === to) return;
    work.columns = moveItem(work.columns, from, to);
    const li = list.querySelector<HTMLElement>(`:scope > [data-name="${CSS.escape(name)}"]`);
    if (li) {
      const others = [...list.children].filter((x) => x !== li);
      list.insertBefore(li, others[to] ?? null);
    }
    markFrozen();
  };

  /** Drag with the pointer: the item follows to where the pointer is, between the others' middles. */
  const startDrag = (ev: PointerEvent, li: HTMLElement) => {
    if (ev.button !== 0) return;
    ev.preventDefault();
    const name = li.dataset.name!;
    li.classList.add("g-col-dragging");
    list.classList.add("g-collist-dragging");
    let scrollTimer = 0;
    let lastY = ev.clientY;
    const place = (y: number) => {
      const items = [...list.children].filter((x) => x !== li) as HTMLElement[];
      let to = items.length;
      for (let i = 0; i < items.length; i++) {
        const r = items[i]!.getBoundingClientRect();
        if (y < r.top + r.height / 2) {
          to = i;
          break;
        }
      }
      moveTo(name, to);
    };
    // Near the top or bottom edge, the list scrolls.
    const edgeScroll = () => {
      const r = list.getBoundingClientRect();
      const edge = 28;
      const dy = lastY < r.top + edge ? -8 : lastY > r.bottom - edge ? 8 : 0;
      if (dy !== 0) {
        list.scrollTop += dy;
        place(lastY);
      }
    };
    const move = (e: PointerEvent) => {
      lastY = e.clientY;
      place(e.clientY);
    };
    const up = () => {
      document.removeEventListener("pointermove", move);
      document.removeEventListener("pointerup", up);
      document.removeEventListener("pointercancel", up);
      clearInterval(scrollTimer);
      li.classList.remove("g-col-dragging");
      list.classList.remove("g-collist-dragging");
      const f = byName.get(name);
      if (f) live.textContent = strings.moved(f.title, work.columns.findIndex((x) => x.name === name) + 1, work.columns.length);
    };
    document.addEventListener("pointermove", move);
    document.addEventListener("pointerup", up);
    document.addEventListener("pointercancel", up);
    scrollTimer = window.setInterval(edgeScroll, 30);
  };

  showAll.addEventListener("click", () => {
    for (const c of work.columns) c.visible = true;
    error.hidden = true;
    render();
  });
  reset.addEventListener("click", () => {
    work = { ...copy(opts.defaults), resetWidths: true };
    error.hidden = true;
    render();
  });

  const close = () => dialog.close();
  closeBtn.addEventListener("click", close);
  cancel.addEventListener("click", close);
  ok.addEventListener("click", () => {
    opts.apply(copy(work));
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
  list.querySelector<HTMLElement>(".g-colhandle")?.focus();
}

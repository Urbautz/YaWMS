// The dialog of the item's function "Assign handling unit types"
// (server/internal/list/itemhut.go): every handling unit type with a
// checkbox; a ticked one gets either "Calculate max quantity", which the
// server works out from the item's measures and weights, or a max. quantity
// (and a pattern) typed in. The types the item has come ticked; unticking
// one removes it. The search above the table shows only the types whose code
// or name has each of its words; the hidden ones keep what was given. Save
// hands back the parameters of the action:
//
//	{ rows: [{ id?, version?, hut, calculate, maxQty?, pattern? }], removed: [{ id, version }] }
//
// If the server refuses them, the dialog opens again with what was given,
// and the reasons at the rows (rows.<i>.<field>).

import type { ActionDialogInput } from "../grid/types.ts";
import { strings as recordStrings } from "../grid/record.ts";
import { type AssignParams, type Entry, errorsByHut, type HUType, initialRows, matchesSearch, paramsOf } from "./assignhutrows.ts";

export const strings = {
  assign: "Assign",
  huType: "HU type",
  calculate: "Calculate max quantity",
  maxQty: "Max. quantity",
  pattern: "Pattern",
  inactive: "inactive",
  assignOne: (code: string) => `Assign ${code}`,
  calculateOne: (code: string) => `Calculate max quantity of ${code}`,
  maxQtyOne: (code: string) => `Max. quantity of ${code}`,
  patternOne: (code: string) => `Pattern of ${code}`,
  none: "There are no handling unit types.",
  search: "Search",
  searchLabel: "Search the handling unit types",
  noMatch: "No handling unit type matches the search.",
  needQty: "Enter a max. quantity of 1 or more, or tick Calculate max quantity.",
  fix: "Correct the highlighted rows.",
  save: "Save",
  cancel: "Cancel",
} as const;

let dialogs = 0;

/** Opens the dialog; resolves with the parameters, or undefined if cancelled. */
export function assignHUTypesDialog(input: ActionDialogInput): Promise<unknown> {
  const data = (input.data ?? {}) as { huTypes?: HUType[]; entries?: Entry[] };
  const rows = initialRows(data.huTypes ?? [], data.entries ?? [], input.params as AssignParams | undefined);
  const errors = errorsByHut(input.params as AssignParams | undefined, input.errors);

  const back = document.activeElement instanceof HTMLElement ? document.activeElement : null;
  const uid = `ahu-${++dialogs}`;
  const dlg = document.createElement("dialog");
  dlg.className = "ahu-dialog";
  dlg.setAttribute("aria-labelledby", `${uid}-title`);
  const form = document.createElement("form");
  form.method = "dialog";
  form.noValidate = true;
  const h = document.createElement("h2");
  h.id = `${uid}-title`;
  h.textContent = input.heading;
  const what = document.createElement("p");
  what.className = "ahu-what";
  what.textContent = input.record;

  const search = document.createElement("input");
  search.type = "search";
  search.className = "ahu-search";
  search.placeholder = strings.search;
  search.setAttribute("aria-label", strings.searchLabel);
  search.setAttribute("aria-controls", `${uid}-table`);
  search.autocomplete = "off";

  const scroll = document.createElement("div");
  scroll.className = "ahu-scroll";
  const table = document.createElement("table");
  table.className = "ahu-table";
  table.id = `${uid}-table`;
  const head = document.createElement("thead");
  const hr = document.createElement("tr");
  for (const [text, cls] of [
    [strings.assign, "ahu-col-check"],
    [strings.huType, ""],
    [strings.calculate, "ahu-col-check"],
    [strings.maxQty, "ahu-col-qty"],
    [strings.pattern, ""],
  ] as const) {
    const th = document.createElement("th");
    th.scope = "col";
    th.textContent = text;
    if (cls) th.className = cls;
    hr.append(th);
  }
  head.append(hr);
  const body = document.createElement("tbody");
  table.append(head, body);
  scroll.append(table);

  const message = document.createElement("p");
  message.className = "rec-help rec-error ahu-message";
  message.setAttribute("role", "alert");

  /** The row's error text element and controls, to update. */
  const views: { tr: HTMLTableRowElement; calc: HTMLInputElement; qty: HTMLInputElement; pattern: HTMLInputElement; error: HTMLElement }[] = [];
  const update = (i: number): void => {
    const r = rows[i]!;
    const v = views[i]!;
    v.calc.disabled = !r.assigned;
    v.qty.disabled = !r.assigned || r.calculate;
    v.pattern.disabled = !r.assigned || r.calculate;
    v.tr.classList.toggle("ahu-off", !r.assigned);
  };
  const setError = (i: number, text: string): void => {
    const v = views[i]!;
    v.error.textContent = text;
    v.error.hidden = text === "";
    v.tr.classList.toggle("ahu-invalid", text !== "");
    v.qty.setAttribute("aria-invalid", text !== "" ? "true" : "false");
  };

  if (rows.length === 0) {
    const tr = document.createElement("tr");
    const td = document.createElement("td");
    td.colSpan = 5;
    td.className = "ahu-none";
    td.textContent = strings.none;
    tr.append(td);
    body.append(tr);
  }
  rows.forEach((r, i) => {
    const code = r.type.code;
    const tr = document.createElement("tr");
    const check = (label: string, on: boolean): HTMLInputElement => {
      const c = document.createElement("input");
      c.type = "checkbox";
      c.checked = on;
      c.setAttribute("aria-label", label);
      return c;
    };
    const assign = check(strings.assignOne(code), r.assigned);
    const calc = check(strings.calculateOne(code), r.calculate);
    const qty = document.createElement("input");
    qty.type = "text";
    qty.inputMode = "numeric";
    qty.className = "ahu-qty";
    qty.value = r.qty;
    qty.maxLength = 15;
    qty.setAttribute("aria-label", strings.maxQtyOne(code));
    const pattern = document.createElement("input");
    pattern.type = "text";
    pattern.className = "ahu-pattern";
    pattern.value = r.pattern;
    pattern.maxLength = 500;
    pattern.title = r.pattern;
    pattern.setAttribute("aria-label", strings.patternOne(code));
    const error = document.createElement("p");
    error.className = "rec-help rec-error";
    error.id = `${uid}-err-${i}`;
    error.hidden = true;
    qty.setAttribute("aria-describedby", error.id);

    const tdAssign = document.createElement("td");
    tdAssign.className = "ahu-col-check";
    tdAssign.append(assign);
    const tdType = document.createElement("td");
    const c = document.createElement("span");
    c.className = "ahu-code";
    c.textContent = code;
    const n = document.createElement("span");
    n.className = "ahu-name";
    n.textContent = r.type.active ? r.type.name : `${r.type.name} (${strings.inactive})`;
    tdType.append(c, n);
    const tdCalc = document.createElement("td");
    tdCalc.className = "ahu-col-check";
    tdCalc.append(calc);
    const tdQty = document.createElement("td");
    tdQty.className = "ahu-col-qty";
    tdQty.append(qty);
    const tdPattern = document.createElement("td");
    tdPattern.append(pattern, error);
    tr.append(tdAssign, tdType, tdCalc, tdQty, tdPattern);
    body.append(tr);
    views.push({ tr, calc, qty, pattern, error });

    assign.addEventListener("change", () => {
      r.assigned = assign.checked;
      setError(i, "");
      update(i);
    });
    calc.addEventListener("change", () => {
      r.calculate = calc.checked;
      setError(i, "");
      update(i);
    });
    qty.addEventListener("input", () => {
      r.qty = qty.value;
      setError(i, "");
    });
    pattern.addEventListener("input", () => {
      r.pattern = pattern.value;
      pattern.title = pattern.value;
    });
    update(i);
    const reason = errors.get(code);
    if (reason) setError(i, recordStrings.reasons[reason] ?? recordStrings.reasons.invalid!);
  });
  if (errors.size > 0 || Object.keys(input.errors ?? {}).length > 0) message.textContent = strings.fix;

  // The search: only the matching rows.
  const noMatch = document.createElement("tr");
  const noMatchCell = document.createElement("td");
  noMatchCell.colSpan = 5;
  noMatchCell.className = "ahu-none";
  noMatchCell.textContent = strings.noMatch;
  noMatch.append(noMatchCell);
  noMatch.hidden = true;
  body.append(noMatch);
  const filter = (): void => {
    let shown = 0;
    rows.forEach((r, i) => {
      const on = matchesSearch(r.type, search.value);
      views[i]!.tr.hidden = !on;
      if (on) shown++;
    });
    noMatch.hidden = shown > 0 || rows.length === 0;
  };
  search.addEventListener("input", filter);
  search.addEventListener("keydown", (ev) => {
    if (ev.key === "Enter") ev.preventDefault(); // not Save
    if (ev.key === "Escape" && search.value !== "") {
      ev.preventDefault(); // not Cancel
      search.value = "";
      filter();
    }
  });

  const foot = document.createElement("footer");
  foot.className = "ahu-foot";
  const cancel = document.createElement("button");
  cancel.type = "button";
  cancel.className = "g-button";
  cancel.textContent = strings.cancel;
  cancel.addEventListener("click", () => dlg.close(""));
  const save = document.createElement("button");
  save.type = "submit";
  save.className = "primary";
  save.value = "ok";
  save.textContent = strings.save;
  foot.append(cancel, save);
  form.append(h, what, ...(rows.length > 0 ? [search] : []), scroll, message, foot);
  dlg.append(form);
  document.body.append(dlg);

  let result: AssignParams | undefined;
  form.addEventListener("submit", (ev) => {
    ev.preventDefault();
    const { params, problems } = paramsOf(rows);
    rows.forEach((_, i) => setError(i, problems.includes(i) ? strings.needQty : ""));
    if (problems.length > 0) {
      message.textContent = strings.fix;
      if (views[problems[0]!]!.tr.hidden) {
        search.value = "";
        filter();
      }
      views[problems[0]!]!.qty.focus();
      return;
    }
    result = params;
    dlg.close("ok");
  });

  return new Promise((resolve) => {
    dlg.addEventListener("close", () => {
      dlg.remove();
      back?.focus();
      resolve(dlg.returnValue === "ok" ? result : undefined);
    });
    dlg.showModal();
    const first = errors.size > 0 ? rows.findIndex((r) => errors.has(r.type.code)) : -1;
    if (first >= 0) views[first]!.qty.focus();
    else if (rows.length > 0) search.focus();
    else cancel.focus();
  });
}

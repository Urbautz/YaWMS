// The picker of a list of codes (field type "codes": a user's roles,
// warehouses and companies, a role's permissions): a modal dialog that
// lists what may be chosen, with a checkbox each, a search, "Select shown"
// and "Clear shown", and "All" where the field allows it. It pops out of the
// field's chips (record.ts codesEditor) and hands back the new codes on OK.
//
// Items may come in groups (a heading each, e.g. the menu point of a
// permission). Codes chosen before that are not offered any more (an
// inactive warehouse) are listed under "Not offered", so they can be taken
// away. Order: the codes kept keep theirs, new ones follow as ticked.

import { allCodes, type FieldDef } from "./types.ts";
import { icon } from "./popup.ts";

/** What a picker may offer. */
export interface PickItem {
  value: string;
  /** The name, e.g. of the record or the right. */
  hint?: string;
  /** A heading the item is listed under. */
  group?: string;
}

export interface PickerConfig {
  /** The field's title. */
  title: string;
  selected: readonly string[];
  /** The field allows "All" (["*"]); allTitle is how it is called. */
  all?: boolean;
  allTitle?: string;
  /** The items matching search; more: there are more than were returned. */
  load(search: string, signal: AbortSignal): Promise<{ items: PickItem[]; more: boolean }>;
}

/** The most records a picker asks for (the server's limit, list.MaxPickTargets). */
export const maxPickTargets = 500;

export const strings = {
  search: "Search",
  selectShown: "Select shown",
  clearShown: "Clear shown",
  selected: (n: number) => (n === 1 ? "1 selected" : `${n} selected`),
  allSelected: "All selected",
  none: "Nothing found.",
  more: (n: number) => `Only the first ${n} are shown. Search to narrow them down.`,
  notOffered: "Not offered",
  loading: "Loading…",
  failed: "The choices could not be loaded.",
  ok: "OK",
  cancel: "Cancel",
} as const;

let dialogs = 0;

/** Opens the picker; resolves with the chosen codes, or undefined if cancelled. */
export function pickCodes(cfg: PickerConfig): Promise<string[] | undefined> {
  const back = document.activeElement instanceof HTMLElement ? document.activeElement : null;
  const uid = `rec-pick-${++dialogs}`;
  let allOn = cfg.selected.includes(allCodes);
  /** The chosen codes, in order. */
  const order = cfg.selected.filter((c) => c !== allCodes);
  let shown: PickItem[] = [];

  const dlg = document.createElement("dialog");
  dlg.className = "rec-pick-dialog";
  dlg.setAttribute("aria-labelledby", `${uid}-title`);
  const form = document.createElement("form");
  form.method = "dialog";
  const h = document.createElement("h2");
  h.id = `${uid}-title`;
  h.textContent = cfg.title;

  const head = document.createElement("div");
  head.className = "rec-pick-head";
  const search = document.createElement("input");
  search.type = "search";
  search.className = "rec-pick-search";
  search.placeholder = strings.search;
  search.setAttribute("aria-label", strings.search);
  search.setAttribute("aria-controls", `${uid}-list`);
  search.autocomplete = "off";
  search.spellcheck = false;
  const count = document.createElement("span");
  count.className = "rec-pick-count";
  count.setAttribute("aria-live", "polite");
  head.append(search, count);

  let allBox: HTMLInputElement | undefined;
  const allRow = document.createElement("label");
  if (cfg.all) {
    allRow.className = "rec-pick-all";
    allBox = document.createElement("input");
    allBox.type = "checkbox";
    allBox.checked = allOn;
    const t = document.createElement("span");
    t.textContent = cfg.allTitle ?? allCodes;
    allRow.append(allBox, t);
    allBox.addEventListener("change", () => {
      allOn = allBox!.checked;
      render();
    });
  }

  const tools = document.createElement("div");
  tools.className = "rec-pick-tools";
  const selectShown = toolButton("done_all", strings.selectShown);
  const clearShown = toolButton("remove_done", strings.clearShown);
  tools.append(selectShown, clearShown);
  selectShown.addEventListener("click", () => {
    for (const it of shown) if (!order.includes(it.value)) order.push(it.value);
    render();
  });
  clearShown.addEventListener("click", () => {
    const off = new Set(shown.map((it) => it.value));
    order.splice(0, order.length, ...order.filter((c) => !off.has(c)));
    render();
  });

  const list = document.createElement("ul");
  list.className = "rec-pick-list";
  list.id = `${uid}-list`;
  list.setAttribute("aria-label", cfg.title);
  const note = document.createElement("p");
  note.className = "rec-pick-note";
  note.hidden = true;

  const foot = document.createElement("footer");
  foot.className = "rec-secret-foot";
  const cancel = document.createElement("button");
  cancel.type = "button";
  cancel.className = "g-button";
  cancel.textContent = strings.cancel;
  const ok = document.createElement("button");
  ok.type = "submit";
  ok.className = "primary";
  ok.value = "ok";
  ok.textContent = strings.ok;
  foot.append(cancel, ok);
  cancel.addEventListener("click", () => dlg.close());

  form.append(h, head, ...(cfg.all ? [allRow] : []), tools, list, note, foot);
  dlg.append(form);
  document.body.append(dlg);

  let loaded: { items: PickItem[]; more: boolean } | undefined;
  let failed = false;

  function render(): void {
    if (allBox) allBox.checked = allOn;
    count.textContent = allOn ? strings.allSelected : strings.selected(order.length);
    selectShown.disabled = allOn || shown.length === 0;
    clearShown.disabled = allOn || shown.length === 0;
    list.replaceChildren();
    note.hidden = true;
    if (!loaded) {
      note.textContent = failed ? strings.failed : strings.loading;
      note.hidden = false;
      return;
    }
    // Chosen codes that are not offered, while nothing is searched.
    const offered = new Set(loaded.items.map((it) => it.value));
    const missing: PickItem[] = search.value.trim() === "" ? order.filter((c) => !offered.has(c)).map((c) => ({ value: c, group: strings.notOffered })) : [];
    shown = [...loaded.items, ...missing];
    if (shown.length === 0) {
      note.textContent = strings.none;
      note.hidden = false;
    } else if (loaded.more) {
      note.textContent = strings.more(loaded.items.length);
      note.hidden = false;
    }
    let group: string | undefined;
    for (const it of shown) {
      if ((it.group ?? "") !== (group ?? "") || group === undefined) {
        group = it.group ?? "";
        if (group) {
          const g = document.createElement("li");
          g.className = "rec-pick-group";
          g.setAttribute("role", "presentation");
          g.textContent = group;
          list.append(g);
        }
      }
      const li = document.createElement("li");
      const label = document.createElement("label");
      const box = document.createElement("input");
      box.type = "checkbox";
      box.checked = allOn || order.includes(it.value);
      box.disabled = allOn;
      box.addEventListener("change", () => {
        const at = order.indexOf(it.value);
        if (box.checked && at < 0) order.push(it.value);
        if (!box.checked && at >= 0) order.splice(at, 1);
        count.textContent = strings.selected(order.length);
      });
      const code = document.createElement("span");
      code.className = "rec-pick-code";
      code.textContent = it.value;
      const name = document.createElement("span");
      name.className = "rec-pick-name";
      name.textContent = it.hint ?? "";
      label.append(box, code, name);
      li.append(label);
      list.append(li);
    }
  }

  let ctrl: AbortController | undefined;
  let timer: ReturnType<typeof setTimeout> | undefined;
  const load = (): void => {
    ctrl?.abort();
    const mine = (ctrl = new AbortController());
    cfg.load(search.value.trim(), mine.signal).then(
      (res) => {
        if (mine.signal.aborted) return;
        loaded = res;
        failed = false;
        render();
      },
      () => {
        if (mine.signal.aborted) return;
        loaded = undefined;
        failed = true;
        render();
      },
    );
  };
  search.addEventListener("input", () => {
    clearTimeout(timer);
    timer = setTimeout(load, 200);
  });
  // Enter searches; it does not close the dialog.
  search.addEventListener("keydown", (ev) => {
    if (ev.key === "Enter") {
      ev.preventDefault();
      clearTimeout(timer);
      load();
    }
  });

  return new Promise((resolve) => {
    dlg.addEventListener("close", () => {
      ctrl?.abort();
      clearTimeout(timer);
      const done = dlg.returnValue === "ok";
      dlg.remove();
      back?.focus();
      resolve(done ? (allOn ? [allCodes] : [...order]) : undefined);
    });
    dlg.showModal();
    render();
    load();
    search.focus();
  });
}

function toolButton(name: string, text: string): HTMLButtonElement {
  const b = document.createElement("button");
  b.type = "button";
  b.className = "g-button";
  const t = document.createElement("span");
  t.textContent = text;
  b.append(icon(name, "icon-sm"), t);
  return b;
}

/**
 * The values of the codes field f matching search, for the picker; a value
 * titled "Group: Name" (e.g. a permission, "Devices: Read") is listed under
 * its group.
 */
export function optionItems(f: FieldDef, search: string): PickItem[] {
  const s = search.toLowerCase();
  return (f.options ?? [])
    .filter((o) => !o.inactive && (s === "" || o.value.toLowerCase().includes(s) || o.title.toLowerCase().includes(s)))
    .map((o) => {
      const at = o.title.indexOf(": ");
      return at < 0 ? { value: o.value, hint: o.title } : { value: o.value, hint: o.title.slice(at + 2), group: o.title.slice(0, at) };
    });
}

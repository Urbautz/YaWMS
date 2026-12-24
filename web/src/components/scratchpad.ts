// The scratchpad in the browser (core/scratchpad.ts keeps its state):
//
// putOnScratchpad() is what the record panel's Share menu calls: it asks
// for a remark first if wanted (a small dialog), saves, and reports in the
// message bar.
//
// renderScratchpad() lists the scratchpad on the new tab page: per object
// the icon and title of its list (the object type), its code and name as
// they were when it was put aside, and the remark. A click opens the object
// in its current version (with Ctrl/⌘ or Shift, or the middle button, in a
// new tab in the background); a deleted one shows its history (recordview.ts).
// ✕ or the Delete key takes an object off the scratchpad. Keys:
//   ArrowUp/ArrowDown     previous/next object
//   ArrowRight/ArrowLeft  from an object to its ✕ and back

import {
  addToScratchpad,
  getScratchpad,
  onScratchpad,
  removeFromScratchpad,
  ScratchpadError,
  type ScratchpadEntry,
  type ScratchpadObject,
} from "../core/scratchpad.ts";
import { formatTime, mltextShown } from "../grid/format.ts";
import type { Row } from "../grid/types.ts";
import { messageBar } from "./messagebar.ts";
import { icon, text } from "./newtab.ts";

/** All user-visible strings, ready for the i18n catalog. */
const strings = {
  dialogTitle: "Add to scratchpad",
  remark: "Remark",
  remarkHint: "What to remember about it, e.g. “check the battery”",
  add: "Add",
  cancel: "Cancel",
  added: (what: string) => `${what} added to the scratchpad.`,
  movedUp: (what: string) => `${what} moved to the top of the scratchpad.`,
  removed: (what: string) => `${what} taken off the scratchpad.`,
  network: "Cannot reach the server to change the scratchpad. Check your connection and try again.",
  full: (max: number) => `The scratchpad holds at most ${max} objects. Take one off first.`,
  forbidden: "Your role may not see this list, so its objects cannot be put on the scratchpad.",
  failed: "The scratchpad could not be changed. Try again later.",
  empty: "Nothing put aside yet. On a record, choose Share › Add to scratchpad to keep it here, for quick access.",
  open: (type: string, what: string, at: string) => `Open ${type}: ${what} (put aside on ${at})`,
  remove: (what: string) => `Take ${what} off the scratchpad`,
} as const;

/** The scratchpad object for row of a list: its code (key field) and name (label field), as they are now. */
export function scratchpadObject(meta: { id: string; key: string; label: string }, row: Row): ScratchpadObject {
  const str = (v: unknown): string => mltextShown(v).slice(0, 200); // a Multi Language Text: in the content language
  const code = str(row[meta.key]);
  const name = meta.label !== meta.key ? str(row[meta.label]) : "";
  return { list: meta.id, id: row.id, code, ...(name ? { name } : {}) };
}

/** The object's name for the user: code · name, else its record id. */
function objectName(o: { code: string; name?: string; id: string }): string {
  return [o.code, o.name].filter((x) => x).join(" · ") || o.id;
}

function report(err: unknown): void {
  const e = err instanceof ScratchpadError ? err : undefined;
  if (e?.code === "network") messageBar.error(strings.network);
  else if (e?.code === "scratchpadFull" && e.max) messageBar.error(strings.full(e.max));
  else if (e?.code === "forbidden") messageBar.error(strings.forbidden);
  else messageBar.error(strings.failed);
}

/**
 * Puts obj (of the list titled listTitle) on the scratchpad, asking for a
 * remark first if withRemark (prefilled with the one it has, if it is on the
 * scratchpad already). Reports the outcome in the message bar.
 */
export async function putOnScratchpad(obj: ScratchpadObject, listTitle: string, withRemark: boolean): Promise<void> {
  const what = objectName(obj);
  let remark = "";
  if (withRemark) {
    const current = getScratchpad().find((e) => e.list === obj.list && e.id === obj.id)?.remark ?? "";
    const answer = await askRemark(listTitle, what, current);
    if (answer === null) return;
    remark = answer;
  }
  const already = onScratchpad(obj.list, obj.id);
  try {
    await addToScratchpad(obj, remark);
    messageBar.ok(already ? strings.movedUp(what) : strings.added(what));
  } catch (err) {
    report(err);
  }
}

let dialogs = 0;

/** Asks for a remark in a modal dialog; null if cancelled. */
async function askRemark(listTitle: string, what: string, current: string): Promise<string | null> {
  // Let a menu that started this close first, so the focus is back on its button.
  await new Promise((r) => setTimeout(r));
  const back = document.activeElement instanceof HTMLElement ? document.activeElement : null;
  const uid = `sp-dialog-${++dialogs}`;

  const dlg = document.createElement("dialog");
  dlg.className = "sp-dialog";
  dlg.setAttribute("aria-labelledby", `${uid}-title`);
  const form = document.createElement("form");
  form.method = "dialog";
  const h = document.createElement("h2");
  h.id = `${uid}-title`;
  h.textContent = strings.dialogTitle;
  const obj = document.createElement("p");
  obj.className = "sp-dialog-object";
  obj.append(icon("keep", "icon-sm"), text("sp-dialog-type", listTitle), text("sp-dialog-what", what));
  const label = document.createElement("label");
  label.className = "sp-dialog-field";
  label.htmlFor = `${uid}-remark`;
  label.textContent = strings.remark;
  const input = document.createElement("input");
  input.id = `${uid}-remark`;
  input.type = "text";
  input.maxLength = 500;
  input.required = true;
  input.autocomplete = "off";
  input.placeholder = strings.remarkHint;
  input.value = current;
  const foot = document.createElement("footer");
  foot.className = "sp-dialog-foot";
  const cancel = document.createElement("button");
  cancel.type = "button";
  cancel.className = "g-button";
  cancel.textContent = strings.cancel;
  cancel.addEventListener("click", () => dlg.close(""));
  const add = document.createElement("button");
  add.type = "submit";
  add.className = "primary";
  add.value = "add";
  add.append(icon("keep", "icon-sm"), document.createTextNode(strings.add));
  foot.append(cancel, add);
  form.append(h, obj, label, input, foot);
  dlg.append(form);
  document.body.append(dlg);

  return new Promise((resolve) => {
    dlg.addEventListener("close", () => {
      const value = input.value.trim();
      resolve(dlg.returnValue === "add" && value !== "" ? value : null);
      dlg.remove();
      back?.focus();
    });
    dlg.showModal();
    input.select();
  });
}

/** What the scratchpad list asks of the new tab page it is on. */
export interface ScratchpadHost {
  /** Opens the object in its current version, in this tab or a new one in the background. */
  open(entry: ScratchpadEntry, inNewTab: boolean): void;
}

/** Lists the scratchpad in container, and keeps it up to date. */
export function renderScratchpad(container: HTMLElement, host: ScratchpadHost): void {
  const keyOf = (e: { list: string; id: string }) => `${e.list}\n${e.id}`;
  const rows = (): HTMLElement[] => [...container.querySelectorAll<HTMLElement>(".sp-entry")];
  const entryOf = (el: Element | null): ScratchpadEntry | undefined => {
    const row = el?.closest<HTMLElement>(".sp-entry");
    return row ? getScratchpad().find((e) => keyOf(e) === row.dataset.key) : undefined;
  };

  const draw = (): void => {
    const entries = getScratchpad();
    if (entries.length === 0) {
      container.replaceChildren(text("nt-empty sp-empty", strings.empty, "p"));
      return;
    }
    const ul = document.createElement("ul");
    ul.className = "sp-list";
    for (const e of entries) ul.append(entryElement(e));
    container.replaceChildren(ul);
  };

  // Changed (here or in another tab): draw anew, keeping the focus on the
  // object it was on, or where that object was.
  const onChange = (): void => {
    if (!container.isConnected) {
      document.removeEventListener("yawms:scratchpad", onChange);
      return;
    }
    const active = document.activeElement;
    const row = active instanceof HTMLElement && container.contains(active) ? active.closest<HTMLElement>(".sp-entry") : null;
    const cls = active instanceof HTMLElement && active.classList.contains("sp-remove") ? "sp-remove" : "sp-open";
    const index = row ? rows().indexOf(row) : -1;
    draw();
    if (!row) return;
    const all = rows();
    const same = all.find((r) => r.dataset.key === row.dataset.key);
    const near = all[Math.min(index, all.length - 1)];
    (same ?? near)?.querySelector<HTMLElement>(`.${cls}`)?.focus();
  };
  document.addEventListener("yawms:scratchpad", onChange);

  const remove = (e: ScratchpadEntry): void => {
    removeFromScratchpad(e.list, e.id).then(() => messageBar.ok(strings.removed(objectName(e))), report);
  };

  container.addEventListener("click", (ev) => {
    const target = ev.target as Element;
    const e = entryOf(target);
    if (!e) return;
    if (target.closest(".sp-remove")) remove(e);
    else if (target.closest(".sp-open")) host.open(e, ev.ctrlKey || ev.metaKey || ev.shiftKey);
  });
  container.addEventListener("mousedown", (ev) => {
    if (ev.button === 1 && (ev.target as Element).closest(".sp-open")) ev.preventDefault(); // no autoscroll
  });
  container.addEventListener("auxclick", (ev) => {
    const target = ev.target as Element;
    const e = target.closest(".sp-open") ? entryOf(target) : undefined;
    if (ev.button !== 1 || !e) return;
    ev.preventDefault();
    host.open(e, true);
  });
  container.addEventListener("keydown", (ev) => {
    const active = document.activeElement as HTMLElement | null;
    const row = active?.closest<HTMLElement>(".sp-entry");
    if (!active || !row) return;
    const onRemove = active.classList.contains("sp-remove");
    if (ev.key === "Delete") {
      const e = entryOf(row);
      if (e) {
        ev.preventDefault();
        remove(e);
      }
    } else if (ev.key === "ArrowRight" || ev.key === "ArrowLeft") {
      ev.preventDefault();
      row.querySelector<HTMLElement>(ev.key === "ArrowRight" ? ".sp-remove" : ".sp-open")?.focus();
    } else if (ev.key === "ArrowDown" || ev.key === "ArrowUp") {
      const all = rows();
      const next = all[all.indexOf(row) + (ev.key === "ArrowDown" ? 1 : -1)];
      if (!next) return;
      ev.preventDefault();
      next.querySelector<HTMLElement>(onRemove ? ".sp-remove" : ".sp-open")?.focus();
    }
  });

  draw();

  function entryElement(e: ScratchpadEntry): HTMLLIElement {
    const what = objectName(e);
    const li = document.createElement("li");
    li.className = "sp-entry";
    li.dataset.key = keyOf(e);
    const open = document.createElement("button");
    open.type = "button";
    open.className = "sp-open";
    open.title = strings.open(e.listTitle, what, formatTime(e.at));
    const body = document.createElement("span");
    body.className = "sp-text";
    body.append(text("sp-code", e.code || e.id));
    if (e.name) body.append(text("sp-name", e.name));
    if (e.remark) body.append(text("sp-remark", e.remark));
    open.append(icon(e.listIcon, "icon-sm sp-icon"), body, text("sp-type", e.listTitle));
    const rm = document.createElement("button");
    rm.type = "button";
    rm.className = "sp-remove";
    rm.title = strings.remove(what);
    rm.setAttribute("aria-label", rm.title);
    rm.append(icon("close", "icon-sm"));
    li.append(open, rm);
    return li;
  }
}

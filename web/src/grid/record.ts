// <yawms-record>: the detail panel of a list, next to the grid.
//
// It shows one record, built from the list's field definitions. The toolbar
// stays at the top while the fields scroll: the record's name, previous /
// next record, History (with the history right: the record's changes,
// newest first), Edit (with write access), Delete (with the delete right),
// and in edit mode Save and Cancel. "New" in the list opens it empty, in
// edit mode. A record shown "as of" a past time (setAsOf) is read-only.
//
// Fields are checked as the user types (required, length, pattern, number >
// 0), the same rules the server applies; the server's answer is shown at
// the fields too. A version conflict (someone else saved meanwhile) offers
// to reload the record. Unsaved changes are never dropped silently: closing
// or moving to another record asks first.
//
// Keyboard: Ctrl+S saves, Escape cancels editing (or closes the panel),
// Alt+ArrowUp / Alt+ArrowDown go to the previous / next record.
//
// Events: "close", "navigate" {dir: 1 | -1}, "saved" {row, created},
// "reloaded" {row} (loaded again, e.g. after a version conflict),
// "deleted" {row}, "problem" {message} (a save or delete failed; the panel
// shows the message too).

import { fieldTitle, formatTime, formatValue, isNumeric, numberInput, parseNumberInput } from "./format.ts";
import { icon, iconButton } from "./popup.ts";
import { DataError, type DataSource, type FieldDef, type HistoryEntry, type HistoryResult, type Row, type Scalar, type Use } from "./types.ts";

export const strings = {
  newRecord: (list: string) => `New: ${list}`,
  edit: "Edit",
  save: "Save",
  cancel: "Cancel",
  close: "Close",
  previous: "Previous record (Alt+↑)",
  next: "Next record (Alt+↓)",
  reload: "Reload",
  yes: "Yes",
  no: "No",
  required: "required",
  version: (v: string) => `Version ${v}`,
  noAccess: "You can view this record, but your role may not change it.",
  discard: "Discard your unsaved changes?",
  saved: "Saved.",
  created: "Created.",
  conflict: "Someone else changed this record after you opened it. Reload it to see the current state; your changes are not saved.",
  notFound: "This record no longer exists.",
  forbidden: "Your role may not change this record.",
  failed: "The record could not be saved. Try again.",
  loadFailed: "The record could not be loaded.",
  network: "Cannot reach the server. Check your connection and try again.",
  fixFields: "Correct the highlighted fields.",
  rejected: "The server refused the record. Check the values.",
  reasons: {
    required: "Required.",
    tooShort: "Too short.",
    tooLong: "Too long.",
    pattern: "Not in the expected format.",
    notPositive: "Must be greater than 0.",
    invalid: "Not a valid value.",
    readOnly: "Cannot be changed.",
    immutable: "Cannot be changed after creation.",
    unknown: "Unknown field.",
    duplicate: "This value is already used by another record.",
    number: "Enter a number, e.g. 1500 or 12.5.",
    integer: "Enter a whole number.",
  } as Record<string, string>,
  tooShortN: (n: number) => `At least ${n} characters.`,
  tooLongN: (n: number) => `At most ${n} characters.`,
  codeHint: "Uppercase letters, digits and _ . -",
  delete: "Delete",
  deleteConfirm: (name: string) => `Delete ${name}? This cannot be undone; the history keeps its last state.`,
  inUse: (uses: string) => `Not deleted: still used by ${uses}.`,
  deactivate: "Deactivate instead",
  deactivated: "Deactivated.",
  deleteConflict: "Someone else changed this record after you opened it. Reload it and check it before deleting.",
  deleteFailed: "The record could not be deleted. Try again.",
  history: "History: the changes of this record",
  details: "Back to the details",
  historyLoading: "Loading the history …",
  historyFailed: "The history could not be loaded.",
  historyMore: "Older changes are not shown.",
  historyEmpty: "No changes recorded.",
  ops: { create: "Created", update: "Changed", delete: "Deleted", baseline: "Recorded" } as Record<string, string>,
  noChanges: "No visible field changed.",
  notRecorded: "changed (value not recorded)",
  versionN: (v: number) => `Version ${v}`,
  system: "System",
  asOf: (t: string) => `As it was on ${t}. Past states cannot be changed.`,
} as const;

export interface RecordConfig {
  fields: FieldDef[];
  source: DataSource;
  /** Field naming a record (code) and a descriptive one (name). */
  keyField: string;
  labelField: string;
  /** Name of the list, for "New: …". */
  listTitle: string;
  canWrite: boolean;
  canDelete: boolean;
  canHistory: boolean;
}

type Mode = "view" | "edit" | "create";

/** What view mode shows: the fields, or the record's history. */
type View = "fields" | "history";

export class YawmsRecord extends HTMLElement {
  private cfg!: RecordConfig;
  private row: Row | undefined;
  private mode: Mode = "view";
  /** The values being edited; numbers as the text of their input (preferred unit and decimal mark). */
  private values: Record<string, Scalar> = {};
  /** The values as editing started, in the same form. */
  private initial: Record<string, Scalar> = {};
  private errors: Record<string, string> = {};
  private busy = false;
  private view: View = "fields";
  /** The history of the shown record, once loaded. */
  private history: { id: string; result?: HistoryResult; failed?: boolean } | undefined;
  /** RFC 3339: the record is shown as it was then (read-only). */
  private asOf: string | undefined;

  private titleEl!: HTMLElement;
  private bar!: HTMLElement;
  private body!: HTMLElement;
  private message!: HTMLElement;

  configure(cfg: RecordConfig): void {
    this.cfg = cfg;
    this.classList.add("rec");
    this.setAttribute("role", "region");
    this.bar = document.createElement("div");
    this.bar.className = "rec-bar";
    this.titleEl = document.createElement("h2");
    this.titleEl.className = "rec-title";
    this.titleEl.tabIndex = -1;
    this.message = document.createElement("div");
    this.message.className = "rec-message";
    this.message.setAttribute("aria-live", "polite");
    this.message.hidden = true;
    this.body = document.createElement("form");
    this.body.className = "rec-body";
    this.body.addEventListener("submit", (ev) => {
      ev.preventDefault();
      void this.save();
    });
    this.replaceChildren(this.bar, this.message, this.body);
    this.addEventListener("keydown", (ev) => this.onKey(ev));
  }

  /** The id of the record shown ("" for a new one or none). */
  get recordId(): string {
    return this.mode === "create" ? "" : (this.row?.id ?? "");
  }

  /** Whether there are unsaved changes. */
  get dirty(): boolean {
    if (this.mode === "view") return false;
    if (this.mode === "create") return Object.entries(this.values).some(([k, v]) => v !== null && v !== "" && v !== this.initial[k]);
    return Object.keys(this.changed()).length > 0;
  }

  /** Asks before unsaved changes would be lost; true if it is fine to go on. */
  confirmDiscard(): boolean {
    return !this.dirty || window.confirm(strings.discard);
  }

  /** Shows row in view mode (the history, if that is what is shown). */
  show(row: Row): void {
    if (this.history?.id !== row.id || row.version !== this.row?.version) this.history = undefined;
    this.row = row;
    this.mode = "view";
    this.errors = {};
    this.say("", "");
    this.render();
    if (this.view === "history") void this.loadHistory();
  }

  /** Shows records as they were at asOf (RFC 3339), read-only; undefined: as they are. */
  setAsOf(asOf: string | undefined): void {
    this.asOf = asOf;
    if (this.mode === "view") this.render();
  }

  /** Whether the shown record may be changed. */
  private get writable(): boolean {
    return this.cfg.canWrite && this.asOf === undefined;
  }

  /** Opens an empty record in create mode. */
  create(): void {
    this.row = undefined;
    this.view = "fields";
    this.mode = "create";
    this.startValues((f) => f.default ?? (f.type === "bool" ? false : null));
    this.errors = {};
    this.say("", "");
    this.render();
    this.focusFirst();
  }

  /** Starts editing the shown record. */
  edit(): void {
    if (!this.row || !this.writable) return;
    this.view = "fields";
    this.mode = "edit";
    const row = this.row;
    this.startValues((f) => toScalar(row[f.name]));
    this.errors = {};
    this.say("", "");
    this.render();
    this.focusFirst();
  }

  focusTitle(): void {
    this.titleEl.focus();
  }

  // --- rendering ---

  private editable(): FieldDef[] {
    return this.cfg.fields.filter((f) => !f.readOnly && !(f.immutable && this.mode === "edit"));
  }

  /** Sets the values being edited from value(f); numbers become the text of their input. */
  private startValues(value: (f: FieldDef) => Scalar): void {
    this.values = {};
    for (const f of this.editable()) {
      const v = value(f);
      this.values[f.name] = isNumeric(f) && v !== null ? numberInput(f, v) : v;
    }
    this.initial = { ...this.values };
  }

  private render(): void {
    this.renderBar();
    this.body.replaceChildren();
    this.body.setAttribute("aria-busy", String(this.busy));
    if (this.mode === "view" && this.view === "history") {
      this.renderHistory();
      return;
    }
    if (this.mode === "view" && this.asOf) {
      const p = document.createElement("p");
      p.className = "rec-asof";
      p.append(icon("history", "icon-sm"), document.createTextNode(strings.asOf(formatTime(this.asOf))));
      this.body.append(p);
    }
    const dl = document.createElement("div");
    dl.className = "rec-fields";
    for (const f of this.cfg.fields) {
      if (this.mode === "create" && f.readOnly) continue;
      dl.append(this.fieldEl(f));
    }
    // An invisible submit button lets Enter in a text field save.
    const submit = document.createElement("button");
    submit.type = "submit";
    submit.hidden = true;
    submit.tabIndex = -1;
    this.body.append(dl, submit);
    if (this.mode === "view" && !this.cfg.canWrite && !this.asOf) {
      const p = document.createElement("p");
      p.className = "rec-help rec-readonly";
      p.textContent = strings.noAccess;
      this.body.append(p);
    }
  }

  /** "Code · Name" of the shown record, or "New: list". */
  get heading(): string {
    return this.titleText();
  }

  private titleText(): string {
    const { keyField, labelField } = this.cfg;
    return this.mode === "create"
      ? strings.newRecord(this.cfg.listTitle)
      : [this.row?.[keyField], this.row?.[labelField]].filter((x) => x !== undefined && x !== null && x !== "").join(" · ");
  }

  private renderBar(): void {
    const title = this.titleText();
    const ic = this.mode !== "view" ? "edit_note" : this.view === "history" ? "history" : "description";
    this.titleEl.replaceChildren(icon(ic, "icon-sm"), document.createTextNode(title));
    this.setAttribute("aria-label", title);

    const tools = document.createElement("div");
    tools.className = "rec-tools";
    if (this.mode === "view") {
      const prev = iconButton("keyboard_arrow_up", strings.previous);
      prev.addEventListener("click", () => this.navigate(-1));
      const next = iconButton("keyboard_arrow_down", strings.next);
      next.addEventListener("click", () => this.navigate(1));
      tools.append(prev, next);
      if (this.cfg.canHistory) {
        const inHistory = this.view === "history";
        const hist = iconButton("history", inHistory ? strings.details : strings.history);
        hist.classList.add("rec-history-toggle");
        hist.setAttribute("aria-pressed", String(inHistory));
        hist.addEventListener("click", () => this.setView(inHistory ? "fields" : "history"));
        tools.append(hist);
      }
      if (this.writable) {
        const edit = iconButton("edit", strings.edit, "g-button", strings.edit);
        edit.classList.add("rec-edit");
        edit.addEventListener("click", () => this.edit());
        tools.append(edit);
      }
      if (this.cfg.canDelete && !this.asOf) {
        const del = iconButton("delete", strings.delete, "g-icon-button rec-delete");
        del.disabled = this.busy;
        del.addEventListener("click", () => void this.deleteRecord());
        tools.append(del);
      }
    } else {
      const save = document.createElement("button");
      save.type = "button";
      save.className = "primary rec-save";
      const saveText = document.createElement("span");
      saveText.className = "btn-text";
      saveText.textContent = strings.save;
      save.append(icon("save", "icon-sm"), saveText);
      save.title = `${strings.save} (Ctrl+S)`;
      save.setAttribute("aria-busy", String(this.busy));
      save.disabled = this.busy;
      save.addEventListener("click", () => void this.save());
      const cancel = iconButton("undo", `${strings.cancel} (Esc)`, "g-button rec-cancel", strings.cancel);
      cancel.addEventListener("click", () => this.cancelEdit());
      tools.append(save, cancel);
    }
    const close = iconButton("close", strings.close);
    close.addEventListener("click", () => this.close());
    tools.append(close);
    this.bar.replaceChildren(this.titleEl, tools);
  }

  private fieldEl(f: FieldDef): HTMLElement {
    const wrap = document.createElement("div");
    wrap.className = `rec-field rec-t-${f.type}`;
    const id = `rec-${f.name}-${Math.random().toString(36).slice(2, 7)}`;
    const label = document.createElement("label");
    label.className = "rec-label";
    label.htmlFor = id;
    label.textContent = fieldTitle(f);
    const editing = this.mode !== "view" && this.editable().includes(f);
    if (editing && f.required) {
      const req = document.createElement("span");
      req.className = "rec-required";
      req.textContent = " *";
      req.title = strings.required;
      label.append(req);
    }
    wrap.append(label);

    if (!editing) {
      const v = this.mode === "create" ? null : this.row?.[f.name];
      const out = document.createElement("output");
      out.id = id;
      out.className = "rec-value";
      if (f.type === "bool") {
        out.append(icon(v ? "check_circle" : "radio_button_unchecked", `icon-sm ${v ? "g-true" : "g-false"}`), document.createTextNode(v ? strings.yes : strings.no));
      } else {
        const text = formatValue(f, v);
        out.textContent = text || "—";
        if (!text) out.classList.add("rec-none");
      }
      wrap.append(out);
      return wrap;
    }

    const err = this.errors[f.name] ?? "";
    const help = document.createElement("p");
    help.className = "rec-help";
    help.id = `${id}-help`;
    const helpText = err || f.description || (f.type === "code" ? strings.codeHint : "");
    help.textContent = helpText;
    help.classList.toggle("rec-error", err !== "");
    help.hidden = helpText === "";

    let control: HTMLElement;
    const v = this.values[f.name] ?? null;
    if (f.type === "bool") {
      const box = document.createElement("input");
      box.type = "checkbox";
      box.className = "rec-check";
      box.checked = v === true;
      box.addEventListener("change", () => this.setValue(f, box.checked, wrap, help));
      control = box;
    } else if (f.type === "text") {
      const ta = document.createElement("textarea");
      ta.rows = 4;
      ta.value = v === null ? "" : String(v);
      if (f.maxLength) ta.maxLength = f.maxLength;
      ta.addEventListener("input", () => this.setValue(f, ta.value, wrap, help));
      control = ta;
    } else {
      const input = document.createElement("input");
      input.type = "text";
      input.autocomplete = "off";
      input.spellcheck = f.type === "string";
      input.value = v === null ? "" : String(v);
      if (f.maxLength) input.maxLength = f.maxLength;
      if (f.type === "number" || f.type === "int") input.inputMode = "decimal";
      if (f.type === "code") input.classList.add("rec-code");
      input.addEventListener("input", () => {
        if (f.type === "code") {
          const pos = input.selectionStart;
          input.value = input.value.toUpperCase();
          input.setSelectionRange(pos, pos);
        }
        this.setValue(f, input.value, wrap, help);
      });
      control = input;
    }
    control.id = id;
    control.dataset.field = f.name;
    control.classList.add("rec-control");
    if (f.required) control.setAttribute("aria-required", "true");
    if (err) control.setAttribute("aria-invalid", "true");
    if (!help.hidden) control.setAttribute("aria-describedby", help.id);
    wrap.classList.toggle("rec-invalid", err !== "");
    // The control gets a box of its own: browser extensions (spell checkers)
    // insert elements next to text fields, which must not end up as cells
    // of the field grid.
    const box = document.createElement("div");
    box.className = "rec-input";
    box.append(control);
    wrap.append(box, help);
    return wrap;
  }

  /** Records an edit and checks it at once (shown when the field had an error, or on save). */
  private setValue(f: FieldDef, v: Scalar, wrap: HTMLElement, help: HTMLElement): void {
    this.values[f.name] = v;
    if (this.errors[f.name] !== undefined) {
      const err = this.check(f, this.values[f.name] ?? null);
      if (err) this.errors[f.name] = err;
      else delete this.errors[f.name];
      wrap.classList.toggle("rec-invalid", err !== "");
      const control = wrap.querySelector(".rec-control");
      if (err) control?.setAttribute("aria-invalid", "true");
      else control?.removeAttribute("aria-invalid");
      help.textContent = err || f.description || (f.type === "code" ? strings.codeHint : "");
      help.classList.toggle("rec-error", err !== "");
      help.hidden = help.textContent === "";
    }
  }

  /** The client-side check of one value: "" if fine, else the message. */
  private check(f: FieldDef, v: Scalar): string {
    const r = strings.reasons;
    const text = typeof v === "string" ? (f.type === "text" ? v : v.trim()) : v;
    if (text === null || text === "" || (typeof text === "string" && text.trim() === "")) return f.required ? r.required! : "";
    if (typeof text === "string") {
      if (f.type === "number" || f.type === "int") {
        const n = parseNumberInput(f, text);
        if (n === undefined) return f.type === "int" ? r.integer! : r.number!;
        if (f.type === "int" && !/^-?\d+$/.test(String(n))) return r.integer!;
        if (f.positive && !(Number(n) > 0)) return r.notPositive!;
        return "";
      }
      const n = [...text].length;
      if (f.minLength && n < f.minLength) return strings.tooShortN(f.minLength);
      if (f.maxLength && n > f.maxLength) return strings.tooLongN(f.maxLength);
      if (f.pattern && !new RegExp(f.pattern).test(text)) return r.pattern!;
    }
    return "";
  }

  /** The values that differ from the record (edit) or are set (create), ready to send. */
  private changed(): Record<string, Scalar> {
    const out: Record<string, Scalar> = {};
    for (const f of this.editable()) {
      let v = this.values[f.name] ?? null;
      if (typeof v === "string" && f.type !== "text") v = v.trim();
      if (v === "") v = null;
      if (isNumeric(f) && typeof v === "string") {
        // Untouched: not sent, even where the text is rounded (5,511.557 lb).
        if (this.mode === "edit" && this.values[f.name] === this.initial[f.name]) continue;
        v = parseNumberInput(f, v) ?? v;
      }
      if (this.mode === "create") {
        if (v !== null) out[f.name] = v;
        continue;
      }
      const before = toScalar(this.row?.[f.name]);
      const same = before === v || (before !== null && v !== null && String(before) === String(v)) || (before === null && v === null);
      if (!same) out[f.name] = v;
    }
    return out;
  }

  private async save(): Promise<void> {
    if (this.mode === "view" || this.busy) return;
    this.errors = {};
    for (const f of this.editable()) {
      const err = this.check(f, this.values[f.name] ?? null);
      if (err) this.errors[f.name] = err;
    }
    if (Object.keys(this.errors).length > 0) {
      this.say(strings.fixFields, "error");
      this.render();
      this.focusFirstInvalid();
      return;
    }
    const values = this.changed();
    if (this.mode === "edit" && Object.keys(values).length === 0) {
      this.mode = "view";
      this.render();
      return;
    }
    const created = this.mode === "create";
    this.busy = true;
    this.renderBar();
    try {
      const row = await this.cfg.source.save(created ? { values } : { id: this.row!.id, version: this.row!.version ?? 0, values });
      this.busy = false;
      this.history = undefined;
      this.row = row;
      this.mode = "view";
      this.render();
      this.say(created ? strings.created : strings.saved, "ok");
      this.dispatchEvent(new CustomEvent("saved", { detail: { row, created } }));
      this.titleEl.focus();
    } catch (err) {
      this.busy = false;
      this.handleSaveError(err);
      this.render();
      this.focusFirstInvalid();
    }
  }

  private handleSaveError(err: unknown): void {
    if (!(err instanceof DataError)) {
      this.say(strings.failed, "error");
      return;
    }
    switch (err.code) {
      case "invalid": {
        const fields = (err.details.fields ?? {}) as Record<string, string>;
        for (const [name, reason] of Object.entries(fields)) {
          if (name === "") continue;
          this.errors[name] = strings.reasons[reason] ?? strings.reasons.invalid!;
        }
        this.say(fields[""] === "rejected" ? strings.rejected : strings.fixFields, "error");
        return;
      }
      case "versionConflict": {
        this.say(strings.conflict, "error", { label: strings.reload, run: () => void this.reload() });
        return;
      }
      case "notFound":
        this.say(strings.notFound, "error");
        return;
      case "forbidden":
        this.say(strings.forbidden, "error");
        return;
      case "network":
        this.say(strings.network, "error");
        return;
      default:
        this.say(strings.failed, "error");
    }
  }

  // --- delete ---

  private async deleteRecord(): Promise<void> {
    const row = this.row;
    if (!row || this.busy || this.mode !== "view" || this.asOf) return;
    if (!window.confirm(strings.deleteConfirm(this.titleText()))) return;
    this.busy = true;
    this.renderBar();
    try {
      await this.cfg.source.delete(row.id, row.version ?? 0);
      this.busy = false;
      this.dispatchEvent(new CustomEvent("deleted", { detail: { row } }));
    } catch (err) {
      this.busy = false;
      this.renderBar();
      if (!(err instanceof DataError)) {
        this.say(strings.deleteFailed, "error");
        return;
      }
      switch (err.code) {
        case "inUse": {
          const uses = ((err.details.uses ?? []) as Use[]).map((u) => `${u.title} (${u.count})`).join(", ");
          const activeField = this.cfg.fields.find((f) => f.name === "active" && f.type === "bool" && !f.readOnly);
          const offer = this.writable && activeField !== undefined && row.active === true;
          this.say(strings.inUse(uses), "error", offer ? { label: strings.deactivate, run: () => void this.deactivate() } : undefined);
          return;
        }
        case "versionConflict":
          this.say(strings.deleteConflict, "error", { label: strings.reload, run: () => void this.reload() });
          return;
        case "notFound":
          this.say(strings.notFound, "error");
          return;
        case "forbidden":
          this.say(strings.forbidden, "error");
          return;
        case "network":
          this.say(strings.network, "error");
          return;
        default:
          this.say(strings.deleteFailed, "error");
      }
    }
  }

  /** Sets active to false: what to do with a record that is still in use. */
  private async deactivate(): Promise<void> {
    const row = this.row;
    if (!row || this.busy) return;
    this.busy = true;
    this.renderBar();
    try {
      const saved = await this.cfg.source.save({ id: row.id, version: row.version ?? 0, values: { active: false } });
      this.busy = false;
      this.history = undefined;
      this.row = saved;
      this.render();
      this.say(strings.deactivated, "ok");
      this.dispatchEvent(new CustomEvent("saved", { detail: { row: saved, created: false } }));
    } catch (err) {
      this.busy = false;
      this.handleSaveError(err);
      this.render();
    }
  }

  // --- history ---

  private setView(view: View): void {
    if (this.mode !== "view" || view === this.view) return;
    this.view = view;
    this.say("", "");
    this.render();
    if (view === "history") void this.loadHistory();
    this.titleEl.focus();
  }

  private async loadHistory(): Promise<void> {
    const id = this.row?.id;
    if (!id || this.history?.id === id) return;
    this.history = { id };
    if (this.view === "history") this.renderHistory();
    let next: NonNullable<typeof this.history>;
    try {
      next = { id, result: await this.cfg.source.history(id) };
    } catch {
      next = { id, failed: true };
    }
    if (this.history?.id !== id) return; // another record meanwhile
    this.history = next;
    if (this.view === "history" && this.mode === "view") this.renderHistory();
  }

  private renderHistory(): void {
    const h = this.history;
    const note = (text: string, cls = "rec-help") => {
      const p = document.createElement("p");
      p.className = cls;
      p.textContent = text;
      return p;
    };
    if (!h || (!h.result && !h.failed)) {
      this.body.replaceChildren(note(strings.historyLoading));
      return;
    }
    if (!h.result) {
      this.body.replaceChildren(note(strings.historyFailed, "rec-help rec-error"));
      return;
    }
    const entries = h.result.entries;
    if (entries.length === 0) {
      this.body.replaceChildren(note(strings.historyEmpty));
      return;
    }
    const list = document.createElement("ol");
    list.className = "rec-history";
    entries.forEach((e, i) => list.append(this.historyItem(e, entries[i + 1])));
    this.body.replaceChildren(list);
    if (h.result.more) this.body.append(note(strings.historyMore));
  }

  /** One change; prev is the entry before it (older), if there is one. */
  private historyItem(e: HistoryEntry, prev: HistoryEntry | undefined): HTMLElement {
    const li = document.createElement("li");
    li.className = `rec-hist rec-hist-${e.op}`;
    const head = document.createElement("div");
    head.className = "rec-hist-head";
    const op = document.createElement("span");
    op.className = "rec-hist-op";
    op.textContent = strings.ops[e.op] ?? e.op;
    const when = document.createElement("time");
    when.dateTime = e.changedAt;
    when.textContent = formatTime(e.changedAt);
    const who = document.createElement("span");
    who.className = "rec-hist-who";
    who.textContent = actorName(e.changedBy);
    who.title = e.changedBy;
    const ver = document.createElement("span");
    ver.className = "rec-hist-ver";
    ver.textContent = `v${e.version}`;
    ver.title = strings.versionN(e.version);
    head.append(op, when, who, ver);
    li.append(head);
    if (e.op === "delete") return li;

    // Changes: against the previous state, or all values for the first one.
    const dl = document.createElement("dl");
    dl.className = "rec-hist-changes";
    const first = !prev || e.op === "create";
    for (const f of this.cfg.fields) {
      if (f.readOnly) continue; // managed by the store: version, times
      const now = formatValue(f, e.row[f.name]);
      if (first) {
        if (now === "") continue;
        appendChange(dl, f.title, undefined, now);
      } else {
        const before = formatValue(f, prev.row[f.name]);
        if (before !== now) appendChange(dl, f.title, before, now);
      }
    }
    for (const name of e.redacted ?? []) {
      const f = this.cfg.fields.find((x) => x.name === name);
      appendChange(dl, f?.title ?? name, undefined, strings.notRecorded);
    }
    if (dl.childElementCount > 0) li.append(dl);
    else if (!first) {
      const p = document.createElement("p");
      p.className = "rec-help";
      p.textContent = strings.noChanges;
      li.append(p);
    }
    return li;
  }

  /** Loads the record again, dropping unsaved changes. */
  async reload(): Promise<void> {
    if (!this.row) return;
    try {
      const row = await this.cfg.source.row(this.row.id, this.asOf);
      this.show(row);
      this.dispatchEvent(new CustomEvent("reloaded", { detail: { row } }));
    } catch (err) {
      this.say(err instanceof DataError && err.code === "notFound" ? strings.notFound : strings.loadFailed, "error");
    }
  }

  private cancelEdit(): void {
    if (!this.confirmDiscard()) return;
    if (this.mode === "create" || !this.row) {
      this.close(true);
      return;
    }
    this.show(this.row);
    this.titleEl.focus();
  }

  private close(confirmed = false): void {
    if (!confirmed && !this.confirmDiscard()) return;
    this.mode = "view";
    this.dispatchEvent(new CustomEvent("close"));
  }

  private navigate(dir: 1 | -1): void {
    if (!this.confirmDiscard()) return;
    this.dispatchEvent(new CustomEvent("navigate", { detail: { dir } }));
  }

  private onKey(ev: KeyboardEvent): void {
    if ((ev.ctrlKey || ev.metaKey) && (ev.key === "s" || ev.key === "S")) {
      ev.preventDefault();
      void this.save();
    } else if (ev.key === "Escape" && !ev.defaultPrevented) {
      ev.preventDefault();
      if (this.mode !== "view") this.cancelEdit();
      else this.close();
    } else if (ev.altKey && (ev.key === "ArrowUp" || ev.key === "ArrowDown") && this.mode === "view") {
      ev.preventDefault();
      this.navigate(ev.key === "ArrowUp" ? -1 : 1);
    }
  }

  private say(text: string, kind: "" | "ok" | "error", action?: { label: string; run: () => void }): void {
    if (kind === "error" && text) this.dispatchEvent(new CustomEvent("problem", { detail: { message: text } }));
    this.message.replaceChildren(text);
    this.message.hidden = text === "";
    this.message.className = `rec-message${kind ? ` rec-${kind}` : ""}`;
    this.message.setAttribute("role", kind === "error" ? "alert" : "status");
    if (action) {
      const b = document.createElement("button");
      b.type = "button";
      b.className = "link-button";
      b.textContent = action.label;
      b.addEventListener("click", action.run);
      this.message.append(" ", b);
    }
  }

  private focusFirst(): void {
    this.body.querySelector<HTMLElement>(".rec-control")?.focus();
  }

  private focusFirstInvalid(): void {
    (this.body.querySelector<HTMLElement>(".rec-invalid .rec-control") ?? this.titleEl).focus();
  }
}

/** "user:anna" → "anna", "system:dad" → "System"; others as they are. */
function actorName(actor: string): string {
  if (actor.startsWith("user:")) return actor.slice(5);
  if (actor.startsWith("system:")) return strings.system;
  return actor;
}

/** Adds "title: before → now" (or "title: now") to a change list. */
function appendChange(dl: HTMLElement, title: string, before: string | undefined, now: string): void {
  const dt = document.createElement("dt");
  dt.textContent = title;
  const dd = document.createElement("dd");
  if (before !== undefined) {
    const old = document.createElement("del");
    old.textContent = before || "—";
    dd.append(old, " → ");
  }
  const ins = document.createElement(before !== undefined ? "ins" : "span");
  ins.textContent = now || "—";
  dd.append(ins);
  dl.append(dt, dd);
}

function toScalar(v: unknown): Scalar {
  if (v === undefined || v === null) return null;
  if (typeof v === "string" || typeof v === "number" || typeof v === "boolean") return v;
  return String(v);
}

customElements.define("yawms-record", YawmsRecord);

// <yawms-record>: the detail panel of a list, next to the grid.
//
// It shows one record, built from the list's field definitions. The toolbar
// stays at the top while the fields scroll: previous / next record (through
// the selected rows, if so), the counter ("2/5", while several rows are
// selected and the shown one is among them: setSelection), the record's key
// (code), then icon buttons: History (with
// the history right: the record's changes, newest first), Edit (with write
// access), Delete (with the delete right), Share (if configured: a menu
// with Get link, which copies a link that opens the record in its current
// version, and Add to scratchpad, with or without a remark), the pop-out to
// a sub-tab (if configured), and in edit mode Save, "Save for all" (several
// rows selected: after a confirmation, the changed fields go to every
// selected record) and Cancel. "New" in the list opens it empty, in edit
// mode. A record shown "as of" a past time (setAsOf) is read-only, and so
// is a deleted one (showDeleted: its history, and its last state).
//
// Under the fields, a tab bar names the lists related to the record (config
// related, e.g. the devices of a device type). All tabs start closed:
// nothing is loaded until the user opens one, and a click on the open tab
// closes it again. An open tab stays open for the next record shown, and
// shows its related records. The host fills the tab (RelatedTab.show). A tab
// can have a count (RelatedTab.count), e.g. of the record's comments, which
// is loaded shortly after the record is shown.
//
// The history can include events of things that belong to the record, e.g.
// comments added and deleted (config events), in the order of time.
//
// Problems are marked at the fields and reported ("problem"), for the host's
// message bar; so is success ("saved", "savedall", "message").
//
// Fields are checked as the user types (required, length, pattern, number >
// 0), the same rules the server applies; the server's answer is shown at
// the fields too. A version conflict (someone else saved meanwhile) offers
// to reload the record. Unsaved changes are never dropped silently: closing
// or moving to another record asks first.
//
// Records that a lock names (config locks, e.g. the ADMIN role) cannot be
// changed or deleted. The "⋯" button (config actions) offers what else can be
// done with the record, e.g. Set password; a secret that a save or an action
// gives (a temporary password) is shown once, in a dialog.
//
// Lists of codes (codes fields, e.g. a user's roles) are shown and edited as
// chips; fields of one part of the record (group, e.g. the address) get a
// heading.
//
// Keyboard: Ctrl+S saves, Escape cancels editing (or closes the panel),
// Alt+ArrowUp / Alt+ArrowDown go to the previous / next record.
//
// Events: "close", "navigate" {dir: 1 | -1, ref?} (ref: the selected record
// to go to, when navigating through the selection), "popout" {row},
// "saved" {row, created, deactivated?, message?, completed?} (completed: the
// workflow run steps it completed), "savedall" {rows, failed: [{ref,
// error}]} (Save for all; rows are the saved ones, the shown one first),
// "reloaded" {row} (loaded again, e.g. after a version conflict), "deleted"
// {row}, "problem" {message, action?} (a save or delete failed; action: what
// may help, e.g. reload), "message" {kind: "ok" | "info", text, link?} (for the
// host's message bar, e.g. "Link copied:" with the link).

import { copyText } from "./clipboard.ts";
import { maxPickTargets, optionItems, pickCodes } from "./codepicker.ts";
import {
  choiceOf,
  codesSummary,
  codeText,
  fieldTip,
  fieldTitle,
  fieldUnit,
  formatTime,
  formatValue,
  fromLocalInput,
  isNumeric,
  linkHref,
  mltextShown,
  rangeText,
  numberInput,
  numberText,
  parseNumberInput,
  tableRows,
  tableText,
  toLocalInput,
} from "./format.ts";
import { attachChoices, attachLookup, attachMultiple, type Suggestion } from "./lookup.ts";
import { icon, iconButton, type MenuEntry, openMenu } from "./popup.ts";
import { compareDecimal, contentLanguage, convert } from "./prefs.ts";
import { showSecret } from "./secret.ts";
import {
  type ActionDialog,
  allCodes,
  type Choice,
  DataError,
  type DataSource,
  type FieldDef,
  type FieldValue,
  type HistoryEntry,
  type HistoryResult,
  type Lock,
  mltextLang,
  mltextText,
  type RecordAction,
  type Row,
  type RuleViolation,
  type SaveRequest,
  type SaveResult,
  type Scalar,
  type TableRow,
  type Target,
  type Use,
} from "./types.ts";

export const strings = {
  newRecord: (list: string) => `New: ${list}`,
  heading: "Details",
  headingN: (n: number, m: number) => `Details (${n}/${m})`,
  counter: (n: number, m: number) => `${n}/${m}`,
  counterHint: (n: number, m: number) => `Record ${n} of the ${m} selected`,
  edit: "Edit",
  save: "Save",
  saveAll: "Save for all",
  saveAllHint: (m: number) => `Save the changed fields in all ${m} selected records`,
  saveAllConfirm: (m: number, fields: string, history: boolean) =>
    `Change ${fields} in all ${m} selected records? Their other fields stay as they are. This cannot be undone${history ? " in one step; the history keeps the old values" : ""}.`,
  savedSome: (done: number, m: number, failed: string) => `Saved in ${done} of ${m} records. Not saved: ${failed}`,
  notSaved: (name: string, why: string) => `${name} (${why})`,
  warnings: (messages: string[]) => `${messages.join("\n")}\n\nSave anyway?`,
  why: {
    versionConflict: "changed by someone else meanwhile",
    invalid: "values refused",
    cancelled: "not confirmed",
    transition: "status change not allowed",
    notFound: "no longer there",
    forbidden: "not allowed",
    locked: "cannot be changed",
    network: "no connection",
    other: "failed",
  } as Record<string, string>,
  popOut: "Open in a sub-tab",
  share: "Share",
  shareHint: "Share this record: copy a link to it, or put it on your scratchpad",
  getLink: "Get link",
  addToScratchpad: "Add to scratchpad",
  addWithRemark: "Add to scratchpad with remark",
  linkCopied: "Link copied (opens the record in its current version):",
  linkManual: "The browser does not allow copying here. Copy the link (right-click it):",
  cancel: "Cancel",
  close: "Close",
  previous: "Previous record (Alt+↑)",
  next: "Next record (Alt+↓)",
  reload: "Reload",
  yes: "Yes",
  no: "No",
  required: "required",
  version: (v: string) => `Version ${v}`,
  discard: "Discard your unsaved changes?",
  conflict: "Someone else changed this record after you opened it. Reload it to see the current state; your changes are not saved.",
  notFound: "This record no longer exists.",
  forbidden: "Your role may not change this record.",
  locked: "This record cannot be changed.",
  lockedDelete: "This record cannot be deleted.",
  lastAdminDelete: "The last administrator cannot be deleted.",
  functions: "Functions",
  actionDone: (title: string, name: string) => `${title}: ${name}.`,
  actionReport: (title: string, name: string, report: string) => `${title}: ${name}: ${report}.`,
  actionFailed: "That did not work. Try again.",
  actionConflict: "Someone else changed this meanwhile. Open the function again to see the current state; your input is not saved.",
  initialSecret: "Initial password",
  remove: (code: string) => `Remove ${code}`,
  addRow: "Add a row",
  removeRow: (n: number) => `Remove row ${n}`,
  cell: (title: string, n: number) => `${title}, row ${n}`,
  rowError: (n: number, title: string, why: string) => `Row ${n}, ${title}: ${why}`,
  notWith: (titles: string) => `Not possible together with ${titles}.`,
  maxRows: (n: number) => `At most ${n} rows.`,
  duplicateRow: "Already in another row.",
  pick: (field: string) => `Choose ${field} from a list`,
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
    noReference: "No record with this code exists.",
    number: "Enter a number, e.g. 1500 or 12.5.",
    integer: "Enter a whole number.",
    transition: "The status cannot change to this value.",
    initial: "A new record cannot start with this status.",
    decimals: "Too many decimals.",
    tooSmall: "Too small.",
    tooLarge: "Too large.",
    link: "Enter a web address starting with https:// or http://.",
    filtered: "This record cannot be chosen here.",
    lastAdmin: "At least one active user must keep the ADMIN role and a warehouse.",
    notOnLower: "Each type needs its own entry for this carrier.",
    cycle: "Must not be the type itself or a type below it.",
    excludes: "Not possible together with another option that is ticked.",
    inUse: "Cannot be changed while other records depend on it.",
    rule: "Not plausible.",
    unknownField: "Names a field the list does not have.",
    unknownOperator: "Has an unknown operator.",
    operatorNotAllowed: "Uses an operator the field does not allow.",
    invalidValue: "Has a value that does not fit its field.",
    valueCount: "Has a condition with the wrong number of values.",
    noMeasures: "The item has no measures to calculate with.",
    doesNotFit: "Not one piece fits, or it is heavier than the max. load.",
    notActive: "Only an active workflow run can be cancelled or restarted.",
    cancelForbidden: "A step that is in progress or done does not allow it.",
    jobRun: "This run was started by its schedule and is being done right now.",
    objectGone: "The object of the workflow run no longer exists.",
    notForCodes: "YaWMS uses the numbers of this range as codes: only A-Z, 0-9, _ . - and at most 32 characters.",
  } as Record<string, string>,
  tooShortN: (n: number) => `At least ${n} characters.`,
  tooLongN: (n: number) => `At most ${n} characters.`,
  atLeast: (v: string) => `Must be ${v} or more.`,
  atMost: (v: string) => `Must be ${v} or less.`,
  notBefore: (v: string) => `Not before ${v}.`,
  notAfter: (v: string) => `Not after ${v}.`,
  maxDecimals: (n: number) => (n === 0 ? "No decimals." : `At most ${n} decimals.`),
  codeHint: "Uppercase letters, digits and _ . -",
  delete: "Delete",
  deleteConfirm: (name: string, history: boolean) => `Delete ${name}, with its comments and documents? This cannot be undone${history ? "; they can still be seen in the history" : ""}.`,
  inUse: (uses: string) => `Not deleted: still used by ${uses}.`,
  deactivate: "Deactivate instead",
  deleteConflict: "Someone else changed this record after you opened it. Reload it and check it before deleting.",
  deleteFailed: "The record could not be deleted. Try again.",
  history: "History: the changes of this record",
  backToDetails: "Back to the details",
  historyLoading: "Loading the history …",
  historyFailed: "The history could not be loaded.",
  showLog: "Show log",
  showLogTip: "The log entry of the request that made this change",
  historyMore: "Older changes are not shown.",
  historyEmpty: "No changes recorded.",
  historyField: "Changed field",
  historyAll: "All changes",
  historyNone: "This field did not change.",
  ops: { create: "Created", update: "Changed", delete: "Deleted", baseline: "Recorded" } as Record<string, string>,
  noChanges: "No visible field changed.",
  notRecorded: "changed (value not recorded)",
  versionN: (v: number) => `Version ${v}`,
  system: "System",
  workflow: (code: string) => `Workflow ${code}`,
  run: (code: string) => `Run ${code}`,
  asOf: (t: string) => `As it was on ${t}. Past states cannot be changed.`,
  deletedState: (t: string) => `Deleted on ${t}. This is its last state; it cannot be changed.`,
  related: "Related records",
  relatedOpen: (title: string) => `Show ${title}`,
  relatedClose: (title: string) => `Hide ${title}`,
  relatedCount: (title: string, n: number) => `${title}: ${n}`,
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
  /** The changes of the records are kept. */
  keepsHistory: boolean;
  /** Offers the pop-out to a sub-tab ("popout" event). */
  popOut?: boolean;
  /** Shows previous / next even without a selection to go through (default true). */
  navigation?: boolean;
  /** The link that opens record id, always in its current version (Share › Get link). */
  linkFor?(id: string): string;
  /** Puts row on the user's scratchpad, asking for a remark first if withRemark (Share › Add to scratchpad). */
  scratchpad?(row: Row, withRemark: boolean): void;
  /** Lists related to the record: a tab each under the fields, closed until the user opens it. */
  related?: RelatedTab[];
  /** Events of things that belong to record id, for its history, e.g. comments added and deleted. */
  events?(id: string): Promise<{ events: RecordEvent[]; more: boolean }>;
  /** Opens the log entry of the request that made a change (HistoryEntry.requestId). */
  openLog?(requestId: string): void;
  /** Records that cannot be changed or deleted. */
  locks?: Lock[];
  /** What else can be done with a record (the "⋯" menu); the source runs them. */
  actions?: RecordAction[];
  /** The dialogs of the actions that ask for parameters, by RecordAction.dialog. */
  dialogs?: Record<string, ActionDialog>;
  /** Edits and shows the condition fields (type condition) of plausibility rules. */
  conditions?: ConditionFields;
  /** The properties of list, for the fields that name one (FieldDef.fieldOf, valueFor); undefined if it cannot be read. */
  listFields?(list: string): Promise<ListFields | undefined>;
}

/** The properties of a list, and the records its reference fields may name. */
export interface ListFields {
  fields: FieldDef[];
  targets?(field: string, search: string, signal: AbortSignal): Promise<Target[]>;
}

/** The condition fields of a list of plausibility rules: of the list a field of the record names (FieldDef.conditionOf). */
export interface ConditionFields {
  /** The editor of a condition of list, with its JSON (null: none); onChange gets the new one. */
  editor(list: string, value: string | null, onChange: (json: string | null) => void): HTMLElement;
  /** The control while the record names no list yet: the editor, disabled. */
  placeholder(): HTMLElement;
  /** The condition as text, with the titles of the fields. */
  text(list: string, value: string): Promise<string>;
}

/** Something that belongs to the record was added or deleted. */
export interface RecordEvent {
  op: "create" | "delete";
  /** RFC 3339. Deleted at the same time as the record: not shown, the record's own entry says it. */
  at: string;
  /** Who: user:<name> … */
  by: string;
  /** What happened, e.g. "Comment added". */
  title: string;
  text: string;
  /** Where the text leads, if it is a link. */
  href?: string;
  /** The request that did it, in the log (HistoryEntry.requestId). */
  requestId?: string;
}

/** A list of records related to the shown one (e.g. the devices of a device type). */
export interface RelatedTab {
  title: string;
  /**
   * Shows the records related to row in container: called when the user
   * opens the tab, and again with the next record shown while it is open
   * (or when it is opened again after another record was shown). Nothing
   * is called before the tab is first opened.
   */
  show(container: HTMLElement, row: Row): void;
  /** Material icon of the tab (default: a table). */
  icon?: string;
  /** How many entries the tab has for row, shown in the tab; undefined: not known. */
  count?(row: Row): Promise<number | undefined>;
  /** The user asked to load the shown record again: so does the open tab. */
  refresh?(): void;
}

/** How long a record is shown before its counts are loaded: not while going quickly through many. */
const countDelay = 250;

/** A selected record, as the list knows it. */
export interface SelectionRef {
  id: string;
  /** The version the list showed; saving for all uses it, so changes made meanwhile are not overwritten. */
  version?: number;
  /** Its name (code · name), for messages. */
  label?: string;
}

type Mode = "view" | "edit" | "create";

/** What view mode shows: the fields, or the record's history. */
type View = "fields" | "history";

export class YawmsRecord extends HTMLElement {
  private cfg!: RecordConfig;
  private row: Row | undefined;
  private mode: Mode = "view";
  /** The values being edited; numbers as the text of their input (preferred unit and decimal mark). */
  private values: Record<string, FieldValue> = {};
  /** The values as editing started, in the same form. */
  private initial: Record<string, FieldValue> = {};
  private errors: Record<string, string> = {};
  private busy = false;
  private view: View = "fields";
  /** The history of the shown record, once loaded. */
  /** The shown record with its detailOnly fields, once loaded (withDetails). */
  private details: { id: string; row?: Row } | undefined;
  private history: { id: string; result?: HistoryResult; events?: RecordEvent[]; failed?: boolean } | undefined;
  /** The field the history is limited to ("": all changes); it stays while other records are shown. */
  private historyField = "";
  /** RFC 3339: the record is shown as it was then (read-only). */
  private asOf: string | undefined;
  /** The record was deleted (showDeleted): asOf is when, row its last state. */
  private deleted = false;
  /** The selected records of the list (setSelection). */
  private selection: SelectionRef[] = [];

  private titleEl!: HTMLElement;
  private bar!: HTMLElement;
  private body!: HTMLElement;
  /** The related lists under the fields (config related): the tab bar and a panel per tab. */
  private relatedEl: HTMLElement | undefined;
  private relatedTabs: HTMLButtonElement[] = [];
  private relatedPanels: HTMLElement[] = [];
  /** The open related tab (-1: none, the start). */
  private relatedOpen = -1;
  /** The record each related panel shows (its id), so it is filled again only for another one. */
  private relatedShown: string[] = [];
  /** The properties of the lists the fields with fieldOf name, once loaded (undefined: cannot be read); being loaded in loadingFields. */
  private listFieldsOf = new Map<string, ListFields | undefined>();
  private loadingFields = new Set<string>();
  private relatedCounts: HTMLElement[] = [];
  /** The record the counts are for, and the timer that loads them. */
  private countsOf = "";
  private countTimer = 0;

  configure(cfg: RecordConfig): void {
    this.cfg = cfg;
    this.classList.add("rec");
    this.setAttribute("role", "region");
    this.bar = document.createElement("div");
    this.bar.className = "rec-bar";
    this.titleEl = document.createElement("h2");
    this.titleEl.className = "rec-title";
    this.titleEl.tabIndex = -1;
    this.body = document.createElement("form");
    this.body.className = "rec-body";
    this.body.addEventListener("submit", (ev) => {
      ev.preventDefault();
      void this.save();
    });
    // The fields and the related lists scroll together, under the bar.
    const scroll = document.createElement("div");
    scroll.className = "rec-scroll";
    scroll.append(this.body);
    if (cfg.related && cfg.related.length > 0) scroll.append(this.buildRelated(cfg.related));
    this.replaceChildren(this.bar, scroll);
    this.addEventListener("keydown", (ev) => this.onKey(ev));
  }

  /** The id of the record shown ("" for a new one or none). */
  get recordId(): string {
    return this.mode === "create" ? "" : (this.row?.id ?? "");
  }

  /** Whether there are unsaved changes. */
  get dirty(): boolean {
    if (this.mode === "view") return false;
    if (this.mode === "create") return Object.entries(this.values).some(([k, v]) => v !== null && v !== "" && !sameValue(v, this.initial[k] ?? null));
    return Object.keys(this.changed()).length > 0;
  }

  /** Asks before unsaved changes would be lost; true if it is fine to go on. */
  confirmDiscard(): boolean {
    return !this.dirty || window.confirm(strings.discard);
  }

  /** Shows row in view mode (the history, if that is what is shown). */
  show(row: Row): void {
    if (this.history?.id !== row.id || row.version !== this.row?.version) this.history = undefined;
    const again = this.row?.id === row.id;
    this.row = this.withDetails(row);
    if (!this.asOf) this.noteVersion(row);
    this.mode = "view";
    this.errors = {};
    this.render();
    if (again) this.loadCounts(row);
    if (this.view === "history") void this.loadHistory();
  }

  /** The fields that the rows of a list come without (FieldDef.detailOnly). */
  private get detailFields(): FieldDef[] {
    return this.cfg.fields.filter((f) => f.detailOnly);
  }

  /**
   * row with the detailOnly fields as loaded before, if it is the same
   * record; else loads them, and shows them once they are there.
   */
  private withDetails(row: Row): Row {
    const fields = this.detailFields;
    if (fields.length === 0) return row;
    if (this.details?.id !== row.id) {
      this.details = { id: row.id };
      const mine = this.details;
      this.cfg.source.row(row.id).then(
        (full) => {
          if (this.details !== mine) return;
          mine.row = full;
          if (this.row?.id === row.id) this.show(this.row);
        },
        () => {
          // Shown without them; showing the record again tries again.
          if (this.details !== mine) return;
          this.details = undefined;
          this.problem(strings.failed);
        },
      );
    }
    const full = this.details?.row;
    return full ? { ...row, ...Object.fromEntries(fields.map((f) => [f.name, full[f.name] ?? null])) } : row;
  }

  /**
   * Shows a deleted record, read-only: its history first, and from there its
   * last state (row, from the history's delete entry, changed at deletedAt).
   */
  showDeleted(row: Row, deletedAt: string): void {
    this.deleted = true;
    this.asOf = deletedAt;
    this.view = "history";
    this.show(row);
  }

  /** Shows records as they were at asOf (RFC 3339), read-only; undefined: as they are. */
  setAsOf(asOf: string | undefined): void {
    this.asOf = asOf;
    if (this.mode === "view") this.render();
  }

  /** Whether the shown record may be changed. */
  private get writable(): boolean {
    return this.cfg.canWrite && this.asOf === undefined && !this.lockedBy(false);
  }

  /** Whether a lock keeps the shown record from being changed, or with deleting from being deleted. */
  private lockedBy(deleting: boolean): boolean {
    const row = this.row;
    if (!row || this.mode === "create") return false;
    return (this.cfg.locks ?? []).some((l) => (deleting || !l.deleteOnly) && l.values.includes(toScalar(row[l.field])));
  }

  /** Opens an empty record in create mode; preset: values to start with, e.g. the device type in a list of its devices. */
  create(preset: Record<string, FieldValue> = {}): void {
    this.row = undefined;
    this.view = "fields";
    this.mode = "create";
    this.startValues((f) => toValue(f, preset[f.name] ?? f.default ?? (f.type === "bool" ? false : null)));
    this.errors = {};
    this.render();
    this.focusFirst();
  }

  /**
   * Opens a new record in create mode with the values of row (New as copy),
   * except the fields in clear (e.g. the code, which must be new) and status
   * fields, which start anew; preset wins over both, like in create.
   */
  createCopy(row: Row, preset: Record<string, FieldValue> = {}, clear: readonly string[] = []): void {
    const values: Record<string, FieldValue> = {};
    for (const f of this.cfg.fields) if (!f.readOnly && !f.initial && !clear.includes(f.name)) values[f.name] = toValue(f, row[f.name]);
    this.create({ ...values, ...preset });
  }

  /** Runs the action name (RecordAction) on the shown record, as its Functions menu does. */
  action(name: string): void {
    const a = this.cfg.actions?.find((x) => x.name === name);
    if (a && this.row && !this.asOf) void this.runAction(a, this.row);
  }

  /**
   * Starts editing the shown record, as it is now: it is loaded again first,
   * so that the changes start from its latest version. If it changed
   * meanwhile, the new state is shown ("reloaded").
   */
  async edit(): Promise<void> {
    if (!this.row || !this.writable || this.busy) return;
    const id = this.row.id;
    this.busy = true;
    this.renderBar();
    let row: Row;
    try {
      row = await this.cfg.source.row(id);
    } catch (err) {
      this.busy = false;
      this.renderBar();
      this.problem(err instanceof DataError && err.code === "notFound" ? strings.notFound : strings.loadFailed);
      return;
    }
    this.busy = false;
    if (this.row?.id !== id || this.mode === "create") {
      this.renderBar(); // another record was opened meanwhile
      return;
    }
    if (row.version !== this.row.version) {
      this.show(row);
      this.cfg.related?.[this.relatedOpen]?.refresh?.();
      this.dispatchEvent(new CustomEvent("reloaded", { detail: { row } }));
    } else this.row = row;
    if (!this.writable) {
      this.render(); // locked meanwhile
      return;
    }
    this.view = "fields";
    this.mode = "edit";
    const now = this.row;
    this.startValues((f) => toValue(f, now[f.name]));
    this.errors = {};
    this.render();
    this.focusFirst();
  }

  focusTitle(): void {
    this.titleEl.focus();
  }

  /** The record shown (undefined while creating one or none). */
  get shown(): Row | undefined {
    return this.mode === "create" ? undefined : this.row;
  }

  /**
   * Tells the panel which records are selected in the list, in display
   * order. Versions it already knows newer (from its own saves) are kept.
   */
  setSelection(refs: SelectionRef[]): void {
    const known = new Map(this.selection.map((r) => [r.id, r.version]));
    this.selection = refs.map((r) => {
      const v = known.get(r.id);
      return v !== undefined && (r.version === undefined || v > r.version) ? { ...r, version: v } : { ...r };
    });
    if (this.row) this.noteVersion(this.row);
    if (this.cfg) this.renderBar();
  }

  /** The selected records, with the versions the panel knows. */
  get selected(): SelectionRef[] {
    return this.selection.map((r) => ({ ...r }));
  }

  /** Where the shown record is among several selected ones (-1: not, or only one selected). */
  private get selectionIndex(): number {
    if (this.selection.length < 2 || this.mode === "create" || !this.row) return -1;
    const id = this.row.id;
    return this.selection.findIndex((r) => r.id === id);
  }

  /** The selected record before or after the shown one; undefined at the ends or outside a selection. */
  private selectionNeighbor(dir: 1 | -1): SelectionRef | undefined {
    const i = this.selectionIndex;
    return i < 0 ? undefined : this.selection[i + dir];
  }

  /** Keeps the version of row in the selection, if it is there. */
  private noteVersion(row: Row): void {
    const ref = this.selection.find((r) => r.id === row.id);
    if (ref && row.version !== undefined && (ref.version === undefined || row.version > ref.version)) ref.version = row.version;
  }

  // --- rendering ---

  private editable(): FieldDef[] {
    return this.cfg.fields.filter((f) => !f.readOnly && !(f.immutable && this.mode === "edit"));
  }

  /** Sets the values being edited from value(f); numbers become the text of their input. */
  private startValues(value: (f: FieldDef) => FieldValue): void {
    this.values = {};
    for (const f of this.editable()) {
      const v = value(f);
      if (isTable(f)) this.values[f.name] = inputRows(f, v);
      else this.values[f.name] = isNumeric(f) && v !== null && !Array.isArray(v) ? numberInput(f, v) : v;
    }
    // A copy: the rows of a table are changed in place.
    this.initial = Object.fromEntries(Object.entries(this.values).map(([k, x]) => [k, Array.isArray(x) ? structuredClone(x) : x]));
  }

  /** Whether field f is in use: not while the yes/no field it depends on (shownIf) is no, or the choice field has none of the values shownFor, or that field is not in use itself. */
  private inUse(f: FieldDef): boolean {
    if (!f.shownIf) return true;
    const of = this.cfg.fields.find((x) => x.name === f.shownIf);
    if (of && of !== f && !this.inUse(of)) return false;
    const v = this.mode !== "view" && f.shownIf in this.values ? this.values[f.shownIf] : this.row?.[f.shownIf];
    if (f.shownFor && f.shownFor.length > 0) return typeof v === "string" && f.shownFor.includes(v);
    return v === true;
  }

  /** The value of the field name as it is now: being edited, else the record's. */
  private current(name: string): unknown {
    return this.mode !== "view" && name in this.values ? this.values[name] : this.row?.[name];
  }

  /** The yes/no fields that cannot be yes together with f (FieldDef.excludes, both ways). */
  private excluded(f: FieldDef): FieldDef[] {
    if (f.type !== "bool") return [];
    return this.cfg.fields.filter((x) => x.type === "bool" && x !== f && (f.excludes?.includes(x.name) || x.excludes?.includes(f.name)));
  }

  /** Whether the yes/no field f cannot be ticked: one it excludes is yes. Ticked, it can always be unticked. */
  private blocked(f: FieldDef): boolean {
    return this.current(f.name) !== true && this.excluded(f).some((x) => this.current(x.name) === true);
  }

  /** After a yes/no field, or a choice that fields depend on, changed: shows and hides the fields that depend on one, and enables those that exclude one. */
  private updateShown(): void {
    for (const el of this.body.querySelectorAll<HTMLElement>(".rec-field[data-shown-of]")) {
      const f = this.cfg.fields.find((x) => x.name === el.dataset.shownOf);
      if (f) el.hidden = !this.inUse(f);
    }
    for (const box of this.body.querySelectorAll<HTMLInputElement>("input.rec-check[data-field]")) {
      const f = this.cfg.fields.find((x) => x.name === box.dataset.field);
      if (f && this.excluded(f).length > 0) box.disabled = this.blocked(f);
    }
  }

  private render(): void {
    this.renderBar();
    this.renderRelated();
    this.body.replaceChildren();
    this.body.setAttribute("aria-busy", String(this.busy));
    if (this.mode === "view" && this.view === "history") {
      this.renderHistory();
      return;
    }
    if (this.mode === "view" && this.asOf) {
      const p = document.createElement("p");
      p.className = "rec-asof";
      const t = formatTime(this.asOf);
      p.append(icon(this.deleted ? "delete" : "history", "icon-sm"), document.createTextNode(this.deleted ? strings.deletedState(t) : strings.asOf(t)));
      this.body.append(p);
    }
    const dl = document.createElement("div");
    dl.className = "rec-fields";
    let group: string | undefined;
    for (const f of this.cfg.fields) {
      if (this.mode === "create" && f.readOnly) continue;
      if (f.group !== group) {
        // A heading over the fields of a group, a line after them.
        const h = document.createElement(f.group ? "h3" : "div");
        h.className = "rec-group";
        if (f.group) h.textContent = f.group;
        else h.setAttribute("role", "separator");
        dl.append(h);
      }
      group = f.group;
      const el = this.fieldEl(f);
      if (f.shownIf) {
        el.dataset.shownOf = f.name;
        el.hidden = !this.inUse(f);
      }
      dl.append(el);
    }
    // An invisible submit button lets Enter in a text field save.
    const submit = document.createElement("button");
    submit.type = "submit";
    submit.hidden = true;
    submit.tabIndex = -1;
    this.body.append(dl, submit);
  }

  /** "Code · Name" of the shown record, or "New: list": for messages. */
  get heading(): string {
    return this.titleText();
  }

  private titleText(): string {
    const { keyField, labelField } = this.cfg;
    return this.mode === "create" ? strings.newRecord(this.cfg.listTitle) : recordName(this.row, keyField, labelField);
  }

  /** The panel's accessible name: "Details", "Details (2/5)", or "New: list" (the bar shows no "Details"). */
  private barText(): string {
    if (this.mode === "create") return strings.newRecord(this.cfg.listTitle);
    const i = this.selectionIndex;
    return i < 0 ? strings.heading : strings.headingN(i + 1, this.selection.length);
  }

  /** Previous / next are offered: through the selection, or along the list. */
  private get navigable(): boolean {
    return this.selectionIndex >= 0 || this.cfg.navigation !== false;
  }

  // The bar: [↑][↓] 2/5 KEY ……… [history][edit][delete][share][⧉][✕] in view
  // mode (icon buttons, all but the arrows with a border); ✎ KEY (or "New:
  // list") ……… Save, Save for all, Cancel, [✕] while editing.
  private renderBar(): void {
    const title = this.barText();
    const name = this.titleText();
    this.setAttribute("aria-label", name && name !== title ? `${title}: ${name}` : title);
    const lead: HTMLElement[] = [];
    if (this.mode === "view") {
      if (this.navigable) {
        const prev = iconButton("keyboard_arrow_up", strings.previous);
        prev.addEventListener("click", () => this.navigate(-1));
        const next = iconButton("keyboard_arrow_down", strings.next);
        next.addEventListener("click", () => this.navigate(1));
        const i = this.selectionIndex;
        if (i >= 0) {
          prev.disabled = i === 0;
          next.disabled = i === this.selection.length - 1;
        }
        const nav = document.createElement("div");
        nav.className = "rec-nav";
        nav.append(prev, next);
        lead.push(nav);
        if (i >= 0) {
          const counter = document.createElement("span");
          counter.className = "rec-counter";
          counter.textContent = strings.counter(i + 1, this.selection.length);
          counter.title = strings.counterHint(i + 1, this.selection.length);
          lead.push(counter);
        }
      }
    }
    const keyValue = this.row?.[this.cfg.keyField];
    const key = keyValue === undefined || keyValue === null ? "" : rangeText(String(keyValue));
    if (this.mode === "view") this.titleEl.replaceChildren(document.createTextNode(key));
    else this.titleEl.replaceChildren(icon("edit_note", "icon-sm"), document.createTextNode(this.mode === "create" ? title : key));
    this.titleEl.title = name;

    const tools = document.createElement("div");
    tools.className = "rec-tools";
    if (this.mode === "view") {
      if (this.cfg.canHistory) {
        const inHistory = this.view === "history";
        const hist = iconButton("history", inHistory ? strings.backToDetails : strings.history, "g-icon-button rec-boxed");
        hist.classList.add("rec-history-toggle");
        hist.setAttribute("aria-pressed", String(inHistory));
        hist.addEventListener("click", () => this.setView(inHistory ? "fields" : "history"));
        tools.append(hist);
      }
      if (this.writable) {
        const edit = iconButton("edit", strings.edit, "g-icon-button rec-boxed rec-edit");
        edit.addEventListener("click", () => void this.edit());
        tools.append(edit);
      }
      if (this.cfg.canDelete && !this.asOf && !this.lockedBy(true)) {
        const del = iconButton("delete", strings.delete, "g-icon-button rec-boxed rec-delete");
        del.disabled = this.busy;
        del.addEventListener("click", () => void this.deleteRecord());
        tools.append(del);
      }
      if ((this.cfg.linkFor || this.cfg.scratchpad) && this.row) {
        const share = iconButton("share", strings.shareHint, "g-icon-button rec-boxed rec-share");
        share.setAttribute("aria-haspopup", "menu");
        const row = this.row;
        share.addEventListener("click", () => this.openShare(share, row));
        tools.append(share);
      }
      const actions = this.cfg.actions ?? [];
      if (actions.length > 0 && this.row && !this.asOf && !this.lockedBy(false) && this.cfg.source.action) {
        const more = iconButton("handyman", strings.functions, "g-icon-button rec-boxed rec-more");
        more.setAttribute("aria-haspopup", "menu");
        more.disabled = this.busy;
        const row = this.row;
        more.addEventListener("click", () =>
          openMenu(
            more,
            actions.map((a) => ({ label: a.title, icon: a.icon, run: () => void this.runAction(a, row) })),
            strings.functions,
          ),
        );
        tools.append(more);
      }
      if (this.cfg.popOut && this.row && !this.asOf) {
        const out = iconButton("open_in_new", strings.popOut, "g-icon-button rec-boxed rec-popout");
        const row = this.row;
        out.addEventListener("click", () => this.dispatchEvent(new CustomEvent("popout", { detail: { row } })));
        tools.append(out);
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
      tools.append(save);
      if (this.mode === "edit" && this.selectionIndex >= 0) {
        const all = iconButton("done_all", strings.saveAllHint(this.selection.length), "g-button rec-save-all", strings.saveAll);
        all.setAttribute("aria-busy", String(this.busy));
        all.disabled = this.busy;
        all.addEventListener("click", () => void this.saveAll());
        tools.append(all);
      }
      const cancel = iconButton("undo", `${strings.cancel} (Esc)`, "g-button rec-cancel", strings.cancel);
      cancel.addEventListener("click", () => this.cancelEdit());
      tools.append(cancel);
    }
    const close = iconButton("close", strings.close, "g-icon-button rec-boxed");
    close.addEventListener("click", () => this.close());
    tools.append(close);
    this.bar.replaceChildren(...lead, this.titleEl, tools);
  }

  // --- related lists ---

  private buildRelated(related: RelatedTab[]): HTMLElement {
    const section = document.createElement("section");
    section.className = "rec-related";
    section.setAttribute("aria-label", strings.related);
    section.hidden = true;
    const bar = document.createElement("div");
    bar.className = "rec-reltabs";
    bar.setAttribute("role", "group");
    bar.setAttribute("aria-label", strings.related);
    const uid = globalThis.crypto.getRandomValues(new Uint32Array(1))[0]!.toString(36).slice(0, 5);
    related.forEach((rel, i) => {
      // A disclosure styled as a tab: none is open at the start.
      const tab = document.createElement("button");
      tab.type = "button";
      tab.className = "rec-reltab";
      tab.setAttribute("aria-expanded", "false");
      tab.setAttribute("aria-controls", `rec-rel-${uid}-${i}`);
      const label = document.createElement("span");
      label.textContent = rel.title;
      const count = document.createElement("span");
      count.className = "rec-relcount";
      count.hidden = true;
      this.relatedCounts.push(count);
      tab.append(icon(rel.icon ?? "table_rows", "icon-sm"), label, count, icon("keyboard_arrow_down", "icon-sm rec-relcaret"));
      tab.addEventListener("click", () => this.toggleRelated(i));
      const panel = document.createElement("div");
      panel.className = "rec-relpanel";
      panel.id = `rec-rel-${uid}-${i}`;
      panel.setAttribute("role", "region");
      panel.setAttribute("aria-label", rel.title);
      panel.hidden = true;
      bar.append(tab);
      this.relatedTabs.push(tab);
      this.relatedPanels.push(panel);
      this.relatedShown.push("");
    });
    section.append(bar, ...this.relatedPanels);
    this.relatedEl = section;
    return section;
  }

  /** Opens related tab i (closing the open one), or closes it if it is the open one. */
  private toggleRelated(i: number): void {
    this.relatedOpen = this.relatedOpen === i ? -1 : i;
    this.renderRelated();
  }

  /**
   * The related lists: shown with a record in view mode (not as of a past
   * time, not with the history); the open tab is filled for the record.
   */
  private renderRelated(): void {
    const section = this.relatedEl;
    if (!section) return;
    const row = this.row;
    const visible = this.mode === "view" && this.view === "fields" && row !== undefined && this.asOf === undefined;
    section.hidden = !visible;
    const related = this.cfg.related ?? [];
    this.relatedTabs.forEach((tab, i) => {
      const open = i === this.relatedOpen;
      const title = related[i]?.title ?? "";
      tab.setAttribute("aria-expanded", String(open));
      tab.classList.toggle("rec-reltab-open", open);
      tab.title = open ? strings.relatedClose(title) : strings.relatedOpen(title);
      const caret = tab.querySelector(".rec-relcaret");
      if (caret) caret.textContent = open ? "keyboard_arrow_up" : "keyboard_arrow_down";
      this.relatedPanels[i]!.hidden = !open;
    });
    if (visible && this.countsOf !== row.id) {
      for (const el of this.relatedCounts) el.hidden = true;
      this.loadCounts(row);
    }
    const i = this.relatedOpen;
    if (!visible || i < 0 || this.relatedShown[i] === row.id) return;
    this.relatedShown[i] = row.id;
    related[i]?.show(this.relatedPanels[i]!, row);
  }

  /** Loads the counts of the related tabs for row, after countDelay. */
  private loadCounts(row: Row, delay = countDelay): void {
    const related = this.cfg.related ?? [];
    if (!related.some((r) => r.count) || this.asOf !== undefined) return;
    this.countsOf = row.id;
    clearTimeout(this.countTimer);
    this.countTimer = window.setTimeout(() => {
      related.forEach((rel, i) => {
        rel.count?.(row).then(
          (n) => {
            const el = this.relatedCounts[i]!;
            if (this.countsOf !== row.id) return; // another record meanwhile
            el.hidden = !n;
            el.textContent = n ? String(n) : "";
            el.title = n ? strings.relatedCount(rel.title, n) : "";
          },
          () => undefined, // the tab says so when it is opened
        );
      });
    }, delay);
  }

  /** What belongs to the shown record (its comments …) changed: loads the counts and, if shown, the history again. */
  refreshRelated(): void {
    if (!this.row || this.mode === "create") return;
    this.loadCounts(this.row, 0);
    this.history = undefined;
    if (this.mode === "view" && this.view === "history") void this.loadHistory();
  }

  private fieldEl(f: FieldDef): HTMLElement {
    const wrap = document.createElement("div");
    wrap.className = `rec-field rec-t-${f.type}`;
    wrap.dataset.name = f.name;
    const id = `rec-${f.name}-${Math.random().toString(36).slice(2, 7)}`;
    const label = document.createElement("label");
    label.className = "rec-label";
    label.htmlFor = id;
    label.textContent = fieldTitle(f);
    const tip = fieldTip(f);
    if (tip) label.title = tip;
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
      } else if (f.type === "codes") {
        const codes = toCodes(v);
        if (codes.length === 0) {
          out.textContent = "—";
          out.classList.add("rec-none");
        } else if (codesSummary(codes)) {
          // Many: "12 entries", which shows them all when clicked.
          const more = summaryChip(codes);
          more.setAttribute("aria-expanded", "false");
          more.addEventListener("click", () => out.replaceChildren(...codes.map((c) => codeChip(f, c))));
          out.append(more);
        } else out.append(...codes.map((c) => codeChip(f, c)));
        out.classList.add("rec-chips");
      } else if (isTable(f)) {
        const rows = tableRows(v);
        const columns = (f.fields ?? []).filter((sf) => !sf.hidden);
        if (rows.length === 0) {
          out.textContent = "—";
          out.classList.add("rec-none");
        } else if (f.type === "rows" && columns.length > 1) {
          out.append(viewTable(columns, rows));
        } else {
          // A row each: "de Kiste" (the language as a chip), "MPN:A-100"
          const ul = document.createElement("ul");
          ul.className = "rec-rows";
          for (const r of rows) {
            const li = document.createElement("li");
            if (f.type === "mltext") {
              const chip = document.createElement("span");
              chip.className = "rec-chip rec-lang";
              chip.textContent = String(r[mltextLang] ?? "");
              li.append(chip, document.createTextNode(String(r[mltextText] ?? "")));
            } else li.textContent = tableText(f, [r]);
            ul.append(li);
          }
          out.append(ul);
        }
      } else if (f.type === "condition" && typeof v === "string" && v !== "" && this.cfg.conditions) {
        out.textContent = formatValue(f, v, this.row);
        out.classList.add("rec-condition");
        const list = String(this.row?.[f.conditionOf ?? ""] ?? "");
        void this.cfg.conditions.text(list, v).then((t) => (out.textContent = t));
      } else {
        const loading = f.detailOnly === true && this.details !== undefined && !this.details.row;
        const text = loading ? "…" : f.mono && typeof v === "string" ? prettyJSON(v) : formatValue(f, v, this.row);
        if (f.mono && text && !loading) out.classList.add("rec-mono");
        const href = linkHref(f, v);
        if (href) {
          const a = document.createElement("a");
          a.href = href;
          a.target = "_blank";
          a.rel = "noopener noreferrer";
          a.textContent = text;
          out.append(a);
        } else out.textContent = text || "—";
        if (!text) out.classList.add("rec-none");
      }
      wrap.append(out);
      return wrap;
    }

    const err = this.errors[f.name] ?? "";
    const help = document.createElement("p");
    help.className = "rec-help";
    help.id = `${id}-help`;
    const helpText = err || helpOf(f);
    help.textContent = helpText;
    help.classList.toggle("rec-error", err !== "");
    help.hidden = helpText === "";
    if (isTable(f)) {
      wrap.classList.toggle("rec-invalid", err !== "");
      wrap.append(this.tableEditor(f, id, wrap, help), help);
      return wrap;
    }

    let control: HTMLElement;
    const v = this.values[f.name] ?? null;
    if (f.conditionOf) wrap.dataset.conditionOf = f.conditionOf;
    if (f.type === "condition" && this.cfg.conditions) {
      // The list may not be edited (it never changes): then the record's.
      const list = String(this.current(f.conditionOf ?? "") ?? "");
      control = list
        ? this.cfg.conditions.editor(list, typeof v === "string" && v !== "" ? v : null, (json) => this.setValue(f, json, wrap, help))
        : this.cfg.conditions.placeholder();
    } else if (f.type === "bool") {
      const box = document.createElement("input");
      box.type = "checkbox";
      box.className = "rec-check";
      box.checked = v === true;
      box.disabled = this.blocked(f);
      box.addEventListener("change", () => this.setValue(f, box.checked, wrap, help));
      control = box;
    } else if (f.type === "text") {
      const ta = document.createElement("textarea");
      ta.rows = 4;
      ta.value = v === null ? "" : String(v);
      if (f.maxLength) ta.maxLength = f.maxLength;
      ta.addEventListener("input", () => this.setValue(f, ta.value, wrap, help));
      control = ta;
    } else if (f.type === "choice" || f.type === "codes" || (f.fieldOf && this.cfg.listFields)) {
      const input = document.createElement("input");
      input.type = "text";
      input.autocomplete = "off";
      input.spellcheck = false;
      control = input;
    } else if (f.type === "date") {
      const input = document.createElement("input");
      input.type = "date";
      input.value = v === null ? "" : String(v);
      if (f.min) input.min = f.min;
      if (f.max) input.max = f.max;
      input.addEventListener("input", () => this.setValue(f, input.value || null, wrap, help));
      control = input;
    } else if (f.type === "datetime") {
      const input = document.createElement("input");
      input.type = "datetime-local";
      input.value = v === null ? "" : toLocalInput(String(v));
      input.addEventListener("input", () => this.setValue(f, fromLocalInput(input.value) || null, wrap, help));
      control = input;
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
        if (f.type === "code" || f.lowercase) {
          const pos = input.selectionStart;
          input.value = f.lowercase ? input.value.toLowerCase() : input.value.toUpperCase();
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
    const { targets } = this.cfg.source;
    if (f.type === "codes" && control instanceof HTMLInputElement) {
      this.codesEditor(f, box, control, wrap, help);
    } else if (f.type === "choice" && control instanceof HTMLInputElement) {
      attachChoices(
        box,
        control,
        () => this.choices(f),
        () => {
          const x = this.values[f.name];
          return x === null || x === undefined || x === "" ? null : String(x);
        },
        (value) => this.setValue(f, value, wrap, help),
      );
    } else if (f.fieldOf && this.cfg.listFields && control instanceof HTMLInputElement) {
      const lf = this.propertiesOf(String(this.current(f.fieldOf) ?? ""));
      attachChoices(
        box,
        control,
        () => (lf ? propertyChoices(lf) : []),
        () => {
          const x = this.values[f.name];
          return x === null || x === undefined || x === "" ? null : String(x);
        },
        (value) => this.setValue(f, value, wrap, help),
      );
    } else if (f.refersTo && targets && control instanceof HTMLInputElement) {
      attachLookup(
        box,
        control,
        (search, signal) => targets(f.name, search, signal),
        (code) => this.setValue(f, code, wrap, help),
      );
    }
    addTypeHint(f, box, control, f.type === "choice" || (f.fieldOf !== undefined && this.cfg.listFields !== undefined) || (f.refersTo !== undefined && targets !== undefined));
    wrap.append(box, help);
    return wrap;
  }

  /**
   * Makes input the editor of the codes field f in box: the codes as chips
   * (× or Backspace in the empty input removes one), and the input to add one,
   * with suggestions (the records it may name, or the values offered; All
   * if the field allows it). Enter or leaving the input adds what was typed.
   */
  private codesEditor(f: FieldDef, box: HTMLElement, input: HTMLInputElement, wrap: HTMLElement, help: HTMLElement): void {
    box.classList.add("rec-codes-edit");
    const chips = document.createElement("span");
    chips.className = "rec-chips";
    const upper = f.refersTo !== undefined;
    const codes = () => toCodes(this.values[f.name]);
    // A field naming properties of a list (fieldOf): those properties, keys included (match, queueBy).
    const lf = f.fieldOf && this.cfg.listFields ? this.propertiesOf(String(this.current(f.fieldOf) ?? "")) : undefined;
    const properties = (): Suggestion[] => (lf ? propertyChoices(lf, true) : []);
    const set = (next: string[]) => {
      this.setValue(f, next, wrap, help);
      renderChips();
    };
    const add = (raw: string) => {
      const c = upper ? raw.trim().toUpperCase() : raw.trim();
      if (c === "") return;
      // All stands alone: it replaces the codes, and a code replaces it.
      if (c === allCodes) set([allCodes]);
      else if (!codes().includes(c)) set([...codes().filter((x) => x !== allCodes), c]);
    };
    const renderChips = () => {
      // Many: "12 entries", which opens the picker.
      if (codesSummary(codes())) {
        const more = summaryChip(codes());
        more.setAttribute("aria-haspopup", "dialog");
        more.addEventListener("click", () => pick.click());
        chips.replaceChildren(more);
        return;
      }
      chips.replaceChildren(
        ...codes().map((c) => {
          const chip = codeChip(f, c);
          const x = document.createElement("button");
          x.type = "button";
          x.className = "rec-chip-x";
          x.tabIndex = -1;
          x.setAttribute("aria-label", strings.remove(codeText(c)));
          x.title = strings.remove(codeText(c));
          x.append(icon("close", "icon-sm"));
          x.addEventListener("click", () => {
            set(codes().filter((y) => y !== c));
            input.focus();
          });
          chip.append(x);
          return chip;
        }),
      );
    };
    input.addEventListener("input", () => {
      if (!upper) return;
      const pos = input.selectionStart;
      input.value = input.value.toUpperCase();
      input.setSelectionRange(pos, pos);
    });
    input.addEventListener("keydown", (ev) => {
      if (ev.defaultPrevented || ev.altKey || ev.ctrlKey || ev.metaKey) return;
      if (ev.key === "Enter" && input.value.trim() !== "") {
        ev.preventDefault(); // not a save: the code is added
        add(input.value);
        input.value = "";
      } else if (ev.key === "Backspace" && input.value === "" && codes().length > 0) {
        set(codes().slice(0, -1));
      }
    });
    input.addEventListener("change", () => {
      add(input.value);
      input.value = "";
    });
    const { targets } = this.cfg.source;
    attachMultiple(
      box,
      input,
      async (search, signal) => {
        const have = codes();
        const all: Suggestion[] = f.all && (search === "" || codeText(allCodes).toLowerCase().includes(search.toLowerCase())) ? [{ value: allCodes, label: codeText(allCodes) }] : [];
        let found: Suggestion[];
        if (f.refersTo && targets) found = (await targets(f.name, search, signal)).map((t) => ({ value: t.code, label: t.code, hint: t.name }));
        else if (f.fieldOf) {
          const s = search.toLowerCase();
          found = properties().filter((o) => s === "" || o.value.toLowerCase().includes(s) || o.label.toLowerCase().includes(s));
        } else {
          const s = search.toLowerCase();
          found = (f.options ?? [])
            .filter((o) => s === "" || o.value.toLowerCase().includes(s) || o.title.toLowerCase().includes(s))
            .map((o) => ({ value: o.value, label: o.value, hint: o.title }));
        }
        return [...all, ...found].map((x) => (have.includes(x.value) ? { ...x, disabled: true } : x));
      },
      add,
    );
    // The picker: everything that may be chosen, with checkboxes.
    const pick = iconButton("checklist", strings.pick(f.title), "g-icon-button rec-codes-pick");
    pick.addEventListener("click", () => {
      void pickCodes({
        title: f.title,
        selected: codes(),
        ...(f.all ? { all: true, allTitle: codeText(allCodes) } : {}),
        load: async (search, signal) => {
          if (f.refersTo) {
            const found = targets ? await targets(f.name, search, signal, maxPickTargets) : [];
            return { items: found.map((t) => ({ value: t.code, hint: t.name })), more: found.length >= maxPickTargets };
          }
          if (f.fieldOf) {
            const s = search.toLowerCase();
            const items = properties()
              .filter((o) => s === "" || o.value.toLowerCase().includes(s) || o.label.toLowerCase().includes(s))
              .map((o) => ({ value: o.value, hint: o.label }));
            return { items, more: false };
          }
          return { items: optionItems(f, search), more: false };
        },
      }).then((next) => {
        if (next) set(next);
        input.focus();
      });
    });
    renderChips();
    box.prepend(chips);
    box.append(pick);
  }

  /**
   * The editor of table f (rows, mltext): a line of inputs per row, one for
   * each sub-field, and a button at its end that removes the row; the "+"
   * after the column headings adds one. A sub-field that names records (the language
   * of a text) offers them as you type; yes/no is a checkbox, a choice a
   * list, a day the browser's date input. The first input gets id, for the
   * field's label.
   */
  private tableEditor(f: FieldDef, id: string, wrap: HTMLElement, help: HTMLElement): HTMLElement {
    const subs = f.fields ?? [];
    const rows = (): TableRow[] => {
      const v = this.values[f.name];
      return Array.isArray(v) ? (v as TableRow[]) : [];
    };
    const set = (next: TableRow[]) => this.setValue(f, next, wrap, help);
    const { targets } = this.cfg.source;

    const box = document.createElement("div");
    box.className = "rec-table";
    const table = document.createElement("table");
    const add = iconButton("add", strings.addRow, "g-button rec-row-button rec-row-add");
    const plus = document.createElement("th");
    plus.append(add);
    const head = document.createElement("tr");
    for (const sf of subs) {
      const th = document.createElement("th");
      th.scope = "col";
      th.className = `rec-t-${sf.type}`; // the width of its cells
      th.textContent = fieldTitle(sf);
      head.append(th);
    }
    head.append(plus);
    const thead = document.createElement("thead");
    thead.append(head);
    const tbody = document.createElement("tbody");
    table.append(thead, tbody);

    const input = (sf: FieldDef, r: TableRow, i: number): HTMLElement => {
      const cell = document.createElement("div");
      cell.className = "rec-input";
      const label = strings.cell(fieldTitle(sf), i + 1);
      const changed = (v: Scalar) => {
        r[sf.name] = v;
        set(rows());
      };
      // A property of a list (fieldOf), or a value of the property the row names (valueFor).
      const of = sf.fieldOf ?? subs.find((s) => s.name === sf.valueFor)?.fieldOf;
      const lf = of && this.cfg.listFields ? this.propertiesOf(String(this.current(of) ?? "")) : undefined;
      const target = sf.valueFor ? lf?.fields.find((x) => x.name === r[sf.valueFor!]) : undefined;
      const now = String(r[sf.name] ?? "");
      const choices: (() => Suggestion[]) | undefined =
        sf.fieldOf && this.cfg.listFields
          ? () => (lf ? propertyChoices(lf) : [])
          : target?.type === "choice"
            ? () => (target.options ?? []).filter((o) => !o.inactive || o.value === now).map((o) => ({ value: o.value, label: o.title }))
            : target?.type === "bool"
              ? () => [
                  { value: "true", label: strings.yes },
                  { value: "false", label: strings.no },
                ]
              : undefined;
      const lookup = target?.type === "code" && target.refersTo && lf?.targets ? lf.targets : undefined;
      let ctl: HTMLInputElement | HTMLTextAreaElement | HTMLSelectElement;
      if (choices) {
        const t = document.createElement("input");
        t.type = "text";
        t.autocomplete = "off";
        t.spellcheck = false;
        ctl = t;
      } else if (sf.type === "bool") {
        const b = document.createElement("input");
        b.type = "checkbox";
        b.className = "rec-check";
        b.checked = r[sf.name] === true;
        b.addEventListener("change", () => changed(b.checked));
        ctl = b;
      } else if (sf.type === "choice") {
        const s = document.createElement("select");
        const now = String(r[sf.name] ?? "");
        const options = (sf.options ?? []).filter((o) => !o.inactive || o.value === now);
        s.append(new Option("", ""), ...options.map((o) => new Option(o.title, o.value)));
        if (now && !options.some((o) => o.value === now)) s.append(new Option(now, now));
        s.value = now;
        s.addEventListener("change", () => changed(s.value));
        ctl = s;
      } else {
        const t = document.createElement(sf.type === "text" ? "textarea" : "input");
        if (t instanceof HTMLTextAreaElement) t.rows = 2;
        else {
          t.type = sf.type === "date" ? "date" : "text";
          t.autocomplete = "off";
          if (isNumeric(sf)) t.inputMode = "decimal";
          if (sf.type === "date") {
            if (sf.min) t.min = sf.min;
            if (sf.max) t.max = sf.max;
          }
        }
        t.spellcheck = sf.type === "string" || sf.type === "text";
        t.value = String(r[sf.name] ?? "");
        if (sf.maxLength) t.maxLength = sf.maxLength;
        if (sf.type === "code") t.classList.add("rec-code");
        t.addEventListener("input", () => {
          if (sf.type === "code" && t instanceof HTMLInputElement) {
            const pos = t.selectionStart;
            t.value = sf.lowercase ? t.value.toLowerCase() : t.value.toUpperCase();
            t.setSelectionRange(pos, pos);
          }
          changed(t.value);
        });
        ctl = t;
      }
      ctl.classList.add("rec-control");
      ctl.dataset.field = f.name;
      ctl.setAttribute("aria-label", label);
      cell.append(ctl);
      if (choices && ctl instanceof HTMLInputElement) {
        attachChoices(
          cell,
          ctl,
          choices,
          () => {
            const x = String(r[sf.name] ?? "");
            return x === "" ? null : x;
          },
          (v) => {
            if ((v ?? "") === String(r[sf.name] ?? "")) return;
            changed(v ?? "");
            // Another property: its value gets the editor of that property.
            const at = subs.findIndex((s) => s.valueFor === sf.name);
            if (at < 0) return;
            draw();
            tbody.rows[i]?.querySelectorAll<HTMLElement>(".rec-control")[at]?.focus();
          },
        );
        cell.classList.add("rec-hinted");
        cell.append(icon("arrow_drop_down", "rec-type-hint rec-caret"));
      } else if (lookup && target && ctl instanceof HTMLInputElement) {
        const text = ctl;
        attachLookup(
          cell,
          text,
          (search, signal) => lookup(target.name, search, signal),
          (code) => {
            text.value = code;
            changed(code);
          },
        );
        cell.classList.add("rec-hinted");
        cell.append(icon("arrow_drop_down", "rec-type-hint rec-caret"));
      } else if (sf.refersTo && targets && ctl instanceof HTMLInputElement) {
        const text = ctl;
        attachLookup(
          cell,
          text,
          (search, signal) => targets(`${f.name}.${sf.name}`, search, signal),
          (code) => {
            text.value = code;
            changed(code);
          },
        );
        cell.classList.add("rec-hinted");
        cell.append(icon("arrow_drop_down", "rec-type-hint rec-caret"));
      }
      return cell;
    };

    const draw = (focus?: number) => {
      tbody.replaceChildren(
        ...rows().map((r, i) => {
          const tr = document.createElement("tr");
          const td = document.createElement("td");
          const x = iconButton("close", strings.removeRow(i + 1), "g-button rec-row-button rec-row-remove");
          x.addEventListener("click", () => {
            const next = rows().filter((_, k) => k !== i);
            set(next);
            draw(Math.min(i, next.length - 1));
          });
          td.append(x);
          for (const sf of subs) {
            const cell = document.createElement("td");
            cell.className = `rec-t-${sf.type}`;
            cell.append(input(sf, r, i));
            tr.append(cell);
          }
          tr.append(td);
          return tr;
        }),
      );
      const controls = tbody.querySelectorAll<HTMLElement>(".rec-control");
      controls[0]?.setAttribute("id", id);
      if (wrap.classList.contains("rec-invalid")) controls.forEach((c) => c.setAttribute("aria-invalid", "true"));
      if (!help.hidden) controls.forEach((c) => c.setAttribute("aria-describedby", help.id));
      add.disabled = f.maxRows !== undefined && rows().length >= f.maxRows;
      if (rows().length === 0) add.id = id; // the label leads to "+" while there is no row
      else add.removeAttribute("id");
      if (focus === undefined) return;
      const row = tbody.rows[focus];
      (row?.querySelector<HTMLElement>(".rec-control") ?? add).focus();
    };
    add.addEventListener("click", () => {
      set([...rows(), emptyRow(f, rows())]);
      draw(rows().length - 1);
      // A Multi Language Text: the text, its language is set.
      if (f.type === "mltext" && rows().at(-1)?.[mltextLang]) tbody.rows[rows().length - 1]?.querySelectorAll<HTMLElement>(".rec-control")[1]?.focus();
    });
    draw();
    box.append(table);
    return box;
  }

  /**
   * The values of the choice field f: those it cannot get greyed out (for a
   * status, those its saved value may not change to). Inactive values only
   * while the record has one.
   */
  private choices(f: FieldDef): Suggestion[] {
    const options = f.options ?? [];
    const now = this.mode === "edit" ? toScalar(this.row?.[f.name]) : null;
    const current: Choice | undefined = now === null ? undefined : (choiceOf(f, now) ?? { value: String(now), title: String(now) });
    const allowed = f.initial ? (current ? [current.value, ...(f.transitions?.[current.value] ?? [])] : f.initial) : options.map((o) => o.value);
    const shown = options.filter((o) => o.value === current?.value || !o.inactive);
    if (current && !shown.some((o) => o.value === current.value)) shown.unshift(current);
    return shown.map((o) => ({ value: o.value, label: o.title, disabled: o.value !== current?.value && (o.inactive === true || !allowed.includes(o.value)) }));
  }

  /**
   * The properties of list for the fields that name one (fieldOf), if
   * loaded; else undefined, and they are loaded and those fields drawn again.
   */
  private propertiesOf(list: string): ListFields | undefined {
    const load = this.cfg.listFields;
    if (!list || !load) return undefined;
    if (this.listFieldsOf.has(list)) return this.listFieldsOf.get(list);
    if (!this.loadingFields.has(list)) {
      this.loadingFields.add(list);
      const done = (lf: ListFields | undefined) => {
        this.loadingFields.delete(list);
        this.listFieldsOf.set(list, lf);
        if (this.mode === "view") return;
        for (const x of this.cfg.fields) if (x.fieldOf || x.fields?.some((s) => s.fieldOf)) this.redrawField(x);
      };
      load(list).then(done, () => done(undefined));
    }
    return undefined;
  }

  /** Draws field f of the form again, as it is being edited. */
  private redrawField(f: FieldDef): void {
    this.querySelector<HTMLElement>(`.rec-field[data-name="${CSS.escape(f.name)}"]`)?.replaceWith(this.fieldEl(f));
  }

  /** Records an edit and checks it at once (shown when the field had an error, or on save). */
  private setValue(f: FieldDef, v: FieldValue, wrap: HTMLElement, help: HTMLElement): void {
    const before = this.values[f.name];
    this.values[f.name] = v;
    // Properties of another list: offered anew.
    if (before !== v) for (const x of this.cfg.fields) if (x.fieldOf === f.name || x.fields?.some((s) => s.fieldOf === f.name)) this.redrawField(x);
    if (f.type === "bool" || this.cfg.fields.some((x) => x.shownIf === f.name)) this.updateShown();
    // Conditions of another list: they start anew.
    const conditions = this.cfg.fields.filter((x) => x.conditionOf === f.name);
    if (conditions.length > 0 && before !== v) {
      for (const c of conditions) {
        this.values[c.name] = null;
        const old = this.querySelector<HTMLElement>(`.rec-field[data-condition-of="${CSS.escape(f.name)}"] [data-field="${CSS.escape(c.name)}"]`)?.closest(".rec-field");
        old?.replaceWith(this.fieldEl(c));
      }
    }
    if (this.errors[f.name] !== undefined) {
      const err = this.check(f, this.values[f.name] ?? null);
      if (err) this.errors[f.name] = err;
      else delete this.errors[f.name];
      wrap.classList.toggle("rec-invalid", err !== "");
      const control = wrap.querySelector(".rec-control");
      if (err) control?.setAttribute("aria-invalid", "true");
      else control?.removeAttribute("aria-invalid");
      help.textContent = err || helpOf(f);
      help.classList.toggle("rec-error", err !== "");
      help.hidden = help.textContent === "";
    }
  }

  /** The client-side check of one value: "" if fine, else the message. */
  private check(f: FieldDef, v: FieldValue): string {
    const r = strings.reasons;
    if (!this.inUse(f)) return ""; // not saved
    if (isTable(f)) return this.checkRows(f, v);
    if (v === true) {
      const both = this.excluded(f).filter((x) => this.current(x.name) === true);
      if (both.length > 0) return strings.notWith(both.map((x) => x.title).join(", "));
    }
    if (Array.isArray(v)) {
      for (const c of v as string[]) {
        if (c === allCodes && f.all) continue;
        if (f.maxLength && [...c].length > f.maxLength) return `${codeText(c)}: ${strings.tooLongN(f.maxLength)}`;
        if (f.pattern && !new RegExp(f.pattern).test(c)) return `${codeText(c)}: ${r.pattern!}`;
      }
      return "";
    }
    const text = typeof v === "string" ? (f.type === "text" ? v : v.trim()) : v;
    if (text === null || text === "" || (typeof text === "string" && text.trim() === "")) return f.required ? r.required! : "";
    if (typeof text === "string") {
      if (f.type === "number" || f.type === "int") {
        const n = parseNumberInput(f, text);
        if (n === undefined) return f.type === "int" ? r.integer! : r.number!;
        if (f.type === "int" && !/^-?\d+$/.test(String(n))) return r.integer!;
        if (f.positive && !(Number(n) > 0)) return r.notPositive!;
        if (f.decimals !== undefined && (String(n).split(".")[1]?.length ?? 0) > f.decimals) return strings.maxDecimals(f.decimals);
        if (f.min !== undefined && (compareDecimal(n, f.min) ?? 0) < 0) return strings.atLeast(formatValue(f, f.min));
        if (f.max !== undefined && (compareDecimal(n, f.max) ?? 0) > 0) return strings.atMost(formatValue(f, f.max));
        return "";
      }
      if (f.type === "date") {
        if (f.min && text < f.min) return strings.notBefore(formatValue(f, f.min));
        if (f.max && text > f.max) return strings.notAfter(formatValue(f, f.max));
        return "";
      }
      if (f.link && !linkHref(f, text)) return r.link!;
      const n = [...text].length;
      if (f.minLength && n < f.minLength) return strings.tooShortN(f.minLength);
      if (f.maxLength && n > f.maxLength) return strings.tooLongN(f.maxLength);
      if (f.pattern && !new RegExp(f.pattern).test(text)) return r.pattern!;
    }
    return "";
  }

  /** The client-side check of the rows of table f: the first problem, as "Row 2, Value: Required.". */
  private checkRows(f: FieldDef, v: FieldValue): string {
    const r = strings.reasons;
    const { rows, at } = rowsOut(f, v);
    if (rows.length === 0) return f.required ? r.required! : "";
    if (f.maxRows && rows.length > f.maxRows) return strings.maxRows(f.maxRows);
    const langs = new Set<string>();
    for (const [i, row] of rows.entries()) {
      const n = at[i]! + 1;
      for (const sf of f.fields ?? []) {
        const x = row[sf.name];
        if (x === undefined) {
          if (sf.required) return strings.rowError(n, sf.title, r.required!);
          continue;
        }
        const raw = (tableRows(v)[at[i]!] ?? {})[sf.name];
        const err = this.check(sf, isNumeric(sf) ? String(raw ?? "") : x);
        if (err) return strings.rowError(n, sf.title, err);
      }
      if (f.type === "mltext") {
        const lang = String(row[mltextLang] ?? "");
        if (langs.has(lang)) return strings.rowError(n, (f.fields ?? []).find((x) => x.name === mltextLang)?.title ?? mltextLang, strings.duplicateRow);
        langs.add(lang);
      }
    }
    return "";
  }

  /** The values that differ from the record (edit) or are set (create), ready to send. */
  private changed(): Record<string, FieldValue> {
    const out: Record<string, FieldValue> = {};
    for (const f of this.editable()) {
      // Removed by the server anyway while the field it depends on is no.
      if (!this.inUse(f)) continue;
      let v = this.values[f.name] ?? null;
      if (isTable(f)) {
        if (this.mode === "edit" && JSON.stringify(v) === JSON.stringify(this.initial[f.name] ?? null)) continue; // untouched
        const { rows } = rowsOut(f, v);
        if (this.mode === "create") {
          if (rows.length > 0) out[f.name] = rows;
        } else if (JSON.stringify(rows) !== JSON.stringify(rowsOut(f, toValue(f, this.row?.[f.name])).rows)) out[f.name] = rows.length > 0 ? rows : null;
        continue;
      }
      if (Array.isArray(v)) {
        if (this.mode === "create" || !sameValue(v, toValue(f, this.row?.[f.name]))) out[f.name] = v;
        continue;
      }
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
      this.problem(strings.fixFields);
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
      const { row, secret, completed } = await this.saveConfirmed(created ? { values } : { id: this.row!.id, version: this.row!.version ?? 0, values }, []);
      this.busy = false;
      this.history = undefined;
      this.row = row;
      this.mode = "view";
      this.render();
      this.dispatchEvent(new CustomEvent("saved", { detail: { row, created, completed } }));
      this.titleEl.focus();
      if (secret) await showSecret(strings.initialSecret, this.titleText(), secret);
    } catch (err) {
      this.busy = false;
      this.handleSaveError(err);
      this.render();
      this.focusFirstInvalid();
    }
  }

  /**
   * Saves req; where plausibility rules warn, asks the user and saves again
   * with them confirmed (and so on, if the save brings up new ones). Warnings
   * confirmed before (confirmed, which it adds to) are not asked again.
   * Rejects with DataError "cancelled" if the user does not confirm.
   */
  private saveConfirmed(req: SaveRequest, confirmed: string[]): Promise<SaveResult> {
    return saveConfirmed(this.cfg.source, req, confirmed);
  }

  /**
   * Save for all: the fields changed in the shown record go to every
   * selected record, each saved with the version the list showed. The shown
   * one goes first, so the server's objections show at its fields; the
   * others follow one by one, and what failed is listed.
   */
  private async saveAll(): Promise<void> {
    if (this.mode !== "edit" || this.busy || !this.row || this.selectionIndex < 0) return;
    this.errors = {};
    for (const f of this.editable()) {
      const err = this.check(f, this.values[f.name] ?? null);
      if (err) this.errors[f.name] = err;
    }
    if (Object.keys(this.errors).length > 0) {
      this.problem(strings.fixFields);
      this.render();
      this.focusFirstInvalid();
      return;
    }
    const values = this.changed();
    if (Object.keys(values).length === 0) {
      this.mode = "view";
      this.render();
      return;
    }
    const shown = this.row;
    const all = this.selection.length;
    const others = this.selection.filter((r) => r.id !== shown.id);
    const titles = this.cfg.fields.filter((f) => f.name in values).map((f) => fieldTitle(f));
    if (!window.confirm(strings.saveAllConfirm(all, titles.join(", "), this.cfg.keepsHistory))) return;
    this.busy = true;
    this.renderBar();
    let first: Row;
    // Warnings confirmed for one record count for all.
    const confirmed: string[] = [];
    try {
      first = (await this.saveConfirmed({ id: shown.id, version: shown.version ?? 0, values }, confirmed)).row;
    } catch (err) {
      this.busy = false;
      this.handleSaveError(err);
      this.render();
      this.focusFirstInvalid();
      return;
    }
    const rows: Row[] = [first];
    this.noteVersion(first);
    const failed: { ref: SelectionRef; error: unknown }[] = [];
    for (const ref of others) {
      try {
        const version = ref.version ?? (await this.cfg.source.row(ref.id)).version ?? 0;
        const { row } = await this.saveConfirmed({ id: ref.id, version, values }, confirmed);
        rows.push(row);
        this.noteVersion(row);
      } catch (error) {
        failed.push({ ref, error });
      }
    }
    this.busy = false;
    this.history = undefined;
    this.row = first;
    this.mode = "view";
    this.render();
    // Success is the host's to report ("savedall"), in the message bar.
    if (failed.length > 0) {
      const list = failed.map(({ ref, error }) => strings.notSaved(ref.label || ref.id, saveProblem(error))).join(", ");
      this.problem(strings.savedSome(rows.length, all, list));
    }
    this.dispatchEvent(new CustomEvent("savedall", { detail: { rows, failed } }));
    this.titleEl.focus();
  }

  private handleSaveError(err: unknown): void {
    if (!(err instanceof DataError)) {
      this.problem(strings.failed);
      return;
    }
    switch (err.code) {
      case "cancelled":
        return;
      case "invalid": {
        const fields = (err.details.fields ?? {}) as Record<string, string>;
        // Plausibility rules: their messages, at their fields or for the record.
        const rules = (err.details.rules ?? []) as RuleViolation[];
        const ruleMessage = new Map<string, string>();
        const general: string[] = [];
        for (const r of rules) {
          const shown = r.fields.filter((name) => this.cfg.fields.some((x) => x.name === name));
          if (shown.length === 0) general.push(r.message);
          for (const name of shown) ruleMessage.set(name, ruleMessage.has(name) ? `${ruleMessage.get(name)!} ${r.message}` : r.message);
        }
        for (const [name, reason] of Object.entries(fields)) {
          if (name === "") continue;
          const why = (reason === "rule" ? ruleMessage.get(name) : undefined) ?? strings.reasons[reason] ?? strings.reasons.invalid!;
          // A sub-field of a row: "folded.1.heightMm", shown at the table.
          const t = this.cfg.fields.find((x) => isTable(x) && name.startsWith(`${x.name}.`));
          if (t) {
            const [i, sub] = name.slice(t.name.length + 1).split(".");
            const sf = t.fields?.find((x) => x.name === sub);
            const n = (rowsOut(t, this.values[t.name] ?? null).at[Number(i)] ?? Number(i)) + 1;
            this.errors[t.name] ??= strings.rowError(n, sf?.title ?? sub ?? "", reason === "duplicate" ? strings.duplicateRow : why);
            continue;
          }
          this.errors[name] = why;
        }
        if (general.length > 0) this.problem(general.join(" "));
        else this.problem(fields[""] === "rejected" ? strings.rejected : strings.fixFields);
        return;
      }
      case "versionConflict": {
        this.problem(strings.conflict, { label: strings.reload, run: () => void this.reload() });
        return;
      }
      case "notFound":
        this.problem(strings.notFound);
        return;
      case "forbidden":
        this.problem(strings.forbidden);
        return;
      case "locked":
        this.problem(strings.locked);
        return;
      case "network":
        this.problem(strings.network);
        return;
      default:
        this.problem(strings.failed);
    }
  }

  // --- actions ---

  /**
   * Runs action a on row (after its question, if it has one), and shows the
   * secret it gives. An action with a dialog asks for its parameters first,
   * and again with the errors where the server refuses them.
   */
  private async runAction(a: RecordAction, row: Row): Promise<void> {
    const run = this.cfg.source.action;
    if (!run || this.busy || this.mode !== "view") return;
    const name = this.titleText();
    const dialog = a.dialog ? this.cfg.dialogs?.[a.dialog] : undefined;
    const load = this.cfg.source.actionData;
    if (a.dialog && (!dialog || !load)) return;
    if (a.confirm && !window.confirm(a.confirm.replace("%s", name))) return;
    this.busy = true;
    this.renderBar();
    try {
      let result;
      if (dialog && load) {
        const data = await load(a.name, row.id);
        this.busy = false;
        this.renderBar();
        let params: unknown;
        let errors: Record<string, string> | undefined;
        for (;;) {
          params = await dialog({ heading: a.title, record: name, data, ...(errors ? { params, errors } : {}) });
          if (params === undefined) return;
          this.busy = true;
          this.renderBar();
          try {
            result = await run(a.name, row.id, row.version ?? 0, params);
            break;
          } catch (err) {
            if (!(err instanceof DataError && err.code === "invalid")) throw err;
            errors = (err.details.fields as Record<string, string> | undefined) ?? {};
            this.busy = false;
            this.renderBar();
          }
        }
      } else result = await run(a.name, row.id, row.version ?? 0);
      const { row: saved, secret, completed, report } = result;
      const message = report ? strings.actionReport(a.title, name, report) : strings.actionDone(a.title, name);
      this.busy = false;
      this.history = undefined;
      if (!saved) {
        // The record left the list with the action.
        this.dispatchEvent(new CustomEvent("left", { detail: { row, message, completed } }));
        return;
      }
      this.show(saved);
      if (dialog) this.cfg.related?.[this.relatedOpen]?.refresh?.();
      this.dispatchEvent(new CustomEvent("saved", { detail: { row: saved, created: false, message, completed } }));
      if (secret) await showSecret(a.title, name, secret);
    } catch (err) {
      this.busy = false;
      this.renderBar();
      if (err instanceof DataError && err.code === "versionConflict")
        this.problem(dialog ? strings.actionConflict : strings.conflict, { label: strings.reload, run: () => void this.reload() });
      else if (err instanceof DataError && (err.code === "forbidden" || err.code === "locked" || err.code === "notFound" || err.code === "network"))
        this.problem(err.code === "forbidden" ? strings.forbidden : err.code === "locked" ? strings.locked : err.code === "notFound" ? strings.notFound : strings.network);
      else this.problem(actionRefusal(err) ?? strings.actionFailed);
    }
  }

  // --- delete ---

  private async deleteRecord(): Promise<void> {
    const row = this.row;
    if (!row || this.busy || this.mode !== "view" || this.asOf) return;
    if (!window.confirm(strings.deleteConfirm(this.titleText(), this.cfg.keepsHistory))) return;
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
        this.problem(strings.deleteFailed);
        return;
      }
      switch (err.code) {
        case "inUse": {
          const uses = ((err.details.uses ?? []) as Use[]).map((u) => `${u.title} (${u.count})`).join(", ");
          const activeField = this.cfg.fields.find((f) => f.name === "active" && f.type === "bool" && !f.readOnly);
          const offer = this.writable && activeField !== undefined && row.active === true;
          this.problem(strings.inUse(uses), offer ? { label: strings.deactivate, run: () => void this.deactivate() } : undefined);
          return;
        }
        case "versionConflict":
          this.problem(strings.deleteConflict, { label: strings.reload, run: () => void this.reload() });
          return;
        case "locked":
          this.problem(strings.lockedDelete);
          return;
        case "lastAdmin":
          this.problem(strings.lastAdminDelete);
          return;
        case "notFound":
          this.problem(strings.notFound);
          return;
        case "forbidden":
          this.problem(strings.forbidden);
          return;
        case "network":
          this.problem(strings.network);
          return;
        default:
          this.problem(strings.deleteFailed);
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
      const { row: saved } = await this.cfg.source.save({ id: row.id, version: row.version ?? 0, values: { active: false } });
      this.busy = false;
      this.history = undefined;
      this.row = saved;
      this.render();
      this.dispatchEvent(new CustomEvent("saved", { detail: { row: saved, created: false, deactivated: true } }));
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
      const [result, extra] = await Promise.all([this.cfg.source.history(id), this.cfg.events?.(id)]);
      next = { id, result: extra?.more ? { ...result, more: true } : result, events: extra?.events ?? [] };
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
    const changes = entries.map((e, i) => this.historyChanges(e, entries[i + 1]));
    // What was deleted with the record is not listed one by one.
    const deletedAt = entries[0]?.op === "delete" ? Date.parse(entries[0].changedAt) : NaN;
    const events = (h.events ?? []).filter((ev) => !(ev.op === "delete" && Date.parse(ev.at) === deletedAt));

    // The filter, find as you type: the fields that changed somewhere in the
    // history, in the form's order (and the one chosen before, for another
    // record). Empty: all changes.
    const changed = new Set(changes.flatMap((c) => c.items.map((x) => x.name)));
    const options: Suggestion[] = [{ value: "", label: strings.historyAll }];
    for (const f of this.cfg.fields) {
      if (changed.has(f.name) || f.name === this.historyField) options.push({ value: f.name, label: f.title });
    }
    for (const n of changed) {
      if (!this.cfg.fields.some((f) => f.name === n)) options.push({ value: n, label: n }); // redacted, not a field
    }
    const input = document.createElement("input");
    input.type = "text";
    input.id = `rec-hist-field-${Math.random().toString(36).slice(2, 7)}`;
    input.className = "rec-control";
    input.autocomplete = "off";
    input.spellcheck = false;
    input.placeholder = strings.historyAll;
    const label = document.createElement("label");
    label.htmlFor = input.id;
    label.textContent = strings.historyField;
    const inputBox = document.createElement("div");
    inputBox.className = "rec-input rec-hinted";
    inputBox.append(input, icon("arrow_drop_down", "rec-type-hint rec-caret"));
    const filter = document.createElement("div");
    filter.className = "rec-hist-filter";
    filter.append(label, inputBox);

    const box = document.createElement("div");
    const draw = () => {
      const field = this.historyField;
      const list = document.createElement("ol");
      list.className = "rec-history";
      // The record's changes and the events, newest first; with a field
      // chosen only the changes of that field.
      const shown = field === "" ? events : [];
      let next = 0;
      entries.forEach((e, i) => {
        const c = changes[i]!;
        if (field !== "" && !c.items.some((x) => x.name === field)) return;
        const at = Date.parse(e.changedAt);
        while (next < shown.length && Date.parse(shown[next]!.at) > at) list.append(eventItem(shown[next++]!, this.cfg.openLog));
        list.append(this.historyItem(e, c, field));
      });
      for (const ev of shown.slice(next)) list.append(eventItem(ev, this.cfg.openLog));
      box.replaceChildren(list.childElementCount > 0 ? list : note(strings.historyNone));
    };
    attachChoices(
      inputBox,
      input,
      () => options,
      () => this.historyField || null,
      (value) => {
        if ((value ?? "") === this.historyField) return;
        this.historyField = value ?? "";
        draw();
      },
    );
    draw();
    this.body.replaceChildren(filter, box);
    if (h.result.more) this.body.append(note(strings.historyMore));
  }

  /**
   * The changes of entry e: against prev, the entry before it (older), or
   * all values for the first one (first). None for a delete.
   */
  private historyChanges(e: HistoryEntry, prev: HistoryEntry | undefined): HistoryChanges {
    const first = !prev || e.op === "create";
    const items: HistoryChange[] = [];
    if (e.op === "delete") return { first, items };
    for (const f of this.cfg.fields) {
      if (storeFields.has(f.name)) continue; // the entry says when, and which version
      const now = historyText(f, e.row);
      if (first) {
        if (now !== "") items.push({ name: f.name, title: f.title, now });
      } else {
        const before = historyText(f, prev.row);
        if (before !== now) items.push({ name: f.name, title: f.title, before, now });
      }
    }
    for (const name of e.redacted ?? []) {
      const f = this.cfg.fields.find((x) => x.name === name);
      items.push({ name, title: f?.title ?? name, now: strings.notRecorded });
    }
    return { first, items };
  }

  /** One change, with its changes c; with field, only the change of that field. */
  private historyItem(e: HistoryEntry, c: HistoryChanges, field: string): HTMLElement {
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
    head.append(op, when, who);
    if (e.workflowRun) {
      const run = document.createElement("span");
      run.className = "rec-hist-who";
      run.textContent = strings.run(e.workflowRun);
      head.append(run);
    }
    const ver = document.createElement("span");
    ver.className = "rec-hist-ver";
    ver.textContent = `v${e.version}`;
    ver.title = strings.versionN(e.version);
    head.append(ver);
    appendLogLink(head, e.requestId, this.cfg.openLog);
    li.append(head);
    if (e.op === "delete") return li;

    const dl = document.createElement("dl");
    dl.className = "rec-hist-changes";
    for (const x of c.items) {
      if (field === "" || x.name === field) appendChange(dl, x.title, x.before, x.now);
    }
    if (dl.childElementCount > 0) li.append(dl);
    else if (!c.first) {
      const p = document.createElement("p");
      p.className = "rec-help";
      p.textContent = strings.noChanges;
      li.append(p);
    }
    return li;
  }

  /** Loads the record again, dropping unsaved changes. */
  async reload(): Promise<void> {
    if (!this.row || this.deleted) return;
    try {
      const row = await this.cfg.source.row(this.row.id, this.asOf);
      this.show(row);
      this.cfg.related?.[this.relatedOpen]?.refresh?.();
      this.dispatchEvent(new CustomEvent("reloaded", { detail: { row } }));
    } catch (err) {
      this.problem(err instanceof DataError && err.code === "notFound" ? strings.notFound : strings.loadFailed);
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

  /** The Share menu of row, under its button. */
  private openShare(anchor: HTMLElement, row: Row): void {
    const entries: MenuEntry[] = [];
    if (this.cfg.linkFor) entries.push({ label: strings.getLink, icon: "link", run: () => void this.copyLink(row.id) });
    const pad = this.cfg.scratchpad;
    if (pad) {
      entries.push(
        { label: strings.addToScratchpad, icon: "keep", run: () => pad(row, false) },
        { label: strings.addWithRemark, icon: "edit_note", run: () => pad(row, true) },
      );
    }
    openMenu(anchor, entries, strings.share);
  }

  /**
   * Get link: copies the link of record id. The host shows the outcome, with
   * the link, in its message bar ("message"); where the browser refuses to
   * copy, the link is there to copy by hand.
   */
  private async copyLink(id: string): Promise<void> {
    const url = this.cfg.linkFor?.(id);
    if (!url) return;
    const copied = await copyText(url);
    this.dispatchEvent(
      new CustomEvent("message", { detail: copied ? { kind: "ok", text: strings.linkCopied, link: url } : { kind: "info", text: strings.linkManual, link: url } }),
    );
  }

  /** To the previous / next record: through the selection while the shown one is in it. */
  private navigate(dir: 1 | -1): void {
    if (!this.navigable) return;
    const inSelection = this.selectionIndex >= 0;
    const ref = this.selectionNeighbor(dir);
    if (inSelection && !ref) return; // at the end of the selection
    if (!this.confirmDiscard()) return;
    this.dispatchEvent(new CustomEvent("navigate", { detail: ref ? { dir, ref: { ...ref } } : { dir } }));
  }

  private onKey(ev: KeyboardEvent): void {
    // The related lists have keys of their own (Escape, Alt+arrows in their grid).
    if (this.relatedEl?.contains(ev.target as Node)) return;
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

  /** Reports a problem to the host ("problem"); the fields show their own. */
  private problem(text: string, action?: { label: string; run: () => void }): void {
    this.dispatchEvent(new CustomEvent("problem", { detail: { message: text, ...(action ? { action } : {}) } }));
  }

  private focusFirst(): void {
    this.body.querySelector<HTMLElement>(".rec-control")?.focus();
  }

  private focusFirstInvalid(): void {
    (this.body.querySelector<HTMLElement>(".rec-invalid .rec-control") ?? this.titleEl).focus();
  }
}

/** A technical text for reading: JSON indented, a query line ("?…") before it kept; anything else as it is. */
function prettyJSON(text: string): string {
  const cut = text.startsWith("?") ? text.indexOf("\n") + 1 : 0;
  try {
    return text.slice(0, cut) + JSON.stringify(JSON.parse(text.slice(cut)), null, 2);
  } catch {
    return text;
  }
}

/** "Code · Name" of row; a name in several languages (Multi Language Text) in the content language. */
export function recordName(row: Row | undefined, keyField: string, labelField: string): string {
  const key = row?.[keyField];
  return [typeof key === "string" ? rangeText(key) : key, mltextShown(row?.[labelField])].filter((x) => x !== undefined && x !== null && x !== "").join(" · ");
}

/**
 * Saves req with source; where plausibility rules warn, asks the user and
 * saves again with them confirmed (and so on, if the save brings up new
 * ones). Warnings confirmed before (confirmed, which it adds to) are not
 * asked again. Rejects with DataError "cancelled" if the user does not
 * confirm.
 */
export async function saveConfirmed(source: DataSource, req: SaveRequest, confirmed: string[]): Promise<SaveResult> {
  for (;;) {
    try {
      return await source.save(confirmed.length > 0 ? { ...req, confirmed: [...confirmed] } : req);
    } catch (err) {
      if (!(err instanceof DataError) || err.code !== "warnings") throw err;
      const rules = ((err.details.rules ?? []) as RuleViolation[]).filter((r) => !confirmed.includes(r.code));
      if (rules.length === 0) throw err;
      if (!window.confirm(strings.warnings(rules.map((r) => r.message)))) throw new DataError("cancelled");
      confirmed.push(...rules.map((r) => r.code));
    }
  }
}

/** Why the server refused an action ("invalid"), from the reason of its first field; undefined for other errors. */
export function actionRefusal(err: unknown): string | undefined {
  if (!(err instanceof DataError) || err.code !== "invalid") return undefined;
  const reason = Object.values((err.details.fields ?? {}) as Record<string, string>)[0];
  return reason === undefined ? undefined : (strings.reasons[reason] ?? strings.reasons.invalid);
}

/** Why saving one of several records failed, in a few words. */
function saveProblem(err: unknown): string {
  const code = err instanceof DataError ? err.code : "";
  if (code === "invalid" && Object.values((err as DataError).details.fields ?? {}).includes("transition")) return strings.why.transition!;
  return strings.why[code] ?? strings.why.other!;
}

/** The fields the store manages (list.standardFields): not changes of their own in the history. Other read-only fields are, e.g. those only YaWMS writes. */
const storeFields = new Set(["createdAt", "updatedAt", "version"]);

/** The properties of lf that can be set (or, with keys, also those set only at creation), by title (with the name where two have the same). */
function propertyChoices(lf: ListFields, keys = false): Suggestion[] {
  const fields = lf.fields.filter((f) => !f.readOnly && (keys || !f.immutable) && f.type !== "condition");
  const titles = new Map<string, number>();
  for (const f of fields) titles.set(f.title, (titles.get(f.title) ?? 0) + 1);
  return fields.map((f) => ({ value: f.name, label: (titles.get(f.title) ?? 0) > 1 ? `${f.title} (${f.name})` : f.title, hint: f.name }));
}

/** "user:anna" → "anna", "system:dad" → "System", "workflow:X" → "Workflow X"; others as they are. */
function actorName(actor: string): string {
  if (actor.startsWith("user:")) return actor.slice(5);
  if (actor.startsWith("system:")) return strings.system;
  if (actor.startsWith("workflow:")) return strings.workflow(actor.slice(9));
  return actor;
}

/** An event of the history: something that belongs to the record was added or deleted. */
function eventItem(ev: RecordEvent, openLog: RecordConfig["openLog"]): HTMLElement {
  const li = document.createElement("li");
  li.className = `rec-hist rec-hist-${ev.op} rec-hist-event`;
  const head = document.createElement("div");
  head.className = "rec-hist-head";
  const op = document.createElement("span");
  op.className = "rec-hist-op";
  op.textContent = ev.title;
  const when = document.createElement("time");
  when.dateTime = ev.at;
  when.textContent = formatTime(ev.at);
  const who = document.createElement("span");
  who.className = "rec-hist-who";
  who.textContent = actorName(ev.by);
  who.title = ev.by;
  head.append(op, when, who);
  appendLogLink(head, ev.requestId, openLog);
  const body = document.createElement("p");
  body.className = "rec-hist-text";
  if (ev.href) {
    const a = document.createElement("a");
    a.href = ev.href;
    a.target = "_blank";
    a.rel = "noopener";
    a.textContent = ev.text;
    body.append(a);
  } else {
    body.textContent = ev.text;
  }
  li.append(head, body);
  return li;
}

/** A field's change in a history entry: before is missing for the first entry. */
interface HistoryChange {
  name: string;
  title: string;
  before?: string;
  now: string;
}

/** The changes of a history entry; first: all values, not a comparison. */
interface HistoryChanges {
  first: boolean;
  items: HistoryChange[];
}

/** Adds the link to the log entry of a change, if the role may see it and it can open. */
function appendLogLink(head: HTMLElement, requestId: string | undefined, openLog: RecordConfig["openLog"]): void {
  if (!requestId || !openLog) return;
  const b = document.createElement("button");
  b.type = "button";
  b.className = "link-button rec-hist-log";
  b.textContent = strings.showLog;
  b.title = strings.showLogTip;
  b.addEventListener("click", () => openLog(requestId));
  head.append(b);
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

/** "12 entries" for many codes, as a button chip; all of them as its tooltip. */
function summaryChip(codes: readonly string[]): HTMLButtonElement {
  const b = document.createElement("button");
  b.type = "button";
  b.className = "rec-chip rec-chip-more";
  b.textContent = codesSummary(codes);
  b.title = codes.map(codeText).join(", ");
  return b;
}

/** One code of a codes field as a chip; its title (of the values offered), if any, as tooltip. */
function codeChip(f: FieldDef, code: string): HTMLElement {
  const chip = document.createElement("span");
  chip.className = "rec-chip";
  const text = document.createElement("span");
  text.textContent = codeText(code);
  chip.append(text);
  const title = f.options?.find((o) => o.value === code)?.title;
  if (title) chip.title = title;
  return chip;
}

/** The codes of a value: [] for none; a single code (e.g. preset from a related list) as a list of one. */
function toCodes(v: unknown): string[] {
  if (Array.isArray(v)) return v.map(String);
  return v === undefined || v === null || v === "" ? [] : [String(v)];
}

/** A value of field f as the record form keeps it: codes as a list, the rest as a scalar. */
function toValue(f: FieldDef, v: unknown): FieldValue {
  if (isTable(f)) return tableRows(v).map((r) => Object.fromEntries((f.fields ?? []).map((sf) => [sf.name, toScalar(r[sf.name])])));
  return f.type === "codes" ? toCodes(v) : toScalar(v);
}

/**
 * The rows of a table field to read: a column per sub-field shown, under its
 * title (with the unit, so a number shows without it); yes/no as a tick.
 */
function viewTable(columns: FieldDef[], rows: Record<string, unknown>[]): HTMLTableElement {
  const table = document.createElement("table");
  table.className = "rec-view-table";
  const head = document.createElement("tr");
  for (const sf of columns) {
    const th = document.createElement("th");
    th.scope = "col";
    th.textContent = fieldTitle(sf);
    if (isNumeric(sf)) th.classList.add("rec-vt-num");
    head.append(th);
  }
  const thead = document.createElement("thead");
  thead.append(head);
  const tbody = document.createElement("tbody");
  for (const r of rows) {
    const tr = document.createElement("tr");
    for (const sf of columns) {
      const td = document.createElement("td");
      const x = r[sf.name];
      if (sf.type === "bool") {
        td.classList.add("rec-vt-bool");
        const said = document.createElement("span");
        said.className = "visually-hidden";
        said.textContent = x === true ? strings.yes : strings.no;
        if (x === true) td.append(icon("check"));
        td.append(said);
      } else if (isNumeric(sf)) {
        td.classList.add("rec-vt-num");
        td.textContent = numberText(sf, x);
      } else {
        if (sf.type === "code") td.classList.add("rec-vt-code");
        td.textContent = x === null || x === undefined ? "" : formatValue(sf, x);
      }
      tr.append(td);
    }
    tbody.append(tr);
  }
  table.append(thead, tbody);
  return table;
}

/** Whether f is a table: its value rows of sub-fields (rows, mltext). */
function isTable(f: FieldDef): boolean {
  return f.type === "rows" || f.type === "mltext";
}

/**
 * The rows of table f as the editor keeps them: the text of each input
 * (numbers in the preferred unit). An empty Multi Language Text gets a row
 * in the content language, ready to type.
 */
function inputRows(f: FieldDef, v: FieldValue): TableRow[] {
  const text = (sf: FieldDef, x: unknown): Scalar => (sf.type === "bool" ? x === true : isNumeric(sf) ? numberInput(sf, x) : String(x ?? ""));
  const rows: TableRow[] = tableRows(v).map((r) => Object.fromEntries((f.fields ?? []).map((sf) => [sf.name, text(sf, r[sf.name])])));
  if (rows.length === 0 && f.type === "mltext") rows.push(emptyRow(f, []));
  return rows;
}

/** A new row of table f: empty; for a Multi Language Text in the content language, unless a row has it. */
function emptyRow(f: FieldDef, rows: readonly TableRow[]): TableRow {
  const row: TableRow = Object.fromEntries((f.fields ?? []).map((sf) => [sf.name, sf.type === "bool" ? false : ""]));
  const lang = contentLanguage();
  if (f.type === "mltext" && !rows.some((r) => r[mltextLang] === lang)) row[mltextLang] = lang;
  return row;
}

/**
 * The rows of table f to send: the values trimmed, numbers parsed, empty
 * values and "no" left out (a row stores only yes); rows without any value
 * (a Multi Language Text: without a text) dropped. at: the position of each
 * in v.
 */
function rowsOut(f: FieldDef, v: FieldValue): { rows: TableRow[]; at: number[] } {
  const rows: TableRow[] = [];
  const at: number[] = [];
  for (const [i, r] of tableRows(v).entries()) {
    const row: TableRow = {};
    for (const sf of f.fields ?? []) {
      let x = toScalar(r[sf.name]);
      if (typeof x === "string") {
        if (sf.type !== "text") x = x.trim();
        if (x.trim() === "") continue;
        if (isNumeric(sf)) x = parseNumberInput(sf, x) ?? x;
      }
      if (x !== null && x !== false) row[sf.name] = x;
    }
    const empty = f.type === "mltext" ? row[mltextText] === undefined : Object.keys(row).length === 0;
    if (empty) continue;
    rows.push(row);
    at.push(i);
  }
  return { rows, at };
}

/** The value of f in row as the history shows it: a Multi Language Text in every language. */
function historyText(f: FieldDef, row: Row): string {
  return f.type === "mltext" ? tableText(f, row[f.name]) : formatValue(f, row[f.name], row);
}

/** What the help line under the input of f says while it has no error. */
function helpOf(f: FieldDef): string {
  return f.description || (f.type === "code" && !f.refersTo && !f.lowercase ? strings.codeHint : "");
}

/** Whether two values of the form are the same (lists: the same codes in the same order). */
function sameValue(a: FieldValue, b: FieldValue): boolean {
  if (Array.isArray(a) || Array.isArray(b)) return JSON.stringify(a) === JSON.stringify(b);
  return a === b;
}

function toScalar(v: unknown): Scalar {
  if (v === undefined || v === null) return null;
  if (typeof v === "string" || typeof v === "number" || typeof v === "boolean") return v;
  return String(v);
}

customElements.define("yawms-record", YawmsRecord);

/** The icons of the field types: what a field takes, shown in its empty input. */
const typeIcons: Partial<Record<FieldDef["type"], string>> = {
  string: "text_fields",
  text: "notes",
  code: "key", // a business key; "tag" (#) is for numbers
  number: "tag",
  int: "tag",
};

/**
 * Whether a number input of f takes decimals: a number with decimals, or a
 * whole number of a unit that is shown in a larger one (mm typed in cm).
 */
function takesDecimals(f: FieldDef): boolean {
  if (f.type === "number" && f.decimals !== 0) return true;
  if (!f.unit) return false;
  const one = convert(1, f.unit, fieldUnit(f));
  return one !== undefined && !/^-?\d+$/.test(one.value);
}

/**
 * Adds to the input box of f an icon of what it takes: a selection (a choice
 * or a reference) always shows the caret of a list; other inputs show the
 * icon of their type while they are empty. Dates and times have the
 * browser's calendar; yes/no and lists of codes need none.
 */
function addTypeHint(f: FieldDef, box: HTMLElement, control: HTMLElement, selection: boolean): void {
  if (!(control instanceof HTMLInputElement || control instanceof HTMLTextAreaElement) || f.type === "codes") return;
  if (selection) {
    box.classList.add("rec-hinted");
    box.append(icon("arrow_drop_down", "rec-type-hint rec-caret"));
    return;
  }
  if (control.type === "date" || control.type === "datetime-local") return;
  const numeric = f.type === "number" || f.type === "int";
  let hint: HTMLElement | undefined;
  const money = f.currency !== undefined || f.currencyOf !== undefined;
  if (numeric && !money && takesDecimals(f)) {
    // "#.#": the font has no icon for decimals.
    hint = document.createElement("span");
    hint.className = "rec-type-hint rec-hint-decimals";
    hint.setAttribute("aria-hidden", "true");
    const dot = document.createElement("span");
    dot.textContent = ".";
    hint.append(icon("tag", "icon-sm"), dot, icon("tag", "icon-sm"));
    box.classList.add("rec-hinted-wide");
  } else {
    const name = money ? "payments" : f.link ? "link" : typeIcons[f.type];
    if (name) hint = icon(name, "icon-sm rec-type-hint");
  }
  if (!hint) return;
  control.placeholder = " "; // :placeholder-shown tells the CSS that it is empty
  box.classList.add("rec-hinted");
  box.append(hint);
}

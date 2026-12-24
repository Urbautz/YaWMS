// The menu point "Collections" (base.collection): admins create collections
// of their own ("ind.<name>"), and add properties and status values to the
// collections of YaWMS (server/internal/child/collections.go).
//
// The collections are a list like any other (listview.ts), read-only on the
// server. Beside it, instead of the record form, a panel shows the chosen
// collection: its settings, its properties (a grid with a local source) and,
// for an individual one, the rights of the roles. A property and a status
// field of YaWMS are edited in a sub-tab of the Collections tab
// (renderCollectionPart), which hands the result back to the panel; leaving
// the collection closes them. Changes are collected in a
// draft, which the tab remembers, until Save sends the whole definition; what
// keeps it from being saved comes back as a list of issues. Rights are saved
// on their own.
//
// Nothing can be deleted here but unused properties and values: a collection
// can only be disabled.
//
// After a change, document gets a "yawms:definitions" event (detail: the
// panel): the menu, the command bar and the lists load again.

import { api, errorCode } from "../core/api.ts";
import {
  allows,
  type CollectionInfo,
  type Definition,
  collectionNameFrom,
  draftOf,
  exportOf,
  importedDefinition,
  individualPrefix,
  columnTypes,
  type Issue,
  issueIndex,
  keyFrom,
  indexable,
  isReference,
  moved,
  nameFrom,
  nameProperty,
  type OptionValue,
  type Property,
  type PropertyType,
  type RoleRights,
  type StatusExtension,
  type SystemField,
  type Transition,
} from "../core/definitions.ts";
import "../grid/filterbar.ts";
import type { YawmsFilterBar } from "../grid/filterbar.ts";
import { emptyFilter } from "../grid/filter.ts";
import { formatCount } from "../grid/format.ts";
import type { YawmsGrid } from "../grid/grid.ts";
import { pickIcon } from "../grid/iconpicker.ts";
import { localSource } from "../grid/local.ts";
import { icon, iconButton, type MenuEntry, openMenu, separator } from "../grid/popup.ts";
import { DataError, type FieldDef, type FilterGroup, type ListMeta, type Row, type ViewState } from "../grid/types.ts";
import { baseUnits, type Dimension, unitDimension } from "../grid/prefs.ts";
import { query } from "../core/dom.ts";
import type { OpenPart, Parts } from "./funcview.ts";
import { type DetailPanel, type ListHost, loadListMeta, remoteSource, renderList, reportListError } from "./listview.ts";
import type { View } from "./newtab.ts";
import { messageBar } from "./messagebar.ts";

export const collectionsItem = "base.collection";

/** All user-visible strings of the screen, ready for the i18n catalog. */
const strings = {
  newCollection: "New collection",
  name: "Name",
  title: "Title",
  description: "Description",
  icon: "Icon",
  chooseIcon: "Choose an icon",
  noIcon: "No icon",
  enabled: "Enabled",
  keepHistory: "Keep history",
  properties: "Properties",
  addProperty: "Add property",
  editProperty: "Edit",
  showProperty: "Show",
  deleteProperty: "Delete",
  moveUp: "Move up",
  moveDown: "Move down",
  rowMenu: "Property",
  collections: "Collections",
  copyCell: "Copy cell",
  copyFailed: "Copying is not allowed by the browser here.",
  newProperty: "New property",
  type: "Type",
  details: "Details",
  required: "Required",
  hidden: "Hidden by default",
  active: "Active",
  index: "Index",
  unique: "Unique",
  up: (t: string) => `Move ${t} up`,
  down: (t: string) => `Move ${t} down`,
  remove: (t: string) => `Delete ${t}`,
  save: "Save",
  discard: "Discard changes",
  discardConfirm: "Discard the changes?",
  exportDefinition: "Export",
  importDefinition: "Import",
  exported: (t: string) => `${t} exported.`,
  imported: (t: string) => `${t} imported.`,
  notAnExport: (file: string) => `${file} is not an export of a collection.`,
  replaceConfirm: (t: string) => `Replace the definition of ${t} with the one in the file?`,
  notImported: (t: string, why: string) => `${t} not imported: ${why}`,
  saved: (t: string) => `${t} saved.`,
  notSaved: (t: string, why: string) => `${t} not saved: ${why}`,
  changedMeanwhile: "someone else changed it meanwhile. Try again.",
  rightsSaved: (t: string) => `Access rights of ${t} saved.`,
  rights: "Access rights",
  saveRights: "Save access rights",
  role: "Role",
  rightNames: { read: "Read", history: "Read history", write: "Write", delete: "Delete", views: "Share views", comment: "Comment" } as Record<string, string>,
  ok: "OK",
  cancel: "Cancel",
  close: "Close",
  none: "None",
  yes: "Yes",
  no: "No",
  minLength: "Minimum length",
  maxLength: "Maximum length",
  min: "Minimum",
  max: "Maximum",
  earliest: "Earliest",
  latest: "Latest",
  decimals: "Decimals",
  unit: "Unit",
  currency: "Currency",
  defaultValue: "Default",
  refersTo: "Collection",
  filter: "Filter",
  values: "Values",
  value: "Key",
  start: "Start",
  behavesLike: "Behaves like",
  addValue: "Add value",
  maxRows: "Rows at most",
  columns: "Columns",
  addColumn: "Add column",
  newColumn: "New column",
  removed: "removed",
  transitions: "Allowed changes",
  fromTo: "From \\ to",
  allow: (from: string, to: string) => `${from} to ${to}`,
  characters: (min: number | undefined, max: number | undefined) => (max ? `${min ? `${min} – ` : "max. "}${max} characters` : min ? `min. ${min} characters` : ""),
  from: (v: string) => `from ${v}`,
  upTo: (v: string) => `up to ${v}`,
  nDecimals: (n: number) => (n === 1 ? "1 decimal" : `${n} decimals`),
  filtered: "filtered",
  types: {
    text: "Text",
    longtext: "Long text",
    mltext: "Text (Multi-Language)",
    int: "Integer",
    number: "Decimal",
    currency: "Currency",
    date: "Date",
    datetime: "Date and time",
    bool: "Yes/No",
    choice: "Choice",
    status: "Status",
    reference: "Reference",
    selector: "Selector",
    link: "Link",
    rows: "Table",
  } as Record<PropertyType, string>,
  systemTypes: { code: "Code", string: "Text", text: "Long text" } as Record<string, string>,
  fieldNames: {
    collection: "Name",
    title: "Title",
    description: "Description",
    icon: "Icon",
    properties: "Properties",
    name: "Name",
    type: "Type",
    minLength: "Minimum length",
    maxLength: "Maximum length",
    min: "Minimum",
    max: "Maximum",
    decimals: "Decimals",
    unit: "Unit",
    currency: "Currency",
    default: "Default",
    options: "Values",
    values: "Values",
    initial: "Start",
    transitions: "Allowed changes",
    refersTo: "Collection",
    filter: "Filter",
    value: "Key",
    behavesLike: "Behaves like",
    required: "Required",
    hidden: "Hidden by default",
    active: "Active",
    index: "Index",
    unique: "Unique",
    columns: "Columns",
    maxRows: "Rows at most",
  } as Record<string, string>,
  reasons: {
    required: "is missing",
    invalid: "is not valid",
    tooLong: "is too long",
    tooMany: "has too many entries",
    duplicate: "exists already",
    reserved: "is reserved",
    outOfRange: "is out of range",
    immutable: "cannot be changed any more",
    system: "belongs to YaWMS",
    filter: "has a filter that does not fit",
    withRequired: "does not go with Required",
    withoutIndex: "needs an index",
    unknown: "does not exist",
  } as Record<string, string>,
  records: (n: number) => (n === 1 ? "1 record" : `${formatCount(n)} records`),
  inUse: (n: string) => `is used by ${n}`,
  violated: (n: string) => `does not fit ${n}`,
  notUnique: (n: string) => `is not possible: ${n} share a value`,
  issue: (where: string, what: string) => `${where} ${what}.`,
  usedBy: (list: string, prop: string) => `The filter of ${prop} in ${list}`,
  dims: { weight: "Weight", length: "Length", volume: "Volume" } as Record<Dimension, string>,
  withUnit: (label: string, unit: string) => (unit ? `${label} (${unit})` : label),
  propertyGone: "The property is no longer there: someone deleted it meanwhile.",
  notConnected: "Collections is no longer open in the tab this came from.",
  conflictDraft: "Someone else changed this meanwhile. Discard your changes to see theirs.",
  previous: "Previous (Alt+↑)",
  next: "Next (Alt+↓)",
  conflict: "Someone else changed this meanwhile. Reload the tab to see the changes.",
  notApplied: "Saved, but the database could not be changed. Save again to try once more.",
  failed: "The changes could not be saved. Try again later.",
  forbidden: "Your role may not do this.",
} as const;

const propertyNameRE = /^[a-z][a-zA-Z0-9]{0,39}$/;
/** Offered first in the icon picker: icons of a warehouse. */
const icons = [
  "table_rows", "pallet", "inventory_2", "local_shipping", "forklift", "warehouse", "category", "build", "receipt_long", "description",
  "group", "corporate_fare", "location_on", "event", "schedule", "payments", "qr_code_2", "label", "shopping_cart", "factory", "science",
  "thermostat", "warning", "verified", "assignment", "fact_check", "handyman", "straighten", "scale", "map",
];

interface Collections {
  collections: CollectionInfo[];
  canWrite: boolean;
  canRights: boolean;
}

/** Loads the collections and their definitions. Throws DataError. */
export async function loadCollections(): Promise<Collections> {
  let res;
  try {
    res = await api<Collections>("GET", "/api/collections");
  } catch {
    throw new DataError("network");
  }
  if (!res.ok || !res.body) throw new DataError(errorCode(res) || (res.status === 401 ? "notLoggedIn" : "unavailable"));
  return res.body;
}

/** The columns of the properties. */
const propertyFields: FieldDef[] = (
  [
    ["title", strings.title, "string"],
    ["name", strings.name, "string"],
    ["type", strings.type, "string"],
    ["details", strings.details, "string"],
    ["required", strings.required, "bool"],
    ["unique", strings.unique, "bool"],
    ["index", strings.index, "bool"],
    ["active", strings.active, "bool"],
    ["hidden", strings.hidden, "bool"],
    ["description", strings.description, "text"],
  ] as const
).map(([name, title, type], i) => ({ name, title, type, ops: [], groupable: false, ...(i > 7 ? { hidden: true } : {}) }));

/** The fields a collection of one's own has beside its properties. */
const standardFields: SystemField[] = [{ name: "code", title: "Code", type: "code" }];

function el<K extends keyof HTMLElementTagNameMap>(tag: K, cls = "", ...children: (Node | string)[]): HTMLElementTagNameMap[K] {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  e.append(...children);
  return e;
}

function button(text: string, cls: string, run: () => void, iconName = ""): HTMLButtonElement {
  const b = el("button", cls, ...(iconName ? [icon(iconName, "icon-sm")] : []), text);
  b.type = "button";
  b.addEventListener("click", run);
  return b;
}

let ids = 0;

/** A labelled control. */
function field(label: string, control: HTMLElement, cls = ""): HTMLDivElement {
  control.id ||= `cx-${++ids}`;
  const l = el("label", "", label);
  l.htmlFor = control.id;
  return el("div", `cx-field ${cls}`.trim(), l, control);
}

function input(value: string | number | undefined, change: (v: string) => void, attrs: Partial<HTMLInputElement> = {}): HTMLInputElement {
  const i = el("input");
  i.autocomplete = "off";
  Object.assign(i, attrs);
  i.value = value === undefined ? "" : String(value);
  i.addEventListener("input", () => change(i.value));
  return i;
}

function checkbox(label: string, checked: boolean, change: (v: boolean) => void, disabled = false): HTMLLabelElement {
  const box = el("input");
  box.type = "checkbox";
  box.checked = checked;
  box.disabled = disabled;
  box.addEventListener("change", () => change(box.checked));
  return el("label", "cx-check", box, el("span", "", label));
}

/** A checkbox in a table cell, named by label. */
function cellBox(label: string, checked: boolean, change: (v: boolean) => void, disabled = false): HTMLInputElement {
  const box = el("input");
  box.type = "checkbox";
  box.checked = checked;
  box.disabled = disabled;
  box.setAttribute("aria-label", label);
  box.addEventListener("change", () => change(box.checked));
  return box;
}

function select(options: readonly (readonly [string, string])[], value: string, change: (v: string) => void): HTMLSelectElement {
  const s = el("select");
  for (const [v, text] of options) s.append(new Option(text, v));
  s.value = value;
  s.addEventListener("change", () => change(s.value));
  return s;
}

/** Offers suggestions for i, which must be in box. */
function suggest(box: HTMLElement, i: HTMLInputElement, values: readonly string[]): void {
  const list = el("datalist");
  list.id = `cx-${++ids}`;
  for (const v of values) list.append(new Option(v, v));
  i.setAttribute("list", list.id);
  box.append(list);
}

function table(cls: string, heads: readonly string[], rows: readonly HTMLTableRowElement[]): HTMLDivElement {
  const tr = el("tr");
  for (const h of heads) {
    const th = el("th", "", h);
    th.scope = "col";
    tr.append(th);
  }
  return el("div", "cx-scroll", el("table", `cx-table ${cls}`.trim(), el("thead", "", tr), el("tbody", "", ...rows)));
}

function row(...cells: (Node | string)[]): HTMLTableRowElement {
  return el("tr", "", ...cells.map((c) => el("td", "", c)));
}

/** One element with the icon buttons of a row. */
function actions(...buttons: (HTMLButtonElement | undefined)[]): HTMLSpanElement {
  return el("span", "cx-actions", ...buttons.filter((b) => b !== undefined));
}

function action(iconName: string, label: string, run: () => void, disabled = false): HTMLButtonElement {
  const b = iconButton(iconName, label);
  b.disabled = disabled;
  b.addEventListener("click", run);
  return b;
}

/** Shows the list of the collections in content, with the panel of the chosen one. */
export function renderCollections(content: HTMLElement, meta: ListMeta, first: Collections, host: ListHost & { openPart(part: OpenPart): void; parts: Parts }): { focus(): void } {
  // The tab remembers the list's state, and with it the unsaved draft.
  let { draft, ...list } = (host.state ?? {}) as ViewState & { draft?: Definition };
  const keep = () => host.saveState({ ...list, ...(draft ? { draft } : {}) });
  let panel: ReturnType<typeof collectionPanel> | undefined;
  return renderList(content, meta, {
    state: host.state ? list : undefined,
    saveState: (st) => {
      list = st;
      keep();
    },
    panel: {
      canWrite: first.canWrite,
      creating: () => draft !== undefined && isNew(draft),
      make: () =>
        (panel = collectionPanel(first, draft, host, (d) => {
          draft = d;
          keep();
        })),
    },
    functions: (rows) => [
      { label: strings.exportDefinition, icon: "download", disabled: rows.length !== 1, run: () => void exportDefinition(String(rows[0]?.collection ?? "")) },
      { label: strings.importDefinition, icon: "upload", disabled: !first.canWrite, run: () => panel?.importDefinition() },
    ],
  });
}

/** Saves the definition of the collection name as a file (exportOf). */
async function exportDefinition(name: string): Promise<void> {
  let info: CollectionInfo | undefined;
  try {
    info = (await loadCollections()).collections.find((c) => c.collection === name);
  } catch (err) {
    return reportListError(err instanceof DataError ? err : new DataError("network"));
  }
  if (!info) return reportListError(new DataError("notFound"));
  const blob = new Blob([JSON.stringify(exportOf(info), null, 2) + "\n"], { type: "application/json" });
  const a = el("a");
  a.href = URL.createObjectURL(blob);
  a.download = `${name}.json`;
  a.click();
  setTimeout(() => URL.revokeObjectURL(a.href), 1000);
  messageBar.ok(strings.exported(info.title));
}

/** Whether d is an individual collection that was never saved. */
function isNew(d: Definition): boolean {
  return d.version === undefined && d.collection.startsWith(individualPrefix);
}

/** The panel of a collection. restored: the unsaved draft; keep remembers it. */
function collectionPanel(
  first: Collections,
  restored: Definition | undefined,
  host: { openPart(part: OpenPart): void; parts: Parts },
  keep: (draft: Definition | undefined) => void,
): DetailPanel & { importDefinition(): void } {
  let data = first;
  /** The list's row of the collection shown; undefined for a new one. */
  let shown: Row | undefined;
  /** The collection shown; "" for a new one, undefined for none. */
  let coll: string | undefined;
  let draft: Definition = draftOf(undefined);
  let dirty = false;
  let issues: Issue[] = [];
  let busy = false;
  let loads = 0;
  /** Columns of the properties, as the user left them. */
  let columns: ViewState = { widths: { title: 160, name: 130, type: 110, details: 230 } };

  const root = el("section", "cx-panel");
  const bar = el("div", "rec-bar");
  const heading = el("h2", "rec-title");
  heading.tabIndex = -1;
  const body = el("div", "rec-body cx-body");
  const issueBox = el("div");
  issueBox.setAttribute("role", "alert");
  root.append(bar, el("div", "rec-scroll", body));

  const infoOf = (name: string | undefined) => (name ? data.collections.find((c) => c.collection === name) : undefined);
  const selected = () => infoOf(coll);
  const titleOf = (name: string) => infoOf(name)?.title ?? name;

  /** The draft was changed. */
  function changed(): void {
    dirty = true;
    keep(draft);
    updateBar();
  }

  /** The draft as saved. */
  function take(): void {
    draft = draftOf(selected());
    dirty = false;
    issues = [];
    keep(undefined);
  }

  /** Loads the definitions again; false if that failed or is outdated. */
  async function load(): Promise<boolean> {
    const n = ++loads;
    try {
      const next = await loadCollections();
      if (n !== loads) return false;
      data = next;
      return true;
    } catch (err) {
      if (n === loads) reportListError(err);
      return false;
    }
  }

  /** Loads the definitions again and shows what changed, unless there are unsaved changes. */
  async function reload(): Promise<void> {
    const before = JSON.stringify(selected());
    const name = coll;
    if (!(await load()) || dirty || coll !== name || !coll) return;
    if (JSON.stringify(selected()) === before) return refreshRights();
    take();
    render();
  }

  function show(row: Row): void {
    // Its sub-tabs belong to the collection shown so far (unsaved ones kept the list from moving on).
    if (coll !== undefined && coll !== String(row.collection)) host.parts.close();
    shown = row;
    coll = String(row.collection);
    if (restored?.collection === coll) {
      draft = structuredClone(restored);
      dirty = true;
      issues = [];
    } else take();
    restored = undefined;
    render();
    // The list may know more than the definitions loaded before.
    if (!dirty && (!selected() || selected()!.custom?.version !== row.version)) void reload();
  }

  function create(): void {
    shown = undefined;
    coll = "";
    if (restored && isNew(restored)) {
      draft = structuredClone(restored);
      dirty = true;
      issues = [];
    } else take();
    restored = undefined;
    render();
    edit();
  }

  function edit(): void {
    (body.querySelector<HTMLElement>(".cx-form input:not(:disabled)") ?? body.querySelector<HTMLElement>(".g-scroll"))?.focus();
  }

  /** Unsaved changes here or in a sub-tab. */
  const unsaved = () => dirty || host.parts.dirty();

  /** Before leaving the collection: asks if changes would be lost, then closes its sub-tabs. */
  function confirmDiscard(): boolean {
    if (coll === undefined) return true;
    if (unsaved() && !window.confirm(strings.discardConfirm)) return false;
    dirty = false;
    keep(undefined);
    host.parts.close();
    return true;
  }

  function close(): void {
    if (!confirmDiscard()) return;
    coll = shown = undefined;
    root.dispatchEvent(new CustomEvent("close"));
  }

  function navigate(dir: 1 | -1): void {
    if (shown && !unsaved()) root.dispatchEvent(new CustomEvent("navigate", { detail: { dir } }));
  }

  root.addEventListener("keydown", (ev) => {
    if ((ev.ctrlKey || ev.metaKey) && ev.key.toLowerCase() === "s") {
      ev.preventDefault();
      if (dirty) void saveDraft();
    } else if (ev.key === "Escape" && !ev.defaultPrevented) {
      ev.preventDefault();
      close();
    } else if (ev.altKey && (ev.key === "ArrowUp" || ev.key === "ArrowDown")) {
      ev.preventDefault();
      navigate(ev.key === "ArrowUp" ? -1 : 1);
    }
  });

  let updateBar = (): void => {};
  let refreshProperties = (): void => {};
  let refreshRights = (): void => {};

  function render(): void {
    const info = selected();
    const locked = !data.canWrite;
    const title = info?.title ?? strings.newCollection;
    root.setAttribute("aria-label", title);
    heading.textContent = title;
    heading.title = info?.collection ?? "";
    const prev = action("keyboard_arrow_up", strings.previous, () => navigate(-1));
    const next = action("keyboard_arrow_down", strings.next, () => navigate(1));
    const tools = el("div", "rec-tools");
    const save = button(strings.save, "primary", () => void saveDraft(), "save");
    const discard = iconButton("undo", strings.discard, "g-icon-button rec-boxed cx-discard");
    discard.addEventListener("click", () => {
      if (!confirmDiscard()) return;
      if (!shown) return close();
      take();
      render();
      void reload(); // others may have changed it meanwhile
    });
    if (!locked) tools.append(save, discard);
    const closeButton = iconButton("close", strings.close, "g-icon-button rec-boxed");
    closeButton.addEventListener("click", close);
    tools.append(closeButton);
    bar.replaceChildren(...(shown ? [el("div", "rec-nav", prev, next)] : []), heading, tools);
    updateBar = () => {
      save.disabled = discard.disabled = busy || !dirty;
      prev.disabled = next.disabled = unsaved();
    };
    updateBar();

    showIssues();
    refreshRights = () => {};
    body.replaceChildren(issueBox);
    if (!info?.system) body.append(settings(info, locked));
    body.append(properties(info, locked));
    if (info && !info.system) {
      const box = el("section", "cx-rights");
      body.append(box);
      void loadRights(info, box);
    }
  }

  function showIssues(): void {
    issueBox.replaceChildren(...(issues.length > 0 ? [el("ul", "message cx-issues", ...issues.map((i) => el("li", "", issueText(i))))] : []));
  }

  /** Name, title, icon and switches of an individual collection. */
  function settings(info: CollectionInfo | undefined, locked: boolean): HTMLElement {
    const box = el("fieldset", "cx-form");
    box.disabled = locked;
    // The name follows the title until it is typed.
    let auto = !info && draft.collection === individualPrefix + collectionNameFrom(draft.title);
    const name = input(
      draft.collection.slice(individualPrefix.length),
      (v) => {
        auto = false;
        // A new name is in lower case.
        const at = name.selectionStart;
        name.value = v.toLowerCase();
        name.setSelectionRange(at, at);
        draft.collection = individualPrefix + name.value.trim();
        changed();
      },
      { disabled: info !== undefined, maxLength: 40, spellcheck: false },
    );
    const title = input(
      draft.title,
      (v) => {
        draft.title = v;
        if (auto) {
          name.value = collectionNameFrom(v);
          draft.collection = individualPrefix + name.value;
        }
        changed();
      },
      { maxLength: 60, required: true },
    );
    // The icon, chosen in the picker of all icons of the font.
    const ic = el("button", "g-button cx-icon-pick");
    ic.type = "button";
    ic.setAttribute("aria-haspopup", "dialog");
    const showIcon = () =>
      ic.replaceChildren(
        ...(draft.icon ? [icon(draft.icon, "cx-preview"), el("span", "cx-icon-name", draft.icon)] : [el("span", "cx-icon-name cx-none", strings.noIcon)]),
        icon("keyboard_arrow_down", "icon-sm cx-icon-caret"),
      );
    showIcon();
    ic.addEventListener("click", () => {
      void pickIcon({ title: strings.chooseIcon, selected: draft.icon, suggested: icons, allowNone: true }).then((name) => {
        if (name === undefined || name === draft.icon) return;
        draft.icon = name;
        showIcon();
        changed();
      });
    });
    const iconField = field(strings.icon, ic);
    const desc = input(
      draft.description,
      (v) => {
        draft.description = v;
        changed();
      },
      { maxLength: 500 },
    );
    const nameField = field(strings.name, name);
    name.before(el("span", "cx-prefix", individualPrefix));
    box.append(
      field(strings.title, title),
      nameField,
      iconField,
      field(strings.description, desc, "cx-wide"),
      el(
        "div",
        "cx-checks cx-wide",
        checkbox(strings.enabled, draft.active, (v) => {
          draft.active = v;
          changed();
        }),
        checkbox(strings.keepHistory, draft.history, (v) => {
          draft.history = v;
          changed();
        }),
      ),
    );
    return box;
  }

  /** The properties: the fields of YaWMS, then the own ones in their order. */
  function properties(info: CollectionInfo | undefined, locked: boolean): HTMLElement {
    const system = info?.system ? info.fields : standardFields;
    let revision = 0; // the grid draws a row again when its version changes
    const rows = (): Row[] => {
      revision++;
      return [
        ...system.map((f) => {
          const own = draft.statuses.find((x) => x.field === f.name)?.values ?? [];
          return {
            id: `system:${f.name}`,
            version: revision,
            title: f.title,
            name: f.name,
            type: f.initial ? strings.types.status : (strings.systemTypes[f.type] ?? strings.types[f.type as PropertyType] ?? f.type),
            details: [...(f.options ?? []), ...own].map((o) => o.title).join(", "),
          };
        }),
        ...draft.properties.map((p) => ({
          id: `own:${p.name}`,
          version: revision,
          title: p.title,
          name: p.name,
          type: strings.types[p.type] ?? p.type,
          details: details(p),
          required: p.required,
          unique: p.unique === true,
          index: p.index === true || isReference(p.type),
          active: p.active,
          hidden: p.hidden,
          description: p.description,
        })),
      ];
    };
    const ownIndex = (r: Row | undefined) => draft.properties.findIndex((p) => `own:${p.name}` === r?.id);
    const statusField = (r: Row | undefined) => system.find((f) => `system:${f.name}` === r?.id && f.initial);
    const open = (r: Row | undefined) => {
      const f = statusField(r);
      const i = ownIndex(r);
      if (f) openStatus(f);
      else if (i >= 0) openProperty(draft.properties[i]);
    };

    const grid = document.createElement("yawms-grid") as YawmsGrid;
    grid.className = "cx-props";
    const toolbar = el("div", "lv-toolbar");
    toolbar.setAttribute("role", "toolbar");
    toolbar.setAttribute("aria-label", strings.properties);

    /** What can be done with the selected rows. */
    const can = () => {
      const picked = grid.selectedRows;
      const i = picked.length === 1 ? ownIndex(picked[0]) : -1;
      return {
        open: picked.length === 1 && (i >= 0 || statusField(picked[0]) !== undefined),
        remove: picked.length > 0 && picked.every((r) => ownIndex(r) >= 0),
        up: i > 0,
        down: i >= 0 && i < draft.properties.length - 1,
      };
    };
    const edited = () => {
      issues = [];
      showIssues();
      changed();
      refreshProperties();
    };
    const move = (by: 1 | -1) => {
      const i = ownIndex(grid.selectedRows[0]);
      draft.properties = moved(draft.properties, i, i + by);
      edited();
    };
    const remove = () => {
      const gone = new Set(grid.selectedRows.map((r) => ownIndex(r)));
      draft.properties = draft.properties.filter((_p, i) => !gone.has(i));
      grid.clearSelection();
      edited();
    };
    const openSelected = () => open(grid.selectedRows[0]);
    const tool = (iconName: string, label: string, run: () => void) => {
      const b = iconButton(iconName, label, "g-button", label);
      b.addEventListener("click", run);
      toolbar.append(b);
      return b;
    };
    if (!locked) tool("add", strings.addProperty, () => openProperty(undefined));
    const openLabel = locked ? strings.showProperty : strings.editProperty;
    const openIcon = locked ? "visibility" : "edit";
    const openButton = tool(openIcon, openLabel, openSelected);
    const removeButton = locked ? undefined : tool("delete", strings.deleteProperty, remove);
    const upButton = locked ? undefined : tool("arrow_upward", strings.moveUp, () => move(-1));
    const downButton = locked ? undefined : tool("arrow_downward", strings.moveDown, () => move(1));
    const update = () => {
      const c = can();
      openButton.disabled = !c.open;
      if (removeButton) removeButton.disabled = !c.remove;
      if (upButton) upButton.disabled = !c.up;
      if (downButton) downButton.disabled = !c.down;
    };

    grid.configure({
      fields: propertyFields,
      source: localSource(rows),
      state: columns,
      label: strings.properties,
      rowMenu: true,
      fixedOrder: true,
      rowClass: (r) => {
        const i = ownIndex(r);
        const s = draft.statuses.findIndex((x) => `system:${x.field}` === r.id);
        const bad = issues.some((x) => (i >= 0 && issueIndex(x, "properties") === i) || (s >= 0 && issueIndex(x, "statuses") === s));
        return [i < 0 ? "cx-system" : "", r.active === false ? "cx-off" : "", bad ? "cx-bad" : ""].filter(Boolean).join(" ");
      },
    });
    grid.addEventListener("statechange", () => (columns = grid.viewState));
    grid.addEventListener("selectionchange", update);
    grid.addEventListener("loaded", update);
    grid.addEventListener("rowopen", (ev) => open((ev as CustomEvent<{ row: Row }>).detail.row));
    grid.addEventListener("notice", (ev) => messageBar.info((ev as CustomEvent<{ message: string }>).detail.message));
    grid.addEventListener("rowmenu", (ev) => {
      const { row, field, x, y } = (ev as CustomEvent<{ row: Row; field?: string; x: number; y: number }>).detail;
      const c = can();
      const failed = () => messageBar.error(strings.copyFailed);
      const entries: (MenuEntry | typeof separator)[] = [
        { label: strings.copyCell, icon: "content_copy", disabled: field === undefined, run: () => void (field && grid.copyCell(row, field).catch(failed)) },
        separator,
        { label: openLabel, icon: openIcon, disabled: !c.open, run: openSelected },
      ];
      if (!locked) {
        entries.push(
          { label: strings.moveUp, icon: "arrow_upward", disabled: !c.up, run: () => move(-1) },
          { label: strings.moveDown, icon: "arrow_downward", disabled: !c.down, run: () => move(1) },
          { label: strings.deleteProperty, icon: "delete", disabled: !c.remove, run: remove },
        );
      }
      openMenu(grid.focusElement, entries, strings.rowMenu, { x, y });
    });

    refreshProperties = () => {
      grid.style.setProperty("--cx-lines", String(Math.min(14, Math.max(3, system.length + draft.properties.length))));
      grid.reload(true);
    };
    refreshProperties();
    update();
    return el("section", "cx-properties", el("h3", "cx-heading", strings.properties), toolbar, grid);
  }

  /** What a property's type is limited to, in short. */
  function details(p: Property): string {
    const range = () => {
      if (p.min && p.max) return `${p.min} – ${p.max}`;
      return p.min ? strings.from(p.min) : p.max ? strings.upTo(p.max) : "";
    };
    const join = (...parts: (string | undefined)[]) => parts.filter(Boolean).join(", ");
    const measured = () => (p.unit && range() ? `${range()} ${p.unit}` : range());
    switch (p.type) {
      case "text":
      case "longtext":
      case "mltext":
        return strings.characters(p.minLength, p.maxLength);
      case "int":
        return join(dimensionTitle(p.unit), measured());
      case "number":
        return join(dimensionTitle(p.unit), measured(), p.decimals === undefined ? "" : strings.nDecimals(p.decimals));
      case "currency":
        return join(p.currency, range());
      case "date":
        return range();
      case "choice":
      case "status":
        return (p.options ?? []).filter((o) => !o.inactive).map((o) => o.title).join(", ");
      case "reference":
        return join(titleOf(p.refersTo ?? ""), p.filter ? strings.filtered : "");
      case "rows":
        return (p.columns ?? []).map((c) => c.title).join(", ");
      default:
        return "";
    }
  }

  /** What i says, for the definition d of the collection info (by default the draft shown). */
  function issueText(i: Issue, d: Definition = draft, info: CollectionInfo | undefined = selected()): string {
    const parts = i.path.split(".");
    const n = strings.records(i.count ?? 0);
    const counted: Record<string, (n: string) => string> = { inUse: strings.inUse, violated: strings.violated, notUnique: strings.notUnique };
    const what = counted[i.reason]?.(n) ?? strings.reasons[i.reason] ?? i.reason;
    if (parts[0] === "removed") {
      const name = parts[1] ?? "";
      return strings.issue(info?.custom?.properties.find((p) => p.name === name)?.title ?? name, what);
    }
    if (parts[0] === "used") {
      // used.<collection>.<property>; the collection has a dot itself.
      const coll = parts.slice(1, -1).join(".");
      const prop = parts.at(-1)!;
      return strings.issue(strings.usedBy(titleOf(coll), infoOf(coll)?.custom?.properties.find((p) => p.name === prop)?.title ?? prop), strings.reasons.invalid!);
    }
    const names: string[] = [];
    let rest = parts;
    if (parts[0] === "properties" && parts.length > 1) {
      const p = d.properties[Number(parts[1])];
      names.push(p?.title || p?.name || strings.newProperty);
      rest = parts.slice(2);
      // A column: "columns.<i>…", or "columns.removed.<name>" of the saved property.
      if (rest[0] === "columns" && rest.length > 1) {
        if (rest[1] === "removed") {
          const was = info?.custom?.properties.find((x) => x.name === p?.name)?.columns?.find((c) => c.name === rest[2]);
          names.push(`${was?.title ?? rest[2] ?? ""} (${strings.removed})`);
          rest = [];
        } else {
          const c = p?.columns?.[Number(rest[1])];
          names.push(c?.title || c?.name || strings.newColumn);
          rest = rest.slice(2);
        }
      }
    } else if (parts[0] === "statuses") {
      const f = /^\d+$/.test(parts[1] ?? "") ? d.statuses[Number(parts[1])]?.field : parts[1];
      names.push(info?.fields.find((x) => x.name === f)?.title ?? f ?? "");
      rest = parts.slice(2);
    }
    for (const p of rest) names.push(/^\d+$/.test(p) ? String(Number(p) + 1) : (strings.fieldNames[p] ?? p));
    return strings.issue(names.join(" › "), what);
  }

  async function saveDraft(): Promise<void> {
    if (busy) return;
    busy = true;
    updateBar();
    try {
      const created = coll === "";
      const res = await api<{ custom: Definition } & { issues?: Issue[] }>("POST", "/api/collections/save", draft);
      const code = errorCode(res);
      if (res.ok || code === "notApplied") {
        coll = res.body?.custom?.collection ?? draft.collection;
        dirty = false;
        keep(undefined);
        document.dispatchEvent(new CustomEvent<Element>("yawms:definitions", { detail: root }));
        if (await load()) {
          take();
          await announceSaved(coll, created);
          render();
        }
        if (!res.ok) messageBar.error(strings.notApplied);
      } else if (code === "invalidDefinition") {
        issues = res.body?.issues ?? [];
        showIssues();
        refreshProperties();
        messageBar.error(strings.notSaved(draft.title || draft.collection || titleOf(coll ?? ""), issues.map((i) => issueText(i)).join(" ")));
        issueBox.scrollIntoView({ block: "nearest" });
      } else if (code === "versionConflict") messageBar.error(strings.conflictDraft);
      else if (code === "forbidden") messageBar.error(strings.forbidden);
      else if (res.status === 401 || res.status === 403) reportListError(new DataError(code || "notLoggedIn"));
      else messageBar.error(strings.failed);
    } catch (err) {
      reportListError(err instanceof DataError ? err : new DataError("network"));
    } finally {
      busy = false;
      updateBar();
    }
  }

  /** Tells the list which row was saved; it shows the message (or says message, and shows the row: imported). */
  async function announceSaved(name: string, created: boolean, message?: string): Promise<void> {
    const res = await remoteSource(collectionsItem).query(
      { filter: { op: "and", items: [{ field: "collection", op: "eq", value: name }] }, offset: 0, limit: 1 },
      new AbortController().signal,
    );
    const row = res.rows?.[0];
    if (!row) {
      messageBar.ok(message ?? strings.saved(titleOf(name)));
      return;
    }
    shown = row;
    root.dispatchEvent(new CustomEvent("saved", { detail: { row, created, ...(message ? { message, open: true } : {}) } }));
  }

  // --- import ---

  /** Asks for an export file and creates or replaces the collection in it, with the checks of Save. */
  function importDefinition(): void {
    const picker = el("input");
    picker.type = "file";
    picker.accept = ".json,application/json";
    picker.addEventListener("change", () => {
      const file = picker.files?.[0];
      if (file) void importFile(file);
    });
    picker.click();
  }

  async function importFile(file: File): Promise<void> {
    if (busy) return;
    let def: Definition | undefined;
    try {
      def = importedDefinition(JSON.parse(await file.text()));
    } catch {
      def = undefined;
    }
    if (!def) return messageBar.error(strings.notAnExport(file.name));
    if (!(await load())) return;
    const target = data.collections.find((c) => c.collection.toLowerCase() === def.collection.toLowerCase());
    const title = target?.title ?? (def.title || def.collection);
    // Afterwards the panel shows the imported collection as saved.
    if (unsaved() && !window.confirm(strings.discardConfirm)) return;
    if (target?.custom && !window.confirm(strings.replaceConfirm(title))) return;
    busy = true;
    updateBar();
    try {
      const res = await api<{ custom: Definition; created: boolean } & { issues?: Issue[] }>("POST", "/api/collections/import", def);
      const code = errorCode(res);
      if (res.ok || code === "notApplied") {
        const name = res.body?.custom?.collection ?? def.collection;
        dirty = false;
        keep(undefined);
        host.parts.close();
        document.dispatchEvent(new CustomEvent<Element>("yawms:definitions", { detail: root }));
        if (await load()) {
          if (coll === name) {
            take();
            render();
          }
          await announceSaved(name, res.body?.created ?? false, strings.imported(infoOf(name)?.title ?? title));
        }
        if (!res.ok) messageBar.error(strings.notApplied);
      } else if (code === "invalidDefinition") {
        const why = (res.body?.issues ?? []).map((i) => issueText(i, def, target)).join(" ");
        messageBar.error(strings.notImported(title, why));
      } else if (code === "malformed") messageBar.error(strings.notAnExport(file.name));
      else if (code === "versionConflict") messageBar.error(strings.notImported(title, strings.changedMeanwhile));
      else if (code === "forbidden") messageBar.error(strings.forbidden);
      else if (res.status === 401 || res.status === 403) reportListError(new DataError(code || "notLoggedIn"));
      else messageBar.error(strings.failed);
    } catch (err) {
      reportListError(err instanceof DataError ? err : new DataError("network"));
    } finally {
      busy = false;
      updateBar();
    }
  }

  // --- access rights ---

  async function loadRights(info: CollectionInfo, box: HTMLElement): Promise<void> {
    const url = `/api/collections/${encodeURIComponent(info.collection)}/rights`;
    try {
      const res = await api<{ rights: RoleRights[] }>("GET", url);
      if (!box.isConnected) return;
      if (!res.ok || !res.body) throw new DataError(errorCode(res) || "unavailable");
      showRights(info, box, url, res.body.rights);
    } catch (err) {
      if (box.isConnected) reportListError(err instanceof DataError ? err : new DataError("network"));
    }
  }

  function showRights(info: CollectionInfo, box: HTMLElement, url: string, rights: RoleRights[]): void {
    const names = Object.keys(strings.rightNames).filter((r) => r !== "history" || info.custom?.history);
    const touched = new Set<RoleRights>();
    refreshRights = () => {
      if (box.isConnected && touched.size === 0 && !box.contains(document.activeElement)) void loadRights(info, box);
    };
    const save = button(strings.saveRights, "g-button", () => void submit(), "check");
    save.disabled = true;
    const rows = rights.map((r) => {
      const tr = row(r.name === r.role ? r.role : `${r.role} – ${r.name}`);
      for (const right of names) {
        const inherited = r.inherited.includes(right);
        const box = cellBox(
          `${r.role}: ${strings.rightNames[right]}`,
          inherited || r.rights.includes(right),
          (on) => {
            r.rights = on ? [...r.rights, right] : r.rights.filter((x) => x !== right);
            touched.add(r);
            save.disabled = false;
          },
          inherited || !data.canRights,
        );
        tr.append(el("td", "cx-center", box));
      }
      return tr;
    });
    const submit = async () => {
      save.disabled = true;
      try {
        const res = await api<{ rights: RoleRights[] }>("POST", url, { rights: [...touched] });
        const code = errorCode(res);
        if (res.ok && res.body) {
          messageBar.ok(strings.rightsSaved(info.title));
          if (box.isConnected) showRights(info, box, url, res.body.rights);
          document.dispatchEvent(new CustomEvent<Element>("yawms:definitions", { detail: root }));
          return;
        }
        messageBar.error(code === "versionConflict" ? strings.conflict : code === "forbidden" ? strings.forbidden : strings.failed);
      } catch {
        reportListError(new DataError("network"));
      }
      save.disabled = false;
    };
    box.replaceChildren(
      el("h3", "cx-heading", strings.rights),
      table("", [strings.role, ...names.map((r) => strings.rightNames[r]!)], rows),
      ...(data.canRights ? [save] : []),
    );
  }

  // --- sub-tabs ---

  /** Opens property p (undefined: a new one) in a sub-tab. */
  function openProperty(p: Property | undefined): void {
    const work: Property = p ? structuredClone(p) : { name: "", title: "", type: "text", active: true, required: false, hidden: false };
    const state: PartState = { collection: coll ?? "", kind: "property", name: p?.name ?? "", base: structuredClone(work), work };
    host.openPart({ key: `property:${p?.name ?? ""}`, title: p?.title || strings.newProperty, icon: "edit_note", state });
  }

  /** Opens the own values of status field f of YaWMS in a sub-tab. */
  function openStatus(f: SystemField): void {
    const ext = draft.statuses.find((x) => x.field === f.name) ?? { field: f.name, values: [], transitions: [] };
    const state: PartState = { collection: coll ?? "", kind: "status", name: f.name, base: structuredClone(ext), work: structuredClone(ext) };
    host.openPart({ key: `status:${f.name}`, title: f.title, icon: "edit_note", state });
  }

  /** Takes what a sub-tab hands back into the draft; the error, if it cannot. */
  function takePart(r: PartResult): string | undefined {
    if (coll === undefined) return strings.notConnected;
    if (r.kind === "property") {
      const p = r.work as Property;
      const index = r.name === "" ? -1 : draft.properties.findIndex((x) => x.name === r.name);
      if (r.name !== "" && index < 0) return strings.propertyGone;
      if (draft.properties.some((x, i) => i !== index && x.name.toLowerCase() === p.name.toLowerCase())) return strings.issue(strings.name, strings.reasons.duplicate!);
      if (index >= 0) draft.properties[index] = p;
      else draft.properties.push(p);
    } else {
      const ext = r.work as StatusExtension;
      const others = draft.statuses.filter((x) => x.field !== r.name);
      draft.statuses = ext.values.length > 0 ? [...others, ext] : others;
    }
    issues = [];
    showIssues();
    changed();
    refreshProperties();
    return undefined;
  }

  const onPart = (ev: Event) => {
    const d = (ev as CustomEvent<PartDelivery>).detail;
    if (!root.isConnected) {
      document.removeEventListener("yawms:part", onPart); // the list was built anew
      return;
    }
    if (!d.panel.contains(root)) return;
    const error = takePart(d.result as PartResult);
    d.answer = error === undefined ? {} : { error };
  };
  document.addEventListener("yawms:part", onPart);

  const members = {
    get recordId() {
      return shown?.id ?? "";
    },
    get dirty() {
      return unsaved();
    },
    confirmDiscard,
    show,
    create,
    edit,
    focusTitle: () => heading.focus(),
    reload,
    importDefinition,
  };
  return Object.defineProperties(root, Object.getOwnPropertyDescriptors(members)) as HTMLElement & typeof members;
}

// --- the sub-tabs of a property and of a status field ---

/** What the sub-tab of a property or of a status field of YaWMS keeps. */
export interface PartState {
  /** The collection; "" while it is a new one. */
  collection: string;
  kind: "property" | "status";
  /** The property's name when the sub-tab opened ("" for a new one), or the status field. */
  name: string;
  /** What the sub-tab started with, and what it shows now. */
  base: Property | StatusExtension;
  work: Property | StatusExtension;
}

type PartResult = Pick<PartState, "kind" | "name" | "work">;

/** A sub-tab hands its result to the panel in the tab panel it belongs to; answer: taken, or why not. */
export interface PartDelivery {
  panel: HTMLElement;
  result: unknown;
  answer?: { error?: string };
}

/** What the tab manager gives the sub-tab (tabs.ts). */
export interface PartHost {
  readonly state: unknown;
  saveState(state: unknown): void;
  /** The title of the Collections tab. */
  readonly backTitle: string | undefined;
  toList(): void;
  /** Closes the sub-tab, without asking. */
  close(): void;
  /** Hands result to the Collections tab; undefined if nothing took it. */
  deliver(result: unknown): { error?: string } | undefined;
}

/** The kind of a unit: "Weight"; the unit itself if YaWMS does not convert it. */
function dimensionTitle(unit: string | undefined): string {
  const d = unitDimension(unit);
  return d ? strings.dims[d] : (unit ?? "");
}

interface FormContext {
  info: CollectionInfo | undefined;
  collections: CollectionInfo[];
  locked: boolean;
}

/** An editor in a sub-tab: read() checks and returns a problem, else undefined; snapshot() is the work so far. */
interface Editor<T> {
  element: HTMLElement;
  read(): string | undefined;
  snapshot(): T;
}

/**
 * The form of property p (changed in place). As a column of a table
 * (column, with the column as saved): only the types of columns, and of the
 * checks only Required (not for yes/no: a row stores only yes), without
 * defaults.
 */
function propertyForm(p: Property, ctx: FormContext, column?: { saved: Property | undefined }): Editor<Property> {
  // Name, type and unit are fixed once the property is saved; the name of a
  // record (nameProperty) is always a text called "name".
  const saved = column ? column.saved : ctx.info?.custom?.properties.find((x) => x.name === p.name);
  const fixed = saved !== undefined || (!column && p.name === nameProperty().name && !ctx.info?.system);
  let auto = !fixed && p.name === nameFrom(p.title);
  let merge: () => void = () => undefined;
  let check: () => string | undefined = () => undefined;
  const titleOf = (coll: string) => ctx.collections.find((c) => c.collection === coll)?.title ?? coll;

  const form = el("fieldset", "cx-form");
  form.disabled = ctx.locked;
  const name = input(
    p.name,
    (v) => {
      auto = false;
      p.name = v.trim();
    },
    { disabled: fixed, maxLength: 40, spellcheck: false },
  );
  const title = input(
    p.title,
    (v) => {
      p.title = v;
      if (auto) p.name = name.value = nameFrom(v);
    },
    { maxLength: 60 },
  );
  const types = Object.entries(strings.types).filter(([t]) => !column || columnTypes.includes(t as PropertyType));
  const type = select(types, p.type, (v) => {
    if (isReference(p.type) && !p.unique) delete p.index; // it had the index of every reference
    p.type = v as PropertyType;
    if (p.type === "status" && !p.hidden && p.active) p.required = true; // a status usually always has a value
    sync();
    fill();
  });
  type.disabled = fixed;
  const desc = input(p.description, (v) => (p.description = v), { maxLength: 500 });
  const special = el("div", "cx-special cx-wide");
  // Required means shown and in use: not with Hidden by default, nor inactive.
  const required = checkbox(strings.required, p.required, (v) => {
    p.required = v;
    sync();
  });
  const hidden = checkbox(strings.hidden, p.hidden, (v) => {
    p.hidden = v;
    sync();
  });
  const active = checkbox(strings.active, p.active, (v) => {
    p.active = v;
    sync();
  });
  // Unique needs the index; a reference or selector always has one; not every type can have them.
  const index = checkbox(strings.index, p.index === true, (v) => {
    p.index = v;
    sync();
  });
  const unique = checkbox(strings.unique, p.unique === true, (v) => {
    p.unique = v;
    if (v) p.index = true;
    sync();
  });
  const boxOf = (l: HTMLLabelElement) => l.querySelector("input")!;
  const sync = () => {
    if (column && p.type === "bool") p.required = false;
    boxOf(required).checked = p.required;
    boxOf(required).disabled = (!p.required && (p.hidden || !p.active)) || (column !== undefined && p.type === "bool");
    boxOf(hidden).disabled = !p.hidden && p.required;
    boxOf(active).disabled = p.active && p.required;
    const can = indexable(p.type);
    if (!can.unique) delete p.unique;
    if (!can.index) delete p.index;
    if (isReference(p.type)) p.index = true;
    boxOf(unique).checked = p.unique === true;
    boxOf(unique).disabled = !can.unique;
    boxOf(index).checked = p.index === true;
    boxOf(index).disabled = !can.index || p.unique === true || isReference(p.type);
  };
  sync();
  form.append(
    field(strings.title, title),
    field(strings.name, name),
    field(strings.type, type),
    field(strings.description, desc, "cx-wide"),
    special,
    column ? el("div", "cx-checks cx-wide", required) : el("div", "cx-checks cx-wide", required, hidden, active, unique, index),
  );

  const fill = () => {
    special.replaceChildren();
    merge = () => undefined;
    check = () => undefined;
    const number = (label: string, key: "minLength" | "maxLength" | "decimals" | "maxRows", max: number) =>
      special.append(
        field(
          label,
          input(
            p[key],
            (v) => {
              if (v === "") delete p[key];
              else p[key] = Number(v);
            },
            { type: "number", min: "0", max: String(max), step: "1" },
          ),
        ),
      );
    const limit = (label: string, key: "min" | "max", kind: string) => {
      const i = input(p[key], (v) => (p[key] = v), kind === "date" ? { type: "date" } : { type: "number", step: "any" });
      special.append(field(label, i));
    };
    switch (p.type) {
      case "text":
      case "longtext":
      case "mltext":
        number(strings.minLength, "minLength", 10000);
        number(strings.maxLength, "maxLength", p.type === "longtext" ? 10000 : 1000);
        break;
      case "link":
        number(strings.maxLength, "maxLength", 2000);
        break;
      case "int":
      case "number": {
        // The kind of unit; values are stored in its base unit and shown in the user's.
        const dims = (Object.keys(baseUnits) as Dimension[]).map((d): [string, string] => [baseUnits[d], strings.dims[d]]);
        const own = p.unit ? unitDimension(p.unit) : undefined;
        const options: [string, string][] = [["", strings.none], ...dims.map(([u, t]): [string, string] => (own && t === strings.dims[own] ? [p.unit!, t] : [u, t]))];
        if (p.unit && !own) options.push([p.unit, p.unit]);
        const unit = select(options, p.unit ?? "", (v) => {
          if (v) p.unit = v;
          else delete p.unit;
          fill();
        });
        unit.disabled = saved !== undefined;
        special.append(field(strings.unit, unit));
        limit(strings.withUnit(strings.min, p.unit ?? ""), "min", "number");
        limit(strings.withUnit(strings.max, p.unit ?? ""), "max", "number");
        if (p.type === "number") number(strings.decimals, "decimals", 10);
        break;
      }
      case "currency": {
        const i = input(p.currency, (v) => (p.currency = v.trim()), { maxLength: 3, spellcheck: false });
        const f = field(strings.currency, i);
        suggest(f, i, Intl.supportedValuesOf("currency"));
        special.append(f);
        limit(strings.min, "min", "number");
        limit(strings.max, "max", "number");
        break;
      }
      case "date":
        limit(strings.earliest, "min", "date");
        limit(strings.latest, "max", "date");
        break;
      case "bool":
        if (!column) special.append(field(strings.defaultValue, select([["", strings.no], ["true", strings.yes]], p.default === "true" ? "true" : "", (v) => (p.default = v))));
        break;
      case "choice":
      case "status": {
        const editor = valuesEditor({
          system: [],
          systemInitial: [],
          systemTransitions: [],
          values: p.options ?? [],
          saved: new Set((saved?.options ?? []).map((o) => o.value)),
          status: p.type === "status",
          initial: p.initial ?? [],
          transitions: p.transitions ?? [],
          locked: ctx.locked,
        });
        special.append(editor.element);
        let choices: HTMLSelectElement | undefined;
        if (p.type === "choice" && !column) {
          const fillDefault = () => {
            const now = editor.read().values.filter((v) => !v.inactive);
            const keep = choices?.value ?? p.default ?? "";
            choices!.replaceChildren(new Option(strings.none, ""), ...now.map((v) => new Option(v.title, v.value)));
            choices!.value = now.some((v) => v.value === keep) ? keep : "";
          };
          choices = el("select");
          const initial = p.default ?? "";
          special.append(field(strings.defaultValue, choices));
          choices.append(new Option(initial, initial));
          choices.value = initial;
          fillDefault();
          editor.element.addEventListener("change", fillDefault);
          editor.element.addEventListener("click", fillDefault);
        }
        merge = () => {
          const r = editor.read();
          p.options = r.values;
          if (choices) p.default = choices.value;
          else if (p.type === "status") {
            p.initial = r.initial;
            p.transitions = r.transitions;
          }
        };
        check = () => {
          if ((p.options ?? []).length === 0) return strings.issue(strings.values, strings.reasons.required!);
          if (p.type === "status" && (p.initial ?? []).length === 0) return strings.issue(strings.start, strings.reasons.required!);
          return undefined;
        };
        break;
      }
      case "reference":
        check = referenceField(p, saved, special, ctx, titleOf);
        break;
      case "rows": {
        p.maxRows ??= 20;
        number(strings.maxRows, "maxRows", 100);
        const cols = columnsEditor(p, saved, ctx);
        special.append(cols.element);
        merge = cols.merge;
        check = cols.check;
        break;
      }
    }
  };
  fill();

  return {
    element: form,
    snapshot: () => {
      merge();
      return structuredClone(p);
    },
    read: () => {
      merge();
      const fail = (label: string, reason: string, focus: HTMLElement) => {
        focus.focus();
        return strings.issue(label, strings.reasons[reason]!);
      };
      p.title = p.title.trim();
      if (p.title === "") return fail(strings.title, "required", title);
      if (!propertyNameRE.test(p.name)) return fail(strings.name, p.name === "" ? "required" : "invalid", name);
      return check();
    },
  };
}

/**
 * The columns of the table p (saved: as it was saved), each in the form of a
 * property (propertyForm as a column), with buttons to move and delete it,
 * and one to add one. merge takes the forms' values into p.columns.
 */
function columnsEditor(p: Property, saved: Property | undefined, ctx: FormContext): { element: HTMLElement; merge(): void; check(): string | undefined } {
  p.columns ??= [];
  const cols = p.columns;
  const blank = (): Property => ({ name: "", title: "", type: "text", active: true, required: false, hidden: false });
  if (cols.length === 0) cols.push(blank()); // a table has at least one
  const box = el("div", "cx-columns cx-wide");
  let forms: Editor<Property>[] = [];
  const merge = () => forms.forEach((f) => f.snapshot());
  const render = (focus?: number) => {
    merge();
    forms = cols.map((c) => propertyForm(c, ctx, { saved: saved?.columns?.find((x) => x.name === c.name && c.name !== "") }));
    box.replaceChildren(
      el("div", "cx-label", strings.columns),
      ...cols.map((c, i) => {
        const name = () => c.title || strings.newColumn;
        const heading = el("span", "cx-column-title", name());
        forms[i]!.element.addEventListener("input", () => (heading.textContent = name()));
        const move = (to: number) => {
          merge();
          cols.splice(to, 0, ...cols.splice(i, 1));
          render(to);
        };
        const tools = actions(
          action("arrow_upward", strings.up(name()), () => move(i - 1), ctx.locked || i === 0),
          action("arrow_downward", strings.down(name()), () => move(i + 1), ctx.locked || i === cols.length - 1),
          action("delete", strings.remove(name()), () => {
            merge();
            cols.splice(i, 1);
            render();
          }, ctx.locked),
        );
        return el("section", "cx-column", el("div", "cx-column-head", heading, tools), forms[i]!.element);
      }),
      button(strings.addColumn, "g-button cx-add", () => {
        merge();
        cols.push(blank());
        render(cols.length - 1);
      }, "add"),
    );
    box.querySelector<HTMLButtonElement>(".cx-add")!.disabled = ctx.locked || cols.length >= 10;
    if (focus !== undefined) box.querySelectorAll<HTMLElement>(".cx-column")[focus]?.querySelector<HTMLElement>("input")?.focus();
  };
  render();
  return {
    element: box,
    merge,
    check: () => {
      if (cols.length === 0) return strings.issue(strings.columns, strings.reasons.required!);
      const names = new Set<string>();
      for (const [i, f] of forms.entries()) {
        const problem = f.read();
        const title = cols[i]!.title || strings.newColumn;
        if (problem) return `${title}: ${problem}`;
        if (names.has(cols[i]!.name.toLowerCase())) return strings.issue(`${title} › ${strings.name}`, strings.reasons.duplicate!);
        names.add(cols[i]!.name.toLowerCase());
      }
      return undefined;
    },
  };
}

/** The target of a reference and its filter, in box; returns the check. */
function referenceField(p: Property, saved: Property | undefined, box: HTMLElement, ctx: FormContext, titleOf: (coll: string) => string): () => string | undefined {
  const targets = ctx.collections.filter((c) => c.active || c.collection === p.refersTo).map((c) => [c.collection, titleOf(c.collection)] as const);
  const target = select([["", ""], ...targets], p.refersTo ?? "", (v) => {
    p.refersTo = v;
    p.filter = "";
    void showFilter();
  });
  target.disabled = saved !== undefined;
  const filterBox = el("div", "cx-field cx-wide");
  box.append(field(strings.refersTo, target), filterBox);
  let bar: YawmsFilterBar | undefined;
  const showFilter = async () => {
    const list = p.refersTo;
    bar = undefined;
    filterBox.replaceChildren();
    if (!list) return;
    let meta;
    try {
      meta = await loadListMeta(list);
    } catch {
      return; // e.g. no access to the list: the filter stays as it is
    }
    if (!meta || p.refersTo !== list) return;
    let filter: FilterGroup = emptyFilter();
    try {
      if (p.filter) filter = JSON.parse(p.filter) as FilterGroup;
    } catch {
      // not a filter: start with none
    }
    // The builder edits a group; a single condition is one in a group.
    if (!("items" in filter)) filter = { op: "and", items: [filter] };
    const b = document.createElement("yawms-filterbar") as YawmsFilterBar;
    b.classList.add("cx-filter");
    filterBox.replaceChildren(el("span", "cx-label", strings.filter), b);
    b.configure({ fields: meta.fields, source: remoteSource(list), limits: meta.limits, searchFields: [], filter });
    b.inert = ctx.locked;
    b.addEventListener("change", () => {
      const f = b.value.filter;
      p.filter = f.items.length > 0 ? JSON.stringify(f) : "";
      box.dispatchEvent(new Event("change", { bubbles: true })); // the sub-tab keeps it
    });
    bar = b;
  };
  void showFilter();
  return () => {
    if (!p.refersTo) return strings.issue(strings.refersTo, strings.reasons.required!);
    return bar && !bar.applyOpen() ? "" : undefined; // the filter shows its mistake itself
  };
}

/** The own values of status field f of YaWMS: its own values and transitions are locked. */
function statusForm(f: SystemField, ext: StatusExtension, ctx: FormContext): Editor<StatusExtension> {
  const saved = ctx.info?.custom?.statuses.find((x) => x.field === f.name);
  const editor = valuesEditor({
    system: f.options ?? [],
    systemInitial: f.initial ?? [],
    systemTransitions: Object.entries(f.transitions ?? {}).map(([from, to]) => ({ from, to })),
    values: ext.values,
    saved: new Set((saved?.values ?? []).map((v) => v.value)),
    status: true,
    initial: [],
    transitions: ext.transitions,
    locked: ctx.locked,
  });
  const form = el("fieldset", "cx-form", editor.element);
  form.disabled = ctx.locked;
  const snapshot = (): StatusExtension => {
    const r = editor.read();
    return { field: f.name, values: r.values, transitions: r.transitions };
  };
  return { element: form, snapshot, read: () => undefined };
}

/**
 * A property, or the own values of a status field of YaWMS, in a sub-tab of
 * the Collections tab: OK hands it to the panel there (into the draft),
 * Cancel drops it. What is entered is kept in the tab's state.
 */
export function renderCollectionPart(panel: HTMLElement, template: HTMLTemplateElement, host: PartHost): View {
  panel.append(template.content.cloneNode(true));
  panel.classList.add("fn-list");
  const backName = query(panel, ".fn-list-name", HTMLElement);
  const crumb = query(panel, ".fn-current", HTMLLIElement);
  const content = query(panel, ".fn-content", HTMLElement);
  query(panel, ".fn-back", HTMLButtonElement).addEventListener("click", () => host.toList());
  backName.textContent = host.backTitle ?? strings.collections;

  const state = host.state as PartState;
  let editor: Editor<Property | StatusExtension> | undefined;
  let loads = 0;

  const root = el("section", "cx-panel cx-part");
  const bar = el("div", "rec-bar");
  const heading = el("h2", "rec-title");
  heading.tabIndex = -1;
  const error = el("p", "message cx-error");
  error.setAttribute("role", "alert");
  error.hidden = true;
  const body = el("div", "rec-body cx-body");
  root.append(bar, el("div", "rec-scroll", error, body));
  content.replaceChildren(root);

  const snapshot = () => (editor ? editor.snapshot() : state.work);
  const dirty = () => JSON.stringify(snapshot()) !== JSON.stringify(state.base);
  let timer = 0;
  const remember = () => {
    clearTimeout(timer);
    timer = window.setTimeout(() => {
      if (!editor) return;
      state.work = editor.snapshot();
      host.saveState(state);
    }, 0);
  };
  for (const type of ["input", "change", "click"]) body.addEventListener(type, remember);

  const say = (text: string) => {
    error.textContent = text;
    error.hidden = text === "";
  };
  const ok = () => {
    if (!editor) return;
    const problem = editor.read();
    if (problem !== undefined) {
      say(problem);
      return;
    }
    const answer = host.deliver({ kind: state.kind, name: state.name, work: editor.snapshot() } satisfies PartResult);
    if (!answer) say(strings.notConnected);
    else if (answer.error) say(answer.error);
    else host.close();
  };
  const cancel = () => {
    if (dirty() && !window.confirm(strings.discardConfirm)) return;
    host.close();
  };

  function build(data: Collections): void {
    const info = data.collections.find((c) => c.collection === state.collection && state.collection !== "");
    const locked = !data.canWrite;
    const ctx: FormContext = { info, collections: data.collections, locked };
    const untouched = JSON.stringify(state.work) === JSON.stringify(state.base);
    const work = structuredClone(state.work);
    let title: string;
    if (state.kind === "property") {
      editor = propertyForm(work as Property, ctx);
      title = (state.base as Property).title || strings.newProperty;
    } else {
      const f = (info?.system ? info.fields : []).find((x) => x.name === state.name);
      if (!f) {
        editor = undefined;
        say(strings.notConnected);
        body.replaceChildren();
        bar.replaceChildren(heading);
        return;
      }
      editor = statusForm(f, work as StatusExtension, ctx);
      title = f.title;
    }
    heading.textContent = title;
    crumb.textContent = title;
    root.setAttribute("aria-label", title);
    const tools = el("div", "rec-tools");
    if (locked) tools.append(button(strings.close, "g-button", () => host.close(), "close"));
    else tools.append(button(strings.ok, "primary", ok, "check"), button(strings.cancel, "g-button", cancel, "undo"));
    bar.replaceChildren(heading, tools);
    body.replaceChildren(editor.element);
    // As the form has it (trimmed, in order), so that only real changes count.
    if (untouched) {
      state.base = state.work = editor.snapshot();
      host.saveState(state);
    }
  }

  async function load(): Promise<void> {
    const n = ++loads;
    if (editor) state.work = editor.snapshot(); // what was entered stays
    try {
      const data = await loadCollections();
      if (n === loads) build(data);
    } catch (err) {
      if (n === loads) reportListError(err);
    }
  }
  void load();

  return {
    refresh: () => void load(),
    focus: () => (body.querySelector<HTMLElement>("input:not(:disabled), select:not(:disabled)") ?? heading).focus(),
    get dirty() {
      return dirty();
    },
  };
}

interface ValuesOptions {
  /** The values of YaWMS with their rules: shown, but locked. */
  system: OptionValue[];
  systemInitial: string[];
  systemTransitions: Transition[];
  values: OptionValue[];
  /** Keys that are saved already: they stay. */
  saved: Set<string>;
  /** With start values and transitions. */
  status: boolean;
  initial: string[];
  transitions: Transition[];
  locked: boolean;
}

/** A value being edited. Transitions name it by its id, so its key can change. */
interface ValueRow {
  id: number;
  v: OptionValue;
  system: boolean;
  saved: boolean;
  /** The key follows the title. */
  auto: boolean;
  start: boolean;
}

/** The table of the values of a choice or status and, for a status, the matrix of its transitions. */
function valuesEditor(opts: ValuesOptions): { element: HTMLElement; read(): { values: OptionValue[]; initial: string[]; transitions: Transition[] } } {
  const extends_ = opts.system.length > 0;
  let next = 0;
  let rows: ValueRow[] = [
    ...opts.system.map((v): ValueRow => ({ id: next++, v: { ...v }, system: true, saved: true, auto: false, start: opts.systemInitial.includes(v.value) })),
    ...opts.values.map((v): ValueRow => ({ id: next++, v: { ...v }, system: false, saved: opts.saved.has(v.value), auto: !opts.saved.has(v.value) && v.value === keyFrom(v.title), start: opts.initial.includes(v.value) })),
  ];
  const pairs = new Set<string>();
  for (const a of rows) {
    for (const b of rows) {
      const ts = a.system && b.system ? opts.systemTransitions : opts.transitions;
      if (a !== b && allows(ts, a.v.value, b.v.value)) pairs.add(`${a.id}>${b.id}`);
    }
  }

  const element = el("div", "cx-values cx-wide");
  const list = el("div");
  const matrix = el("div");
  const add = button(strings.addValue, "g-button cx-add", () => {
    const first = !extends_ && rows.length === 0;
    rows.push({ id: next++, v: { value: "", title: "" }, system: false, saved: false, auto: true, start: first });
    render();
    [...list.querySelectorAll<HTMLInputElement>("tbody tr:last-child input")][0]?.focus();
  }, "add");
  element.append(el("h3", "cx-heading", strings.values), list, ...(opts.locked ? [] : [add]), matrix);

  const nameOf = (r: ValueRow) => r.v.title || r.v.value || "…";

  const renderMatrix = () => {
    if (!opts.status || rows.length < 2) return matrix.replaceChildren();
    const body = rows.map((a) => {
      const th = el("th", "", nameOf(a));
      th.scope = "row";
      const tr = el("tr", "", th);
      for (const b of rows) {
        const key = `${a.id}>${b.id}`;
        const td = el("td", "cx-center");
        if (a !== b) {
          td.append(
            cellBox(strings.allow(nameOf(a), nameOf(b)), pairs.has(key), (on) => (on ? pairs.add(key) : pairs.delete(key)), a.system && b.system),
          );
        }
        tr.append(td);
      }
      return tr;
    });
    matrix.replaceChildren(el("h3", "cx-heading", strings.transitions), table("cx-matrix", [strings.fromTo, ...rows.map(nameOf)], body));
  };

  const render = () => {
    const first = opts.system.length; // own values stay after those of YaWMS
    const body = rows.map((r, i) => {
      const t = input(
        r.v.title,
        (v) => {
          r.v.title = v;
          if (r.auto) r.v.value = key.value = keyFrom(v);
        },
        { disabled: r.system, maxLength: 60 },
      );
      t.setAttribute("aria-label", strings.title);
      const key = input(
        r.v.value,
        (v) => {
          r.auto = false;
          r.v.value = v.trim();
        },
        { disabled: r.saved, maxLength: 40, spellcheck: false },
      );
      key.setAttribute("aria-label", strings.value);
      t.addEventListener("change", renderMatrix);
      const move = (to: number) => {
        rows = moved(rows, i, to);
        render();
      };
      const cells: (Node | string)[] = [t, key];
      if (opts.status) cells.push(cellBox(`${nameOf(r)}: ${strings.start}`, r.start, (on) => (r.start = on), extends_));
      if (extends_) {
        if (r.system) cells.push("");
        else {
          const like = select([["", ""], ...opts.system.map((s) => [s.value, s.title] as const)], r.v.behavesLike ?? "", (v) => (r.v.behavesLike = v));
          like.setAttribute("aria-label", strings.behavesLike);
          cells.push(like);
        }
      }
      cells.push(
        cellBox(
          `${nameOf(r)}: ${strings.active}`,
          !r.v.inactive,
          (on) => {
            if (on) delete r.v.inactive;
            else r.v.inactive = true;
          },
          r.system,
        ),
        r.system || opts.locked
          ? ""
          : actions(
              action("arrow_upward", strings.up(nameOf(r)), () => move(i - 1), i <= first),
              action("arrow_downward", strings.down(nameOf(r)), () => move(i + 1), i === rows.length - 1),
              action("delete", strings.remove(nameOf(r)), () => {
                rows = rows.filter((x) => x !== r);
                for (const p of [...pairs]) if (p.split(">").includes(String(r.id))) pairs.delete(p);
                render();
              }),
            ),
      );
      const tr = row(...cells);
      if (r.system) tr.className = "cx-system";
      return tr;
    });
    const heads = [strings.title, strings.value, ...(opts.status ? [strings.start] : []), ...(extends_ ? [strings.behavesLike] : []), strings.active, ""];
    list.replaceChildren(table("", heads, body));
    renderMatrix();
  };
  render();

  return {
    element,
    read: () => {
      const own = rows.filter((r) => !r.system);
      const transitions = rows
        .map((a) => ({
          from: a.v.value,
          to: rows.filter((b) => pairs.has(`${a.id}>${b.id}`) && !(a.system && b.system)).map((b) => b.v.value),
        }))
        .filter((t) => t.to.length > 0);
      return { values: own.map((r) => ({ ...r.v, title: r.v.title.trim() })), initial: own.filter((r) => r.start && !r.v.inactive).map((r) => r.v.value), transitions };
    },
  };
}

// The definitions of the menu point "Collections" (base.collection), without
// the DOM: what the server sends and takes (server/internal/child/
// collections.go), and what the screen (components/collections.ts) computes.

export type PropertyType =
  | "text"
  | "longtext"
  | "mltext"
  | "int"
  | "number"
  | "currency"
  | "date"
  | "datetime"
  | "bool"
  | "choice"
  | "status"
  | "reference"
  | "selector"
  | "link"
  | "rows";

/** The types a column of a table (rows) can have (store.ColumnTypes). */
export const columnTypes: readonly PropertyType[] = ["text", "int", "number", "currency", "date", "bool", "choice", "link"];

/** Whether values of type t name records of another list: they always have an index (store.PropertyType.IsReference). */
export function isReference(t: PropertyType): boolean {
  return t === "reference" || t === "selector";
}

/** A value of a choice or status. */
export interface OptionValue {
  value: string;
  title: string;
  /** Comes with YaWMS: locked. */
  system?: boolean;
  inactive?: boolean;
  /** Own values of a status field of YaWMS: the value whose meaning it shares. */
  behavesLike?: string;
}

export interface Transition {
  from: string;
  to: string[];
}

export interface Property {
  name: string;
  title: string;
  description?: string;
  type: PropertyType;
  active: boolean;
  required: boolean;
  hidden: boolean;
  /** The values get an index (a reference always has one); unique needs it. */
  index?: boolean;
  unique?: boolean;
  minLength?: number;
  maxLength?: number;
  /** Decimal text or "YYYY-MM-DD". */
  min?: string;
  max?: string;
  decimals?: number;
  unit?: string;
  currency?: string;
  default?: string;
  options?: OptionValue[];
  initial?: string[];
  transitions?: Transition[];
  refersTo?: string;
  /** A filter group as JSON. */
  filter?: string;
  /** A table (rows): its columns, always active and shown, without index and default; and its rows at most. */
  columns?: Property[];
  maxRows?: number;
}

/** Own values and transitions of a status field of YaWMS. */
export interface StatusExtension {
  field: string;
  values: OptionValue[];
  transitions: Transition[];
}

export interface Definition {
  /** Absent for a new one. */
  id?: string;
  collection: string;
  title: string;
  description: string;
  icon: string;
  active: boolean;
  history: boolean;
  properties: Property[];
  statuses: StatusExtension[];
  version?: number;
}

/** A field that comes with YaWMS; the rules of a status field are those of YaWMS only. */
export interface SystemField {
  name: string;
  title: string;
  type: string;
  options?: OptionValue[];
  initial?: string[];
  transitions?: Record<string, string[]>;
}

export interface CollectionInfo {
  collection: string;
  title: string;
  icon: string;
  system: boolean;
  active: boolean;
  fields: SystemField[];
  custom: Definition | null;
}

/** The rights of a role on a collection; inherited ones come from a wildcard. */
export interface RoleRights {
  role: string;
  name: string;
  version: number;
  rights: string[];
  inherited: string[];
}

export interface Issue {
  path: string;
  reason: string;
  count?: number;
}

export const individualPrefix = "ind.";

/** The property a new collection of one's own starts with (store.NameProperty): lists and references show it beside the code. */
export function nameProperty(): Property {
  return { name: "name", title: "Name", type: "text", active: true, required: false, hidden: false, maxLength: 100 };
}

/** The definition to edit: a copy of the saved one, or an empty one. */
export function draftOf(info: CollectionInfo | undefined): Definition {
  if (info?.custom) return structuredClone(info.custom);
  return {
    collection: info?.collection ?? individualPrefix,
    title: "",
    description: "",
    icon: info ? "" : "table_rows",
    active: true,
    history: true,
    properties: info ? [] : [nameProperty()],
    statuses: [],
  };
}

/** Whether a property of type t can have an index, and a unique one (store.Indexable). */
export function indexable(t: PropertyType): { index: boolean; unique: boolean } {
  if (t === "longtext" || t === "mltext" || t === "rows") return { index: false, unique: false };
  if (t === "bool" || t === "choice" || t === "status" || t === "selector") return { index: true, unique: false };
  return { index: true, unique: true };
}

/** Words of a title, without accents and other signs. */
function words(title: string): string[] {
  return title
    .replace(/ß/g, "ss")
    .replace(/[äÄ]/g, "ae")
    .replace(/[öÖ]/g, "oe")
    .replace(/[üÜ]/g, "ue")
    .normalize("NFD")
    .replace(/[\u0300-\u036f]/g, "")
    .split(/[^A-Za-z0-9]+/)
    .filter((w) => w !== "");
}

/** A property name made from its title: "Packed at" → "packedAt". */
export function nameFrom(title: string): string {
  const name = words(title)
    .map((w, i) => (i === 0 ? w.toLowerCase() : w.charAt(0).toUpperCase() + w.slice(1).toLowerCase()))
    .join("");
  return name.replace(/^[0-9]+/, "").replace(/^[A-Z]/, (c) => c.toLowerCase()).slice(0, 40);
}

/** A collection's name (after "ind.") made from its title, in lower case: "Packed goods" → "packed_goods". */
export function collectionNameFrom(title: string): string {
  return keyFrom(title).replace(/^[0-9_]+/, "");
}

/** The key of a value made from its title: "In use" → "in_use". */
export function keyFrom(title: string): string {
  return words(title).join("_").toLowerCase().slice(0, 40);
}

/** Whether from may change to to. */
export function allows(ts: readonly Transition[], from: string, to: string): boolean {
  return ts.some((t) => t.from === from && t.to.includes(to));
}

/** list with the item at from moved to to; list itself if to is outside. */
export function moved<T>(list: readonly T[], from: number, to: number): T[] {
  const out = [...list];
  if (to < 0 || to >= out.length) return out;
  const [item] = out.splice(from, 1);
  out.splice(to, 0, item!);
  return out;
}

/** The index of the property (or, kind "statuses", the field) an issue belongs to; -1: none. */
export function issueIndex(issue: Issue, kind: "properties" | "statuses"): number {
  const m = /^(\w+)\.(\d+)(\.|$)/.exec(issue.path);
  return m && m[1] === kind ? Number(m[2]) : -1;
}

/** What an export file says it is. */
export const exportKind = "yawms.collection";

/** An exported definition: what Import takes, in this or another installation. */
export interface DefinitionFile {
  kind: typeof exportKind;
  format: 1;
  definition: Omit<Definition, "id" | "version">;
}

/** The export of a collection: what was added to it, without id and version. */
export function exportOf(info: CollectionInfo): DefinitionFile {
  const { id: _id, version: _version, ...definition } = draftOf(info);
  return { kind: exportKind, format: 1, definition };
}

const isObject = (v: unknown): v is Record<string, unknown> => typeof v === "object" && v !== null && !Array.isArray(v);

/** The definition in an export file (parsed JSON); undefined if it is none. The server checks the rest. */
export function importedDefinition(file: unknown): Definition | undefined {
  if (!isObject(file) || file.kind !== exportKind || file.format !== 1 || !isObject(file.definition)) return undefined;
  const d = file.definition;
  const text = (v: unknown) => (typeof v === "string" ? v : "");
  const flag = (v: unknown) => (typeof v === "boolean" ? v : true);
  const list = (v: unknown) => (Array.isArray(v) ? v.filter(isObject) : []);
  if (typeof d.collection !== "string" || !/^(ind|base)\.\S+$/.test(d.collection.trim())) return undefined;
  return {
    collection: d.collection.trim(),
    title: text(d.title),
    description: text(d.description),
    icon: text(d.icon),
    active: flag(d.active),
    history: flag(d.history),
    properties: list(d.properties) as unknown as Property[],
    statuses: list(d.statuses) as unknown as StatusExtension[],
  };
}

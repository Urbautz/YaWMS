// Types of the data grid module (docs/TECH_STACK.md §5.3). The module is
// standalone: it imports nothing from the rest of the app. The app plugs in
// the data through a DataSource.
//
// The shapes match the server's list API (server/internal/list).

/**
 * codes: a list of codes (e.g. a user's roles); in a filter, eq means "contains".
 * rows: a small table, rows of the sub-fields (fields); mltext: a Multi
 * Language Text, rows of a language (lang) and the text in it (text).
 */
export type FieldType = "code" | "string" | "text" | "number" | "int" | "bool" | "datetime" | "date" | "choice" | "codes" | "rows" | "mltext" | "condition";

export type Op =
  | "eq"
  | "ne"
  | "like"
  | "notLike"
  | "gt"
  | "ge"
  | "lt"
  | "le"
  | "between"
  | "in"
  | "notIn"
  | "empty"
  | "notEmpty";

/** A single value: text, number (decimals may come as strings), bool or null (no value). */
export type Scalar = string | number | boolean | null;

/** A row of a table field (rows, mltext): its sub-fields' values. */
export type TableRow = Record<string, Scalar>;

/** A value of a record's field: a list of codes for codes fields, rows for tables. */
export type FieldValue = Scalar | string[] | TableRow[];

/** The sub-fields of a Multi Language Text. */
export const mltextLang = "lang";
export const mltextText = "text";

/** The key of a row under which the currency of the company that the reference field ref names comes (FieldDef.currencyOf). */
export function currencyKey(ref: string): string {
  return `${ref}@currency`;
}

/** The value of a codes field that stands for all (also those added later). */
export const allCodes = "*";

/** A value of a choice field. */
export interface Choice {
  value: string;
  title: string;
  /** Comes with YaWMS. */
  system?: boolean;
  /** Records keep it, but none can get it any more. */
  inactive?: boolean;
}

/** A record a reference field can name. */
export interface Target {
  code: string;
  name: string;
}

/** A field of a list: column, filter field and form field. */
export interface FieldDef {
  name: string;
  title: string;
  type: FieldType;
  unit?: string;
  /** Not shown as a column until the user adds it. */
  hidden?: boolean;
  /** A long text only the detail panel shows: the rows of a query come without it (DataSource.row has it). No column, but a filter field. */
  detailOnly?: boolean;
  /** A technical text (JSON, a stack trace): monospaced, with its line breaks. */
  mono?: boolean;
  /** Managed by the server, never edited. */
  readOnly?: boolean;
  /** Set when created, then never changed. */
  immutable?: boolean;
  required?: boolean;
  pattern?: string;
  minLength?: number;
  maxLength?: number;
  /** Numbers must be > 0. */
  positive?: boolean;
  /** Limits of numbers (decimal text) and dates ("YYYY-MM-DD"). */
  min?: string;
  max?: string;
  /** At most so many decimals. */
  decimals?: number;
  /** The number is an amount in this currency (ISO 4217). */
  currency?: string;
  /** The text is a web address. */
  link?: boolean;
  /** Text is stored in lower case (usernames). */
  lowercase?: boolean;
  /** codes: may be ["*"], all. */
  all?: boolean;
  /** The part of the record the field belongs to, e.g. "Address": a heading over its fields in the form. */
  group?: string;
  /** The values of a choice, in order; of a codes field, the values offered. */
  options?: Choice[];
  /** Status fields: the values of a new record, and those each value may change to. */
  initial?: string[];
  transitions?: Record<string, string[]>;
  /** Value of a new record. */
  default?: Scalar;
  /** Help under the input while editing; the tooltip where there is no tip. */
  description?: string;
  /** The tooltip of the column title and the label in the detail panel: what the field means. */
  tip?: string;
  /** The list whose records the field names by their key, e.g. base.devicetype. */
  refersTo?: string;
  /** Tables (rows, mltext): the sub-fields of a row, and at most so many rows. */
  fields?: FieldDef[];
  maxRows?: number;
  /** Put between the values of a row where rows are shown as text: "MPN:A-100", "600 × 400 × 300 mm". */
  join?: string;
  /** The field is used only while this bool field is true (with shownFor: this choice field has one of those values): hidden otherwise, and its value removed on save. */
  shownIf?: string;
  shownFor?: string[];
  /** The number range whose numbers the field holds (e.g. WORKFLOW_RUN): a UUID, kept as 32 hex digits, is shown with its dashes. */
  numberRange?: string;
  /** Bool fields that cannot be true while this bool field is (both ways): the form disables them while it is ticked. */
  excludes?: string[];
  /** The number is an amount in the currency of the company this reference field names (row[currencyKey(currencyOf)]). */
  currencyOf?: string;
  /** A condition (type condition, a filter tree as JSON) of the list this field of the record names (a plausibility rule's list). */
  conditionOf?: string;
  /** The name of a property (one that can be changed) of the list this field of the record names; in a table, a field of the record too. */
  fieldOf?: string;
  /** A value, as text, of the property the sub-field valueFor of the same row names (a fieldOf field). */
  valueFor?: string;
  /** The filter operators the field allows. */
  ops: Op[];
  groupable: boolean;
}

export interface SortKey {
  field: string;
  desc?: boolean;
}

export interface Limits {
  maxDepth: number;
  maxConditions: number;
  maxValues: number;
  maxValueLength: number;
  maxGroup: number;
  maxLimit: number;
}

/** A list as the server describes it. */
export interface ListMeta {
  id: string;
  title: string;
  /** The field naming a record (its code) and a descriptive one (its name). */
  key: string;
  label: string;
  fields: FieldDef[];
  defaultSort: SortKey[];
  search: string[];
  limits: Limits;
  /** May change records, maybe only some fields (the others come read-only). */
  canWrite: boolean;
  /** May create records; absent: as canWrite. */
  canCreate?: boolean;
  /**
   * The field (a company code) of the company a record belongs to: the
   * company chosen in the session presets the filter, and a new record.
   */
  companyField?: string;
  /** Fields no two records may share: a new record made from another one starts without them. */
  unique?: string[];
  /** The fields that name a record together (the key alone, or e.g. SKU and HU type), without the company. */
  keyFields?: string[];
  canDelete: boolean;
  /** May see the history of records and the list as of a past time. */
  canHistory: boolean;
  /** The changes of its records are kept. */
  history: boolean;
  /** May add comments and documents to records. */
  canComment: boolean;
  /** Its records take no comments and documents. */
  noNotes?: boolean;
  /** Lists whose records refer to this list's records (only those the role may read). */
  related?: Relation[];
  /** Records that cannot be changed or deleted. */
  locks?: Lock[];
  /** What can be done with a record besides changing and deleting it (only what the role may do). */
  actions?: RecordAction[];
  /** Opening a row opens the record it names instead (My tasks: the object of the run). */
  opens?: RowOpens;
}

/** The fields of a row that name another record: its list, its id and its key, shown as the title. */
export interface RowOpens {
  list: string;
  record: string;
  key: string;
}

/** The records whose field has one of values cannot be changed (unless deleteOnly) or deleted. */
export interface Lock {
  field: string;
  values: Scalar[];
  deleteOnly?: boolean;
}

/** Something that can be done with a record, e.g. set a user's password. */
export interface RecordAction {
  name: string;
  title: string;
  /** Material icon. */
  icon: string;
  /** Asked before it runs; %s is the record's name. */
  confirm?: string;
  /** The dialog that asks for its parameters (RecordConfig.dialogs), with the data DataSource.actionData gives. */
  dialog?: string;
  /** The list runs it on each selected record, with its progress and result in the message bar. */
  multi?: boolean;
  /** It gives a report of what it did (ActionResult.report), shown in the message bar. */
  reports?: boolean;
}

/** What an action's dialog shows: the data of the record, and what the user gave before with the errors the server found. */
export interface ActionDialogInput {
  /** The action's title. */
  heading: string;
  /** The record, e.g. "Box-1 · Box". */
  record: string;
  data: unknown;
  /** What the dialog gave last time, which the server refused (errors: path → reason). */
  params?: unknown;
  errors?: Record<string, string>;
}

/** Asks for the parameters of an action: resolves with them, or undefined if the user cancels. */
export type ActionDialog = (input: ActionDialogInput) => Promise<unknown>;

/** A list of records that refer to a record by its key: the records of list with field = the key. */
export interface Relation {
  list: string;
  field: string;
  title: string;
  /** Further fields of the related list equal to fields of the record (related field → field of the record), e.g. the company of an SKU. */
  with?: Record<string, string>;
  /** The records of the same list with the same value of field as the record, not the record itself: e.g. the items of a family. */
  siblings?: boolean;
}

/** A group of the filter: its items combined with and/or, possibly negated (brackets). */
export interface FilterGroup {
  op: "and" | "or";
  not?: boolean;
  items: FilterNode[];
}

/**
 * A condition of the filter. between has two values, in/notIn a list,
 * empty/notEmpty none. In the conditions of plausibility rules only:
 * valueField compares with that field instead of a value (=, ≠, <, ≤, >, ≥).
 */
export interface FilterCondition {
  field: string;
  op: Op;
  value?: Scalar;
  values?: Scalar[];
  valueField?: string;
}

/** The operators of a comparison with a field, and of a count. */
export type CompareOp = "eq" | "ne" | "gt" | "ge" | "lt" | "le";
export const compareOps: readonly CompareOp[] = ["eq", "ne", "gt", "ge", "lt", "le"];

/**
 * In the conditions of plausibility rules only: the number of the records
 * of another list that refer to the record (ref, "<list>:<field>", a
 * Relation of its list), of them those where matches, compared by cmp with value.
 */
export interface FilterCount {
  op: "count";
  ref: string;
  where?: FilterGroup;
  cmp: CompareOp;
  value: number;
}

export type FilterNode = FilterGroup | FilterCondition | FilterCount;

export function isGroup(n: FilterNode): n is FilterGroup {
  return "items" in n;
}

export function isCount(n: FilterNode): n is FilterCount {
  return n.op === "count";
}

/** A record. id and version are always there. */
export interface Row {
  id: string;
  version?: number;
  [field: string]: unknown;
}

/**
 * An aggregate function of a column: distinct non-empty values (every
 * type), sum and average (numbers), minimum and maximum (all but yes/no),
 * the number of yes or no (yes/no); none shows nothing.
 */
export type AggFn = "distinct" | "sum" | "avg" | "min" | "max" | "yes" | "no" | "none";

/** A field's aggregates: those requested (QueryRequest.aggregate). Decimals come as strings. */
export interface Aggregates {
  distinct?: number;
  sum?: number | string;
  avg?: number | string;
  /** Absent where no row has a value. */
  min?: Scalar;
  max?: Scalar;
  yes?: number;
  no?: number;
}

export interface Totals {
  count: number;
  aggregates: Record<string, Aggregates>;
}

export interface GroupResult {
  /** The group's value; days of datetimes as "YYYY-MM-DD"; null: no value. */
  key: Scalar;
  count: number;
  aggregates: Record<string, Aggregates>;
}

export interface QueryRequest {
  filter?: FilterGroup;
  search?: string;
  sort?: SortKey[];
  group?: string[];
  /** Keys of the opened groups, outermost first. */
  groupPath?: Scalar[];
  offset: number;
  limit: number;
  totals?: boolean;
  /** Aggregates to compute: "field:fn" (fn an AggFn but none), or "field" for its defaults. Absent: the defaults of all fields; []: none. */
  aggregate?: string[];
  /** RFC 3339: the data as it was at this time (from the history). */
  asOf?: string;
  /** The language Multi Language Texts are sorted by. */
  lang?: string;
}

export interface QueryResult {
  rows?: Row[];
  groups?: GroupResult[];
  /** Rows, or groups in groups mode. */
  total: number;
  totals?: Totals;
}

export interface ValueCount {
  value: Scalar;
  count: number;
}

export interface SaveRequest {
  /** Absent for a new record. */
  id?: string;
  version?: number;
  values: Record<string, FieldValue>;
  /** Codes of the warning rules the user saves despite. */
  confirmed?: string[];
}

/** A plausibility rule a record breaks (details.rules of the errors "invalid" and "warnings"). */
export interface RuleViolation {
  code: string;
  title: string;
  severity: "error" | "warning";
  message: string;
  /** The fields to show it at; none: the record as a whole. */
  fields: string[];
}

/** A record as saved, or after an action; secret: to show once, e.g. a temporary password. */
export interface SaveResult {
  row: Row;
  secret?: string;
  /** The workflow run steps the save or action completed. */
  completed?: CompletedStep[];
}

/** What an action gives: as a save, but row is null when the record left the list with it (an approved task leaves My tasks). */
export interface ActionResult extends Omit<SaveResult, "row"> {
  row: Row | null;
  /** What the action did, e.g. how many locations it created (RecordAction.reports). */
  report?: string;
}

/** A workflow run step that a save or an action completed; runDone: it was the last one. */
export interface CompletedStep {
  run: string;
  workflow: string;
  step: string;
  title: string;
  runDone?: boolean;
}

/**
 * Where the grid gets its data. Methods reject with a DataError for answers
 * the user can act on (invalid filter, invalid values, version conflict …).
 * The time zone for days is the data source's business.
 */
export interface DataSource {
  query(q: QueryRequest, signal: AbortSignal): Promise<QueryResult>;
  values(field: string, filter: FilterGroup | undefined, search: string, prefix: string, signal: AbortSignal, asOf?: string): Promise<ValueCount[]>;
  /** The record now, or with asOf as it was then. */
  row(id: string, asOf?: string): Promise<Row>;
  save(req: SaveRequest): Promise<SaveResult>;
  /** Runs the action name on record id, if it is still at version, with its dialog's params; rejects like save (also "locked"). */
  action?(name: string, id: string, version: number, params?: unknown): Promise<ActionResult>;
  /** The data of the dialog of action name for record id (RecordAction.dialog). */
  actionData?(name: string, id: string): Promise<unknown>;
  /** Deletes a record that is still at version; rejects with "inUse" (details.uses) if others refer to it. */
  delete(id: string, version: number): Promise<void>;
  history(id: string): Promise<HistoryResult>;
  /** The records the reference field may name that match the typed text. */
  /** At most 50 records, or limit (at most maxPickTargets, for a picker). */
  targets?(field: string, search: string, signal: AbortSignal, limit?: number): Promise<Target[]>;
}

/** One change of a record. */
export interface HistoryEntry {
  version: number;
  op: "create" | "update" | "delete" | "baseline";
  /** RFC 3339. */
  changedAt: string;
  /** Who: user:<name>, system:dad, workflow:<code> … */
  changedBy: string;
  /** The code of the workflow run whose system action made the change. */
  workflowRun?: string;
  /** The request that made the change, in the log; only for roles that may read the log. */
  requestId?: string;
  /** The state after the change (for delete: the last state). */
  row: Row;
  /** Fields the change set whose values are not recorded. */
  redacted?: string[];
}

export interface HistoryResult {
  /** Newest first. */
  entries: HistoryEntry[];
  /** There are older entries. */
  more?: boolean;
}

/** A reference that keeps a record from being deleted. */
export interface Use {
  title: string;
  count: number;
}

/**
 * A failed data request. code: "network", "forbidden", "notFound",
 * "invalidFilter" (details: path, field, reason), "invalid" (details.fields:
 * field → reason), "versionConflict", "unavailable" …
 */
export class DataError extends Error {
  // Plain fields, not parameter properties: node:test runs this file with
  // type stripping only.
  readonly code: string;
  readonly details: Record<string, unknown>;

  constructor(code: string, details: Record<string, unknown> = {}) {
    super(`data: ${code}`);
    this.code = code;
    this.details = details;
  }
}

/** The colors of the coloring rules: a soft background with text in the color. */
export const colorNames = ["red", "orange", "yellow", "green", "blue", "purple", "grey"] as const;
export type ColorName = (typeof colorNames)[number];

/** A coloring rule: rows where filter holds get color (and bold), on the whole row or on columns only. */
export interface ColorRule {
  filter: FilterGroup;
  color: ColorName;
  bold?: boolean;
  /** The columns to color; absent or empty: the whole row. */
  columns?: string[];
}

/** At most so many coloring rules per view (server/internal/list/saved.go maxColors). */
export const maxColorRules = 20;

/** What a list view remembers (per tab): filter, layout and the open record. */
export interface ViewState {
  filter?: FilterGroup;
  search?: string;
  sort?: SortKey[];
  group?: string[];
  /** Visible columns, in order. */
  columns?: string[];
  /** Column widths in px. */
  widths?: Record<string, number>;
  /** Aggregate shown per column in group lines and the footer; absent: the type's default. */
  aggregates?: Record<string, AggFn>;
  /** The first so many visible columns stay in place when scrolling sideways. */
  frozen?: number;
  /** The coloring rules, in order: the first that holds for a row (or a cell) colors it. */
  colors?: ColorRule[];
  /** Id of the record open in the detail panel. */
  open?: string;
  /** Width of the detail panel in px. */
  panel?: number;
  /** RFC 3339: the list shows the data as it was then. */
  asOf?: string;
  /** Minutes between automatic refreshes; absent: off. */
  autoRefresh?: number;
}

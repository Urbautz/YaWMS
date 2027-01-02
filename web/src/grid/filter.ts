// The filter model: operators, checks and helpers for the filter tree
// (types.ts: FilterGroup, FilterCondition). The tree goes to the server
// as is; the server checks it again (server/internal/list/filter.go).

import { formatKey, mltextShown, toLocalInput } from "./format.ts";
import { describeRelative, isRelative } from "./reldate.ts";
import {
  type CompareOp,
  compareOps,
  type FieldDef,
  type FilterCondition,
  type FilterCount,
  type FilterGroup,
  type FilterNode,
  isCount,
  isGroup,
  type Limits,
  type Op,
  type Scalar,
} from "./types.ts";

/** How many values an operator takes. */
export type Arity = "none" | "one" | "two" | "list";

export function arity(op: Op): Arity {
  switch (op) {
    case "empty":
    case "notEmpty":
      return "none";
    case "between":
      return "two";
    case "in":
    case "notIn":
      return "list";
    default:
      return "one";
  }
}

/** Operator labels for the builder and the chips, ready for the i18n catalog. */
export const opLabels: Record<Op, string> = {
  eq: "=",
  ne: "≠",
  like: "like",
  notLike: "not like",
  gt: ">",
  ge: "≥",
  lt: "<",
  le: "≤",
  between: "between",
  in: "is one of",
  notIn: "is none of",
  empty: "is empty",
  notEmpty: "is not empty",
};

/** Longer operator names, for the operator select. */
export const opNames: Record<Op, string> = {
  eq: "equals",
  ne: "does not equal",
  like: "like (contains, * ?)",
  notLike: "not like",
  gt: "greater than",
  ge: "greater or equal",
  lt: "less than",
  le: "less or equal",
  between: "between",
  in: "is one of",
  notIn: "is none of",
  empty: "is empty",
  notEmpty: "is not empty",
};

/** Date operators read better as before/after. */
export const dateOpNames: Partial<Record<Op, string>> = {
  eq: "on",
  ne: "not on",
  gt: "after",
  ge: "on or after",
  lt: "before",
  le: "on or before",
  between: "between",
};

export const strings = {
  and: "and",
  or: "or",
  not: "not",
  count: (what: string, where: string) => (where ? `Number of ${what} with ${where}` : `Number of ${what}`),
} as const;

export function emptyFilter(): FilterGroup {
  return { op: "and", items: [] };
}

/** What values of a field compare as (rule conditions); "" for none. */
export function kindOf(f: FieldDef): "number" | "text" | "date" | "datetime" | "bool" | "" {
  switch (f.type) {
    case "number":
    case "int":
      return "number";
    case "code":
    case "string":
    case "text":
    case "choice":
      return "text";
    case "date":
    case "datetime":
    case "bool":
      return f.type;
    default:
      return "";
  }
}

/** Whether field a can be compared by op with field b, as the server allows (rules.go comparable): a codes field contains a text. */
export function comparableFields(a: FieldDef, b: FieldDef, op: Op): boolean {
  if (!(compareOps as readonly string[]).includes(op) || a.name === b.name) return false;
  if (a.type === "codes") return (op === "eq" || op === "ne") && kindOf(b) === "text";
  const k = kindOf(a);
  if (k === "" || k !== kindOf(b)) return false;
  return k !== "bool" || op === "eq" || op === "ne";
}

/** A new count of the records of target, none of them. */
export function newCount(target: CountTarget): FilterCount {
  return { op: "count", ref: target.ref, cmp: "eq" satisfies CompareOp, value: 0 };
}

/** A new condition on field f with its first operator. */
export function newCondition(f: FieldDef): FilterCondition {
  const op = f.ops[0] ?? "eq";
  return withOp({ field: f.name, op }, op, f);
}

/** c with operator op, keeping what values still fit. */
export function withOp(c: FilterCondition, op: Op, f: FieldDef): FilterCondition {
  const first = c.value ?? c.values?.[0] ?? (f.type === "bool" ? true : f.type === "choice" ? (f.options?.[0]?.value ?? null) : null);
  switch (arity(op)) {
    case "none":
      return { field: c.field, op };
    case "one":
      return { field: c.field, op, value: first };
    case "two":
      return { field: c.field, op, values: [first, c.values?.[1] ?? null] };
    case "list":
      return { field: c.field, op, values: c.values?.filter((v) => v !== null) ?? (first === null ? [] : [first]) };
  }
}

/** Whether c has the values its operator needs (a count: a reference and a number). */
export function isComplete(c: FilterCondition | FilterCount): boolean {
  if (isCount(c)) return c.ref !== "" && Number.isInteger(c.value) && c.value >= 0;
  if (c.valueField) return arity(c.op) === "one" && c.valueField !== "";
  const filled = (v: Scalar | undefined) => v !== undefined && v !== null && v !== "";
  switch (arity(c.op)) {
    case "none":
      return true;
    case "one":
      return filled(c.value);
    case "two":
      return c.values?.length === 2 && c.values.every(filled);
    case "list":
      return (c.values?.length ?? 0) > 0;
  }
}

/** Number of conditions in the tree. */
export function countConditions(n: FilterNode): number {
  return isGroup(n) ? n.items.reduce((s, i) => s + countConditions(i), 0) : 1;
}

/** Nesting depth of groups (a root without groups inside: 1). */
export function depth(n: FilterNode): number {
  return isGroup(n) ? 1 + Math.max(0, ...n.items.map(depth)) : 0;
}

/**
 * The tree simplified: empty groups removed, a non-negated group with one
 * item replaced by that item, non-negated groups merged into a parent with
 * the same operator. The root stays a group.
 */
export function normalize(root: FilterGroup): FilterGroup {
  const simplify = (n: FilterNode): FilterNode | undefined => {
    if (!isGroup(n)) return n;
    const items: FilterNode[] = [];
    for (const i of n.items) {
      const s = simplify(i);
      if (!s) continue;
      if (isGroup(s) && !s.not && s.op === n.op) items.push(...s.items);
      else items.push(s);
    }
    if (items.length === 0) return undefined;
    if (items.length === 1 && !n.not) return items[0];
    return n.not ? { op: n.op, not: true, items } : { op: n.op, items };
  };
  const s = simplify(root);
  if (!s) return emptyFilter();
  if (isGroup(s) && !s.not) return s;
  return { op: "and", items: [s] };
}

/** The tree without incomplete conditions. */
export function dropIncomplete(root: FilterGroup): FilterGroup {
  const walk = (g: FilterGroup): FilterGroup => ({
    ...g,
    items: g.items.flatMap((i): FilterNode[] => (isGroup(i) ? [walk(i)] : isComplete(i) ? [i] : [])),
  });
  return walk(root);
}

/**
 * The tree relaxed so that it no longer restricts field (for the value
 * picker: which values could the field take under the rest of the filter).
 * Simply dropping the conditions would be wrong: inside an OR, dropping one
 * makes the filter stricter. So each condition on field becomes "true" where
 * it counts positively and "false" under an odd number of NOTs, and the
 * constants are folded away. The result matches every row the tree matched.
 */
export function withoutField(root: FilterGroup, field: string): FilterGroup {
  const walk = (g: FilterGroup, positive: boolean): FilterGroup | boolean => {
    const inner = g.not ? !positive : positive;
    const items: FilterNode[] = [];
    let constant: boolean | undefined;
    for (const i of g.items) {
      const r = isGroup(i) ? walk(i, inner) : !isCount(i) && (i.field === field || i.valueField === field) ? inner : i;
      if (typeof r !== "boolean") items.push(r);
      // true decides an OR, false decides an AND; the other value is neutral.
      else if (r === (g.op === "or")) constant = r;
    }
    let value: FilterGroup | boolean;
    if (constant !== undefined) value = constant;
    else if (items.length === 0 && g.items.length > 0) value = g.op === "and";
    else return { ...g, items };
    return g.not ? !value : value;
  };
  const r = walk(root, true);
  // false means the tree matched nothing anyway: keep it as it is.
  if (r === true) return emptyFilter();
  return normalize(r === false ? root : r);
}

/** The node at path (indexes into items from the root). */
export function nodeAt(root: FilterGroup, path: readonly number[]): FilterNode | undefined {
  let n: FilterNode = root;
  for (const i of path) {
    if (!isGroup(n)) return undefined;
    const next: FilterNode | undefined = n.items[i];
    if (!next) return undefined;
    n = next;
  }
  return n;
}

/** A copy of the tree with the node at path replaced (undefined removes it). */
export function replaceAt(root: FilterGroup, path: readonly number[], node: FilterNode | undefined): FilterGroup {
  if (path.length === 0) {
    if (node && isGroup(node)) return node;
    return node ? { op: "and", items: [node] } : emptyFilter();
  }
  const [i, ...rest] = path as [number, ...number[]];
  const items = [...root.items];
  const child = items[i];
  if (rest.length === 0) {
    if (node) items[i] = node;
    else items.splice(i, 1);
  } else if (child && isGroup(child)) {
    items[i] = replaceAt(child, rest, node);
  }
  return { ...root, items };
}

/** A deep copy, for editing a draft. */
export function clone<T extends FilterNode>(n: T): T {
  return structuredClone(n);
}

export function fieldMap(fields: readonly FieldDef[]): Map<string, FieldDef> {
  return new Map(fields.map((f) => [f.name, f]));
}

/** A value as shown in chips. */
export function valueText(f: FieldDef | undefined, v: Scalar | undefined): string {
  if (v === undefined) return "";
  if (!f) return String(v);
  if ((f.type === "date" || f.type === "datetime") && isRelative(v)) return describeRelative(v);
  if (f.type === "code" || f.type === "string" || f.type === "text" || f.type === "codes" || f.type === "rows" || f.type === "mltext") return v === null || v === "" ? formatKey(f, v) : `"${v}"`;
  return formatKey(f, v);
}

/** What describe needs to know of counts: the referring lists by ref, with their title and fields. */
export interface CountTarget {
  ref: string;
  title: string;
  fields: FieldDef[];
}

/** A condition or group in words, for chips: Code like "F*", (Active = Yes or Max. load > 100 kg). */
export function describe(n: FilterNode, fields: Map<string, FieldDef>, nested = false, counts: readonly CountTarget[] = []): string {
  if (isGroup(n)) {
    const inner = n.items.map((i) => describe(i, fields, true, counts)).join(` ${n.op === "and" ? strings.and : strings.or} `);
    const s = nested || n.not ? `(${inner})` : inner;
    return n.not ? `${strings.not} ${s}` : s;
  }
  if (isCount(n)) {
    const target = counts.find((c) => c.ref === n.ref);
    const where = n.where && n.where.items.length > 0 ? describe(n.where, fieldMap(target?.fields ?? []), false) : "";
    return `${strings.count(target?.title ?? n.ref, where)} ${opLabels[n.cmp]} ${n.value}`;
  }
  const f = fields.get(n.field);
  const title = f?.title ?? n.field;
  const op = f?.type === "datetime" || f?.type === "date" ? (dateOpNames[n.op] ?? opLabels[n.op]) : opLabels[n.op];
  if (n.valueField) return `${title} ${op} ${fields.get(n.valueField)?.title ?? n.valueField}`;
  switch (arity(n.op)) {
    case "none":
      return `${title} ${op}`;
    case "one":
      return `${title} ${op} ${valueText(f, n.value)}`;
    case "two":
      return `${title} ${op} ${valueText(f, n.values?.[0])} – ${valueText(f, n.values?.[1])}`;
    case "list":
      return `${title} ${op} ${(n.values ?? []).map((v) => valueText(f, v)).join(", ")}`;
  }
}

/**
 * The conditions that keep the rows with value v in field f, for "Add to
 * filter" in the context menu of a cell: = the value; a date-time the
 * day it is on in the preferred time zone (the filter takes days); codes
 * each code (= contains it); a
 * Multi Language Text like its text in the content language; no value:
 * is empty. undefined: f cannot be filtered by the value.
 */
export function conditionsFor(f: FieldDef, v: unknown, limits: Limits): FilterCondition[] | undefined {
  const can = (op: Op) => f.ops.includes(op);
  const fits = (s: Scalar) => typeof s !== "string" || s.length <= limits.maxValueLength;
  const one = (op: Op, value: Scalar): FilterCondition[] | undefined => (can(op) && fits(value) ? [{ field: f.name, op, value }] : undefined);
  const empty = (): FilterCondition[] | undefined => (can("empty") ? [{ field: f.name, op: "empty" }] : undefined);
  if (v === null || v === undefined || v === "") return empty();
  switch (f.type) {
    case "codes": {
      const codes = Array.isArray(v) ? [...new Set(v.filter((c): c is string => typeof c === "string" && c !== ""))] : [];
      if (codes.length === 0) return empty();
      if (!can("eq") || !codes.every(fits)) return undefined;
      return codes.map((value) => ({ field: f.name, op: "eq", value }));
    }
    case "mltext": {
      const t = mltextShown(v).trim();
      return t === "" ? empty() : one("like", t);
    }
    case "datetime": {
      const day = typeof v === "string" ? toLocalInput(v).slice(0, 10) : "";
      return /^\d{4}-\d{2}-\d{2}$/.test(day) ? one("eq", day) : undefined;
    }
    case "rows":
    case "condition":
      return undefined;
    default:
      return typeof v === "string" || typeof v === "number" || typeof v === "boolean" ? one("eq", v) : undefined;
  }
}

/**
 * root with the conditions added by AND: to its items if it is an AND,
 * else around it; those it has already are not added again. "limit": the
 * filter would have more conditions or levels than limits allow.
 */
export function withConditions(root: FilterGroup, add: readonly FilterCondition[], limits: Limits): FilterGroup | "limit" {
  const same = (a: FilterNode, b: FilterCondition) => !isGroup(a) && JSON.stringify(a) === JSON.stringify(b);
  const plainAnd = root.op === "and" && !root.not;
  const fresh = add.filter((c, i) => !(plainAnd && root.items.some((x) => same(x, c))) && add.findIndex((d) => same(d, c)) === i);
  if (fresh.length === 0) return root;
  const out = normalize(plainAnd ? { op: "and", items: [...root.items, ...fresh] } : { op: "and", items: [root, ...fresh] });
  return countConditions(out) > limits.maxConditions || depth(out) > limits.maxDepth ? "limit" : out;
}

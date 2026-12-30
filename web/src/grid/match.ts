// Evaluates a filter tree on a loaded row in the browser, for the coloring
// rules (colors.ts). The semantics follow the server's in-memory evaluator
// of the plausibility rules (server/internal/list/rules.go: holds,
// condition, compareScalar): a condition on a field that is not in fields,
// and a count, never match.

import { kindOf } from "./filter.ts";
import { fromZonedInput, compareDecimal, todayISO } from "./prefs.ts";
import { resolveRelative } from "./reldate.ts";
import { type FieldDef, type FilterCondition, type FilterGroup, type FilterNode, isCount, isGroup, mltextText, type Op, type Row, type Scalar } from "./types.ts";

/** Whether filter holds for row; fields are the row's fields by name. */
export function matches(filter: FilterGroup, row: Row, fields: ReadonlyMap<string, FieldDef>): boolean {
  return holds(filter, row, fields);
}

function holds(n: FilterNode, row: Row, fields: ReadonlyMap<string, FieldDef>): boolean {
  if (isGroup(n)) {
    let out = n.op === "and";
    for (const item of n.items) {
      const ok = holds(item, row, fields);
      if (n.op === "and" && !ok) {
        out = false;
        break;
      }
      if (n.op === "or" && ok) {
        out = true;
        break;
      }
    }
    if (n.items.length === 0) out = true; // an empty group matches everything
    return out !== Boolean(n.not);
  }
  if (isCount(n)) return false;
  const f = fields.get(n.field);
  if (!f) return false;
  if (n.valueField) {
    const g = fields.get(n.valueField);
    return g ? compareFields(f, row[f.name], g, row[g.name], n.op) : false;
  }
  return condition(f, row[f.name], n);
}

/** -1, 0, 1 (a below, equal to, above b) fits op. */
function compareOrder(op: Op, c: number): boolean {
  switch (op) {
    case "eq":
      return c === 0;
    case "ne":
      return c !== 0;
    case "gt":
      return c > 0;
    case "ge":
      return c >= 0;
    case "lt":
      return c < 0;
    case "le":
      return c <= 0;
    default:
      return false;
  }
}

function isText(f: FieldDef): boolean {
  return f.type === "code" || f.type === "string" || f.type === "text";
}

function isTable(f: FieldDef): boolean {
  return f.type === "rows" || f.type === "mltext";
}

/** Whether v is no value of f, as the filter's empty. */
function isEmptyValue(f: FieldDef, v: unknown): boolean {
  if (v === null || v === undefined) return true;
  if (typeof v === "string") return v === "" && isText(f);
  if (Array.isArray(v)) return v.length === 0;
  return false;
}

/** The values of v to compare: those of a codes field, else v itself (none if empty). */
function elements(v: unknown): unknown[] {
  if (v === null || v === undefined) return [];
  return Array.isArray(v) ? v : [v];
}

/** The regular expression of a like value: * any characters, ? one; without wildcards: contains (filter.go LikePattern). */
export function likePattern(s: string): RegExp {
  const quote = (t: string) => t.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  if (!/[*?]/.test(s)) return new RegExp(quote(s), "i");
  let p = "^";
  for (const ch of s) p += ch === "*" ? ".*" : ch === "?" ? "." : quote(ch);
  return new RegExp(`${p}$`, "i");
}

/** The text sub-fields of a table (the like filter looks in them). */
function textFields(f: FieldDef): FieldDef[] {
  return (f.fields ?? []).filter((sf) => isText(sf) && (f.type !== "mltext" || sf.name === mltextText));
}

/** A UUID of a number range as it is stored (32 hex digits, upper case); any other value as it is. */
function storedUUID(f: FieldDef, s: string): string {
  if (!f.numberRange || !/^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$/.test(s)) return s;
  return s.replaceAll("-", "").toUpperCase();
}

/** The milliseconds of an RFC 3339 instant; undefined if v is none. */
function timeOf(v: unknown): number | undefined {
  if (typeof v !== "string") return undefined;
  const t = Date.parse(v);
  return Number.isNaN(t) ? undefined : t;
}

/** A relative day (reldate.ts) as the day it stands for today, in the preferred time zone; any other value as it is. */
function resolved(v: string): string {
  return resolveRelative(v, todayISO()) ?? v;
}

/** The range [start, end) in ms a datetime filter value stands for: a day (also a relative one) in the preferred time zone, or an instant (1 ms). */
function timeRange(raw: Scalar | undefined): [number, number] | undefined {
  if (typeof raw !== "string") return undefined;
  const v = resolved(raw);
  const day = /^(\d{4})-(\d{2})-(\d{2})$/.exec(v);
  if (day) {
    const start = Date.parse(fromZonedInput(`${v}T00:00`));
    const next = new Date(Date.UTC(Number(day[1]), Number(day[2]) - 1, Number(day[3]) + 1)).toISOString().slice(0, 10);
    const end = Date.parse(fromZonedInput(`${next}T00:00`));
    return Number.isNaN(start) || Number.isNaN(end) ? undefined : [start, end];
  }
  const t = timeOf(v);
  if (t === undefined) return undefined;
  return [t, t + 1];
}

/** A filter value of f as a row would hold it (null: no value). */
function parseValue(f: FieldDef, v: Scalar | undefined): unknown {
  if (v === undefined || v === null) return null;
  if (typeof v !== "string") return v;
  return f.type === "date" ? resolved(v) : storedUUID(f, v);
}

/**
 * Compares the value x of field a with y of field b: -1, 0 or 1; undefined
 * if they cannot be compared (as MongoDB compares only values of the same type).
 */
function compareScalar(a: FieldDef, x: unknown, y: unknown): number | undefined {
  switch (kindOf(a)) {
    case "number":
      return compareDecimal(x, y);
    case "datetime": {
      const tx = timeOf(x);
      const ty = timeOf(y);
      if (tx === undefined || ty === undefined) return undefined;
      return Math.sign(tx - ty);
    }
    case "bool":
      if (typeof x !== "boolean" || typeof y !== "boolean") return undefined;
      return x === y ? 0 : 1;
  }
  if (typeof x !== "string" || typeof y !== "string") return undefined;
  return x < y ? -1 : x > y ? 1 : 0;
}

function equals(f: FieldDef, v: unknown, raw: Scalar | undefined): boolean {
  const b = parseValue(f, raw);
  if (b === null) return v === null || v === undefined;
  return elements(v).some((e) => compareScalar(f, e, b) === 0);
}

/** Whether the condition n (with values) holds for the value v of f. */
function condition(f: FieldDef, v: unknown, n: FilterCondition): boolean {
  switch (n.op) {
    case "empty":
      return isEmptyValue(f, v);
    case "notEmpty":
      return !isEmptyValue(f, v);
    case "like":
    case "notLike": {
      if (typeof n.value !== "string") return false;
      const re = likePattern(storedUUID(f, n.value));
      let like = false;
      if (isTable(f)) {
        const subs = textFields(f);
        for (const r of elements(v)) {
          if (typeof r !== "object" || r === null) continue;
          const m = r as Record<string, unknown>;
          if (subs.some((sf) => typeof m[sf.name] === "string" && re.test(m[sf.name] as string))) like = true;
        }
      } else {
        like = elements(v).some((e) => typeof e === "string" && re.test(e));
      }
      return like === (n.op === "like");
    }
    case "in":
    case "notIn": {
      const inside = (n.values ?? []).some((raw) => equals(f, v, raw));
      return inside === (n.op === "in");
    }
    case "eq":
    case "ne": {
      if (f.type === "datetime") {
        const r = timeRange(n.value);
        if (!r) return false;
        const t = timeOf(v);
        const inside = t !== undefined && t >= r[0] && t < r[1];
        return inside === (n.op === "eq");
      }
      return equals(f, v, n.value) === (n.op === "eq");
    }
    case "gt":
    case "ge":
    case "lt":
    case "le": {
      if (f.type === "datetime") {
        const r = timeRange(n.value);
        const t = timeOf(v);
        if (!r || t === undefined) return false;
        switch (n.op) {
          case "gt":
            return t >= r[1];
          case "ge":
            return t >= r[0];
          case "lt":
            return t < r[0];
          default:
            return t < r[1];
        }
      }
      const b = parseValue(f, n.value);
      if (b === null) return false;
      return elements(v).some((e) => {
        const c = compareScalar(f, e, b);
        return c !== undefined && compareOrder(n.op, c);
      });
    }
    case "between": {
      const [lo, hi] = n.values ?? [];
      if (n.values?.length !== 2) return false;
      if (f.type === "datetime") {
        const from = timeRange(lo);
        const to = timeRange(hi);
        const t = timeOf(v);
        return from !== undefined && to !== undefined && t !== undefined && t >= from[0] && t < to[1];
      }
      const a = parseValue(f, lo);
      const b = parseValue(f, hi);
      if (a === null || b === null) return false;
      return elements(v).some((e) => {
        const c1 = compareScalar(f, e, a);
        const c2 = compareScalar(f, e, b);
        return c1 !== undefined && c2 !== undefined && c1 >= 0 && c2 <= 0;
      });
    }
  }
  return false;
}

/** Compares the value v of field a by op with the value w of field b (a comparison with a field). */
function compareFields(a: FieldDef, v: unknown, b: FieldDef, w: unknown, op: Op): boolean {
  const ev = isEmptyValue(a, v);
  const ew = isEmptyValue(b, w);
  if (ev || ew) {
    if (op === "eq") return ev && ew;
    if (op === "ne") return ev !== ew;
    return false;
  }
  if (a.type === "codes") {
    const contains = elements(v).some((e) => compareScalar(b, e, w) === 0);
    return contains === (op === "eq");
  }
  const c = compareScalar(a, v, w);
  if (c === undefined) return op === "ne";
  return compareOrder(op, c);
}

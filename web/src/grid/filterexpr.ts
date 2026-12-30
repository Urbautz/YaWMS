// The filter as text, for users who prefer typing it:
//
//   (code like "F*" or maxWeightKg >= 1000) and active = true
//   code in (WEB, FORKLIFT) and not (description is empty)
//   createdAt between 2026-01-01 and 2026-12-31
//
// Grammar (keywords and field names are case-insensitive):
//
//   expr      := and ("or" and)*
//   and       := unary ("and" unary)*
//   unary     := "not" unary | "(" expr ")" | condition
//   condition := field "=" | "!=" | "<>" | ">" | ">=" | "<" | "<=" value
//              | field ["not"] "like" value
//              | field ["not"] "in" "(" value ("," value)* ")"
//              | field "between" value "and" value
//              | field "is" ["not"] "empty"
//   field     := name | "[" title "]"
//   value     := "text" | 'text' | word | number | true | false | yes | no | null | YYYY-MM-DD
//
// "and" binds tighter than "or". print() gives the canonical text of a
// tree, and parse(print(t)) gives t back, so the builder and the text mode
// can be switched freely.
//
// The conditions of plausibility rules (RuleSyntax) have two more forms:
//
//   condition := field ("=" | "!=" | "<>" | ">" | ">=" | "<" | "<=") "[" field "]"
//              | "count" "(" "[" list "]" ["where" expr] ")" ("=" | "!=" | ">" | ">=" | "<" | "<=") number
//
//   grossWeightMg >= [netWeightMg]
//   count([Items] where abcClass = A) = 0
//
// A field on the right is always in brackets: a bare word is a value. The
// fields of related records are fields like any other (itemType.assignable,
// "Item type › Assignable"); the expression after where is of the counted list.

import { type CountTarget, comparableFields, normalize } from "./filter.ts";
import { setConditionText } from "./format.ts";
import { isRelative, parseRelative, relativeValue } from "./reldate.ts";
import { type CompareOp, compareOps, type FieldDef, type FilterCondition, type FilterCount, type FilterGroup, type FilterNode, isCount, isGroup, type Op, type Scalar } from "./types.ts";

/** What the conditions of plausibility rules add: the lists count(…) can count. */
export interface RuleSyntax {
  counts: readonly CountTarget[];
}

export const strings = {
  unexpectedEnd: "The filter ends too early.",
  unexpected: (t: string) => `Unexpected “${t}”.`,
  unknownField: (t: string) => `There is no field “${t}”.`,
  expectedField: "A field name is expected here.",
  expectedOp: "An operator is expected here, e.g. =, like, in, between or is empty.",
  expectedValue: "A value is expected here.",
  expected: (t: string) => `“${t}” is expected here.`,
  opNotAllowed: (op: string, field: string) => `“${op}” cannot be used with ${field}.`,
  badNumber: (t: string) => `“${t}” is not a number.`,
  badInteger: (t: string) => `“${t}” is not a whole number.`,
  badBool: (t: string) => `“${t}” is not true or false.`,
  badChoice: (t: string, field: string) => `“${t}” is not a value of ${field}.`,
  badDate: (t: string) => `“${t}” is not a date (YYYY-MM-DD, or relative: today-7d, monthStart-1m …).`,
  unclosedString: "A text in quotes is not closed.",
  unclosedBracket: "A [field] is not closed.",
  unknownCount: (t: string) => `No records of “${t}” refer to this list.`,
  expectedCount: "A [list] whose records refer to this one is expected here.",
  expectedCompare: "A comparison is expected here: =, !=, >, >=, < or <=.",
  badCount: (t: string) => `“${t}” is not a whole number of 0 or more.`,
  notComparable: (a: string, b: string) => `${a} cannot be compared with ${b}.`,
} as const;

/** A syntax error, with the range of the text it is about. */
export class ParseError extends Error {
  readonly start: number;
  readonly end: number;

  constructor(message: string, start: number, end: number) {
    super(message);
    this.start = start;
    this.end = end;
  }
}

type TokenKind = "word" | "string" | "op" | "(" | ")" | "," | "field" | "eof";

interface Token {
  kind: TokenKind;
  text: string;
  start: number;
  end: number;
}

const opChars = /^(>=|<=|!=|<>|=|>|<)/;
const wordChars = /^[^\s(),=!<>"'[\]]+/;

export function tokenize(src: string): Token[] {
  const out: Token[] = [];
  let i = 0;
  while (i < src.length) {
    const c = src[i]!;
    if (/\s/.test(c)) {
      i++;
      continue;
    }
    const rest = src.slice(i);
    if (c === "(" || c === ")" || c === ",") {
      out.push({ kind: c, text: c, start: i, end: i + 1 });
      i++;
      continue;
    }
    if (c === '"' || c === "'") {
      let j = i + 1;
      let text = "";
      while (j < src.length && src[j] !== c) {
        if (src[j] === "\\" && j + 1 < src.length) j++;
        text += src[j];
        j++;
      }
      if (j >= src.length) throw new ParseError(strings.unclosedString, i, src.length);
      out.push({ kind: "string", text, start: i, end: j + 1 });
      i = j + 1;
      continue;
    }
    if (c === "[") {
      const j = src.indexOf("]", i);
      if (j < 0) throw new ParseError(strings.unclosedBracket, i, src.length);
      out.push({ kind: "field", text: src.slice(i + 1, j).trim(), start: i, end: j + 1 });
      i = j + 1;
      continue;
    }
    const op = opChars.exec(rest);
    if (op) {
      out.push({ kind: "op", text: op[1]!, start: i, end: i + op[1]!.length });
      i += op[1]!.length;
      continue;
    }
    const w = wordChars.exec(rest);
    if (w) {
      out.push({ kind: "word", text: w[0], start: i, end: i + w[0].length });
      i += w[0].length;
      continue;
    }
    throw new ParseError(strings.unexpected(c), i, i + 1);
  }
  out.push({ kind: "eof", text: "", start: src.length, end: src.length });
  return out;
}

const symbolOps: Record<string, Op> = { "=": "eq", "!=": "ne", "<>": "ne", ">": "gt", ">=": "ge", "<": "lt", "<=": "le" };

/** Parses filter text into a tree (the root is always a group). Throws ParseError. rule: the condition of a plausibility rule. */
export function parse(src: string, fields: readonly FieldDef[], rule?: RuleSyntax): FilterGroup {
  const tokens = tokenize(src);
  let pos = 0;
  const peek = () => tokens[pos]!;
  const next = () => tokens[pos++]!;
  const isWord = (t: Token, w: string) => t.kind === "word" && t.text.toLowerCase() === w;
  const fail = (msg: string, t: Token = peek()): never => {
    throw new ParseError(t.kind === "eof" ? strings.unexpectedEnd : msg, t.start, Math.max(t.end, t.start + 1));
  };
  const expectWord = (w: string) => {
    if (!isWord(peek(), w)) fail(strings.expected(w));
    next();
  };
  const expectKind = (k: TokenKind) => {
    if (peek().kind !== k) fail(strings.expected(k));
    next();
  };

  let byName = new Map(fields.map((f) => [f.name.toLowerCase(), f]));
  let byTitle = new Map(fields.map((f) => [f.title.toLowerCase(), f]));

  function expr(): FilterNode {
    const items = [and()];
    while (isWord(peek(), "or")) {
      next();
      items.push(and());
    }
    return items.length === 1 ? items[0]! : { op: "or", items };
  }

  function and(): FilterNode {
    const items = [unary()];
    while (isWord(peek(), "and")) {
      next();
      items.push(unary());
    }
    return items.length === 1 ? items[0]! : { op: "and", items };
  }

  function unary(): FilterNode {
    const t = peek();
    if (isWord(t, "not")) {
      next();
      const inner = unary();
      if (isGroup(inner) && !inner.not) return { ...inner, not: true };
      return { op: "and", not: true, items: [inner] };
    }
    if (t.kind === "(") {
      next();
      const inner = expr();
      expectKind(")");
      // Brackets make a group, even around a single condition.
      return isGroup(inner) ? inner : { op: "and", items: [inner] };
    }
    if (rule && isWord(t, "count") && tokens[pos + 1]?.kind === "(") return count();
    return condition();
  }

  function count(): FilterCount {
    next(); // count
    expectKind("(");
    const t = next();
    const name = t.text.toLowerCase();
    const target = t.kind === "field" || t.kind === "word" ? rule!.counts.find((c) => c.title.toLowerCase() === name || c.ref.toLowerCase() === name) : undefined;
    if (t.kind !== "field" && t.kind !== "word") fail(strings.expectedCount, t);
    if (!target) fail(strings.unknownCount(t.text), t);
    let where: FilterGroup | undefined;
    if (isWord(peek(), "where")) {
      next();
      const outer = [byName, byTitle] as const;
      byName = new Map(target!.fields.map((f) => [f.name.toLowerCase(), f]));
      byTitle = new Map(target!.fields.map((f) => [f.title.toLowerCase(), f]));
      const inner = expr();
      [byName, byTitle] = outer;
      where = normalize(isGroup(inner) && inner.op === "and" && !inner.not ? inner : { op: "and", items: [inner] });
    }
    expectKind(")");
    const opTok = next();
    const cmp = opTok.kind === "op" ? symbolOps[opTok.text] : undefined;
    if (!cmp || !(compareOps as readonly string[]).includes(cmp)) return fail(strings.expectedCompare, opTok);
    const n = next();
    if (n.kind !== "word" || !/^\d+$/.test(n.text)) return fail(strings.badCount(n.text), n);
    const out: FilterCount = { op: "count", ref: target!.ref, cmp: cmp as CompareOp, value: Number(n.text) };
    return where && where.items.length > 0 ? { ...out, where } : out;
  }

  function field(): FieldDef {
    const t = next();
    let f: FieldDef | undefined;
    if (t.kind === "field") f = byTitle.get(t.text.toLowerCase()) ?? byName.get(t.text.toLowerCase());
    else if (t.kind === "word") f = byName.get(t.text.toLowerCase()) ?? byTitle.get(t.text.toLowerCase());
    else fail(strings.expectedField, t);
    if (!f) fail(strings.unknownField(t.text), t);
    return f!;
  }

  function condition(): FilterCondition {
    const fieldTok = peek();
    const f = field();
    const opTok = peek();
    let op: Op;
    if (opTok.kind === "op") {
      next();
      op = symbolOps[opTok.text]!;
    } else if (isWord(opTok, "not")) {
      next();
      if (isWord(peek(), "like")) op = "notLike";
      else if (isWord(peek(), "in")) op = "notIn";
      else return fail(strings.expected("like / in"));
      next();
    } else if (isWord(opTok, "like")) {
      next();
      op = "like";
    } else if (isWord(opTok, "in")) {
      next();
      op = "in";
    } else if (isWord(opTok, "between")) {
      next();
      op = "between";
    } else if (isWord(opTok, "is")) {
      next();
      op = "empty";
      if (isWord(peek(), "not")) {
        next();
        op = "notEmpty";
      }
      expectWord("empty");
    } else {
      return fail(strings.expectedOp, opTok);
    }
    if (!f.ops.includes(op)) {
      throw new ParseError(strings.opNotAllowed(opTok.text, f.title), fieldTok.start, peek().start);
    }
    // A rule compares with a field: [field].
    if (rule && peek().kind === "field" && (compareOps as readonly string[]).includes(op)) {
      const otherTok = peek();
      const g = field();
      if (!comparableFields(f, g, op)) throw new ParseError(strings.notComparable(f.title, g.title), fieldTok.start, otherTok.end);
      return { field: f.name, op, valueField: g.name };
    }

    switch (op) {
      case "empty":
      case "notEmpty":
        return { field: f.name, op };
      case "between": {
        const a = value(f);
        expectWord("and");
        const b = value(f);
        return { field: f.name, op, values: [a, b] };
      }
      case "in":
      case "notIn": {
        expectKind("(");
        const values = [value(f)];
        while (peek().kind === ",") {
          next();
          values.push(value(f));
        }
        expectKind(")");
        return { field: f.name, op, values };
      }
      default:
        return { field: f.name, op, value: value(f, op === "like" || op === "notLike") };
    }
  }

  function value(f: FieldDef, pattern = false): Scalar {
    const t = next();
    if (t.kind !== "word" && t.kind !== "string") return fail(strings.expectedValue, t);
    if (t.kind === "word" && t.text.toLowerCase() === "null") return null;
    if (pattern) return t.text;
    return convert(f, t);
  }

  function convert(f: FieldDef, t: Token): Scalar {
    const s = t.text;
    switch (f.type) {
      case "number":
      case "int": {
        if (!/^-?(\d+\.?\d*|\.\d+)([eE][-+]?\d+)?$/.test(s.trim())) fail(strings.badNumber(s), t);
        const n = numberValue(s.trim());
        if (f.type === "int" && !(typeof n === "number" && Number.isInteger(n))) fail(strings.badInteger(s), t);
        return n;
      }
      case "bool": {
        const w = s.toLowerCase();
        if (w === "true" || w === "yes") return true;
        if (w === "false" || w === "no") return false;
        return fail(strings.badBool(s), t);
      }
      case "choice": {
        const w = s.toLowerCase();
        const o = f.options?.find((x) => x.value.toLowerCase() === w) ?? f.options?.find((x) => x.title.toLowerCase() === w);
        return o ? o.value : fail(strings.badChoice(s, f.title), t);
      }
      case "date": {
        const r = parseRelative(s);
        if (r) return relativeValue(r);
        if (/^\d{4}-\d{2}-\d{2}$/.test(s) && !Number.isNaN(Date.parse(s))) return s;
        return fail(strings.badDate(s), t);
      }
      case "datetime": {
        const r = parseRelative(s);
        if (r) return relativeValue(r);
        if (/^\d{4}-\d{2}-\d{2}$/.test(s) || !Number.isNaN(Date.parse(s))) return s;
        return fail(strings.badDate(s), t);
      }
      default:
        return s;
    }
  }

  if (peek().kind === "eof") return { op: "and", items: [] };
  const tree = expr();
  if (peek().kind !== "eof") fail(strings.unexpected(peek().text));
  return normalize(isGroup(tree) ? (tree.op === "and" && !tree.not ? tree : { op: "and", items: [tree] }) : { op: "and", items: [tree] });
}

/** A number as a JS number if that is exact, else the decimal text (sent as is). */
export function numberValue(s: string): number | string {
  const n = Number(s);
  if (!Number.isFinite(n)) return s;
  if (Number.isInteger(n) ? Number.isSafeInteger(n) : String(n) === s.replace(/^(-?)0+(?=\d)/, "$1")) return n;
  return s;
}

const opWords: Record<Op, string> = {
  eq: "=",
  ne: "!=",
  gt: ">",
  ge: ">=",
  lt: "<",
  le: "<=",
  like: "like",
  notLike: "not like",
  in: "in",
  notIn: "not in",
  between: "between",
  empty: "is empty",
  notEmpty: "is not empty",
};

/**
 * The canonical text of a tree: every nested group in brackets, so the text
 * shows the tree's structure. For a normalized tree (filter.ts) these are
 * exactly the brackets the structure needs.
 */
export function print(root: FilterGroup, fields: readonly FieldDef[], rule?: RuleSyntax): string {
  let byName = new Map(fields.map((f) => [f.name, f]));
  const node = (n: FilterNode, top: boolean): string => {
    if (isGroup(n)) {
      const inner = n.items.map((i) => node(i, false)).join(` ${n.op} `);
      if (n.not) return `not (${inner})`;
      return top ? inner : `(${inner})`;
    }
    if (isCount(n)) {
      const target = rule?.counts.find((c) => c.ref === n.ref);
      let where = "";
      if (n.where && n.where.items.length > 0) {
        const outer = byName;
        byName = new Map((target?.fields ?? []).map((f) => [f.name, f]));
        where = ` where ${node(n.where, true)}`;
        byName = outer;
      }
      return `count([${target?.title ?? n.ref}]${where}) ${opWords[n.cmp]} ${n.value}`;
    }
    const f = byName.get(n.field);
    const v = (x: Scalar | undefined) => printValue(f, x ?? null, n.op === "like" || n.op === "notLike");
    const head = `${n.field} ${opWords[n.op]}`;
    if (n.valueField) return `${head} [${n.valueField}]`;
    if (n.op === "empty" || n.op === "notEmpty") return head;
    if (n.op === "between") return `${head} ${v(n.values?.[0])} and ${v(n.values?.[1])}`;
    if (n.op === "in" || n.op === "notIn") return `${head} (${(n.values ?? []).map(v).join(", ")})`;
    return `${head} ${v(n.value)}`;
  };
  return node(root, true);
}

/** What a piece of filter text is, for syntax highlighting. */
export type HighlightKind = "keyword" | "field" | "unknownField" | "op" | "punct" | "string" | "number" | "date" | "literal" | "value" | "invalid";

export interface HighlightSpan {
  kind: HighlightKind;
  start: number;
  end: number;
}

const keywords = new Set(["and", "or", "not", "like", "in", "between", "is", "empty"]);
const literals = new Set(["true", "false", "yes", "no", "null"]);

/**
 * The pieces of src to colour, in order (the text between them is white
 * space). Unlike parse it never fails: an unclosed quote or bracket runs to
 * the end, an unexpected character is "invalid". A word is a field where a
 * field can stand (at the start, after "(", and, or, not); there an unknown
 * name is "unknownField".
 */
export function highlight(src: string, fields: readonly FieldDef[], rule?: RuleSyntax): HighlightSpan[] {
  // A rule: also the counted lists and their fields (in where).
  const all = [...fields, ...(rule?.counts.flatMap((c) => c.fields) ?? [])];
  const names = new Set(all.map((f) => f.name.toLowerCase()));
  const titles = new Set([...all.map((f) => f.title.toLowerCase()), ...(rule?.counts.map((c) => c.title.toLowerCase()) ?? [])]);
  const ruleWords = rule ? new Set(["count", "where"]) : new Set<string>();
  const out: HighlightSpan[] = [];
  /** Whether a field can stand next: nothing yet, or after "(", and, or, not. */
  let fieldNext = true;
  /** After "between": its "and" joins two values, not two conditions. */
  let inBetween = false;
  /** The previous word, lowercase ("" after anything else). */
  let prev = "";
  let i = 0;
  const push = (kind: HighlightKind, end: number) => {
    out.push({ kind, start: i, end });
    i = end;
  };
  while (i < src.length) {
    const c = src[i]!;
    if (/\s/.test(c)) {
      i++;
      continue;
    }
    if (c === "(" || c === ")" || c === ",") {
      push("punct", i + 1);
      fieldNext = c === "(" && prev !== "in"; // "in (" lists values
      prev = c === "(" ? "(" : "";
      continue;
    }
    if (c === '"' || c === "'") {
      let j = i + 1;
      while (j < src.length && src[j] !== c) j += src[j] === "\\" ? 2 : 1;
      push("string", Math.min(j + 1, src.length));
      fieldNext = false;
      continue;
    }
    if (c === "[") {
      const j = src.indexOf("]", i);
      const end = j < 0 ? src.length : j + 1;
      const title = src.slice(i + 1, j < 0 ? src.length : j).trim().toLowerCase();
      const known = j >= 0 && (titles.has(title) || names.has(title));
      push(fieldNext || rule ? (known ? "field" : "unknownField") : "value", end);
      fieldNext = false;
      prev = "";
      continue;
    }
    const op = opChars.exec(src.slice(i));
    if (op) {
      push("op", i + op[1]!.length);
      fieldNext = false;
      prev = "";
      continue;
    }
    const w = wordChars.exec(src.slice(i));
    if (!w) {
      push("invalid", i + 1);
      prev = "";
      continue;
    }
    const word = w[0].toLowerCase();
    let kind: HighlightKind;
    if (keywords.has(word) || ruleWords.has(word)) kind = "keyword";
    else if (fieldNext) kind = names.has(word) || titles.has(word) ? "field" : "unknownField";
    else if (literals.has(word)) kind = "literal";
    else if (/^\d{4}-\d{2}-\d{2}$/.test(word) || isRelative(word)) kind = "date";
    else if (/^-?(\d+\.?\d*|\.\d+)([eE][-+]?\d+)?$/.test(word)) kind = "number";
    else kind = "value";
    push(kind, i + w[0].length);
    if (word === "between") {
      inBetween = true;
      fieldNext = false;
    } else if (word === "and" && inBetween) {
      inBetween = false;
      fieldNext = false;
    } else if (word === "and" || word === "or" || (rule && word === "where")) {
      fieldNext = true;
    } else if (word === "not") {
      // "not active = true" starts a condition; "code not like …" does not.
      fieldNext = fieldNext || prev === "(" || prev === "and" || prev === "or" || prev === "not";
    } else {
      fieldNext = false;
    }
    prev = kind === "keyword" ? word : "";
  }
  return out;
}

function quote(s: string): string {
  return `"${s.replace(/\\/g, "\\\\").replace(/"/g, '\\"')}"`;
}

function printValue(f: FieldDef | undefined, v: Scalar, pattern: boolean): string {
  if (v === null) return "null";
  if (pattern) return quote(String(v));
  if (!f && (typeof v === "number" || typeof v === "boolean")) return String(v);
  switch (f?.type) {
    case "number":
    case "int":
      return /^-?(\d+\.?\d*|\.\d+)([eE][-+]?\d+)?$/.test(String(v)) ? String(v) : quote(String(v));
    case "bool":
      return v ? "true" : "false";
    case "date":
    case "datetime":
      return typeof v === "string" && (/^\d{4}-\d{2}-\d{2}$/.test(v) || isRelative(v)) ? v : quote(String(v));
    default:
      return quote(String(v));
  }
}

/**
 * The text of a stored rule condition (JSON of a tree) without the list's
 * fields: field names, values as they are. For the grid.
 */
export function conditionText(json: string): string {
  try {
    const n = JSON.parse(json) as FilterNode;
    return print(isGroup(n) && n.op === "and" && !n.not ? n : { op: "and", items: [n] }, [], { counts: [] });
  } catch {
    return json;
  }
}

setConditionText(conditionText);

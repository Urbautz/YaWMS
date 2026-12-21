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

import { normalize } from "./filter.ts";
import { type FieldDef, type FilterCondition, type FilterGroup, type FilterNode, isGroup, type Op, type Scalar } from "./types.ts";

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
  badDate: (t: string) => `“${t}” is not a date (YYYY-MM-DD).`,
  unclosedString: "A text in quotes is not closed.",
  unclosedBracket: "A [field] is not closed.",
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

/** Parses filter text into a tree (the root is always a group). Throws ParseError. */
export function parse(src: string, fields: readonly FieldDef[]): FilterGroup {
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

  const byName = new Map(fields.map((f) => [f.name.toLowerCase(), f]));
  const byTitle = new Map(fields.map((f) => [f.title.toLowerCase(), f]));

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
    return condition();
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
      case "datetime":
        if (/^\d{4}-\d{2}-\d{2}$/.test(s) || !Number.isNaN(Date.parse(s))) return s;
        return fail(strings.badDate(s), t);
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
export function print(root: FilterGroup, fields: readonly FieldDef[]): string {
  const byName = new Map(fields.map((f) => [f.name, f]));
  const node = (n: FilterNode, top: boolean): string => {
    if (isGroup(n)) {
      const inner = n.items.map((i) => node(i, false)).join(` ${n.op} `);
      if (n.not) return `not (${inner})`;
      return top ? inner : `(${inner})`;
    }
    const f = byName.get(n.field);
    const v = (x: Scalar | undefined) => printValue(f, x ?? null, n.op === "like" || n.op === "notLike");
    const head = `${n.field} ${opWords[n.op]}`;
    if (n.op === "empty" || n.op === "notEmpty") return head;
    if (n.op === "between") return `${head} ${v(n.values?.[0])} and ${v(n.values?.[1])}`;
    if (n.op === "in" || n.op === "notIn") return `${head} (${(n.values ?? []).map(v).join(", ")})`;
    return `${head} ${v(n.value)}`;
  };
  return node(root, true);
}

function quote(s: string): string {
  return `"${s.replace(/\\/g, "\\\\").replace(/"/g, '\\"')}"`;
}

function printValue(f: FieldDef | undefined, v: Scalar, pattern: boolean): string {
  if (v === null) return "null";
  if (pattern) return quote(String(v));
  switch (f?.type) {
    case "number":
    case "int":
      return /^-?(\d+\.?\d*|\.\d+)([eE][-+]?\d+)?$/.test(String(v)) ? String(v) : quote(String(v));
    case "bool":
      return v ? "true" : "false";
    case "datetime":
      return typeof v === "string" && /^\d{4}-\d{2}-\d{2}$/.test(v) ? v : quote(String(v));
    default:
      return quote(String(v));
  }
}

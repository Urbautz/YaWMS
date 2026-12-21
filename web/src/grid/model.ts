// The grid's data, without any DOM: what the visible lines are (group
// lines and rows, flattened from the group tree), which pages are loaded,
// and the requests that load the rest.
//
// Without grouping there is one block of rows, loaded page by page as the
// user scrolls. With grouping, the root is the list of first-level groups;
// opening a group loads its sub-groups or, on the last level, its rows
// (again page by page). A group's row count is known from the group, so the
// scroll height is right before its rows are loaded.
//
// Lines are kept as segments with start offsets (one per group line, one per
// block of rows), so finding the line at an index is a binary search, not a
// walk over every row.

import type { Aggregates, DataSource, GroupResult, QueryRequest, Row, Scalar, Totals } from "./types.ts";

export const pageSize = 100;
/** Groups loaded per level; more are not shown (the server's limit). */
export const maxGroups = 500;

type PageState = Row[] | "loading" | "error";

export interface RowBlock {
  kind: "rows";
  path: Scalar[];
  /** Rows in the block; undefined until the first page arrived. */
  total: number | undefined;
  pages: Map<number, PageState>;
}

export interface GroupList {
  kind: "groups";
  path: Scalar[];
  level: number;
  state: "loading" | "ready" | "error";
  groups: GroupNode[];
  /** Groups that exist; more than groups.length if some are not shown. */
  total: number;
}

export interface GroupNode {
  kind: "group";
  level: number;
  key: Scalar;
  count: number;
  aggregates: Record<string, Aggregates>;
  /** Keys from the root down to and including this group. */
  path: Scalar[];
  expanded: boolean;
  child?: RowBlock | GroupList;
}

/** One visible line. */
export type Line =
  | { kind: "row"; block: RowBlock; index: number; row: Row | undefined }
  | { kind: "group"; node: GroupNode }
  | { kind: "status"; level: number; state: "loading" | "error" | "more"; of: RowBlock | GroupList };

type Segment =
  | { start: number; length: number; kind: "group"; node: GroupNode }
  | { start: number; length: number; kind: "rows"; block: RowBlock; level: number }
  | { start: number; length: 1; kind: "status"; level: number; state: "loading" | "error" | "more"; of: RowBlock | GroupList };

/** The query without paging and group path, as the grid sets it. */
export type BaseQuery = Omit<QueryRequest, "offset" | "limit" | "groupPath" | "totals">;

export class GridModel {
  private readonly source: DataSource;
  private readonly onChange: () => void;
  private readonly onError: (err: unknown) => void;
  private readonly onLoaded: ((totals: Totals | undefined, ms: number) => void) | undefined;
  /** When the current load started (performance.now()), until its root answered. */
  private loadStart = 0;
  private base: BaseQuery = {};
  private root: RowBlock | GroupList = newBlock([]);
  private segments: Segment[] = [];
  private abort = new AbortController();
  private dirty = true;
  totals: Totals | undefined;
  /** The root's state: loading until its first answer, error if that failed. */
  state: "loading" | "ready" | "error" = "loading";
  /** The last error of the root's load. */
  error: unknown;
  readonly rows = new Map<string, Row>();

  /** onLoaded is called once per load, when the first page or groups are there. */
  constructor(source: DataSource, onChange: () => void, onError: (err: unknown) => void, onLoaded?: (totals: Totals | undefined, ms: number) => void) {
    this.source = source;
    this.onChange = onChange;
    this.onError = onError;
    this.onLoaded = onLoaded;
  }

  /** Reports the root's answer of the current load, once. */
  private loaded(): void {
    if (this.loadStart === 0) return;
    const ms = performance.now() - this.loadStart;
    this.loadStart = 0;
    this.onLoaded?.(this.totals, ms);
  }

  get grouped(): boolean {
    return (this.base.group?.length ?? 0) > 0;
  }

  /**
   * Starts over with query q. keepOpen keeps the open groups open (by their
   * keys), e.g. after a save; a new filter or grouping closes them.
   */
  load(q: BaseQuery, keepOpen = false): void {
    const open = keepOpen ? this.openPaths() : new Set<string>();
    this.abort.abort();
    this.abort = new AbortController();
    this.base = q;
    this.rows.clear();
    this.reopen = open;
    this.state = "loading";
    this.loadStart = performance.now();
    this.root = this.grouped ? newList([], 0) : newBlock([]);
    this.dirty = true;
    if (this.root.kind === "groups") this.loadGroups(this.root, true);
    else this.loadPage(this.root, 0, true);
    this.onChange();
  }

  /** Paths of open groups, to open again after a reload. */
  private reopen = new Set<string>();

  private openPaths(): Set<string> {
    const out = new Set<string>();
    const walk = (l: RowBlock | GroupList | undefined) => {
      if (l?.kind !== "groups") return;
      for (const g of l.groups) {
        if (g.expanded) {
          out.add(JSON.stringify(g.path));
          walk(g.child);
        }
      }
    };
    walk(this.root);
    return out;
  }

  /** Number of visible lines. */
  get length(): number {
    this.layout();
    const last = this.segments.at(-1);
    return last ? last.start + last.length : 0;
  }

  /** The line at index i. */
  line(i: number): Line | undefined {
    this.layout();
    let lo = 0;
    let hi = this.segments.length - 1;
    while (lo <= hi) {
      const mid = (lo + hi) >> 1;
      const s = this.segments[mid]!;
      if (i < s.start) hi = mid - 1;
      else if (i >= s.start + s.length) lo = mid + 1;
      else {
        switch (s.kind) {
          case "group":
            return { kind: "group", node: s.node };
          case "status":
            return { kind: "status", level: s.level, state: s.state, of: s.of };
          case "rows": {
            const index = i - s.start;
            const page = s.block.pages.get(Math.floor(index / pageSize));
            const row = Array.isArray(page) ? page[index % pageSize] : undefined;
            return { kind: "row", block: s.block, index, row };
          }
        }
      }
    }
    return undefined;
  }

  /** Index of the visible row with id, or -1. */
  indexOf(id: string): number {
    this.layout();
    for (const s of this.segments) {
      if (s.kind !== "rows") continue;
      for (const [p, page] of s.block.pages) {
        if (!Array.isArray(page)) continue;
        const k = page.findIndex((r) => r.id === id);
        if (k >= 0) return s.start + p * pageSize + k;
      }
    }
    return -1;
  }

  /** Loads what lines first..last (inclusive) need. */
  ensure(first: number, last: number): void {
    this.layout();
    for (const s of this.segments) {
      if (s.start > last) break;
      if (s.kind !== "rows" || s.start + s.length <= first) continue;
      const a = Math.max(first, s.start) - s.start;
      const b = Math.min(last, s.start + s.length - 1) - s.start;
      for (let p = Math.floor(a / pageSize); p <= Math.floor(b / pageSize); p++) {
        if (!s.block.pages.has(p)) this.loadPage(s.block, p, false);
      }
    }
  }

  /** Opens or closes a group. */
  toggle(node: GroupNode, open = !node.expanded): void {
    if (node.expanded === open) return;
    node.expanded = open;
    if (open && !node.child) {
      const levels = this.base.group?.length ?? 0;
      if (node.level + 1 < levels) {
        node.child = newList(node.path, node.level + 1);
        this.loadGroups(node.child, false);
      } else {
        node.child = newBlock(node.path);
        node.child.total = node.count;
      }
    }
    this.dirty = true;
    this.onChange();
  }

  /** Retries what failed (the root, or a failed page or group list). */
  retry(of: RowBlock | GroupList): void {
    if (of === this.root && this.state === "error") {
      this.load(this.base, true);
      return;
    }
    if (of.kind === "groups") this.loadGroups(of, false);
    else for (const [p, st] of of.pages) if (st === "error") this.loadPage(of, p, false);
  }

  /**
   * Loads every row of an ungrouped list, up to max, e.g. to select all.
   * Resolves to false if there are more.
   */
  async loadAll(max: number): Promise<boolean> {
    const b = this.root;
    if (b.kind !== "rows" || b.total === undefined) return false;
    if (b.total > max) return false;
    const pending: Promise<void>[] = [];
    for (let p = 0; p * pageSize < b.total; p++) {
      if (!Array.isArray(b.pages.get(p))) pending.push(this.fetchPage(b, p, false));
    }
    await Promise.all(pending);
    return true;
  }

  /** Every loaded row, in display order. */
  loadedRows(): Row[] {
    this.layout();
    const out: Row[] = [];
    for (const s of this.segments) {
      if (s.kind !== "rows") continue;
      const pages = [...s.block.pages.entries()].filter((e): e is [number, Row[]] => Array.isArray(e[1])).sort((a, b) => a[0] - b[0]);
      for (const [, rows] of pages) out.push(...rows);
    }
    return out;
  }

  /** Replaces a loaded row (after a save) where it is shown. */
  updateRow(row: Row): void {
    const walk = (l: RowBlock | GroupList | undefined) => {
      if (!l) return;
      if (l.kind === "rows") {
        for (const page of l.pages.values()) {
          if (!Array.isArray(page)) continue;
          const k = page.findIndex((r) => r.id === row.id);
          if (k >= 0) page[k] = row;
        }
        return;
      }
      for (const g of l.groups) walk(g.child);
    };
    walk(this.root);
    this.rows.set(row.id, row);
    this.onChange();
  }

  private loadPage(block: RowBlock, page: number, isRoot: boolean): void {
    void this.fetchPage(block, page, isRoot);
  }

  private async fetchPage(block: RowBlock, page: number, isRoot: boolean): Promise<void> {
    block.pages.set(page, "loading");
    const signal = this.abort.signal;
    try {
      const res = await this.source.query(
        { ...this.base, groupPath: block.path, offset: page * pageSize, limit: pageSize, ...(isRoot ? { totals: true } : {}) },
        signal,
      );
      if (signal.aborted) return;
      const rows = res.rows ?? [];
      block.pages.set(page, rows);
      for (const r of rows) this.rows.set(r.id, r);
      if (block.total !== res.total) {
        block.total = res.total;
        this.dirty = true;
      }
      if (isRoot) {
        this.totals = res.totals;
        this.state = "ready";
        this.loaded();
      }
    } catch (err) {
      if (signal.aborted) return;
      block.pages.set(page, "error");
      if (isRoot) {
        this.state = "error";
        this.error = err;
      }
      this.onError(err);
    }
    this.onChange();
  }

  private async loadGroups(list: GroupList, isRoot: boolean): Promise<void> {
    list.state = "loading";
    this.dirty = true;
    const signal = this.abort.signal;
    try {
      const res = await this.source.query(
        { ...this.base, groupPath: list.path, offset: 0, limit: maxGroups, ...(isRoot ? { totals: true } : {}) },
        signal,
      );
      if (signal.aborted) return;
      list.groups = (res.groups ?? []).map((g: GroupResult) => ({
        kind: "group",
        level: list.level,
        key: g.key,
        count: g.count,
        aggregates: g.aggregates,
        path: [...list.path, g.key],
        expanded: false,
      }));
      list.total = res.total;
      list.state = "ready";
      if (isRoot) {
        this.totals = res.totals;
        this.state = "ready";
        this.loaded();
      }
      this.dirty = true;
      for (const g of list.groups) {
        if (this.reopen.has(JSON.stringify(g.path))) this.toggle(g, true);
      }
    } catch (err) {
      if (signal.aborted) return;
      list.state = "error";
      if (isRoot) {
        this.state = "error";
        this.error = err;
      }
      this.dirty = true;
      this.onError(err);
    }
    this.onChange();
  }

  /** Rebuilds the segments if the structure changed. */
  private layout(): void {
    if (!this.dirty) return;
    this.dirty = false;
    const segs: Segment[] = [];
    let pos = 0;
    const add = (s: Segment) => {
      segs.push(s);
      pos += s.length;
    };
    const walk = (l: RowBlock | GroupList, level: number) => {
      if (l.kind === "rows") {
        if (l.total === undefined) {
          if (l !== this.root) add({ start: pos, length: 1, kind: "status", level, state: "loading", of: l });
          return;
        }
        if (l.total > 0) add({ start: pos, length: l.total, kind: "rows", block: l, level });
        return;
      }
      if (l.state !== "ready") {
        if (l !== this.root) add({ start: pos, length: 1, kind: "status", level, state: l.state, of: l });
        return;
      }
      for (const g of l.groups) {
        add({ start: pos, length: 1, kind: "group", node: g });
        if (g.expanded && g.child) walk(g.child, level + 1);
      }
      if (l.total > l.groups.length) add({ start: pos, length: 1, kind: "status", level, state: "more", of: l });
    };
    walk(this.root, 0);
    this.segments = segs;
  }
}

function newBlock(path: Scalar[]): RowBlock {
  return { kind: "rows", path, total: undefined, pages: new Map() };
}

function newList(path: Scalar[], level: number): GroupList {
  return { kind: "groups", path, level, state: "loading", groups: [], total: 0 };
}

/** The range of lines to render for a viewport: [first, last], with overscan lines around it. */
export function visibleRange(scrollTop: number, viewport: number, rowHeight: number, length: number, overscan = 8): [number, number] {
  if (length === 0 || rowHeight <= 0) return [0, -1];
  const first = Math.max(0, Math.floor(scrollTop / rowHeight) - overscan);
  const last = Math.min(length - 1, Math.ceil((scrollTop + viewport) / rowHeight) + overscan);
  return [first, Math.max(first - 1, last)];
}

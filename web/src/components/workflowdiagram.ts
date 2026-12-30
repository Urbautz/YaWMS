// The drawing of a workflow (DATA_MODEL.md, Workflows): its model and its
// layout, as plain data. workflowdiagramview.ts draws it as SVG.
//
// A workflow is a sequence of steps by seq; a loop holds a sequence of its
// own (the steps whose parent it is), to any depth. So no general graph
// layout is needed: the steps stack from top to bottom, a loop is a box
// around its steps with an arrow back from its last step to its first, and
// the triggers stand side by side above the first step.
//
// No DOM here, and no TypeScript-only syntax: node:test runs it
// (workflowdiagram.test.ts).

/** All user-visible strings of the drawing, ready for the i18n catalog. */
export const strings = {
  end: "End",
  kind: {
    trigger: "Trigger",
    clientTask: "Client task",
    systemAction: "Update object",
    job: "System job",
    approval: "Approval",
    loop: "Loop",
    copy: "Copy changed fields",
    upsert: "Create or update record",
  } as Record<string, string>,
  event: { create: "Created", change: "Changed", delete: "Deleted", cycle: "Scheduled" } as Record<string, string>,
  every: (minutes: number) => (minutes === 1 ? "Every minute" : `Every ${minutes} minutes`),
  changeOf: (fields: string) => `Change of ${fields}`,
  ofObject: (list: string) => `${list} of the object`,
  ofLoop: (list: string) => `${list} of the loop's record`,
  onlyIf: (question: string) => `Only if: ${question}`,
  question: (title: string) => `? ${title}`,
  copies: (fields: string) => `Copies ${fields}`,
  progress: (done: number, total: number) => `${done} of ${total} records`,
  decided: (decision: string, by: string) => (by ? `${decision} by ${by}` : decision),
  decision: { approved: "Approved", rejected: "Rejected" } as Record<string, string>,
  approved: "approved",
  each: "each record",
} as const;

/** A row of the list API (grid/types.ts Row), as far as the drawing reads it. */
type Row = Record<string, unknown>;

/** A step of the drawing: of the workflow, or of a run (then with its status). */
export interface DiagramStep {
  /** The record it opens (the step's, or the trigger's); none: not clickable. */
  ref?: { list: string; id: string };
  code: string;
  title: string;
  /** The step type (clientTask, approval, loop …). */
  type: string;
  list: string;
  parent: string;
  seq: number;
  /** For a run: the run step's status. */
  status?: string;
  inactive?: boolean;
  /** The lines under the title: what the step does, how far it got. */
  notes: string[];
}

/** A trigger of the drawing. */
export interface DiagramTrigger {
  ref?: { list: string; id: string };
  code: string;
  title: string;
  notes: string[];
  inactive?: boolean;
}

/** A step with, for a loop, the steps in it. */
export interface DiagramItem {
  step: DiagramStep;
  children: DiagramItem[];
}

export interface DiagramModel {
  triggers: DiagramTrigger[];
  items: DiagramItem[];
}

/** Names for the drawing: the title of a list and of its properties. */
export interface Names {
  list(id: string): string;
  field(list: string, name: string): string;
}

const str = (v: unknown): string => (typeof v === "string" ? v : "");
const num = (v: unknown): number | undefined => (typeof v === "number" && Number.isFinite(v) ? v : undefined);
const codes = (v: unknown): string[] => (Array.isArray(v) ? v.filter((x): x is string => typeof x === "string") : []);
const decidedBy = (actor: string): string => (actor.startsWith("user:") ? actor.slice(5) : actor);

/**
 * The steps and triggers as the workflow has them (base.workflowstep,
 * base.workflowtrigger rows), with their notes.
 */
export function definitionModel(triggerRows: Row[], stepRows: Row[], names: Names): DiagramModel {
  const questions = new Map<string, string>(); // "STEP:param" → its question
  for (const s of stepRows) {
    for (const p of Array.isArray(s.params) ? s.params : []) {
      const q = p as Row;
      questions.set(`${str(s.code)}:${str(q.name)}`, str(q.title) || str(q.name));
    }
  }
  const triggers = triggerRows.map((t): DiagramTrigger => {
    const list = str(t.list);
    const notes = [
      str(t.event) === "cycle" ? strings.every(num(t.everyMinutes) ?? 0) : `${names.list(list)} · ${strings.event[str(t.event)] ?? str(t.event)}`,
    ];
    const fields = codes(t.fields);
    if (str(t.event) === "change" && fields.length > 0) notes.push(strings.changeOf(fields.map((f) => names.field(list, f)).join(", ")));
    return {
      ...(typeof t.id === "string" ? { ref: { list: "base.workflowtrigger", id: t.id } } : {}),
      code: str(t.code),
      title: str(t.description) || str(t.code),
      notes,
      ...(t.active === false ? { inactive: true } : {}),
    };
  });
  const steps = stepRows.map((s): DiagramStep => {
    const type = str(s.type);
    const list = str(s.list);
    const notes: string[] = [];
    if (type === "loop") notes.push(str(s.of) === "parent" ? strings.ofLoop(names.list(list)) : strings.ofObject(names.list(list)));
    else if (type === "copy") notes.push(strings.copies(codes(s.fields).map((f) => names.field(list, f)).join(", ")));
    else if (type !== "approval" && type !== "job") notes.push(names.list(list));
    if (type === "approval") {
      for (const p of Array.isArray(s.params) ? s.params : []) notes.push(strings.question(str((p as Row).title) || str((p as Row).name)));
    }
    const onlyIf = str(s.onlyIf);
    if (onlyIf) notes.push(strings.onlyIf(questions.get(onlyIf) ?? onlyIf));
    return {
      ...(typeof s.id === "string" ? { ref: { list: "base.workflowstep", id: s.id } } : {}),
      code: str(s.code),
      title: str(s.title) || str(s.code),
      type,
      list,
      parent: str(s.parent),
      seq: num(s.seq) ?? 0,
      notes,
      ...(s.active === false ? { inactive: true } : {}),
    };
  });
  return diagramModel(triggers, steps);
}

/**
 * The steps of a run (workflow.runstep rows) with their status, under the
 * trigger that started it (the workflow.run row).
 */
export function runModel(run: Row, stepRows: Row[], names: Names): DiagramModel {
  const list = str(run.list);
  const trigger: DiagramTrigger = {
    code: str(run.trigger),
    title: str(run.trigger),
    // A run started by time has no object.
    notes: [[list ? names.list(list) : "", strings.event[str(run.event)] ?? str(run.event)].filter((x) => x).join(" · ")],
  };
  const steps = stepRows.map((s): DiagramStep => {
    const type = str(s.type);
    const notes: string[] = [];
    if (type === "job") notes.push(...[str(s.result), str(s.message)].filter((x) => x));
    else if (type !== "approval") notes.push(names.list(str(s.list)));
    const decision = str(s.decision);
    if (decision) notes.push(strings.decided(strings.decision[decision] ?? decision, decidedBy(str(s.decidedBy))));
    const done = num(s.loopDone);
    const total = num(s.loopTotal);
    if (type === "loop" && done !== undefined && total !== undefined) notes.push(strings.progress(done, total));
    return {
      code: str(s.step),
      title: str(s.title) || str(s.step),
      type,
      list: str(s.list),
      parent: str(s.parent),
      seq: num(s.seq) ?? 0,
      status: str(s.status),
      notes,
    };
  });
  return diagramModel(str(run.trigger) ? [trigger] : [], steps);
}

/**
 * The tree of steps: those without a parent (or whose parent is not one of
 * them) at the top, each loop with the steps whose parent it is, by seq.
 */
export function diagramModel(triggers: DiagramTrigger[], steps: DiagramStep[]): DiagramModel {
  const byCode = new Map(steps.map((s) => [s.code, s]));
  const sorted = [...steps].sort((a, b) => a.seq - b.seq);
  const children = new Map<string, DiagramStep[]>();
  const top: DiagramStep[] = [];
  for (const s of sorted) {
    const p = byCode.get(s.parent);
    if (s.parent && p && p !== s) children.set(s.parent, [...(children.get(s.parent) ?? []), s]);
    else top.push(s);
  }
  const seen = new Set<string>();
  const item = (s: DiagramStep): DiagramItem => {
    seen.add(s.code);
    // A cycle of parents (refused when saved) is cut where it closes.
    const kids = (children.get(s.code) ?? []).filter((c) => !seen.has(c.code));
    return { step: s, children: kids.map(item) };
  };
  const items = top.map(item);
  // Steps of a cycle of parents that nothing at the top reaches.
  for (const s of sorted) if (!seen.has(s.code)) items.push(item(s));
  return { triggers, items };
}

// ---- Layout -------------------------------------------------------------

/** The sizes of the drawing, in px. */
export const sizes = {
  nodeWidth: 240,
  /** Text sizes: the title, and the notes and the kind of the step. */
  title: 13,
  note: 11,
  titleLine: 18,
  noteLine: 15,
  padX: 14,
  padY: 9,
  /** An approval's slanted sides, a parallelogram's slant. */
  slant: 14,
  /** The space between two steps, for the arrow. */
  gap: 30,
  /** The space between triggers side by side. */
  triggerGap: 16,
  /** A loop's inner margin, and the lane on its right for the arrow back. */
  loopPad: 14,
  loopLane: 22,
  margin: 16,
  endWidth: 72,
  endHeight: 28,
  /** At most so many lines of notes per step. */
  maxNoteLines: 4,
  maxTitleLines: 3,
} as const;

/** Measures text at a font size (px): its width in px. */
export type Measure = (text: string, size: number) => number;

export interface LayoutNode {
  /** The step's or trigger's code; "end" for the end. */
  id: string;
  kind: string;
  x: number;
  y: number;
  w: number;
  h: number;
  /** For a loop: the height of its header (title, kind, notes); its steps below. */
  head?: number;
  kindLabel: string;
  lines: string[];
  notes: string[];
  status?: string;
  inactive?: boolean;
  ref?: { list: string; id: string };
}

export interface LayoutEdge {
  /** The points of the line, the arrow at the last. */
  points: [number, number][];
  label?: string;
  /** A loop's arrow back from its last step to its first. */
  back?: boolean;
}

export interface Layout {
  width: number;
  height: number;
  /** In reading order: triggers, then the steps (a loop before its steps), then the end. */
  nodes: LayoutNode[];
  edges: LayoutEdge[];
}

/** text in lines of at most width px; a word longer than that is cut. At most max lines, the last with "…". */
export function wrap(text: string, width: number, size: number, measure: Measure, max: number): string[] {
  const lines: string[] = [];
  let line = "";
  const push = (l: string) => {
    if (l !== "") lines.push(l);
  };
  for (const word of text.split(/\s+/).filter((w) => w !== "")) {
    const next = line ? `${line} ${word}` : word;
    if (measure(next, size) <= width) {
      line = next;
      continue;
    }
    push(line);
    line = "";
    let rest = word;
    while (measure(rest, size) > width && rest.length > 1) {
      let n = rest.length - 1;
      while (n > 1 && measure(rest.slice(0, n), size) > width) n--;
      lines.push(rest.slice(0, n));
      rest = rest.slice(n);
    }
    line = rest;
  }
  push(line);
  return cutLines(lines, width, size, measure, max);
}

/** lines, at most max of them: the last one shown ends in "…" if some are left out. */
function cutLines(lines: string[], width: number, size: number, measure: Measure, max: number): string[] {
  if (lines.length <= max) return lines;
  const cut = lines.slice(0, max);
  let last = cut[max - 1]!.replace(/[\s,]+$/, "");
  while (last.length > 1 && measure(`${last}…`, size) > width) last = last.slice(0, -1);
  cut[max - 1] = `${last}…`;
  return cut;
}

/** A step or trigger measured: its text in lines and its size. */
interface Box {
  kindLabel: string;
  lines: string[];
  notes: string[];
  w: number;
  h: number;
}

/** An item measured: its box (for a loop: its header) and the size with its steps. */
interface Sized {
  item: DiagramItem;
  box: Box;
  w: number;
  h: number;
  children: Sized[];
  /** The width of the column of its steps. */
  inner: number;
}

/** The text room inside a node of kind. */
function textWidth(kind: string): number {
  const slanted = kind === "approval" || kind === "copy" || kind === "upsert";
  return sizes.nodeWidth - 2 * sizes.padX - (slanted ? sizes.slant : 0);
}

function measureBox(kind: string, title: string, notes: string[], measure: Measure): Box {
  const width = textWidth(kind);
  const lines = wrap(title, width, sizes.title, measure, sizes.maxTitleLines);
  const noteLines: string[] = [];
  for (const n of notes) noteLines.push(...wrap(n, width, sizes.note, measure, sizes.maxNoteLines));
  const shown = cutLines(noteLines, width, sizes.note, measure, sizes.maxNoteLines);
  const h = 2 * sizes.padY + sizes.noteLine + lines.length * sizes.titleLine + shown.length * sizes.noteLine;
  return { kindLabel: strings.kind[kind] ?? kind, lines, notes: shown, w: sizes.nodeWidth, h };
}

function sizeItem(item: DiagramItem, measure: Measure): Sized {
  const s = item.step;
  const box = measureBox(s.type, s.title, s.notes, measure);
  if (s.type !== "loop") return { item, box, w: box.w, h: box.h, children: [], inner: 0 };
  const children = item.children.map((c) => sizeItem(c, measure));
  const inner = Math.max(box.w - 2 * sizes.loopPad - sizes.loopLane, ...children.map((c) => c.w));
  const stack = children.reduce((h, c, i) => h + c.h + (i > 0 ? sizes.gap : 0), 0);
  const w = inner + 2 * sizes.loopPad + sizes.loopLane;
  const h = box.h + (children.length > 0 ? sizes.gap + stack : 0) + sizes.loopPad;
  return { item, box, w, h, children, inner };
}

function nodeOf(id: string, kind: string, x: number, y: number, w: number, h: number, box: Box, from: DiagramStep | DiagramTrigger): LayoutNode {
  return {
    id,
    kind,
    x,
    y,
    w,
    h,
    kindLabel: box.kindLabel,
    lines: box.lines,
    notes: box.notes,
    ...("status" in from && from.status ? { status: from.status } : {}),
    ...(from.inactive ? { inactive: true } : {}),
    ...(from.ref ? { ref: from.ref } : {}),
  };
}

/** Lays out the model: sizes from measure (the width of a text at a font size). */
export function layout(model: DiagramModel, measure: Measure): Layout {
  const nodes: LayoutNode[] = [];
  const edges: LayoutEdge[] = [];
  const m = sizes.margin;

  const triggers = model.triggers.map((t) => ({ t, box: measureBox("trigger", t.title, t.notes, measure) }));
  const rowW = triggers.reduce((w, x, i) => w + x.box.w + (i > 0 ? sizes.triggerGap : 0), 0);
  const rowH = Math.max(0, ...triggers.map((x) => x.box.h));
  const sized = model.items.map((i) => sizeItem(i, measure));
  const colW = Math.max(sizes.endWidth, ...sized.map((s) => s.w));
  const width = Math.max(rowW, colW) + 2 * m;
  const cx = width / 2;

  // The triggers side by side, each with an arrow into the first step.
  let y = m;
  let tx = cx - rowW / 2;
  const fromTriggers: [number, number][] = [];
  for (const { t, box } of triggers) {
    nodes.push(nodeOf(t.code, "trigger", tx, y, box.w, box.h, box, t));
    fromTriggers.push([tx + box.w / 2, y + box.h]);
    tx += box.w + sizes.triggerGap;
  }
  if (triggers.length > 0) y += rowH + sizes.gap;
  const joinY = y - sizes.gap / 2;

  /** Places the sequence seq centered on x from top; returns its bottom. Arrows run between its items. */
  const place = (seq: Sized[], x: number, top: number): number => {
    let at = top;
    let prev: Sized | undefined;
    for (const s of seq) {
      if (prev) {
        edges.push({
          points: [
            [x, at - sizes.gap],
            [x, at],
          ],
          ...(prev.item.step.type === "approval" ? { label: strings.approved } : {}),
        });
      }
      placeItem(s, x, at);
      at += s.h + sizes.gap;
      prev = s;
    }
    return seq.length > 0 ? at - sizes.gap : top;
  };

  const placeItem = (s: Sized, x: number, top: number): void => {
    const st = s.item.step;
    const left = x - s.w / 2;
    if (st.type !== "loop") {
      nodes.push(nodeOf(st.code, st.type, left, top, s.w, s.h, s.box, st));
      return;
    }
    const loop = nodeOf(st.code, "loop", left, top, s.w, s.h, s.box, st);
    loop.head = s.box.h;
    nodes.push(loop);
    if (s.children.length === 0) return;
    const ix = left + sizes.loopPad + s.inner / 2;
    const first = top + s.box.h + sizes.gap;
    // For each record: from the header into the first step.
    edges.push({
      points: [
        [ix, top + s.box.h],
        [ix, first],
      ],
      label: strings.each,
    });
    place(s.children, ix, first);
    // Back from the last step to the first, in the lane on the right.
    const firstNode = nodes.find((n) => n.id === s.children[0]!.item.step.code)!;
    const last = s.children[s.children.length - 1]!;
    const lastNode = nodes.find((n) => n.id === last.item.step.code)!;
    const lane = left + s.w - sizes.loopPad - sizes.loopLane / 2;
    const lastY = lastNode.y + lastNode.h - Math.min(12, lastNode.h / 4);
    const firstY = firstNode.y + Math.min(12, firstNode.h / 4);
    edges.push({
      points: [
        [lastNode.x + lastNode.w, lastY],
        [lane, lastY],
        [lane, firstY],
        [firstNode.x + firstNode.w, firstY],
      ],
      back: true,
    });
  };

  if (sized.length > 0) {
    for (const [fx, fy] of fromTriggers) {
      edges.push({
        points: fx === cx ? [[fx, fy], [cx, y]] : [[fx, fy], [fx, joinY], [cx, joinY], [cx, y]],
      });
    }
  }
  let bottom = place(sized, cx, y);
  // The end, after the last step.
  const endTop = sized.length > 0 ? bottom + sizes.gap : y;
  if (sized.length > 0) {
    edges.push({
      points: [
        [cx, bottom],
        [cx, endTop],
      ],
      ...(sized[sized.length - 1]!.item.step.type === "approval" ? { label: strings.approved } : {}),
    });
  } else {
    for (const [fx, fy] of fromTriggers) edges.push({ points: fx === cx ? [[fx, fy], [cx, endTop]] : [[fx, fy], [fx, joinY], [cx, joinY], [cx, endTop]] });
  }
  nodes.push({
    id: "end",
    kind: "end",
    x: cx - sizes.endWidth / 2,
    y: endTop,
    w: sizes.endWidth,
    h: sizes.endHeight,
    kindLabel: "",
    lines: [strings.end],
    notes: [],
  });
  bottom = endTop + sizes.endHeight;
  return { width, height: bottom + m, nodes, edges };
}

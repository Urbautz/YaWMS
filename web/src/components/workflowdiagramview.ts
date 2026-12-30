// The tab Diagram of a workflow (Base › Workflows) and of a run (Workflow ›
// Runs): the drawing of workflowdiagram.ts as SVG. A run's steps have the
// colour of their status; in a workflow's drawing a click on a step or a
// trigger opens it.
//
// The SVG is built with DOM methods and styled by classes only
// (workflows.css, .wfd): no inline styles, which the Content-Security-Policy
// does not allow.

import type { RelatedTab } from "../grid/record.ts";
import { DataError, type FilterGroup, type ListMeta, type Row } from "../grid/types.ts";
import { type OpenRecord, loadListMeta, onRecordChange, remoteSource, reportListError } from "./listview.ts";
import { type DiagramModel, type Layout, type LayoutNode, type Names, definitionModel, layout, runModel, sizes } from "./workflowdiagram.ts";

/** All user-visible strings of the tab, ready for the i18n catalog. */
const strings = {
  title: "Diagram",
  loading: "Loading …",
  failed: "The diagram could not be loaded.",
  noAccess: "Your role has no access to the steps of the workflow.",
  label: (name: string) => `Diagram of ${name}`,
  open: (title: string) => `Open ${title}`,
  status: {
    active: "Active",
    done: "Done",
    waiting: "Waiting",
    wip: "Work in progress",
    cancelled: "Cancelled",
    skipped: "Skipped",
    failed: "Failed",
  } as Record<string, string>,
  inactive: "Inactive",
} as const;

const definitionList = "base.workflowdefinition";
const runList = "workflow.run";
const triggerList = "base.workflowtrigger";
const stepList = "base.workflowstep";
const runStepList = "workflow.runstep";
/** The most rows of a page of the list API. */
const maxRows = 500;
const svgNS = "http://www.w3.org/2000/svg";
/** Numbers the arrowhead markers: an id must be unique in the page, and a hidden diagram's would not draw. */
let diagrams = 0;

/** What the tab asks of the view it is in. */
export interface DiagramHost {
  /** Opens a step or trigger in a sub-tab; without it, nodes do not open. */
  openRecord?(record: OpenRecord): void;
}

/** The tab Diagram, for workflows and runs; none for other lists. */
export function diagramTabs(meta: ListMeta, host: DiagramHost): RelatedTab[] {
  if (meta.id !== definitionList && meta.id !== runList) return [];
  const isRun = meta.id === runList;
  let root: HTMLElement | undefined;
  let shown: Row | undefined;
  let loads = 0;
  const load = (): void => {
    if (!root || !shown) return;
    const n = ++loads;
    const el = root;
    const row = shown;
    if (!el.firstChild) el.replaceChildren(note(strings.loading));
    (isRun ? loadRun(row) : loadDefinition(row)).then(
      (model) => {
        if (n !== loads) return;
        const name = String(row.code ?? "");
        el.replaceChildren(renderDiagram(layout(model, measureText), strings.label(name), isRun ? {} : host));
      },
      (err: unknown) => {
        if (n !== loads) return;
        if (err instanceof DataError && (err.code === "forbidden" || err.code === "unknownList")) {
          el.replaceChildren(note(strings.noAccess));
          return;
        }
        reportListError(err);
        el.replaceChildren(note(strings.failed, true));
      },
    );
  };
  return [
    {
      title: strings.title,
      icon: "schema",
      show(container, row) {
        if (!root) {
          root = document.createElement("div");
          root.className = "wfd";
          container.replaceChildren(root);
          const lists = isRun ? [runList, runStepList] : [definitionList, triggerList, stepList];
          for (const list of lists) {
            onRecordChange(root, list, (change) => {
              const mine = change.rows?.find((r) => r.id === shown?.id && list === meta.id);
              if (mine) shown = mine;
              load();
            });
          }
        }
        if (shown?.id !== row.id) root.replaceChildren();
        shown = row;
        load();
      },
      refresh: load,
    },
  ];
}

const eq = (field: string, value: string): FilterGroup => ({ op: "and", items: [{ field, op: "eq", value }] });

async function rows(list: string, filter: FilterGroup, sortBy: string): Promise<Row[]> {
  const res = await remoteSource(list).query(
    { offset: 0, limit: maxRows, aggregate: [], filter, sort: [{ field: sortBy }] },
    new AbortController().signal,
  );
  return res.rows ?? [];
}

async function loadDefinition(row: Row): Promise<DiagramModel> {
  const code = String(row.code ?? "");
  const [triggers, steps] = await Promise.all([rows(triggerList, eq("workflow", code), "code"), rows(stepList, eq("workflow", code), "seq")]);
  const names = await namesOf([...triggers, ...steps].map((r) => String(r.list ?? "")));
  return definitionModel(triggers, steps, names);
}

async function loadRun(row: Row): Promise<DiagramModel> {
  const steps = await rows(runStepList, eq("run", String(row.code ?? "")), "seq");
  const names = await namesOf([String(row.list ?? ""), ...steps.map((r) => String(r.list ?? ""))]);
  return runModel(row, steps, names);
}

/** The titles of the lists and their properties; a list the role cannot read keeps its id. */
async function namesOf(lists: string[]): Promise<Names> {
  const metas = new Map<string, ListMeta>();
  await Promise.all(
    [...new Set(lists.filter((l) => l !== ""))].map(async (id) => {
      try {
        const m = await loadListMeta(id);
        if (m) metas.set(id, m);
      } catch {
        // The id is shown.
      }
    }),
  );
  return {
    list: (id) => metas.get(id)?.title ?? id,
    field: (list, name) => metas.get(list)?.fields.find((f) => f.name === name)?.title ?? name,
  };
}

let canvas: CanvasRenderingContext2D | null | undefined;

/** The width of text in the app's font at size px (as the SVG draws it: .wfd text). */
function measureText(text: string, size: number): number {
  if (canvas === undefined) canvas = document.createElement("canvas").getContext("2d");
  if (!canvas) return text.length * size * 0.6;
  const family = getComputedStyle(document.body).fontFamily || "sans-serif";
  canvas.font = `${size === sizes.title ? 600 : 400} ${size}px ${family}`;
  return canvas.measureText(text).width;
}

function svg<K extends keyof SVGElementTagNameMap>(tag: K, attrs: Record<string, string | number> = {}): SVGElementTagNameMap[K] {
  const el = document.createElementNS(svgNS, tag);
  for (const [k, v] of Object.entries(attrs)) el.setAttribute(k, String(v));
  return el;
}

/** The outline of node n, by its kind. */
function shape(n: LayoutNode): SVGElement {
  const { x, y, w, h } = n;
  const s = sizes.slant;
  switch (n.kind) {
    case "approval":
      return svg("polygon", { points: `${x + s},${y} ${x + w - s},${y} ${x + w},${y + h / 2} ${x + w - s},${y + h} ${x + s},${y + h} ${x},${y + h / 2}` });
    case "copy":
    case "upsert":
      return svg("polygon", { points: `${x + s},${y} ${x + w},${y} ${x + w - s},${y + h} ${x},${y + h}` });
    case "trigger":
    case "end":
      return svg("rect", { x, y, width: w, height: h, rx: Math.min(h / 2, 18) });
    case "loop":
      return svg("rect", { x, y, width: w, height: h, rx: 10 });
    case "systemAction":
      return svg("rect", { x, y, width: w, height: h, rx: 3 });
    default:
      return svg("rect", { x, y, width: w, height: h, rx: 10 });
  }
}

/** The text of node n: its kind, its title and its notes, centered. */
function texts(n: LayoutNode): SVGTextElement {
  const cx = n.x + n.w / 2;
  const t = svg("text", { x: cx, y: n.y + sizes.padY, "text-anchor": "middle" });
  if (n.kind === "end") {
    t.setAttribute("y", String(n.y + n.h / 2));
    t.setAttribute("dominant-baseline", "central");
    t.setAttribute("font-size", String(sizes.note));
    t.textContent = n.lines[0] ?? "";
    return t;
  }
  let dy = sizes.noteLine - 3;
  const line = (text: string, cls: string, size: number, step: number) => {
    const span = svg("tspan", { x: cx, dy, class: cls, "font-size": size });
    span.textContent = text;
    t.append(span);
    dy = step;
  };
  line(n.kindLabel, "wfd-kind", sizes.note, sizes.titleLine);
  for (const l of n.lines) line(l, "wfd-title", sizes.title, sizes.titleLine);
  if (n.lines.length > 0) dy = sizes.noteLine;
  for (const l of n.notes) line(l, "wfd-note", sizes.note, sizes.noteLine);
  return t;
}

/** The SVG of the layout l, labelled label; with host.openRecord a step or trigger opens on click (or Enter). */
export function renderDiagram(l: Layout, label: string, host: DiagramHost): HTMLElement {
  const box = document.createElement("div");
  box.className = "wfd-box";
  const root = svg("svg", { width: l.width, height: l.height, viewBox: `0 0 ${l.width} ${l.height}`, role: "group", "aria-label": label, class: "wfd-svg" });
  const defs = svg("defs");
  const arrow = `wfd-arrow-${++diagrams}`;
  const marker = svg("marker", { id: arrow, viewBox: "0 0 10 10", refX: 9, refY: 5, markerWidth: 7, markerHeight: 7, orient: "auto-start-reverse" });
  marker.append(svg("path", { d: "M 0 0 L 10 5 L 0 10 z", class: "wfd-arrowhead" }));
  defs.append(marker);
  root.append(defs);

  // Loops first, so that the steps and arrows in them are drawn above them.
  const loops = svg("g", { "aria-hidden": "true" });
  const edges = svg("g", { "aria-hidden": "true", class: "wfd-edges" });
  const nodes = svg("g");
  for (const e of l.edges) {
    const path = svg("polyline", { points: e.points.map(([x, y]) => `${x},${y}`).join(" "), class: e.back ? "wfd-edge wfd-back" : "wfd-edge", "marker-end": `url(#${arrow})` });
    edges.append(path);
    if (e.label) {
      const [x0, y0] = e.points[0]!;
      const [, y1] = e.points[1]!;
      const t = svg("text", { x: x0 + 6, y: (y0 + y1) / 2, "dominant-baseline": "central", class: "wfd-edge-label", "font-size": sizes.note });
      t.textContent = e.label;
      edges.append(t);
    }
  }
  for (const n of l.nodes) {
    const g = svg("g", { class: ["wfd-node", `wfd-${n.kind}`, n.status ? `wfd-${n.status}` : "", n.inactive ? "wfd-inactive" : ""].filter((c) => c).join(" ") });
    const state = n.status ? strings.status[n.status] ?? n.status : n.inactive ? strings.inactive : "";
    const name = [n.kindLabel, n.lines.join(" "), ...n.notes, state].filter((x) => x).join(", ");
    const title = svg("title");
    title.textContent = name;
    g.append(title, shape(n));
    if (n.kind === "systemAction") {
      g.append(svg("line", { x1: n.x + 6, y1: n.y, x2: n.x + 6, y2: n.y + n.h, class: "wfd-inner" }));
      g.append(svg("line", { x1: n.x + n.w - 6, y1: n.y, x2: n.x + n.w - 6, y2: n.y + n.h, class: "wfd-inner" }));
    }
    if (n.kind === "loop" && n.head) g.append(svg("line", { x1: n.x, y1: n.y + n.head, x2: n.x + n.w, y2: n.y + n.head, class: "wfd-inner" }));
    g.append(texts(n));
    const ref = n.ref;
    if (ref && host.openRecord) {
      g.classList.add("wfd-link");
      g.setAttribute("tabindex", "0");
      g.setAttribute("role", "button");
      g.setAttribute("aria-label", strings.open(n.lines.join(" ")));
      const open = () => host.openRecord?.({ list: ref.list, id: ref.id, title: n.id, selection: [] });
      g.addEventListener("click", (ev) => {
        ev.stopPropagation(); // a step in a loop: not the loop too
        open();
      });
      g.addEventListener("keydown", (ev) => {
        if (ev.key !== "Enter" && ev.key !== " ") return;
        ev.preventDefault();
        ev.stopPropagation();
        open();
      });
    } else {
      g.setAttribute("role", "img");
      g.setAttribute("aria-label", name);
    }
    (n.kind === "loop" ? loops : nodes).append(g);
  }
  root.append(loops, edges, nodes);
  box.append(root);
  return box;
}

function note(text: string, error = false): HTMLElement {
  const p = document.createElement("p");
  p.className = error ? "rl-note rl-error" : "rl-note";
  p.textContent = text;
  return p;
}

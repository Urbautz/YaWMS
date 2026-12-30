// The workflows of a record (DATA_MODEL.md, Workflows): a tab of the detail
// panel that shows the workflow runs the record started (its workflowRuns),
// newest first, each with its steps and how far they are.
//
// Nothing is loaded until the tab is opened. It loads again when the record
// or one of its related lists is saved here, as such saves advance the runs.
// A run opens in a sub-tab.

import { formatTime } from "../grid/format.ts";
import { icon } from "../grid/popup.ts";
import type { RelatedTab } from "../grid/record.ts";
import { DataError, type FilterGroup, type ListMeta, type Row } from "../grid/types.ts";
import { type OpenRecord, onRecordChange, remoteSource, reportListError } from "./listview.ts";

/** All user-visible strings of the workflows tab, ready for the i18n catalog. */
const strings = {
  title: "Workflows",
  loading: "Loading …",
  none: "No workflows.",
  failed: "The workflows could not be loaded.",
  noAccess: "Your role has no access to the workflow runs.",
  run: (code: string) => `Run ${code}`,
  open: (code: string) => `Open run ${code}`,
  started: (at: string) => `Started ${at}`,
  doneAt: (at: string) => `Done ${at}`,
  status: {
    active: "Active",
    done: "Done",
    waiting: "Waiting",
    wip: "Work in progress",
    cancelled: "Cancelled",
    skipped: "Skipped",
  } as Record<string, string>,
  decision: { approved: "Approved", rejected: "Rejected" } as Record<string, string>,
  decided: (decision: string, by: string) => `${decision} by ${by}`,
  progress: (done: number, total: number) => `${done} of ${total} records`,
  cancelledAt: (at: string) => `Cancelled ${at}`,
} as const;

export const workflowRunsField = "workflowRuns";
const runList = "workflow.run";
const stepList = "workflow.runstep";
const workflowList = "base.workflowdefinition";
/** The most runs shown: the newest, so that their steps fit in one page (maxSteps). */
const maxRuns = 50;
/** The most rows of a page of the list API. */
const maxSteps = 500;

/** What the tab asks of the view it is in. */
export interface WorkflowsHost {
  /** Opens a run in a sub-tab; without it, runs do not open. */
  openRecord?(record: OpenRecord): void;
}

/** The codes of the runs of row, newest first. */
function runCodes(row: Row): string[] {
  const v = row[workflowRunsField];
  return Array.isArray(v) ? v.filter((c): c is string => typeof c === "string").reverse().slice(0, maxRuns) : [];
}

/** The Workflows tab for records of meta; none for a list without workflow runs (or of the runs themselves). */
export function workflowTabs(meta: ListMeta, host: WorkflowsHost): RelatedTab[] {
  if (!meta.fields.some((f) => f.name === workflowRunsField) || meta.id.startsWith("workflow.")) return [];
  let root: HTMLElement | undefined;
  let shown: Row | undefined;
  let loads = 0;
  const load = (): void => {
    if (!root || !shown) return;
    const n = ++loads;
    const el = root;
    const codes = runCodes(shown);
    if (codes.length === 0) {
      el.replaceChildren(note(strings.none));
      return;
    }
    if (!el.firstChild) el.replaceChildren(note(strings.loading));
    loadRuns(codes).then(
      (runs) => {
        if (n === loads) el.replaceChildren(runs.length > 0 ? runsEl(runs, host) : note(strings.none));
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
      icon: "account_tree",
      count: (row) => Promise.resolve(runCodes(row).length),
      show(container, row) {
        if (!root) {
          root = document.createElement("div");
          root.className = "wf";
          container.replaceChildren(root);
          // A save of the record, or of a record related to it, may have advanced its runs.
          for (const list of new Set([meta.id, ...(meta.related ?? []).map((r) => r.list)])) {
            onRecordChange(root, list, (change) => {
              const mine = change.rows?.find((r) => r.id === shown?.id && list === meta.id);
              if (mine) shown = mine;
              if (mine || list !== meta.id) load();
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

/** A run with its steps, and the description of its workflow if known. */
interface Run {
  row: Row;
  workflow: string;
  steps: Row[];
}

const inCodes = (field: string, codes: string[]): FilterGroup => ({ op: "and", items: [{ field, op: "in", values: codes }] });

/** The runs of codes, newest first, with their steps in order. */
async function loadRuns(codes: string[]): Promise<Run[]> {
  const signal = new AbortController().signal;
  const page = { offset: 0, aggregate: [] };
  const [runs, steps] = await Promise.all([
    remoteSource(runList).query({ ...page, limit: maxRuns, filter: inCodes("code", codes), sort: [{ field: "createdAt", desc: true }] }, signal),
    remoteSource(stepList).query({ ...page, limit: maxSteps, filter: inCodes("run", codes), sort: [{ field: "run" }, { field: "seq" }] }, signal),
  ]);
  const workflows = [...new Set((runs.rows ?? []).map((r) => String(r.workflow ?? "")))].filter((c) => c !== "");
  // Their descriptions, where the role may read the workflows.
  const names = new Map<string, string>();
  try {
    const defs = await remoteSource(workflowList).query({ offset: 0, limit: workflows.length, aggregate: [], filter: inCodes("code", workflows) }, signal);
    for (const d of defs.rows ?? []) if (typeof d.description === "string") names.set(String(d.code), d.description);
  } catch {
    // The codes are shown.
  }
  const byRun = new Map<string, Row[]>();
  for (const s of steps.rows ?? []) {
    const run = String(s.run ?? "");
    byRun.set(run, [...(byRun.get(run) ?? []), s]);
  }
  return (runs.rows ?? []).map((row) => {
    const code = String(row.workflow ?? "");
    return { row, workflow: names.get(code) ?? code, steps: byRun.get(String(row.code)) ?? [] };
  });
}

function note(text: string, error = false): HTMLElement {
  const p = document.createElement("p");
  p.className = error ? "rl-note rl-error" : "rl-note";
  p.textContent = text;
  return p;
}

const stepIcons: Record<string, string> = {
  done: "check_circle",
  active: "radio_button_checked",
  wip: "pending",
  waiting: "radio_button_unchecked",
  cancelled: "cancel",
  skipped: "do_not_disturb_on",
};

/** "user:anna" → "anna"; others as they are. */
function actorName(actor: string): string {
  return actor.startsWith("user:") ? actor.slice(5) : actor;
}

/** How deep the step s is in loops (its parent, the parent's parent …), of the run's steps. */
function depthOf(s: Row, steps: Row[]): number {
  let depth = 0;
  let parent = typeof s.parent === "string" ? s.parent : "";
  while (parent !== "" && depth < 10) {
    depth++;
    const p = steps.find((x) => x.step === parent);
    parent = p && typeof p.parent === "string" ? p.parent : "";
  }
  return depth;
}

/** What a step says besides its status: who decided an approval, how far a loop got. */
function stepDetail(s: Row): string {
  if (typeof s.decision === "string" && s.decision !== "") {
    const d = strings.decision[s.decision] ?? s.decision;
    return typeof s.decidedBy === "string" ? strings.decided(d, actorName(s.decidedBy)) : d;
  }
  if (typeof s.loopTotal === "number" && typeof s.loopDone === "number" && s.status !== "done") return strings.progress(s.loopDone, s.loopTotal);
  return "";
}

function statusChip(status: string): HTMLElement {
  const s = document.createElement("span");
  s.className = `wf-status wf-${status}`;
  s.textContent = strings.status[status] ?? status;
  return s;
}

function runsEl(runs: Run[], host: WorkflowsHost): HTMLElement {
  const ul = document.createElement("ul");
  ul.className = "wf-runs";
  for (const run of runs) {
    const code = String(run.row.code ?? "");
    const status = String(run.row.status ?? "");
    const li = document.createElement("li");
    li.className = `wf-run wf-${status}`;
    const head = document.createElement("div");
    head.className = "wf-head";
    const name = document.createElement("span");
    name.className = "wf-name";
    name.textContent = run.workflow;
    name.title = String(run.row.workflow ?? "");
    let ref: HTMLElement;
    if (host.openRecord) {
      const b = document.createElement("button");
      b.type = "button";
      b.className = "link-button wf-code";
      b.title = strings.open(code);
      b.addEventListener("click", () => host.openRecord?.({ list: runList, id: String(run.row.id), title: code, selection: [] }));
      ref = b;
    } else {
      ref = document.createElement("span");
      ref.className = "wf-code";
    }
    ref.textContent = strings.run(code);
    head.append(name, statusChip(status), ref);
    const when = document.createElement("p");
    when.className = "wf-when";
    const at =
      typeof run.row.doneAt === "string"
        ? strings.doneAt(formatTime(run.row.doneAt))
        : typeof run.row.cancelledAt === "string"
          ? strings.cancelledAt(formatTime(run.row.cancelledAt))
          : "";
    when.textContent = [typeof run.row.createdAt === "string" ? strings.started(formatTime(run.row.createdAt)) : "", at].filter((x) => x).join(" · ");
    li.append(head, when);
    if (run.steps.length > 0) {
      const ol = document.createElement("ol");
      ol.className = "wf-steps";
      for (const s of run.steps) {
        const st = String(s.status ?? "");
        const item = document.createElement("li");
        item.className = `wf-step wf-${st}`;
        item.title = strings.status[st] ?? st;
        const depth = depthOf(s, run.steps);
        if (depth > 0) {
          item.classList.add("wf-nested");
          item.style.setProperty("--wf-depth", String(depth));
        }
        const title = document.createElement("span");
        title.textContent = String(s.title ?? s.step ?? "");
        item.append(icon(stepIcons[st] ?? "radio_button_unchecked", "icon-sm wf-icon"), title);
        const detail = stepDetail(s);
        if (detail !== "") {
          const p = document.createElement("p");
          p.className = "wf-detail";
          p.textContent = detail;
          item.append(p);
        }
        if (typeof s.message === "string" && s.message !== "") {
          const msg = document.createElement("p");
          msg.className = "wf-message";
          msg.textContent = s.message;
          item.append(msg);
        }
        ol.append(item);
      }
      li.append(ol);
    }
    ul.append(li);
  }
  return ul;
}

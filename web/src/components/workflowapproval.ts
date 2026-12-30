// The dialog of the function Approve of an approval task in My tasks
// (server/internal/list/workflow_approval.go): what the run will do, that
// is the fields the change changed, before and after, and how many records
// each of its loops goes through, with the yes/no questions of the step.
// Approve and Reject hand back { decision, params }.

import { formatValue } from "../grid/format.ts";
import type { ActionDialogInput, FieldDef } from "../grid/types.ts";

export const strings = {
  field: "Field",
  before: "Before",
  after: "After",
  empty: "—",
  records: (n: number) => (n === 1 ? "1 record" : `${n} records`),
  approve: "Approve",
  reject: "Reject",
  back: "Back",
  refused: "The decision could not be saved.",
} as const;

/** A field the change changed (list.ApprovalChange). */
interface ApprovalChange {
  field: FieldDef;
  before: unknown;
  after: unknown;
}

/** A loop of the run with its records as of now (list.ApprovalLoop). */
interface ApprovalLoop {
  step: string;
  title: string;
  list: string;
  count: number;
}

/** What the server gives the dialog (list.ApprovalData). */
interface ApprovalData {
  run: string;
  step: string;
  title: string;
  list: string;
  key: string;
  changes: ApprovalChange[];
  loops: ApprovalLoop[];
  params: { name: string; title: string }[];
}

/** What the dialog hands back (list approvalParams). */
export interface ApprovalParams {
  decision: "approved" | "rejected";
  params: Record<string, boolean>;
}

let dialogs = 0;

/** The text of a value of a change; empty is a dash. */
export function changeText(f: FieldDef, v: unknown): string {
  const s = formatValue(f, v);
  return s === "" ? strings.empty : s;
}

/** Opens the dialog; resolves with the decision, or undefined if the user goes back. */
export function workflowApprovalDialog(input: ActionDialogInput): Promise<unknown> {
  const data = (input.data ?? {}) as Partial<ApprovalData>;
  const changes = data.changes ?? [];
  const loops = data.loops ?? [];
  const questions = data.params ?? [];
  const before = (input.params as Partial<ApprovalParams> | undefined)?.params ?? {};

  const back = document.activeElement instanceof HTMLElement ? document.activeElement : null;
  const uid = `wfa-${++dialogs}`;
  const dlg = document.createElement("dialog");
  dlg.className = "wfc-dialog wfa-dialog";
  dlg.setAttribute("aria-labelledby", `${uid}-title`);
  const form = document.createElement("form");
  form.method = "dialog";
  const h = document.createElement("h2");
  h.id = `${uid}-title`;
  h.textContent = data.title || input.heading;
  const what = document.createElement("p");
  what.className = "wfc-what";
  what.textContent = data.key || input.record;
  form.append(h, what);

  if (changes.length > 0) {
    const table = document.createElement("table");
    table.className = "wfa-changes";
    const head = table.createTHead().insertRow();
    for (const t of [strings.field, strings.before, strings.after]) {
      const th = document.createElement("th");
      th.scope = "col";
      th.textContent = t;
      head.append(th);
    }
    const body = table.createTBody();
    for (const c of changes) {
      const tr = body.insertRow();
      const th = document.createElement("th");
      th.scope = "row";
      th.textContent = c.field.title || c.field.name;
      tr.append(th);
      tr.insertCell().textContent = changeText(c.field, c.before);
      const after = tr.insertCell();
      after.className = "wfa-after";
      after.textContent = changeText(c.field, c.after);
    }
    form.append(table);
  }

  if (loops.length > 0) {
    const ul = document.createElement("ul");
    ul.className = "wfa-loops";
    for (const l of loops) {
      const li = document.createElement("li");
      const title = document.createElement("span");
      title.textContent = l.title;
      const count = document.createElement("span");
      count.className = "wfa-count";
      count.textContent = strings.records(l.count);
      li.append(title, count);
      ul.append(li);
    }
    form.append(ul);
  }

  const boxes = new Map<string, HTMLInputElement>();
  if (questions.length > 0) {
    const fs = document.createElement("div");
    fs.className = "wfa-params";
    for (const q of questions) {
      const label = document.createElement("label");
      label.className = "wfa-param";
      const box = document.createElement("input");
      box.type = "checkbox";
      box.name = q.name;
      box.checked = before[q.name] === true;
      boxes.set(q.name, box);
      label.append(box, document.createTextNode(q.title));
      fs.append(label);
    }
    form.append(fs);
  }

  if (input.errors && Object.keys(input.errors).length > 0) {
    const msg = document.createElement("p");
    msg.className = "wfc-message";
    msg.setAttribute("role", "alert");
    msg.textContent = strings.refused;
    form.append(msg);
  }

  const foot = document.createElement("footer");
  foot.className = "wfc-foot";
  const cancel = document.createElement("button");
  cancel.type = "button";
  cancel.className = "g-button";
  cancel.textContent = strings.back;
  cancel.addEventListener("click", () => dlg.close(""));
  const reject = document.createElement("button");
  reject.type = "submit";
  reject.className = "g-button";
  reject.value = "rejected";
  reject.textContent = strings.reject;
  const ok = document.createElement("button");
  ok.type = "submit";
  ok.className = "primary";
  ok.value = "approved";
  ok.textContent = strings.approve;
  foot.append(cancel, reject, ok);
  form.append(foot);
  dlg.append(form);
  document.body.append(dlg);

  return new Promise((resolve) => {
    dlg.addEventListener("close", () => {
      dlg.remove();
      back?.focus();
      const decision = dlg.returnValue;
      if (decision !== "approved" && decision !== "rejected") {
        resolve(undefined);
        return;
      }
      const params: Record<string, boolean> = {};
      for (const [name, box] of boxes) params[name] = box.checked;
      resolve({ decision, params } satisfies ApprovalParams);
    });
    dlg.showModal();
    ok.focus();
  });
}

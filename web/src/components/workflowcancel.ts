// The dialog of the functions Cancel workflow and Restart workflow of a
// workflow run (server/internal/list/workflow_cancel.go): the steps that are
// in progress or done and forbid it, or their warnings to confirm. With a
// step that forbids it there is only Close. Hands back { confirmed: true }.

import type { ActionDialogInput } from "../grid/types.ts";

export const strings = {
  forbidden: "These steps are in progress or done and do not allow it:",
  warnings: "Please note:",
  status: { done: "Done", wip: "Work in progress" } as Record<string, string>,
  back: "Back",
  close: "Close",
  notConfirmed: "Confirm the warnings first.",
} as const;

/** A step in progress or done that forbids it or warns (list.CancelStep). */
interface CancelStep {
  step: string;
  title: string;
  status: string;
  warning?: string;
}

/** What the server gives the dialog (list.CancelData). */
interface CancelData {
  run: string;
  forbidden: CancelStep[];
  warnings: CancelStep[];
}

let dialogs = 0;

/** Opens the dialog; resolves with the parameters, or undefined if the user goes back. */
export function workflowCancelDialog(input: ActionDialogInput): Promise<unknown> {
  const data = (input.data ?? {}) as Partial<CancelData>;
  const forbidden = data.forbidden ?? [];
  const warnings = data.warnings ?? [];

  const back = document.activeElement instanceof HTMLElement ? document.activeElement : null;
  const uid = `wfc-${++dialogs}`;
  const dlg = document.createElement("dialog");
  dlg.className = "wfc-dialog";
  dlg.setAttribute("aria-labelledby", `${uid}-title`);
  const form = document.createElement("form");
  form.method = "dialog";
  const h = document.createElement("h2");
  h.id = `${uid}-title`;
  h.textContent = input.heading;
  const what = document.createElement("p");
  what.className = "wfc-what";
  what.textContent = input.record;
  form.append(h, what);

  const list = (intro: string, steps: CancelStep[], cls: string): void => {
    const p = document.createElement("p");
    p.className = `wfc-intro ${cls}`;
    p.textContent = intro;
    const ul = document.createElement("ul");
    ul.className = "wfc-steps";
    for (const s of steps) {
      const li = document.createElement("li");
      const title = document.createElement("span");
      title.className = "wfc-step";
      title.textContent = s.title;
      const status = document.createElement("span");
      status.className = "wfc-status";
      status.textContent = strings.status[s.status] ?? s.status;
      li.append(title, status);
      if (s.warning) {
        const w = document.createElement("p");
        w.className = "wfc-warning";
        w.textContent = s.warning;
        li.append(w);
      }
      ul.append(li);
    }
    form.append(p, ul);
  };
  if (forbidden.length > 0) list(strings.forbidden, forbidden, "wfc-forbidden");
  else if (warnings.length > 0) list(strings.warnings, warnings, "");
  if (input.errors && Object.keys(input.errors).length > 0) {
    const msg = document.createElement("p");
    msg.className = "wfc-message";
    msg.setAttribute("role", "alert");
    msg.textContent = strings.notConfirmed;
    form.append(msg);
  }

  const foot = document.createElement("footer");
  foot.className = "wfc-foot";
  const cancel = document.createElement("button");
  cancel.type = "button";
  cancel.className = "g-button";
  cancel.textContent = forbidden.length > 0 ? strings.close : strings.back;
  cancel.addEventListener("click", () => dlg.close(""));
  foot.append(cancel);
  let ok: HTMLButtonElement | undefined;
  if (forbidden.length === 0) {
    ok = document.createElement("button");
    ok.type = "submit";
    ok.className = "primary";
    ok.value = "ok";
    ok.textContent = input.heading;
    foot.append(ok);
  }
  form.append(foot);
  dlg.append(form);
  document.body.append(dlg);

  return new Promise((resolve) => {
    dlg.addEventListener("close", () => {
      dlg.remove();
      back?.focus();
      resolve(dlg.returnValue === "ok" ? { confirmed: true } : undefined);
    });
    dlg.showModal();
    (ok ?? cancel).focus();
  });
}

// My tasks (DATA_MODEL.md, Workflows): the workflow run steps to be done that
// are assigned to the role of the session, or to no role.
//
//   bell        in the main menu, with the number of open tasks; a click
//               counts them again and opens My tasks. Counted when the page
//               loads, every 5 minutes, when the role changes, and when a
//               save completes a run step.
//   completed   a save or an action that completes run steps says so in the
//               message bar (taskmessage.ts)
//
// Saves announce completed steps with a "yawms:tasks" event on document
// (announceTasks); My tasks lists reload on it.

import { api } from "../core/api.ts";
import { byId } from "../core/dom.ts";
import { findItem, getMenu, type MenuItem } from "../core/menu.ts";
import type { CompletedStep } from "../grid/types.ts";

/** All user-visible strings of the bell, ready for the i18n catalog. */
const strings = {
  bell: (n: number) => (n === 1 ? "My tasks: 1 open" : `My tasks: ${n} open`),
  bellUnknown: "My tasks",
} as const;

/** The list of My tasks (its menu point has the same id). */
export const myTasksList = "workflow.mytask";

/** The event on document after a save that completed run steps. */
export const tasksEvent = "yawms:tasks";

/** How often the bell counts again, in ms. */
const refreshEvery = 5 * 60 * 1000;

/** The most the bell shows; more: "99+". */
const maxShown = 99;

/** Tells the bell and My tasks that a save completed run steps. */
export function announceTasks(completed: CompletedStep[] | undefined): void {
  if (completed?.length) document.dispatchEvent(new CustomEvent(tasksEvent));
}

/**
 * Wires up the bell of the main menu (the "menu" partial). open opens My
 * tasks. The bell stays hidden if the role has no My tasks.
 */
export function initTasksBell(open: (item: MenuItem) => void): void {
  const button = byId("menu-tasks", HTMLButtonElement);
  const badge = byId("menu-tasks-count", HTMLElement);
  let pending: AbortController | undefined;

  const show = (n: number | undefined) => {
    const label = n === undefined ? strings.bellUnknown : strings.bell(n);
    button.setAttribute("aria-label", label);
    button.title = label;
    badge.hidden = !n;
    badge.textContent = n === undefined ? "" : n > maxShown ? `${maxShown}+` : String(n);
  };

  const count = async () => {
    pending?.abort();
    const ctl = new AbortController();
    pending = ctl;
    try {
      const res = await api<{ total: number }>("POST", `/api/list/${myTasksList}/query`, { limit: 1 }, ctl.signal);
      if (pending === ctl) show(res.ok ? res.body?.total : undefined);
    } catch {
      if (pending === ctl) show(undefined); // unreachable, or aborted by a newer count
    }
  };

  const item = async (): Promise<MenuItem | undefined> => {
    try {
      return findItem(await getMenu(), myTasksList)?.item;
    } catch {
      return undefined;
    }
  };

  void item().then((it) => {
    if (!it) return;
    button.hidden = false;
    void count();
    setInterval(() => void count(), refreshEvery);
    document.addEventListener(tasksEvent, () => void count());
    document.addEventListener("yawms:selection", () => void count());
    button.addEventListener("click", () => {
      void count();
      void item().then((now) => now && open(now));
    });
  });
}

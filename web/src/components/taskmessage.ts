// The message of a save or an action that completed workflow run steps
// (tasks.ts): "4711 saved, workflow 123 step "Select Item Type" is
// completed." Apart from the bell, so that it can be tested without the page.

import { rangeText } from "../grid/format.ts";
import type { CompletedStep } from "../grid/types.ts";

/** All user-visible strings of the message, ready for the i18n catalog. */
const strings = {
  completed: (run: string, titles: string[]) =>
    titles.length === 1 ? `workflow ${run} step ${quoted(titles[0]!)} is completed` : `workflow ${run} steps ${titles.map(quoted).join(", ")} are completed`,
  runDone: "the workflow is done",
} as const;

const quoted = (s: string) => `"${s}"`;

/**
 * Returns message (e.g. "4711 saved.") with the run steps completed added:
 * "4711 saved, workflow 123 step "Select Item Type" is completed."
 */
export function withCompleted(message: string, completed: CompletedStep[] | undefined): string {
  if (!completed?.length) return message;
  const runs = new Map<string, { titles: string[]; done: boolean }>();
  for (const c of completed) {
    const r = runs.get(c.run) ?? { titles: [], done: false };
    r.titles.push(c.title);
    r.done ||= c.runDone === true;
    runs.set(c.run, r);
  }
  const parts = [...runs].map(([run, r]) => strings.completed(rangeText(run), r.titles) + (r.done ? `, ${strings.runDone}` : ""));
  return `${message.replace(/[.!]$/, "")}, ${parts.join("; ")}.`;
}

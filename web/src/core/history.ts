// The command bar history (server: sys.commandhistory): the commands the
// user ran, newest first, each once. Read from the page at start (home.html
// embeds it), changed through POST /api/commandhistory
// (server/internal/child/commandhistory.go). It belongs to the user, so it
// follows them to every device.
//
// A command is kept in its parts (HistoryCommand: the function, and the
// search text, view and filter it opens with), not as text; commandText
// writes it the way the command bar reads it.
//
// Commands are added when the command bar runs one, and when a list view
// saves or loads a saved filter or saves a view (the command that opens
// the list the same way). All tabs share it: every change dispatches
// "yawms:commandhistory" on document.

import { api } from "./api.ts";
import { formatCommand } from "./command.ts";

/** How many commands are kept (store.MaxCommandHistory). */
const maxEntries = 50;

/** One command: the function (menu point id) and what it opens with; absent: not given. */
export interface HistoryCommand {
  fn: string;
  search?: string;
  view?: string;
  filter?: string;
}

let entries: readonly HistoryCommand[] = [];
// Requests under way: the server's answer replaces the list only when none
// is left, so a quick second command is not undone by the first answer.
let pending = 0;

/** The command as the command bar reads it: "base.device scanner -v compact -f open". */
export function commandText(c: HistoryCommand): string {
  return formatCommand(c.fn, c);
}

/** c with its parts trimmed and empty ones left out; undefined without a function. */
function normalize(c: unknown): HistoryCommand | undefined {
  if (typeof c !== "object" || c === null) return undefined;
  const o = c as Record<string, unknown>;
  const part = (k: string): string => (typeof o[k] === "string" ? o[k].trim() : "");
  const fn = part("fn");
  if (fn === "") return undefined;
  const out: HistoryCommand = { fn };
  for (const k of ["search", "view", "filter"] as const) {
    const v = part(k);
    if (v !== "") out[k] = v;
  }
  return out;
}

function same(a: HistoryCommand, b: HistoryCommand): boolean {
  return a.fn === b.fn && (a.search ?? "") === (b.search ?? "") && (a.view ?? "") === (b.view ?? "") && (a.filter ?? "") === (b.filter ?? "");
}

function parse(raw: unknown): HistoryCommand[] {
  return Array.isArray(raw) ? raw.map(normalize).filter((c): c is HistoryCommand => c !== undefined) : [];
}

/** Reads the history embedded in the page (<script type="application/json" id="commandhistory">). */
export function initCommandHistory(): void {
  const el = document.getElementById("commandhistory");
  try {
    entries = parse(el?.textContent ? JSON.parse(el.textContent) : null);
  } catch {
    entries = [];
  }
}

/** The commands, newest first. */
export function getHistory(): readonly HistoryCommand[] {
  return entries;
}

/** Puts command first in the history. Failures are not reported: the history is a convenience. */
export function recordCommand(command: HistoryCommand): void {
  const c = normalize(command);
  if (!c) return;
  publish([c, ...entries.filter((e) => !same(e, c))].slice(0, maxEntries));
  void send({ add: c });
}

/** Takes command out of the history. */
export function removeCommand(command: HistoryCommand): void {
  const c = normalize(command);
  if (!c) return;
  publish(entries.filter((e) => !same(e, c)));
  void send({ remove: c });
}

async function send(body: { add?: HistoryCommand; remove?: HistoryCommand }): Promise<void> {
  pending++;
  let res;
  try {
    res = await api<{ entries?: unknown }>("POST", "/api/commandhistory", body);
  } catch {
    res = undefined;
  } finally {
    pending--;
  }
  if (pending === 0 && res?.ok && Array.isArray(res.body?.entries)) publish(parse(res.body.entries));
}

function publish(next: readonly HistoryCommand[]): void {
  const unchanged = next.length === entries.length && next.every((e, i) => same(e, entries[i]!));
  entries = next;
  if (!unchanged) document.dispatchEvent(new CustomEvent("yawms:commandhistory"));
}

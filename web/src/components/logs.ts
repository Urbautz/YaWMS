// The link between records and the transaction log (sys.logs, menu point
// System › Logs): from a change in a record's history to the log entry of the
// request that made it (logOpener), and from a log entry to the records it
// changed or failed to change (logTabs, a tab of its detail panel).
//
// The history names the request only for roles that may read the log.

import type { RelatedTab } from "../grid/record.ts";
import type { ListMeta, Row } from "../grid/types.ts";
import { type OpenRecord, remoteSource, reportListError } from "./listview.ts";
import { messageBar } from "./messagebar.ts";

/** All user-visible strings of the log links, ready for the i18n catalog. */
const strings = {
  title: "Objects",
  none: "No objects changed.",
  gone: "The log entry of this change is no longer kept.",
  open: (name: string) => `Open ${name}`,
  version: (n: number) => `v${n}`,
  more: (shown: number, all: number) => `${shown} of ${all} changes are listed.`,
  ops: { create: "Created", update: "Changed", delete: "Deleted", note: "Comment or document", failed: "Not changed" } as Record<string, string>,
} as const;

const logList = "sys.logs";

interface LogHost {
  /** Opens a record in a sub-tab; without it, there are no links. */
  openRecord?(record: OpenRecord): void;
}

/** Opens the log entry of a request (RecordConfig.openLog). */
export function logOpener(host: LogHost): { openLog?: (requestId: string) => void } {
  const open = host.openRecord;
  if (!open) return {};
  return { openLog: (requestId) => void openLog(requestId, (r) => open.call(host, r)) };
}

async function openLog(requestId: string, open: (record: OpenRecord) => void): Promise<void> {
  try {
    const res = await remoteSource(logList).query(
      { offset: 0, limit: 5, aggregate: [], filter: { op: "and", items: [{ field: "requestId", op: "eq", value: requestId }] } },
      new AbortController().signal,
    );
    // Two, if its Child failed after it had logged the request: the one with the changes.
    const rows = res.rows ?? [];
    const row = rows.find((r) => objectsOf(r).length > 0) ?? rows[0];
    if (row) open({ list: logList, id: row.id, title: String(row.action ?? requestId), selection: [] });
    else messageBar.info(strings.gone);
  } catch (err) {
    reportListError(err);
  }
}

function objectsOf(row: Row): Record<string, unknown>[] {
  return Array.isArray(row.objects) ? (row.objects as Record<string, unknown>[]) : [];
}

/** The Objects tab for the entries of the log; none for other lists. */
export function logTabs(meta: ListMeta, host: LogHost): RelatedTab[] {
  if (meta.id !== logList) return [];
  return [
    {
      title: strings.title,
      icon: "data_object",
      count: (row) => Promise.resolve(objectsOf(row).length),
      show: (container, row) => container.replaceChildren(objectsEl(row, host)),
    },
  ];
}

function objectsEl(row: Row, host: LogHost): HTMLElement {
  const objects = objectsOf(row);
  if (objects.length === 0) return note(strings.none);
  const ul = document.createElement("ul");
  ul.className = "log-objects";
  for (const o of objects) {
    const list = String(o.list ?? "");
    const id = typeof o.record === "string" ? o.record : "";
    const op = String(o.op ?? "");
    const name = `${list} ${String(o.key ?? "") || id}`.trim();
    const li = document.createElement("li");
    let ref: HTMLElement;
    if (host.openRecord && id !== "") {
      const b = document.createElement("button");
      b.type = "button";
      b.className = "link-button";
      b.title = strings.open(name);
      b.addEventListener("click", () => host.openRecord?.({ list, id, title: String(o.key ?? "") || name, selection: [] }));
      ref = b;
    } else {
      ref = document.createElement("span");
    }
    ref.textContent = name;
    const what = document.createElement("span");
    what.className = op === "failed" ? "log-op log-failed" : "log-op";
    what.textContent = [strings.ops[op] ?? op, typeof o.version === "number" ? strings.version(o.version) : ""].filter((x) => x !== "").join(" · ");
    li.append(ref, what);
    ul.append(li);
  }
  const box = document.createElement("div");
  box.append(ul);
  const listed = objects.filter((o) => o.op !== "failed").length;
  if (typeof row.changes === "number" && row.changes > listed) box.append(note(strings.more(listed, row.changes)));
  return box;
}

function note(text: string): HTMLElement {
  const p = document.createElement("p");
  p.className = "rl-note";
  p.textContent = text;
  return p;
}

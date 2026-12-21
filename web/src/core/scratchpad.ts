// The user's scratchpad (base.user scratchpad): objects put aside from a
// record's Share menu, newest first. Read from the page at start (home.html
// embeds it), changed through POST /api/scratchpad
// (server/internal/child/scratchpad.go). It belongs to the user, so it
// follows them to every device. An entry stays when its object is deleted.
//
// All tabs share it: every change dispatches "yawms:scratchpad" on document.

import { api, errorCode } from "./api.ts";

export interface ScratchpadEntry {
  /** The object's list (menu point id), e.g. "base.device". */
  list: string;
  /** Title and icon of the list, e.g. "Devices". */
  listTitle: string;
  listIcon: string;
  /** The record id in the list. */
  id: string;
  /** Code and name of the object when it was put aside. */
  code: string;
  name?: string;
  remark?: string;
  /** When it was put aside (RFC 3339). */
  at: string;
}

/** What is put on the scratchpad. */
export interface ScratchpadObject {
  list: string;
  id: string;
  code: string;
  name?: string;
}

/** Why a change failed: an API error code, or "network". */
export class ScratchpadError extends Error {
  constructor(readonly code: string, readonly max?: number) {
    super(`scratchpad: ${code}`);
  }
}

let entries: readonly ScratchpadEntry[] = [];

/** Reads the scratchpad embedded in the page (<script type="application/json" id="scratchpad">). */
export function initScratchpad(): void {
  const el = document.getElementById("scratchpad");
  try {
    const raw: unknown = el?.textContent ? JSON.parse(el.textContent) : null;
    entries = Array.isArray(raw) ? raw.filter(isEntry) : [];
  } catch {
    entries = [];
  }
}

/** The objects on the scratchpad, newest first. */
export function getScratchpad(): readonly ScratchpadEntry[] {
  return entries;
}

/** Whether the object is on the scratchpad. */
export function onScratchpad(list: string, id: string): boolean {
  return entries.some((e) => e.list === list && e.id === id);
}

/**
 * Puts obj first on the scratchpad, with remark if given; an object already
 * on it moves to the top and keeps its remark unless a new one is given.
 * Throws a ScratchpadError if that fails.
 */
export function addToScratchpad(obj: ScratchpadObject, remark = ""): Promise<void> {
  return change({ op: "add", list: obj.list, id: obj.id, code: obj.code, name: obj.name ?? "", remark });
}

/** Takes the object off the scratchpad. Throws a ScratchpadError if that fails. */
export function removeFromScratchpad(list: string, id: string): Promise<void> {
  return change({ op: "remove", list, id });
}

async function change(body: Record<string, string>): Promise<void> {
  let res;
  try {
    res = await api<{ entries?: unknown; max?: number }>("POST", "/api/scratchpad", body);
  } catch {
    throw new ScratchpadError("network");
  }
  if (!res.ok || !Array.isArray(res.body?.entries)) {
    throw new ScratchpadError(errorCode(res) || String(res.status), typeof res.body?.max === "number" ? res.body.max : undefined);
  }
  entries = res.body.entries.filter(isEntry);
  document.dispatchEvent(new CustomEvent("yawms:scratchpad"));
}

function isEntry(e: unknown): e is ScratchpadEntry {
  const x = e as Partial<ScratchpadEntry> | null;
  return typeof x?.list === "string" && typeof x.id === "string" && typeof x.code === "string" && typeof x.listTitle === "string";
}

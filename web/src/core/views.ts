// The saved views and filters of the lists, through the views API
// (GET/POST /api/views/{list}[/save|delete|default],
// server/internal/child/views.go). Loaded per list on first use and kept;
// every change answers with the list's views anew, which replace the kept
// ones. All tabs share them: a change dispatches "yawms:views" on document
// with {list}. Another role sees other rights, so a role change
// ("yawms:selection") forgets them.

import { api, errorCode } from "./api.ts";
import type { SavedKind, SavedView, ViewList } from "./viewstate.ts";
import type { ViewState } from "../grid/types.ts";

/** Why a request failed: an API error code ("nameTaken", "invalidState" …, or "network"), with its details. */
export class ViewError extends Error {
  readonly code: string;
  readonly details: Record<string, unknown>;

  constructor(code: string, details: Record<string, unknown> = {}) {
    super(`views: ${code}`);
    this.code = code;
    this.details = details;
  }
}

const loaded = new Map<string, ViewList>();
const loading = new Map<string, Promise<ViewList>>();

document.addEventListener("yawms:selection", () => {
  loaded.clear();
  loading.clear();
});

const url = (list: string, action = "") => `/api/views/${encodeURIComponent(list)}${action ? `/${action}` : ""}`;

/** The views of list as loaded so far, undefined until loadViews has answered. */
export function cachedViews(list: string): ViewList | undefined {
  return loaded.get(list);
}

/** The views of list; loaded once, then kept (refresh: load again). Throws ViewError. */
export function loadViews(list: string, refresh = false): Promise<ViewList> {
  const have = loaded.get(list);
  if (have && !refresh) return Promise.resolve(have);
  const running = loading.get(list);
  if (running) return running;
  const p = request<ViewList>(list, "GET", "").finally(() => loading.delete(list));
  loading.set(list, p);
  return p;
}

async function request<T extends ViewList>(list: string, method: "GET" | "POST", action: string, body?: unknown): Promise<T> {
  let res;
  try {
    res = await api<T>(method, url(list, action), body);
  } catch {
    throw new ViewError("network");
  }
  if (!res.ok || !res.body || !Array.isArray(res.body.views)) {
    throw new ViewError(errorCode(res) || (res.status === 401 ? "notLoggedIn" : "unavailable"), (res.body ?? {}) as Record<string, unknown>);
  }
  const vl: ViewList = { views: res.body.views, defaults: res.body.defaults ?? {}, canShare: res.body.canShare === true };
  loaded.set(list, vl);
  if (method === "POST") document.dispatchEvent(new CustomEvent("yawms:views", { detail: { list } }));
  return { ...res.body, ...vl };
}

export interface SaveRequest {
  kind: SavedKind;
  name: string;
  shared: boolean;
  state: ViewState;
  overwrite?: boolean;
}

/** Saves a view or filter; returns it as stored. Throws ViewError ("nameTaken" without overwrite). */
export async function saveView(list: string, req: SaveRequest): Promise<SavedView> {
  const res = await request<ViewList & { saved?: SavedView }>(list, "POST", "save", req);
  if (!res.saved) throw new ViewError("unavailable");
  return res.saved;
}

export async function deleteView(list: string, v: SavedView): Promise<void> {
  await request(list, "POST", "delete", { id: v.id, version: v.version });
}

/**
 * Sets a default of list: the user's own one (id, or standard: the standard
 * layout / no filter, or neither: the default for everyone applies again),
 * or with shared the default for everyone (id, or null: none).
 */
export async function setDefault(list: string, kind: SavedKind, target: { id: string | null; standard?: boolean; shared?: boolean }): Promise<void> {
  await request(list, "POST", "default", {
    kind,
    id: target.id,
    standard: target.standard === true,
    shared: target.shared === true,
  });
}

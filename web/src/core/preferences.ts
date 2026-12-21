// The user's settings on the app page: read from the page at start (home.html
// embeds them, so nothing is shown in the wrong format first), and loaded and
// saved through GET/POST /api/preferences (server/internal/child/session.go).
// Formatting with them is grid/prefs.ts.

import { defaultPreferences, type Preferences, setPreferences } from "../grid/prefs.ts";
import { api, type ApiResult } from "./api.ts";

/** Whether the user has saved settings; false: the browser's conventions apply. */
let saved = false;

export function hasSavedPreferences(): boolean {
  return saved;
}

/** Puts the settings embedded in the page in force (<script type="application/json" id="preferences">). */
export function initPreferences(): void {
  const el = document.getElementById("preferences");
  let p: Preferences | null = null;
  try {
    p = el?.textContent ? (JSON.parse(el.textContent) as Preferences | null) : null;
  } catch {
    p = null;
  }
  saved = p !== null;
  setPreferences(p ?? defaultPreferences());
}

/** Reads the stored settings (null: none yet). Throws only if the server cannot be reached. */
export function loadPreferences(): Promise<ApiResult<{ preferences: Preferences | null }>> {
  return api<{ preferences: Preferences | null }>("GET", "/api/preferences");
}

/**
 * Stores p and puts it in force; on success, document receives a
 * "yawms:preferences" event, so the page can show everything anew. Throws
 * only if the server cannot be reached.
 */
export async function savePreferences(p: Preferences): Promise<ApiResult<{ error?: string; field?: string }>> {
  const res = await api<{ error?: string; field?: string }>("POST", "/api/preferences", p);
  if (res.ok) {
    saved = true;
    setPreferences(p);
    document.dispatchEvent(new CustomEvent<Preferences>("yawms:preferences", { detail: p }));
  }
  return res;
}

// The menu points the user starred (base.user favorites): read from the page
// at start (home.html embeds them, so the menu shows them at once), changed
// through POST /api/favorites (server/internal/child/session.go). They belong
// to the user, so they follow them to every device; the menu shows only those
// the session's role may read.
//
// All tabs share them: every change dispatches "yawms:favorites" on document.

import { api, errorCode } from "./api.ts";

/** Why a change failed: an API error code, or "network". */
export class FavoriteError extends Error {
  constructor(readonly code: string, readonly max?: number) {
    super(`favorites: ${code}`);
  }
}

let favorites: readonly string[] = [];
// Requests under way: the server's answer replaces the list only when none
// is left, so a quick second click is not undone by the first answer.
let pending = 0;

/** Reads the favorites embedded in the page (<script type="application/json" id="favorites">). */
export function initFavorites(): void {
  const el = document.getElementById("favorites");
  try {
    const raw: unknown = el?.textContent ? JSON.parse(el.textContent) : null;
    favorites = Array.isArray(raw) ? raw.filter((f): f is string => typeof f === "string") : [];
  } catch {
    favorites = [];
  }
}

/** The ids of the starred menu points, in the order they were starred. */
export function getFavorites(): readonly string[] {
  return favorites;
}

export function isFavorite(id: string): boolean {
  return favorites.includes(id);
}

/**
 * Stars the menu point (favorite true, appended at the end) or takes the
 * star away. The change shows at once; if the server refuses it, it is
 * undone and a FavoriteError thrown.
 */
export async function setFavorite(id: string, favorite: boolean): Promise<void> {
  if (isFavorite(id) === favorite) return;
  const apply = (on: boolean): void => {
    const rest = favorites.filter((f) => f !== id);
    publish(on ? [...rest, id] : rest);
  };
  apply(favorite);
  pending++;
  let res;
  try {
    res = await api<{ favorites?: string[]; max?: number }>("POST", "/api/favorites", { id, favorite });
  } catch {
    res = undefined;
  } finally {
    pending--;
  }
  if (res?.ok && Array.isArray(res.body?.favorites)) {
    if (pending === 0) publish(res.body.favorites);
    return;
  }
  apply(!favorite);
  if (!res) throw new FavoriteError("network");
  throw new FavoriteError(errorCode(res) || String(res.status), typeof res.body?.max === "number" ? res.body.max : undefined);
}

function publish(next: readonly string[]): void {
  const same = next.length === favorites.length && next.every((f, i) => f === favorites[i]);
  favorites = next;
  if (!same) document.dispatchEvent(new CustomEvent("yawms:favorites"));
}

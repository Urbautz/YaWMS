// The main menu as the session's role sees it: GET /api/menu (interim JSON
// API of the session's Child, until GraphQL exists). The server filters it
// by the role's permissions (server/internal/auth); each menu point carries
// the rights the role holds on it.
//
// The menu is loaded once per page and shared by all tabs. Changing the
// workplace (role) invalidates it: see invalidateMenu().

import { api, errorCode } from "./api.ts";

export interface MenuRight {
  /** "read", "history", "write" or a detailed right such as "write.password". */
  name: string;
  title: string;
}

export interface MenuItem {
  /** The menu point, also the permission resource, e.g. "base.user". */
  id: string;
  title: string;
  icon: string;
  /** The rights the session's role holds on the menu point. */
  rights: MenuRight[];
}

export interface MenuArea {
  id: string;
  title: string;
  icon: string;
  items: MenuItem[];
  /** The area has no menu points yet. */
  planned: boolean;
}

export interface Menu {
  /** Code of the role the menu was built for. */
  role: string;
  areas: MenuArea[];
}

/** The error of a failed load; code is the API's error code, or "network". */
export class MenuError extends Error {
  constructor(readonly code: string, readonly status: number) {
    super(`menu: ${code || status}`);
  }
}

let cached: Promise<Menu> | undefined;

/** The menu, loaded on first use. A failed load is retried on the next call. */
export function getMenu(): Promise<Menu> {
  cached ??= load().catch((err: unknown) => {
    cached = undefined;
    throw err;
  });
  return cached;
}

/** Forgets the loaded menu, e.g. after the role changed. */
export function invalidateMenu(): void {
  cached = undefined;
}

async function load(): Promise<Menu> {
  let res;
  try {
    res = await api<Menu>("GET", "/api/menu");
  } catch {
    throw new MenuError("network", 0);
  }
  if (!res.ok || !res.body) throw new MenuError(errorCode(res), res.status);
  return res.body;
}

/** The menu point with the given id, with its area. */
export function findItem(menu: Menu, id: string): { area: MenuArea; item: MenuItem } | undefined {
  for (const area of menu.areas) {
    const item = area.items.find((i) => i.id === id);
    if (item) return { area, item };
  }
  return undefined;
}

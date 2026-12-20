// Loads the main menu (core/menu.ts) for the views that show it, and reports
// a failed load once to the message bar, however many tabs wait for it.

import { getMenu, MenuError, type Menu } from "../core/menu.ts";
import { messageBar } from "./messagebar.ts";

const messages = {
  network: "Cannot reach the server to load the menu. Check your connection and try again.",
  failed: "The menu could not be loaded. Try again later.",
  sessionEnded: "Your session has ended. Please sign in again.",
} as const;

let watched: Promise<Menu> | undefined;

/** The menu of the session's role; a failed load is reported to the message bar. */
export function loadMenu(): Promise<Menu> {
  const p = getMenu();
  if (p !== watched) {
    watched = p;
    p.catch((err: unknown) => {
      if (!(err instanceof MenuError)) return messageBar.error(messages.failed);
      if (err.code === "network") return messageBar.error(messages.network);
      if (err.status === 401 || err.status === 403 || err.code === "passwordChangeRequired" || err.code === "selectionRequired") {
        // The session is gone or must go through the login steps again.
        messageBar.error(messages.sessionEnded);
        setTimeout(() => location.assign("/"), 1500);
        return;
      }
      messageBar.error(messages.failed);
    });
  }
  return p;
}

/** Whether rights let the user change something, not only read. */
export function canWrite(rights: { name: string }[]): boolean {
  return rights.some((r) => r.name === "write" || r.name.startsWith("write."));
}

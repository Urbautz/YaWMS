// The browser's Back and Reload on the app page (home.html), handled by the
// app instead of leaving or reloading the page.
//
// Back (the browser's button, Alt+←, a mouse's back button) goes back in the
// shown tab, like the back button in the tab itself (tabs.ts, goBack). To
// catch it, the page keeps an extra history entry ("guard") on top of its
// own ("base"): Back moves from the guard to the base (popstate), the app
// goes back, and a new guard is put on top. Where there is nothing to go
// back to, the message bar says so and the page stays: Sign out leaves.
//
// Reload (F5, Ctrl+R, ⌘R) loads the content of the tabs again instead of the
// page; Shift+F5 and Ctrl+F5 still reload the page. The browser's reload
// button cannot be caught: it reloads the page, which restores the tabs with
// their history.
//
// Chrome and Edge skip, on Back, history entries that a page added without
// a user action. So the guard is set again on a click or key press whenever
// it is missing.

import { messageBar } from "./messagebar.ts";

/** All user-visible strings, ready for the i18n catalog. */
const strings = {
  nothingBack: "Nothing to go back to in this tab. To leave YaWMS, sign out.",
  reloaded: "Reloaded the tabs. Shift+F5 reloads the whole page.",
} as const;

/** What Back and Reload do in the app. */
export interface BackNavigation {
  /** Goes back; returns false if there is nothing to go back to. */
  back(): boolean;
  reload(): void;
}

interface GuardState {
  yawms: "base" | "guard";
}

/** Catches the browser's Back and Reload. Call once. */
export function initBackNavigation(nav: BackNavigation): void {
  ensureGuard();
  window.addEventListener("popstate", (ev: PopStateEvent) => {
    if ((ev.state as GuardState | null)?.yawms !== "base") return;
    if (!nav.back()) messageBar.info(strings.nothingBack);
    ensureGuard();
  });
  for (const type of ["pointerdown", "keydown"] as const) {
    document.addEventListener(type, ensureGuard, { capture: true, passive: true });
  }
  window.addEventListener("keydown", (ev) => {
    if (!isReloadKey(ev)) return;
    ev.preventDefault();
    nav.reload();
    messageBar.info(strings.reloaded);
  });
}

/** Puts the guard entry on top of the page's own, unless it is there. */
function ensureGuard(): void {
  if ((history.state as GuardState | null)?.yawms === "guard") return;
  history.replaceState({ yawms: "base" } satisfies GuardState, "");
  history.pushState({ yawms: "guard" } satisfies GuardState, "");
}

function isReloadKey(ev: KeyboardEvent): boolean {
  if (ev.altKey || ev.shiftKey) return false;
  if (ev.key === "F5" || ev.key === "BrowserRefresh") return !ev.ctrlKey && !ev.metaKey;
  return (ev.ctrlKey || ev.metaKey) && ev.key.toLowerCase() === "r";
}

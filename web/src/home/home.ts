// Page of a logged-in session (for now only "logged in as").
//
// Sign out: POST /logout (Mum, server/internal/mum/login.go), then reload:
// the session is gone, so the next page is the login page.

import { byId } from "../core/dom.ts";

/** All user-visible strings of this page's script, ready for the i18n catalog. */
const messages = {
  network: "Cannot reach the server. Check your connection and try again.",
} as const satisfies Record<string, string>;

const logout = byId("logout", HTMLButtonElement);
const message = byId("home-message", HTMLElement);

logout.addEventListener("click", () => {
  void signOut();
});

async function signOut(): Promise<void> {
  logout.disabled = true;
  logout.setAttribute("aria-busy", "true");
  message.hidden = true;
  try {
    // Any answer means the session is over or was already gone.
    await fetch("/logout", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: "{}",
      credentials: "same-origin",
      cache: "no-store",
    });
  } catch {
    logout.disabled = false;
    logout.setAttribute("aria-busy", "false");
    message.textContent = messages.network;
    message.hidden = false;
    return;
  }
  location.reload();
}

// Page of a logged-in session once warehouse and role are chosen (for now:
// who is logged in, and where). "Change" is a plain link to /select.

import { wireSignOut } from "../core/api.ts";
import { byId } from "../core/dom.ts";

const message = byId("home-message", HTMLElement);

wireSignOut(byId("logout", HTMLButtonElement), (text) => {
  message.textContent = text;
  message.hidden = false;
});

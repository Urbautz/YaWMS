// "Change your password" (password.html): POST /api/password. Then, if the
// change was required, on to the next step (choosing the workplace), which
// the server picks for "/"; else back to the app, which confirms the change
// (main menu, ?password=changed).
//
// The server checks the rules again; the checks here only save a round trip.

import { api, errorCode, wireSignOut } from "../core/api.ts";
import { withRecordLink } from "../core/deeplink.ts";
import { byId } from "../core/dom.ts";

/** All user-visible strings of this page's script, ready for the i18n catalog. */
const messages = {
  currentRequired: "Please enter your current password.",
  newRequired: "Please enter a new password.",
  tooShort: (min: number) => `The new password must have at least ${min} characters.`,
  tooLong: "The new password is too long.",
  unchanged: "The new password must differ from the current one.",
  mismatch: "The two new passwords do not match.",
  wrongPassword: "The current password is not correct.",
  tooManyAttempts: "Too many wrong attempts. Please sign out and sign in again.",
  sessionEnded: "Your session has ended. Please sign in again.",
  network: "Cannot reach the server. Check your connection and try again.",
  unavailable: "The service is temporarily unavailable. Please try again.",
} as const;

const form = byId("password-form", HTMLFormElement);
const current = byId("current-password", HTMLInputElement);
const next = byId("new-password", HTMLInputElement);
const confirm = byId("confirm-password", HTMLInputElement);
const submit = byId("submit", HTMLButtonElement);
const message = byId("page-message", HTMLElement);
const minLength = Number(form.dataset.minLength) || 1;
const required = form.dataset.required === "true";

const inputs = [current, next, confirm];
const show = (text: string, ...invalid: HTMLInputElement[]): void => {
  message.textContent = text;
  message.hidden = false;
  for (const el of inputs) el.setAttribute("aria-invalid", String(invalid.includes(el)));
  invalid[0]?.focus();
};
const clear = (): void => {
  message.hidden = true;
  for (const el of inputs) el.removeAttribute("aria-invalid");
};
for (const el of inputs) el.addEventListener("input", clear);

/** Characters as the server counts them (code points). */
const length = (s: string): number => [...s].length;

form.addEventListener("submit", (ev) => {
  ev.preventDefault();
  void change();
});

async function change(): Promise<void> {
  if (current.value === "") return show(messages.currentRequired, current);
  if (next.value === "") return show(messages.newRequired, next);
  if (length(next.value) < minLength) return show(messages.tooShort(minLength), next);
  if (next.value === current.value) return show(messages.unchanged, next);
  if (next.value !== confirm.value) return show(messages.mismatch, confirm);

  clear();
  setBusy(true);
  let res;
  try {
    res = await api<{ minLength?: number }>("POST", "/api/password", {
      currentPassword: current.value,
      newPassword: next.value,
    });
  } catch {
    setBusy(false);
    return show(messages.network);
  }
  if (res.ok) {
    location.assign(required ? withRecordLink("/") : "/?password=changed");
    return;
  }
  setBusy(false);
  switch (errorCode(res)) {
    case "wrongPassword":
      current.value = "";
      return show(messages.wrongPassword, current);
    case "tooShort":
      return show(messages.tooShort(res.body?.minLength ?? minLength), next);
    case "tooLong":
      return show(messages.tooLong, next);
    case "unchanged":
      return show(messages.unchanged, next);
    case "tooManyAttempts":
      submit.disabled = true;
      return show(messages.tooManyAttempts);
  }
  if (res.status === 401 || res.status === 403) {
    // The session is gone: the next page is the login page.
    show(messages.sessionEnded);
    setTimeout(() => location.assign("/"), 1500);
    return;
  }
  show(messages.unavailable);
}

function setBusy(busy: boolean): void {
  submit.disabled = busy;
  submit.setAttribute("aria-busy", String(busy));
  for (const el of inputs) el.disabled = busy;
}

wireSignOut(byId("logout", HTMLButtonElement), (text) => show(text));

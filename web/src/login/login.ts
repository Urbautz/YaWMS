// Login page.
//
// Sends the credentials as JSON to POST /login. On success it reloads the
// page: the session is then logged in, so its Child serves the app instead
// of this page.
//
// Expected answers from /login:
//   2xx            logged in
//   400, 401, 403  wrong username or password
//   404, 405, 501  login is not available on this server (yet)
//   429            too many attempts
//   anything else  service unavailable

import type { MaterialIcon } from "material-icons";

/** All user-visible strings of this page's script, ready for the i18n catalog. */
const messages = {
  missing: "Enter your username and password.",
  invalid: "Wrong username or password.",
  tooMany: "Too many attempts. Please wait a moment and try again.",
  notAvailable: "Sign-in is not available on this server yet.",
  unavailable: "The service is temporarily unavailable. Please try again.",
  network: "Cannot reach the server. Check your connection and try again.",
  showPassword: "Show password",
  hidePassword: "Hide password",
} as const satisfies Record<string, string>;

type ErrorKey = Exclude<keyof typeof messages, "showPassword" | "hidePassword">;

/** The credentials sent to POST /login. */
interface LoginRequest {
  username: string;
  password: string;
}

/** Returns the element with the given id, checking that it exists and has the expected type. */
function byId<T extends Element>(id: string, type: abstract new () => T): T {
  const el = document.getElementById(id);
  if (!(el instanceof type)) {
    throw new Error(`login page: #${id} is missing or not a ${type.name}`);
  }
  return el;
}

/** Returns the first descendant of root matching selector, which must exist. */
function query<T extends Element>(root: ParentNode, selector: string, type: abstract new () => T): T {
  const el = root.querySelector(selector);
  if (!(el instanceof type)) {
    throw new Error(`login page: ${selector} is missing or not a ${type.name}`);
  }
  return el;
}

const form = byId("login-form", HTMLFormElement);
const username = byId("username", HTMLInputElement);
const password = byId("password", HTMLInputElement);
const submit = byId("login-submit", HTMLButtonElement);
const message = byId("login-message", HTMLElement);
const reveal = byId("reveal", HTMLButtonElement);
const capsHint = byId("caps-hint", HTMLElement);
const revealIcon = query(reveal, ".icon", HTMLElement);

/** Sets the icon shown by an .icon element (a Material Icons ligature name). */
function setIcon(el: HTMLElement, name: MaterialIcon): void {
  el.textContent = name;
}

let busy = false;

form.addEventListener("submit", (ev) => {
  ev.preventDefault();
  void signIn();
});

async function signIn(): Promise<void> {
  if (busy) return;
  clearError();

  const req: LoginRequest = { username: username.value.trim(), password: password.value };
  if (!req.username || !req.password) {
    const empty = [req.username ? null : username, req.password ? null : password].filter((f) => f !== null);
    showError("missing", empty);
    return;
  }

  setBusy(true);
  let res: Response;
  try {
    res = await fetch("/login", {
      method: "POST",
      headers: { "Content-Type": "application/json", Accept: "application/json" },
      body: JSON.stringify(req),
      credentials: "same-origin",
      cache: "no-store",
    });
  } catch {
    setBusy(false);
    showError("network");
    return;
  }

  if (res.ok) {
    // Stay busy until the reload has replaced this page.
    location.reload();
    return;
  }

  setBusy(false);
  const key = errorFor(res.status);
  if (key === "invalid") {
    password.value = "";
    showError(key, [username, password], password);
  } else {
    showError(key);
  }
}

function errorFor(status: number): ErrorKey {
  switch (status) {
    case 400:
    case 401:
    case 403:
      return "invalid";
    case 404:
    case 405:
    case 501:
      return "notAvailable";
    case 429:
      return "tooMany";
    default:
      return "unavailable";
  }
}

/** Shows the message, marks the given fields as invalid and focuses one of them. */
function showError(key: ErrorKey, fields: HTMLInputElement[] = [], focus: HTMLInputElement | undefined = fields[0]): void {
  message.textContent = messages[key];
  message.hidden = false;
  for (const f of fields) f.setAttribute("aria-invalid", "true");
  focus?.focus();
}

function clearError(): void {
  message.hidden = true;
  message.textContent = "";
  username.removeAttribute("aria-invalid");
  password.removeAttribute("aria-invalid");
}

function setBusy(on: boolean): void {
  busy = on;
  submit.disabled = on;
  submit.setAttribute("aria-busy", String(on));
  username.readOnly = on;
  password.readOnly = on;
}

// Typing into a field marked invalid clears the mark.
for (const f of [username, password]) {
  f.addEventListener("input", () => f.removeAttribute("aria-invalid"));
}

// Show or hide the password.
reveal.addEventListener("click", () => {
  const show = password.type === "password";
  password.type = show ? "text" : "password";
  reveal.setAttribute("aria-pressed", String(show));
  reveal.setAttribute("aria-label", show ? messages.hidePassword : messages.showPassword);
  setIcon(revealIcon, show ? "visibility_off" : "visibility");
  password.focus();
});

// Warn when Caps Lock is on while typing the password.
function updateCapsHint(ev: KeyboardEvent): void {
  capsHint.hidden = !ev.getModifierState("CapsLock");
}
password.addEventListener("keydown", updateCapsHint);
password.addEventListener("keyup", updateCapsHint);
password.addEventListener("blur", () => {
  capsHint.hidden = true;
});

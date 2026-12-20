// The main menu: the bar on top of every app page (the "menu" partial in
// public/partials.html). From left to right:
//
//   logo and name   link to the home page
//   command bar     disabled until it is built
//   workplace       warehouse, role and device: find-as-you-type comboboxes.
//                   A change is saved at once (POST /api/session/selection).
//                   Switching to a role that operates devices asks for the
//                   device first; the device field is shown only for such roles.
//   settings        no function yet
//   user menu       the user's name; opens "Change password" and "Sign out"
//                   (WAI-ARIA menu button: Enter, Space or the arrow keys open
//                   it, arrow keys / Home / End move, Escape closes)
//
// Below the bar, a notice line shows confirmations and errors. After a saved
// change, document receives a "yawms:selection" event with the new
// Selection as detail, so the page can reload what depends on it.

import { errorCode, wireSignOut } from "../core/api.ts";
import { byId } from "../core/dom.ts";
import {
  type Field,
  type Options,
  type Selection,
  devicesFor,
  loadOptions,
  saveSelection,
  toComboOptions,
} from "../core/session.ts";
import { YawmsCombobox } from "./combobox.ts";

/** All user-visible strings of the menu, ready for the i18n catalog. */
const messages = {
  saved: (where: string) => `Now working in ${where}.`,
  chooseDevice: (role: string) => `Choose a device to work as ${role}.`,
  cancel: "Cancel",
  passwordChanged: "Your password has been changed.",
  unavailable: {
    warehouse: "Your warehouse is no longer available to you. Please choose another one.",
    role: "Your role is no longer assigned to you. Please choose another one.",
    device: "Your device is no longer available. Please choose another one.",
  },
  loadFailed: "The workplace choices could not be loaded. Reload the page to try again.",
  saveFailed: "The change could not be saved. Please try again.",
  sessionEnded: "Your session has ended. Please sign in again.",
  network: "Cannot reach the server. Check your connection and try again.",
} as const;

/** Wires up the main menu of the current page. Call once. */
export function initMainMenu(): void {
  notice = createNotice();
  initUserMenu();
  initWorkplace();
  // Confirmation after a voluntary password change (password.ts).
  const url = new URL(location.href);
  if (url.searchParams.get("password") === "changed") {
    url.searchParams.delete("password");
    history.replaceState(history.state, "", url);
    notice.info(messages.passwordChanged, 5000);
  }
}

// --- Notice line below the bar ---

interface Notice {
  info(msg: string, hideAfterMs?: number, action?: { label: string; run: () => void }): void;
  error(msg: string): void;
  hide(): void;
}

let notice: Notice;

function createNotice(): Notice {
  const box = byId("menu-notice", HTMLElement);
  const text = byId("menu-notice-text", HTMLElement);
  const action = byId("menu-notice-action", HTMLButtonElement);
  const close = byId("menu-notice-close", HTMLButtonElement);
  const icon = box.querySelector<HTMLElement>(".icon");
  let timer = 0;
  let onAction: (() => void) | undefined;

  const hide = (): void => {
    clearTimeout(timer);
    box.hidden = true;
    onAction = undefined;
  };
  const show = (kind: "info" | "error", msg: string, hideAfterMs = 0, act?: { label: string; run: () => void }): void => {
    clearTimeout(timer);
    box.classList.toggle("info", kind === "info");
    if (icon) icon.textContent = kind === "info" ? "info" : "error";
    text.textContent = msg;
    action.hidden = !act;
    action.textContent = act?.label ?? "";
    onAction = act?.run;
    box.hidden = false;
    if (hideAfterMs > 0) timer = window.setTimeout(hide, hideAfterMs);
  };
  action.addEventListener("click", () => {
    const run = onAction;
    hide();
    run?.();
  });
  close.addEventListener("click", hide);
  return {
    info: (msg: string, hideAfterMs = 0, act?: { label: string; run: () => void }) => show("info", msg, hideAfterMs, act),
    error: (msg: string) => show("error", msg),
    hide,
  };
}

// --- User menu ---

function initUserMenu(): void {
  const button = byId("user-button", HTMLButtonElement);
  const popup = byId("user-popup", HTMLElement);
  const items = [...popup.querySelectorAll<HTMLElement>('[role="menuitem"]')];
  const area = button.parentElement!;

  const isOpen = (): boolean => !popup.hidden;
  const open = (focus: number): void => {
    popup.hidden = false;
    button.setAttribute("aria-expanded", "true");
    items.at(focus)?.focus();
  };
  const close = (returnFocus: boolean): void => {
    if (!isOpen()) return;
    popup.hidden = true;
    button.setAttribute("aria-expanded", "false");
    if (returnFocus) button.focus();
  };

  button.addEventListener("click", () => (isOpen() ? close(false) : open(0)));
  button.addEventListener("keydown", (ev) => {
    if (ev.key === "ArrowDown" || ev.key === "ArrowUp") {
      ev.preventDefault();
      open(ev.key === "ArrowDown" ? 0 : -1);
    }
  });
  popup.addEventListener("keydown", (ev) => {
    const i = items.indexOf(document.activeElement as HTMLElement);
    const move = (to: number): void => {
      ev.preventDefault();
      items.at(to % items.length)?.focus();
    };
    switch (ev.key) {
      case "ArrowDown":
        return move(i + 1);
      case "ArrowUp":
        return move(i - 1);
      case "Home":
        return move(0);
      case "End":
        return move(-1);
      case "Escape":
        ev.preventDefault();
        return close(true);
    }
  });
  // Close when the focus or a click goes elsewhere.
  area.addEventListener("focusout", (ev) => {
    if (!area.contains(ev.relatedTarget as Node | null)) close(false);
  });
  document.addEventListener("pointerdown", (ev) => {
    if (!area.contains(ev.target as Node)) close(false);
  });

  wireSignOut(byId("logout", HTMLButtonElement), (msg) => {
    close(false);
    notice.error(msg);
  });
}

// --- Workplace: warehouse, role, device ---

function initWorkplace(): void {
  const boxes: Record<Field, YawmsCombobox> = {
    warehouse: byId("menu-warehouse", YawmsCombobox),
    role: byId("menu-role", YawmsCombobox),
    device: byId("menu-device", YawmsCombobox),
  };
  const fields = Object.keys(boxes) as Field[];
  let options: Options | undefined;
  /** The choice stored in the session. */
  let saved: Selection = { warehouse: boxes.warehouse.value, role: boxes.role.value, device: boxes.device.value };
  let busy = false;

  const nameOf = (field: Field, code: string): string => {
    const list = field === "warehouse" ? options?.warehouses : field === "role" ? options?.roles : options?.devices;
    return list?.find((o) => o.code === code)?.name ?? code;
  };

  /** Shows the device field, with the role's devices, if the role needs one. */
  const showDevices = (role: string): number => {
    const devices = devicesFor(options, role);
    boxes.device.options = toComboOptions(devices);
    boxes.device.hidden = devices.length === 0;
    return devices.length;
  };

  /** Puts the fields back to the stored choice. */
  const revert = (): void => {
    boxes.warehouse.value = saved.warehouse;
    boxes.role.value = saved.role;
    showDevices(saved.role);
    boxes.device.value = saved.device;
    for (const f of fields) boxes[f].input.removeAttribute("aria-invalid");
  };

  const setBusy = (on: boolean): void => {
    busy = on;
    for (const f of fields) boxes[f].disabled = on;
  };

  const save = async (sel: Selection): Promise<void> => {
    setBusy(true);
    let res;
    try {
      res = await saveSelection(sel);
    } catch {
      setBusy(false);
      revert();
      return notice.error(messages.network);
    }
    setBusy(false);
    if (res.ok) {
      saved = sel;
      for (const f of fields) boxes[f].input.removeAttribute("aria-invalid");
      const where = [sel.warehouse, sel.role, sel.device].filter(Boolean).join(" · ");
      notice.info(messages.saved(where), 4000);
      document.dispatchEvent(new CustomEvent<Selection>("yawms:selection", { detail: sel }));
      return;
    }
    revert();
    const code = errorCode(res);
    if (code === "invalidSelection") {
      // The choices changed meanwhile (e.g. a device was deactivated).
      notice.error(messages.unavailable[res.body?.field ?? "warehouse"]);
      void load();
    } else if (res.status === 401 || res.status === 403 || code === "passwordChangeRequired") {
      notice.error(messages.sessionEnded);
      setTimeout(() => location.assign("/"), 1500);
    } else {
      notice.error(messages.saveFailed);
    }
  };

  const onChange = (field: Field): void => {
    if (busy) return;
    const role = boxes.role.value;
    if (field === "role") {
      // The device stays if the new role may operate it too.
      const count = showDevices(role);
      if (count === 1) boxes.device.value = boxes.device.options[0]!.value;
      if (role === saved.role && !boxes.device.value) boxes.device.value = saved.device;
    }
    const sel: Selection = { warehouse: boxes.warehouse.value, role, device: boxes.device.value };
    if (devicesFor(options, role).length === 0) {
      sel.device = "";
    } else if (!sel.device) {
      // The role needs a device: ask for it before saving anything.
      boxes.device.input.setAttribute("aria-invalid", "true");
      notice.info(messages.chooseDevice(nameOf("role", role)), 0, { label: messages.cancel, run: revert });
      boxes.device.openList();
      return;
    }
    if (sel.warehouse === saved.warehouse && sel.role === saved.role && sel.device === saved.device) {
      for (const f of fields) boxes[f].input.removeAttribute("aria-invalid");
      notice.hide();
      return;
    }
    void save(sel);
  };
  for (const f of fields) boxes[f].addEventListener("change", () => onChange(f));

  const load = async (): Promise<void> => {
    let res;
    try {
      res = await loadOptions();
    } catch {
      return notice.error(messages.network);
    }
    if (!res.ok || !res.body) {
      if (res.status === 401 || res.status === 403) {
        notice.error(messages.sessionEnded);
        setTimeout(() => location.assign("/"), 1500);
        return;
      }
      return notice.error(messages.loadFailed);
    }
    options = res.body;
    saved = options.selected;
    boxes.warehouse.options = toComboOptions(options.warehouses);
    boxes.role.options = toComboOptions(options.roles);
    revert();
    // Something chosen earlier that is gone now: ask for a new choice.
    const gone = fields.find((f) => saved[f] !== "" && boxes[f].value === "");
    if (gone) {
      boxes[gone].input.setAttribute("aria-invalid", "true");
      notice.error(messages.unavailable[gone]);
    }
  };
  void load();
}

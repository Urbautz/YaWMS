// The main menu: the bar on top of every app page (the "menu" partial in
// public/partials.html). From left to right:
//
//   logo and name   link to the home page
//   command bar     opens a function, with a search text (commandbar.ts)
//   workplace       warehouse, role, company and device: find-as-you-type
//                   comboboxes that show the codes (the list and the tooltip
//                   the names too). Company "Any": all of the user's.
//                   A change is saved at once (POST /api/session/selection).
//                   Switching to a role that operates devices asks for the
//                   device first; the device field is shown only for such roles.
//   bell            the number of open tasks of the role; opens My tasks
//                   (tasks.ts)
//   settings        opens the user's settings (settings.ts): number, date and
//                   time formats, time zone, units
//   user menu       the user's name; opens "Change password" and "Sign out"
//                   (WAI-ARIA menu button: Enter, Space or the arrow keys open
//                   it, arrow keys / Home / End move, Escape closes)
//
// Confirmations and errors go to the message bar (messagebar.ts). After a
// saved change, document receives a "yawms:selection" event with the new
// Selection as detail, so the page can reload what depends on it.

import { errorCode, wireSignOut } from "../core/api.ts";
import { byId } from "../core/dom.ts";
import {
  allWarehouses,
  anyCompany,
  companyOptions,
  warehouseOptions,
  type Field,
  type Options,
  type Selection,
  setCurrentSelection,
  devicesFor,
  freeDevices,
  loadOptions,
  saveSelection,
  strings as sessionStrings,
  toComboOptions,
} from "../core/session.ts";
import { YawmsCombobox } from "./combobox.ts";
import { messageBar } from "./messagebar.ts";
import { initSettings } from "./settings.ts";

/** All user-visible strings of the menu, ready for the i18n catalog. */
const messages = {
  saved: (where: string) => `Now working in ${where}.`,
  chooseDevice: (role: string) => `Choose a device to work as ${role}.`,
  cancel: "Cancel",
  cancelled: "Change cancelled.",
  passwordChanged: "Your password has been changed.",
  unavailable: {
    warehouse: "Your warehouse is no longer available to you. Please choose another one.",
    role: "Your role is no longer assigned to you. Please choose another one.",
    device: "Your device is no longer available. Please choose another one.",
    company: "Your company is no longer available to you. Please choose another one.",
  },
  any: "Any",
  allWarehouses: "all warehouses",
  loadFailed: "The workplace choices could not be loaded. Reload the page to try again.",
  saveFailed: "The change could not be saved. Please try again.",
  sessionEnded: "Your session has ended. Please sign in again.",
  network: "Cannot reach the server. Check your connection and try again.",
} as const;

/** Wires up the main menu of the current page. Call once. */
export function initMainMenu(): void {
  initUserMenu();
  initWorkplace();
  initSettings();
  // Confirmation after a voluntary password change (password.ts).
  const url = new URL(location.href);
  if (url.searchParams.get("password") === "changed") {
    url.searchParams.delete("password");
    history.replaceState(history.state, "", url);
    messageBar.ok(messages.passwordChanged);
  }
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
    messageBar.error(msg);
  });
}

// --- Workplace: warehouse, role, device ---

function initWorkplace(): void {
  const boxes: Record<Field, YawmsCombobox> = {
    warehouse: byId("menu-warehouse", YawmsCombobox),
    role: byId("menu-role", YawmsCombobox),
    device: byId("menu-device", YawmsCombobox),
    company: byId("menu-company", YawmsCombobox),
  };
  const fields = Object.keys(boxes) as Field[];
  let options: Options | undefined;
  /** The choice stored in the session (the page shows it before the options load). */
  let saved: Selection = {
    warehouse: boxes.warehouse.value,
    role: boxes.role.value,
    device: boxes.device.value,
    company: boxes.company.value || anyCompany,
  };
  setCurrentSelection(saved);
  let busy = false;

  const nameOf = (field: Field, code: string): string => {
    const list = { warehouse: options?.warehouses, role: options?.roles, device: options?.devices, company: options?.companies }[field];
    return list?.find((o) => o.code === code)?.name ?? code;
  };

  /** Shows the device field, with the role's devices, if the role needs one. */
  const showDevices = (role: string): void => {
    const devices = devicesFor(options, role);
    boxes.device.options = toComboOptions(devices);
    boxes.device.hidden = devices.length === 0;
  };

  /** Puts the fields back to the stored choice. */
  const revert = (): void => {
    boxes.warehouse.value = saved.warehouse;
    boxes.role.value = saved.role;
    showDevices(saved.role);
    boxes.device.value = saved.device;
    boxes.company.value = saved.company;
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
      return messageBar.error(messages.network);
    }
    setBusy(false);
    if (res.ok) {
      saved = sel;
      setCurrentSelection(sel);
      for (const f of fields) boxes[f].input.removeAttribute("aria-invalid");
      const company = sel.company === anyCompany ? messages.any : sel.company;
      const warehouse = sel.warehouse === allWarehouses ? messages.allWarehouses : sel.warehouse;
      const where = [warehouse, sel.role, company, sel.device].filter(Boolean).join(" · ");
      messageBar.ok(messages.saved(where));
      document.dispatchEvent(new CustomEvent<Selection>("yawms:selection", { detail: sel }));
      return;
    }
    revert();
    const code = errorCode(res);
    if (code === "invalidSelection") {
      // The choices changed meanwhile (e.g. a device was deactivated).
      const { field, reason, by } = res.body ?? {};
      messageBar.error(reason === "inUse" ? sessionStrings.inUse(sel.device, by ?? "") : messages.unavailable[field ?? "warehouse"]);
      void load();
    } else if (res.status === 401 || res.status === 403 || code === "passwordChangeRequired") {
      messageBar.error(messages.sessionEnded);
      setTimeout(() => location.assign("/"), 1500);
    } else {
      messageBar.error(messages.saveFailed);
    }
  };

  const onChange = (field: Field): void => {
    if (busy) return;
    const role = boxes.role.value;
    if (field === "role") {
      // The device stays if the new role may operate it too.
      showDevices(role);
      const free = freeDevices(options, role);
      if (free.length === 1) boxes.device.value = free[0]!.code;
      if (role === saved.role && !boxes.device.value) boxes.device.value = saved.device;
    }
    const sel: Selection = { warehouse: boxes.warehouse.value, role, device: boxes.device.value, company: boxes.company.value || anyCompany };
    const taken = options?.devices.find((d) => d.code === sel.device)?.inUseBy;
    if (taken) {
      revert();
      return messageBar.error(sessionStrings.inUse(sel.device, taken));
    }
    if (freeDevices(options, role).length === 0) {
      sel.device = "";
    } else if (!sel.device) {
      // The role needs a device: ask for it before saving anything.
      boxes.device.input.setAttribute("aria-invalid", "true");
      messageBar.info(messages.chooseDevice(nameOf("role", role)), {
        label: messages.cancel,
        run: () => {
          revert();
          messageBar.info(messages.cancelled);
        },
      });
      boxes.device.openList();
      return;
    }
    if (sel.warehouse === saved.warehouse && sel.role === saved.role && sel.device === saved.device && sel.company === saved.company) {
      for (const f of fields) boxes[f].input.removeAttribute("aria-invalid");
      messageBar.clearAction(); // nothing to cancel any more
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
      return messageBar.error(messages.network);
    }
    if (!res.ok || !res.body) {
      if (res.status === 401 || res.status === 403) {
        messageBar.error(messages.sessionEnded);
        setTimeout(() => location.assign("/"), 1500);
        return;
      }
      return messageBar.error(messages.loadFailed);
    }
    options = res.body;
    saved = { ...options.selected, company: options.selected.company || anyCompany };
    setCurrentSelection(saved);
    boxes.warehouse.options = warehouseOptions(options);
    boxes.role.options = toComboOptions(options.roles);
    boxes.company.options = companyOptions(options);
    revert();
    // Something chosen earlier that is gone now: ask for a new choice.
    const gone = fields.find((f) => saved[f] !== "" && boxes[f].value === "");
    if (gone) {
      boxes[gone].input.setAttribute("aria-invalid", "true");
      messageBar.error(messages.unavailable[gone]);
    }
  };
  void load();
}

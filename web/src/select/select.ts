// "Choose your workplace" (select.html): warehouse, role, company (or Any:
// all of the user's) and, if the role operates devices, device, each a
// find-as-you-type combobox.
//
// GET /api/session/options gives the choices and the preselection (this
// session's choice, else the user's last one); POST /api/session/selection
// stores the choice in the session and as the user's last choice.

import { YawmsCombobox } from "../components/combobox.ts";
import { errorCode, wireSignOut } from "../core/api.ts";
import { withRecordLink } from "../core/deeplink.ts";
import { byId } from "../core/dom.ts";
import {
  anyCompany,
  companyOptions,
  warehouseOptions,
  type DeviceOption,
  type Field,
  type Options,
  devicesFor as devicesOf,
  freeDevices,
  loadOptions,
  saveSelection,
  strings as sessionStrings,
  toComboOptions as toOptions,
} from "../core/session.ts";

/** All user-visible strings of this page's script, ready for the i18n catalog. */
const messages = {
  required: {
    warehouse: "Please choose a warehouse.",
    role: "Please choose a role.",
    device: "Please choose a device.",
    company: "Please choose a company.",
  },
  invalid: {
    warehouse: "This warehouse is not available to you any more.",
    role: "This role is not available to you any more.",
    device: "This device is not available for the chosen role any more.",
    company: "This company is not available to you any more.",
  },
  noWarehouses: "No warehouse is assigned to you. Please ask an administrator.",
  noRoles: "No role is assigned to you. Please ask an administrator.",
  passwordChange: "Please change your password first.",
  sessionEnded: "Your session has ended. Please sign in again.",
  inactive: "Your account has been deactivated.",
  network: "Cannot reach the server. Check your connection and try again.",
  unavailable: "The service is temporarily unavailable. Please try again.",
} as const;

const form = byId("select-form", HTMLFormElement);
const boxes: Record<Field, YawmsCombobox> = {
  warehouse: byId("warehouse-box", YawmsCombobox),
  role: byId("role-box", YawmsCombobox),
  device: byId("device-box", YawmsCombobox),
  company: byId("company-box", YawmsCombobox),
};
const deviceField = byId("device-field", HTMLElement);
const deviceHint = byId("device-hint", HTMLElement);
const submit = byId("submit", HTMLButtonElement);
const message = byId("page-message", HTMLElement);

let options: Options | undefined;

function show(text: string, field?: Field): void {
  message.textContent = text;
  message.hidden = false;
  for (const [name, box] of Object.entries(boxes)) {
    box.input.setAttribute("aria-invalid", String(name === field));
  }
  if (field) boxes[field].input.focus();
}

function clear(): void {
  message.hidden = true;
  for (const box of Object.values(boxes)) box.input.removeAttribute("aria-invalid");
}

/** Devices the chosen role may operate (the server filters the same way). */
function devicesFor(role: string): DeviceOption[] {
  return devicesOf(options, role);
}

/** Shows the device field if the chosen role operates devices. */
function updateDevices(): void {
  const role = options?.roles.find((r) => r.code === boxes.role.value);
  const operates = (role?.deviceTypes.length ?? 0) > 0;
  const devices = devicesFor(boxes.role.value);
  boxes.device.options = toOptions(devices);
  const free = freeDevices(options, boxes.role.value);
  if (free.length === 1) boxes.device.value = free[0]!.code;
  deviceField.hidden = !operates;
  boxes.device.disabled = devices.length === 0;
  deviceHint.hidden = !operates || devices.length > 0;
}

async function load(): Promise<void> {
  let res;
  try {
    res = await loadOptions();
  } catch {
    return show(messages.network);
  }
  if (!res.ok || !res.body) return fail(res.status, errorCode(res));
  options = res.body;

  boxes.warehouse.options = warehouseOptions(options);
  boxes.role.options = toOptions(options.roles);
  boxes.company.options = companyOptions(options);
  // Preselect: this session's choice, the last one, or the only one.
  const { selected } = options;
  boxes.company.value = selected.company || (options.companies.length === 1 ? options.companies[0]!.code : anyCompany);
  if (!boxes.company.value) boxes.company.value = anyCompany; // the last one is gone
  boxes.warehouse.value = selected.warehouse || (options.warehouses.length === 1 ? options.warehouses[0]!.code : "");
  boxes.role.value = selected.role || (options.roles.length === 1 ? options.roles[0]!.code : "");
  updateDevices();
  if (selected.device && !options.devices.find((d) => d.code === selected.device)?.inUseBy) boxes.device.value = selected.device;

  form.setAttribute("aria-busy", "false");
  if (options.warehouses.length === 0) return show(messages.noWarehouses);
  if (options.roles.length === 0) return show(messages.noRoles);
  submit.disabled = false;
  // Focus the first field still to fill, else the button.
  const empty = (["warehouse", "role", "company", "device"] as const).find(
    (f) => !boxes[f].value && !(f === "device" && (deviceField.hidden || boxes.device.disabled)),
  );
  if (empty) boxes[empty].input.focus();
  else submit.focus();
}

function fail(status: number, code: string): void {
  if (code === "passwordChangeRequired") {
    show(messages.passwordChange);
    setTimeout(() => location.assign("/"), 1500);
  } else if (code === "userInactive") {
    show(messages.inactive);
  } else if (status === 401 || status === 403) {
    show(messages.sessionEnded);
    setTimeout(() => location.assign("/"), 1500);
  } else {
    show(messages.unavailable);
  }
}

boxes.role.addEventListener("change", () => {
  clear();
  updateDevices();
});
boxes.warehouse.addEventListener("change", clear);
boxes.device.addEventListener("change", clear);
boxes.company.addEventListener("change", clear);

form.addEventListener("submit", (ev) => {
  ev.preventDefault();
  void save();
});

async function save(): Promise<void> {
  if (!options) return;
  const needsDevice = freeDevices(options, boxes.role.value).length > 0;
  if (!boxes.warehouse.value) return show(messages.required.warehouse, "warehouse");
  if (!boxes.role.value) return show(messages.required.role, "role");
  if (!boxes.company.value) return show(messages.required.company, "company");
  if (needsDevice && !boxes.device.value) return show(messages.required.device, "device");
  const chosen = devicesFor(boxes.role.value).find((d) => d.code === boxes.device.value);
  if (chosen?.inUseBy) return show(sessionStrings.inUse(chosen.code, chosen.inUseBy), "device");

  clear();
  setBusy(true);
  let res;
  try {
    res = await saveSelection({
      warehouse: boxes.warehouse.value,
      role: boxes.role.value,
      device: chosen?.code ?? "",
      company: boxes.company.value,
    });
  } catch {
    setBusy(false);
    return show(messages.network);
  }
  if (res.ok) {
    location.assign(withRecordLink("/")); // on to a linked record, if the page was opened by a link
    return;
  }
  setBusy(false);
  const field = res.body?.field;
  if (errorCode(res) === "invalidSelection" && field && field in boxes) {
    const reason = res.body?.reason;
    const text =
      reason === "inUse"
        ? sessionStrings.inUse(boxes.device.value, res.body?.by ?? "")
        : reason === "required"
          ? messages.required[field]
          : messages.invalid[field];
    return show(text, field);
  }
  fail(res.status, errorCode(res));
}

function setBusy(busy: boolean): void {
  submit.disabled = busy;
  submit.setAttribute("aria-busy", String(busy));
  for (const box of Object.values(boxes)) box.disabled = busy;
  if (!busy) updateDevices();
}

wireSignOut(byId("logout", HTMLButtonElement), (text) => show(text));
void load();

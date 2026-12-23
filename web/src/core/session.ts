// The session's workplace: warehouse, role and device. Shared by the
// selection page (select.ts) and the main menu (components/menu.ts).
//
// Interim JSON API of the session's Child (server/internal/child/session.go),
// until GraphQL exists:
//   GET  /api/session/options    the choices, and the current or last choice
//   POST /api/session/selection  {warehouse, role, device} → 204, or 422
//                                {error: "invalidSelection", field, reason, by}

import type { ComboOption } from "../components/combobox.ts";
import { type ApiResult, api } from "./api.ts";

export interface CodeName {
  code: string;
  name: string;
}
export interface RoleOption extends CodeName {
  /** Device types users with this role may operate (base.role allowedDeviceTypes). */
  deviceTypes: string[];
}
export interface DeviceOption extends CodeName {
  deviceType: string;
  /** The user whose active session has the device: it cannot be chosen now. */
  inUseBy?: string;
}

/** A choice, by code. device is "" for none. */
export interface Selection {
  warehouse: string;
  role: string;
  device: string;
}

export interface Options {
  warehouses: CodeName[];
  roles: RoleOption[];
  devices: DeviceOption[];
  /** This session's choice, else the user's last one; fields may be "". */
  selected: Selection;
}

export type Field = keyof Selection;

/** Error body of a refused selection. */
export interface SelectionError {
  field?: Field;
  reason?: "invalid" | "required" | "inUse";
  /** inUse: the user who works with the device. */
  by?: string;
}

/** User-visible strings, ready for the i18n catalog. */
export const strings = {
  inUse: (device: string, user: string) => `${device} is in use by ${user}. Please choose another device.`,
  busyDevice: (name: string, user: string) => `${name} (in use by ${user})`,
} as const;

/** Reads the choices. Throws only if the server cannot be reached. */
export function loadOptions(): Promise<ApiResult<Options>> {
  return api<Options>("GET", "/api/session/options");
}

/** Stores a choice in the session (and as the user's last one). Throws only if the server cannot be reached. */
export function saveSelection(sel: Selection): Promise<ApiResult<SelectionError>> {
  return api<SelectionError>("POST", "/api/session/selection", sel);
}

/**
 * The devices the role may operate; the server filters the same way. Those
 * in use by someone else are among them (inUseBy).
 */
export function devicesFor(options: Options | undefined, role: string): DeviceOption[] {
  const types = options?.roles.find((r) => r.code === role)?.deviceTypes ?? [];
  return options?.devices.filter((d) => types.includes(d.deviceType)) ?? [];
}

/** The devices of devicesFor that can be chosen. A device has to be chosen exactly when there is one. */
export function freeDevices(options: Options | undefined, role: string): DeviceOption[] {
  return devicesFor(options, role).filter((d) => !d.inUseBy);
}

/** Options for a <yawms-combobox>; a device in use says by whom. */
export function toComboOptions(list: readonly (CodeName & { inUseBy?: string })[]): ComboOption[] {
  return list.map((o) => ({ value: o.code, label: o.inUseBy ? strings.busyDevice(o.name, o.inUseBy) : o.name }));
}

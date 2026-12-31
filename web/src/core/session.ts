// The session's workplace: warehouse, role, company and device. Shared by
// the selection page (select.ts) and the main menu (components/menu.ts).
// The company is one of the user's, or "*" (anyCompany): any of them. The
// lists only show records of the user's companies anyway; a chosen company
// presets their filter (presetCompany). The warehouse is one of the user's,
// or with two or more "*" (allWarehouses): all of them. It limits the lists
// with a warehouse: the server shows only the records of the chosen ones.
//
// Interim JSON API of the session's Child (server/internal/child/session.go),
// until GraphQL exists:
//   GET  /api/session/options    the choices, and the current or last choice
//   POST /api/session/selection  {warehouse, role, device, company} → 204, or 422
//                                {error: "invalidSelection", field, reason, by}

import type { ComboOption } from "../components/combobox.ts";
import { type FilterGroup, type FilterNode, isCount, isGroup } from "../grid/types.ts";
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

/** A choice, by code. device is "" for none; company anyCompany for any; warehouse allWarehouses for all. */
export interface Selection {
  warehouse: string;
  role: string;
  device: string;
  company: string;
}

/** The company "any of the user's". */
export const anyCompany = "*";

/** The warehouse "all of the user's". */
export const allWarehouses = "*";

export interface Options {
  warehouses: CodeName[];
  /** The user's active companies; anyCompany is possible too. */
  companies: CodeName[];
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
  any: "Any",
  anyName: "All your companies",
  all: "All",
  allName: "All your warehouses",
} as const;

/** The choices of the warehouse field: the user's warehouses, with two or more All first. */
export function warehouseOptions(options: Options | undefined): ComboOption[] {
  const own = toComboOptions(options?.warehouses ?? []);
  return own.length > 1 ? [{ value: allWarehouses, label: strings.allName, short: strings.all }, ...own] : own;
}

/** The choices of the company field: Any first, then the user's companies. */
export function companyOptions(options: Options | undefined): ComboOption[] {
  return [{ value: anyCompany, label: strings.anyName, short: strings.any }, ...toComboOptions(options?.companies ?? [])];
}

let current: Selection | undefined;

/** The session's choice, as the main menu last saved or showed it. */
export function currentSelection(): Selection | undefined {
  return current;
}

/** Records the session's choice (menu.ts). */
export function setCurrentSelection(sel: Selection): void {
  current = { ...sel };
}

/** The company chosen in the session, "" for any (or not known). */
export function chosenCompany(): string {
  const c = current?.company ?? "";
  return c === anyCompany ? "" : c;
}

/**
 * The filter with the company condition (field = company) that presetCompany
 * puts first, in place of the one for the company preset before (was), if
 * that is still there. company "": none.
 */
export function presetCompany(filter: FilterGroup | undefined, field: string, was: string, company: string): FilterGroup | undefined {
  const isPreset = (n: FilterNode, code: string) => !isGroup(n) && !isCount(n) && n.field === field && n.op === "eq" && n.value === code;
  let out: FilterGroup | undefined = filter;
  if (out && was && !out.not && out.op === "and") {
    const items = out.items.filter((n) => !isPreset(n, was));
    out = items.length > 0 ? { ...out, items } : undefined;
  }
  if (!company) return out;
  const cond: FilterNode = { field, op: "eq", value: company };
  if (!out) return { op: "and", items: [cond] };
  if (!out.not && out.op === "and") return out.items.some((n) => isPreset(n, company)) ? out : { ...out, items: [cond, ...out.items] };
  return { op: "and", items: [cond, out] };
}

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

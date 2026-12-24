// The settings dialog (the "settings" partial in public/partials.html),
// opened by the gear in the main menu: the user's preferences
// (grid/prefs.ts), in tabs (WAI-ARIA tabs, automatic activation): Formats
// (numbers, amounts, dates and times, units; every choice shows an example
// in the formats chosen) and UI Settings. Nothing changes until Save, which stores
// all tabs at once for the user (POST /api/preferences) and shows the page
// anew ("yawms:preferences", core/preferences.ts).
//
// "Use my browser's conventions" fills in what the browser's language
// suggests; it too takes effect only with Save.
//
// The language of Text (Multi-Language) fields (item descriptions), in UI
// Settings, offers the active languages of base.language (GET /api/languages).

import { api, errorCode } from "../core/api.ts";
import { byId } from "../core/dom.ts";
import { loadPreferences, savePreferences } from "../core/preferences.ts";
import {
  browserLanguage,
  browserTimeZone,
  dateFormats,
  defaultPreferences,
  formatCurrency,
  formatDate,
  formatDateTime,
  lengthUnits,
  volumeUnits,
  type Preferences,
  preferences,
  validTimeZone,
  weightUnits,
} from "../grid/prefs.ts";
import { type ComboOption, YawmsCombobox } from "./combobox.ts";
import { messageBar } from "./messagebar.ts";

/** All user-visible strings of the dialog, ready for the i18n catalog. */
const strings = {
  point: "Point",
  comma: "Comma",
  none: "None",
  space: "Space",
  apostrophe: "Apostrophe",
  before: "Before the amount",
  after: "After the amount",
  minorUnits: "As the currency has",
  allDecimals: "All there are",
  leading: "Minus in front",
  trailing: "Minus at the end",
  parentheses: "In parentheses",
  clock24: "24-hour",
  clock12: "12-hour",
  automatic: "Automatic",
  thisDevice: (tz: string) => `This device: ${tz}`,
  browserLanguage: (code: string, name: string) => `This browser: ${name || code}`,
  units: {
    mg: "Milligrams (mg)",
    g: "Grams (g)",
    kg: "Kilograms (kg)",
    lb: "Pounds (lb)",
    mm: "Millimetres (mm)",
    cm: "Centimetres (cm)",
    m: "Metres (m)",
    in: "Inches (in)",
    yd: "Yards (yd)",
    ml: "Millilitres (ml)",
    l: "Litres (l)",
    "m³": "Cubic metres (m³)",
    gal: "US gallons (gal)",
    "ft³": "Cubic feet (ft³)",
  } as Record<string, string>,
  saved: "Your settings have been saved.",
  invalid: "This setting is not possible. Please choose another value.",
  failed: "The settings could not be saved. Please try again.",
  sessionEnded: "Your session has ended. Please sign in again.",
  network: "Cannot reach the server. Check your connection and try again.",
} as const;

/** The value of the time zone field that stands for "the browser's" (timeZone ""). */
const automatic = "Automatic";

type Choice = [value: string, text: string];

/** Wires up the settings dialog of the current page. Call once. */
export function initSettings(): void {
  const button = byId("menu-settings", HTMLButtonElement);
  const dialog = byId("settings", HTMLDialogElement);
  const form = byId("settings-form", HTMLFormElement);
  const tz = byId("settings-tz", YawmsCombobox);
  const lang = byId("settings-lang", YawmsCombobox);
  const tabs = [...dialog.querySelectorAll<HTMLButtonElement>('.settings-tabs [role="tab"]')];
  const error = byId("settings-error", HTMLParagraphElement);
  const save = byId("settings-save", HTMLButtonElement);
  const select = (name: keyof Preferences) => form.elements.namedItem(name) as HTMLSelectElement;
  const check = (name: keyof Preferences) => form.elements.namedItem(name) as HTMLInputElement;
  let busy = false;

  /** The preferences as the form shows them. */
  const read = (): Preferences => ({
    decimalSeparator: select("decimalSeparator").value as Preferences["decimalSeparator"],
    thousandsSeparator: select("thousandsSeparator").value as Preferences["thousandsSeparator"],
    currencyPosition: select("currencyPosition").value as Preferences["currencyPosition"],
    currencySpace: check("currencySpace").checked,
    currencyDecimals: select("currencyDecimals").value as Preferences["currencyDecimals"],
    currencyNegative: select("currencyNegative").value as Preferences["currencyNegative"],
    dateFormat: select("dateFormat").value as Preferences["dateFormat"],
    timeFormat: select("timeFormat").value as Preferences["timeFormat"],
    showSeconds: check("showSeconds").checked,
    timeZone: tz.value === automatic ? "" : tz.value,
    weightUnit: select("weightUnit").value as Preferences["weightUnit"],
    lengthUnit: select("lengthUnit").value as Preferences["lengthUnit"],
    volumeUnit: select("volumeUnit").value as Preferences["volumeUnit"],
    openInSubTab: check("openInSubTab").checked,
    contentLanguage: lang.value === automatic ? "" : lang.value.trim().toLowerCase(),
  });

  /** Fills every choice (their examples follow p) and selects p's values. */
  const fill = (p: Preferences): void => {
    const other = p.decimalSeparator === "." ? "," : ".";
    const counterpart: Choice = [other, `${other === "." ? strings.point : strings.comma} · 1${other}234${other}567`];
    const choices: Partial<Record<keyof Preferences, Choice[]>> = {
      decimalSeparator: [
        [".", `${strings.point} · 1.5`],
        [",", `${strings.comma} · 1,5`],
      ],
      thousandsSeparator: [
        ["", `${strings.none} · 1234567`],
        [" ", `${strings.space} · 1 234 567`],
        ["'", `${strings.apostrophe} · 1'234'567`],
        counterpart,
      ],
      currencyPosition: [
        ["before", `${strings.before} · ${formatCurrency(1.12, "EUR", { ...p, currencyPosition: "before" })}`],
        ["after", `${strings.after} · ${formatCurrency(1.12, "EUR", { ...p, currencyPosition: "after" })}`],
      ],
      currencyDecimals: [
        ["currency", `${strings.minorUnits} · ${formatCurrency("1.1200000111", "EUR", { ...p, currencyDecimals: "currency" })}`],
        ["all", `${strings.allDecimals} · ${formatCurrency("1.1200000111", "EUR", { ...p, currencyDecimals: "all" })}`],
      ],
      currencyNegative: (["leading", "trailing", "parentheses"] as const).map((n) => [
        n,
        `${strings[n]} · ${formatCurrency(-1.14, "EUR", { ...p, currencyNegative: n })}`,
      ]),
      dateFormat: dateFormats.map((f) => [f, `${f} · ${formatDate("2026-12-21", { ...p, dateFormat: f })}`]),
      timeFormat: [
        ["24h", `${strings.clock24} · ${clock({ ...p, timeFormat: "24h" })}`],
        ["12h", `${strings.clock12} · ${clock({ ...p, timeFormat: "12h" })}`],
      ],
      weightUnit: weightUnits.map((u) => [u, strings.units[u] ?? u]),
      lengthUnit: lengthUnits.map((u) => [u, strings.units[u] ?? u]),
      volumeUnit: volumeUnits.map((u) => [u, strings.units[u] ?? u]),
    };
    for (const [name, list] of Object.entries(choices) as [keyof Preferences, Choice[]][]) {
      const s = select(name);
      s.replaceChildren(
        ...list.map(([value, text]) => {
          const o = document.createElement("option");
          o.value = value;
          o.textContent = text;
          return o;
        }),
      );
      s.value = String(p[name]);
    }
    check("currencySpace").checked = p.currencySpace;
    check("showSeconds").checked = p.showSeconds;
    check("openInSubTab").checked = p.openInSubTab === true;
    tz.value = p.timeZone && validTimeZone(p.timeZone) ? p.timeZone : automatic;
    lang.value = p.contentLanguage || automatic;
  };

  /** Shows tab (its panel); with focus, the focus goes to the tab. */
  const showTab = (tab: HTMLButtonElement, focus: boolean): void => {
    for (const t of tabs) {
      const on = t === tab;
      t.setAttribute("aria-selected", String(on));
      t.tabIndex = on ? 0 : -1;
      const panel = document.getElementById(t.getAttribute("aria-controls") ?? "");
      if (panel) panel.hidden = !on;
    }
    if (focus) tab.focus();
  };
  /** Shows the tab that holds el, e.g. a field the server refused. */
  const showTabOf = (el: Element): void => {
    const panel = el.closest('[role="tabpanel"]');
    const tab = tabs.find((t) => t.getAttribute("aria-controls") === panel?.id);
    if (tab) showTab(tab, false);
  };
  for (const t of tabs) t.addEventListener("click", () => showTab(t, true));
  dialog.querySelector(".settings-tabs")?.addEventListener("keydown", (ev) => {
    const e = ev as KeyboardEvent;
    const i = tabs.findIndex((t) => t === document.activeElement);
    if (i < 0) return;
    const to = { ArrowLeft: i - 1, ArrowRight: i + 1, Home: 0, End: tabs.length - 1 }[e.key];
    if (to === undefined) return;
    e.preventDefault();
    showTab(tabs[(to + tabs.length) % tabs.length]!, true);
  });

  /** After a change: the other choices' examples follow, the thousands separator never equals the decimal mark. */
  const update = (): void => {
    const p = read();
    if (p.thousandsSeparator === p.decimalSeparator) p.thousandsSeparator = p.decimalSeparator === "." ? "," : ".";
    fill(p);
    error.hidden = true;
  };

  const open = async (): Promise<void> => {
    if (dialog.open) return;
    tz.options = timeZoneOptions();
    lang.options = await languageOptions();
    let p: Preferences = { ...preferences() };
    try {
      // The stored settings, in case they were changed elsewhere meanwhile.
      const res = await loadPreferences();
      if (res.ok && res.body?.preferences) p = { ...res.body.preferences, volumeUnit: res.body.preferences.volumeUnit || preferences().volumeUnit };
    } catch {
      // Show what is in force.
    }
    fill(p);
    error.hidden = true;
    showTab(tabs[0]!, false);
    dialog.showModal();
    select("decimalSeparator").focus();
  };

  const close = (): void => {
    if (busy) return;
    dialog.close();
  };

  const submit = async (): Promise<void> => {
    if (busy) return;
    const p = read();
    busy = true;
    save.disabled = true;
    save.setAttribute("aria-busy", "true");
    let res;
    try {
      res = await savePreferences(p);
    } catch {
      res = undefined;
    }
    busy = false;
    save.disabled = false;
    save.setAttribute("aria-busy", "false");
    if (res?.ok) {
      dialog.close();
      messageBar.ok(strings.saved);
      return;
    }
    const code = res ? errorCode(res) : "network";
    if (res && (res.status === 401 || res.status === 403 || code === "passwordChangeRequired")) {
      error.textContent = strings.sessionEnded;
      setTimeout(() => location.assign("/"), 1500);
    } else {
      error.textContent = code === "invalidPreferences" ? strings.invalid : code === "network" ? strings.network : strings.failed;
      const field = res?.body?.field;
      const el = field === "timeZone" ? tz.input : field === "contentLanguage" ? lang.input : field ? (form.elements.namedItem(field) as HTMLElement | null) : null;
      if (el) {
        showTabOf(el);
        el.focus();
      }
    }
    error.hidden = false;
    messageBar.error(error.textContent);
  };

  button.addEventListener("click", () => void open());
  form.addEventListener("change", update); // the time zone field's change bubbles too
  form.addEventListener("submit", (ev) => {
    ev.preventDefault();
    void submit();
  });
  byId("settings-close", HTMLButtonElement).addEventListener("click", close);
  byId("settings-cancel", HTMLButtonElement).addEventListener("click", close);
  byId("settings-reset", HTMLButtonElement).addEventListener("click", () => {
    // Formats only: UI Settings are no conventions of the browser.
    const { openInSubTab = false, contentLanguage = "" } = read();
    fill({ ...defaultPreferences(), openInSubTab, contentLanguage });
    error.hidden = true;
  });
  // Escape: an open time zone list closes first (the combobox closes it on
  // keydown, before the dialog's "cancel"); a busy save is not interrupted.
  let listWasOpen = false;
  dialog.addEventListener(
    "keydown",
    (ev) => {
      if (ev.key === "Escape") listWasOpen = [tz, lang].some((c) => c.input.getAttribute("aria-expanded") === "true");
    },
    true,
  );
  dialog.addEventListener("cancel", (ev) => {
    if (busy || listWasOpen) ev.preventDefault();
    listWasOpen = false;
  });
  // A click on the backdrop (outside the form) closes the dialog.
  dialog.addEventListener("click", (ev) => {
    if (ev.target === dialog) close();
  });
}

/** A fixed moment for the examples of the clocks: 14:30:05 here. */
const sample = new Date(2026, 11, 21, 14, 30, 5);

function clock(p: Preferences): string {
  return formatDateTime(sample, { ...p, dateFormat: "YYYY-MM-DD", timeZone: "" }).split(" ").slice(1).join(" ");
}

let zoneOptions: ComboOption[] | undefined;

/** The active languages (base.language): their code, with the name; first "Automatic" (the browser's). None if they cannot be loaded. */
async function languageOptions(): Promise<ComboOption[]> {
  let list: { code: string; name: string }[] = [];
  try {
    const res = await api<{ languages: { code: string; name: string }[] }>("GET", "/api/languages");
    if (res.ok) list = res.body?.languages ?? [];
  } catch {
    // Only the browser's then.
  }
  const own = browserLanguage();
  return [{ value: automatic, label: strings.browserLanguage(own, list.find((l) => l.code === own)?.name ?? "") }, ...list.map((l) => ({ value: l.code, label: l.name }))];
}

/** Every time zone the browser knows, with its current offset; first "Automatic" (the browser's). */
function timeZoneOptions(): ComboOption[] {
  if (!zoneOptions) {
    const now = new Date();
    let zones: string[] = [];
    try {
      zones = Intl.supportedValuesOf("timeZone");
    } catch {
      zones = [];
    }
    if (!zones.includes("UTC")) zones = ["UTC", ...zones];
    zoneOptions = zones.map((z) => ({ value: z, label: offset(z, now) }));
  }
  return [{ value: automatic, label: strings.thisDevice(browserTimeZone()) }, ...zoneOptions];
}

/** "UTC+01:00": the offset of time zone z at t. */
function offset(z: string, t: Date): string {
  try {
    const name = new Intl.DateTimeFormat("en-US", { timeZone: z, timeZoneName: "longOffset" }).formatToParts(t).find((x) => x.type === "timeZoneName")?.value ?? "";
    return name === "GMT" ? "UTC+00:00" : name.replace("GMT", "UTC");
  } catch {
    return "";
  }
}
